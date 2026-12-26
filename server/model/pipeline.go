// Copyright 2021 Woodpecker Authors
// Copyright 2018 Drone.IO Inc.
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
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
)

type Pipeline struct {
	ID                   int64                   `json:"id"                         xorm:"pk autoincr 'id'"`
	RepoID               int64                   `json:"-"                          xorm:"UNIQUE(s) INDEX(pipelines_repo_branch) INDEX(pipelines_repo_commit) INDEX(pipelines_repo_pull_request) INDEX(pipelines_repo_status) INDEX(pipelines_repo_source_branch) INDEX(pipelines_repo_author) INDEX(pipelines_repo_event) INDEX(pipelines_repo_event_branch) INDEX(pipelines_repo_cron) 'repo_id'"`
	Number               int64                   `json:"number"                     xorm:"UNIQUE(s) 'number'"`
	Author               string                  `json:"author"                     xorm:"INDEX INDEX(pipelines_repo_author) 'author'"` // TODO: only // The user sending the webhook data or triggering the pipeline event
	Parent               int64                   `json:"parent"                     xorm:"parent"`
	FirstNumber          int64                   `json:"-"                          xorm:"first_number"` // of a restart, the number of the first pipeline of its chain
	Event                WebhookEvent            `json:"event"                      xorm:"INDEX(pipelines_repo_event) INDEX(pipelines_repo_event_branch) 'event'"`
	EventReason          []string                `json:"event_reason"               xorm:"json 'event_reason'"`
	Status               StatusValue             `json:"status"                     xorm:"INDEX INDEX(pipelines_repo_status) 'status'"`
	Errors               []*errors.PipelineError `json:"errors"                     xorm:"json 'errors'"`
	Created              int64                   `json:"created"                    xorm:"'created' NOT NULL DEFAULT 0 created INDEX"`
	Updated              int64                   `json:"updated"                    xorm:"'updated' NOT NULL DEFAULT 0 updated"`
	Started              int64                   `json:"started"                    xorm:"started"`
	Finished             int64                   `json:"finished"                   xorm:"INDEX 'finished'"`
	DeployTo             string                  `json:"deploy_to"                  xorm:"deploy"`
	DeployTask           string                  `json:"deploy_task"                xorm:"deploy_task"`
	Commit               string                  `json:"commit"                     xorm:"INDEX(pipelines_repo_commit) 'commit'"`
	Branch               string                  `json:"branch"                     xorm:"INDEX(pipelines_repo_branch) INDEX(pipelines_repo_event_branch) 'branch'"`
	RerunCount           int64                   `json:"rerun_count"                xorm:"rerun_count"`
	PartialRestart       bool                    `json:"partial_restart"            xorm:"partial_restart"`                  // set if the pipeline only reruns the failed workflows of its parent
	EstimateS            int64                   `json:"-"                          xorm:"NOT NULL DEFAULT 0 'estimate_s'"`  // about how many seconds a partial restart takes, by its plan; 0 if not known
	ReusedWorkflows      []*ReusedWorkflow       `json:"reused_workflows,omitempty" xorm:"json LONGTEXT 'reused_workflows'"` // the workflows a partial restart took over from earlier pipelines
	Ref                  string                  `json:"ref"                        xorm:"ref"`
	Refspec              string                  `json:"refspec"                    xorm:"refspec"`
	Avatar               string                  `json:"author_avatar"              xorm:"varchar(500) avatar"` // TODO: only & rename to AuthorAvatar // Avatar URL of the author of the commit
	ForgeURL             string                  `json:"forge_url"                  xorm:"forge_url"`
	Reviewer             string                  `json:"reviewed_by"                xorm:"reviewer"`
	Reviewed             int64                   `json:"reviewed"                   xorm:"reviewed"`
	Approval             *PipelineApproval       `json:"approval,omitempty"         xorm:"json 'approval'"` // the setting it waits, or waited, for an approval by; nil for one that never did
	CancelInfo           *CancelInfo             `json:"cancel_info,omitempty"      xorm:"json 'cancel_info'"`
	Workflows            []*Workflow             `json:"workflows,omitempty"        xorm:"-"`
	ChangedFiles         []string                `json:"changed_files,omitempty"    xorm:"LONGTEXT 'changed_files'"`
	AdditionalVariables  map[string]string       `json:"variables,omitempty"        xorm:"json 'additional_variables'"`
	PullRequestLabels    []string                `json:"pr_labels,omitempty"        xorm:"json 'pr_labels'"`
	PullRequestMilestone string                  `json:"pr_milestone,omitempty"     xorm:"pr_milestone"`
	PullRequestDraft     bool                    `json:"pr_draft,omitempty"         xorm:"pr_draft"`
	Cron                 string                  `json:"cron,omitempty"             xorm:"INDEX(pipelines_repo_cron) 'cron'"` // name of the cron job
	FromFork             bool                    `json:"from_fork,omitempty"        xorm:"from_fork"`
	// CanceledByToken is the name of the bot token it was canceled with, "" if with none.
	// API v1, which guests may read, does not tell it.
	CanceledByToken string `json:"-" xorm:"varchar(100) NOT NULL DEFAULT '' 'canceled_by_token'"`
	// PullRequest is the number of the pull request of a pull request
	// event, as the forge numbers it ("" for other events): the number
	// CI_COMMIT_PULL_REQUEST has, see PullRequestOf. Pipelines created
	// before the column have none.
	PullRequest string `json:"pull_request,omitempty" xorm:"INDEX(pipelines_repo_pull_request) 'pull_request'"`
	// SourceBranch is the branch a pull request pipeline is from ("" for
	// other events), to find the pipelines of the work on a branch: see
	// SourceBranchOf. Pipelines created before the column have none.
	SourceBranch string `json:"source_branch,omitempty" xorm:"NOT NULL DEFAULT '' INDEX(pipelines_repo_source_branch) 'source_branch'"`
	// Checkout are the other repositories the workflows check out, at the
	// revisions resolved when the pipeline was created; a restart keeps
	// them.
	Checkout []*CheckoutRepo `json:"checkout,omitempty" xorm:"json 'checkout'"`
	// PathScope is what its path filters count beside ChangedFiles, of a push to
	// the default branch; nil for others.
	PathScope *PathScope `json:"path_scope,omitempty" xorm:"json 'path_scope'"`
	// OpenPushes are the changes of that scope, once read. They are not stored.
	OpenPushes *OpenPushes `json:"-" xorm:"-"`
	// FilesUnknown is set by the forge when it did not tell all changed files of
	// a push. It is not stored, PathScope keeps it.
	FilesUnknown bool `json:"-" xorm:"-"`
	// Before is the commit the branch was at before a push, as the forge tells
	// it, zeros of a new branch. It is not stored, PathScope keeps it.
	Before string `json:"-" xorm:"-"`
	// EndedAt is when this server process wrote the end of the pipeline, on
	// its clock, for the event of the end; zero when it did not, or it is
	// not known. It is not stored.
	EndedAt time.Time `json:"-" xorm:"-"`
	// PullUpdatedAt is when the pull request of a webhook was last updated, by
	// the forge's clock, unix seconds; zero when the webhook does not tell. It
	// is not stored.
	PullUpdatedAt int64 `json:"-" xorm:"-"`

	// Restarted are the numbers of the restarts that ran again its workflows
	// that did not pass, its own and those it took over, by id: nil when they
	// were not read. It is not stored.
	Restarted map[int64]int64 `json:"-" xorm:"-"`

	// NeverRuns: nothing in the config can run on the cron the pipeline is of. It
	// is not stored.
	NeverRuns bool `json:"-" xorm:"-"`

	// Request is the request with an idempotency key that makes the pipeline, or a
	// restart of it: it is stored with the one made. It is not read back.
	Request *RequestKey `json:"-" xorm:"-"`

	SelectedWorkflow string `json:"selected_workflow,omitempty" xorm:"selected_workflow"` // only run this workflow and its hard dependencies
	Version          string `json:"version"                     xorm:"'version'"`

	// Ongoing Work: https://github.com/woodpecker-ci/woodpecker/pull/4626
	// // New
	Release  *Release `json:"release,omitempty"   xorm:"json 'release'"`
	TagTitle string   `json:"tag_title,omitempty" xorm:"tag_title"`
	// // Deprecated
	Title     string `json:"title"        xorm:"title"`
	Message   string `json:"message"      xorm:"TEXT 'message'"`
	Timestamp int64  `json:"timestamp"    xorm:"'timestamp'"`
	Sender    string `json:"sender"       xorm:"sender"` // uses reported user for webhooks and name of cron for cron pipelines
	Email     string `json:"author_email" xorm:"varchar(500) email"`
}

// PipelineApproval is the setting that holds a pipeline until it is approved. It is
// kept with the pipeline, as the setting may change before that.
type PipelineApproval struct {
	// RequiredFor are the pipelines the setting holds: forks, pull_requests or
	// all_events.
	RequiredFor ApprovalMode `json:"required_for" swaggertype:"string"`
	// Level is where it was set.
	Level SettingsLevel `json:"level" swaggertype:"string"`
} //	@name	PipelineApproval

// APIPipeline TODO remove deprecated properties in next major.
type APIPipeline struct {
	*Pipeline

	IsPrerelease bool `json:"is_prerelease,omitempty"` // deprecated, use release.is_prerelease instead

	// CanRestartFailed tells whether the failed workflows of the pipeline can
	// be restarted on their own, see CanRestartFailed. Only set when the
	// pipeline comes with its workflows, omitted otherwise.
	CanRestartFailed *bool `json:"can_restart_failed,omitempty"`
} //	@name	Pipeline

// ReusedWorkflow is a workflow a partial restart did not run again but took
// over from the pipeline it ran in, or still runs in: the pipeline that took
// it over ends once it ended too, and its state counts.
type ReusedWorkflow struct {
	Name           string            `json:"name"`
	Environ        map[string]string `json:"environ,omitempty"`
	AxisID         int               `json:"axis_id,omitempty"`
	PipelineNumber int64             `json:"pipeline_number"`
	WorkflowID     int64             `json:"workflow_id"`
	State          StatusValue       `json:"state"`
	// AwaitsRerun: it depends on a workflow that runs again, but could not run
	// with it, as it had not ended itself, or depends on one that had not.
	// However it ends in its own pipeline, it did not pass after the rerun:
	// another restart runs it.
	AwaitsRerun bool `json:"awaits_rerun,omitempty"`
	// TakenLive: it had not ended when it was taken over.
	TakenLive bool `json:"taken_live,omitempty"`
	// OtherVariables are the names of the variables it ran with as they are not in the
	// pipeline that took it over: missing, or of another value.
	OtherVariables []string `json:"other_variables,omitempty"`
} //	@name	ReusedWorkflow

// TookOver is the pipeline that has the workflow now: the last of its restarts, newest
// first, that took it over and could start; nil if none did.
func TookOver(restarts []*Pipeline, workflowID int64) *Pipeline {
	for _, p := range restarts {
		if !p.EndedByError() && slices.ContainsFunc(p.ReusedWorkflows, func(r *ReusedWorkflow) bool { return r.WorkflowID == workflowID }) {
			return p
		}
	}
	return nil
}

// Outcome is what the workflow counts as in the pipeline that took it over:
// its state, but a failure for one ended that awaits its rerun.
func (r *ReusedWorkflow) Outcome() StatusValue {
	if r.AwaitsRerun && r.State.IsDone() {
		return StatusFailure
	}
	return r.State
}

// Restartable tells whether the outcome of the workflow counts for a restart
// of the failed workflows of the pipeline that took it over, of the status
// given: not while it has not ended, as it runs in another pipeline and holds
// nothing back, nor, before the pipeline ended, for one that awaits its rerun.
func (r *ReusedWorkflow) Restartable(status StatusValue) bool {
	return r.State.IsDone() && (!r.AwaitsRerun || status.IsDone())
}

// ReusedWorkflowNumbers maps each reused workflow to the number of the
// pipeline it ran in. A variant of a matrix workflow is named like its forge
// status, "name/axis", as its variants may have run in different pipelines.
func (p *Pipeline) ReusedWorkflowNumbers() map[string]int64 {
	if len(p.ReusedWorkflows) == 0 {
		return nil
	}
	numbers := make(map[string]int64, len(p.ReusedWorkflows))
	for _, r := range p.ReusedWorkflows {
		if r.PipelineNumber == 0 {
			continue // new in the config, it awaits its first run
		}
		name := r.Name
		if r.AxisID > 0 {
			name = fmt.Sprintf("%s/%d", r.Name, r.AxisID)
		}
		numbers[name] = r.PipelineNumber
	}
	return numbers
}

// CanRestartFailed tells whether a pipeline with the given status and states
// of its workflows has workflows to restart on their own: it has a workflow
// that failed, its others running on or not, or it was canceled (killed), none
// of its workflows runs any more and one did not pass. One not started yet may
// have taken over a workflow that failed. Restarting the failed workflows
// reruns the ones that failed or were skipped, as a cancel skips the ones not
// started yet; the ones running on are taken over.
func CanRestartFailed(status StatusValue, workflowStates []StatusValue) bool {
	switch status {
	case StatusBlocked, StatusCreated, StatusDeclined:
		return false
	}
	running := !status.IsDone()
	canceled := status == StatusKilled || status == StatusCanceled
	anyFailed, anyNotPassed := false, false
	for _, state := range workflowStates {
		switch {
		case state == StatusPending || state == StatusRunning:
			if !running {
				return false
			}
		case state.IsFailure():
			anyFailed, anyNotPassed = true, true
		case state == StatusSkipped || state == StatusCanceled:
			anyNotPassed = true
		}
	}
	return anyNotPassed && (anyFailed || canceled)
}

// RestartCounts tells whether the pipeline, a restart of failed workflows, is
// gone on from: not one that a person or a newer push canceled, nor one that
// was never set up. One canceled by a step of its own ended red. Of one with errors
// of its own its Workflows tell: some may have run, and lost the others.
func (p *Pipeline) RestartCounts() bool {
	if p.CancelInfo != nil && p.CancelInfo.CanceledByStep == "" {
		return false
	}
	return !p.EndedByError() || slices.ContainsFunc(p.Workflows, func(w *Workflow) bool { return w.Started != 0 })
}

// EndedByError tells whether the pipeline ended with errors of its own, not only by
// how its workflows did.
func (p *Pipeline) EndedByError() bool {
	return p.Status == StatusError && slices.ContainsFunc(p.Errors, func(e *errors.PipelineError) bool { return e != nil && !e.IsWarning })
}

// EndedWhole tells that the pipeline ended and none of its own workflows, all
// loaded, runs any more: a cancel ends it before its agents stop. The
// workflows it took over from another pipeline are that one's.
func (p *Pipeline) EndedWhole() bool {
	return p.Status.IsDone() && !IsThereRunningStage(p.Workflows)
}

// TableName return database table name for xorm.
func (Pipeline) TableName() string {
	return "pipelines"
}

func (p *Pipeline) ToAPIModel() *APIPipeline {
	ap := &APIPipeline{
		Pipeline: p,
	}
	if p.Workflows != nil {
		states := make([]StatusValue, 0, len(p.Workflows))
		// one restarted while the pipeline runs is the restart's
		restarted := func(id, supersededBy int64) bool {
			if p.Restarted != nil {
				supersededBy = p.Restarted[id]
			}
			return supersededBy != 0 && !p.Status.IsDone()
		}
		for _, wf := range p.Workflows {
			if !restarted(wf.ID, wf.SupersededBy) {
				states = append(states, wf.State)
			}
		}
		for _, r := range p.ReusedWorkflows {
			if r.Restartable(p.Status) && !restarted(r.WorkflowID, 0) {
				states = append(states, r.Outcome())
			}
		}
		// the forge shows one status for all workflows of a deployment: it is
		// restarted once it ended
		can := CanRestartFailed(p.Status, states) && (p.Status.IsDone() || p.Event != EventDeploy)
		ap.CanRestartFailed = &can
	}

	switch p.Event {
	case EventCron:
		ap.Message = p.Cron
		ap.Sender = p.Cron
	case EventTag:
		ap.Message = fmt.Sprintf("created tag %s", p.TagTitle)
	case EventRelease:
		ap.Message = "created release " + p.TagTitle
		if p.Release != nil {
			ap.Title = p.Release.Title
			ap.Message = "created release " + p.Release.Title
			ap.IsPrerelease = p.Release.IsPrerelease
		}
	}

	return ap
}

type PipelineFilter struct {
	Before      int64
	After       int64
	Branch      string
	Events      []WebhookEvent
	RefContains string
	Status      StatusValue
	// Whole leaves out the restarts of failed workflows, which ran a part.
	Whole bool
}

// PipelineQuery selects the pipelines of a repo, newest first: those with
// an id below Before (any if 0), on Branch, of Commit (a full sha or the
// start of one), of the pull request PullRequest, in one of Statuses, of
// one of Events, by Author (a login), with the Number; at most Limit of
// them. A field left zero selects any.
type PipelineQuery struct {
	Before int64
	Number int64
	Branch string
	// HeadBranch selects the pipelines of the work on a branch: the pushes
	// to it and the pull requests from it, not those into it.
	HeadBranch string
	// BranchContains selects the pipelines of the work on the branches with
	// this in their name, whatever its case: the pull requests from them,
	// those of forks too, and the other pipelines of them. It is not used
	// with HeadBranch.
	BranchContains string
	Commit         string
	PullRequest    string
	Statuses       []StatusValue
	Events         []WebhookEvent
	Author         string
	// PullRequests selects the pipelines of one of the pull requests, by
	// number; Commits those of one of the whole shas; Cron those the cron
	// with the name made.
	PullRequests []string
	Commits      []string
	Cron         string
	// First selects the pipeline with the number and all restarts that go back to
	// it (Pipeline.FirstNumber).
	First int64
	// IDs selects the pipelines with one of the ids; After those with an id
	// above it. Oldest gives them oldest first.
	IDs    []int64
	After  int64
	Oldest bool
	Limit  int
	// Bare reads only the id, the number and PartialRestart of each: what else
	// a pipeline has may be large. It is not used with HeadBranch or
	// BranchContains.
	Bare bool
}

// PullHeadEvents are the events of the pipelines that tell of the commits of a
// pull request.
var PullHeadEvents = []WebhookEvent{EventPull}

// PipelineGroup counts the pipelines of a pull request on a commit, with
// the id of the newest of them.
type PipelineGroup struct {
	PullRequest string `xorm:"pull_request"`
	Commit      string `xorm:"commit"`
	Newest      int64  `xorm:"newest"`
	Count       int    `xorm:"n"`
}

// IsMultiPipeline checks if step list contain more than one parent step.
func (p Pipeline) IsMultiPipeline() bool {
	return len(p.Workflows) > 1
}

// IsPullRequest checks if it's a PR event.
func (p Pipeline) IsPullRequest() bool {
	return metadata.Event(p.Event).IsPull()
}

type PipelineOptions struct {
	Message   string            `json:"message"`
	Branch    string            `json:"branch"`
	Variables map[string]string `json:"variables"`
	Workflow  string            `json:"workflow,omitempty"` // only run this workflow and its hard dependencies
} //	@name	PipelineOptions

type Release struct {
	Title        string `json:"title,omitempty"`
	IsPrerelease bool   `json:"is_prerelease,omitempty"`
} //	@name	Release

type CancelInfo struct {
	CanceledByUser string `json:"canceled_by_user,omitempty"`
	SupersededBy   int64  `json:"superseded_by,omitempty"`
	CanceledByStep string `json:"canceled_by_step,omitempty"`
	// CanceledByToken is the name of the bot token of the user it was canceled with, for
	// Cancel alone: it is kept, and read, as CanceledByToken of the pipeline.
	CanceledByToken string `json:"-"`
} //	@name	CancelInfo

// pullRequestNumber is the number of a pull request in the ref of its
// pipeline, as every forge writes it (refs/pull/7/head,
// refs/merge-requests/7/head, refs/pull-requests/7/from).
var pullRequestNumber = regexp.MustCompile(`^refs/(?:pull|merge-requests|pull-requests)/(\d+)/`)

// PullRequestBranches are the branch a pipeline of the event and refspec
// is from and the one it goes into: of a pull request, the branches of its
// refspec, source:target on every forge, as CI_COMMIT_SOURCE_BRANCH and
// CI_COMMIT_TARGET_BRANCH have them; "" for other events. Branch is not one
// of them: some forges keep the source there, others the target.
func PullRequestBranches(event WebhookEvent, refspec string) (source, target string) {
	if !metadata.Event(event).IsPull() {
		return "", ""
	}
	return metadata.SourceTargetBranches(refspec)
}

// SourceBranchOf is the branch a pipeline of the event and refspec is from,
// see PullRequestBranches.
func SourceBranchOf(event WebhookEvent, refspec string) string {
	source, _ := PullRequestBranches(event, refspec)
	return source
}

// PullRequestOf is the number of the pull request of a pipeline of the
// event and ref; "" if the event is not of a pull request, or its ref is of a
// branch, as Bitbucket has it of a merged one.
func PullRequestOf(event WebhookEvent, ref string) string {
	if !metadata.Event(event).IsPull() {
		return ""
	}
	if found := pullRequestNumber.FindStringSubmatch(ref); found != nil {
		return found[1]
	}
	return ""
}

// minSHA are the fewest digits a forge shortens the sha of a commit to.
const minSHA = 7

// IsCommit tells whether the pipeline is of the commit; some forges tell a shorter
// sha in one place than in another. Of a sha that is not told it is: nothing says it
// is not.
func (p *Pipeline) IsCommit(sha string) bool {
	if sha == "" || p.Commit == "" {
		return true
	}
	n := min(len(sha), len(p.Commit))
	return n >= minSHA && strings.EqualFold(sha[:n], p.Commit[:n])
}

// PullNumber is the number of the pull request whose commits the pipeline runs
// on, 0 for one of none.
func (p *Pipeline) PullNumber() int64 {
	if !slices.Contains(PullHeadEvents, p.Event) {
		return 0
	}
	return p.AnyPullNumber()
}

// InRepo names what has a number of its own in each repo.
type InRepo struct{ RepoID, Number int64 }

// OfPull tells whether the commit of the pipeline is one of a pull request: also of a
// deployment made out of the pipeline of one, which has its branches still.
func (p *Pipeline) OfPull() bool {
	_, target := metadata.SourceTargetBranches(p.Refspec)
	return p.IsPullRequest() || target != "" || p.AnyPullNumber() != 0
}

// AnyPullNumber is the number of the pull request the commit of the pipeline is of,
// see OfPull, whatever the event: 0 for one of none, and when it is not known.
func (p *Pipeline) AnyPullNumber() int64 {
	number, err := strconv.ParseInt(cmp.Or(p.PullRequest, PullRequestOf(EventPull, p.Ref)), 10, 64)
	if err != nil {
		return 0
	}
	return number
}
