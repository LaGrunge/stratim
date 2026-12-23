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

// The default branches and the crons of repos with their last runs: is the
// trunk green, and since when is it not.

import (
	"cmp"
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

const (
	// HeadRuns are the last runs a row tells of.
	HeadRuns = 30
	// MaxHeadFailedSteps are the failed steps of a red row told.
	MaxHeadFailedSteps = 3
	// For a row headReads pipelines are read: the superseded ones are left
	// out of its runs.
	headReads = 50
)

// The kinds and states of a row.
const (
	HeadBranch = "branch"
	HeadCron   = "cron"

	HeadGreen   = "green"
	HeadRed     = "red"
	HeadRunning = "running"
	HeadNone    = "none"
)

// HeadView is the default branch of a repo, or a cron of it, with its last
// runs.
type HeadView struct {
	Repo   string `json:"repo"`
	RepoID int64  `json:"repo_id"`
	// Kind is branch or cron.
	Kind string `json:"kind"`
	// Name is the branch's or the cron's.
	Name   string `json:"name"`
	Branch string `json:"branch"`
	// Schedule and NextAt are a cron's, told to those who may push.
	Schedule string `json:"schedule,omitempty"`
	NextAt   string `json:"next_at,omitempty"`
	// Missed is the last run of a cron that could not start, until one does.
	Missed *HeadMissed `json:"missed,omitempty"`
	// State is that of the newest run that ended green or red, or running
	// while the newest run runs or waits (to start, or for an approval);
	// none without one.
	State string `json:"state"`
	// RedSince is the first red run of the red runs up to now, however far
	// back; LastGreen the newest green run, told when the row is red.
	RedSince  *PipelineRef `json:"red_since"`
	LastGreen *PipelineRef `json:"last_green"`
	// Runs are the last HeadRuns runs, the oldest first.
	Runs []RunCell `json:"runs"`
	// FailedSteps are those of the newest red run when the row is red.
	FailedSteps []StepView `json:"failed_steps"`
} //	@name	HeadView

// PipelineRef is a pipeline by its id and number.
type PipelineRef struct {
	ID         int64  `json:"id"`
	Number     int64  `json:"number"`
	FinishedAt string `json:"finished_at,omitempty"`
} //	@name	PipelineRef

// RunCell is a run of a row.
type RunCell struct {
	ID        int64  `json:"id"`
	Number    int64  `json:"number"`
	Status    string `json:"status"`
	DurationS *int64 `json:"duration_s,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	// Title is the first line of its commit's message: text of who wrote it.
	Title string `json:"title,omitempty"`
	// CauseTitle is the cause of its first failed step, once found: text of
	// the log.
	CauseTitle string `json:"cause_title,omitempty"`
} //	@name	RunCell

// HeadList are the rows of repos: the red first, then the running, then by
// repo, its branch before its crons.
type HeadList struct {
	Items   []HeadView `json:"items"`
	EventID int64      `json:"event_id"`
} //	@name	HeadList

// ETag tells whether the list changed, not with its event.
func (l *HeadList) ETag() string {
	c := *l
	c.EventID = 0
	return ETagOf(c)
}

// headRow is a row of a repo as read: its view but for the schedule of a
// cron, told by who may push.
type headRow struct {
	view HeadView
	cron *model.Cron
}

// Heads are the default branches and the enabled crons of the repos the
// user may read, with their last runs, as the board keeps them: once kept,
// the store is not read but for the user's repos and permissions.
func (s *Service) Heads(a *Access, repoRefs []string) (*HeadList, error) {
	eventID, kept := s.Board.Seen()
	if !kept {
		eventID = s.head()
	}
	repos, err := scopeRepos(a, repoRefs)
	if err != nil {
		return nil, err
	}
	a.primePerms(repos)
	list := &HeadList{Items: []HeadView{}, EventID: eventID}
	for _, repo := range repos {
		rows, upTo, err := s.Board.headsOf(a.Store(), repo)
		if err != nil {
			return nil, err
		}
		if kept {
			// the list is as of the oldest event its rows have the changes of
			list.EventID = min(list.EventID, upTo)
		}
		// a cron's schedule is told to those who may push, as its settings are
		mayPush, asked := false, false
		for _, r := range rows {
			v := r.view
			if r.cron != nil {
				v.Missed = newHeadMissed(repo, r.cron, time.Now())
				if !asked {
					mayPush, asked = a.CanPush(repo), true
				}
				if mayPush {
					v.Schedule, v.NextAt = r.cron.Schedule, TimeAt(r.cron.NextExec)
				}
			}
			list.Items = append(list.Items, v)
		}
	}
	sortHeads(list.Items)
	return list, nil
}

// readHeads reads the rows of a repo: its default branch and its enabled
// crons with their last runs, their workflows and causes.
func readHeads(st store.Store, repo *model.Repo, read treeReader) ([]headRow, int64, error) {
	type row struct {
		view HeadView
		cron *model.Cron
		runs []*model.Pipeline // newest first
		// of selects the runs of the row
		of model.PipelineQuery
	}
	var rows []row
	if repo.Branch != "" {
		of := model.PipelineQuery{Branch: repo.Branch, Events: []model.WebhookEvent{model.EventPush}}
		q := of
		q.Limit = headReads
		runs, err := st.PipelineFind(repo.ID, &q)
		if err != nil {
			return nil, 0, err
		}
		rows = append(rows, row{runs: runs, of: of, view: HeadView{
			Repo: repo.FullName, RepoID: repo.ID, Kind: HeadBranch, Name: repo.Branch, Branch: repo.Branch,
		}})
	}
	crons, err := st.CronList(repo, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, 0, err
	}
	for _, cron := range crons {
		if !cron.Enabled {
			continue
		}
		of := model.PipelineQuery{Cron: cron.Name, Events: []model.WebhookEvent{model.EventCron}}
		q := of
		q.Limit = headReads
		runs, err := st.PipelineFind(repo.ID, &q)
		if err != nil {
			return nil, 0, err
		}
		branch := cron.Branch
		if branch == "" {
			branch = repo.Branch
		}
		rows = append(rows, row{cron: cron, runs: runs, of: of, view: HeadView{
			Repo: repo.FullName, RepoID: repo.ID, Kind: HeadCron, Name: cron.Name, Branch: branch,
		}})
	}
	// the workflows and causes of every run, in one read
	var ids []int64
	for i := range rows {
		rows[i].runs = dropSuperseded(rows[i].runs, HeadRuns)
		for _, p := range rows[i].runs {
			ids = append(ids, p.ID)
		}
	}
	trees, upTo, err := read(ids...)
	if err != nil {
		return nil, 0, err
	}
	causes := causesOf(st, trees, ids)
	out := make([]headRow, 0, len(rows))
	for _, r := range rows {
		for _, p := range r.runs {
			p.Workflows = trees[p.ID]
		}
		v := newHeadView(r.view, r.runs, causes)
		if v.RedSince != nil && v.LastGreen == nil {
			// red as far back as the runs read: the streak is found in the store
			if err := redStreak(st, repo.ID, r.of, &v); err != nil {
				return nil, 0, err
			}
		}
		out = append(out, headRow{view: v, cron: r.cron})
	}
	return out, upTo, nil
}

// failedStatuses are those of a run that ended red.
var failedStatuses = []model.StatusValue{model.StatusFailure, model.StatusTimeout, model.StatusError}

// redStreak finds the start of a red streak longer than the runs read: the
// newest green run of the row, and the first red one after it, or the first
// red one ever when none was green.
func redStreak(st store.Store, repoID int64, of model.PipelineQuery, v *HeadView) error {
	q := of
	q.Statuses, q.Limit = []model.StatusValue{model.StatusSuccess}, 1
	green, err := st.PipelineFind(repoID, &q)
	if err != nil {
		return err
	}
	q = of
	q.Statuses, q.Limit, q.Oldest = failedStatuses, 1, true
	if len(green) > 0 {
		v.LastGreen = refOf(green[0])
		q.After = green[0].ID
	}
	first, err := st.PipelineFind(repoID, &q)
	if err != nil {
		return err
	}
	if len(first) > 0 {
		v.RedSince = refOf(first[0])
	}
	return nil
}

// dropSuperseded leaves out the runs a newer push stopped, n of the others
// at most, newest first.
func dropSuperseded(runs []*model.Pipeline, n int) []*model.Pipeline {
	kept := make([]*model.Pipeline, 0, min(len(runs), n))
	for _, p := range runs {
		if len(kept) == n {
			break
		}
		if p.CancelInfo != nil && p.CancelInfo.SupersededBy != 0 {
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

// newHeadView fills a row from its runs, newest first.
func newHeadView(v HeadView, runs []*model.Pipeline, causes Causes) HeadView {
	v.State = HeadNone
	v.Runs = make([]RunCell, 0, len(runs))
	v.FailedSteps = []StepView{}
	for _, p := range slices.Backward(runs) {
		v.Runs = append(v.Runs, runCell(p, causes))
	}
	if len(runs) > 0 && waits(runs[0].Status) {
		v.State = HeadRunning
	}
	// the newest run that ended green or red tells the state; killed,
	// declined and skipped ones tell nothing
	var newestRed *model.Pipeline
	for _, p := range runs {
		switch {
		case p.Status == model.StatusSuccess:
			if newestRed == nil {
				if v.State == HeadNone {
					v.State = HeadGreen
				}
				return v
			}
			v.LastGreen = refOf(p)
			v.FailedSteps = failedStepsOf(newestRed, causes)
			return v
		case summary.Failed(p.Status):
			if newestRed == nil {
				newestRed = p
				if v.State == HeadNone {
					v.State = HeadRed
				}
			}
			v.RedSince = refOf(p)
		}
	}
	if newestRed != nil {
		v.FailedSteps = failedStepsOf(newestRed, causes)
	}
	return v
}

// waits is a run that runs, or waits to: to start, or for an approval.
func waits(s model.StatusValue) bool {
	switch s {
	case model.StatusCreated, model.StatusPending, model.StatusRunning, model.StatusBlocked:
		return true
	}
	return false
}

func refOf(p *model.Pipeline) *PipelineRef {
	return &PipelineRef{ID: p.ID, Number: p.Number, FinishedAt: TimeAt(p.Finished)}
}

func runCell(p *model.Pipeline, causes Causes) RunCell {
	c := RunCell{
		ID: p.ID, Number: p.Number, Status: string(p.Status), StartedAt: TimeAt(p.Started),
		Title: cut(firstLine(titleOf(p))),
	}
	if p.Status.IsDone() && p.Started > 0 && p.Finished >= p.Started {
		d := p.Finished - p.Started
		c.DurationS = &d
	}
	if summary.Failed(p.Status) {
		if steps := failedStepsOf(p, causes); len(steps) > 0 && steps[0].Cause != nil {
			c.CauseTitle = steps[0].Cause.Title
		}
	}
	return c
}

// failedStepsOf are the failed steps of a pipeline, their failure not
// ignored, MaxHeadFailedSteps at most, with their causes.
func failedStepsOf(p *model.Pipeline, causes Causes) []StepView {
	steps := []StepView{}
	for _, w := range p.Workflows {
		for _, s := range w.Children {
			if len(steps) < MaxHeadFailedSteps && summary.StepFailed(s) {
				step := newStepView(w, s, causes)
				step.Error = ""
				steps = append(steps, step)
			}
		}
	}
	return steps
}

// headStateRank puts the red rows first, then the running ones.
func headStateRank(state string) int {
	switch state {
	case HeadRed:
		return 0
	case HeadRunning:
		return 1
	default:
		return 2 //nolint:mnd // the rest
	}
}

func sortHeads(items []HeadView) {
	slices.SortStableFunc(items, func(x, y HeadView) int {
		if c := cmp.Compare(headStateRank(x.State), headStateRank(y.State)); c != 0 {
			return c
		}
		if c := cmp.Compare(x.Repo, y.Repo); c != 0 {
			return c
		}
		// the branch before the crons
		if c := cmp.Compare(kindRank(x.Kind), kindRank(y.Kind)); c != 0 {
			return c
		}
		return cmp.Compare(x.Name, y.Name)
	})
}

// kindRank puts a repo's branch before its crons.
func kindRank(kind string) int {
	if kind == HeadBranch {
		return 0
	}
	return 1
}
