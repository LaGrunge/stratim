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

package agent

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	rpc_mocks "go.woodpecker-ci.org/woodpecker/v3/rpc/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

func attemptWorkflow(attempt int) *rpc.Workflow {
	return &rpc.Workflow{ID: "7", Attempt: attempt, Config: &backend_types.Config{
		Volume: "wp_x_default", Network: "wp_x_default",
		Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{{
			UUID: "a", Environment: make(map[string]string),
			Volumes:  []string{"wp_x_default:/woodpecker", "/var/run/docker.sock:/var/run/docker.sock", "wp_x_default_cache:/cache"},
			Networks: []backend_types.Conn{{Name: "wp_x_default", Aliases: []string{"a"}}, {Name: "host-net"}},
		}, {UUID: "b"}}}},
	}}
}

// From the second attempt on, all that a workflow makes on the machine has
// names of its own; the server is told of the steps by the names it knows.
func TestAttemptRunNames(t *testing.T) {
	first := attemptWorkflow(1)
	run := newAttemptRun(first)
	step := first.Config.Stages[0].Steps[0]
	assert.Equal(t, "1", step.Environment[envAttempt])
	step.Environment = make(map[string]string)
	assert.Equal(t, attemptWorkflow(1), first, "the names of the first attempt are as they were")
	assert.Equal(t, "7", run.id)
	assert.Equal(t, "a", run.stepUUID(step))

	second := attemptWorkflow(2)
	run = newAttemptRun(second)
	step = second.Config.Stages[0].Steps[0]
	assert.Equal(t, "7-2", run.id)
	assert.Equal(t, "2", step.Environment[envAttempt])
	assert.Equal(t, "wp_x_default-2", second.Config.Volume)
	assert.Equal(t, "wp_x_default-2", second.Config.Network)
	assert.Equal(t, []string{"wp_x_default-2:/woodpecker", "/var/run/docker.sock:/var/run/docker.sock", "wp_x_default_cache:/cache"}, step.Volumes)
	assert.Equal(t, "wp_x_default-2", step.Networks[0].Name)
	assert.Equal(t, "host-net", step.Networks[1].Name)
	assert.Equal(t, "a-2", step.UUID)
	assert.Equal(t, "a", run.stepUUID(step))
	assert.Equal(t, "b", run.stepUUID(second.Config.Stages[0].Steps[1]))
}

// attemptPeer is a server that answers each call well, as long as over is not
// set, and refuses it then; Wait answers only as waits says.
func attemptPeer(t *testing.T, workflow *rpc.Workflow, over *atomic.Bool, waits bool) *rpc_mocks.MockPeer {
	t.Helper()
	answer := func() error {
		if over.Load() {
			return fmt.Errorf("refused: %w", rpc.ErrAttemptOver)
		}
		return nil
	}
	peer := rpc_mocks.NewMockPeer(t)
	peer.EXPECT().Next(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, f rpc.Filter) (*rpc.Workflow, error) {
		assert.True(t, f.Attempts, "it tells that it names attempts")
		return workflow, nil
	})
	peer.EXPECT().Init(mock.Anything, "1", 2, mock.Anything).RunAndReturn(func(context.Context, string, int, rpc.WorkflowState) error { return answer() })
	peer.EXPECT().Extend(mock.Anything, "1", 2).RunAndReturn(func(context.Context, string, int) error { return answer() }).Maybe()
	peer.EXPECT().Update(mock.Anything, "1", 2, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, state rpc.StepState) error {
		assert.Contains(t, []string{"step-uuid", "logs-uuid"}, state.StepUUID, "as the server knows it")
		return answer()
	}).Maybe()
	peer.EXPECT().EnqueueLog(mock.Anything).Run(func(e *rpc.LogEntry) {
		assert.Equal(t, 2, e.Attempt)
		assert.Equal(t, "step-uuid", e.StepUUID)
	}).Maybe()
	peer.EXPECT().Wait(mock.Anything, "1", 2).RunAndReturn(func(ctx context.Context, _ string, _ int) (bool, error) {
		for ctx.Err() == nil {
			if waits && over.Load() {
				return false, answer()
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false, ctx.Err()
	})
	return peer
}

// An agent told that its attempt is over, by whatever call, stops at once:
// its finalizers, the next attempt's to run, do not, and it reports no end.
func TestRunStopsWhenAttemptIsOver(t *testing.T) {
	saved := constant.TaskTimeout
	constant.TaskTimeout = 150 * time.Millisecond
	t.Cleanup(func() { constant.TaskTimeout = saved })
	for name, waits := range map[string]bool{"told by Wait": true, "told by Extend": false} {
		t.Run(name, func(t *testing.T) {
			workflow := withFinalizer(sleepingWorkflow(0, 0), "30s")
			workflow.Attempt = 2
			var over atomic.Bool
			peer := attemptPeer(t, workflow, &over, waits)
			time.AfterFunc(200*time.Millisecond, func() { over.Store(true) })
			state := &State{Metadata: make(map[string]Info)}
			runner := NewRunner(peer, rpc.Filter{}, "test-agent", 1, state, dummy.New())
			start := time.Now()
			require.NoError(t, runner.Run(t.Context()))
			assert.Less(t, time.Since(start), 5*time.Second, "neither the step's 30s nor the finalizer's")
			peer.AssertNotCalled(t, "Done", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
			assert.Empty(t, state.Metadata)
		})
	}
}

// The lease is extended until the server took the workflow's end: one that is
// away for longer than a lease does not have it run again.
func TestRunExtendsUntilDoneIsTaken(t *testing.T) {
	saved := constant.TaskTimeout
	constant.TaskTimeout = 90 * time.Millisecond
	t.Cleanup(func() { constant.TaskTimeout = saved })
	workflow := sleepingWorkflow(0, 0)
	workflow.Attempt = 2
	workflow.Config.Stages[0].Steps[0].Environment[dummy.EnvKeyStepSleep] = "10ms"
	var over, ending atomic.Bool
	var extended atomic.Int32
	peer := attemptPeer(t, workflow, &over, true)
	peer.ExpectedCalls = deleteCalls(peer.ExpectedCalls, "Extend")
	peer.EXPECT().Extend(mock.Anything, "1", 2).RunAndReturn(func(context.Context, string, int) error {
		if ending.Load() {
			extended.Add(1)
		}
		return errors.New("the server is away")
	})
	peer.EXPECT().Done(mock.Anything, "1", 2, mock.Anything).RunAndReturn(func(context.Context, string, int, rpc.WorkflowState) error {
		ending.Store(true)
		time.Sleep(400 * time.Millisecond)
		return nil
	}).Once()
	runner := NewRunner(peer, rpc.Filter{}, "test-agent", 1, &State{Metadata: make(map[string]Info)}, dummy.New())
	require.NoError(t, runner.Run(t.Context()))
	assert.GreaterOrEqual(t, extended.Load(), int32(3), "while its end is sent")
	after := extended.Load()
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, after, extended.Load(), "not after")
}

func deleteCalls(calls []*mock.Call, method string) []*mock.Call {
	kept := make([]*mock.Call, 0, len(calls))
	for _, call := range calls {
		if call.Method != method {
			kept = append(kept, call)
		}
	}
	return kept
}
