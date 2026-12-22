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
	"cmp"
	"slices"
	"strconv"

	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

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
		left   int64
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
	g.Go(func() (err error) {
		left, err = window.uncounted(a.Store(), []int64{repo.ID})
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}

	r := &FlakyStepReport{FlakesRange: window.toldFlakes(left), Step: newFlakyStep(repo, series, byDay, flakes, window)}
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
	groups, without := groupCauses(flakes, causes)
	r.WithoutCause = without
	// told are the last ones, one of each cause, and the first
	examples := make([]*model.FlakeFailure, 0, len(groups))
	for _, g := range groups {
		examples = append(examples, g.last)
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
	r.Causes = make([]FlakeCause, 0, len(groups))
	for i, g := range groups {
		cause := FlakeCause{Signature: g.signature, Flakes: g.flakes, Example: told[last+i], Excerpt: []model.CauseLine{}, Untrusted: true}
		if with := excerpts[g.last.StepID]; with != nil && with.Excerpt != nil {
			cause.Excerpt = with.Excerpt
		}
		r.Causes = append(r.Causes, cause)
	}
	return r, nil
}

// causeGroup are the flakes whose causes have one signature.
type causeGroup struct {
	signature string
	flakes    int64
	last      *model.FlakeFailure
}

// groupCauses groups the flakes, the last first, by the signatures of their
// causes, the one of most flakes first, of as many the one seen last; without
// counts those no cause is known of.
func groupCauses(flakes []*model.FlakeFailure, causes Causes) (groups []causeGroup, without int64) {
	at := make(map[string]int)
	for _, f := range flakes {
		cause := causes[f.StepID]
		if cause == nil {
			without++
			continue
		}
		signature := cause.Signature()
		i, ok := at[signature]
		if !ok {
			i = len(groups)
			at[signature], groups = i, append(groups, causeGroup{signature: signature, last: f})
		}
		groups[i].flakes++
	}
	slices.SortStableFunc(groups, func(x, y causeGroup) int { return cmp.Compare(y.flakes, x.flakes) })
	return groups, without
}

// newFlakyStep is the step by its days and its flakes in the window.
func newFlakyStep(repo *model.Repo, series *model.FlakeSeries, days []*model.FlakeDay, flakes []*model.FlakeFailure, window flakesDays) FlakyStep {
	step := FlakyStep{
		ID: series.ID, RepoID: repo.ID, Repo: repo.FullName, Workflow: series.Workflow, Matrix: series.Matrix, Name: series.Step,
		RunsDay: window.byDay(), FlakesDay: window.byDay(), RealDay: window.byDay(), UnknownRunsDay: window.byDay(),
		LastFlakeAt: TimeAt(lastFlake(flakes)),
	}
	for _, d := range days {
		i := window.index(d.Day)
		addDay(step.RunsDay, i, d.Runs)
		addDay(step.FlakesDay, i, d.Flakes)
		addDay(step.RealDay, i, d.Real)
		addDay(step.UnknownRunsDay, i, d.UnknownRuns)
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
