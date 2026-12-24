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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// Configs are built in turns; one that waits too long is refused, to be asked again.
func TestAcquireConfigBuild(t *testing.T) {
	release, err := acquireConfigBuild(t.Context(), time.Minute)
	require.NoError(t, err)
	_, err = acquireConfigBuild(t.Context(), time.Millisecond)
	refused, ok := errors.AsType[*view.Error](err)
	require.True(t, ok, err)
	assert.Equal(t, view.Overloaded, refused.Kind)
	assert.Positive(t, refused.RetryAfter)
	release()
	release, err = acquireConfigBuild(t.Context(), time.Minute)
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
	assert.Equal(t, view.RestartPlanNext, told.Next)
	assert.Equal(t, [][]view.StepTiming{{
		{Stage: -1, WholeStage: 0, LastS: 30}, {Stage: -1, WholeStage: 1, LastS: -1}, {Stage: 0, WholeStage: 2, LastS: -1},
	}}, timings, "how long one took that failed says nothing")

	w.Mind = []continuation.Note{{Code: continuation.NoteAddInputs, Step: "test", Add: "inputs: []"}}
	told, _ = restartPlanView(plan)
	assert.Equal(t, view.RestartPlanNext+"; "+view.RestartPlanAdds, told.Next)
}
