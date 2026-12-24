// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package view

import (
	"slices"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/testparse"
)

// Limits of the results of a TestsQuery.
const (
	DefaultTests = 100
	MaxTests     = 1000
)

// TestsQuery asks for the tests of a pipeline, or of one of its steps.
type TestsQuery struct {
	PipelineID int64
	// StepID, if not 0, asks for those of the step alone.
	StepID int64
	// Statuses are those of the results given; failed and flaky if none.
	// The tests that passed are only counted.
	Statuses []model.TestStatus
	// Limit is the most results given: DefaultTests if 0, MaxTests at most.
	Limit int
}

// ParseTestStatuses reads statuses as a query gives them: a list split by
// commas of failed, flaky, skipped and disabled, or all of them as "all".
func ParseTestStatuses(s string) ([]model.TestStatus, error) {
	if s == "" {
		return nil, nil
	}
	known := model.TestStatusesKept
	if s == "all" {
		return slices.Clone(known), nil
	}
	var statuses []model.TestStatus
	for f := range strings.SplitSeq(s, ",") {
		st := model.TestStatus(strings.TrimSpace(f))
		if !slices.Contains(known, st) {
			return nil, &Error{Kind: Invalid, Param: "status", Msg: "status: want failed, flaky, skipped, disabled or all, got " + strconv.Quote(f)}
		}
		if !slices.Contains(statuses, st) {
			statuses = append(statuses, st)
		}
	}
	return statuses, nil
}

// StepTestsSummary are the tests a step ran, counted.
type StepTestsSummary struct {
	StepID     int64  `json:"step_id"`
	Framework  string `json:"framework"`
	Total      int    `json:"total"`
	Passed     int    `json:"passed"`
	Failed     int    `json:"failed"`
	Flaky      int    `json:"flaky"`
	Skipped    int    `json:"skipped"`
	Disabled   int    `json:"disabled"`
	DurationMS int64  `json:"duration_ms"`
	// Truncated tells that the log had more tests than were kept.
	Truncated bool `json:"truncated,omitempty"`
	// PassedUnlisted tells that the log does not list all the tests that
	// passed or were skipped, as go test without -v: the counts, the total
	// too, are of those it lists.
	PassedUnlisted bool `json:"passed_unlisted,omitempty"`
} //	@name	StepTestsSummary

// TestCounts are tests counted.
type TestCounts struct {
	Total      int   `json:"total"`
	Passed     int   `json:"passed"`
	Failed     int   `json:"failed"`
	Flaky      int   `json:"flaky"`
	Skipped    int   `json:"skipped"`
	Disabled   int   `json:"disabled"`
	DurationMS int64 `json:"duration_ms"`
	// PassedUnlisted tells that a step's log does not list all the tests
	// that passed or were skipped: more ran than are counted.
	PassedUnlisted bool `json:"passed_unlisted,omitempty"`
} //	@name	TestCounts

func (c *TestCounts) add(s StepTestsSummary) {
	c.Total += s.Total
	c.Passed += s.Passed
	c.Failed += s.Failed
	c.Flaky += s.Flaky
	c.Skipped += s.Skipped
	c.Disabled += s.Disabled
	c.DurationMS += s.DurationMS
	c.PassedUnlisted = c.PassedUnlisted || s.PassedUnlisted
}

// leaveOut takes the tests another framework of the step tells off the sum.
func (c *TestCounts) leaveOut(r model.TestCounts) {
	c.Total -= r.Total()
	c.Passed -= r.Passed
	c.Failed -= r.Failed
	c.Flaky -= r.Flaky
	c.Skipped -= r.Skipped
	c.Disabled -= r.Disabled
	c.DurationMS -= r.DurationMS
}

// TestResultSummary is a test that did not pass.
type TestResultSummary struct {
	StepID int64 `json:"step_id"`
	// Name is the test with its combination.
	Name   string `json:"name"`
	Status string `json:"status"`
	// Runs are the times it ran, its retries among them.
	Runs       int   `json:"runs"`
	DurationMS int64 `json:"duration_ms,omitempty"`
	// Line is the line of the step's log of its first failure, or of its
	// result.
	Line int `json:"line"`
	// Message tells why, if the log says: text of the log.
	Message string `json:"message,omitempty"`
	// Framework is the one that ran it: its history is of the same.
	Framework string `json:"framework,omitempty"`
} //	@name	TestResultSummary

// TestsPage are the tests of a pipeline or a step: those of each step
// counted, and the results of the statuses asked for.
type TestsPage struct {
	PipelineID int64              `json:"pipeline_id"`
	RepoID     int64              `json:"repo_id"`
	Steps      []StepTestsSummary `json:"steps"`
	// Total sums the counts of the steps. A test of ctest whose program told
	// the same of its tests of gtest is not counted again, nor is it one of the
	// results.
	Total   TestCounts          `json:"total"`
	Results []TestResultSummary `json:"results"`
	// More tells that more results than the limit are there.
	More bool `json:"more,omitempty"`
} //	@name	TestsPage

// Tests are the tests of a pipeline or a step the user may read, as their
// logs were read: steps not read yet, or that ran none, have none.
func (s *Service) Tests(a *Access, q TestsQuery) (*TestsPage, error) {
	st := a.Store()
	if q.StepID != 0 {
		step, err := st.StepGet(q.StepID)
		if err != nil {
			return nil, notFoundOr(err)
		}
		q.PipelineID = step.PipelineID
	}
	p, err := st.GetPipeline(q.PipelineID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	if _, err := a.FindRepo(strconv.FormatInt(p.RepoID, 10)); err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultTests
	}
	limit = min(limit, MaxTests)
	statuses := q.Statuses
	if len(statuses) == 0 {
		statuses = []model.TestStatus{model.TestFailed, model.TestFlaky}
	}

	var counted []*model.StepTests
	if q.StepID != 0 {
		counted, err = st.StepTestsOfStep(q.StepID)
	} else {
		counted, err = st.StepTestsOfPipeline(p.ID)
	}
	if err != nil {
		return nil, err
	}
	page := &TestsPage{PipelineID: p.ID, RepoID: p.RepoID, Steps: []StepTestsSummary{}, Results: []TestResultSummary{}}
	var stepIDs []int64
	repeats := 0
	for _, t := range counted {
		if len(stepIDs) == 0 || stepIDs[len(stepIDs)-1] != t.StepID {
			stepIDs = append(stepIDs, t.StepID)
		}
		s := StepTestsSummary{
			StepID: t.StepID, Framework: t.Framework, Total: t.Total, Passed: t.Passed, Failed: t.Failed, Flaky: t.Flaky,
			Skipped: t.Skipped, Disabled: t.Disabled, DurationMS: t.DurationMS, Truncated: t.Truncated,
			PassedUnlisted: t.PassedUnlisted,
		}
		page.Steps = append(page.Steps, s)
		page.Total.add(s)
		page.Total.leaveOut(t.Repeats)
		repeats += t.Repeats.Total() - t.Repeats.Passed
	}
	results, err := st.TestResultsFind(stepIDs, statuses, limit+repeats+1)
	if err != nil {
		return nil, err
	}
	results = slices.DeleteFunc(results, func(r *model.TestResult) bool { return r.Repeats })
	if len(results) > limit {
		results, page.More = results[:limit], true
	}
	for _, r := range results {
		page.Results = append(page.Results, TestResultSummary{
			StepID: r.StepID, Name: r.Name, Status: string(r.Status), Runs: r.Runs, DurationMS: r.DurationMS,
			Line: r.Line, Message: r.Message, Framework: r.Framework,
		})
	}
	return page, nil
}

const (
	// DefaultTestRuns are the runs of a test's history given by default.
	DefaultTestRuns = 20
	// MaxTestRuns are the most runs of a test's history given.
	MaxTestRuns = 100
)

// TestRunSummary is a run of a test in a step of the same name.
type TestRunSummary struct {
	StepID     int64 `json:"step_id"`
	PipelineID int64 `json:"pipeline_id"`
	// Number is the pipeline's.
	Number int64 `json:"number"`
	// Status is that of the test, failed if a subtest of it did; unknown
	// when the step's log does not tell whether it ran.
	Status string `json:"status"`
	Runs   int    `json:"runs,omitempty"`
	// Line is the line of the step's log of its failure or result, 0 for
	// one that passed.
	Line    int    `json:"line,omitempty"`
	Created string `json:"created_at"`
} //	@name	TestRunSummary

// TestHistoryPage is the history of a test: its runs in the steps of the
// repo named as the step and its workflow, the newest first, the step's
// own the first.
type TestHistoryPage struct {
	StepID     int64            `json:"step_id"`
	PipelineID int64            `json:"pipeline_id"`
	RepoID     int64            `json:"repo_id"`
	Name       string           `json:"name"`
	Framework  string           `json:"framework"`
	Runs       []TestRunSummary `json:"runs"`
} //	@name	TestHistoryPage

// maxFrameworkLen is the longest name of a framework, as step_tests keeps it.
const maxFrameworkLen = 20

// TestHistory is the history of the test of the name, of the framework
// (the step's first if none is given), up to the step, for a user who may
// read it; limit runs at most, DefaultTestRuns if 0.
func (s *Service) TestHistory(a *Access, stepID int64, name, framework string, limit int) (*TestHistoryPage, error) {
	if name == "" || len(name) > 255 {
		return nil, &Error{Kind: Invalid, Param: "name", Msg: "name: want a test's name, as tests give it"}
	}
	if len(framework) > maxFrameworkLen {
		return nil, &Error{Kind: Invalid, Param: "framework", Msg: "framework: want one tests ran by, as mtr"}
	}
	st := a.Store()
	step, err := st.StepGet(stepID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	p, err := st.GetPipeline(step.PipelineID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	if _, err := a.FindRepo(strconv.FormatInt(p.RepoID, 10)); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultTestRuns
	}
	limit = min(limit, MaxTestRuns)
	page := &TestHistoryPage{StepID: step.ID, PipelineID: p.ID, RepoID: p.RepoID, Name: name, Framework: framework, Runs: []TestRunSummary{}}
	counted, err := st.StepTestsOfStep(step.ID)
	if err != nil {
		return nil, err
	}
	// the step's tests of the framework, in the order of frameworks: they
	// carry the names of the step and its workflow the history is of
	var own *model.StepTests
	for _, t := range counted {
		if framework == "" || t.Framework == framework {
			own = t
			break
		}
	}
	if own == nil {
		// not read, no tests, or none of the framework: no history to tell
		return page, nil
	}
	page.Framework = own.Framework
	key := model.TestHistoryKey{
		RepoID: p.RepoID, StepID: step.ID, StepName: own.StepName, Workflow: own.Workflow,
		Framework: own.Framework, Name: name,
	}
	if own.Framework == testparse.GoTest {
		key.Subtests = name + "/"
		if pkg, test, _ := testparse.CutGoTest(name); test != "" {
			key.Package = pkg
		}
	}
	runs, err := st.TestHistory(key, limit)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		page.Runs = append(page.Runs, TestRunSummary{
			StepID: r.StepID, PipelineID: r.PipelineID, Number: r.Number, Status: string(r.Status), Runs: r.Runs,
			Line: r.Line, Created: TimeAt(r.Created),
		})
	}
	return page, nil
}
