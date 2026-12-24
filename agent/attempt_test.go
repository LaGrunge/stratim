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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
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
	assert.Empty(t, newAttemptRun(attemptWorkflow(1)).before)
}

// A workflow that goes on in a volume kept of an earlier run does so in each of its
// attempts, and none of them removes it for another.
func TestAttemptRunKeepsTheVolume(t *testing.T) {
	first := attemptWorkflow(1)
	first.Config.VolumeKept = true
	newAttemptRun(first)
	assert.Equal(t, "wp_x_default", first.Config.Volume)

	third := attemptWorkflow(3)
	third.Config.VolumeKept, third.Config.Network = true, "wp_y_default"
	third.Config.Stages[0].Steps[0].Networks[0].Name = "wp_y_default"
	run := newAttemptRun(third)
	step := third.Config.Stages[0].Steps[0]
	assert.Equal(t, "wp_x_default", third.Config.Volume)
	assert.Equal(t, "wp_x_default:/woodpecker", step.Volumes[0])
	assert.Equal(t, "wp_y_default-3", third.Config.Network)
	assert.Equal(t, "wp_y_default-3", step.Networks[0].Name)
	assert.Equal(t, "a-3", step.UUID)

	backend := &destroyed{Backend: dummy.New()}
	run.cleanUp(t.Context(), zerolog.Nop(), backend)
	var removed []string
	for _, call := range backend.calls {
		if strings.HasPrefix(call, "destroy") {
			removed = append(removed, call)
		}
	}
	assert.ElementsMatch(t, []string{"destroy 7  wp_y_default a", "destroy 7-2  wp_y_default-2 a-2"}, removed, "their networks, and no volume")
}

// destroyed records the workflows a backend was told to remove, in order with
// the setup of its own.
type destroyed struct {
	backend_types.Backend
	mu    sync.Mutex
	calls []string
}

func (d *destroyed) add(call string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, call)
}

func (d *destroyed) SetupWorkflow(ctx context.Context, conf *backend_types.Config, id string) error {
	d.add("setup " + id)
	return d.Backend.SetupWorkflow(ctx, conf, id)
}

func (d *destroyed) DestroyStep(ctx context.Context, step *backend_types.Step, id string) error {
	d.add("step " + id + " " + step.UUID)
	return d.Backend.DestroyStep(ctx, step, id)
}

func (d *destroyed) DestroyWorkflow(ctx context.Context, conf *backend_types.Config, id string) error {
	d.add(fmt.Sprint("destroy ", id, " ", conf.Volume, " ", conf.Network, " ", conf.Stages[0].Steps[0].UUID))
	return d.Backend.DestroyWorkflow(ctx, conf, id)
}

// Before an attempt starts, what the ones before left on this machine is
// removed, by the names they gave it; that there is nothing stops nobody.
func TestRunRemovesEarlierAttempts(t *testing.T) {
	workflow := sleepingWorkflow(0, 0)
	workflow.Attempt = 3
	workflow.Config.Volume, workflow.Config.Network = "vol", "net"
	workflow.Config.Stages[0].Steps[0].Environment[dummy.EnvKeyStepSleep] = "1ms"
	peer := rpc_mocks.NewMockPeer(t)
	peer.EXPECT().Next(mock.Anything, mock.Anything).Return(workflow, nil)
	peer.EXPECT().Init(mock.Anything, "1", 3, mock.Anything).Return(nil)
	peer.EXPECT().Wait(mock.Anything, "1", 3).Return(false, nil).Maybe()
	peer.EXPECT().Update(mock.Anything, "1", 3, mock.Anything).Return(nil)
	peer.EXPECT().EnqueueLog(mock.Anything).Maybe()
	peer.EXPECT().Done(mock.Anything, "1", 3, mock.MatchedBy(func(s rpc.WorkflowState) bool { return s.Error == "" })).Return(nil).Once()
	backend := &destroyed{Backend: dummy.New()}
	runner := NewRunner(peer, rpc.Filter{}, "test-agent", 1, &State{Metadata: make(map[string]Info)}, backend)
	require.NoError(t, runner.Run(t.Context()))
	first := []string{"step 1 step-uuid", "destroy 1 vol net step-uuid"}
	second := []string{"step 1-2 step-uuid-2", "destroy 1-2 vol-2 net-2 step-uuid-2"}
	require.Len(t, backend.calls, 7)
	before := backend.calls[:4] // the two at the same time
	assert.Subset(t, before, first)
	assert.Subset(t, before, second)
	for _, calls := range [][]string{first, second} {
		assert.Less(t, slices.Index(before, calls[0]), slices.Index(before, calls[1]), "its steps first")
	}
	assert.Equal(t, []string{"setup 1-3", "step 1-3 step-uuid-3", "destroy 1-3 vol-3 net-3 step-uuid-3"}, backend.calls[4:])
}

// ctxBackend tells the contexts it destroys with.
type ctxBackend struct {
	backend_types.Backend
	onDestroy func(ctx context.Context)
}

func (c ctxBackend) DestroyStep(ctx context.Context, _ *backend_types.Step, _ string) error {
	c.onDestroy(ctx)
	return nil
}

func (c ctxBackend) DestroyWorkflow(ctx context.Context, _ *backend_types.Config, _ string) error {
	c.onDestroy(ctx)
	return nil
}

// A cancel while the leftovers are removed does not stop that, only its time
// does.
func TestCleanUpGoesOnAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	calls := 0
	workflow := attemptWorkflow(2)
	workflow.Config.Stages[0].Steps = workflow.Config.Stages[0].Steps[:1]
	newAttemptRun(workflow).cleanUp(ctx, zerolog.Nop(), ctxBackend{onDestroy: func(ctx context.Context) {
		calls++
		cancel(nil)
		assert.NoError(t, ctx.Err())
		end, ok := ctx.Deadline()
		assert.True(t, ok)
		assert.LessOrEqual(t, time.Until(end), cleanUpTimeout)
	}})
	assert.Equal(t, 2, calls)
}

// attemptPeer is a server that answers each call well, as long as over is not
// set, and refuses it then, if tells names the call: the others stay well, and
// Wait and WaitKilled do not answer. With WaitKilled, Wait tells at once that
// the workflow was canceled.
func attemptPeer(t *testing.T, workflow *rpc.Workflow, over *atomic.Bool, tells ...string) *rpc_mocks.MockPeer {
	t.Helper()
	answer := func(call string) error {
		if over.Load() && slices.Contains(tells, call) {
			return fmt.Errorf("refused: %w", rpc.ErrAttemptOver)
		}
		return nil
	}
	peer := rpc_mocks.NewMockPeer(t)
	peer.EXPECT().Next(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, f rpc.Filter) (*rpc.Workflow, error) {
		assert.True(t, f.Attempts, "it tells that it names attempts")
		return workflow, nil
	})
	peer.EXPECT().Init(mock.Anything, "1", 2, mock.Anything).RunAndReturn(func(context.Context, string, int, rpc.WorkflowState) error { return answer("Init") })
	peer.EXPECT().Extend(mock.Anything, "1", 2).RunAndReturn(func(context.Context, string, int) error { return answer("Extend") }).Maybe()
	peer.EXPECT().ExtendFinalizing(mock.Anything, "1", 2, mock.Anything).Return(nil).Maybe()
	peer.EXPECT().Update(mock.Anything, "1", 2, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, state rpc.StepState) error {
		assert.Contains(t, []string{"step-uuid", "logs-uuid"}, state.StepUUID, "as the server knows it")
		return answer("Update")
	}).Maybe()
	peer.EXPECT().EnqueueLog(mock.Anything).Run(func(e *rpc.LogEntry) {
		assert.Equal(t, 2, e.Attempt)
		assert.Contains(t, []string{"step-uuid", "logs-uuid"}, e.StepUUID)
	}).Maybe()
	wait := func(call string) func(context.Context, string, int) (bool, error) {
		return func(ctx context.Context, _ string, _ int) (bool, error) {
			for ctx.Err() == nil {
				if err := answer(call); err != nil {
					return false, err
				}
				time.Sleep(5 * time.Millisecond)
			}
			return false, ctx.Err()
		}
	}
	if slices.Contains(tells, "WaitKilled") {
		peer.EXPECT().Wait(mock.Anything, "1", 2).Return(true, nil)
		peer.EXPECT().WaitKilled(mock.Anything, "1", 2).RunAndReturn(wait("WaitKilled"))
	} else {
		peer.EXPECT().Wait(mock.Anything, "1", 2).RunAndReturn(wait("Wait"))
	}
	return peer
}

// An agent told that its attempt is over, by whatever call, stops at once:
// its finalizers, the next attempt's to run, do not, and it reports no end.
func TestRunStopsWhenAttemptIsOver(t *testing.T) {
	saved := constant.TaskTimeout
	constant.TaskTimeout = 150 * time.Millisecond
	t.Cleanup(func() { constant.TaskTimeout = saved })
	for _, call := range []string{"Wait", "Extend", "Update", "WaitKilled"} {
		t.Run("told by "+call, func(t *testing.T) {
			workflow := withFinalizer(sleepingWorkflow(0, 0), "30s")
			workflow.Attempt = 2
			if call == "Update" {
				// it reports its end, and none since its start
				workflow.Config.Stages[0].Steps[0].Environment[dummy.EnvKeyStepSleep] = "400ms"
			}
			var over atomic.Bool
			peer := attemptPeer(t, workflow, &over, call)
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
	peer := attemptPeer(t, workflow, &over)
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
	// one that was under way when the end was taken may still arrive
	time.Sleep(constant.TaskTimeout)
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
