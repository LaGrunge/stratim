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

// The steps that failed on code they passed on too, as kept when each
// workflow ended (package flakes): the pipelines and their steps are not read.

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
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

// FlakesRange are the days the flakes are of: UTC days, up to today, which is
// not over. A failure is of the day its pipeline was created, once its
// workflow ended.
type FlakesRange struct {
	From string `json:"from"`
	To   string `json:"to"`
	// CountedSince is the first day since which the workflows of all pipelines
	// are counted; it moves back while those from before the server counted
	// them are. Left out when no day of the range is yet.
	CountedSince string `json:"counted_since,omitempty"`
	// Counting tells that those from before the server counted them still are
	// counted, or are to be: down to HistoryFrom.
	Counting bool `json:"counting"`
	// HistoryFrom is the first day that is counted at all.
	HistoryFrom string `json:"history_from"`
	// Manual tells that the pipelines started by hand are told too.
	Manual bool `json:"manual"`
} //	@name	FlakesRange

// FlakesTotal is what all days of the range have, as far as they are counted.
type FlakesTotal struct {
	Flakes int64 `json:"flakes"`
	// FlakesDay are the flakes of each day, the oldest first.
	FlakesDay []int64 `json:"flakes_day"`
	// Real are the failures on code the step never passed on.
	Real int64 `json:"real"`
	// UnknownFailures are those on code that is not known: any may be a flake.
	UnknownFailures int64 `json:"unknown_failures"`
	// WorkflowRuns are the runs of workflows with a step that failed or passed,
	// WorkflowRunsKnown those of them whose code is known: only in those a
	// flake can be told.
	WorkflowRuns      int64 `json:"workflow_runs"`
	WorkflowRunsKnown int64 `json:"workflow_runs_known"`
	// Commits are the different commits built, with what they check out, as
	// far as known; CommitsRerun those of them a workflow ran more than once
	// on: only on those a flake shows.
	Commits      int64 `json:"commits"`
	CommitsRerun int64 `json:"commits_rerun"`
} //	@name	FlakesTotal

// FlakesWeek is a week, of 7 days up to the last one: its numbers are null
// until all of it is counted.
type FlakesWeek struct {
	From   string `json:"from"`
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
	// The same by day, the oldest first.
	RunsDay        []int64 `json:"runs_day"`
	FlakesDay      []int64 `json:"flakes_day"`
	RealDay        []int64 `json:"real_day"`
	UnknownRunsDay []int64 `json:"unknown_runs_day"`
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
	Name        string `json:"name"`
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
	// Cause is the first cause found in its log, where the causes are told:
	// left out if none was found.
	Cause *CauseView `json:"cause,omitempty"`
} //	@name	FlakeFailure

// FlakesReport is which steps of repos flaked.
type FlakesReport struct {
	FlakesRange
	Total FlakesTotal `json:"total"`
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
} //	@name	FlakeFailurePage

// ETag tells whether the page changed.
func (p *FlakeFailurePage) ETag() string { return ETagOf(p) }

// FlakesQuery asks for the flakes of repos.
type FlakesQuery struct {
	// Repos are the repos, by id or full name; the user's when none.
	Repos []string
	// Workflow is the only workflow told of, "" for all.
	Workflow string
	// Days are whole weeks, DefaultStatsDays when 0.
	Days int
	// Manual tells of the pipelines started by hand too.
	Manual bool
}

// flakesDays is the window of days of a report of flakes.
type flakesDays struct {
	statsDays
	manual bool
}

// flakesWindow is the window of the days up to today, UTC.
func flakesWindow(a *Access, days int, manual bool, now time.Time) (flakesDays, error) {
	today := model.StatsDayOf(now.Unix())
	w, err := daysWindow(a, days, today, today+model.DaySeconds, model.FlakesHistory, model.FlakesHistoryDays)
	return flakesDays{w, manual}, err
}

func (w flakesDays) toldFlakes() FlakesRange {
	r := w.told()
	return FlakesRange{
		From: r.From, To: r.To, CountedSince: r.CountedSince, Counting: r.Counting, HistoryFrom: r.HistoryFrom, Manual: w.manual,
	}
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

	r := &FlakesReport{FlakesRange: window.toldFlakes(), Workflows: read.workflows}
	r.Total = FlakesTotal{
		Flakes: int64(len(read.flakes)), FlakesDay: make([]int64, window.n), Commits: read.commits, CommitsRerun: read.rerun,
	}
	r.Weeks = flakesWeeks(read, window, &r.Total)

	bySeries := make(map[int64][]*model.FlakeFailure)
	for _, f := range read.flakes {
		r.Total.FlakesDay[window.index(f.Day)]++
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

	flaky := slices.SortedFunc(maps.Keys(bySeries), func(x, y int64) int {
		return cmp.Or(cmp.Compare(len(bySeries[y]), len(bySeries[x])), cmp.Compare(lastFlake(bySeries[y]), lastFlake(bySeries[x])), cmp.Compare(x, y))
	})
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
	slices.SortStableFunc(r.Steps, func(x, y FlakyStep) int {
		return cmp.Or(cmp.Compare(y.Flakes, x.Flakes), cmp.Compare(x.Runs, y.Runs)) // as many of fewer are more often
	})

	r.NeverFlaked = make([]FailedStep, 0, len(others))
	for id, other := range others {
		if len(bySeries[id]) == 0 {
			r.NeverFlaked = append(r.NeverFlaked, *other)
		}
	}
	slices.SortFunc(r.NeverFlaked, func(x, y FailedStep) int {
		return cmp.Or(cmp.Compare(y.Real, x.Real), cmp.Compare(y.UnknownFailures, x.UnknownFailures), cmp.Compare(x.ID, y.ID))
	})
	r.NeverFlakedTotal = len(r.NeverFlaked)
	r.NeverFlaked = r.NeverFlaked[:min(len(r.NeverFlaked), MaxFlakySteps)]

	latest := slices.SortedFunc(slices.Values(read.flakes), func(x, y *model.FlakeFailure) int {
		return cmp.Or(cmp.Compare(y.Finished, x.Finished), cmp.Compare(y.StepID, x.StepID))
	})
	ids := make([]int64, 0, LatestFlakes)
	for _, f := range latest[:min(len(latest), LatestFlakes)] {
		ids = append(ids, f.StepID)
	}
	failures, err := a.Store().FlakeFailuresOf(ids...)
	if err != nil {
		return nil, err
	}
	r.Latest, err = s.flakeFailures(a.Store(), failures, read.series, byID, nil)
	return r, err
}

// flakesRead is what a report is made of.
type flakesRead struct {
	flakes         []*model.FlakeFailure
	others         []*model.FlakeOther
	days           []*model.FlakeRepoDay
	commits, rerun int64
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

// flakesWeeks are the weeks of the range; it adds the workflows that ran to
// the total.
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
		week := window.week(window.index(d.Day))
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

// newFlakyStep is the step by its days and its flakes in the window.
func newFlakyStep(repo *model.Repo, series *model.FlakeSeries, days []*model.FlakeDay, flakes []*model.FlakeFailure, window flakesDays) FlakyStep {
	step := FlakyStep{
		ID: series.ID, RepoID: repo.ID, Repo: repo.FullName, Workflow: series.Workflow, Matrix: series.Matrix, Name: series.Step,
		RunsDay: make([]int64, window.n), FlakesDay: make([]int64, window.n), RealDay: make([]int64, window.n), UnknownRunsDay: make([]int64, window.n),
		LastFlakeAt: TimeAt(lastFlake(flakes)),
	}
	for _, d := range days {
		i := window.index(d.Day)
		step.RunsDay[i] += d.Runs
		step.FlakesDay[i] += d.Flakes
		step.RealDay[i] += d.Real
		step.UnknownRunsDay[i] += d.UnknownRuns
		step.Runs += d.Runs
		step.Flakes += d.Flakes
		step.Real += d.Real
		step.UnknownRuns += d.UnknownRuns
		step.UnknownFailures += d.UnknownFailures
	}
	hit := newHits()
	for _, f := range flakes {
		hit.add(f)
	}
	step.PullsHit, step.LostS = int64(len(hit.pulls)), hit.lostS
	return step
}

// flakeFailures tells of the failures, of steps of the series and the repos
// given, with the causes given, if any.
func (s *Service) flakeFailures(from store.Store, failures []*model.FlakeFailure, series map[int64]*model.FlakeSeries,
	repos map[int64]*model.Repo, causes Causes,
) ([]FlakeFailureView, error) {
	pipelines := make(map[int64]bool)
	for _, f := range failures {
		pipelines[f.PipelineID] = true
		if f.PassedStepID != 0 {
			pipelines[f.PassedPipelineID] = true
		}
	}
	kept, err := from.PipelinesKept(slices.Sorted(maps.Keys(pipelines))...)
	if err != nil {
		return nil, err
	}
	views := make([]FlakeFailureView, 0, len(failures))
	for _, f := range failures {
		of, repo := series[f.SeriesID], repos[f.RepoID]
		if of == nil || repo == nil {
			continue
		}
		v := FlakeFailureView{
			FlakyStepID: f.SeriesID, RepoID: repo.ID, Repo: repo.FullName, Workflow: of.Workflow, Name: of.Step, Outcome: string(f.Outcome),
			FailedAt: TimeAt(f.Finished), Trigger: string(f.Event), PullRequest: f.PullRequest, Branch: f.Branch, Commit: f.Commit,
			Run: f.Run, Runs: f.Runs,
		}
		line := 0
		if cause := causes[f.StepID]; cause != nil {
			v.Cause, line = causeView(cause), cause.Line
		}
		v.Failed = s.flakeRunRef(repo, f.StepID, f.PipelineID, f.Number, line, kept)
		if f.PassedStepID != 0 {
			v.Passed = new(s.flakeRunRef(repo, f.PassedStepID, f.PassedPipelineID, f.PassedNumber, 0, kept))
		}
		views = append(views, v)
	}
	return views, nil
}

// flakeRunRef is a run of a step, its log open at the line unless that is 0.
func (s *Service) flakeRunRef(repo *model.Repo, stepID, pipelineID, number int64, line int, kept map[int64]bool) FlakeRunRef {
	ref := FlakeRunRef{StepID: stepID, PipelineID: pipelineID, PipelineNumber: number, Deleted: !kept[pipelineID]}
	if ref.Deleted {
		return ref
	}
	l := repoLinks{host: s.Host, old: s.OldUI != nil && s.OldUI()} // its links to the forge are not told
	ref.URL = pipelineURL(l, repo, number)
	if !l.old {
		ref.URL += fmt.Sprintf("?step=%d", stepID)
		if line > 0 {
			ref.URL += fmt.Sprintf("&L=%d", line)
		}
	}
	return ref
}

// flakyStep finds a step the user may read, with its repo.
func flakyStep(a *Access, id int64) (*model.FlakeSeries, *model.Repo, error) {
	found, err := a.Store().FlakeSeriesOf(id)
	if err != nil {
		return nil, nil, err
	}
	series := found[id]
	if series == nil {
		return nil, nil, ErrNotFound
	}
	repo, err := a.FindRepo(strconv.FormatInt(series.RepoID, 10))
	return series, repo, err
}

// FlakyStep tells what is known of the flakes of a step the user may read, in
// the days up to today: its days, its last runs, why it flaked.
func (s *Service) FlakyStep(a *Access, id int64, days int, manual bool) (*FlakyStepReport, error) {
	window, err := flakesWindow(a, days, manual, s.clock())
	if err != nil {
		return nil, err
	}
	series, repo, err := flakyStep(a, id)
	if err != nil {
		return nil, err
	}
	var (
		byDay  []*model.FlakeDay
		flakes []*model.FlakeFailure
		runs   []*model.FlakeStepRun
		g      errgroup.Group
	)
	g.Go(func() (err error) {
		byDay, err = a.Store().FlakeDays([]int64{id}, window.from, window.to, manual)
		return err
	})
	g.Go(func() (err error) {
		flakes, err = a.Store().FlakeFailures(model.FlakeFailuresQuery{
			SeriesID: id, From: window.from, To: window.to, Manual: manual, Outcome: model.FlakeOutcomeFlake,
		})
		return err
	})
	g.Go(func() (err error) {
		runs, err = a.Store().FlakeStepsLast(id, manual, FlakeRecentRuns)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}

	r := &FlakyStepReport{FlakesRange: window.toldFlakes(), Step: newFlakyStep(repo, series, byDay, flakes, window)}
	pipelines := make([]int64, 0, len(runs))
	for _, run := range runs {
		pipelines = append(pipelines, run.PipelineID)
	}
	kept, err := a.Store().PipelinesKept(pipelines...)
	if err != nil {
		return nil, err
	}
	r.Recent = make([]FlakeStepRunView, 0, len(runs))
	for _, run := range slices.Backward(runs) {
		r.Recent = append(r.Recent, FlakeStepRunView{
			FlakeRunRef: s.flakeRunRef(repo, run.StepID, run.PipelineID, run.Number, 0, kept),
			Outcome:     cmp.Or(string(run.Outcome), "passed"), FinishedAt: TimeAt(run.Finished), DurationS: run.DurationS,
		})
	}

	ids := make([]int64, 0, len(flakes))
	for _, f := range flakes {
		ids = append(ids, f.StepID)
	}
	causes, err := a.Store().StepCausesOf(ids, false)
	if err != nil {
		return nil, err
	}
	// of those told: the first, the last ones, and one of each cause
	var examples []*model.FlakeFailure
	count := make(map[string]int64)
	for _, f := range flakes {
		cause := causes[f.StepID]
		if cause == nil {
			r.WithoutCause++
			continue
		}
		signature := cause.Signature()
		if count[signature]++; count[signature] == 1 {
			examples = append(examples, f)
		}
	}
	tell := func(failures []*model.FlakeFailure) ([]FlakeFailureView, error) {
		return s.flakeFailures(a.Store(), failures, map[int64]*model.FlakeSeries{id: series}, map[int64]*model.Repo{repo.ID: repo}, causes)
	}
	told, err := tell(slices.Concat(flakes[:min(len(flakes), stepLatest)], examples, flakes[max(len(flakes)-1, 0):]))
	if err != nil {
		return nil, err
	}
	last := min(len(flakes), stepLatest)
	r.Latest = told[:last]
	if len(flakes) > 0 {
		r.First = &told[len(told)-1]
	}
	ids = ids[:0]
	for _, f := range examples {
		ids = append(ids, f.StepID)
	}
	excerpts, err := a.Store().StepCausesOf(ids, true)
	if err != nil {
		return nil, err
	}
	r.Causes = make([]FlakeCause, 0, len(examples))
	for i, f := range examples {
		signature := causes[f.StepID].Signature()
		cause := FlakeCause{Signature: signature, Flakes: count[signature], Example: told[last+i], Excerpt: []model.CauseLine{}, Untrusted: true}
		if with := excerpts[f.StepID]; with != nil && with.Excerpt != nil {
			cause.Excerpt = with.Excerpt
		}
		r.Causes = append(r.Causes, cause)
	}
	slices.SortStableFunc(r.Causes, func(x, y FlakeCause) int { return cmp.Compare(y.Flakes, x.Flakes) })
	return r, nil
}

// FlakeFailuresQuery asks for a page of the failures of a step.
type FlakeFailuresQuery struct {
	ID   int64
	Days int
	// Day is the only day told of, as 2006-01-02, "" for all.
	Day    string
	Manual bool
	// Outcome is the only one told of, "" for all.
	Outcome string
	// Cursor is the NextCursor of the page before.
	Cursor string
	// Limit is DefaultFlakeFailures when 0.
	Limit int
}

// FlakeFailures are the failures of a step the user may read, in the days up
// to today, the last first, with their causes.
func (s *Service) FlakeFailures(a *Access, q FlakeFailuresQuery) (*FlakeFailurePage, error) {
	window, err := flakesWindow(a, q.Days, q.Manual, s.clock())
	if err != nil {
		return nil, err
	}
	find := model.FlakeFailuresQuery{
		SeriesID: q.ID, From: window.from, To: window.to, Manual: q.Manual, Outcome: model.FlakeOutcome(q.Outcome), Limit: q.Limit,
	}
	switch find.Outcome {
	case "", model.FlakeOutcomeFlake, model.FlakeOutcomeReal, model.FlakeOutcomeUnknown:
	default:
		return nil, InvalidError("outcome: want flake, real or unknown")
	}
	switch {
	case find.Limit == 0:
		find.Limit = DefaultFlakeFailures
	case find.Limit < 0 || find.Limit > MaxFlakeFailures:
		return nil, InvalidError("limit: want 1 to %d", MaxFlakeFailures)
	}
	if q.Day != "" {
		day, err := time.Parse(time.DateOnly, q.Day)
		if err != nil {
			return nil, InvalidError("day: want a day as 2006-01-02")
		}
		find.From, find.To = max(find.From, day.Unix()), min(find.To, day.Unix()+model.DaySeconds)
	}
	if q.Cursor != "" {
		finished, stepID, _ := strings.Cut(q.Cursor, "-")
		var err1, err2 error
		find.BeforeFinished, err1 = strconv.ParseInt(finished, 10, 64)
		find.BeforeStepID, err2 = strconv.ParseInt(stepID, 10, 64)
		if err1 != nil || err2 != nil || find.BeforeStepID <= 0 {
			return nil, InvalidError("cursor: want the next_cursor of the page before")
		}
	}
	series, repo, err := flakyStep(a, q.ID)
	if err != nil {
		return nil, err
	}
	find.Limit++ // one more, to tell whether there is a next page
	failures, err := a.Store().FlakeFailures(find)
	if err != nil {
		return nil, err
	}
	page := &FlakeFailurePage{}
	if len(failures) == find.Limit {
		failures = failures[:find.Limit-1]
		last := failures[len(failures)-1]
		page.NextCursor = fmt.Sprintf("%d-%d", last.Finished, last.StepID)
	}
	ids := make([]int64, 0, len(failures))
	for _, f := range failures {
		ids = append(ids, f.StepID)
	}
	causes, err := a.Store().StepCausesOf(ids, false)
	if err != nil {
		return nil, err
	}
	page.Items, err = s.flakeFailures(a.Store(), failures, map[int64]*model.FlakeSeries{q.ID: series}, map[int64]*model.Repo{repo.ID: repo}, causes)
	return page, err
}
