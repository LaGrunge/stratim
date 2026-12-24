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

//go:build test

package view

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

func TestTests(t *testing.T) {
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(t, s.CreateUser(user))
	repo := func(name string, pull bool) *model.Repo {
		r := &model.Repo{
			UserID: user.ID, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name,
			IsActive: true, ForgeVisibility: model.VisibilityPrivate, Branch: "main",
		}
		require.NoError(t, s.CreateRepo(r))
		require.NoError(t, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: r.ID, Pull: pull, Synced: time.Now().Unix()}))
		return r
	}
	mine, denied := repo("mine", true), repo("denied", false)
	pipelineOf := func(r *model.Repo) (*model.Pipeline, *model.Step, *model.Step) {
		p := &model.Pipeline{RepoID: r.ID, Status: model.StatusFailure}
		a := &model.Step{UUID: r.Name + "a", PID: 1, Name: "mtr", State: model.StatusFailure}
		b := &model.Step{UUID: r.Name + "b", PID: 2, Name: "unit", State: model.StatusSuccess}
		require.NoError(t, s.CreatePipeline(p, a, b))
		return p, a, b
	}
	p, mtr, unit := pipelineOf(mine)
	other, otherStep, _ := pipelineOf(denied)
	var results []*model.TestResult
	for i := range 1100 {
		results = append(results, &model.TestResult{PipelineID: p.ID, RepoID: mine.ID, Name: fmt.Sprintf("main.t%03d", i), Status: model.TestFailed, Line: i + 1})
	}
	results = append(results,
		&model.TestResult{PipelineID: p.ID, RepoID: mine.ID, Name: "main.flaky", Status: model.TestFlaky, Runs: 2, Line: 500},
		&model.TestResult{PipelineID: p.ID, RepoID: mine.ID, Name: "main.big", Status: model.TestSkipped, Line: 501, Message: "Need --big-test"})
	require.NoError(t, errOf(s.StepTestsSave(t.Context(), mtr.ID, 1,
		[]*model.StepTests{{PipelineID: p.ID, RepoID: mine.ID, Framework: "mtr", Total: 1500, Passed: 398, Failed: 1100, Flaky: 1, Skipped: 1}}, results)))
	require.NoError(t, errOf(s.StepTestsSave(t.Context(), unit.ID, 1,
		[]*model.StepTests{{PipelineID: p.ID, RepoID: mine.ID, Framework: "gotest", Total: 3, Passed: 3, PassedUnlisted: true}}, nil)))
	require.NoError(t, errOf(s.StepTestsSave(t.Context(), otherStep.ID, 1,
		[]*model.StepTests{{PipelineID: other.ID, RepoID: denied.ID, Framework: "mtr", Total: 1, Failed: 1}},
		[]*model.TestResult{{PipelineID: other.ID, RepoID: denied.ID, Name: "secret", Status: model.TestFailed}})))

	svc := &Service{}
	a := NewAccess(s, Principal{User: user})

	page, err := svc.Tests(a, TestsQuery{PipelineID: p.ID})
	require.NoError(t, err)
	assert.Len(t, page.Steps, 2)
	assert.Len(t, page.Results, DefaultTests)
	assert.True(t, page.More)
	assert.Equal(t, "main.t000", page.Results[0].Name, "in the order of the log")
	assert.Equal(t, TestCounts{Total: 1503, Passed: 401, Failed: 1100, Flaky: 1, Skipped: 1, PassedUnlisted: true}, page.Total, "of the steps summed")
	assert.Equal(t, []bool{false, true}, []bool{page.Steps[0].PassedUnlisted, page.Steps[1].PassedUnlisted})

	page, err = svc.Tests(a, TestsQuery{PipelineID: p.ID, Statuses: []model.TestStatus{model.TestFlaky, model.TestSkipped}})
	require.NoError(t, err)
	require.Len(t, page.Results, 2)
	assert.False(t, page.More)
	assert.Equal(t, TestResultSummary{StepID: mtr.ID, Name: "main.flaky", Status: "flaky", Runs: 2, Line: 500}, page.Results[0])

	page, err = svc.Tests(a, TestsQuery{StepID: unit.ID})
	require.NoError(t, err)
	require.Len(t, page.Steps, 1, "the step's alone")
	assert.Equal(t, 3, page.Steps[0].Passed)
	assert.Empty(t, page.Results)
	assert.NotNil(t, page.Results, "an empty list, not null")

	page, err = svc.Tests(a, TestsQuery{PipelineID: p.ID, Limit: 5000})
	require.NoError(t, err)
	assert.Len(t, page.Results, MaxTests, "the limit at most MaxTests")
	assert.True(t, page.More)

	page, err = svc.Tests(a, TestsQuery{StepID: mtr.ID, Statuses: []model.TestStatus{model.TestFlaky, model.TestSkipped}, Limit: 2})
	require.NoError(t, err)
	assert.Len(t, page.Results, 2)
	assert.False(t, page.More, "as many as the limit: no more")

	for _, q := range []TestsQuery{{PipelineID: other.ID}, {StepID: otherStep.ID}, {PipelineID: 9999}, {StepID: 9999}} {
		_, err = svc.Tests(a, q)
		assert.True(t, errors.Is(err, ErrNotFound), "%+v: %v", q, err)
	}
}

func TestParseTestStatuses(t *testing.T) {
	got, err := ParseTestStatuses("")
	require.NoError(t, err)
	assert.Nil(t, got)
	got, err = ParseTestStatuses("all")
	require.NoError(t, err)
	assert.Len(t, got, 4)
	got, err = ParseTestStatuses("skipped, failed,skipped")
	require.NoError(t, err)
	assert.Equal(t, []model.TestStatus{model.TestSkipped, model.TestFailed}, got)
	for _, bad := range []string{"passed", "failed,", "FAILED"} {
		_, err = ParseTestStatuses(bad)
		assert.Error(t, err, bad)
	}
}

// The history of a test: the limit clamped, the step's first framework or
// the one asked for, none of a step that has no tests.
func TestTestHistory(t *testing.T) {
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(t, s.CreateUser(user))
	r := &model.Repo{
		UserID: user.ID, ForgeRemoteID: "r", Owner: "o", Name: "r", FullName: "o/r",
		IsActive: true, ForgeVisibility: model.VisibilityPrivate, Branch: "main",
	}
	require.NoError(t, s.CreateRepo(r))
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: r.ID, Pull: true, Synced: time.Now().Unix()}))
	var last *model.Step
	for i := range MaxTestRuns + 5 {
		p := &model.Pipeline{RepoID: r.ID, Status: model.StatusFailure}
		st := &model.Step{UUID: fmt.Sprint("s", i), PID: 1, Name: "mtr", State: model.StatusFailure}
		require.NoError(t, s.CreatePipeline(p, st))
		require.NoError(t, errOf(s.StepTestsSave(t.Context(), st.ID, 1, []*model.StepTests{
			{PipelineID: p.ID, RepoID: r.ID, Framework: "mtr", Total: 1, Failed: 1},
			{PipelineID: p.ID, RepoID: r.ID, Framework: "gtest", Total: 1, Passed: 1},
		}, []*model.TestResult{{PipelineID: p.ID, RepoID: r.ID, Name: "main.a", Status: model.TestFailed, Framework: "mtr"}})))
		last = st
	}
	p := &model.Pipeline{RepoID: r.ID, Status: model.StatusSuccess}
	unread := &model.Step{UUID: "unread", PID: 1, Name: "mtr", State: model.StatusSuccess}
	require.NoError(t, s.CreatePipeline(p, unread))

	svc := &Service{}
	a := NewAccess(s, Principal{User: user})
	page, err := svc.TestHistory(a, last.ID, "main.a", "", 0)
	require.NoError(t, err)
	assert.Equal(t, "gtest", page.Framework, "the step's first framework")
	assert.Len(t, page.Runs, DefaultTestRuns)
	assert.Equal(t, "passed", page.Runs[0].Status, "of gtest, not mtr's result of the same name")

	page, err = svc.TestHistory(a, last.ID, "main.a", "mtr", MaxTestRuns+1)
	require.NoError(t, err)
	assert.Equal(t, "mtr", page.Framework)
	assert.Len(t, page.Runs, MaxTestRuns, "the limit at most MaxTestRuns")
	assert.Equal(t, "failed", page.Runs[0].Status)
	assert.Equal(t, last.ID, page.Runs[0].StepID, "the step's own the first")

	// of go test: a failed subtest, and a package that failed whole
	for i, name := range []string{"ci/a.TestA/x", "ci/a"} {
		p := &model.Pipeline{RepoID: r.ID, Status: model.StatusFailure}
		last = &model.Step{UUID: fmt.Sprint("go", i), PID: 1, Name: "unit", State: model.StatusFailure}
		require.NoError(t, s.CreatePipeline(p, last))
		require.NoError(t, errOf(s.StepTestsSave(t.Context(), last.ID, 1,
			[]*model.StepTests{{PipelineID: p.ID, RepoID: r.ID, Framework: "gotest", Total: 1, Failed: 1}},
			[]*model.TestResult{{PipelineID: p.ID, RepoID: r.ID, Name: name, Status: model.TestFailed, Framework: "gotest"}})))
	}
	page, err = svc.TestHistory(a, last.ID, "ci/a.TestA", "", 0)
	require.NoError(t, err)
	require.Len(t, page.Runs, 2)
	assert.Equal(t, []string{"unknown", "failed"}, []string{page.Runs[0].Status, page.Runs[1].Status})
	page, err = svc.TestHistory(a, last.ID, "ci/a", "", 0)
	require.NoError(t, err)
	assert.Equal(t, "failed", page.Runs[0].Status)

	page, err = svc.TestHistory(a, unread.ID, "main.a", "", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Framework)
	assert.NotNil(t, page.Runs)
	assert.Empty(t, page.Runs, "a step whose tests were not read")
}

// errOf is the error of a call that also tells whether it wrote.
func errOf(_ bool, err error) error { return err }

// A test of ctest whose program told the same of its own tests is counted
// once, and listed once.
func TestTestsOfTwoFrameworks(t *testing.T) {
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(t, s.CreateUser(user))
	r := &model.Repo{UserID: user.ID, ForgeRemoteID: "r", Owner: "o", Name: "r", FullName: "o/r", IsActive: true, Branch: "main"}
	require.NoError(t, s.CreateRepo(r))
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: r.ID, Pull: true, Synced: time.Now().Unix()}))
	p := &model.Pipeline{RepoID: r.ID, Status: model.StatusFailure}
	step := &model.Step{UUID: "a", PID: 1, Name: "ctest", State: model.StatusFailure}
	require.NoError(t, s.CreatePipeline(p, step))
	result := func(framework, name string, line int, repeats bool) *model.TestResult {
		return &model.TestResult{PipelineID: p.ID, RepoID: r.ID, Framework: framework, Name: name, Status: model.TestFailed, Line: line, Repeats: repeats}
	}
	require.NoError(t, errOf(s.StepTestsSave(t.Context(), step.ID, 1, []*model.StepTests{
		{PipelineID: p.ID, RepoID: r.ID, Framework: "gtest", Total: 20, Passed: 18, Failed: 2, DurationMS: 100},
		{
			PipelineID: p.ID, RepoID: r.ID, Framework: "ctest", Total: 21, Passed: 18, Failed: 3, DurationMS: 150,
			Repeats: model.TestCounts{Passed: 18, Failed: 2, DurationMS: 120},
		},
	}, []*model.TestResult{
		result("gtest", "A.One", 1, false), result("ctest", "A.One", 2, true),
		result("gtest", "A.Two", 3, false), result("ctest", "A.Two", 4, true),
		result("ctest", "script", 5, false),
	})))

	a := NewAccess(s, Principal{User: user})
	page, err := (&Service{}).Tests(a, TestsQuery{StepID: step.ID, Limit: 3})
	require.NoError(t, err)
	assert.Equal(t, TestCounts{Total: 21, Passed: 18, Failed: 3, DurationMS: 130}, page.Total)
	assert.False(t, page.More, "those left out are no more to ask for")
	names := make([]string, 0, len(page.Results))
	for _, res := range page.Results {
		names = append(names, res.Framework+" "+res.Name)
	}
	assert.Equal(t, []string{"gtest A.One", "gtest A.Two", "ctest script"}, names)
	page, err = (&Service{}).Tests(a, TestsQuery{StepID: step.ID, Limit: 2})
	require.NoError(t, err)
	assert.Len(t, page.Results, 2)
	assert.True(t, page.More)
}
