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

import "go.woodpecker-ci.org/woodpecker/v3/server/model"

// FlakesRange are the days the flakes are of: UTC days, up to today, which is
// not over. A failure is of the day its pipeline was created, once its
// workflow ended.
type FlakesRange struct {
	DaysRange
	// UncountedPipelines are those of the days since CountedSince that ended,
	// and of which a workflow is not counted yet, or could not be: as last
	// looked for, each hour. Unless it is 0 there may be more flakes.
	UncountedPipelines int64 `json:"uncounted_pipelines"`
	// Manual tells that the pipelines started by hand are told too.
	Manual bool `json:"manual"`
} //	@name	FlakesRange

// FlakesTotal is what all days of the range have, as far as they are counted.
type FlakesTotal struct {
	// Flakes are the failures of steps on code the step passed on too.
	Flakes int64 `json:"flakes"`
	// FlakesDay are the flakes of each day, the oldest first: null of the days
	// before counted_since.
	FlakesDay []*int64 `extensions:"x-nullable-items" json:"flakes_day"`
	// Real are the failures on code the step never passed on.
	Real int64 `json:"real"`
	// UnknownFailures are those on code that is not known: any may be a flake.
	UnknownFailures int64 `json:"unknown_failures"`
	// WorkflowRuns are the runs of workflows with a step that failed or passed,
	// WorkflowRunsKnown those of them whose code is known: only in those a
	// flake can be told.
	WorkflowRuns      int64 `json:"workflow_runs"`
	WorkflowRunsKnown int64 `json:"workflow_runs_known"`
	// PipelinesDay are the pipelines of each day with a step that failed or
	// passed, PipelinesKnownDay those of them with a workflow whose code is
	// known, the oldest day first: null of the days before counted_since. On a
	// day without one known, no flake can be told.
	PipelinesDay      []*int64 `extensions:"x-nullable-items" json:"pipelines_day"`
	PipelinesKnownDay []*int64 `extensions:"x-nullable-items" json:"pipelines_known_day"`
	// Commits are the different commits built, with what they check out, as
	// far as known; CommitsRerun those of them a workflow ran more than once
	// on: only on those a flake shows.
	Commits      int64 `json:"commits"`
	CommitsRerun int64 `json:"commits_rerun"`
} //	@name	FlakesTotal

// FlakesWeek are the flakes of steps in a week, of 7 days up to the last one: its numbers are null
// until all of it is counted.
type FlakesWeek struct {
	From string `json:"from"`
	// Flakes are the failures of steps that were flakes.
	Flakes *int64 `extensions:"x-nullable" json:"flakes"`
	// Pipelines are those with a step that failed or passed, PipelinesKnown
	// those of them with a workflow whose code is known, and PipelinesHit
	// those of these with a flake.
	Pipelines      *int64 `extensions:"x-nullable" json:"pipelines"`
	PipelinesKnown *int64 `extensions:"x-nullable" json:"pipelines_known"`
	PipelinesHit   *int64 `extensions:"x-nullable" json:"pipelines_hit"`
	// PullsHit are the pull requests with a flake.
	PullsHit *int64 `extensions:"x-nullable" json:"pulls_hit"`
	// LostS is how long the restarts of workflows ran on agents that only
	// chased flakes, in seconds: each once, on the day of what it restarted.
	// One that ran a workflow again that did not fail is not in it.
	LostS *int64 `extensions:"x-nullable" json:"lost_s"`
} //	@name	FlakesWeek

// FlakyStep is a step of a workflow over its runs in the range.
type FlakyStep struct {
	// ID names it: /api/v2/flakes/steps/{id}.
	ID       int64  `json:"id"`
	RepoID   int64  `json:"repo_id"`
	Repo     string `json:"repo"`
	Workflow string `json:"workflow"`
	// Matrix are the values of the workflow, if it is one of a matrix.
	Matrix map[string]string `json:"matrix,omitempty"`
	Name   string            `json:"name"`
	// Runs are those that failed or passed on code that is known: Flakes of
	// them failed on code it passed on too, Real on code it never passed on.
	Runs   int64 `json:"runs"`
	Flakes int64 `json:"flakes"`
	Real   int64 `json:"real"`
	// UnknownRuns are those on code that is not known, UnknownFailures of them
	// failed.
	UnknownRuns     int64 `json:"unknown_runs"`
	UnknownFailures int64 `json:"unknown_failures"`
	// PullsHit are the pull requests with a flake of it.
	PullsHit int64 `json:"pulls_hit"`
	// LostS is how long the restarts of its workflow ran that only chased
	// flakes, one of it among them, in seconds. A restart that chased those of
	// two steps is told by both.
	LostS int64 `json:"lost_s"`
	// LastFlakeAt is when it last flaked.
	LastFlakeAt string `json:"last_flake_at,omitempty"`
	// The same by day, the oldest first: null of the days before counted_since,
	// though what is counted of them so far is in the sums.
	RunsDay        []*int64 `extensions:"x-nullable-items" json:"runs_day"`
	FlakesDay      []*int64 `extensions:"x-nullable-items" json:"flakes_day"`
	RealDay        []*int64 `extensions:"x-nullable-items" json:"real_day"`
	UnknownRunsDay []*int64 `extensions:"x-nullable-items" json:"unknown_runs_day"`
} //	@name	FlakyStep

// FailedStep is a step that failed in the range and never flaked.
type FailedStep struct {
	ID              int64             `json:"id"`
	RepoID          int64             `json:"repo_id"`
	Repo            string            `json:"repo"`
	Workflow        string            `json:"workflow"`
	Matrix          map[string]string `json:"matrix,omitempty"`
	Name            string            `json:"name"`
	Real            int64             `json:"real"`
	UnknownFailures int64             `json:"unknown_failures"`
} //	@name	FailedStep

// FlakeRunRef is a run of a step in a pipeline.
type FlakeRunRef struct {
	StepID         int64 `json:"step_id"`
	PipelineID     int64 `json:"pipeline_id"`
	PipelineNumber int64 `json:"pipeline_number"`
	// Deleted: its pipeline was deleted, its log with it.
	Deleted bool `json:"deleted,omitempty"`
	// URL is the page of its log on this server, at the line of the cause if
	// that is told; left out of one deleted.
	URL string `json:"url,omitempty"`
} //	@name	FlakeRunRef

// FlakeFailureView is a failure of a step.
type FlakeFailureView struct {
	// FlakyStepID is the id of the FlakyStep.
	FlakyStepID int64  `json:"flaky_step_id"`
	RepoID      int64  `json:"repo_id"`
	Repo        string `json:"repo"`
	Workflow    string `json:"workflow"`
	// Matrix are the values of the workflow, if it is one of a matrix.
	Matrix map[string]string `json:"matrix,omitempty"`
	// Name is that of the step.
	Name string `json:"name"`
	// Outcome is flake, real or unknown: a real failure becomes a flake once
	// the step passes on its code.
	Outcome     string `json:"outcome"`
	FailedAt    string `json:"failed_at"`
	Trigger     string `json:"trigger"`
	PullRequest string `json:"pull_request,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Commit      string `json:"commit"`
	// Run is which of the Runs of the step on this code it was, from 1; left
	// out when the code is not known.
	Run    int         `json:"run,omitempty"`
	Runs   int         `json:"runs,omitempty"`
	Failed FlakeRunRef `json:"failed"`
	// Passed is the run that passed on the code: the first one after it, else
	// the last before. Only of a flake.
	Passed *FlakeRunRef `json:"passed,omitempty"`
	// PassedAt is when that one passed.
	PassedAt string `json:"passed_at,omitempty"`
	// Cause is the first cause found in its log, where the causes are told:
	// left out if none was found.
	Cause *CauseView `json:"cause,omitempty"`
} //	@name	FlakeFailure

// FlakesAsked is the step of a pipeline asked for: what is known of its
// failure, and of the step over its runs.
type FlakesAsked struct {
	StepID int64 `json:"step_id"`
	// KnownFlake tells that the step flaked in the range: in this run or in
	// others.
	KnownFlake bool `json:"known_flake"`
	// FlakyStepID is the id of the FlakyStep, left out if no run of it is
	// counted.
	FlakyStepID int64             `json:"flaky_step_id,omitempty"`
	RepoID      int64             `json:"repo_id"`
	Repo        string            `json:"repo"`
	Workflow    string            `json:"workflow"`
	Matrix      map[string]string `json:"matrix,omitempty"`
	Name        string            `json:"name"`
	// Failure is the failure of this run of the step: left out if it passed,
	// if it neither failed nor passed, and until its workflow ended and is
	// counted.
	Failure *FlakeFailureView `json:"failure,omitempty"`
} //	@name	FlakesAsked

// FlakesReport is which steps of repos flaked.
type FlakesReport struct {
	FlakesRange
	// Asked is the step of a pipeline asked for: the flakes, the failures and
	// the steps are then those of this step alone, and the rest that of its
	// workflow.
	Asked *FlakesAsked `json:"asked,omitempty"`
	Total FlakesTotal  `json:"total"`
	// Weeks are those of the range, the oldest first.
	Weeks []FlakesWeek `json:"weeks"`
	// Steps are those that flaked, the most flakes first, MaxFlakySteps at
	// most of the StepsTotal.
	Steps      []FlakyStep `json:"steps"`
	StepsTotal int         `json:"steps_total"`
	// NeverFlaked are those that failed and never flaked, those that failed
	// most first, MaxFlakySteps at most of the NeverFlakedTotal.
	NeverFlaked      []FailedStep `json:"never_flaked"`
	NeverFlakedTotal int          `json:"never_flaked_total"`
	// Latest are the last flakes, without their causes.
	Latest []FlakeFailureView `json:"latest"`
	// Workflows are the names of the workflows with a step that failed, of any
	// workflow asked for.
	Workflows []string `json:"workflows"`
} //	@name	FlakesReport

// ETag tells whether the report changed.
func (r *FlakesReport) ETag() string { return ETagOf(r) }

// FlakeStepRunView is a run of a step.
type FlakeStepRunView struct {
	FlakeRunRef
	// Outcome is passed, or what its failure was: flake, real or unknown.
	Outcome    string `json:"outcome"`
	FinishedAt string `json:"finished_at"`
	DurationS  int64  `json:"duration_s"`
} //	@name	FlakeStepRun

// FlakeCause is a cause of the flakes of a step: those that differ only in
// numbers, hashes, times and temporary paths are one.
type FlakeCause struct {
	// Signature is what they have in common: text of the log.
	Signature string `json:"signature"`
	// Flakes are how many of the flakes had it.
	Flakes int64 `json:"flakes"`
	// Example is the last of them, with its cause.
	Example FlakeFailureView `json:"example"`
	// Excerpt are the lines of its log around the cause; none if they were not
	// kept, when /api/v2/steps/{id}/log?around=cause reads them.
	Excerpt []model.CauseLine `json:"excerpt"`
	// Untrusted is always true: the texts are of the log.
	Untrusted bool `json:"untrusted"`
} //	@name	FlakeCause

// FlakyStepReport is what is known of the flakes of a step.
type FlakyStepReport struct {
	FlakesRange
	Step FlakyStep `json:"step"`
	// First is its first flake in the range.
	First *FlakeFailureView `json:"first,omitempty"`
	// Recent are its last runs, FlakeRecentRuns at most, the oldest first: of
	// before the range too.
	Recent []FlakeStepRunView `json:"recent"`
	// Causes are the first causes of its flakes, those of most flakes first;
	// WithoutCause are the flakes no cause is known of.
	Causes       []FlakeCause `json:"causes"`
	WithoutCause int64        `json:"without_cause"`
	// Latest are its last flakes.
	Latest []FlakeFailureView `json:"latest"`
} //	@name	FlakyStepReport

// ETag tells whether the report changed.
func (r *FlakyStepReport) ETag() string { return ETagOf(r) }

// FlakeFailurePage is a page of the failures of a step, the last first.
type FlakeFailurePage struct {
	Items      []FlakeFailureView `json:"items"`
	NextCursor string             `json:"next_cursor,omitempty"`
	// RepoID is the repo of the step.
	RepoID int64 `json:"-"`
} //	@name	FlakeFailurePage

// ETag tells whether the page changed.
func (p *FlakeFailurePage) ETag() string { return ETagOf(p) }
