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

// One pull request with every pipeline of it: its checks across its commits.

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

// PullDetail is a pull request with its pipelines grouped by commit.
type PullDetail struct {
	Pull PullView `json:"pull"`
	// Commits are those with pipelines, the oldest first, and the head last,
	// also when no pipeline ran on it.
	Commits []PullCommit `json:"commits"`
	// Rows are the names of the workflows of all attempts: those that
	// failed in the newest attempt on the head first, then the others in
	// the order they first ran.
	Rows    []string `json:"rows"`
	EventID int64    `json:"event_id"`
} //	@name	PullDetail

// ETag tells whether the detail changed, not with its event.
func (d *PullDetail) ETag() string {
	c := *d
	c.EventID = 0
	c.Pull.SyncedAt, c.Pull.ReviewsReadAt = "", ""
	return ETagOf(c)
}

// PullCommit is a commit of a pull request with its pipelines.
type PullCommit struct {
	SHA string `json:"sha"`
	// Title is the first line of its message, as its newest pipeline tells.
	Title    string        `json:"title,omitempty"`
	IsHead   bool          `json:"is_head"`
	Attempts []PullAttempt `json:"attempts"`
} //	@name	PullCommit

// PullAttempt is a pipeline of a commit of a pull request.
type PullAttempt struct {
	Pipeline PipelineView `json:"pipeline"`
	// Attempt is its number among the pipelines of the commit, from 1.
	Attempt int `json:"attempt"`
	// Superseded marks one that was stopped and replaced by a newer push to
	// the pull request: not red.
	Superseded bool           `json:"superseded"`
	Workflows  []WorkflowCell `json:"workflows"`
} //	@name	PullAttempt

// WorkflowCell is a workflow of an attempt.
type WorkflowCell struct {
	Name   string `json:"name"`
	PID    int    `json:"pid"`
	Status string `json:"status"`
	// DurationS is how long it ran, once it ended.
	DurationS *int64 `json:"duration_s,omitempty"`
	// FailedStep is its first step that failed, its failure not ignored.
	FailedStep *FailedStepRef `json:"failed_step"`
	// FailedStepNames are the names of all its steps that failed, that of
	// FailedStep first.
	FailedStepNames []string `json:"failed_step_names,omitempty"`
	// Flaky marks one that succeeded after it failed in an earlier attempt
	// of the same commit.
	Flaky bool `json:"flaky"`
} //	@name	WorkflowCell

// FailedStepRef is a failed step by its id and name, with the title of its
// cause once found.
type FailedStepRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// CauseTitle is text of the log.
	CauseTitle string `json:"cause_title,omitempty"`
} //	@name	FailedStepRef

// PullStateUnknown is the state of a pull request only its pipelines tell of;
// the others are those of model.PullState.
const PullStateUnknown = "unknown"

// Pull is a pull request of a repo the user may read, with its newest
// MaxPullPipelines pipelines: one the store keeps, open or not, or that only
// its pipelines tell of.
func (s *Service) Pull(_ context.Context, a *Access, repoRef, number string) (*PullDetail, error) {
	if !numberPattern.MatchString(number) {
		return nil, InvalidError("number: want the number of a pull request")
	}
	eventID := s.head()
	repo, err := a.FindRepo(repoRef)
	if err != nil {
		return nil, err
	}
	pipelines, err := a.Store().PipelineFind(repo.ID, &model.PipelineQuery{
		PullRequest: number, Events: model.PullHeadEvents, Limit: MaxPullPipelines,
	})
	if err != nil {
		return nil, err
	}
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return nil, ErrNotFound // no number a forge gives
	}
	sync, err := pullSyncOf(a.Store(), repo.ID)
	if err != nil {
		return nil, err
	}
	var v PullView
	pr, err := a.Store().PullFind(repo.ID, n)
	switch {
	case err == nil:
		v = newPullView(repo, pr, sync)
		if pr.State == model.PullOpen {
			reviews, err := a.Store().PullReviewSync(repo.ID)
			if err != nil {
				return nil, err
			}
			v.ReviewsStale = pulls.ReviewsAreStale(reviews, pr, time.Now())
		}
	case !errors.Is(err, types.ErrRecordNotExist):
		return nil, err
	case len(pipelines) == 0:
		return nil, ErrNotFound
	default:
		pr = nil
		v = pullViewOfPipeline(repo, n, pipelines[0])
	}
	names := named{repoID: repo.ID, branch: v.SourceBranch}
	if pr != nil {
		names.title = firstLine(pr.Title)
	} else {
		names.title = firstLine(titleOf(pipelines[0]))
	}
	// not those of the row: one not open is not written again as the trackers change
	v.Tickets = ticketsOf(a.Store(), names)[0]
	if v.HeadSHA == "" && len(pipelines) > 0 {
		v.HeadSHA = pipelines[0].Commit
	}
	headSHA := v.HeadSHA

	ids := make([]int64, len(pipelines))
	for i, p := range pipelines {
		ids[i] = p.ID
	}
	// the trees kept may be as of an older event: the detail is then too
	trees, upTo, err := s.Board.treesFor(a.Store(), pipelines...)
	if err != nil {
		return nil, err
	}
	eventID = min(eventID, upTo)
	causes := causesOf(a.Store(), trees, ids)
	in := pipelineInputs{links: s.links(repo), now: time.Now(), causes: causes}
	for _, p := range pipelines {
		p.Workflows = trees[p.ID]
	}

	detail := &PullDetail{EventID: eventID}
	detail.Commits = groupByCommit(pipelines, headSHA, func(p *model.Pipeline) PipelineView {
		in.typical, _ = s.Durations.Cached(repo, p)
		return newPipelineView(repo, p, in)
	}, causes)
	detail.Rows = rowsOf(detail.Commits)

	v.Workflows = []WorkflowChip{}
	head, attempts := headAttempt(pr, pipelines, headSHA)
	v.Bucket = bucketOf(pr, head)
	v.Since = v.UpdatedAt
	if head != nil {
		hv := newPipelineView(repo, head, in)
		v.Head = &hv
		v.adoptHead(&hv)
		v.Since = sinceOf(pr, head)
		v.Workflows = chipsOf(head.Workflows)
		v.Attempt = attempts
	}
	detail.Pull = v
	return detail, nil
}

// pullViewOfPipeline is the view of a pull request without its CI that only
// its pipelines tell of, the newest of them.
func pullViewOfPipeline(repo *model.Repo, number int64, newest *model.Pipeline) PullView {
	source, target := model.PullRequestBranches(newest.Event, newest.Refspec)
	return PullView{
		Repo: repo.FullName, RepoID: repo.ID, Number: number, State: PullStateUnknown,
		Title: cut(firstLine(titleOf(newest))), Author: newest.Author, AuthorAvatar: newest.Avatar,
		SourceBranch: source, FromFork: newest.FromFork, TargetBranch: target, HeadSHA: newest.Commit, URL: newest.ForgeURL,
	}
}

// headAttempt is the head pipeline of the pull request and how many ran there,
// as its row has them; nil if none. Of one with no row, or whose row was last
// written before rows had them, it is the newest of the pipelines, newest
// first, on the head commit.
func headAttempt(row *model.Pull, pipelines []*model.Pipeline, headSHA string) (*model.Pipeline, int) {
	var newest *model.Pipeline
	n := 0
	for _, p := range pipelines {
		if row != nil && p.ID == row.HeadPipelineID {
			return p, row.Attempts
		}
		if p.Commit == headSHA {
			if newest == nil {
				newest = p
			}
			n++
		}
	}
	return newest, n
}

// groupByCommit groups the pipelines of a pull request, newest first, by
// commit: the commits in the order of their first pipeline, the head last;
// in each the attempts the oldest first.
func groupByCommit(pipelines []*model.Pipeline, headSHA string, viewOf func(*model.Pipeline) PipelineView, causes Causes) []PullCommit {
	oldestFirst := slices.Clone(pipelines)
	slices.Reverse(oldestFirst)
	var commits []PullCommit
	index := make(map[string]int)
	for _, p := range oldestFirst {
		i, ok := index[p.Commit]
		if !ok {
			i = len(commits)
			index[p.Commit] = i
			commits = append(commits, PullCommit{SHA: p.Commit, Attempts: []PullAttempt{}})
		}
		c := &commits[i]
		c.Title = cut(firstLine(p.Message)) // the newest one's, the last set
		if c.Title == "" {
			c.Title = cut(firstLine(titleOf(p)))
		}
		c.Attempts = append(c.Attempts, PullAttempt{
			Pipeline:   viewOf(p),
			Attempt:    len(c.Attempts) + 1,
			Superseded: superseded(p, pipelines),
			Workflows:  cellsOf(p.Workflows, causes),
		})
	}
	for i := range commits {
		markFlaky(commits[i].Attempts)
	}
	// the head last, with no pipeline as well
	if i, ok := index[headSHA]; ok {
		head := commits[i]
		commits = append(commits[:i], commits[i+1:]...)
		commits = append(commits, head)
	} else if headSHA != "" {
		commits = append(commits, PullCommit{SHA: headSHA, Attempts: []PullAttempt{}})
	}
	if n := len(commits); n > 0 && commits[n-1].SHA == headSHA {
		commits[n-1].IsHead = true
	}
	if commits == nil {
		commits = []PullCommit{}
	}
	return commits
}

// superseded tells whether a pipeline was stopped and one of the pull request
// was made after it on another commit: a push replaced it, it did not fail. A
// restart of what somebody stopped replaces nothing: it runs only a part, and
// the rest keeps its result.
func superseded(p *model.Pipeline, pipelines []*model.Pipeline) bool {
	if p.Status != model.StatusKilled && p.Status != model.StatusCanceled {
		return false
	}
	return p.CancelInfo != nil && p.CancelInfo.SupersededBy != 0 ||
		slices.ContainsFunc(pipelines, func(o *model.Pipeline) bool { return o.ID > p.ID && o.Commit != p.Commit })
}

// cellsOf are the workflows of an attempt.
func cellsOf(workflows []*model.Workflow, causes Causes) []WorkflowCell {
	cells := make([]WorkflowCell, 0, len(workflows))
	for _, w := range workflows {
		cell := WorkflowCell{Name: w.Name, PID: w.PID, Status: string(w.State)}
		if w.State.IsDone() && w.Started > 0 && w.Finished >= w.Started {
			d := w.Finished - w.Started
			cell.DurationS = &d
		}
		for _, step := range w.Children {
			if !summary.StepFailed(step) {
				continue
			}
			cell.FailedStepNames = append(cell.FailedStepNames, step.Name)
			if cell.FailedStep == nil {
				cell.FailedStep = &FailedStepRef{ID: step.ID, Name: step.Name}
				if cause := causes.of(step); cause != nil {
					cell.FailedStep.CauseTitle = cause.Title
				}
			}
		}
		cells = append(cells, cell)
	}
	return cells
}

// failed tells whether a workflow failed: at once with its first failed step,
// though the others still run.
func (c WorkflowCell) failed() bool {
	status := model.StatusValue(c.Status)
	return summary.Failed(status) || status == model.StatusRunning && c.FailedStep != nil
}

// markFlaky marks the workflows of the attempts of one commit, the oldest
// first, that succeeded after the same workflow failed in an earlier one.
func markFlaky(attempts []PullAttempt) {
	failed := make(map[string]bool)
	for i := range attempts {
		cells := attempts[i].Workflows
		for j := range cells {
			status := model.StatusValue(cells[j].Status)
			if status == model.StatusSuccess && failed[cells[j].Name] {
				cells[j].Flaky = true
			}
		}
		for _, cell := range cells {
			if cell.failed() {
				failed[cell.Name] = true
			}
		}
	}
}

// rowsOf are the names of the workflows of the commits' attempts: those that
// failed on the head first, each by the newest attempt that ran it, as a
// restart runs only some of them; then the others in the order they first ran.
func rowsOf(commits []PullCommit) []string {
	var first, rest []string
	seen := make(map[string]bool)
	if n := len(commits); n > 0 && commits[n-1].IsHead {
		failed := make(map[string]bool)
		for _, a := range commits[n-1].Attempts {
			if a.Superseded {
				continue
			}
			again := make(map[string]bool)
			for _, cell := range a.Workflows {
				// the workflows of a matrix share a name: one that failed is enough
				again[cell.Name] = again[cell.Name] || cell.failed()
			}
			maps.Copy(failed, again)
		}
		for _, a := range commits[n-1].Attempts {
			for _, cell := range a.Workflows {
				if failed[cell.Name] && !seen[cell.Name] {
					seen[cell.Name] = true
					first = append(first, cell.Name)
				}
			}
		}
	}
	for _, c := range commits {
		for _, a := range c.Attempts {
			for _, cell := range a.Workflows {
				if !seen[cell.Name] {
					seen[cell.Name] = true
					rest = append(rest, cell.Name)
				}
			}
		}
	}
	rows := slices.Concat(first, rest)
	if rows == nil {
		rows = []string{}
	}
	return rows
}
