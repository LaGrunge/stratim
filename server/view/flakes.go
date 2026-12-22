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

// The flakes of steps: those that failed on code they passed on too, as kept when each
// workflow ended (package flakes): the pipelines and their steps are not read.

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// MaxFlakySteps are the steps told that flaked, and those that only failed
	// otherwise: the ones that did most.
	MaxFlakySteps = 100
	// LatestFlakes are the last flakes told of all steps, and stepLatest those
	// of one step.
	LatestFlakes = 20
	stepLatest   = 5
	// FlakeRecentRuns are the last runs of a step told.
	FlakeRecentRuns = 60
	// A page of the failures of a step has DefaultFlakeFailures unless asked,
	// MaxFlakeFailures at most.
	DefaultFlakeFailures = 50
	MaxFlakeFailures     = 200
)

// FlakesQuery asks for the flakes of repos.
type FlakesQuery struct {
	// Repos are the repos, by id or full name; the user's when none.
	Repos []string
	// Workflow is the only workflow told of, "" for all.
	Workflow string
	// StepID is the only step told of, by the id of a run of it in a pipeline,
	// 0 for all: then neither Repos nor Workflow is given.
	StepID int64
	// Days are whole weeks, DefaultDays when 0.
	Days int
	// Manual tells of the pipelines started by hand too.
	Manual bool
}

// flakesDays is the window of days of a report of flakes.
type flakesDays struct {
	dayWindow
	manual bool
}

// flakesWindow is the window of the days up to today, UTC.
func flakesWindow(a *Access, days int, manual bool, now time.Time) (flakesDays, error) {
	today := model.StatsDayOf(now.Unix())
	w, err := newDayWindow(a, days, today, today+model.DaySeconds, model.FlakesHistory, model.FlakesHistoryDays)
	return flakesDays{w, manual}, err
}

// uncounted are the pipelines of the repos not counted, of the days since which
// all others are.
func (w flakesDays) uncounted(s store.Store, repoIDs []int64) (int64, error) {
	if w.since == 0 {
		return 0, nil
	}
	return s.FlakesUncounted(repoIDs, max(w.from, w.since), w.to)
}

func (w flakesDays) toldFlakes(uncounted int64) FlakesRange {
	return FlakesRange{DaysRange: w.told(), UncountedPipelines: uncounted, Manual: w.manual}
}

// Flakes tells which steps of the repos the user may read flaked in the days
// up to today. Of the repos named, one the user may not read is not found;
// with none named they are the user's, MaxRepos at most. It reads what was
// kept as the workflows ended, by as many statements however much that is.
func (s *Service) Flakes(a *Access, q FlakesQuery) (*FlakesReport, error) {
	window, err := flakesWindow(a, q.Days, q.Manual, s.clock())
	if err != nil {
		return nil, err
	}
	var asked *flakesAsked
	if q.StepID != 0 {
		if len(q.Repos) > 0 || q.Workflow != "" {
			return nil, InvalidError("step: want no repo and no workflow with it, the step tells them")
		}
		if asked, err = askedStep(a, q.StepID); err != nil {
			return nil, err
		}
		q.Repos, q.Workflow = []string{strconv.FormatInt(asked.view.RepoID, 10)}, asked.view.Workflow
	}
	repos, err := scopeRepos(a, q.Repos)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*model.Repo, len(repos))
	for _, repo := range repos {
		byID[repo.ID] = repo
	}
	read, err := readFlakes(a.Store(), slices.Collect(maps.Keys(byID)), q.Workflow, window)
	if err != nil {
		return nil, err
	}

	if asked != nil {
		id := asked.view.FlakyStepID
		read.flakes = slices.DeleteFunc(read.flakes, func(f *model.FlakeFailure) bool { return f.SeriesID != id })
		read.others = slices.DeleteFunc(read.others, func(o *model.FlakeOther) bool { return o.SeriesID != id })
	}

	r := &FlakesReport{FlakesRange: window.toldFlakes(read.uncounted), Workflows: read.workflows}
	r.Total = FlakesTotal{
		Flakes: int64(len(read.flakes)), FlakesDay: window.byDay(), PipelinesDay: window.byDay(), PipelinesKnownDay: window.byDay(), Commits: read.commits, CommitsRerun: read.rerun,
	}
	r.Weeks = flakesWeeks(read, window, &r.Total)

	bySeries := make(map[int64][]*model.FlakeFailure)
	for _, f := range read.flakes {
		addDay(r.Total.FlakesDay, window.index(f.Day), 1)
		bySeries[f.SeriesID] = append(bySeries[f.SeriesID], f)
	}
	others := make(map[int64]*FailedStep)
	for _, o := range read.others {
		series := read.series[o.SeriesID]
		other := others[o.SeriesID]
		if other == nil {
			other = &FailedStep{
				ID: series.ID, RepoID: series.RepoID, Repo: byID[series.RepoID].FullName, Workflow: series.Workflow, Matrix: series.Matrix, Name: series.Step,
			}
			others[o.SeriesID] = other
		}
		if o.Outcome == model.FlakeOutcomeReal {
			other.Real, r.Total.Real = o.Failures, r.Total.Real+o.Failures
		} else {
			other.UnknownFailures, r.Total.UnknownFailures = o.Failures, r.Total.UnknownFailures+o.Failures
		}
	}

	flaky := rankFlaky(bySeries)
	r.StepsTotal = len(flaky)
	flaky = flaky[:min(len(flaky), MaxFlakySteps)]
	days, err := a.Store().FlakeDays(flaky, window.from, window.to, window.manual)
	if err != nil {
		return nil, err
	}
	daysOf := make(map[int64][]*model.FlakeDay, len(flaky))
	for _, d := range days {
		daysOf[d.SeriesID] = append(daysOf[d.SeriesID], d)
	}
	r.Steps = make([]FlakyStep, 0, len(flaky))
	for _, id := range flaky {
		series := read.series[id]
		r.Steps = append(r.Steps, newFlakyStep(byID[series.RepoID], series, daysOf[id], bySeries[id], window))
	}
	rankSteps(r.Steps)

	r.NeverFlaked = neverFlaked(others, bySeries)
	r.NeverFlakedTotal = len(r.NeverFlaked)
	r.NeverFlaked = r.NeverFlaked[:min(len(r.NeverFlaked), MaxFlakySteps)]

	latest := slices.SortedFunc(slices.Values(read.flakes), func(x, y *model.FlakeFailure) int {
		return cmp.Or(cmp.Compare(y.Finished, x.Finished), cmp.Compare(y.StepID, x.StepID))
	})
	ids := make([]int64, 0, LatestFlakes)
	for _, f := range latest[:min(len(latest), LatestFlakes)] {
		ids = append(ids, f.StepID)
	}
	if asked != nil {
		ids = append(ids, q.StepID)
	}
	failures, err := a.Store().FlakeFailuresOf(ids...)
	if err != nil {
		return nil, err
	}
	if asked != nil {
		if asked.series != nil { // read whether it failed in the range or not
			read.series[asked.series.ID] = asked.series
		}
		r.Asked, asked.view.KnownFlake = &asked.view, r.Total.Flakes > 0
	}
	told, err := s.flakeFailures(a.Store(), failures, read.series, byID, nil)
	if err != nil {
		return nil, err
	}
	latestOf := make(map[int64]bool, LatestFlakes)
	for _, f := range latest[:min(len(latest), LatestFlakes)] {
		latestOf[f.StepID] = true
	}
	r.Latest = make([]FlakeFailureView, 0, len(told))
	for _, f := range told {
		if latestOf[f.Failed.StepID] {
			r.Latest = append(r.Latest, f)
		}
		if asked != nil && f.Failed.StepID == q.StepID {
			r.Asked.Failure = &f
		}
	}
	return r, nil
}

// flakesAsked is the step of a pipeline asked for, with its series, nil if no
// run of it is kept.
type flakesAsked struct {
	view   FlakesAsked
	series *model.FlakeSeries
}

// askedStep finds the step of a pipeline the user may read: as kept, also of a
// pipeline deleted since, or else by its names, as of one just failed, whose
// workflow runs on.
func askedStep(a *Access, stepID int64) (*flakesAsked, error) {
	s := a.Store()
	kept, err := s.FlakeStepGet(stepID)
	if err == nil {
		series, repo, err := flakyStep(a, kept.SeriesID)
		if err != nil {
			return nil, err
		}
		return &flakesAsked{series: series, view: FlakesAsked{
			StepID: stepID, FlakyStepID: series.ID, RepoID: repo.ID, Repo: repo.FullName, Workflow: series.Workflow, Matrix: series.Matrix, Name: series.Step,
		}}, nil
	}
	if !errors.Is(err, types.ErrRecordNotExist) {
		return nil, err
	}
	step, err := s.StepGet(stepID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	p, err := s.GetPipeline(step.PipelineID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	repo, err := a.FindRepo(strconv.FormatInt(p.RepoID, 10))
	if err != nil {
		return nil, err
	}
	workflows, err := s.WorkflowList(p)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(workflows, func(w *model.Workflow) bool { return w.PID == step.PPID })
	if i < 0 {
		return nil, ErrNotFound
	}
	w := workflows[i]
	asked := &flakesAsked{view: FlakesAsked{StepID: stepID, RepoID: repo.ID, Repo: repo.FullName, Workflow: w.Name, Matrix: w.Environ, Name: step.Name}}
	series, err := s.FlakeSeriesFind(repo.ID, model.FlakeKeyHash(w.Name, w.Environ, step.Name))
	switch {
	case err == nil:
		asked.series, asked.view.FlakyStepID = series, series.ID
	case !errors.Is(err, types.ErrRecordNotExist):
		return nil, err
	}
	return asked, nil
}

// flakesRead is what a report is made of.
type flakesRead struct {
	flakes         []*model.FlakeFailure
	others         []*model.FlakeOther
	days           []*model.FlakeRepoDay
	commits, rerun int64
	uncounted      int64
	series         map[int64]*model.FlakeSeries
	workflows      []string
}

// readFlakes reads them at once, and then the names of the steps, those of
// other workflows than the one asked for left out.
func readFlakes(s store.Store, repoIDs []int64, workflow string, w flakesDays) (*flakesRead, error) {
	slices.Sort(repoIDs)
	var (
		r flakesRead
		g errgroup.Group
	)
	g.Go(func() (err error) {
		r.flakes, err = s.Flakes(repoIDs, w.from, w.to, w.manual)
		return err
	})
	g.Go(func() (err error) {
		r.others, err = s.FlakesOther(repoIDs, w.from, w.to, w.manual)
		return err
	})
	g.Go(func() (err error) {
		r.days, err = s.FlakeRepoDays(repoIDs, workflow, w.from, w.to, w.manual)
		return err
	})
	g.Go(func() (err error) {
		r.commits, r.rerun, err = s.FlakeCodes(repoIDs, workflow, w.from, w.manual)
		return err
	})
	g.Go(func() (err error) {
		r.uncounted, err = w.uncounted(s, repoIDs)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	ids := make(map[int64]bool)
	for _, f := range r.flakes {
		ids[f.SeriesID] = true
	}
	for _, o := range r.others {
		ids[o.SeriesID] = true
	}
	var err error
	if r.series, err = flakeSeries(s, slices.Sorted(maps.Keys(ids))); err != nil {
		return nil, err
	}
	names := make(map[string]bool)
	for _, series := range r.series {
		names[series.Workflow] = true
	}
	r.workflows = slices.AppendSeq(make([]string, 0, len(names)), maps.Keys(names))
	slices.Sort(r.workflows)
	// a repo deleted meanwhile took its steps with it
	other := func(id int64) bool {
		series := r.series[id]
		return series == nil || workflow != "" && series.Workflow != workflow
	}
	r.flakes = slices.DeleteFunc(r.flakes, func(f *model.FlakeFailure) bool { return other(f.SeriesID) })
	r.others = slices.DeleteFunc(r.others, func(o *model.FlakeOther) bool { return other(o.SeriesID) })
	return &r, nil
}

// flakeSeries reads the steps with the ids, some at once.
func flakeSeries(s store.Store, ids []int64) (map[int64]*model.FlakeSeries, error) {
	const batch = 500
	parts := make([]map[int64]*model.FlakeSeries, (len(ids)+batch-1)/batch)
	var g errgroup.Group
	for i := range parts {
		g.Go(func() (err error) {
			parts[i], err = s.FlakeSeriesOf(ids[i*batch : min(len(ids), (i+1)*batch)]...)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	series := make(map[int64]*model.FlakeSeries, len(ids))
	for _, part := range parts {
		maps.Copy(series, part)
	}
	return series, nil
}

// rankFlaky are the steps by how much they flaked: the most first, of as many
// the one that did last.
func rankFlaky(flakes map[int64][]*model.FlakeFailure) []int64 {
	return slices.SortedFunc(maps.Keys(flakes), func(x, y int64) int {
		return cmp.Or(cmp.Compare(len(flakes[y]), len(flakes[x])), cmp.Compare(lastFlake(flakes[y]), lastFlake(flakes[x])), cmp.Compare(x, y))
	})
}

// rankSteps orders steps ranked by rankFlaky by how often they flaked too: as
// many flakes of fewer runs go before.
func rankSteps(steps []FlakyStep) {
	slices.SortStableFunc(steps, func(x, y FlakyStep) int {
		return cmp.Or(cmp.Compare(y.Flakes, x.Flakes), cmp.Compare(x.Runs, y.Runs))
	})
}

// neverFlaked are the steps that failed and have no flake, the one that failed
// most first.
func neverFlaked(failed map[int64]*FailedStep, flakes map[int64][]*model.FlakeFailure) []FailedStep {
	never := make([]FailedStep, 0, len(failed))
	for id, step := range failed {
		if len(flakes[id]) == 0 {
			never = append(never, *step)
		}
	}
	slices.SortFunc(never, func(x, y FailedStep) int {
		return cmp.Or(cmp.Compare(y.Real, x.Real), cmp.Compare(y.UnknownFailures, x.UnknownFailures), cmp.Compare(x.ID, y.ID))
	})
	return never
}

func lastFlake(flakes []*model.FlakeFailure) int64 {
	var last int64
	for _, f := range flakes {
		last = max(last, f.Finished)
	}
	return last
}

// pullOf is a pull request of a repo.
type pullOf struct {
	repoID int64
	number string
}

// hits are what flakes hit: each once.
type hits struct {
	pipelines, workflows map[int64]bool
	pulls                map[pullOf]bool
	lostS                int64
}

func newHits() *hits {
	return &hits{pipelines: make(map[int64]bool), workflows: make(map[int64]bool), pulls: make(map[pullOf]bool)}
}

func (h *hits) add(f *model.FlakeFailure) {
	h.pipelines[f.PipelineID] = true
	if f.PullRequest != "" {
		h.pulls[pullOf{f.RepoID, f.PullRequest}] = true
	}
	if !h.workflows[f.WorkflowID] { // its steps tell the same time
		h.workflows[f.WorkflowID] = true
		h.lostS += f.LostS
	}
}

// flakesWeeks are the weeks of the range; it adds the workflows and the
// pipelines that ran to the total.
func flakesWeeks(read *flakesRead, window flakesDays, total *FlakesTotal) []FlakesWeek {
	n := window.n / weekDays
	flakes, pipelines, known := make([]int64, n), make([]int64, n), make([]int64, n)
	hit := make([]*hits, n)
	for i := range hit {
		hit[i] = newHits()
	}
	for _, f := range read.flakes {
		week := window.week(window.index(f.Day))
		flakes[week]++
		hit[week].add(f)
	}
	for _, d := range read.days {
		day := window.index(d.Day)
		week := window.week(day)
		addDay(total.PipelinesDay, day, d.Pipelines)
		addDay(total.PipelinesKnownDay, day, d.PipelinesKnown)
		pipelines[week] += d.Pipelines
		known[week] += d.PipelinesKnown
		total.WorkflowRuns += d.Workflows
		total.WorkflowRunsKnown += d.WorkflowsKnown
	}
	weeks := make([]FlakesWeek, 0, n)
	for week := n - 1; week >= 0; week-- {
		w := FlakesWeek{From: dateOf(window.weekFrom(week))}
		if window.counted(week) {
			w.Flakes, w.Pipelines, w.PipelinesKnown = &flakes[week], &pipelines[week], &known[week]
			w.PipelinesHit, w.PullsHit, w.LostS = new(int64(len(hit[week].pipelines))), new(int64(len(hit[week].pulls))), &hit[week].lostS
		}
		weeks = append(weeks, w)
	}
	return weeks
}
