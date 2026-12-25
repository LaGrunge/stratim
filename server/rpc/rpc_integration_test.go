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

package rpc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/metric"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	queue_mocks "go.woodpecker-ci.org/woodpecker/v3/server/queue/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/chunked"
	log_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/log/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
)

// newTestRPC creates an RPC instance with common test infrastructure.
func newTestRPC(t *testing.T, mockStore *store_mocks.MockStore, q queue.Queue) RPC {
	t.Helper()

	sched := scheduler.NewScheduler(t.Context(), mockStore, q, memory.New())
	logs := logging.New()
	return RPC{
		store:     mockStore,
		scheduler: sched,
		logger:    logs,
		end:       testWorkflowEnd(mockStore, sched, logs),
	}
}

// testWorkflowEnd is the server's end of workflows, without metrics.
func testWorkflowEnd(store store.Store, sched scheduler.Scheduler, logs logging.Log) pipeline.WorkflowEnd {
	return pipeline.WorkflowEnd{
		Store:     store,
		Publisher: sched,
		Logs:      logs,
		Statuses:  server.Config.Services.Statuses,
	}
}

// defaultAgent returns a system agent (OrgID=-1) that can access any repo.
func defaultAgent() *model.Agent {
	return &model.Agent{
		ID:    1,
		Name:  "test-agent",
		OrgID: model.IDNotSet,
	}
}

// orgAgent999 returns an agent scoped to a specific org.
func orgAgent999() *model.Agent {
	return &model.Agent{
		ID:    2,
		Name:  "org-agent",
		OrgID: 999,
	}
}

func defaultRepo() *model.Repo {
	return &model.Repo{
		ID:       10,
		OrgID:    100,
		FullName: "test-org/test-repo",
	}
}

func defaultPipeline(status model.StatusValue) *model.Pipeline {
	return &model.Pipeline{
		ID:     20,
		RepoID: 10,
		Status: status,
		Branch: "main",
	}
}

func defaultWorkflow(state model.StatusValue) *model.Workflow {
	return &model.Workflow{
		ID:         30,
		PipelineID: 20,
		AgentID:    1,
		State:      state,
		Name:       "test-workflow",
	}
}

func defaultStep(state model.StatusValue) *model.Step {
	return &model.Step{
		ID:         40,
		UUID:       "step-uuid-123",
		PipelineID: 20,
		State:      state,
	}
}

func TestRPCUpdate(t *testing.T) {
	t.Run("happy path", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		repo := defaultRepo()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusRunning)
		step := defaultStep(model.StatusRunning)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(repo, nil)
		// pipeline.UpdateStepStatus calls StepUpdate
		mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil)
		mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{
			StepUUID: "step-uuid-123",
			Started:  100,
			Exited:   false,
		})
		assert.NoError(t, err)
	})

	t.Run("the steps of the workflow cannot be listed", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		workflow := defaultWorkflow(model.StatusRunning)
		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(defaultStep(model.StatusRunning), nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil)
		broken := errors.New("store away")
		mockStore.On("StepListFromWorkflowFind", workflow).Return(nil, broken)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		// the step's state is written; the error is told, as a tree that
		// could not be read was, and the agent reports it again
		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123", Started: 100})
		assert.ErrorIs(t, err, broken)
		mockStore.AssertCalled(t, "StepReport", mock.Anything, mock.Anything)
	})

	t.Run("finalizer reports after the pipeline was canceled", func(t *testing.T) {
		// Cancel kills the pipeline at once but leaves a running workflow and
		// its pending steps to the agent, whose finalizers run after it.
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		pipeline := defaultPipeline(model.StatusKilled)
		workflow := defaultWorkflow(model.StatusRunning)
		step := defaultStep(model.StatusPending)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil)
		mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)
		mockLogStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		require.NoError(t, rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123", Started: 100}))
		assert.Equal(t, model.StatusRunning, step.State)
		require.NoError(t, allowAppendingLogs(pipeline, step), "a running finalizer may log")
		require.NoError(t, rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123", Started: 100, Finished: 110, Exited: true}))
		assert.Equal(t, model.StatusSuccess, step.State)
	})

	t.Run("a step that ends has its tests read, queued before its end is written", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusRunning)
		step := defaultStep(model.StatusRunning)
		queue := &recordedJobs{}

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepReport", mock.Anything, mock.Anything).Run(func(mock.Arguments) {
			queue.atWrite = append(queue.atWrite, len(queue.keys))
		}).Return(true, nil)
		mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)
		mockLogStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		rpcInst.stepJobs = queue
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		require.NoError(t, rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123", Started: 100}))
		assert.Empty(t, queue.keys, "not while it runs")
		require.NoError(t, rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123", Started: 100, Finished: 110, Exited: true}))
		assert.Equal(t, []string{fmt.Sprintf("ended %d", step.ID)}, queue.keys)
		assert.Equal(t, []int{0, 1}, queue.atWrite, "queued before the end was written")
	})

	// Every end CalcStepStatus writes queues the jobs, but a skip: the step
	// ran nothing. The store away while queueing: the agent reports again.
	for _, c := range []struct {
		name   string
		state  rpc.StepState
		queued bool
		err    error
	}{
		{name: "canceled", state: rpc.StepState{Started: 100, Canceled: true, TimedOut: true}, queued: true},
		{name: "a setup error", state: rpc.StepState{Started: 100, Error: "no such image"}, queued: true},
		{name: "skipped", state: rpc.StepState{Skipped: true}},
		{name: "the store away", state: rpc.StepState{Started: 100, Exited: true}, err: mysql.ErrInvalidConn},
		{name: "another error", state: rpc.StepState{Started: 100, Exited: true}, queued: true, err: errors.New("bad payload")},
	} {
		t.Run("the jobs of a step's end: "+c.name, func(t *testing.T) {
			mockStore := store_mocks.NewMockStore(t)
			mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			mockLogStore := log_mocks.NewMockService(t)
			origLogStore := server.Config.Services.LogStore
			server.Config.Services.LogStore = mockLogStore
			t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

			pipeline := defaultPipeline(model.StatusRunning)
			workflow := defaultWorkflow(model.StatusRunning)
			step := defaultStep(model.StatusPending)
			if !c.state.Skipped {
				step.State = model.StatusRunning
			}
			queue := &recordedJobs{err: c.err}

			mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
			mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
			mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
			mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
			mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
			mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil).Maybe()
			mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil).Maybe()
			mockLogStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil).Maybe()

			rpcInst := newTestRPC(t, mockStore, nil)
			rpcInst.stepJobs = queue
			ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

			c.state.StepUUID = "step-uuid-123"
			err := rpcInst.Update(ctx, "30", 0, c.state)
			if c.queued || c.err == nil {
				require.NoError(t, err)
			}
			if c.err != nil && !c.queued {
				require.Error(t, err)
				assert.True(t, transient.Is(err), "the agent tries again: %v", err)
				mockStore.AssertNotCalled(t, "StepReport", mock.Anything, mock.Anything)
				return
			}
			if c.queued {
				assert.Len(t, queue.tried, 1)
			} else {
				assert.Empty(t, queue.tried)
			}
			assert.True(t, step.State.IsDone(), step.State)
		})
	}

	t.Run("allow terminal step update when workflow already finished", func(t *testing.T) {
		// When the workflow is already finished, a step update that moves the
		// step to a terminal state (e.g. reporting exit code) should be allowed.
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusSuccess) // finished
		step := defaultStep(model.StatusRunning)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil)
		mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)
		mockLogStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		// Step reports exit → it will transition to success/failure (terminal)
		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{
			StepUUID: "step-uuid-123",
			Exited:   true,
			ExitCode: 0,
		})
		assert.NoError(t, err)
	})

	t.Run("reject non-terminal step update when workflow already finished", func(t *testing.T) {
		// When the workflow is already finished, a step update that would keep
		// the step in a non-terminal state (e.g. just started, no exit) is rejected.
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusSuccess) // finished
		step := defaultStep(model.StatusRunning)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		// Step reports started but not exited → still running (non-terminal)
		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123"})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowReRunStateChange)
	})

	t.Run("reject step update when workflow blocked", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusBlocked)
		workflow := defaultWorkflow(model.StatusBlocked)
		step := defaultStep(model.StatusRunning)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123"})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowReRunStateChange)
	})

	t.Run("reject step belongs to different pipeline", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusRunning)
		step := &model.Step{
			ID:         40,
			UUID:       "step-uuid-123",
			PipelineID: 999, // different pipeline!
			State:      model.StatusRunning,
		}

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not belong to current pipeline")
	})

	t.Run("reject agent from wrong org", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := orgAgent999()
		repo := defaultRepo() // org 100
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusRunning)
		step := defaultStep(model.StatusRunning)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("AgentFind", int64(2)).Return(agent, nil)
		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(repo, nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(2))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed to interact")
	})

	t.Run("reject invalid workflow ID", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockStore.On("StepByUUID", "step-uuid-123").Return(defaultStep(model.StatusRunning), nil)
		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "not-a-number", 0, rpc.StepState{StepUUID: "step-uuid-123"})
		assert.Error(t, err)
	})

	t.Run("reject nonexistent workflow", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockStore.On("StepByUUID", "step-uuid-123").Return(defaultStep(model.StatusRunning), nil)
		mockStore.On("WorkflowLoad", int64(999)).Return(nil, errors.New("not found"))

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "999", 0, rpc.StepState{StepUUID: "step-uuid-123"})
		assert.Error(t, err)
	})

	t.Run("reject nonexistent step UUID", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockStore.On("StepByUUID", "nonexistent").Return(nil, errors.New("not found"))

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "nonexistent"})
		assert.Error(t, err)
	})

	t.Run("reject missing agent metadata", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		workflow := defaultWorkflow(model.StatusRunning)

		mockStore.On("StepByUUID", "step-uuid-123").Return(defaultStep(model.StatusRunning), nil)
		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		// no agent_id in metadata
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs())

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123"})
		assert.Error(t, err)
	})
}

func TestRPCInit(t *testing.T) {
	t.Run("happy path - pending pipeline", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		repo := defaultRepo()
		pipeline := defaultPipeline(model.StatusPending)
		workflow := defaultWorkflow(model.StatusPending)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(repo, nil)
		// pipeline.UpdateToStatusRunning -> PipelineStart
		mockStore.On("PipelineStart", mock.Anything).Return(true, nil).Once()
		// pipeline.UpdateWorkflowStatusToRunning -> WorkflowStart
		mockStore.On("WorkflowStart", mock.Anything).Return(true, nil).Once()
		// pubsub deferred -> WorkflowGetTree
		mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{workflow}, nil)
		// updateAgentLastWork -> AgentSeen
		mockStore.On("AgentSeen", mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Init(ctx, "30", 0, rpc.WorkflowState{Started: 100})
		assert.NoError(t, err)
	})

	t.Run("happy path - already running pipeline", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		repo := defaultRepo()
		pipeline := defaultPipeline(model.StatusRunning) // another workflow already started it
		workflow := defaultWorkflow(model.StatusPending)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(repo, nil)
		mockStore.On("WorkflowStart", mock.Anything).Return(true, nil).Once()
		mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{workflow}, nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Init(ctx, "30", 0, rpc.WorkflowState{Started: 100})
		assert.NoError(t, err)
	})

	// A cancel claimed between Init's read and its write stays: the
	// pipeline is written running only if still pending, the workflow only
	// if still pending; the subscribers get the pipeline as it is.
	t.Run("a cancel claimed meanwhile stays", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		workflow := defaultWorkflow(model.StatusPending)
		reads := 0
		mockStore.EXPECT().GetPipeline(int64(20)).RunAndReturn(func(int64) (*model.Pipeline, error) {
			reads++
			if reads == 1 {
				return defaultPipeline(model.StatusPending), nil
			}
			return killedPipeline(), nil
		})
		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("PipelineStart", mock.MatchedBy(func(p *model.Pipeline) bool {
			return p.Status == model.StatusRunning && p.Started == 100
		})).Return(false, nil).Once()
		mockStore.On("WorkflowStart", mock.Anything).Return(false, nil).Once()
		mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{workflow}, nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)
		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		require.NoError(t, rpcInst.Init(ctx, "30", 0, rpc.WorkflowState{Started: 100}))
		mockStore.AssertNotCalled(t, "UpdatePipeline", mock.Anything)
		mockStore.AssertNotCalled(t, "WorkflowUpdate", mock.Anything)
		assert.Equal(t, 2, reads, "the pipeline killed meanwhile is read again for its subscribers")
	})

	t.Run("reject workflow already finished", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusSuccess)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Init(ctx, "30", 0, rpc.WorkflowState{Started: 100})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowReRunStateChange)
	})

	t.Run("reject workflow blocked", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusBlocked)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Init(ctx, "30", 0, rpc.WorkflowState{Started: 100})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowRun)
	})

	t.Run("reject agent wrong org", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := orgAgent999()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusPending)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("AgentFind", int64(2)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(2))

		err := rpcInst.Init(ctx, "30", 0, rpc.WorkflowState{Started: 100})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed to interact")
	})

	t.Run("reject invalid workflow ID", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Init(ctx, "not-a-number", 0, rpc.WorkflowState{})
		assert.Error(t, err)
	})
}

// Done acks the queue with the status the workflow was stored with, which
// the workflows depending on it run or not by.
func TestRPCDoneQueueStatus(t *testing.T) {
	tests := []struct {
		name     string
		children []*model.Step
		state    rpc.WorkflowState
		want     model.StatusValue // acked with Done, or with Error if empty
	}{
		{
			name:  "workflow timed out",
			state: rpc.WorkflowState{Started: 100, Finished: 200, Canceled: true, TimedOut: true},
			want:  model.StatusTimeout,
		},
		{
			name:  "workflow canceled",
			state: rpc.WorkflowState{Started: 100, Finished: 200, Canceled: true},
			want:  model.StatusKilled,
		},
		{
			name:     "step timed out",
			children: []*model.Step{{ID: 40, State: model.StatusTimeout, Failure: model.FailureFail, Started: 100, Finished: 150}},
			state:    rpc.WorkflowState{Started: 100, Finished: 200},
			want:     model.StatusTimeout,
		},
		{
			name:     "step failed",
			children: []*model.Step{{ID: 40, State: model.StatusFailure, Failure: model.FailureFail, Started: 100, Finished: 150}},
			state:    rpc.WorkflowState{Started: 100, Finished: 200},
			want:     model.StatusFailure,
		},
		{
			name:  "workflow error",
			state: rpc.WorkflowState{Started: 100, Finished: 200, Error: "boom"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockStore := store_mocks.NewMockStore(t)
			mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			mockQueue := queue_mocks.NewMockQueue(t)
			mockLogStore := log_mocks.NewMockService(t)
			origLogStore := server.Config.Services.LogStore
			server.Config.Services.LogStore = mockLogStore
			t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

			children := tt.children
			if children == nil {
				children = []*model.Step{}
			}
			mockStore.On("WorkflowLoad", int64(30)).Return(defaultWorkflow(model.StatusRunning), nil)
			mockStore.On("StepListFromWorkflowFind", mock.Anything).Return(children, nil)
			mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
			mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
			mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
			mockStore.On("WorkflowFinish", mock.Anything).Return(true, nil)
			mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{{ID: 30, State: model.StatusSuccess}}, nil)
			mockStore.On("PipelineFinish", mock.Anything).Return(true, nil)
			mockStore.On("AgentSeen", mock.Anything).Return(nil)
			// an unexpected call to the mocked queue fails the test
			if tt.want == "" {
				mockQueue.On("Error", mock.Anything, "30", mock.MatchedBy(func(err error) bool {
					return strings.Contains(err.Error(), "boom")
				})).Return(nil).Once()
			} else {
				mockQueue.On("Done", mock.Anything, "30", tt.want).Return(nil).Once()
			}

			rpcInst := newTestRPC(t, mockStore, mockQueue)
			ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

			require.NoError(t, rpcInst.Done(ctx, "30", 0, tt.state))
		})
	}
}

func TestRPCDone(t *testing.T) {
	t.Run("happy path", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockQueue := queue_mocks.NewMockQueue(t)
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		repo := defaultRepo()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusRunning)
		workflow.Children = []*model.Step{}

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("StepListFromWorkflowFind", mock.Anything).Return([]*model.Step{}, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(repo, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("WorkflowFinish", mock.Anything).Return(true, nil)
		mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{{ID: 30, State: model.StatusSuccess}}, nil)
		mockStore.On("PipelineFinish", mock.Anything).Return(true, nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)
		mockQueue.On("Done", mock.Anything, mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, mockQueue)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{Started: 100, Finished: 200})
		assert.NoError(t, err)
	})

	t.Run("skipped last workflow keeps pipeline finish time", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockQueue := queue_mocks.NewMockQueue(t)

		agent := defaultAgent()
		repo := defaultRepo()
		pipeline := defaultPipeline(model.StatusRunning)
		// a dependent workflow that never ran, because the workflow it depends on failed
		workflow := defaultWorkflow(model.StatusPending)
		workflow.Children = []*model.Step{}
		failedWorkflow := &model.Workflow{ID: 31, PipelineID: 20, State: model.StatusFailure, Started: 100, Finished: 200}
		// workflow tree as stored after this Done call marked the workflow skipped
		storedWorkflow := &model.Workflow{ID: 30, PipelineID: 20, State: model.StatusSkipped}

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("StepListFromWorkflowFind", mock.Anything).Return([]*model.Step{}, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(repo, nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("WorkflowFinish", mock.Anything).Return(true, nil)
		mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{failedWorkflow, storedWorkflow}, nil)
		mockStore.On("PipelineFinish", mock.Anything).Return(true, nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)
		mockQueue.On("Done", mock.Anything, mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, mockQueue)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		// skipped workflows report neither a start nor a finish time
		err := rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{})
		require.NoError(t, err)

		mockStore.AssertCalled(t, "PipelineFinish", mock.MatchedBy(func(p *model.Pipeline) bool {
			return p.Status == model.StatusFailure && p.Finished == 200
		}))
	})

	t.Run("reject workflow already finished", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusSuccess)
		workflow := defaultWorkflow(model.StatusSuccess)
		mockStore.EXPECT().WorkflowGetTree(mock.Anything).Return(nil, nil).Once() // told as it is

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("StepListFromWorkflowFind", mock.Anything).Return([]*model.Step{}, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)

		rpcInst := newTestRPC(t, mockStore, queue.NewMemoryQueue(t.Context()))
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{Finished: 200})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowReRunStateChange)
		mockStore.AssertNotCalled(t, "PipelineFinish", mock.Anything)
	})

	// A Done tried again after its first try wrote the workflow's end but
	// not its steps' or its pipeline's: they are written then, and only
	// they.
	t.Run("workflow already finished ends its steps and pipeline", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		stored := defaultWorkflow(model.StatusSuccess)
		stored.Finished = 200
		service := &model.Step{ID: 7, PipelineID: 20, State: model.StatusRunning, Started: 100, Type: model.StepTypeService}

		// each load its own copy, as the store gives
		mockStore.EXPECT().WorkflowLoad(int64(30)).RunAndReturn(func(int64) (*model.Workflow, error) {
			w := *stored
			return &w, nil
		})
		mockStore.EXPECT().StepListFromWorkflowFind(mock.Anything).RunAndReturn(func(*model.Workflow) ([]*model.Step, error) {
			c := *service
			return []*model.Step{&c}, nil
		})
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("StepFinish", mock.Anything, mock.Anything).Return(true, nil)
		mockStore.EXPECT().WorkflowGetTree(mock.Anything).RunAndReturn(func(*model.Pipeline) ([]*model.Workflow, error) {
			w := *stored
			return []*model.Workflow{&w}, nil
		})
		finish := mockStore.On("PipelineFinish", mock.Anything).Return(false, mysql.ErrInvalidConn).Once()

		rpcInst := newTestRPC(t, mockStore, queue.NewMemoryQueue(t.Context()))
		jobs := &recordedJobs{}
		rpcInst.stepJobs = jobs
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{Started: 100, Finished: 200})
		assert.True(t, transient.Is(err), "the store failing again: the agent tries again, got %v", err)
		assert.Contains(t, jobs.keys, "ended 7", "a step the workflow's end ended has its jobs too")
		mockStore.AssertCalled(t, "StepFinish", mock.MatchedBy(func(s *model.Step) bool {
			return s.ID == 7 && s.State == model.StatusSuccess && s.Finished == 200
		}), mock.Anything)

		finish.Unset()
		mockStore.On("PipelineFinish", mock.Anything).Return(true, nil)
		err = rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{Started: 100, Finished: 200})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowReRunStateChange)
		mockStore.AssertCalled(t, "PipelineFinish", mock.MatchedBy(func(p *model.Pipeline) bool {
			return p.Status == model.StatusSuccess && p.Finished == 200
		}))
	})

	// A Done sent again while a sibling workflow runs: the pipeline does
	// not end.
	t.Run("workflow already finished with a sibling running", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		pipeline := defaultPipeline(model.StatusRunning)
		stored := defaultWorkflow(model.StatusSuccess)
		sibling := &model.Workflow{ID: 31, PipelineID: 20, State: model.StatusRunning}

		mockStore.EXPECT().WorkflowLoad(int64(30)).RunAndReturn(func(int64) (*model.Workflow, error) {
			w := *stored
			return &w, nil
		})
		mockStore.On("StepListFromWorkflowFind", mock.Anything).Return([]*model.Step{}, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{stored, sibling}, nil)

		rpcInst := newTestRPC(t, mockStore, queue.NewMemoryQueue(t.Context()))
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{Started: 100, Finished: 200})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowReRunStateChange)
		mockStore.AssertNotCalled(t, "PipelineFinish", mock.Anything)
	})

	t.Run("reject workflow blocked", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusBlocked)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("StepListFromWorkflowFind", mock.Anything).Return([]*model.Step{}, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{Finished: 200})
		assert.ErrorIs(t, err, ErrAgentIllegalWorkflowRun)
	})

	t.Run("reject agent wrong org", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := orgAgent999()
		pipeline := defaultPipeline(model.StatusRunning)
		workflow := defaultWorkflow(model.StatusRunning)

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentFind", int64(2)).Return(agent, nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(2))

		err := rpcInst.Done(ctx, "30", 0, rpc.WorkflowState{Finished: 200})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed to interact")
	})

	t.Run("reject invalid workflow ID", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Done(ctx, "invalid", 0, rpc.WorkflowState{})
		assert.Error(t, err)
	})
}

func TestRPCLog(t *testing.T) {
	// helper: a pipeline whose Finished timestamp is far enough in the past
	// that it is outside the drain window, so log appending is rejected.
	stalePipeline := func(status model.StatusValue) *model.Pipeline {
		p := defaultPipeline(status)
		p.Finished = time.Now().Add(-(logStreamDelayAllowed + time.Minute)).Unix()
		return p
	}

	// helper: a pipeline that finished very recently (within drain window).
	recentPipeline := func(status model.StatusValue) *model.Pipeline {
		p := defaultPipeline(status)
		p.Finished = time.Now().Add(-30 * time.Second).Unix()
		return p
	}

	t.Run("happy path: step running, pipeline running", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		step := defaultStep(model.StatusRunning)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)
		mockLogStore.On("LogAppend", mock.Anything, mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		entries := []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Line: 0, Data: []byte("hello")},
			{StepUUID: "step-uuid-123", Line: 1, Data: []byte("world")},
		}
		err := rpcInst.Log(ctx, "step-uuid-123", 0, entries)
		assert.NoError(t, err)
	})

	// The log store does not take the lines: the agent is told, and whether to
	// send them again. They are shown live once it does not.
	t.Run("log store errors", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			err         error
			code        codes.Code
			full, shown bool
		}{
			{"stored", nil, codes.OK, false, true},
			{"away", mysql.ErrInvalidConn, codes.Unavailable, false, false},
			{"disk full", &os.PathError{Op: "write", Path: "1.json", Err: syscall.ENOSPC}, codes.Unavailable, true, false},
			{"broken disk", &os.PathError{Op: "write", Path: "1.json", Err: syscall.EIO}, codes.Internal, false, true},
			{"read-only disk", &os.PathError{Op: "open", Path: "1.json", Err: syscall.EROFS}, codes.Internal, false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				mockStore := store_mocks.NewMockStore(t)
				mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
				mockLogStore := log_mocks.NewMockService(t)
				origLogStore := server.Config.Services.LogStore
				server.Config.Services.LogStore = mockLogStore
				t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

				step := defaultStep(model.StatusRunning)
				mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
				mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
				mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
				mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
				mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
				mockStore.On("AgentSeen", mock.Anything).Return(nil)
				mockLogStore.On("LogAppend", mock.Anything, mock.Anything, mock.Anything).Return(tc.err)

				rpcInst := newTestRPC(t, mockStore, nil)
				require.NoError(t, rpcInst.logger.Open(t.Context(), step.ID))
				shown := make(logging.LogChan, 10)
				ctx := context.WithValue(t.Context(), agentIDKey, int64(1))
				tail, stop := context.WithCancelCause(ctx)
				defer stop(nil)
				go func() { _ = rpcInst.logger.Tail(tail, step.ID, shown) }()
				for range 3 { // sent again
					_, err := answerStoreErrors(ctx, nil, &grpc.UnaryServerInfo{}, func(ctx context.Context, _ any) (any, error) {
						return nil, rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{{StepUUID: "step-uuid-123", Line: 0, Data: []byte("x")}})
					})
					assert.Equal(t, tc.code, status.Code(err))
					is, full := proto.IsLogNotStored(err)
					assert.Equal(t, tc.code != codes.OK, is)
					assert.Equal(t, tc.full, full)
				}
				if tc.shown {
					assert.Eventually(t, func() bool { return len(shown) == 1 }, time.Second, time.Millisecond)
				}
				time.Sleep(20 * time.Millisecond)
				assert.Len(t, shown, map[bool]int{true: 1}[tc.shown])
			})
		}
	})

	t.Run("allow: step finished but pipeline still running (logs draining)", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning) // pipeline still running
		step := defaultStep(model.StatusSuccess)         // but step already finished

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)
		mockLogStore.On("LogAppend", mock.Anything, mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		jobs := &recordedJobs{}
		rpcInst.stepJobs = jobs
		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("late log")},
		})
		assert.NoError(t, err)
		assert.Equal(t, []string{fmt.Sprintf("logged %d", step.ID)}, jobs.keys, "what was read of its log is read again")
	})

	t.Run("allow: step running even though pipeline finished stale (step takes priority)", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		pipeline := stalePipeline(model.StatusSuccess) // finished long ago
		step := defaultStep(model.StatusRunning)       // but step is still running

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)
		mockLogStore.On("LogAppend", mock.Anything, mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("running log")},
		})
		assert.NoError(t, err)
	})

	t.Run("allow: pipeline finished recently — within drain window", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		pipeline := recentPipeline(model.StatusSuccess) // finished 30s ago
		step := defaultStep(model.StatusSuccess)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)
		mockLogStore.On("LogAppend", mock.Anything, mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("drain log")},
		})
		assert.NoError(t, err)
	})

	t.Run("reject: pipeline finished stale and step not running", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := stalePipeline(model.StatusSuccess)
		step := defaultStep(model.StatusSuccess)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("test")},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "can not alter logs")
		assert.ErrorIs(t, err, ErrAgentIllegalLogStreaming)
	})

	t.Run("reject: pipeline failed stale and step not running", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := stalePipeline(model.StatusFailure)
		step := defaultStep(model.StatusFailure)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("test")},
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAgentIllegalLogStreaming)
	})

	t.Run("reject: step pending (not running), pipeline not running, outside drain window", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := stalePipeline(model.StatusKilled)
		step := defaultStep(model.StatusPending)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("test")},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "can not alter logs")
		assert.ErrorIs(t, err, ErrAgentIllegalLogStreaming)
	})

	t.Run("reject: step already succeeded, pipeline succeeded stale", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := stalePipeline(model.StatusSuccess)
		step := defaultStep(model.StatusSuccess)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("test")},
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAgentIllegalLogStreaming)
	})

	t.Run("reject: step killed, pipeline killed stale", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := defaultAgent()
		pipeline := stalePipeline(model.StatusKilled)
		step := defaultStep(model.StatusKilled)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("test")},
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAgentIllegalLogStreaming)
	})

	t.Run("reject mismatched step UUID in log entry", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		agent := defaultAgent()
		pipeline := defaultPipeline(model.StatusRunning)
		step := defaultStep(model.StatusRunning)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("AgentSeen", mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		// Second entry has a rogue UUID — agent trying to inject into another step.
		entries := []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Line: 0, Data: []byte("ok")},
			{StepUUID: "DIFFERENT-UUID", Line: 1, Data: []byte("injected!")},
		}
		err := rpcInst.Log(ctx, "step-uuid-123", 0, entries)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "expected step UUID")
	})

	t.Run("reject agent wrong org", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := orgAgent999()
		pipeline := defaultPipeline(model.StatusRunning)
		step := defaultStep(model.StatusRunning)

		mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
		mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(2)).Return(agent, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(2))

		err := rpcInst.Log(ctx, "step-uuid-123", 0, []*rpc.LogEntry{
			{StepUUID: "step-uuid-123", Data: []byte("test")},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed to interact")
	})

	t.Run("reject nonexistent step UUID", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockStore.On("StepByUUID", "nonexistent").Return(nil, errors.New("not found"))

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Log(ctx, "nonexistent", 0, []*rpc.LogEntry{
			{StepUUID: "nonexistent", Data: []byte("test")},
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "could not find step")
	})
}

func TestRPCExtend(t *testing.T) {
	t.Run("reject agent wrong org the queue does not know as the holder", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := orgAgent999()
		workflow := defaultWorkflow(model.StatusRunning)
		pipeline := defaultPipeline(model.StatusRunning)

		mockStore.On("AgentFind", int64(2)).Return(agent, nil)
		// lease loads from store
		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		q := queue_mocks.NewMockQueue(t)
		q.EXPECT().Extend(mock.Anything, queue.Holder{AgentID: 2}, "30").Return(queue.ErrAgentMissMatch).Once()
		rpcInst := newTestRPC(t, mockStore, q)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(2))

		err := rpcInst.Extend(ctx, "30", 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed to interact")
	})
}

func TestRPCWait(t *testing.T) {
	t.Run("reject agent wrong org", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		agent := orgAgent999()
		workflow := defaultWorkflow(model.StatusRunning)
		pipeline := defaultPipeline(model.StatusRunning)

		mockStore.On("AgentFind", int64(2)).Return(agent, nil)
		// lease loads from store
		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(pipeline, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(2))

		_, err := rpcInst.Wait(ctx, "30", 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed to interact")
	})
}

func TestRPCUpdateStepTypeMetric(t *testing.T) {
	t.Run("failure counter uses type=commands for a commands step", func(t *testing.T) {
		// Each subtest gets its own unregistered metric instances so counters
		// do not bleed between subtests.
		origFailure := metric.FailurePipelineStepInfoCount
		origDuration := metric.StepDurationRecord
		t.Cleanup(func() {
			metric.FailurePipelineStepInfoCount = origFailure
			metric.StepDurationRecord = origDuration
		})
		metric.FailurePipelineStepInfoCount = prometheus.NewCounterVec(
			prometheus.CounterOpts{Namespace: "woodpecker_test", Name: "step_failures_commands", Help: "test"},
			[]string{"workflow", "repo", "step", "type"},
		)
		metric.StepDurationRecord = prometheus.NewHistogramVec(
			prometheus.HistogramOpts{Namespace: "woodpecker_test", Name: "step_duration_commands", Help: "test"},
			[]string{"workflow", "repo", "step", "type"},
		)

		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		workflow := defaultWorkflow(model.StatusRunning)
		step := &model.Step{
			ID:         50,
			UUID:       "step-uuid-commands",
			PipelineID: 20,
			Name:       "build",
			State:      model.StatusRunning,
			Started:    100,
			Type:       model.StepTypeCommands,
		}

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("StepByUUID", "step-uuid-commands").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil)
		mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)
		mockLogStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{
			StepUUID: "step-uuid-commands",
			Exited:   true,
			Finished: 200,
			ExitCode: 1,
		})
		require.NoError(t, err)

		cStep, err := metric.FailurePipelineStepInfoCount.GetMetricWithLabelValues(workflow.Name, defaultRepo().FullName, step.Name, "commands")
		require.NoError(t, err)
		assert.Equal(t, float64(1), testutil.ToFloat64(cStep))

		cSvc, err := metric.FailurePipelineStepInfoCount.GetMetricWithLabelValues(workflow.Name, defaultRepo().FullName, step.Name, "service")
		require.NoError(t, err)
		assert.Zero(t, testutil.ToFloat64(cSvc))
	})

	t.Run("failure counter uses type=service for a service step", func(t *testing.T) {
		origFailure := metric.FailurePipelineStepInfoCount
		origDuration := metric.StepDurationRecord
		t.Cleanup(func() {
			metric.FailurePipelineStepInfoCount = origFailure
			metric.StepDurationRecord = origDuration
		})
		metric.FailurePipelineStepInfoCount = prometheus.NewCounterVec(
			prometheus.CounterOpts{Namespace: "woodpecker_test", Name: "step_failures_service", Help: "test"},
			[]string{"workflow", "repo", "step", "type"},
		)
		metric.StepDurationRecord = prometheus.NewHistogramVec(
			prometheus.HistogramOpts{Namespace: "woodpecker_test", Name: "step_duration_service", Help: "test"},
			[]string{"workflow", "repo", "step", "type"},
		)

		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		workflow := defaultWorkflow(model.StatusRunning)
		step := &model.Step{
			ID:         51,
			UUID:       "step-uuid-service",
			PipelineID: 20,
			Name:       "redis",
			State:      model.StatusRunning,
			Started:    100,
			Type:       model.StepTypeService,
		}

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("StepByUUID", "step-uuid-service").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil)
		mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)
		mockLogStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{
			StepUUID: "step-uuid-service",
			Exited:   true,
			Finished: 200,
			ExitCode: 1,
		})
		require.NoError(t, err)

		cSvc, err := metric.FailurePipelineStepInfoCount.GetMetricWithLabelValues(workflow.Name, defaultRepo().FullName, step.Name, "service")
		require.NoError(t, err)
		assert.Equal(t, float64(1), testutil.ToFloat64(cSvc))

		cStep, err := metric.FailurePipelineStepInfoCount.GetMetricWithLabelValues(workflow.Name, defaultRepo().FullName, step.Name, "commands")
		require.NoError(t, err)
		assert.Zero(t, testutil.ToFloat64(cStep))
	})

	t.Run("failure counter is not incremented when step exits successfully", func(t *testing.T) {
		origFailure := metric.FailurePipelineStepInfoCount
		origDuration := metric.StepDurationRecord
		t.Cleanup(func() {
			metric.FailurePipelineStepInfoCount = origFailure
			metric.StepDurationRecord = origDuration
		})
		metric.FailurePipelineStepInfoCount = prometheus.NewCounterVec(
			prometheus.CounterOpts{Namespace: "woodpecker_test", Name: "step_failures_success_exit", Help: "test"},
			[]string{"workflow", "repo", "step", "type"},
		)
		metric.StepDurationRecord = prometheus.NewHistogramVec(
			prometheus.HistogramOpts{Namespace: "woodpecker_test", Name: "step_duration_success_exit", Help: "test"},
			[]string{"workflow", "repo", "step", "type"},
		)

		mockStore := store_mocks.NewMockStore(t)
		mockStore.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockLogStore := log_mocks.NewMockService(t)
		origLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

		workflow := defaultWorkflow(model.StatusRunning)
		step := &model.Step{
			ID:         52,
			UUID:       "step-uuid-success",
			PipelineID: 20,
			Name:       "test",
			State:      model.StatusRunning,
			Started:    100,
			Type:       model.StepTypeCommands,
		}

		mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
		mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
		mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
		mockStore.On("StepByUUID", "step-uuid-success").Return(step, nil)
		mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
		mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil)
		mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)
		mockLogStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil)

		rpcInst := newTestRPC(t, mockStore, nil)
		ctx := context.WithValue(t.Context(), agentIDKey, int64(1))

		err := rpcInst.Update(ctx, "30", 0, rpc.StepState{
			StepUUID: "step-uuid-success",
			Exited:   true,
			Finished: 200,
			ExitCode: 0,
		})
		require.NoError(t, err)

		c, err := metric.FailurePipelineStepInfoCount.GetMetricWithLabelValues(workflow.Name, defaultRepo().FullName, step.Name, "step")
		require.NoError(t, err)
		assert.Zero(t, testutil.ToFloat64(c))
	})
}

// Late lines of a step whose log somebody deleted are taken and not kept, sent again or not:
// the log was deleted before they came, or while they were written.
func TestLogOfDeleted(t *testing.T) {
	for name, tt := range map[string]struct{ before, again bool }{
		"before":                 {before: true},
		"while they are written": {},
		"while they are written, and it runs again": {again: true},
	} {
		t.Run(name, func(t *testing.T) {
			db := datastore.NewTestStore(t)
			step := defaultStep(model.StatusSuccess)
			step.ID, step.Attempt, step.PPID = 0, 2, 77
			repo := &model.Repo{ForgeRemoteID: "1", Owner: "o", Name: "r", FullName: "o/r"}
			require.NoError(t, db.CreateRepo(repo))
			require.NoError(t, db.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Status: model.StatusRunning}, step))
			running := &model.Workflow{PipelineID: step.PipelineID, PID: 77, State: model.StatusRunning, Attempt: 1}
			require.NoError(t, db.WorkflowsCreate([]*model.Workflow{running}))
			stored := chunked.New(db, db, nil)
			logs := &hookedLogs{Service: explain.ForgetDeleted(stored, explain.New(stored, explain.Options{}), db, events.NewHub(events.Options{}))}
			origLogStore := server.Config.Services.LogStore
			server.Config.Services.LogStore = logs
			t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })
			remove := func() {
				of, err := db.StepByUUID(step.UUID)
				require.NoError(t, err)
				require.NoError(t, db.StepLogDeleted(t.Context(), of, repo.ID, model.ChangedBy{Login: "ann"}, model.DeletedLogEntry(1, "build", of, 1)))
				require.NoError(t, service_log.DeleteAll(t.Context(), logs, of))
				if tt.again {
					_, err := db.WorkflowAttemptEnd(running.ID, 1, model.AttemptAgentLost)
					require.NoError(t, err)
				}
			}

			mockStore := store_mocks.NewMockStore(t)
			mockStore.EXPECT().StepByUUID(step.UUID).RunAndReturn(db.StepByUUID)
			mockStore.On("WorkflowByStep", mock.Anything).Return(defaultWorkflow(model.StatusRunning), nil)
			mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
			mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
			mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
			mockStore.On("AgentSeen", mock.Anything).Return(nil)
			rpcInst := newTestRPC(t, mockStore, nil)
			queued := &recordedJobs{}
			rpcInst.stepJobs = queued
			require.NoError(t, rpcInst.logger.Open(t.Context(), step.ID))
			shown := make(logging.LogChan, 10)
			tail, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			go func() { _ = rpcInst.logger.Tail(tail, step.ID, shown) }()

			batch := []*rpc.LogEntry{{StepUUID: step.UUID, Data: []byte("a")}, {StepUUID: step.UUID, Line: 1, Data: []byte("b")}}
			require.NoError(t, stored.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Data: []byte("a")}}))
			if tt.before {
				remove()
			} else {
				logs.appending = remove
			}
			ctx := context.WithValue(t.Context(), agentIDKey, int64(1))
			sent := 2
			if tt.again {
				sent = 1 // the next are of the attempt that began
			}
			for range sent {
				require.NoError(t, rpcInst.Log(ctx, step.UUID, 0, batch))
				left, err := db.LogFind(t.Context(), step)
				require.NoError(t, err)
				assert.Empty(t, left)
			}
			if tt.before {
				assert.Empty(t, queued.keys)
			}
			is, err := db.StepByUUID(step.UUID)
			require.NoError(t, err)
			assert.True(t, is.LogGone(2))
			assert.Equal(t, !tt.again, is.LogDeleted)
			if tt.again {
				require.NoError(t, rpcInst.Log(ctx, step.UUID, 0, batch))
				kept, err := stored.LogFind(t.Context(), is)
				require.NoError(t, err)
				assert.Len(t, kept, 2, "the new attempt has its log")
				return
			}
			time.Sleep(20 * time.Millisecond)
			assert.Empty(t, shown)
		})
	}
}

// hookedLogs calls appending, once, before lines are written.
type hookedLogs struct {
	service_log.Service
	appending func()
}

func (l *hookedLogs) LogAppend(ctx context.Context, step *model.Step, entries []*model.LogEntry) error {
	if f := l.appending; f != nil {
		l.appending = nil
		f()
	}
	return l.Service.LogAppend(ctx, step, entries)
}

// recordedJobs keeps the jobs of steps queued, failing them with err.
type recordedJobs struct {
	keys  []string
	tried []string
	err   error
	// atWrite are the jobs queued at each write of a step
	atWrite []int
}

func (r *recordedJobs) record(what string, step *model.Step) error {
	key := fmt.Sprintf("%s %d", what, step.ID)
	r.tried = append(r.tried, key)
	if r.err != nil {
		return r.err
	}
	r.keys = append(r.keys, key)
	return nil
}

func (r *recordedJobs) Ended(step *model.Step) error  { return r.record("ended", step) }
func (r *recordedJobs) Logged(step *model.Step) error { return r.record("logged", step) }
