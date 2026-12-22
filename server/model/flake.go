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
	"maps"
	"slices"
	"strconv"
	"strings"
)

// A flake is a step that failed on code it also passed on, before or after:
// another run of its workflow of the same BuiltCode, under the same conditions
// (FlakeRunKey). What did not end by itself, killed or canceled, neither failed
// nor passed.

const (
	// FlakesHistory names the Backfill that keeps the outcomes of the steps
	// of the FlakesHistoryDays before the first start.
	FlakesHistory     = "flakes-history"
	FlakesHistoryDays = 28
)

// FlakeOutcome is what a failure of a step was.
type FlakeOutcome string //	@name	FlakeOutcome

const (
	// FlakeOutcomeFlake is a failure on code the step passed on too.
	FlakeOutcomeFlake FlakeOutcome = "flake"
	// FlakeOutcomeReal is a failure on code the step never passed on: as far
	// as is known, as a later pass makes it a flake.
	FlakeOutcomeReal FlakeOutcome = "real"
	// FlakeOutcomeUnknown is a failure on code that is not known, so that no
	// other run tells what it was.
	FlakeOutcomeUnknown FlakeOutcome = "unknown"
)

// FlakeWorkflow is a run of a workflow that ended, whose steps are kept: its
// row is written with those of its steps, in one transaction, so that it is
// kept once. It outlives its pipeline, as what it tells of the other runs
// does. No old rows are deleted, on purpose, though the tables of the flakes
// take about as much as those of the steps, so twice as much in all: 9 million
// steps a year some 2.7 GB, indexes and all.
type FlakeWorkflow struct {
	WorkflowID int64 `xorm:"pk 'workflow_id'"`
	RepoID     int64 `xorm:"INDEX(flake_workflows_day) INDEX(flake_workflows_code) 'repo_id'"`
	// Day is the UTC day its pipeline was created, unix seconds.
	Day int64 `xorm:"INDEX(flake_workflows_day) 'day'"`
	// Manual: a user started its pipeline by hand.
	Manual bool `xorm:"INDEX(flake_workflows_day) 'manual'"`
	// NameHash is the hash of the name of the workflow.
	NameHash string `xorm:"INDEX(flake_workflows_day) VARCHAR(32) 'name_hash'"`
	// Verdicts are how many of its steps failed or passed.
	Verdicts int `xorm:"INDEX(flake_workflows_day) 'verdicts'"`
	// Known: Code, the BuiltCode, is known, and so are the conditions it ran
	// under.
	Known      bool   `xorm:"INDEX(flake_workflows_day) 'known'"`
	PipelineID int64  `xorm:"INDEX(flake_workflows_day) 'pipeline_id'"`
	Code       string `xorm:"INDEX(flake_workflows_code) VARCHAR(64) 'code'"`
	// KeyHash is the FlakeRunKey: the runs with the same one, on the same Code,
	// are compared.
	KeyHash string `xorm:"INDEX(flake_workflows_code) VARCHAR(32) 'key_hash'"`
	Number  int64  `xorm:"'number'"`
	// Parent is the number of the pipeline with the run of the workflow that
	// this one is a restart of, 0 if none.
	Parent      int64        `xorm:"'parent'"`
	Event       WebhookEvent `xorm:"VARCHAR(50) 'event'"`
	PullRequest string       `xorm:"VARCHAR(50) 'pull_request'"`
	Branch      string       `xorm:"VARCHAR(255) 'branch'"`
	Commit      string       `xorm:"VARCHAR(64) 'commit'"`
	Started     int64        `xorm:"'started'"`
	Finished    int64        `xorm:"'finished'"`
}

// TableName return database table name for xorm.
func (FlakeWorkflow) TableName() string { return "flake_workflows" }

// FlakeSeries is a step over its runs: by the names of its repo, its workflow
// with the matrix values, and its own.
type FlakeSeries struct {
	ID     int64 `xorm:"pk autoincr 'id'"`
	RepoID int64 `xorm:"UNIQUE(s) 'repo_id'"`
	// KeyHash is the hash of the names below: unique byte for byte on every
	// store, unlike the names.
	KeyHash  string            `xorm:"UNIQUE(s) VARCHAR(32) 'key_hash'"`
	Workflow string            `xorm:"TEXT 'workflow'"`
	Matrix   map[string]string `xorm:"json TEXT 'matrix'"`
	Step     string            `xorm:"TEXT 'step'"`
}

// TableName return database table name for xorm.
func (FlakeSeries) TableName() string { return "flake_series" }

// FlakeStep is a run of a step that failed or passed.
type FlakeStep struct {
	StepID     int64 `xorm:"pk 'step_id'"`
	SeriesID   int64 `xorm:"INDEX(flake_steps_day) INDEX(flake_steps_finished) 'series_id'"`
	Day        int64 `xorm:"INDEX(flake_steps_day) 'day'"`
	Manual     bool  `xorm:"INDEX(flake_steps_day) 'manual'"`
	Known      bool  `xorm:"INDEX(flake_steps_day) 'known'"`
	Failed     bool  `xorm:"'failed'"`
	WorkflowID int64 `xorm:"INDEX 'workflow_id'"`
	RepoID     int64 `xorm:"'repo_id'"`
	Finished   int64 `xorm:"INDEX(flake_steps_finished) 'finished'"`
	DurationS  int64 `xorm:"'duration_s'"`

	Series *FlakeSeries `xorm:"-"`
}

// TableName return database table name for xorm.
func (FlakeStep) TableName() string { return "flake_steps" }

// FlakeVerdict is what the runs of a step on the same code tell of one that
// failed.
type FlakeVerdict struct {
	Outcome FlakeOutcome `xorm:"INDEX(flake_failures_repo) VARCHAR(16) 'outcome'"`
	// PassedStepID is the step that passed on the code, in the pipeline
	// PassedPipelineID: the first one after it, else the last before.
	PassedStepID     int64 `xorm:"'passed_step_id'"`
	PassedPipelineID int64 `xorm:"'passed_pipeline_id'"`
	PassedNumber     int64 `xorm:"'passed_number'"`
	// PassedFinished is when it passed, unix seconds.
	PassedFinished int64 `xorm:"'passed_finished'"`
	// LostS is how long the restarts of its workflow ran that only chased
	// flakes, in seconds: the same of each step that failed in that run.
	LostS int64 `xorm:"'lost_s'"`
}

// FlakeFailure is a run of a step that failed.
type FlakeFailure struct {
	StepID       int64 `xorm:"pk 'step_id'"`
	RepoID       int64 `xorm:"INDEX(flake_failures_repo) 'repo_id'"`
	FlakeVerdict `xorm:"extends"`
	Day          int64        `xorm:"INDEX(flake_failures_repo) INDEX(flake_failures_series) 'day'"`
	Manual       bool         `xorm:"INDEX(flake_failures_repo) 'manual'"`
	SeriesID     int64        `xorm:"INDEX(flake_failures_repo) INDEX(flake_failures_series) 'series_id'"`
	WorkflowID   int64        `xorm:"INDEX 'workflow_id'"`
	PipelineID   int64        `xorm:"'pipeline_id'"`
	Number       int64        `xorm:"'number'"`
	Event        WebhookEvent `xorm:"VARCHAR(50) 'event'"`
	PullRequest  string       `xorm:"VARCHAR(50) 'pull_request'"`
	Branch       string       `xorm:"VARCHAR(255) 'branch'"`
	Commit       string       `xorm:"VARCHAR(64) 'commit'"`
	// Finished is when it failed, unix seconds.
	Finished int64 `xorm:"'finished'"`
}

// TableName return database table name for xorm.
func (FlakeFailure) TableName() string { return "flake_failures" }

// FlakeDay sums the runs of a step on a day.
type FlakeDay struct {
	SeriesID int64 `xorm:"pk 'series_id'"`
	Day      int64 `xorm:"pk 'day'"`
	Manual   bool  `xorm:"pk 'manual'"`
	RepoID   int64 `xorm:"'repo_id'"`
	// Runs failed or passed on code that is known: Flakes and Real of them
	// failed. UnknownRuns are those on other code, UnknownFailures of them
	// failed.
	Runs            int64 `xorm:"'runs'"`
	Flakes          int64 `xorm:"'flakes'"`
	Real            int64 `xorm:"'real_failures'"`
	UnknownRuns     int64 `xorm:"'unknown_runs'"`
	UnknownFailures int64 `xorm:"'unknown_failures'"`
}

// TableName return database table name for xorm.
func (FlakeDay) TableName() string { return "flake_days" }

// FlakeRepoDay sums what ran in a repo on a day with a step that failed or
// passed: in all, or of a workflow.
type FlakeRepoDay struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	// NameHash is the hash of the name of the workflow, "" for the row of all.
	NameHash string `xorm:"pk VARCHAR(32) 'name_hash'"`
	Day      int64  `xorm:"pk 'day'"`
	Manual   bool   `xorm:"pk 'manual'"`
	// The Known ones are those whose code is known, of a pipeline that of one
	// of its workflows.
	Pipelines      int64 `xorm:"'pipelines'"`
	PipelinesKnown int64 `xorm:"'pipelines_known'"`
	Workflows      int64 `xorm:"'workflows'"`
	WorkflowsKnown int64 `xorm:"'workflows_known'"`
}

// TableName return database table name for xorm.
func (FlakeRepoDay) TableName() string { return "flake_repo_days" }

// FlakeCode is code that was built in a repo, by any workflow or by one.
type FlakeCode struct {
	RepoID   int64  `xorm:"pk 'repo_id'"`
	NameHash string `xorm:"pk VARCHAR(32) 'name_hash'"`
	Code     string `xorm:"pk VARCHAR(64) 'code'"`
	// LastDay is the last day it was built on, AutoDay the last one not by
	// hand, 0 if none.
	LastDay int64 `xorm:"'last_day'"`
	AutoDay int64 `xorm:"'auto_day'"`
	// Rerun: a workflow ran more than once on it, so that a flake could show.
	Rerun bool `xorm:"'rerun'"`
}

// TableName return database table name for xorm.
func (FlakeCode) TableName() string { return "flake_codes" }

// FlakeLeft counts the pipelines of a repo created on a day that ended and of
// which a workflow is not kept, as they were when last looked for.
type FlakeLeft struct {
	RepoID    int64 `xorm:"pk 'repo_id'"`
	Day       int64 `xorm:"pk 'day'"`
	Pipelines int64 `xorm:"'pipelines'"`
}

// TableName return database table name for xorm.
func (FlakeLeft) TableName() string { return "flake_left" }

// FlakeOther counts the failures of a step that were no flakes, of an outcome.
type FlakeOther struct {
	SeriesID int64        `xorm:"'series_id'"`
	Outcome  FlakeOutcome `xorm:"'outcome'"`
	Failures int64        `xorm:"'failures'"`
}

// FlakeFailuresQuery asks for the failures of a step of the days From, up to
// but not To: at most Limit, all when 0.
type FlakeFailuresQuery struct {
	SeriesID int64
	From, To int64
	// Manual: those of the pipelines started by hand too.
	Manual bool
	// Outcome is the only one asked for, "" for any.
	Outcome FlakeOutcome
	// BeforeFinished and BeforeStepID are those of the last failure told: the
	// ones before it are asked for. None when BeforeStepID is 0.
	BeforeFinished int64
	BeforeStepID   int64
	Limit          int
}

// FlakeRunAt is which of the runs of its step on its code, under its conditions,
// one was, from 1 by when they started, and how many there are.
type FlakeRunAt struct {
	Run  int `xorm:"'nth'"`
	Runs int `xorm:"'runs'"`
}

// FlakeStepRun is a run of a step, with the pipeline it ran in.
type FlakeStepRun struct {
	StepID     int64 `xorm:"'step_id'"`
	Finished   int64 `xorm:"'finished'"`
	DurationS  int64 `xorm:"'duration_s'"`
	Known      bool  `xorm:"'known'"`
	PipelineID int64 `xorm:"'pipeline_id'"`
	Number     int64 `xorm:"'number'"`
	// Outcome is "" of one that passed.
	Outcome FlakeOutcome `xorm:"'outcome'"`
}

// FlakeNameHash is the NameHash of a workflow.
func FlakeNameHash(workflow string) string { return statsHash(workflow) }

// FlakeKeyHash is the hash of a workflow with the values of its matrix, or of
// a step of it: each quoted, so that no name can pass for two.
func FlakeKeyHash(workflow string, matrix map[string]string, step ...string) string {
	names := []string{strconv.Quote(workflow)}
	for _, k := range slices.Sorted(maps.Keys(matrix)) {
		names = append(names, strconv.Quote(k)+"="+strconv.Quote(matrix[k]))
	}
	for _, name := range step {
		names = append(names, "step "+strconv.Quote(name))
	}
	return statsHash(strings.Join(names, " "))
}

// FlakeRunKey is the KeyHash of a run of a workflow with the values of its
// matrix, under the conditions told: any text that two runs share only if
// nobody changed what they were asked to do.
func FlakeRunKey(workflow string, matrix map[string]string, conditions string) string {
	return statsHash(FlakeKeyHash(workflow, matrix) + " " + strconv.Quote(conditions))
}

// FlakeRun is a run of a workflow with those of its steps that failed or
// passed.
type FlakeRun struct {
	Workflow *FlakeWorkflow
	Steps    []*FlakeStep
}
