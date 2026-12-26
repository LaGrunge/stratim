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

package woodpecker

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	pathPipelinesV2 = "%s/api/v2/pipelines"
	pathPipelineV2  = "%s/api/v2/pipelines/%d"
)

// PipelineView is a pipeline as API v2 tells of it: the twin of the
// server's view.PipelineView, its fields named as the events name theirs.
// The times are left zero until they are so.
type PipelineView struct {
	ID     int64  `json:"id"`
	RepoID int64  `json:"repo_id"`
	Repo   string `json:"repo"`
	Number int64  `json:"number"`
	// Trigger is what made it: push, pull_request, tag, cron, manual, ...
	Trigger string `json:"trigger"`
	// Cron is the name of the cron that made it, if one did.
	Cron string `json:"cron,omitempty"`
	// Branch is the branch the forge tells of the pipeline: of a pull
	// request, the one it goes into on GitHub, Gitea and Forgejo, the one it
	// is from on GitLab and Bitbucket. SourceBranch and TargetBranch are
	// those of a pull request, whatever the forge.
	Branch       string `json:"branch,omitempty"`
	SourceBranch string `json:"source_branch,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`
	// FromFork: SourceBranch is a branch of another repo, which a start by
	// hand cannot run.
	FromFork bool   `json:"from_fork,omitempty"`
	Commit   string `json:"commit"`
	// PullRequest is the number of the pull request of a pull request
	// pipeline, as the forge numbers it.
	PullRequest string `json:"pull_request,omitempty"`
	// Title is the first line of the commit message or the pull request's
	// title, cut to 200 characters: text of whoever wrote it.
	Title string `json:"title,omitempty"`
	// Tickets are those its title or its branch names.
	Tickets []Ticket `json:"tickets,omitempty"`
	Author  string   `json:"author,omitempty"`
	// AuthorAvatar is the URL of the author's picture.
	AuthorAvatar string `json:"author_avatar,omitempty"`
	Status       string `json:"status"`
	// Approval tells why it waits until somebody approves it, or waited.
	Approval *ApprovalView `json:"approval,omitempty"`
	// SupersededBy is the number of the pipeline to go on with, SupersededByID
	// its id: once this one ended, and restarts of failed workflows ran each
	// again that did not pass, the newest of them.
	SupersededBy   int64 `json:"superseded_by,omitempty"`
	SupersededByID int64 `json:"superseded_by_id,omitempty"`
	// Canceled tells who canceled it, if somebody or something did.
	Canceled   *CanceledView `json:"canceled,omitempty"`
	CreatedAt  time.Time     `json:"created_at,omitzero"`
	StartedAt  time.Time     `json:"started_at,omitzero"`
	FinishedAt time.Time     `json:"finished_at,omitzero"`
	// StepsTotal are the steps that are not skipped, StepsOK the ones that
	// succeeded and StepsFailed the ones that failed, their failure not
	// ignored.
	StepsTotal  int `json:"steps_total"`
	StepsOK     int `json:"steps_ok"`
	StepsFailed int `json:"steps_failed"`
	// StepsCredited are the steps a restart did not run, as they passed in a run
	// before: they are in none of the counts above.
	StepsCredited int `json:"steps_credited,omitempty"`
	// ETAS is how many seconds it will still take, if that is known.
	ETAS *int64 `json:"eta_s,omitempty"`
	// Error is the first error of the pipeline itself, not of a step, cut
	// to 200 characters: why it did not run, as its config did not parse.
	Error string `json:"error,omitempty"`
	// Warnings are how many warnings the pipeline itself has.
	Warnings int `json:"warnings,omitempty"`
	// FailedSteps are the first 5 steps that failed, their failure not
	// ignored.
	FailedSteps []StepView `json:"failed_steps,omitempty"`
	// URL is the page of the pipeline on the server; CommitURL the page of
	// its commit on the forge, if the forge tells it; PullRequestURL the
	// page of its pull request on the forge.
	URL            string `json:"url"`
	CommitURL      string `json:"commit_url,omitempty"`
	PullRequestURL string `json:"pull_request_url,omitempty"`
	// Checkout are the other repositories the workflows check out, at the
	// revisions the server resolved when the pipeline was created.
	Checkout []CheckoutView `json:"checkout,omitempty"`
	// PathScope is what the path filters of a push to the default branch
	// counted beside its own changed files, if anything.
	PathScope *PathScopeView `json:"path_scope,omitempty"`
}

// CanceledView tells who canceled a pipeline.
type CanceledView struct {
	// By is what did: user, step or newer; more may come.
	By string `json:"by"`
	// User is the login of who did, Token the name of the bot token of theirs it was done
	// with, if with one.
	User  string `json:"user,omitempty"`
	Token string `json:"token,omitempty"`
	// Step is the name of the step that failed and has failure: cancel.
	Step string `json:"step,omitempty"`
	// Pipeline is the number of the newer pipeline that takes its place.
	Pipeline int64 `json:"pipeline,omitempty"`
}

// PathScopeView tells why the path filters of a pipeline matched more than the
// changed files of its push.
type PathScopeView struct {
	// Since are the numbers of the pipelines of the earlier pushes whose
	// changed files counted, the oldest first.
	Since []int64 `json:"since,omitempty"`
	// Unrun is how many pushes without a pipeline counted too.
	Unrun int `json:"unrun,omitempty"`
	// Everything is set when the filters matched whatever changed: none_passed,
	// too_many_pipelines, too_many_files or files_unknown; more may come.
	Everything string `json:"everything,omitempty"`
}

// CheckoutView is a repository a pipeline checks out beside its own, at
// the revision the server resolved when the pipeline was created.
type CheckoutView struct {
	// Name is the name in the steps' variables: CI_CHECKOUT_<NAME>_SHA.
	Name string `json:"name"`
	// Repo is owner/name on the pipeline's forge.
	Repo string `json:"repo"`
	// Branch is the branch taken; none for a commit the workflow names.
	Branch string `json:"branch,omitempty"`
	// Rule is how the revision was chosen: commit, ref, same_branch,
	// fallback or default; more may come.
	Rule string `json:"rule"`
	SHA  string `json:"sha"`
	// PrevSHA and PrevNumber are the revision the previous pipeline of the
	// line had; Moved tells it differs.
	PrevSHA    string `json:"prev_sha,omitempty"`
	PrevNumber int64  `json:"prev_number,omitempty"`
	Moved      bool   `json:"moved,omitempty"`
}

// StepView is a step as API v2 tells of it.
type StepView struct {
	ID int64 `json:"id"`
	// PID is the step's number in its pipeline: stable from run to run.
	PID        int    `json:"pid"`
	Name       string `json:"name"`
	WorkflowID int64  `json:"workflow_id"`
	Workflow   string `json:"workflow"`
	Status     string `json:"status"`
	// ExitCode is set once a step that started ended.
	ExitCode *int `json:"exit_code,omitempty"`
	// Ignored marks a failed step whose failure does not fail its workflow.
	Ignored bool `json:"ignored,omitempty"`
	// Background marks a service or a detached step: it runs beside the others,
	// and is stopped once they ended.
	Background bool      `json:"background,omitempty"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	// DurationS is how long it ran, once it ended.
	DurationS *int64 `json:"duration_s,omitempty"`
	Error     string `json:"error,omitempty"`
	// Cause is the first cause the server found in the log of a failed step,
	// once it found it; never in a PipelineWaitResult.
	Cause *StepCause `json:"cause,omitempty"`
	// ImageDigest is the digest the image the step ran in has in its registry,
	// once it ended and if its agent knows it; only in the steps of a
	// PipelineSummary.
	ImageDigest string `json:"image_digest,omitempty"`
	// After tells of the after of the step, nil if it has none; only in the
	// steps of a PipelineSummary.
	After *StepAfter `json:"after,omitempty"`
}

// StepAfter is how the commands of a step ended, and how its after goes, which
// runs then. The step runs until both ended.
type StepAfter struct {
	// Status is pending while the commands run, running, success, failure,
	// timeout or killed.
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	ExitCode   *int      `json:"exit_code,omitempty"`
	Error      string    `json:"error,omitempty"`
	// Until is when it ends at the latest, while it runs or, of a canceled
	// pipeline, is about to.
	Until time.Time `json:"until,omitzero"`
	// LogFrom is the number of its first line in the log of the step, from 1.
	LogFrom            *int      `json:"log_from,omitempty"`
	Commands           string    `json:"commands_status,omitempty"`
	CommandsExitCode   *int      `json:"commands_exit_code,omitempty"`
	CommandsFinishedAt time.Time `json:"commands_finished_at,omitzero"`
	CommandsError      string    `json:"commands_error,omitempty"`
}

// StepCause is the short first cause of a failed step, without the lines of
// its log; /api/v2/steps/{id}/explain tells all.
type StepCause struct {
	// Kind names the rule that found it: oom, timeout, error, mtr, gotest,
	// playwright, panic, gtest, crash, ctest, cmake, ninja, compile,
	// dh_install, debhelper or exit.
	Kind string `json:"kind"`
	// Title is one line about it, at most 160 characters.
	Title string `json:"title"`
	// Line is the number of the log line it is at, as the UI shows it, if
	// it is at one.
	Line int `json:"line,omitempty"`
	// Confidence is high, medium or low.
	Confidence string `json:"confidence"`
	// Untrusted is always true: the title is text of the log.
	Untrusted bool `json:"untrusted"`
}

// WorkflowView is a workflow of a PipelineSummary, with its steps.
type WorkflowView struct {
	ID int64 `json:"id"`
	// PID is the workflow's number in its pipeline.
	PID  int    `json:"pid"`
	Name string `json:"name"`
	// Variant tells one of a matrix from the others of its name, as
	// "GO=1.26 OS=linux".
	Variant    string    `json:"variant,omitempty"`
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	Error      string    `json:"error,omitempty"`
	// Waiting tells why it does not start.
	Waiting *Waiting `json:"waiting,omitempty"`
	// Agent is the agent that runs it or ran it, once one took it.
	Agent *AgentView `json:"agent,omitempty"`
	// Stopping: its pipeline was canceled, at StoppingSince, and its agent has
	// not ended it yet.
	Stopping      bool      `json:"stopping,omitempty"`
	StoppingSince time.Time `json:"stopping_since,omitzero"`
	// SupersededBy is the number of the pipeline that restarted it, if one did.
	SupersededBy int64 `json:"superseded_by,omitempty"`
	// Restart tells how one that did not pass runs again, nil of the others and of one
	// asked to run from the start.
	Restart *RestartView `json:"restart,omitempty"`
	Steps   []StepView   `json:"steps"`
}

// RestartView is how a workflow that did not pass runs again: Text tells it in a line.
type RestartView struct {
	Text string `json:"text"`
	// FromStep, WholeReason, Whole and WholeOf are as in RestartPlanWorkflow.
	FromStep    string   `json:"from_step,omitempty"`
	WholeReason string   `json:"whole_reason,omitempty"`
	Whole       string   `json:"whole,omitempty"`
	WholeOf     []string `json:"whole_of,omitempty"`
	// Again are the steps that passed and run again, Mind is what its plan could not
	// settle.
	Again []StepAgainView   `json:"again,omitempty"`
	Mind  []RestartPlanNote `json:"mind,omitempty"`
	// Credited are the steps it does not run, as they passed in a run before.
	Credited []CreditedStepView `json:"credited,omitempty"`
}

// StepAgainView is a step that passed and runs again all the same: asked, files_gone or judged.
type StepAgainView struct {
	Step   string `json:"step"`
	Reason string `json:"reason"`
	Why    string `json:"why"`
}

// CreditedStepView is a step a restarted workflow does not run again, as it ran in the
// pipeline with the number: its log and outputs are of the step there.
type CreditedStepView struct {
	StepID         int64 `json:"step_id"`
	PipelineNumber int64 `json:"pipeline_number"`
	// PipelineID is the id of that pipeline, 0 once it was deleted.
	PipelineID int64  `json:"pipeline_id,omitempty"`
	Name       string `json:"name"`
	// Kind is clone, service, step or finalizer.
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	// LogGone: its log is not kept any more.
	LogGone bool `json:"log_gone,omitempty"`
}

// Waiting is why a workflow does not start, as of the answer: it changes without an
// event.
type Waiting struct {
	// Reason is no_matching_agent, org_agents_only, agents_offline, no_capable_agent,
	// agent_starting, host, all_busy, concurrency_limit, workflow or queue_paused.
	// There may be more later.
	Reason string `json:"reason"`
	// Title tells it in a sentence, Message tells more, for people.
	Title   string `json:"title"`
	Message string `json:"message"`
	// Since is when it began to wait for an agent, or for the limit.
	Since time.Time `json:"since,omitzero"`
	// QueuedAt is since when it waits for no other workflow, whatever it waited for since.
	QueuedAt time.Time `json:"queued_at,omitzero"`
	// Labels are those no agent has, as name=value, of no_matching_agent.
	Labels []string `json:"labels,omitempty"`
	// Places are how many workflows the agents it may run on take at once, and
	// PlacesTaken how many of them are taken, of all_busy.
	Places      int `json:"places,omitempty"`
	PlacesTaken int `json:"places_taken,omitempty"`
	// Ahead is how many workflows of other pipelines those agents get before it, of
	// all_busy.
	Ahead int `json:"ahead,omitempty"`
	// Workflows are those that have to end first, of workflow.
	Workflows []string `json:"workflows,omitempty"`
	// OrgAgentsOnly: agents of the server could take it now, but its organization
	// took none but its own when the run was made.
	OrgAgentsOnly bool `json:"org_agents_only,omitempty"`
	// SettingsOf is where the principal may change the agents, or the queue: org or
	// server; left out for who may not.
	SettingsOf string `json:"settings_of,omitempty"`
	// SettingsForge is the ID of the forge of that organization, when it is another
	// than that of the user.
	SettingsForge int64 `json:"settings_forge,omitempty"`
}

// ReusedView is a workflow a restart of the failed ones took over from the
// pipeline it ran in, or still runs in: the restart ends once each ended.
type ReusedView struct {
	WorkflowID int64  `json:"workflow_id,omitempty"`
	Name       string `json:"name"`
	// Variant tells one of a matrix from the others of its name, as
	// "GO=1.26 OS=linux".
	Variant        string `json:"variant,omitempty"`
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	// PipelineDeleted: that pipeline was deleted, there is nothing to open.
	PipelineDeleted bool   `json:"pipeline_deleted,omitempty"`
	Status          string `json:"status"`
	// AwaitsRerun: it depends on a workflow that runs again but could not run
	// with it: another restart of the failed workflows runs it.
	AwaitsRerun bool `json:"awaits_rerun,omitempty"`
	// SupersededBy is the number of the pipeline that restarted it, once it did
	// not pass and one did.
	SupersededBy int64 `json:"superseded_by,omitempty"`
}

// AgentView is the agent of a workflow; without a name once it is gone, or
// for a user who may not push to the repo.
type AgentView struct {
	ID   int64  `json:"id"`
	Name string `json:"name,omitempty"`
}

// PipelineSummary is a pipeline with its workflows and their steps, as it
// was after the event EventID: the events after it bring it up to date.
type PipelineSummary struct {
	PipelineView
	// Rights are what the user, or the bot token, of the client may do on the repo.
	Rights  RepoRights `json:"rights"`
	EventID int64      `json:"event_id"`
	// Errors are the errors and warnings of the pipeline itself, errors
	// first, then warnings, at most 20 in all. ErrorsTotal are how many
	// errors it has, Warnings how many warnings.
	Errors      []PipelineErrorView `json:"errors,omitempty"`
	ErrorsTotal int                 `json:"errors_total,omitempty"`
	// PickedWorkflow is the only workflow asked for, with those it depends on;
	// "" when all were.
	PickedWorkflow string `json:"picked_workflow,omitempty"`
	// VariableNames are the names of the variables it was started with, those
	// of parameters among them, sorted.
	VariableNames []string `json:"variable_names,omitempty"`
	// Variables are their values, for those who may push: only they can run it
	// again.
	Variables map[string]string `json:"variables,omitempty"`
	Workflows []WorkflowView    `json:"workflows"`
	// Reused are the workflows a restart of the failed ones took over.
	Reused []ReusedView `json:"reused,omitempty"`
	// Restart is what a restart of failed workflows goes on from, nil of the others.
	Restart *PipelineRestart `json:"restart,omitempty"`
	// Deploy is what a deployment deploys to, nil of the others.
	Deploy *Deployment `json:"deploy,omitempty"`
	// MayRestart tells whether the user may restart it, by their rights alone: a deployment
	// only if they could deploy too.
	MayRestart bool `json:"may_restart,omitempty"`
	// MayDeploy tells whether the reader may deploy it: only one that passed.
	MayDeploy bool `json:"may_deploy,omitempty"`
	// WaitedForBy are the restarts that took over a workflow of it that has not
	// ended: they do not pass if it is canceled.
	WaitedForBy []WaiterView `json:"waited_for_by,omitempty"`
	// Inputs are the outputs of other steps its steps have as input.
	Inputs []StepInput `json:"inputs,omitempty"`
}

// PipelineRestart is what a restart of failed workflows goes on from.
type PipelineRestart struct {
	// Tries are the pipelines it goes on from, the oldest first, and itself last: the
	// newest 10 of the TriesTotal.
	Tries      []RestartTry `json:"tries"`
	TriesTotal int          `json:"tries_total"`
	// EarlierDeleted: the one the oldest of them went on from was deleted.
	EarlierDeleted bool `json:"earlier_deleted,omitempty"`
	// FromSteps are the steps its workflows go on from.
	FromSteps []string `json:"from_steps,omitempty"`
	// SavedS is about how many seconds the credited steps would take again.
	SavedS int64 `json:"saved_s,omitempty"`
}

// RestartTry is a pipeline of a chain of restarts.
type RestartTry struct {
	ID          int64      `json:"id"`
	Number      int64      `json:"number"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"started_at,omitzero"`
	FinishedAt  time.Time  `json:"finished_at,omitzero"`
	FailedSteps []StepView `json:"failed_steps,omitempty"`
}

// ApprovalView tells why a pipeline does not run, or did not, until somebody who
// may push to its repo approves it.
type ApprovalView struct {
	// RequiredFor are the pipelines that wait: forks, pull_requests or all_events.
	RequiredFor string `json:"required_for"`
	// Level is where that was set, repo, org, or default when nobody set it and the
	// server decides, and SetBy the name of the repo or
	// the organization.
	Level string `json:"level"`
	SetBy string `json:"set_by,omitempty"`
	// Reason is why this one waits, a sentence for people.
	Reason string `json:"reason"`
	// ChangesURL is the page of the forge with all that is approved; with
	// LastCommitOnly of the last commit alone, and there may be more before it.
	ChangesURL     string `json:"changes_url,omitempty"`
	LastCommitOnly bool   `json:"last_commit_only,omitempty"`
	// NewerPipeline is the number of one that took the place of a pipeline that
	// waits, which cannot be approved then.
	NewerPipeline int64 `json:"newer_pipeline,omitempty"`
	// NewerCommit is the newest commit of the pull request, once the server knows
	// that it is another than that of the pipeline, which cannot be approved then.
	NewerCommit string `json:"newer_commit,omitempty"`
	// By approved it, or declined it if its status is declined, at At.
	By string `json:"by,omitempty"`
	At string `json:"at,omitempty"`
}

// WaiterView is a pipeline that waits for workflows of another.
type WaiterView struct {
	ID     int64 `json:"id"`
	Number int64 `json:"number"`
	// Workflows are their names, of a matrix each with its variant.
	Workflows []string `json:"workflows"`
}

// Deployment is what a deployment deploys to.
type Deployment struct {
	To   string `json:"to"`
	Task string `json:"task,omitempty"`
}

// PipelineErrorView is an error or a warning of a pipeline itself: its config
// did not parse or compile, a secret may not be used for its event, a field
// is deprecated or unwise.
type PipelineErrorView struct {
	// Type is linter, deprecation, compiler, generic or bad_habit; more may
	// come.
	Type      string `json:"type"`
	Message   string `json:"message"`
	IsWarning bool   `json:"is_warning,omitempty"`
	// File and Field are where in the config it is, when known; Docs a page
	// that tells more.
	File  string `json:"file,omitempty"`
	Field string `json:"field,omitempty"`
	Docs  string `json:"docs,omitempty"`
}

// PipelinePage is a page of the pipelines of a repo, newest first.
// NextCursor asks for the next page; none when this is the last.
type PipelinePage struct {
	Items      []PipelineView `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
	EventID    int64          `json:"event_id"`
}

// PipelineFindOptions select the pipelines of a repo, or of several: of a
// branch, a commit (a sha or its start), a pull request (its number), in
// one of the statuses, of one of the events, of an author, made by a cron,
// or the one with a number; a page of Limit at most (20 if 0), after Cursor.
type PipelineFindOptions struct {
	// Repo is the id or the full name of the repo.
	Repo string
	// Repos are more repos, by id or full name: the page is of Repo and
	// these, newest first across them; 20 at most, Repo counted.
	Repos []string
	// Branch is the whole name of the branch, as the forge tells it.
	Branch string
	// BranchContains is a part of the name of a branch, whatever its case:
	// the pull requests from the branches with it, and the pipelines of them
	// that are not of a pull request.
	BranchContains string
	Commit         string
	PullRequest    string
	Statuses       []string
	// Events are the events of the pipelines: push, pull_request, tag,
	// deployment, cron, manual, ...
	Events []string
	// Author is the login of the author.
	Author string
	// Cron is the name of the cron that made the pipelines, matched whole;
	// its case counts as the server database's collation tells: MariaDB
	// and MySQL ignore it, Postgres and SQLite do not.
	Cron string
	// Number selects the pipeline with the number, of the one repo given:
	// a page with it alone, or an empty one.
	Number int64
	Cursor string
	Limit  int
}

// PipelineFind returns a page of the pipelines of a repo, or of several,
// newest first.
func (c *client) PipelineFind(opt PipelineFindOptions) (*PipelinePage, error) {
	query := url.Values{}
	for _, repo := range append([]string{opt.Repo}, opt.Repos...) {
		if repo != "" {
			query.Add("repo", repo)
		}
	}
	for key, value := range map[string]string{
		"branch": opt.Branch, "commit": opt.Commit, "pull_request": opt.PullRequest, "cursor": opt.Cursor,
		"status": strings.Join(opt.Statuses, ","), "event": strings.Join(opt.Events, ","), "author": opt.Author,
		"cron": opt.Cron, "branch_contains": opt.BranchContains,
	} {
		if value != "" {
			query.Set(key, value)
		}
	}
	if opt.Number > 0 {
		query.Set("number", strconv.FormatInt(opt.Number, 10))
	}
	if opt.Limit > 0 {
		query.Set("limit", strconv.Itoa(opt.Limit))
	}
	out := new(PipelinePage)
	return out, c.get(fmt.Sprintf(pathPipelinesV2, c.addr)+"?"+query.Encode(), out)
}

// PipelineSummary returns the pipeline with the id, with its workflows and
// their steps.
func (c *client) PipelineSummary(pipelineID int64) (*PipelineSummary, error) {
	out := new(PipelineSummary)
	return out, c.get(fmt.Sprintf(pathPipelineV2, c.addr, pipelineID), out)
}

// StepInput is an input of a step: an output of another whose files it has before
// it starts.
type StepInput struct {
	StepID int64  `json:"step_id"`
	Name   string `json:"name"`
	// State is pending, local, delivered or failed; Reason tells why it failed.
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	From      InputFrom `json:"from"`
	Path      string    `json:"path,omitempty"`
	FileCount int       `json:"file_count"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256,omitempty"`
	TookMS    int64     `json:"took_ms,omitempty"`
	CreatedAt string    `json:"created_at"`
}

// InputFrom is the step that made the files of an input.
type InputFrom struct {
	PipelineID     int64  `json:"pipeline_id,omitempty"`
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	Workflow       string `json:"workflow"`
	StepID         int64  `json:"step_id,omitempty"`
	Step           string `json:"step"`
	Attempt        int    `json:"attempt,omitempty"`
}
