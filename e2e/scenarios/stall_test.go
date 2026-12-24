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

//go:build test

package scenarios

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// TestStepStalled: a step that writes nothing for longer than its
// stall_after ends a wait for a stalled step with its step.stalled, and is
// told resumed once it writes again, and stalled again when it goes quiet
// after; a quiet step without stall_after is not
// told, the server watching no step by default here. Once the pipeline ended,
// a wait for a stalled step is answered at once, not met.
func TestStepStalled(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: quiet
    image: dummy
    commands: [echo quiet]
    stall_after: 1s
    environment:
      SLEEP: 6s
      TICK: 4s
  - name: unwatched
    image: dummy
    commands: [echo unwatched]
    depends_on: []
    environment:
      SLEEP: 3s
`)},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	stream := env.StreamEventsV2(t, fmt.Sprintf("repo=%d&min_severity=debug", env.Fixtures.Repo.ID), "")
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)

	resp := env.WaitV2(t, created.ID, "until=stalled&timeout_s=30")
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assertWire(t, string(body), &woodpecker.PipelineWaitResult{})
	var result view.WaitResult
	require.NoError(t, json.Unmarshal(body, &result))
	assert.True(t, result.Met)
	assert.Equal(t, events.ReasonStepStalled, result.Reason)
	assert.Equal(t, "stalled", result.Until)
	assert.Equal(t, "running", result.Pipeline.Status)
	require.NotNil(t, result.Event)
	stalled := *result.Event
	assert.Equal(t, events.StepStalled, stalled.Type)
	assert.Equal(t, "quiet", stalled.Step)
	assert.Equal(t, events.Warning, stalled.Severity)
	require.NotNil(t, stalled.SilentS)
	assert.GreaterOrEqual(t, *stalled.SilentS, int64(1))
	assert.True(t, env.Stalls.Stalled(created.ID))

	// the stream has it, then the step resumes with its tick
	got, frames := stream.Until(t, time.Minute, setup.PipelineFinishedEvent(created.ID))
	var told []events.Type
	for i, e := range got {
		switch e.Type {
		case events.StepStalled, events.StepResumed:
			assert.Equal(t, "quiet", e.Step, "only the step with stall_after is watched")
			told = append(told, e.Type)
			assertWire(t, frames[i].Data, &woodpecker.PipelineEvent{})
			if e.Type == events.StepResumed {
				require.NotNil(t, e.SilentS)
				// how long depends on when the first output came, late on a busy
				// machine; it was silent at least as long as when it was told so
				assert.GreaterOrEqual(t, *e.SilentS, *stalled.SilentS)
				assert.Equal(t, events.Notice, e.Severity)
			}
		}
	}
	// silent again from the tick to its end, it may stall once more
	require.GreaterOrEqual(t, len(told), 2)
	assert.Equal(t, []events.Type{events.StepStalled, events.StepResumed}, told[:2])
	assert.False(t, env.Stalls.Stalled(created.ID))
	assert.Zero(t, env.Stalls.Watching(), "the pipeline ended: nothing is watched")

	// the pipeline ended: the condition can no longer be met
	again, err := env.WaitV2Client(t).PipelineWait(created.ID, woodpecker.PipelineWaitOptions{Until: woodpecker.PipelineWaitStalled})
	require.NoError(t, err)
	assert.False(t, again.Met)
	assert.Equal(t, woodpecker.PipelineWaitReasonPipelineFinished, again.Reason)
}
