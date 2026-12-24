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

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// Configs are built in turns; one that waits too long is refused, to be asked again.
func TestAcquireConfigBuild(t *testing.T) {
	release, err := acquireConfigBuild(t.Context(), configBuildsV2, time.Minute)
	require.NoError(t, err)
	_, err = acquireConfigBuild(t.Context(), configBuildsV2, time.Millisecond)
	refused, ok := errors.AsType[*view.Error](err)
	require.True(t, ok, err)
	assert.Equal(t, view.Overloaded, refused.Kind)
	assert.Positive(t, refused.RetryAfter)
	release()
	release, err = acquireConfigBuild(t.Context(), configBuildsV2, time.Minute)
	require.NoError(t, err)
	release()
}

// What did not answer is told, and when to ask again.
func TestRestartErrorOfAnOutage(t *testing.T) {
	away := &pipeline.ErrUnavailable{Msg: "o/lib: the forge limits the calls", RetryAfter: 90 * time.Second, Err: context.DeadlineExceeded}
	for _, tt := range []struct {
		err  error
		want view.Error
	}{
		{away, view.Error{Kind: view.Unavailable, Msg: away.Msg, RetryAfter: 90 * time.Second}},
		{fmt.Errorf("plan: %w", context.DeadlineExceeded), view.Error{Kind: view.Timeout, Msg: "planning the restart took too long, try again", RetryAfter: restartPlanRetry}},
	} {
		told, ok := errors.AsType[*view.Error](restartError(tt.err))
		require.True(t, ok, tt.err)
		assert.Equal(t, tt.want, *told)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	handlePipelineErr(c, away)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "90", w.Header().Get("Retry-After"))
	assert.Equal(t, away.Msg, w.Body.String())
}

// The view of a plan counts what becomes of the steps, has how long each took when it
// passed, the warnings, and tells of the config only if there are lines to add.
func TestRestartPlanView(t *testing.T) {
	ref := func(name string) compiler.StepRef { return compiler.StepRef{Kind: compiler.StepKindStep, Name: name} }
	run := func(state model.StatusValue, started, finished int64) *ran.Run {
		return &ran.Run{StepID: 7, PipelineNumber: 3, State: state, Started: started, Finished: finished}
	}
	w := &pipeline.PlannedWorkflow{
		Workflow: &continuation.Workflow{From: "test", Steps: []continuation.Decision{
			{StepRef: ref("build"), Action: continuation.Credit, Ran: run(model.StatusSuccess, 100, 130)},
			{StepRef: ref("docs"), Action: continuation.Skip},
			{StepRef: ref("test"), Action: continuation.Run, Ran: run(model.StatusFailure, 130, 190)},
		}},
		Name: "pkg", Refs: []string{"pkg/build", "pkg/docs", "pkg/test"}, Daemons: make([]bool, 3),
		Stages:      map[compiler.StepRef]int{ref("test"): 0},
		WholeStages: map[compiler.StepRef]int{ref("build"): 0, ref("docs"): 1, ref("test"): 2},
	}
	plan := &pipeline.RestartPlan{Asked: &model.Pipeline{ID: 1}, From: &model.Pipeline{ID: 2, Number: 5}, Workflows: []*pipeline.PlannedWorkflow{w}, Warnings: []string{"mind the gap"}}
	told, timings := restartPlanView(plan)
	require.Len(t, told.Workflows, 1)
	got := told.Workflows[0]
	assert.Equal(t, []int{1, 1, 1}, []int{got.Run, got.Credited, got.Skipped})
	assert.Equal(t, []string{"mind the gap"}, told.Warnings)
	assert.Equal(t, view.RestartPlanNext+"; "+view.RestartPlanCredits, told.Next)
	assert.Equal(t, [][]view.StepTiming{{
		{Stage: -1, WholeStage: 0, LastS: 30}, {Stage: -1, WholeStage: 1, LastS: -1}, {Stage: 0, WholeStage: 2, LastS: -1},
	}}, timings, "how long one took that failed says nothing")

	w.Mind = []continuation.Note{{Code: continuation.NoteAddInputs, Step: "test", Add: "inputs: []"}}
	told, _ = restartPlanView(plan)
	assert.Equal(t, view.RestartPlanNext+"; "+view.RestartPlanAdds+"; "+view.RestartPlanCredits, told.Next)
	w.Steps = w.Steps[2:]
	w.Refs, w.Daemons = w.Refs[2:], w.Daemons[2:]
	told, _ = restartPlanView(plan)
	assert.Equal(t, view.RestartPlanNext+"; "+view.RestartPlanAdds, told.Next, "none is credited")
}

// The plans of who may only read wait for each other, and never keep a restart waiting.
func TestReadersPlansKeepNoRestartWaiting(t *testing.T) {
	env := newRunEnv(t)
	reader := env.createBot(t, BotTokenRequest{Name: "reader", Scopes: []model.BotScope{model.BotScopeRead}})
	other := env.createBot(t, BotTokenRequest{Name: "other", Scopes: []model.BotScope{model.BotScopeRead}})
	p := env.pipelineThatFailed(t)
	wasBuild, wasRestart := configBuildWait, restartWait
	t.Cleanup(func() { configBuildWait, restartWait = wasBuild, wasRestart })
	configBuildWait, restartWait = time.Millisecond, time.Millisecond
	plan := func(by BotTokenCreated) int {
		status, body := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/restart-plan", p.ID), botAuth(by.Token), nil)
		if status == http.StatusTooManyRequests {
			assert.Contains(t, string(body), `"retry_after_s":5`)
		}
		return status
	}
	held := func(release func(), err error) func() {
		t.Helper()
		require.NoError(t, err)
		return release
	}

	release := held(acquireConfigBuild(t.Context(), configBuildsV2, time.Minute))
	assert.Equal(t, http.StatusOK, plan(reader), "nor does it wait for one")
	release()

	release = held(readersPlansV2.take(t.Context(), fmt.Sprintf("%d/%d", env.user.ID, reader.ID)))
	assert.Equal(t, http.StatusTooManyRequests, plan(reader), "one at a time")
	assert.Equal(t, http.StatusOK, plan(other))
	release()
	assert.Equal(t, http.StatusOK, plan(reader))

	release = held(acquireConfigBuild(t.Context(), readersBuildsV2, time.Minute))
	defer release()
	assert.Equal(t, http.StatusTooManyRequests, plan(reader))
	status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/restart", p.ID), userAuth(t, env.user), RestartRequest{FailedOnly: true})
	assert.Equal(t, http.StatusCreated, status, string(body))
}

// Who may push, but is not known to while the forge is away, is told to ask again, as by
// the restart, not that they may not.
func TestPlanWhileTheForgeIsAway(t *testing.T) {
	env := newRunEnv(t)
	bot := env.createBot(t, BotTokenRequest{Name: "reader", Scopes: []model.BotScope{model.BotScopeRead}})
	p := env.pipelineThatFailed(t)
	plan := func(by http.Header) (int, string) {
		status, body := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/restart-plan", p.ID), by, nil)
		return status, string(body)
	}
	require.NoError(t, env.store.PermPrune(env.user.ID, nil, 1<<40))
	require.NoError(t, env.store.UpdateUserCols(&model.User{ID: env.user.ID}, "perms_synced")) // told long ago
	require.NoError(t, env.store.PermUpsert(&model.Perm{
		UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Synced: time.Now().Add(-2 * perm.SyncInterval).Unix(),
	}))

	env.repoErr = errors.New("502")
	status, body := plan(userAuth(t, env.user))
	assert.Equal(t, http.StatusServiceUnavailable, status, body)
	assert.Contains(t, body, "its forge does not tell now whether you have it")
	status, body = plan(botAuth(bot.Token))
	assert.Equal(t, http.StatusOK, status, body)
}

// A restart by the API keeps how long it is to take.
func TestRestartV2KeepsItsEstimate(t *testing.T) {
	env := newRunEnv(t)
	previous := server.Config.Services.Durations
	server.Config.Services.Durations = summary.NewDurations(0)
	t.Cleanup(func() { server.Config.Services.Durations = previous })
	p := env.pipelineThatFailed(t)
	workflows, err := env.store.WorkflowGetTree(p)
	require.NoError(t, err)
	for _, w := range workflows {
		if w.State != model.StatusFailure {
			w.State = model.StatusSuccess
			require.NoError(t, env.store.WorkflowUpdate(w))
		}
		for _, step := range w.Children {
			step.State, step.Started, step.Finished = model.StatusSuccess, 100, 190
			require.NoError(t, env.store.StepUpdate(step))
		}
	}
	status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/restart", p.ID), userAuth(t, env.user), RestartRequest{FailedOnly: true})
	require.Equal(t, http.StatusCreated, status, string(body))
	var made view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &made))
	stored, err := env.store.GetPipeline(made.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 90, stored.EstimateS)
}

// Who waits gets the turn once it is free, one at a time.
func TestTurns(t *testing.T) {
	var of turns
	var at, most atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			release, err := of.take(t.Context(), "a")
			if !assert.NoError(t, err) {
				return
			}
			if n := at.Add(1); n > most.Load() {
				most.Store(n)
			}
			runtime.Gosched()
			at.Add(-1)
			release()
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, most.Load())
	assert.Empty(t, of.ends)
}

// A restart takes as long as its workflows, one after the other if they wait for each
// other, and no less than what still runs of the pipeline before.
func TestEstimatedPlan(t *testing.T) {
	env := newEventsV2Env(t)
	views := &view.Service{Durations: summary.NewDurations(0)}
	passed := &model.Pipeline{RepoID: env.mine.ID, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess, Started: 100, Finished: 1100}
	require.NoError(t, env.store.CreatePipeline(passed))
	from := &model.Pipeline{ID: 2, Number: 5, RepoID: env.mine.ID, Event: model.EventPush, Branch: "main", Status: model.StatusRunning, Started: time.Now().Unix() - 100}
	build := compiler.StepRef{Kind: compiler.StepKindStep, Name: "build"}
	test := compiler.StepRef{Kind: compiler.StepKindStep, Name: "test"}
	workflow := func(name string, takes, whole int64, dependsOn ...string) *pipeline.PlannedWorkflow {
		ran := func(ref compiler.StepRef, action continuation.Action, seconds int64) continuation.Decision {
			return continuation.Decision{StepRef: ref, Action: action, Ran: &ran.Run{State: model.StatusSuccess, Started: 10, Finished: 10 + seconds}}
		}
		return &pipeline.PlannedWorkflow{
			Workflow: &continuation.Workflow{Steps: []continuation.Decision{ran(build, continuation.Credit, whole-takes), ran(test, continuation.Run, takes)}},
			Name:     name, DependsOn: dependsOn, Refs: []string{"a", "b"}, Daemons: make([]bool, 2),
			Stages: map[compiler.StepRef]int{test: 0}, WholeStages: map[compiler.StepRef]int{build: 0, test: 1},
		}
	}
	told := func(reused ...*model.ReusedWorkflow) *view.RestartPlan {
		t.Helper()
		plan := &pipeline.RestartPlan{
			Asked: from, From: from, Reused: reused,
			Workflows: []*pipeline.PlannedWorkflow{workflow("pkg", 20, 2000), workflow("test", 30, 40, "pkg"), workflow("lint", 45, 45)},
		}
		v, err := estimatedPlan(views, view.NewAccess(env.store, view.Principal{User: env.user}), env.mine, plan)
		require.NoError(t, err)
		return v
	}
	of := func(v *view.RestartPlan) []int64 {
		t.Helper()
		require.NotNil(t, v.EstimateS)
		require.NotNil(t, v.WholeS)
		return []int64{*v.EstimateS, *v.WholeS}
	}
	assert.Equal(t, []int64{50, 2040}, of(told()))
	assert.Equal(t, []int64{50, 2040}, of(told(&model.ReusedWorkflow{PipelineNumber: 5, State: model.StatusSuccess})))

	running := of(told(&model.ReusedWorkflow{PipelineNumber: 5, State: model.StatusRunning}))
	assert.InDelta(t, 900, running[0], 5, "what still runs is the longest")
	assert.EqualValues(t, 2040, running[1])

	unknown := told(&model.ReusedWorkflow{PipelineNumber: 4, State: model.StatusRunning})
	assert.Nil(t, unknown.EstimateS)
	assert.Nil(t, unknown.WholeS)
}
