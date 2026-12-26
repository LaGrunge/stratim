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
)

const (
	pathPullsV2  = "%s/api/v2/pulls"
	pathPullV2   = "%s/api/v2/pulls/%s/%s/%d"
	pathHeadsV2  = "%s/api/v2/heads"
	pathStatesV2 = "%s/api/v2/repos/state"
	pathPeopleV2 = "%s/api/v2/people"
)

// PullView is a pull request with the CI of its head commit: the twin
// of the server's view.PullView.
type PullView struct {
	Repo         string   `json:"repo"`
	RepoID       int64    `json:"repo_id"`
	Number       int64    `json:"number"`
	Title        string   `json:"title"`
	Tickets      []Ticket `json:"tickets,omitempty"`
	Author       string   `json:"author,omitempty"`
	AuthorAvatar string   `json:"author_avatar,omitempty"`
	AuthorBot    bool     `json:"author_bot,omitempty"`
	Draft        bool     `json:"draft"`
	SourceBranch string   `json:"source_branch,omitempty"`
	// FromFork: SourceBranch is a branch of another repo.
	FromFork     bool   `json:"from_fork,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`
	HeadSHA      string `json:"head_sha,omitempty"`
	URL          string `json:"url,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	// State is open, closed or merged, or unknown when only its pipelines
	// tell of it. Those of a list are open.
	State string `json:"state,omitempty"`
	// SyncedAt is when its forge last told of it.
	SyncedAt string `json:"synced_at,omitempty"`
	// Reviews is of an open one whether its reviews are known: read, unread or
	// unsupported by its forge. Reviewers are who was asked for a review or gave
	// one; ReviewsReadAt is when its forge was last asked for them, empty when
	// they are not known.
	Reviews       string         `json:"reviews,omitempty"`
	Reviewers     []PullReviewer `json:"reviewers,omitempty"`
	ReviewsReadAt string         `json:"reviews_read_at,omitempty"`
	// ThreadsOpen are the threads on its code that wait for the author; nil when
	// they are not known.
	ThreadsOpen *int `json:"threads_open,omitempty"`
	// Mergeable is yes, no or unknown; MergeState ready, behind, blocked,
	// conflicts or unknown. ConflictSince and BehindSince are told until it is
	// known not to be so any more.
	Mergeable     string `json:"mergeable,omitempty"`
	MergeState    string `json:"merge_state,omitempty"`
	ConflictSince string `json:"conflict_since,omitempty"`
	BehindSince   string `json:"behind_since,omitempty"`
	// ReviewsStale: the reviews and whether it merges are as they were a while
	// ago.
	ReviewsStale bool `json:"reviews_stale,omitempty"`
	// Group is what it waits for while it is open, since WaitingSince; MoverRole
	// is author, reviewer, admin, main_owner or none, Movers their logins. Also
	// are the other obstacles, Orphan is why nobody will ever move it.
	Group        string   `json:"group,omitempty"`
	MoverRole    string   `json:"mover_role,omitempty"`
	Movers       []string `json:"movers,omitempty"`
	WaitingSince string   `json:"waiting_since,omitempty"`
	Also         []string `json:"also,omitempty"`
	Orphan       string   `json:"orphan,omitempty"`
	// Unreviewed: its group is one of the approved though nobody approved it, as
	// its repo requires no review.
	Unreviewed bool `json:"unreviewed,omitempty"`
	// Unanswered are those whose word the author has yet to answer.
	Unanswered []PullUnanswered `json:"unanswered,omitempty"`
	// Bucket is fix_ci (its head failed, or runs and will), rerun_ci, approve,
	// running or green.
	Bucket    string         `json:"bucket"`
	Since     string         `json:"since,omitempty"`
	Attempt   int            `json:"attempt"`
	Head      *PipelineView  `json:"head"`
	Workflows []WorkflowChip `json:"workflows"`
}

// PullReviewer is a reviewer of a pull request, or a team that is asked. State
// is approved, changes_requested, commented or dismissed, empty before a review.
// Task is the review they owe since TaskSince: review, re_review or none.
type PullReviewer struct {
	Login      string `json:"login"`
	Avatar     string `json:"avatar,omitempty"`
	Team       bool   `json:"team"`
	Requested  bool   `json:"requested"`
	State      string `json:"state,omitempty"`
	ReviewedAt string `json:"reviewed_at,omitempty"`
	Task       string `json:"task,omitempty"`
	TaskSince  string `json:"task_since,omitempty"`
}

// PullUnanswered is somebody who waits since Since for an answer of the author.
type PullUnanswered struct {
	Login  string `json:"login"`
	Avatar string `json:"avatar,omitempty"`
	Since  string `json:"since"`
}

// WorkflowChip is a workflow by its name and status.
type WorkflowChip struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// PullCounts count the open pull requests by bucket.
type PullCounts struct {
	FixCI   int `json:"fix_ci"`
	RerunCI int `json:"rerun_ci"`
	Approve int `json:"approve"`
	Running int `json:"running"`
	Green   int `json:"green"`
	Total   int `json:"total"`
}

// RepoError tells of a repo whose forge did not list its pull requests.
type RepoError struct {
	Repo string `json:"repo"`
	Code string `json:"code"`
}

// PullList are the open pull requests of repos.
type PullList struct {
	Items  []PullView `json:"items"`
	Counts PullCounts `json:"counts"`
	// Moves are the pull requests in which the user has something to do.
	Moves int `json:"moves"`
	// Nobody are those nobody will move.
	Nobody int `json:"nobody,omitempty"`
	// ReviewsUnread and ReviewsUnsupported are how many have reviews that are
	// not read yet, or that the forge does not tell of.
	ReviewsUnread      int         `json:"reviews_unread,omitempty"`
	ReviewsUnsupported int         `json:"reviews_unsupported,omitempty"`
	Errors             []RepoError `json:"errors,omitempty"`
	// ReviewersSilentAfterS is how long, in seconds, reviewers may be silent
	// before the group is reviewers_silent.
	ReviewersSilentAfterS int64 `json:"reviewers_silent_after_s"`
	EventID               int64 `json:"event_id"`
}

// PullDetail is a pull request with its pipelines grouped by commit.
type PullDetail struct {
	Pull    PullView     `json:"pull"`
	Commits []PullCommit `json:"commits"`
	Rows    []string     `json:"rows"`
	EventID int64        `json:"event_id"`
}

// PullCommit is a commit of a pull request with its pipelines.
type PullCommit struct {
	SHA      string        `json:"sha"`
	Title    string        `json:"title,omitempty"`
	IsHead   bool          `json:"is_head"`
	Attempts []PullAttempt `json:"attempts"`
}

// PullAttempt is a pipeline of a commit of a pull request.
type PullAttempt struct {
	Pipeline   PipelineView   `json:"pipeline"`
	Attempt    int            `json:"attempt"`
	Superseded bool           `json:"superseded"`
	Workflows  []WorkflowCell `json:"workflows"`
}

// WorkflowCell is a workflow of an attempt.
type WorkflowCell struct {
	Name       string         `json:"name"`
	PID        int            `json:"pid"`
	Status     string         `json:"status"`
	DurationS  *int64         `json:"duration_s,omitempty"`
	FailedStep *FailedStepRef `json:"failed_step"`
	// FailedStepNames are the names of all its steps that failed, that of
	// FailedStep first.
	FailedStepNames []string `json:"failed_step_names,omitempty"`
	Flaky           bool     `json:"flaky"`
}

// FailedStepRef is a failed step, with the title of its cause once found.
type FailedStepRef struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CauseTitle string `json:"cause_title,omitempty"`
}

// HeadView is the default branch of a repo, or a cron of it, with its last
// runs.
type HeadView struct {
	Repo   string `json:"repo"`
	RepoID int64  `json:"repo_id"`
	// Kind is branch or cron.
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Branch string `json:"branch"`
	// Disabled tells of a cron that is off: its state is none.
	Disabled bool   `json:"disabled,omitempty"`
	Schedule string `json:"schedule,omitempty"`
	NextAt   string `json:"next_at,omitempty"`
	// Missed is the last run of a cron that could not start, until one does.
	Missed *HeadMissed `json:"missed,omitempty"`
	// State is green, red, running or none.
	State string `json:"state"`
	// WaitingSince is since when the newest run waits for an agent.
	WaitingSince string       `json:"waiting_since,omitempty"`
	RedSince     *PipelineRef `json:"red_since"`
	LastGreen    *PipelineRef `json:"last_green"`
	// Commit is that of the newest run.
	Commit *HeadCommit `json:"commit"`
	Runs   []RunCell   `json:"runs"`
	// FailedSteps are the first of the FailedStepsTotal of the newest red run.
	FailedSteps      []StepView `json:"failed_steps"`
	FailedStepsTotal int        `json:"failed_steps_total"`
	// Break is how it is broken, when it is red.
	Break *HeadBreak `json:"break"`
}

// HeadCommit is the commit of a run.
type HeadCommit struct {
	SHA    string `json:"sha"`
	Author string `json:"author,omitempty"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
}

// HeadBreak is how a default branch or a cron is broken: who is to repair it,
// whether two runs in a row failed the same, since which run, and the pushes since
// the last green one, the newest of the SuspectsTotal.
type HeadBreak struct {
	Owner         string         `json:"owner"`
	Confirmed     bool           `json:"confirmed"`
	RedSince      *BreakRun      `json:"red_since"`
	LastGreen     *BreakRun      `json:"last_green"`
	Suspects      []BreakSuspect `json:"suspects"`
	SuspectsTotal int64          `json:"suspects_total"`
	CompareURL    string         `json:"compare_url,omitempty"`
}

// BreakRun is a run a HeadBreak is told by.
type BreakRun struct {
	ID         int64  `json:"id"`
	Number     int64  `json:"number"`
	FinishedAt string `json:"finished_at,omitempty"`
	Commit     string `json:"commit"`
	CommitURL  string `json:"commit_url,omitempty"`
}

// BreakSuspect is a push that may have broken a branch, by the pipeline it made.
type BreakSuspect struct {
	PipelineID  int64  `json:"pipeline_id"`
	Number      int64  `json:"number"`
	Commit      string `json:"commit"`
	CommitURL   string `json:"commit_url,omitempty"`
	Author      string `json:"author,omitempty"`
	Title       string `json:"title,omitempty"`
	PullRequest int64  `json:"pull_request,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// HeadMissed is a run of a cron that could not start: when it was due, why, as
// a code and in words, and when it is tried again, if it is.
type HeadMissed struct {
	At      string `json:"at"`
	Code    string `json:"code"`
	Text    string `json:"text"`
	RetryAt string `json:"retry_at,omitempty"`
}

// PipelineRef is a pipeline by its id and number.
type PipelineRef struct {
	ID         int64  `json:"id"`
	Number     int64  `json:"number"`
	FinishedAt string `json:"finished_at,omitempty"`
}

// RunCell is a run of a HeadView.
type RunCell struct {
	ID         int64  `json:"id"`
	Number     int64  `json:"number"`
	Status     string `json:"status"`
	DurationS  *int64 `json:"duration_s,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	Title      string `json:"title,omitempty"`
	CauseTitle string `json:"cause_title,omitempty"`
}

// HeadList are the default branches and crons of repos.
type HeadList struct {
	Items []HeadView `json:"items"`
	// Moves are those the user is to repair.
	Moves   int   `json:"moves"`
	EventID int64 `json:"event_id"`
}

// RepoState is how a repo is: State is red when its default branch or an enabled
// cron is, or a cron did not start, else that of Main, the default branch. The
// numbers of its pull requests are nil while they are not known.
type RepoState struct {
	Repo        string `json:"repo"`
	RepoID      int64  `json:"repo_id"`
	State       string `json:"state"`
	Main        string `json:"main"`
	MainRunning bool   `json:"main_running"`
	CronsRed    int    `json:"crons_red"`
	CronsMissed int    `json:"crons_missed"`
	PullsOpen   *int   `json:"pulls_open,omitempty"`
	PullsRed    *int   `json:"pulls_red,omitempty"`
}

// RepoStateList are the states of repos. Errors tells of those whose pull
// requests are not known, or not as they are now.
type RepoStateList struct {
	Items   []RepoState `json:"items"`
	Errors  []RepoError `json:"errors,omitempty"`
	EventID int64       `json:"event_id"`
}

// RepoStatesOptions select the repos: the user's own when none.
type RepoStatesOptions struct {
	Repos []string
}

// PullsOptions select the pull requests listed: of Repos (the user's own
// when none), of Author (a forge login) when set, those Person (one too) has to
// do with when set, with one of Numbers when any.
type PullsOptions struct {
	Repos   []string
	Author  string
	Person  string
	Numbers []int64
}

// PersonView is an account of a forge.
type PersonView struct {
	ForgeID int64  `json:"forge_id"`
	Login   string `json:"login"`
	Avatar  string `json:"avatar,omitempty"`
}

// PeopleList is who took part in the pull requests of repos since Since, by
// login. Errors tells of the repos whose people may not all be told yet.
type PeopleList struct {
	Items  []PersonView `json:"items"`
	Since  string       `json:"since"`
	Errors []RepoError  `json:"errors,omitempty"`
}

// PeopleOptions select the repos of the people: the user's own when none.
type PeopleOptions struct {
	Repos []string
}

// HeadsOptions select the repos of the rows: the user's own when none.
type HeadsOptions struct {
	Repos []string
}

// Pulls lists the open pull requests of repos with the CI of their heads.
func (c *client) Pulls(opt PullsOptions) (*PullList, error) {
	query := url.Values{}
	for _, repo := range opt.Repos {
		query.Add("repo", repo)
	}
	if opt.Author != "" {
		query.Set("author", opt.Author)
	}
	if opt.Person != "" {
		query.Set("person", opt.Person)
	}
	for _, number := range opt.Numbers {
		query.Add("number", strconv.FormatInt(number, 10))
	}
	out := new(PullList)
	return out, c.get(withQuery(fmt.Sprintf(pathPullsV2, c.addr), query), out)
}

// Pull returns a pull request with its pipelines across its commits. The
// owner may hold slashes, as GitLab's groups do.
func (c *client) Pull(owner, name string, number int64) (*PullDetail, error) {
	out := new(PullDetail)
	return out, c.get(fmt.Sprintf(pathPullV2, c.addr, escapeSegments(owner), url.PathEscape(name), number), out)
}

// namedURI is the address of what the API has by a name, which is the last of the
// path. A name that no path can have is refused.
func namedURI(name, format string, args ...any) (string, error) {
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("%q cannot be the name in an address", name)
	}
	// a plus may be read as a space
	name = strings.ReplaceAll(url.PathEscape(name), "+", "%2B")
	return fmt.Sprintf(format, append(args, name)...), nil
}

// escapeSegments escapes each segment of a path, keeping its slashes.
func escapeSegments(path string) string {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

// Heads lists the default branches and crons of repos with their last runs.
func (c *client) Heads(opt HeadsOptions) (*HeadList, error) {
	query := url.Values{}
	for _, repo := range opt.Repos {
		query.Add("repo", repo)
	}
	out := new(HeadList)
	return out, c.get(withQuery(fmt.Sprintf(pathHeadsV2, c.addr), query), out)
}

// RepoStates tells how repos are.
func (c *client) RepoStates(opt RepoStatesOptions) (*RepoStateList, error) {
	query := url.Values{}
	for _, repo := range opt.Repos {
		query.Add("repo", repo)
	}
	out := new(RepoStateList)
	return out, c.get(withQuery(fmt.Sprintf(pathStatesV2, c.addr), query), out)
}

// People lists who takes part in the pull requests of repos.
func (c *client) People(opt PeopleOptions) (*PeopleList, error) {
	query := url.Values{}
	for _, repo := range opt.Repos {
		query.Add("repo", repo)
	}
	out := new(PeopleList)
	return out, c.get(withQuery(fmt.Sprintf(pathPeopleV2, c.addr), query), out)
}
