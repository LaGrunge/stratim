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
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

const (
	// HeadRuns are the last runs a row tells of.
	HeadRuns = 30
	// MaxHeadFailedSteps are the failed steps of a red row told, at most.
	MaxHeadFailedSteps = 20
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
	// Disabled tells of a cron that is off: it is neither green nor red, its
	// state is none, and its runs are those it had.
	Disabled bool `json:"disabled,omitempty"`
	// Schedule and NextAt are a cron's, told to those who may push; one that is
	// off has no next run.
	Schedule string `json:"schedule,omitempty"`
	NextAt   string `json:"next_at,omitempty"`
	// Missed is the last run of a cron that could not start, until one does.
	Missed *HeadMissed `json:"missed,omitempty"`
	// State is that of the newest run that ended green or red, or running
	// while the newest run runs or waits (to start, or for an approval);
	// none without one. A restart is as old as the run it restarts, only
	// newer than that one.
	State string `json:"state"`
	// WaitingSince is since when the newest run waits for an agent, none of its
	// workflows started yet; not told while it waits for something else, as a
	// concurrency limit or a paused queue.
	WaitingSince string `json:"waiting_since,omitempty"`
	// RedSince is the first red run of the red runs up to now, however far
	// back; LastGreen the newest green run, told when the row is red.
	RedSince  *PipelineRef `json:"red_since"`
	LastGreen *PipelineRef `json:"last_green"`
	// Commit is that of the newest run, whatever its state.
	Commit *HeadCommit `json:"commit"`
	// Runs are the last HeadRuns runs, the oldest first, each restart after the
	// run it restarts.
	Runs []RunCell `json:"runs"`
	// FailedSteps are those of the newest red run when the row is red, the first
	// MaxHeadFailedSteps of the FailedStepsTotal.
	FailedSteps      []StepView `json:"failed_steps"`
	FailedStepsTotal int        `json:"failed_steps_total"`
	// Break is how the row is broken, when it is red.
	Break *HeadBreak `json:"break"`
} //	@name	HeadView

// HeadCommit is the commit of a run.
type HeadCommit struct {
	SHA string `json:"sha"`
	// Author is a login of the forge; none of a run of a cron.
	Author string `json:"author,omitempty"`
	// Title is the first line of its message: text of who wrote it.
	Title string `json:"title,omitempty"`
	// URL is its page on the forge, when the forge tells it.
	URL string `json:"url,omitempty"`
} //	@name	HeadCommit

// HeadBreak is how a default branch or a cron is broken.
type HeadBreak struct {
	// Owner is the login of who is to repair it, who pushed to the branch last;
	// empty when only bots pushed.
	Owner string `json:"owner"`
	// Confirmed tells that a run before, since the last green one, failed the same
	// step as the last run: one red run may be a flake.
	Confirmed bool `json:"confirmed"`
	// RedSince is the first run of those in a row that failed the same up to now:
	// later than that of the row when it was red of another failure before.
	RedSince *BreakRun `json:"red_since"`
	// LastGreen is the last green run before, null when none is known.
	LastGreen *BreakRun `json:"last_green"`
	// Suspects are the pushes to the branch after LastGreen up to RedSince, the
	// newest first, 20 of the SuspectsTotal at most.
	Suspects      []BreakSuspect `json:"suspects"`
	SuspectsTotal int64          `json:"suspects_total"`
	// CompareURL is the page of what changed between the commits of LastGreen and
	// RedSince, when they differ and the forge has one.
	CompareURL string `json:"compare_url,omitempty"`
} //	@name	HeadBreak

// BreakRun is a run a break is told by.
type BreakRun struct {
	ID         int64  `json:"id"`
	Number     int64  `json:"number"`
	FinishedAt string `json:"finished_at,omitempty"`
	Commit     string `json:"commit"`
	CommitURL  string `json:"commit_url,omitempty"`
} //	@name	BreakRun

// BreakSuspect is a push that may have broken a branch, by the pipeline it made.
type BreakSuspect struct {
	PipelineID int64  `json:"pipeline_id"`
	Number     int64  `json:"number"`
	Commit     string `json:"commit"`
	CommitURL  string `json:"commit_url,omitempty"`
	Author     string `json:"author,omitempty"`
	// Title is the first line of its message: text of who wrote it.
	Title string `json:"title,omitempty"`
	// PullRequest is the number of the pull request the message names.
	PullRequest int64  `json:"pull_request,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
} //	@name	BreakSuspect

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

// HeadList are the rows of repos: the red first, then the crons that did not
// start, then the running, those that are off last; else by repo, its branch
// before its crons.
type HeadList struct {
	Items []HeadView `json:"items"`
	// Moves are the rows that the user who asks is to repair.
	Moves   int   `json:"moves"`
	EventID int64 `json:"event_id"`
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

// Heads are the default branches and the crons of the repos the user may read, with their last runs, as the board keeps them: once kept,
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
	me := a.login()
	read, upTo, err := s.readBoard(a, repos, false)
	if err != nil {
		return nil, err
	}
	if kept {
		// the list is as of the oldest event its rows have the changes of
		list.EventID = min(list.EventID, upTo)
	}
	now := time.Now()
	for i, repo := range repos {
		// a cron's schedule is told to those who may push, as its settings are
		mayPush, asked := false, false
		links := s.links(repo)
		for _, r := range read[i].heads {
			v := r.view
			v.link(repo, &links)
			if r.cron != nil {
				v.Missed = newHeadMissed(repo, r.cron, now)
				if !asked {
					mayPush, asked = a.ReadsAsPusher(repo), true
				}
				if mayPush {
					v.Schedule = r.cron.Schedule
					if r.cron.Enabled {
						v.NextAt = TimeAt(r.cron.NextExec)
					}
				}
			}
			if v.Break != nil && me != "" && strings.EqualFold(v.Break.Owner, me) {
				list.Moves++
			}
			list.Items = append(list.Items, v)
		}
	}
	s.agentWaits(list.Items)
	sortHeads(list.Items)
	return list, nil
}

// agentWaits leaves WaitingSince to the rows whose newest run waits for an agent
// now. The board has it of every run that has not started: why one waits changes
// without an event.
func (s *Service) agentWaits(rows []HeadView) {
	newest := func(v *HeadView) int64 { return v.Runs[len(v.Runs)-1].ID }
	var ids []int64
	for i := range rows {
		if rows[i].WaitingSince != "" {
			ids = append(ids, newest(&rows[i]))
		}
	}
	if len(ids) == 0 {
		return
	}
	var waits map[int64]time.Time
	if s.AgentWaits != nil {
		waits = s.AgentWaits.WaitingForAgent(ids)
	}
	for i := range rows {
		v := &rows[i]
		if v.WaitingSince == "" {
			continue
		}
		v.WaitingSince = ""
		if since, ok := waits[newest(v)]; ok {
			v.WaitingSince = TimeAt(since.Unix())
		}
	}
}

// boardRows are the rows of a repo a list is made of; pulls only when asked for.
type boardRows struct {
	heads []headRow
	pulls *repoPulls
}

// readBoard gives the rows of each of the repos, with the oldest event they have
// the changes of.
func (s *Service) readBoard(a *Access, repos []*model.Repo, withPulls bool) ([]boardRows, int64, error) {
	type result struct {
		upTo int64
		err  error
	}
	const kinds = 2
	rows := make([]boardRows, len(repos))
	results := make([]result, kinds*len(repos))
	reads := make([]func(), 0, len(results))
	add := func(r *result, repo *model.Repo, read func() (int64, error)) {
		r.err = errBoardNotRead // unless it is read
		reads = append(reads, func() {
			defer recoverRead("the board", repo.ID)
			r.upTo, r.err = read()
		})
	}
	for i, repo := range repos {
		add(&results[kinds*i], repo, func() (upTo int64, err error) {
			rows[i].heads, upTo, err = s.Board.headsOf(a.Store(), repo)
			return upTo, err
		})
		if results[kinds*i+1].upTo = asOfNow; !withPulls {
			continue
		}
		add(&results[kinds*i+1], repo, func() (upTo int64, err error) {
			rows[i].pulls, upTo, err = s.Board.pullsOf(a.Store(), repo)
			return upTo, err
		})
	}
	runAll(context.Background(), reads)
	oldest := asOfNow
	for _, r := range results {
		if r.err != nil {
			return nil, 0, r.err
		}
		oldest = min(oldest, r.upTo)
	}
	return rows, oldest, nil
}

// link tells the pages of the forge, which cost no call of it. The row is of the
// board: what it points to is copied, not changed.
func (v *HeadView) link(repo *model.Repo, l *repoLinks) {
	if l.commitURL != nil && v.Commit != nil && v.Commit.SHA != "" {
		c := *v.Commit
		c.URL = l.commitURL(repo, c.SHA)
		v.Commit = &c
	}
	if v.Break == nil {
		return
	}
	b := *v.Break
	v.Break = &b
	if l.compareURL != nil && b.LastGreen != nil && b.LastGreen.Commit != b.RedSince.Commit {
		b.CompareURL = l.compareURL(repo, b.LastGreen.Commit, b.RedSince.Commit)
	}
	if l.commitURL == nil {
		return
	}
	linked := func(r *BreakRun) *BreakRun {
		if r == nil {
			return nil
		}
		c := *r
		c.CommitURL = l.commitURL(repo, c.Commit)
		return &c
	}
	b.RedSince, b.LastGreen = linked(b.RedSince), linked(b.LastGreen)
	b.Suspects = slices.Clone(b.Suspects)
	for i := range b.Suspects {
		b.Suspects[i].CommitURL = l.commitURL(repo, b.Suspects[i].Commit)
	}
}

func newHeadBreak(b *model.MainBreak) *HeadBreak {
	run := func(r *model.BreakRun) *BreakRun {
		if r == nil {
			return nil
		}
		return &BreakRun{ID: r.ID, Number: r.Number, FinishedAt: TimeAt(r.FinishedAt), Commit: r.Commit}
	}
	v := &HeadBreak{
		Owner: b.Owner, Confirmed: b.Confirmed, RedSince: run(b.Red), LastGreen: run(b.Green),
		Suspects: make([]BreakSuspect, 0, len(b.Suspects)), SuspectsTotal: b.SuspectsTotal,
	}
	for _, s := range b.Suspects {
		v.Suspects = append(v.Suspects, BreakSuspect{
			PipelineID: s.PipelineID, Number: s.Number, Commit: s.Commit, Author: s.Author, Title: s.Title,
			PullRequest: s.PullRequest, CreatedAt: TimeAt(s.CreatedAt),
		})
	}
	return v
}

// readHeads reads the rows of a repo: its default branch and its crons with their last runs, their workflows and causes, and how the red ones
// are broken, as judged when their last run ended.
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
		// its runs of another branch, before it was changed, tell nothing of it
		branch := cmp.Or(cron.Branch, repo.Branch)
		of := model.PipelineQuery{Cron: cron.Name, Branch: branch, Events: []model.WebhookEvent{model.EventCron}}
		q := of
		q.Limit = headReads
		runs, err := st.PipelineFind(repo.ID, &q)
		if err != nil {
			return nil, 0, err
		}
		rows = append(rows, row{cron: cron, runs: runs, of: of, view: HeadView{
			Repo: repo.FullName, RepoID: repo.ID, Kind: HeadCron, Name: cron.Name, Branch: branch, Disabled: !cron.Enabled,
		}})
	}
	var all []*model.Pipeline
	for _, r := range rows {
		all = append(all, r.runs...)
	}
	origins, err := st.PipelineOrigins(repo.ID, all)
	if err != nil {
		return nil, 0, err
	}
	// the workflows and causes of every run, in one read
	var ids []int64
	for i := range rows {
		ordered, sure := model.InOrder(rows[i].runs, origins)
		if len(ordered) == headReads && sure > 0 {
			ordered = ordered[:sure] // one not read may be before the others
		}
		rows[i].runs = dropSuperseded(ordered, HeadRuns)
		for _, p := range rows[i].runs {
			ids = append(ids, p.ID)
		}
	}
	trees, upTo, err := read(ids...)
	if err != nil {
		return nil, 0, err
	}
	causes := causesOf(st, trees, ids)
	breaks, err := st.MainBreaks(repo.ID)
	if err != nil {
		return nil, 0, err
	}
	out := make([]headRow, 0, len(rows))
	for _, r := range rows {
		for _, p := range r.runs {
			p.Workflows = trees[p.ID]
		}
		v := newHeadView(r.view, r.runs, causes)
		if v.Disabled {
			v.asDisabled()
		}
		if v.RedSince != nil && v.LastGreen == nil {
			// red as far back as the runs read: the streak is found in the store
			if err := redStreak(st, repo.ID, r.of, &v); err != nil {
				return nil, 0, err
			}
		}
		if v.RedSince != nil { // else green since it was judged
			i := slices.IndexFunc(breaks, func(b *model.MainBreak) bool {
				return b.Name == v.Name && string(b.Kind) == v.Kind && b.Red != nil
			})
			if i >= 0 {
				v.Break = newHeadBreak(breaks[i])
			}
		}
		out = append(out, headRow{view: v, cron: r.cron})
	}
	return out, upTo, nil
}

// asDisabled takes from the row of a cron that is off what tells of now: it is
// neither red, green nor running.
func (v *HeadView) asDisabled() {
	v.State, v.WaitingSince, v.RedSince, v.LastGreen = HeadNone, "", nil, nil
	v.FailedSteps, v.FailedStepsTotal = []StepView{}, 0
}

var errBoardNotRead = errors.New("the rows of a repo are not read")

// failedStatuses are those of a run that ended red.
var failedStatuses = []model.StatusValue{model.StatusFailure, model.StatusTimeout, model.StatusError}

// redStreak finds the start of a red streak longer than the runs read: the
// newest green run of the row, and the first red one after it, or the first
// red one ever when none was green.
func redStreak(st store.Store, repoID int64, of model.PipelineQuery, v *HeadView) error {
	// among some, for restarts of runs before them to be told from the others
	const among = 10
	q := of
	q.Statuses, q.Limit = []model.StatusValue{model.StatusSuccess}, among
	greens, err := st.PipelineFind(repoID, &q)
	if err != nil {
		return err
	}
	q = of
	q.Statuses, q.Limit, q.Oldest = failedStatuses, among, true
	origins, err := st.PipelineOrigins(repoID, greens)
	if err != nil {
		return err
	}
	greens, _ = model.InOrder(greens, origins)
	if len(greens) > 0 {
		green := greens[0]
		v.LastGreen = refOf(green)
		q.After = green.ID
		if green.Parent != 0 { // the red ones pushed after what it restarted too
			first, err := st.PipelineFind(repoID, &model.PipelineQuery{Number: origins[green.ID], Limit: 1})
			if err != nil {
				return err
			}
			if len(first) > 0 {
				q.After = first[0].ID
			}
		}
	}
	reds, err := st.PipelineFind(repoID, &q)
	if err != nil {
		return err
	}
	ofReds, err := st.PipelineOrigins(repoID, reds)
	if err != nil {
		return err
	}
	maps.Copy(origins, ofReds)
	runs := reds
	if len(greens) > 0 {
		runs = append(slices.Clone(reds), greens[0])
	}
	runs, _ = model.InOrder(runs, origins)
	if red := model.RedRuns(runs); len(red) > 0 {
		v.RedSince = refOf(red[len(red)-1])
	}
	return nil
}

// dropSuperseded leaves out the runs a newer push stopped, n of the others
// at most, in the order given.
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

// newHeadView fills a row from its runs, model.InOrder.
func newHeadView(v HeadView, runs []*model.Pipeline, causes Causes) HeadView {
	v.State = HeadNone
	v.Runs = make([]RunCell, 0, len(runs))
	v.FailedSteps = []StepView{}
	for _, p := range slices.Backward(runs) {
		v.Runs = append(v.Runs, runCell(p, causes))
	}
	if len(runs) > 0 {
		p := runs[0]
		v.Commit = &HeadCommit{SHA: p.Commit, Author: p.Author, Title: cut(firstLine(titleOf(p)))}
		if waits(p.Status) {
			v.State = HeadRunning
		}
		if p.Status == model.StatusPending {
			v.WaitingSince = TimeAt(p.Created) // whether for an agent, and since when, agentWaits tells
		}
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
			v.FailedSteps, v.FailedStepsTotal = headFailedSteps(newestRed, causes)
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
		v.FailedSteps, v.FailedStepsTotal = headFailedSteps(newestRed, causes)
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
		if steps, _ := headFailedSteps(p, causes); len(steps) > 0 && steps[0].Cause != nil {
			c.CauseTitle = steps[0].Cause.Title
		}
	}
	return c
}

// headFailedSteps are the failed steps of a pipeline, MaxHeadFailedSteps at most,
// and how many it has.
func headFailedSteps(p *model.Pipeline, causes Causes) (steps []StepView, total int) {
	_, _, total = summary.StepCounts(p)
	return append([]StepView{}, failedStepsOf(p.Workflows, causes, MaxHeadFailedSteps)...), total
}

// failedStepsOf are the first failed steps of the workflows, their failure not
// ignored, most of them at most, with their causes, without their errors.
func failedStepsOf(workflows []*model.Workflow, causes Causes, most int) (steps []StepView) {
	for _, w := range workflows {
		for _, s := range w.Children {
			if len(steps) < most && summary.StepFailed(s) {
				step := newStepView(w, s, causes)
				step.Error = ""
				if s.After != nil {
					step.After = newAfterView(nil, w, s) // of a step that ended
					step.After.Error, step.After.CommandsError = "", ""
				}
				steps = append(steps, step)
			}
		}
	}
	return steps
}

// headRank puts the red rows first, also while a newer run of theirs runs, then the crons that did not start, then the
// running ones; those that are off come last.
func headRank(v *HeadView) int {
	return slices.Index([]bool{v.State == HeadRed || v.RedSince != nil, v.Missed != nil, v.State == HeadRunning, !v.Disabled, true}, true)
}

func sortHeads(items []HeadView) {
	slices.SortStableFunc(items, func(x, y HeadView) int {
		if c := cmp.Compare(headRank(&x), headRank(&y)); c != 0 {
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
