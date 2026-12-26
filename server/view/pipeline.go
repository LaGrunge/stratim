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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/restarts"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

const (
	// A view tells of at most MaxFailedSteps of the steps that failed;
	// StepsFailed counts them all.
	MaxFailedSteps = 5
	// The title of a pipeline and the error of a step are cut to MaxText
	// characters.
	MaxText = 200
	// A summary tells of at most MaxPipelineErrors errors and warnings of
	// the pipeline itself, each message cut to MaxErrorText characters; a
	// docs link longer than MaxDocsURL is left out, not cut.
	MaxPipelineErrors = 20
	MaxErrorText      = 1000
	MaxDocsURL        = 500
	// MinCommitPrefix is the shortest start of a sha pipelines are found by.
	MinCommitPrefix = 4
)

// PipelineView is a pipeline as API v2 tells of it, its fields named as the
// events name theirs. Its names are whole: the events may cut theirs.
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
	// Tickets are those of the trackers of the repo that its title or its branch
	// names, 8 at most. The head of a pull request has none: that tells its own.
	Tickets []TicketView `json:"tickets,omitempty"`
	Author  string       `json:"author,omitempty"`
	// AuthorAvatar is the URL of the author's picture, as the forge told it.
	AuthorAvatar string `json:"author_avatar,omitempty"`
	Status       string `json:"status"`
	// Approval tells why it waits until somebody approves it, or waited.
	Approval *ApprovalView `json:"approval,omitempty"`
	// SupersededBy is the number of the pipeline to go on with, and
	// SupersededByID its id: once this one ended, and restarts of failed
	// workflows ran each again that did not pass, the newest of them. The
	// status stays as it is. The pull requests do not tell it.
	SupersededBy   int64 `json:"superseded_by,omitempty"`
	SupersededByID int64 `json:"superseded_by_id,omitempty"`
	// Canceled tells who canceled it, if somebody or something did.
	Canceled *CanceledView `json:"canceled,omitempty"`
	// CreatedAt, StartedAt and FinishedAt are RFC 3339 times in UTC, each
	// left out until it is so.
	CreatedAt  string `json:"created_at,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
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
	// Error is the first error of the pipeline itself, not of a step, cut to
	// 200 characters: why it did not run or stopped, as its config did not
	// parse or a secret may not be used for its event; "<type> error" when
	// its text is blank. Set exactly when the pipeline has an error that is
	// not a warning. The summary tells them all, warnings too, in Errors.
	Error string `json:"error,omitempty"`
	// Warnings are how many warnings the pipeline itself has: of its config,
	// a deprecated or unwise field. It ran all the same.
	Warnings int `json:"warnings,omitempty"`
	// FailedSteps are the steps that failed, their failure not ignored, the
	// first 5 of them, without their errors, each with its cause once found.
	FailedSteps []StepView `json:"failed_steps,omitempty"`
	// URL is the page of the pipeline on this server; CommitURL the page of
	// its commit on the forge, if the forge tells it; PullRequestURL the page of its
	// pull request on the forge.
	URL            string `json:"url"`
	CommitURL      string `json:"commit_url,omitempty"`
	PullRequestURL string `json:"pull_request_url,omitempty"`
	// Checkout are the other repositories the workflows check out, at the
	// revisions the server resolved when the pipeline was created.
	Checkout []CheckoutView `json:"checkout,omitempty"`
	// PathScope is what the path filters of a push to the default branch
	// counted beside its own changed files, if anything: more ran than those
	// files ask for.
	PathScope *PathScopeView `json:"path_scope,omitempty"`
} //	@name	PipelineView

// CanceledView tells who canceled a pipeline.
type CanceledView struct {
	// By is what did: user, step, or newer, a pipeline that takes its place; more may come.
	By string `enums:"user,step,newer" json:"by"`
	// User is the login of who did, Token the name of the bot token of theirs it was done
	// with, if with one.
	User  string `json:"user,omitempty"`
	Token string `json:"token,omitempty"`
	// Step is the name of the step that failed and has failure: cancel.
	Step string `json:"step,omitempty"`
	// Pipeline is the number of the newer pipeline.
	Pipeline int64 `json:"pipeline,omitempty"`
} //	@name	CanceledView

// What By of a CanceledView tells.
const (
	CanceledByUser  = "user"
	CanceledByStep  = "step"
	CanceledByNewer = "newer"
)

func canceledOf(p *model.Pipeline) *CanceledView {
	info := p.CancelInfo
	switch {
	case info == nil:
		return nil
	case info.CanceledByUser != "":
		return &CanceledView{By: CanceledByUser, User: info.CanceledByUser, Token: p.CanceledByToken}
	case info.CanceledByStep != "":
		return &CanceledView{By: CanceledByStep, Step: info.CanceledByStep}
	case info.SupersededBy != 0:
		return &CanceledView{By: CanceledByNewer, Pipeline: info.SupersededBy}
	}
	return nil
}

// PathScopeView tells why the path filters of a pipeline matched more than the
// changed files of its push.
type PathScopeView struct {
	// Since are the numbers of the pipelines of the earlier pushes to the
	// branch whose changed files counted, the oldest first: none passed since.
	Since []int64 `json:"since,omitempty"`
	// Unrun is how many pushes without a pipeline counted too: skipped by
	// their commit message, or without a config.
	Unrun int `json:"unrun,omitempty"`
	// Everything is set when the filters matched whatever changed: no push
	// whose filters counted all changes before it passed yet (none_passed), or
	// none among the last 50 pipelines (too_many_pipelines), more than 5000
	// files changed since one did (too_many_files), or not all pushes since and
	// their files are known (files_unknown). More may come.
	Everything string `json:"everything,omitempty"`
} //	@name	PathScopeView

// CheckoutView is a repository a pipeline checks out beside its own, at
// the revision the server resolved when the pipeline was created; every
// workflow and restart of it gets that one.
type CheckoutView struct {
	// Name is the name in the steps' variables: CI_CHECKOUT_<NAME>_SHA.
	Name string `json:"name"`
	// Repo is owner/name on the pipeline's forge.
	Repo string `json:"repo"`
	// Branch is the branch taken; none for a commit the workflow names.
	Branch string `json:"branch,omitempty"`
	// Rule is how the revision was chosen: commit or ref (the workflow names
	// it), same_branch (the pipeline's), fallback (the workflow's fallback
	// branch) or default (the repository's default branch); more may come.
	Rule string `json:"rule"`
	SHA  string `json:"sha"`
	// PrevSHA and PrevNumber are the revision the previous pipeline of the
	// line (the same pull request, cron, or branch and event) had of the
	// same repository and branch; Moved tells it differs.
	PrevSHA    string `json:"prev_sha,omitempty"`
	PrevNumber int64  `json:"prev_number,omitempty"`
	Moved      bool   `json:"moved,omitempty"`
} //	@name	CheckoutView

// StepView is a step as API v2 tells of it, named as the events name it.
type StepView struct {
	ID int64 `json:"id"`
	// PID is the step's number in its pipeline, in the order it was planned
	// to run: stable from one run of the pipeline to the next.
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
	Background bool   `json:"background,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	// DurationS is how long it ran, once it ended.
	DurationS *int64 `json:"duration_s,omitempty"`
	// Error is why it could not run or ended, cut to 200 characters.
	Error string `json:"error,omitempty"`
	// Cause is the first cause found in the log of a step that failed, once
	// the server found it in the background: none before, nor for a step
	// it found none of, nor in the result of a wait, which is small.
	// /api/v2/steps/{id}/explain tells all, with the lines of the log.
	Cause *CauseView `json:"cause,omitempty"`
	// ImageDigest is the digest the image the step ran in has in its registry,
	// as "sha256:…": that of the manifest for the platform it ran on or, where
	// the agent's Docker does not keep that one, of the index it was pulled by.
	// Only in the steps of a PipelineSummary, once the step ended; none if the
	// agent does not know it for sure, as of an image built on its machine.
	ImageDigest string `json:"image_digest,omitempty"`
	// After tells of the after of the step, which runs once its commands ended, whatever
	// their end: the step runs until both did. Only in the steps of a PipelineSummary,
	// absent of a step without.
	After *AfterView `json:"after,omitempty"`
} //	@name	StepView

// AfterView is how the commands of a step ended, and how its after goes.
type AfterView struct {
	// Status is pending while the commands run, running, or how it ended: success,
	// failure, timeout or killed. An after that did not succeed fails a step whose commands
	// passed; one that was stopped has it killed.
	Status     string `json:"status"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	// ExitCode is set once it ended by itself.
	ExitCode *int   `json:"exit_code,omitempty"`
	Error    string `json:"error,omitempty"`
	// Until is when it ends at the latest, while it runs, or waits for commands that a
	// cancel stopped; not in the answer to a second cancel, which stops it.
	Until string `json:"until,omitempty"`
	// LogFrom is the number of its first line in the log of the step, from 1, once it began.
	LogFrom *int `json:"log_from,omitempty"`
	// Commands is how the commands ended: success, failure, timeout or killed.
	Commands           string `json:"commands_status,omitempty"`
	CommandsExitCode   *int   `json:"commands_exit_code,omitempty"`
	CommandsFinishedAt string `json:"commands_finished_at,omitempty"`
	CommandsError      string `json:"commands_error,omitempty"`
} //	@name	AfterView

// CauseView is the short first cause of a failed step, as a step.explained
// event tells it, without the lines of the log.
type CauseView struct {
	// Kind names what found it: oom, timeout, error, mtr, gotest,
	// playwright, panic, gtest, crash, ctest, cmake, ninja, compile,
	// dh_install, debhelper or exit.
	Kind string `json:"kind"`
	// Title is one line about it, at most 160 characters: text of the log.
	Title string `json:"title"`
	// Line is the number of the log line it is at, as the UI shows it, if
	// it is at one.
	Line int `json:"line,omitempty"`
	// Confidence is high, medium or low.
	Confidence string `json:"confidence"`
	// Untrusted is always true: the title is text of the log.
	Untrusted bool `json:"untrusted"`
} //	@name	StepCause

// WorkflowView is a workflow of a PipelineSummary, with its steps.
type WorkflowView struct {
	ID int64 `json:"id"`
	// PID is the workflow's number in its pipeline, as the links of the
	// commit statuses carry it (?workflow=).
	PID  int    `json:"pid"`
	Name string `json:"name"`
	// Variant tells one of a matrix from the others of its name, as
	// "GO=1.26 OS=linux", cut to 200 characters.
	Variant    string `json:"variant,omitempty"`
	Status     string `json:"status"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	Error      string `json:"error,omitempty"`
	// Waiting tells why it does not start.
	Waiting *Waiting `json:"waiting,omitempty"`
	// Agent is the agent that runs it or ran it, once one took it.
	Agent *AgentView `json:"agent,omitempty"`
	// Stopping: its pipeline was canceled and it has not ended yet: its agent
	// stops its steps and runs its finalizers. Its status is still running, or
	// pending when its agent did not start it yet. StoppingSince is when the
	// pipeline was canceled.
	Stopping      bool   `json:"stopping,omitempty"`
	StoppingSince string `json:"stopping_since,omitempty"`
	// SupersededBy is the number of the pipeline that restarted it, once it did
	// not pass and one did that was not canceled: its commit status is that
	// pipeline's from then on.
	SupersededBy int64 `json:"superseded_by,omitempty"`
	// Restart tells how one that did not pass runs again, absent of the others.
	Restart *RestartView `json:"restart,omitempty"`
	Steps   []StepView   `json:"steps"`
} //	@name	WorkflowView

// RestartView is how a workflow that did not pass runs again: from the steps that did
// not pass, or from the start.
type RestartView struct {
	// Text tells it in a line: "goes on from mtr, smoke runs too, 12 steps not run again
	// (#4310)", or "from the start: " and why; then why a step that passed runs again for
	// its files, and what a step will miss.
	Text string `json:"text"`
	// FromStep, WholeReason, Whole and WholeOf are as in RestartPlanWorkflow.
	FromStep    string   `json:"from_step,omitempty"`
	WholeReason string   `json:"whole_reason,omitempty"`
	Whole       string   `json:"whole,omitempty"`
	WholeOf     []string `json:"whole_of,omitempty"`
	// Again are the steps that passed and run again.
	Again []StepAgainView `json:"again,omitempty"`
	// Mind is what its plan could not settle, as in RestartPlanWorkflow, without what to
	// add to the config.
	Mind []RestartPlanNote `json:"mind,omitempty"`
	// Credited are the steps it does not run, as they passed in a run before: their
	// logs and outputs are of the step there.
	Credited []CreditedStepView `json:"credited,omitempty"`
} //	@name	RestartView

// StepAgainView is a step that passed and runs again all the same.
type StepAgainView struct {
	Step string `json:"step"`
	// Reason is asked, by the request or its config; files_gone: a step that runs, or
	// another workflow, needs its files; or judged: a step that runs again for itself,
	// and does after a failure too or at the end, may look at what it leaves on the machine.
	// Why tells it in words.
	Reason string `json:"reason"`
	Why    string `json:"why"`
} //	@name	StepAgainView

// CreditedStepView is a step a restarted workflow does not run again, as it ran in the
// pipeline with the number.
type CreditedStepView struct {
	StepID         int64 `json:"step_id"`
	PipelineNumber int64 `json:"pipeline_number"`
	// PipelineID is the id of that pipeline; none once the step was deleted with it.
	PipelineID int64  `json:"pipeline_id,omitempty"`
	Name       string `json:"name"`
	// Kind is clone, service, step or finalizer.
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	// LogGone: its log is not kept any more, or its pipeline was deleted. The step is
	// not run again for that.
	LogGone bool `json:"log_gone,omitempty"`
} //	@name	CreditedStepView

func newRestartView(w *model.Workflow, steps map[int64]*model.Step) *RestartView {
	if w.Restart == nil {
		return nil
	}
	r := w.Restart
	v := &RestartView{FromStep: r.FromStep, WholeReason: r.WholeReason, Whole: r.Whole, WholeOf: r.WholeOf}
	of := make(map[int64]bool)
	for _, s := range w.ReusedSteps {
		if s.State == model.StatusSkipped {
			continue
		}
		c := CreditedStepView{
			StepID: s.StepID, PipelineNumber: s.PipelineNumber, Name: s.Name, Kind: s.Kind, Status: string(s.State),
			StartedAt: TimeAt(s.Started), FinishedAt: TimeAt(s.Finished),
		}
		if steps != nil {
			step := steps[s.StepID]
			c.LogGone = step == nil || step.LogDeleted
			if step != nil {
				c.PipelineID = step.PipelineID
			}
		}
		v.Credited, of[s.PipelineNumber] = append(v.Credited, c), true
	}
	switch {
	case r.WholeReason != "":
		v.Text = "from the start: " + r.Whole
	case r.FromStep == "":
		v.Text = "runs only the steps that always run"
	default:
		v.Text = "goes on from " + r.FromStep
	}
	var asked, why []string
	for _, a := range r.Again {
		v.Again = append(v.Again, StepAgainView(a))
		if a.Reason == string(continuation.Asked) {
			asked = append(asked, a.Step)
		} else {
			why = append(why, a.Step+" runs again: "+a.Why)
		}
	}
	for _, n := range r.Mind {
		v.Mind = append(v.Mind, RestartPlanNote{Code: n.Code, Step: n.Step, Text: n.Text})
		if n.Code == string(continuation.NoteFilesGone) || n.Code == string(continuation.NoteOptionalGone) {
			why = append(why, n.Text)
		}
	}
	switch len(asked) {
	case 0:
	case 1:
		v.Text += ", " + asked[0] + " runs too"
	default:
		v.Text += ", " + fewNames(asked) + " run too"
	}
	if n := len(v.Credited); n > 0 {
		numbers := make([]string, 0, len(of))
		for _, number := range slices.Sorted(maps.Keys(of)) {
			numbers = append(numbers, fmt.Sprintf("#%d", number))
		}
		plural := "s"
		if n == 1 {
			plural = ""
		}
		v.Text += fmt.Sprintf(", %d step%s not run again (%s)", n, plural, strings.Join(numbers, ", "))
	}
	if more := len(why) - maxToldAgain; more > 0 {
		why = append(why[:maxToldAgain], fmt.Sprintf("and %d more", more))
	}
	v.Text = strings.Join(append([]string{v.Text}, why...), "; ")
	return v
}

// maxToldAgain are the most steps, and reasons, the line of a restart names.
const maxToldAgain = 3

func fewNames(names []string) string {
	if more := len(names) - maxToldAgain; more > 0 {
		return strings.Join(names[:maxToldAgain], ", ") + fmt.Sprintf(" and %d more", more)
	}
	return strings.Join(names, ", ")
}

// creditedOf are the steps the workflows are credited with, by id, of which those not
// there were deleted; nil if they cannot be read.
func creditedOf(st interface {
	StepsByID(ids ...int64) (map[int64]*model.Step, error)
}, workflows []*model.Workflow,
) map[int64]*model.Step {
	var ids []int64
	for _, w := range workflows {
		for _, s := range w.ReusedSteps {
			ids = append(ids, s.StepID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	steps, err := st.StepsByID(ids...)
	if err != nil {
		log.Warn().Err(err).Msg("view: cannot read the steps of a run before")
		return nil
	}
	return steps
}

// goneOf are the numbers of the pipelines the workflows of p were taken over from that
// were deleted since; none if that cannot be read.
func goneOf(st interface {
	PipelinesCreated(numbers map[int64][]int64) (map[model.InRepo]int64, error)
}, p *model.Pipeline,
) map[int64]bool {
	gone := make(map[int64]bool)
	for _, r := range p.ReusedWorkflows {
		if r != nil && r.PipelineNumber > 0 {
			gone[r.PipelineNumber] = true
		}
	}
	if len(gone) == 0 {
		return nil
	}
	kept, err := st.PipelinesCreated(map[int64][]int64{p.RepoID: slices.Sorted(maps.Keys(gone))})
	if err != nil {
		log.Warn().Err(err).Msg("view: cannot read which runs before are kept")
		return nil
	}
	for of := range kept {
		delete(gone, of.Number)
	}
	return gone
}

// ReusedView is a workflow a restart of the failed workflows did not run
// again but took over from the pipeline it ran in, or still runs in.
type ReusedView struct {
	// WorkflowID is its id in that pipeline; none for one new in the config
	// that awaits its first run.
	WorkflowID int64  `json:"workflow_id,omitempty"`
	Name       string `json:"name"`
	// Variant is that of the workflow, as in WorkflowView.
	Variant string `json:"variant,omitempty"`
	// PipelineNumber is the number of the pipeline it ran in, or runs in.
	PipelineNumber int64 `json:"pipeline_number,omitempty"`
	// PipelineDeleted: that pipeline was deleted, there is nothing to open.
	PipelineDeleted bool `json:"pipeline_deleted,omitempty"`
	// Status is as the pipeline last read it: of one not ended, pending or
	// running; the pipeline ends once each ended, and counts them.
	Status string `json:"status"`
	// AwaitsRerun: it depends on a workflow that runs again, but could not run
	// with it, as one it depends on still ran elsewhere: another restart of
	// the failed workflows, once the pipeline ended, runs it.
	AwaitsRerun bool `json:"awaits_rerun,omitempty"`
	// OtherVariables are the names of the variables it ran with as they are not in the
	// pipeline that took it over: missing there or here, or of another value.
	OtherVariables []string `json:"other_variables,omitempty"`
	// SupersededBy is the number of the pipeline that restarted it, once it
	// did not pass and one did that was not canceled.
	SupersededBy int64 `json:"superseded_by,omitempty"`
} //	@name	ReusedView

// AgentView is the agent of a workflow.
type AgentView struct {
	ID int64 `json:"id"`
	// Name is told to those who may push to the repo (a bot token needs the
	// restart scope as well); left out for an agent that is gone, as one the
	// autoscaler removed.
	Name string `json:"name,omitempty"`
} //	@name	AgentView

// PipelineSummary is a pipeline with its workflows and their steps, as it
// was after the event EventID: the events after it, from /api/v2/events
// with that cursor, bring it up to date.
type PipelineSummary struct {
	PipelineView
	// Rights are what the user, or the bot token, may do on the repo: to restart,
	// cancel, approve or decline it takes push.
	Rights  RepoRights `json:"rights"`
	EventID int64      `json:"event_id"`
	// Errors are the errors and warnings of the pipeline itself, not of its
	// steps: the errors first, then the warnings, at most MaxPipelineErrors
	// in all. ErrorsTotal are how many errors it has, Warnings how many
	// warnings: more than Errors tells when there are more than the cap.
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
	// Reused are the workflows a restart of the failed ones took over from
	// earlier pipelines.
	Reused []ReusedView `json:"reused,omitempty"`
	// Restart tells of a restart of failed workflows what it goes on from.
	Restart *PipelineRestart `json:"restart,omitempty"`
	// Deploy is what a deployment deploys to, absent of the others.
	Deploy *DeploymentView `json:"deploy,omitempty"`
	// MayRestart tells whether the reader may restart it, by their rights alone. A restart
	// of a deployment asks the rights of a deployment, and may be of one that failed.
	MayRestart bool `json:"may_restart,omitempty"`
	// MayDeploy tells whether the reader may deploy it: they may push, its repo allows
	// deployments, and it passed. A bot token may not, and one of a fork cannot be.
	MayDeploy bool `json:"may_deploy,omitempty"`
	// WaitedForBy are the restarts that took over a workflow of it that has not
	// ended: they do not pass if it is canceled.
	WaitedForBy []WaiterView `json:"waited_for_by,omitempty"`
	// Inputs are the outputs of other steps its steps have as input, at most
	// MaxSummaryInputs. The step tells all of its own.
	Inputs []StepInput `json:"inputs,omitempty"`
} //	@name	PipelineSummary

// WaiterView is a pipeline that waits for workflows of another.
type WaiterView struct {
	ID     int64 `json:"id"`
	Number int64 `json:"number"`
	// Workflows are their names, of a matrix each with its variant.
	Workflows []string `json:"workflows"`
} //	@name	WaiterView

// PipelineErrorView is an error or a warning of a pipeline itself: its
// config did not parse or does not compile, a secret may not be used for
// its event, a field is deprecated or unwise. Its text is the server's and
// may quote the config.
type PipelineErrorView struct {
	// Type is linter, deprecation, compiler, generic or bad_habit; more may
	// come.
	Type string `json:"type"`
	// Message is cut to MaxErrorText characters; "<type> error" when blank.
	Message string `json:"message"`
	// IsWarning: the pipeline ran all the same.
	IsWarning bool `json:"is_warning,omitempty"`
	// File and Field are where in the config it is, when known; Docs a page
	// that tells more, an http(s) URL of at most MaxDocsURL characters.
	File  string `json:"file,omitempty"`
	Field string `json:"field,omitempty"`
	Docs  string `json:"docs,omitempty"`

	// line is the one of a file that is no YAML: see placesOf.
	line int
} //	@name	PipelineErrorView

// PipelinePage is a page of the pipelines of a repo, newest first, as they
// were after the event EventID. NextCursor asks for the next page; none
// when this is the last.
type PipelinePage struct {
	Items      []PipelineView `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
	EventID    int64          `json:"event_id"`
} //	@name	PipelinePage

// links are the links of a pipeline: the server's own, and the forge's.
type repoLinks struct {
	host string
	// old leads to the pages of the old UI: the new one is not served
	old       bool
	commitURL func(repo *model.Repo, sha string) string // nil when the forge tells none
	// compareURL is of what changed between two commits, nil too
	compareURL func(repo *model.Repo, from, to string) string
	// pullURL is of a pull request, nil too
	pullURL func(repo *model.Repo, number int64) string
}

// Causes are the causes found of failed steps, by step id.
type Causes map[int64]*model.StepCause

// noCauses are the causes the result of a wait tells: none, so that it
// stays small.
var noCauses Causes

// of is the cause of the step as a view tells it: nil unless the step
// failed and has one. Its title is as the store keeps it, which made it fit.
func (c Causes) of(s *model.Step) *CauseView {
	cause := c[s.ID]
	if cause == nil || !summary.Failed(s.State) {
		return nil
	}
	return causeView(cause)
}

func causeView(cause *model.StepCause) *CauseView {
	return &CauseView{
		Kind: cause.Kind, Title: cause.Title, Line: cause.Line, Confidence: cause.Confidence, Untrusted: true,
	}
}

// pipelineInputs are what a view of a pipeline is made of besides the
// pipeline and its repo.
type pipelineInputs struct {
	links repoLinks
	// typical is how long such a pipeline takes, for its ETA: unknown when
	// 0.
	typical time.Duration
	now     time.Time
	// causes are those of its failed steps: noCauses for none.
	causes Causes
	// agents are the names of the agents of its workflows, by id: none for a
	// user not to be told them.
	agents map[int64]string
	// variables: the user is to be told the values of its variables.
	variables bool
	// waiting tells why a workflow does not start, by id: see waitingOf.
	waiting map[int64]*Waiting
	// restarts is how its workflows that did not pass stand, by its id: see
	// restartsOf.
	restarts map[int64]restarts.State
	// credited are the steps its workflows are credited with, by id: see creditedOf.
	credited map[int64]*model.Step
	// gone are the numbers of the pipelines its workflows were taken over from that
	// were deleted: see goneOf.
	gone map[int64]bool
}

// newPipelineView is the view of a pipeline with its workflows and their
// steps, which is not changed.
func newPipelineView(repo *model.Repo, p *model.Pipeline, in pipelineInputs) PipelineView {
	l, causes := in.links, in.causes
	total, ok, failed := summary.StepCounts(p)
	v := PipelineView{
		ID: p.ID, RepoID: repo.ID, Repo: repo.FullName, Number: p.Number,
		Trigger: string(p.Event), Cron: p.Cron, Branch: p.Branch, Commit: p.Commit, PullRequest: p.PullRequest,
		Title: cut(firstLine(titleOf(p))), Author: p.Author, AuthorAvatar: p.Avatar,
		Status:    string(p.Status),
		CreatedAt: TimeAt(p.Created), StartedAt: TimeAt(p.Started), FinishedAt: TimeAt(p.Finished),
		StepsTotal: total, StepsOK: ok, StepsFailed: failed, StepsCredited: stepsCredited(p.Workflows),
		URL: pipelineURL(l, repo, p.Number),
	}
	v.Approval = approvalOf(l, repo, p)
	v.Canceled = canceledOf(p)
	v.SourceBranch, v.TargetBranch = model.PullRequestBranches(p.Event, p.Refspec)
	v.FromFork = p.FromFork
	if by := in.restarts[p.ID].By; by != nil {
		v.SupersededBy, v.SupersededByID = by.Number, by.ID
	}
	if left, known := summary.ETA(p, in.typical, in.now); known {
		seconds := int64((left + time.Second - 1) / time.Second)
		v.ETAS = &seconds
	}
	if l.commitURL != nil && p.Commit != "" {
		v.CommitURL = l.commitURL(repo, p.Commit)
	}
	if p.PullRequest != "" {
		// a forge links the pull request of a pull request pipeline
		v.PullRequestURL = p.ForgeURL
	}
	if s := p.PathScope; s != nil && (len(s.Since)+len(s.Unrun) > 0 || s.Everything != "") {
		v.PathScope = &PathScopeView{Since: s.Since, Unrun: len(s.Unrun), Everything: string(s.Everything)}
	}
	for _, c := range p.Checkout {
		if c == nil {
			continue
		}
		v.Checkout = append(v.Checkout, CheckoutView{
			Name: c.Name, Repo: c.Repo, Branch: c.Branch, Rule: c.Rule, SHA: c.SHA,
			PrevSHA: c.PrevSHA, PrevNumber: c.PrevNumber, Moved: c.Moved,
		})
	}
	for _, e := range p.Errors {
		switch {
		case e == nil:
		case e.IsWarning:
			v.Warnings++
		case v.Error == "":
			v.Error = cut(oneLineOf(errorMessage(e)))
		}
	}
	v.FailedSteps = failedStepsOf(p.Workflows, causes, MaxFailedSteps)
	return v
}

func newStepView(w *model.Workflow, s *model.Step, causes Causes) StepView {
	v := StepView{
		ID: s.ID, PID: s.PID, Name: s.Name, WorkflowID: w.ID, Workflow: w.Name, Status: string(s.State),
		Ignored:    summary.Failed(s.State) && s.Failure == model.FailureIgnore,
		Background: s.Daemon(),
		StartedAt:  TimeAt(s.Started), FinishedAt: TimeAt(s.Finished), Error: cut(s.Error),
		Cause: causes.of(s),
	}
	if s.State.IsDone() && s.Started > 0 {
		code := s.ExitCode
		v.ExitCode = &code
		if s.Finished >= s.Started {
			d := s.Finished - s.Started
			v.DurationS = &d
		}
	}
	return v
}

// newAfterView tells of the after of a step, nil if it has none, or did not come to it.
func newAfterView(p *model.Pipeline, w *model.Workflow, s *model.Step) *AfterView {
	a := s.After
	switch {
	case a == nil && (s.AfterTimeout == 0 || !s.Running()):
		return nil
	case a == nil:
		v := &AfterView{Status: string(model.StatusPending)}
		if stopping(p, w) { // it is about to begin
			v.Until = TimeAt(afterEnd(p, w, p.Finished+stopTime+s.AfterTimeout))
		}
		return v
	}
	v := &AfterView{
		Status: string(a.State), StartedAt: TimeAt(a.Started), FinishedAt: TimeAt(a.Finished), Error: cut(a.Error),
		Commands: string(a.CommandsState), CommandsExitCode: &a.CommandsExitCode, CommandsFinishedAt: TimeAt(a.CommandsFinished), CommandsError: cut(a.CommandsError),
	}
	if a.Started > 0 {
		v.LogFrom = new(a.LogFrom + 1)
	}
	switch {
	case a.State != model.StatusRunning:
		if a.State == model.StatusSuccess || a.State == model.StatusFailure {
			v.ExitCode = &a.ExitCode
		}
	case s.Running():
		v.Until = TimeAt(afterEnd(p, w, a.Started+s.AfterTimeout))
	default: // its end was never told: the workflow was ended without its agent
		v.Status, v.FinishedAt = string(model.StatusKilled), TimeAt(s.Finished)
	}
	return v
}

// stopTime is how many seconds a container that is told to stop takes at most until it is
// gone, by the defaults of the backends.
const stopTime = 30

// afterEnd is when an after of the workflow that is stopped at own is gone at the latest:
// once the workflow was stopped, by a cancel or its timeout, all have AfterS left.
func afterEnd(p *model.Pipeline, w *model.Workflow, own int64) int64 {
	if stopping(p, w) {
		own = min(own, p.Finished+w.AfterS)
	}
	if w.TimeoutS > 0 && w.Started > 0 {
		own = min(own, w.Started+w.TimeoutS+w.AfterS)
	}
	return own + stopTime
}

func newSummary(repo *model.Repo, p *model.Pipeline, in pipelineInputs, eventID int64) *PipelineSummary {
	sum := &PipelineSummary{
		PipelineView: newPipelineView(repo, p, in),
		EventID:      eventID, PickedWorkflow: builder.SanitizePath(p.SelectedWorkflow),
		Workflows: make([]WorkflowView, 0, len(p.Workflows)),
	}
	if len(p.AdditionalVariables) > 0 {
		sum.VariableNames = slices.Sorted(maps.Keys(p.AdditionalVariables))
		if in.variables {
			sum.Variables = p.AdditionalVariables
		}
	}
	sum.Errors, sum.ErrorsTotal = pipelineErrors(p.Errors)
	restarted := in.restarts[p.ID]
	for _, w := range p.Workflows {
		wv := WorkflowView{
			ID: w.ID, PID: w.PID, Name: w.Name, Variant: VariantOf(w.Environ), Status: string(w.State), StartedAt: TimeAt(w.Started), FinishedAt: TimeAt(w.Finished),
			Error: cut(w.Error), Waiting: in.waiting[w.ID], SupersededBy: restarted.In[w.ID],
			Restart: newRestartView(w, in.credited), Steps: make([]StepView, 0, len(w.Children)),
		}
		if w.AgentID > 0 {
			wv.Agent = &AgentView{ID: w.AgentID, Name: in.agents[w.AgentID]}
		}
		if stopping(p, w) {
			wv.Stopping, wv.StoppingSince = true, TimeAt(p.Finished)
		}
		for _, s := range w.Children {
			sv := newStepView(w, s, in.causes)
			sv.ImageDigest, sv.After = s.ImageDigest, newAfterView(p, w, s)
			wv.Steps = append(wv.Steps, sv)
		}
		sum.Workflows = append(sum.Workflows, wv)
	}
	for _, r := range p.ReusedWorkflows {
		if r == nil {
			continue
		}
		v := NewReusedView(r)
		v.SupersededBy = restarted.In[r.WorkflowID]
		v.PipelineDeleted = in.gone[r.PipelineNumber]
		sum.Reused = append(sum.Reused, v)
	}
	return sum
}

// VariantOf names a workflow of a matrix among those of its name, by its
// variables.
func VariantOf(environ map[string]string) string {
	pairs := make([]string, 0, len(environ))
	for _, name := range slices.Sorted(maps.Keys(environ)) {
		pairs = append(pairs, name+"="+environ[name])
	}
	return cut(oneLineOf(strings.Join(pairs, " ")))
}

// stopping tells a workflow not ended of a pipeline canceled: the pipeline
// ends at the cancel, the workflow once its agent stopped it.
func stopping(p *model.Pipeline, w *model.Workflow) bool {
	return Canceled(p.Status) && w.Running()
}

// Canceled tells the status of a pipeline canceled, whose workflows may not
// have ended yet.
func Canceled(status model.StatusValue) bool {
	return status == model.StatusKilled || status == model.StatusCanceled
}

// pipelineErrors are the errors of a pipeline as a summary tells them,
// errors first and then warnings, each in the order the pipeline has them,
// at most MaxPipelineErrors in all; and how many errors it has.
func pipelineErrors(errs []*pipeline_errors.PipelineError) (out []PipelineErrorView, errors int) {
	for _, warnings := range []bool{false, true} {
		for _, e := range errs {
			if e == nil || e.IsWarning != warnings {
				continue
			}
			if !warnings {
				errors++
			}
			if len(out) == MaxPipelineErrors {
				continue
			}
			file, field, docs := e.Place()
			out = append(out, PipelineErrorView{
				Type: string(e.Type), Message: cutTo(errorMessage(e), MaxErrorText), IsWarning: e.IsWarning,
				File: cut(file), Field: cut(field), Docs: docsURL(docs), line: e.Line(),
			})
		}
	}
	return out, errors
}

// errorMessage is the text of an error, or "<type> error" when it has none.
func errorMessage(e *pipeline_errors.PipelineError) string {
	if m := strings.TrimSpace(e.Message); m != "" {
		return m
	}
	if e.Type == "" {
		return "error"
	}
	return string(e.Type) + " error"
}

// docsURL is a link to docs as a view tells it: an http(s) URL, whatever
// the case of its scheme, of at most MaxDocsURL characters; else none, as a
// cut URL leads nowhere.
func docsURL(s string) string {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return ""
	}
	if utf8.RuneCountInString(s) > MaxDocsURL || strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	return s
}

// ETag tells whether the summary changed: it does not change with the event
// the summary is after, nor with its ETA, which change without the pipeline.
func (s *PipelineSummary) ETag() string {
	c := *s
	c.EventID, c.ETAS = 0, nil
	return ETagOf(c)
}

// ETag tells whether the page changed, as PipelineSummary.ETag.
func (p *PipelinePage) ETag() string {
	c := *p
	c.EventID = 0
	c.Items = make([]PipelineView, len(p.Items))
	for i, v := range p.Items {
		v.ETAS = nil
		c.Items[i] = v
	}
	return ETagOf(c)
}

// ETagOf is the weak ETag of the JSON of v; "" if it has none.
func ETagOf(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return weakETag(sum[:])
}

// weakETag is the ETag of a sum. Weak: the same answer, compressed or not.
func weakETag(sum []byte) string {
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`
}

// TimeAt is a time of the store, in unix seconds, as API v2 tells it: RFC
// 3339 in UTC, "" for 0, a time not yet so.
func TimeAt(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

// titleOf is the title of a pipeline: of its pull request, or the message
// of its commit.
func titleOf(p *model.Pipeline) string {
	if p.Title != "" {
		return p.Title
	}
	return p.Message
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}

// cut cuts s to at most MaxText characters, ending with … when it did.
func cut(s string) string { return cutTo(s, MaxText) }

// cutTo cuts s to at most n characters, ending with … when it did.
func cutTo(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// oneLineOf is s on one line: its lines joined by spaces.
func oneLineOf(s string) string { return strings.Join(strings.Fields(s), " ") }

// pipelineURL is the link of the page of a pipeline of the repo.
func pipelineURL(l repoLinks, repo *model.Repo, number int64) string {
	owner, name := repo.Owner, repo.Name
	if owner == "" || name == "" {
		// the owner may hold slashes, as GitLab's groups do
		if i := strings.LastIndexByte(repo.FullName, '/'); i >= 0 {
			owner, name = repo.FullName[:i], repo.FullName[i+1:]
		}
	}
	return links.PageURL(l.old, l.host, repo.ID, owner, name, number, 0)
}

// StepPartOf is the part of a step a query names, if any.
func StepPartOf(s string) (model.StepPart, error) {
	switch part := model.StepPart(s); part {
	case "", model.PartCommands, model.PartAfter:
		return part, nil
	default:
		return "", InvalidError("part: want %s or %s", model.PartCommands, model.PartAfter)
	}
}
