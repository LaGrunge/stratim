// Copyright 2026 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package queue

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func newSQLiteStore(t *testing.T) store.Store {
	t.Helper()

	s, err := datastore.NewEngine(&store.Opts{
		Driver: "sqlite3",
		Config: ":memory:",
		// in-memory sqlite loses its schema when the pool drops the connection
		XORM: store.XORM{MaxOpenConns: 1, MaxIdleConns: 1},
	})
	require.NoError(t, err)
	require.NoError(t, s.Migrate(t.Context(), true))
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// A dependency can finish while its dependent task is still queued. The
// queue tracks that outcome only in memory, so a reload (server restart or
// HA leader change) must restore it, otherwise Task.ShouldRun() sees an empty
// DepStatus and vacuously lets the dependent run (#7154).
func TestWithTaskStoreRestoresDepStatusAfterReload(t *testing.T) {
	failed := func(ctx context.Context, q Queue, id string) error {
		return q.Error(ctx, id, errors.New("workflow finished with error"))
	}
	done := func(state model.StatusValue) func(context.Context, Queue, string) error {
		return func(ctx context.Context, q Queue, id string) error {
			return q.Done(ctx, id, state)
		}
	}

	tests := []struct {
		name     string
		depState model.StatusValue
		finish   func(context.Context, Queue, string) error
		runOn    []string
		wantRun  bool
	}{
		{
			name:     "failed dependency blocks success gate",
			depState: model.StatusFailure,
			finish:   failed,
			runOn:    []string{string(model.StatusSuccess)},
			wantRun:  false,
		},
		{
			name:     "succeeded dependency lets success gate run",
			depState: model.StatusSuccess,
			finish:   done(model.StatusSuccess),
			runOn:    []string{string(model.StatusSuccess)},
			wantRun:  true,
		},
		{
			name:     "succeeded dependency blocks failure-only gate",
			depState: model.StatusSuccess,
			finish:   done(model.StatusSuccess),
			runOn:    []string{string(model.StatusFailure)},
			wantRun:  false,
		},
		{
			name:     "skipped dependency blocks success gate",
			depState: model.StatusSkipped,
			finish:   done(model.StatusSkipped),
			runOn:    []string{string(model.StatusSuccess)},
			wantRun:  false,
		},
		{
			name:     "killed dependency blocks success gate",
			depState: model.StatusKilled,
			finish:   done(model.StatusKilled),
			runOn:    []string{string(model.StatusSuccess)},
			wantRun:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSQLiteStore(t)
			dep, gate := createDepAndGate(t, s, tt.runOn)

			// first server: the dependency runs and finishes, the gate stays queued
			ctx1, cancel1 := context.WithCancelCause(t.Context())
			q1 := WithTaskStore(ctx1, NewMemoryQueue(ctx1), s)
			require.NoError(t, q1.PushAtOnce(ctx1, []*model.Task{dep, gate}))
			polled, err := q1.Poll(ctx1, 1, false, filterFnTrue)
			require.NoError(t, err)
			require.Equal(t, dep.ID, polled.ID)
			setWorkflowState(t, s, dep.ID, tt.depState)
			require.NoError(t, tt.finish(ctx1, q1, dep.ID))
			cancel1(nil)

			// second server: reload the still queued gate from the store
			ctx2, cancel2 := context.WithCancelCause(t.Context())
			defer cancel2(nil)
			q2 := WithTaskStore(ctx2, NewMemoryQueue(ctx2), s)

			reloaded := queuedTask(t, q2.Info(ctx2), gate.ID)
			assert.Equal(t, tt.depState, reloaded.DepStatus[dep.ID])
			assert.Equal(t, tt.wantRun, reloaded.ShouldRun())
		})
	}
}

// A dependency that has not finished yet is left to the live queue, which
// sets its status once the agent reports back.
func TestWithTaskStoreKeepsUnfinishedDepStatusEmpty(t *testing.T) {
	s := newSQLiteStore(t)
	dep, gate := createDepAndGate(t, s, []string{string(model.StatusSuccess)})
	require.NoError(t, s.TaskInsert(gate))
	setWorkflowState(t, s, dep.ID, model.StatusRunning)

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	q := WithTaskStore(ctx, NewMemoryQueue(ctx), s)

	reloaded := queuedTask(t, q.Info(ctx), gate.ID)
	assert.NotContains(t, reloaded.DepStatus, dep.ID)
}

// A dependency that cannot be loaded must not stop the other dependencies of
// the task from being restored.
func TestRestoreDepStatusSkipsUnloadableDependency(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	s.EXPECT().WorkflowLoad(int64(1)).Return(nil, errors.New("db down")).Once()
	s.EXPECT().WorkflowLoad(int64(2)).Return(&model.Workflow{State: model.StatusFailure}, nil).Once()

	task := &model.Task{ID: "3", Dependencies: []string{"invalid", "1", "2"}}
	restoreDepStatus(s, task)

	assert.Equal(t, map[string]model.StatusValue{"2": model.StatusFailure}, task.DepStatus)
}

// A task restored whose dependency never reached the queue is not given out until
// the queue is told what became of that, and by that it runs or not.
func TestWithTaskStoreHoldsForMissingDependency(t *testing.T) {
	for _, end := range []model.StatusValue{model.StatusKilled, model.StatusSuccess} {
		t.Run(string(end), func(t *testing.T) {
			s := newSQLiteStore(t)
			dep, gate := createDepAndGate(t, s, nil)
			require.NoError(t, s.TaskInsert(gate))
			ctx, q, _ := startServerQueue(t, s, 0)
			require.Nil(t, pollOne(ctx, q, 1, 5*processTimeInterval), "its dependency did not run")

			if end == model.StatusKilled {
				_, err := q.CancelAtOnce(ctx, []string{dep.ID}, false)
				require.ErrorIs(t, err, ErrNotFound)
			} else {
				require.ErrorIs(t, q.Done(ctx, dep.ID, end), ErrNotFound)
			}
			got := pollOne(ctx, q, 1, 5*time.Second)
			require.NotNil(t, got)
			assert.Equal(t, gate.ID, got.ID)
			assert.Equal(t, end == model.StatusSuccess, got.ShouldRun())
		})
	}
}

// A dependency that could not be read when the system started is read again: what
// waits for it does not do so for ever.
func TestWithTaskStoreReadsDependencyAgain(t *testing.T) {
	for name, tt := range map[string]struct {
		workflow *model.Workflow
		err      error
		runs     bool
	}{
		"passed":  {&model.Workflow{ID: 1, State: model.StatusSuccess}, nil, true},
		"failed":  {&model.Workflow{ID: 1, State: model.StatusFailure}, nil, false},
		"deleted": {nil, types.ErrRecordNotExist, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancelCause(t.Context())
				gate := &model.Task{ID: "2", Dependencies: []string{"1"}, DepStatus: make(map[string]model.StatusValue)}
				s := store_mocks.NewMockStore(t)
				s.EXPECT().TaskList().Return([]*model.Task{gate}, nil)
				s.EXPECT().TaskSetQueued("2", mock.Anything).Return(nil)
				s.EXPECT().WorkflowsRunning(mock.Anything, mock.Anything).Return(nil, nil)
				s.EXPECT().ServerConfigGet(mock.Anything).Return("", types.ErrRecordNotExist)
				// at the start, and the first time after
				s.EXPECT().WorkflowLoad(int64(1)).Return(nil, errors.New("db down")).Times(2)
				s.EXPECT().WorkflowLoad(int64(1)).Return(&model.Workflow{ID: 1, State: model.StatusRunning}, nil).Once()
				s.EXPECT().WorkflowLoad(int64(1)).Return(tt.workflow, tt.err).Once()
				q, ok := WithTaskStore(ctx, NewMemoryQueue(ctx), s).(*persistentQueue)
				require.True(t, ok)

				time.Sleep(2*orphansCheckInterval + time.Second)
				assert.Equal(t, 1, q.Info(ctx).Stats.WaitingOnDeps)
				time.Sleep(orphansCheckInterval)
				info := q.Info(ctx)
				require.Len(t, info.Pending, 1)
				assert.Equal(t, tt.runs, info.Pending[0].ShouldRun())
				time.Sleep(2 * orphansCheckInterval) // not read any more

				cancel(nil)
				q.WaitBackground()
			})
		})
	}
}

// Dependencies that cannot be read at all do not keep the others from being.
func TestWithTaskStoreReadsOtherDependencies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		gate := func(id, dependency string) *model.Task {
			return &model.Task{ID: id, Dependencies: []string{dependency}, DepStatus: make(map[string]model.StatusValue)}
		}
		tasks := []*model.Task{gate("100", "1")}
		s := store_mocks.NewMockStore(t)
		s.EXPECT().WorkflowLoad(int64(1)).Return(nil, errors.New("db down")).Once()
		s.EXPECT().WorkflowLoad(int64(1)).Return(&model.Workflow{ID: 1, State: model.StatusSuccess}, nil).Once()
		const broken = 20 // they are read in any order
		for i := range broken {
			id := int64(2 + i)
			tasks = append(tasks, gate(fmt.Sprint(100+id), fmt.Sprint(id)))
			s.EXPECT().WorkflowLoad(id).Return(nil, errors.New("broken row"))
		}
		s.EXPECT().TaskList().Return(tasks, nil)
		s.EXPECT().TaskSetQueued(mock.Anything, mock.Anything).Return(nil)
		s.EXPECT().WorkflowsRunning(mock.Anything, mock.Anything).Return(nil, nil)
		s.EXPECT().ServerConfigGet(mock.Anything).Return("", types.ErrRecordNotExist)
		q, ok := WithTaskStore(ctx, NewMemoryQueue(ctx), s).(*persistentQueue)
		require.True(t, ok)
		time.Sleep(time.Second)
		assert.Equal(t, broken+1, q.Info(ctx).Stats.WaitingOnDeps)
		time.Sleep(orphansCheckInterval)
		assert.Equal(t, broken, q.Info(ctx).Stats.WaitingOnDeps)
		cancel(nil)
		q.WaitBackground()
	})
}

// One whose dependency was deleted, or whose dependency runs though no task of it
// was stored, does not wait for ever.
func TestWithTaskStoreMissingDependencyEnds(t *testing.T) {
	s := newSQLiteStore(t)
	_, gate := createDepAndGate(t, s, nil)
	gate.Dependencies = []string{"1000"}
	require.NoError(t, s.TaskInsert(gate))
	ctx, q, stop := startServerQueue(t, s, 0)
	got := pollOne(ctx, q, 1, 5*time.Second)
	require.NotNil(t, got)
	assert.False(t, got.ShouldRun())
	stop()

	s = newSQLiteStore(t)
	dep, gate := createDepAndGate(t, s, nil)
	require.NoError(t, s.TaskInsert(gate))
	setWorkflowRunningOn(t, s, dep.ID, 7)
	ctx, q, _ = startServerQueue(t, s, 0)
	require.Nil(t, pollOne(ctx, q, 1, 5*processTimeInterval))
	setWorkflowState(t, s, dep.ID, model.StatusSuccess)
	require.NoError(t, q.Done(ctx, dep.ID, model.StatusSuccess))
	got = pollOne(ctx, q, 1, 5*time.Second)
	require.NotNil(t, got)
	assert.True(t, got.ShouldRun())
}

// The tasks of a pipeline are stored all or none: a server that stops meanwhile
// leaves none without those it depends on.
func TestPushStoresAllOrNone(t *testing.T) {
	s := newSQLiteStore(t)
	dep, gate := createDepAndGate(t, s, nil)
	require.NoError(t, s.TaskInsert(&model.Task{ID: "taken"}))
	ctx, q, _ := startServerQueue(t, s, 0)
	require.Error(t, q.PushAtOnce(ctx, []*model.Task{gate, {ID: "taken"}, dep}))
	tasks, err := s.TaskList()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "taken", tasks[0].ID)
}

// createDepAndGate stores a pending dependency workflow and a pending gate
// workflow depending on it, and returns their queue tasks.
func createDepAndGate(t *testing.T, s store.Store, gateRunOn []string) (dep, gate *model.Task) {
	t.Helper()

	workflows := []*model.Workflow{
		{PipelineID: 1, PID: 1, Name: "dep", State: model.StatusPending},
		{PipelineID: 1, PID: 2, Name: "gate", State: model.StatusPending},
	}
	require.NoError(t, s.WorkflowsCreate(workflows))

	dep = &model.Task{
		ID:        fmt.Sprint(workflows[0].ID),
		RunOn:     []string{string(model.StatusSuccess)},
		DepStatus: make(map[string]model.StatusValue),
	}
	gate = &model.Task{
		ID:           fmt.Sprint(workflows[1].ID),
		Dependencies: []string{dep.ID},
		RunOn:        gateRunOn,
		DepStatus:    make(map[string]model.StatusValue),
	}
	return dep, gate
}

func setWorkflowState(t *testing.T, s store.Store, id string, state model.StatusValue) {
	t.Helper()

	var workflowID int64
	_, err := fmt.Sscan(id, &workflowID)
	require.NoError(t, err)
	workflow, err := s.WorkflowLoad(workflowID)
	require.NoError(t, err)
	workflow.State = state
	require.NoError(t, s.WorkflowUpdate(workflow))
}

func queuedTask(t *testing.T, info InfoT, id string) *model.Task {
	t.Helper()

	for _, task := range append(info.Pending, info.WaitingOnDeps...) {
		if task.ID == id {
			return task
		}
	}
	require.FailNowf(t, "task not queued", "task %s not in %s", id, info.String())
	return nil
}
