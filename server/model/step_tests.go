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

package model

import (
	"hash/fnv"

	"xorm.io/xorm/schemas"
)

// StepTests are the tests a framework ran in a step, as its log tells
// them: counted, the durations of those that passed kept together, and a
// TestResult of each that did not pass. A step has one of each framework
// its log told results of; read again, they are replaced; a step that ran
// no tests has none.
type StepTests struct {
	StepID     int64 `xorm:"pk 'step_id'"`
	PipelineID int64 `xorm:"INDEX 'pipeline_id'"`
	RepoID     int64 `xorm:"'repo_id'"`
	// Framework names what ran them: mtr, gotest, ...
	Framework string `xorm:"pk VARCHAR(20) 'framework'"`
	// StepName and Workflow are those of the step when it was read: the
	// history of a test is that of the steps of the same names.
	StepName string `xorm:"VARCHAR(255) 'step_name'"`
	Workflow string `xorm:"VARCHAR(255) 'workflow'"`
	Total    int    `xorm:"'total'"`
	Passed   int    `xorm:"'passed'"`
	Failed   int    `xorm:"'failed'"`
	Flaky    int    `xorm:"'flaky'"`
	Skipped  int    `xorm:"'skipped'"`
	Disabled int    `xorm:"'disabled'"`
	// DurationMS sums the durations told, in milliseconds.
	DurationMS int64 `xorm:"'duration_ms'"`
	// Durations are those of the tests that passed, JSON: {"name": ms}.
	Durations []byte `xorm:"LONGBLOB 'durations'"`
	// PassedNames has a TestNameHash of each test that passed, and of the
	// groups it is in: the history of a test is found by it, without the
	// names. Null of a step read before it was kept.
	PassedNames []byte `xorm:"LONGBLOB 'passed_names'"`
	// PassedNamesCut tells that more tests, or groups, passed than
	// PassedNames has: one it does not have may have passed.
	PassedNamesCut bool `xorm:"'passed_names_cut'"`
	// Truncated tells that the log had more tests than were kept.
	Truncated bool `xorm:"'truncated'"`
	// PassedUnlisted tells that the log does not list all the tests that
	// passed or were skipped, as go test without -v: the counts are of
	// those it lists.
	PassedUnlisted bool `xorm:"'passed_unlisted'"`
	// Repeats counts those of the tests that a sum with the other frameworks of
	// the step leaves out: see TestResult.Repeats.
	Repeats TestCounts `xorm:"json TEXT 'repeats'"`
	// Created is when they were read, unix seconds.
	Created int64 `xorm:"'created'"`
}

// TestCounts are tests counted by status, and the sum of their durations.
type TestCounts struct {
	Passed     int   `json:"passed,omitempty"`
	Failed     int   `json:"failed,omitempty"`
	Flaky      int   `json:"flaky,omitempty"`
	Skipped    int   `json:"skipped,omitempty"`
	Disabled   int   `json:"disabled,omitempty"`
	DurationMS int64 `json:"duration_ms,omitempty"`
}

// Total is how many tests were counted.
func (c TestCounts) Total() int {
	return c.Passed + c.Failed + c.Flaky + c.Skipped + c.Disabled
}

// TableName return database table name for xorm.
func (StepTests) TableName() string {
	return "step_tests"
}

// TableIndices gives the index the history of a test is read by: the
// steps of the same names in a repo, the newest first, read to the limit.
func (StepTests) TableIndices() []*schemas.Index {
	idx := schemas.NewIndex("step_tests_history", schemas.IndexType)
	idx.AddColumn("repo_id", "framework", "step_name", "workflow", "step_id")
	return []*schemas.Index{idx}
}

// TestNameHash is what PassedNames has of a test: 8 bytes.
func TestNameHash(name string) []byte {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return h.Sum(nil)
}

// TestStatus is how a test ended.
type TestStatus string

const (
	TestPassed   TestStatus = "passed"
	TestFailed   TestStatus = "failed"
	TestFlaky    TestStatus = "flaky"
	TestSkipped  TestStatus = "skipped"
	TestDisabled TestStatus = "disabled"
	// TestUnknown is of a TestRun alone: the step's log does not tell
	// whether the test ran.
	TestUnknown TestStatus = "unknown"
)

// TestStatusesKept are the statuses of the tests a TestResult is kept of:
// all but passed.
var TestStatusesKept = []TestStatus{TestFailed, TestFlaky, TestSkipped, TestDisabled}

// TestResult is a test of a step that did not pass: failed, flaky, skipped
// or disabled. Tests that passed are only counted, in StepTests.
type TestResult struct {
	ID         int64 `xorm:"pk autoincr 'id'"`
	StepID     int64 `xorm:"INDEX 'step_id'"`
	PipelineID int64 `xorm:"INDEX 'pipeline_id'"`
	// RepoID and Name find the history of a test.
	RepoID int64 `xorm:"INDEX(test_result_name) 'repo_id'"`
	// Name is the test with its combination: "main.xa 'innodb'".
	Name   string     `xorm:"INDEX(test_result_name) VARCHAR(255) 'name'"`
	Status TestStatus `xorm:"VARCHAR(10) 'status'"`
	// Runs are the times it ran, its retries among them.
	Runs int `xorm:"'runs'"`
	// DurationMS is how long its last run that passed took.
	DurationMS int64 `xorm:"'duration_ms'"`
	// Line is the line of the log of its first failure, or of its result.
	Line int `xorm:"'line'"`
	// Message tells why it failed or did not run, if the log says.
	Message string `xorm:"VARCHAR(255) 'message'"`
	// Framework is that of the StepTests the result is of.
	Framework string `xorm:"VARCHAR(20) 'framework'"`
	// Repeats tells that the test of ctest is a program whose own tests, of
	// gtest, tell the same.
	Repeats bool `xorm:"NOT NULL DEFAULT false 'repeats'"`
}

// TableName return database table name for xorm.
func (TestResult) TableName() string {
	return "test_results"
}

// TestHistoryKey finds the history of a test: the steps of a repo named as
// a step and its workflow, of a framework, up to the step.
type TestHistoryKey struct {
	RepoID    int64
	StepID    int64
	StepName  string
	Workflow  string
	Framework string
	Name      string
	// Subtests is what the names of its subtests start with, if the
	// framework has them: one of them failed, it failed.
	Subtests string
	// Package is the result its package has if it failed whole, if the
	// framework has them: the test did not run then.
	Package string
}

// TestRun is a run of a test in a step of the same name: its history.
type TestRun struct {
	StepID     int64
	PipelineID int64
	Number     int64
	// Status is TestPassed when the step has no result of the test and
	// tells that it passed, TestUnknown when it does not tell: its package
	// failed whole, or the log lists only the tests that failed.
	Status TestStatus
	Runs   int
	Line   int
	// Created is when the step's tests were read, unix seconds.
	Created int64
}
