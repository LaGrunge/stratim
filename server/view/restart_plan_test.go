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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

func TestStagesTake(t *testing.T) {
	type timed struct {
		RestartPlanStep
		StepTiming
	}
	step := func(stage int, s int64) timed {
		return timed{RestartPlanStep{EstimateS: &s}, StepTiming{Stage: stage}}
	}
	take := func(of ...timed) any {
		var steps []RestartPlanStep
		var timings []StepTiming
		for _, s := range of {
			steps, timings = append(steps, s.RestartPlanStep), append(timings, s.StepTiming)
		}
		if of := stagesTake(steps, timings, func(t *StepTiming) int { return t.Stage }); of != nil {
			return *of
		}
		return nil
	}
	assert.EqualValues(t, 50, take(step(0, 10), step(1, 40), step(1, 25)), "the steps of a stage run at once")
	assert.EqualValues(t, 40, take(step(-1, 10), step(1, 40)), "one that does not run takes nothing")
	assert.EqualValues(t, 0, take())

	unknown := timed{Stage: 1}
	assert.Nil(t, take(step(0, 10), unknown))
	unknown.OnlyOnFailure = true
	assert.EqualValues(t, 10, take(step(0, 10), unknown), "one that runs only if another fails does not count")
	unknown.OnlyOnFailure, unknown.Daemon = false, true
	assert.EqualValues(t, 10, take(step(0, 10), unknown), "nor does a service")
}

func TestTypicalOfAStep(t *testing.T) {
	series := &statsSeries{}
	assert.Nil(t, series.typical())
	var before, now model.Histogram
	before.Observe(100)
	series.weeks[1] = before
	assert.InDelta(t, 100, *series.typical(), 10, "none ran in the last week")
	now.Observe(20)
	series.weeks[0] = now
	assert.InDelta(t, 20, *series.typical(), 3)
}

// Workflows run at once but for those that wait for others, each variant of these.
func TestRestartTakes(t *testing.T) {
	w := func(name string, seconds int64) RestartPlanWorkflow {
		return RestartPlanWorkflow{Name: name, EstimateS: &seconds}
	}
	workflows := []RestartPlanWorkflow{w("deploy", 5), w("pkg", 10), w("pkg", 30), w("test", 20), w("lint", 40)}
	dependsOn := [][]string{{"test", "gone"}, nil, nil, {"pkg"}, nil}
	of := func(w *RestartPlanWorkflow) *int64 { return w.EstimateS }
	assert.EqualValues(t, 55, *RestartTakes(workflows, dependsOn, of))
	assert.EqualValues(t, 40, *RestartTakes(workflows[4:], dependsOn[4:], of))
	workflows[1].EstimateS = nil
	assert.Nil(t, RestartTakes(workflows, dependsOn, of), "that of one is not known")
}

// A step takes the median of its workflow, or as long as it last took; a workflow with
// one of neither has no estimate.
func TestEstimateRestart(t *testing.T) {
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{UserID: user.ID, ForgeRemoteID: "r", Owner: "o", Name: "r", FullName: "o/r", IsActive: true}
	require.NoError(t, s.CreateRepo(repo))
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	var took model.Histogram
	took.Observe(300)
	day := &model.StatsDay{
		RepoID: repo.ID, Scope: model.StatsSteps("rpm"), Day: model.StatsDayOf(now.AddDate(0, 0, -1).Unix()),
		Workflow: "rpm", Step: "build", Runs: 1, Durations: took.Encode(),
	}
	day.SetKey()
	require.NoError(t, errOf(s.StatsAdd(t.Context(), &model.StatsPipeline{RepoID: repo.ID, Day: day.Day, PipelineID: 1}, []*model.StatsDay{day})))
	plan := &RestartPlan{Workflows: []RestartPlanWorkflow{
		{Name: "pkg", Steps: []RestartPlanStep{{Name: "build"}, {Name: "test"}}},
		{Name: "rpm", Steps: []RestartPlanStep{{Name: "build"}, {Name: "new"}}},
	}}
	timings := [][]StepTiming{
		{{Stage: -1, WholeStage: 0, LastS: 30}, {Stage: 0, WholeStage: 1, LastS: 12}},
		{{Stage: -1, WholeStage: 0, LastS: 30}, {Stage: 0, WholeStage: 1, LastS: -1}},
	}
	require.NoError(t, (&Service{Now: func() time.Time { return now }}).EstimateRestart(NewAccess(s, Principal{User: user}), repo, &model.Pipeline{Event: model.EventPull}, plan, timings))
	assert.Nil(t, plan.WholePipelineS, "none passed")

	// the whole takes as long as the last that passed and ran whole, on another branch if
	// none did on its own
	service := &Service{Now: func() time.Time { return now }, Durations: summary.NewDurations(0)}
	for _, event := range []model.WebhookEvent{model.EventCron, model.EventPull} {
		passed := &model.Pipeline{RepoID: repo.ID, Event: event, Branch: "main", Status: model.StatusSuccess, Started: 100, Finished: 4300}
		require.NoError(t, s.CreatePipeline(passed))
		require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Event: event, Branch: "main", Status: model.StatusFailure, Started: 5000, Finished: 5001}))
		require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Event: event, Branch: "main", Status: model.StatusSuccess, Started: 6000, Finished: 6001, PartialRestart: true}))
		told := new(RestartPlan)
		require.NoError(t, service.EstimateRestart(NewAccess(s, Principal{User: user}), repo, &model.Pipeline{Event: event, Branch: "main", Status: model.StatusFailure, PartialRestart: true}, told, nil))
		require.NotNil(t, told.WholePipelineS, event)
		assert.EqualValues(t, 4200, *told.WholePipelineS, event)
		told = new(RestartPlan)
		require.NoError(t, service.EstimateRestart(NewAccess(s, Principal{User: user}), repo, &model.Pipeline{Event: event, Branch: "new", Status: model.StatusFailure}, told, nil))
		require.NotNil(t, told.WholePipelineS, event)
		assert.EqualValues(t, 4200, *told.WholePipelineS, event)
	}
	pkg, rpm := plan.Workflows[0], plan.Workflows[1]
	require.NotNil(t, pkg.EstimateS)
	require.NotNil(t, pkg.WholeS)
	assert.EqualValues(t, 12, *pkg.EstimateS)
	assert.EqualValues(t, 42, *pkg.WholeS)
	assert.InDelta(t, 300, *rpm.Steps[0].EstimateS, 30, "the median of its own workflow comes first")
	assert.Nil(t, rpm.Steps[1].EstimateS)
	assert.Nil(t, rpm.EstimateS)
	assert.Nil(t, rpm.WholeS)
}
