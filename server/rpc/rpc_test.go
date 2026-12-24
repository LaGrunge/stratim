// Copyright 2022 Woodpecker Authors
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

package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestRegisterAgent(t *testing.T) {
	t.Run("When existing agent Name is empty it should update Name with hostname from metadata", func(t *testing.T) {
		store := store_mocks.NewMockStore(t)
		storeAgent := new(model.Agent)
		storeAgent.ID = 1337
		updatedAgent := model.Agent{
			ID:           1337,
			Created:      0,
			Updated:      0,
			Name:         "hostname",
			OwnerID:      0,
			Token:        "",
			LastContact:  0,
			Platform:     "platform",
			Backend:      "backend",
			Capacity:     2,
			Version:      "version",
			ProtoVersion: proto.Version,
			NoSchedule:   false,
		}

		store.On("AgentFind", int64(1337)).Once().Return(storeAgent, nil)
		store.On("AgentUpdate", &updatedAgent).Once().Return(nil)
		grpc := RPC{
			store: store,
		}
		ctx := metadata.NewIncomingContext(
			t.Context(),
			metadata.Pairs("hostname", "hostname"),
		)
		ctx = context.WithValue(ctx, agentIDKey, int64(1337))
		agentID, err := grpc.RegisterAgent(ctx, rpc.AgentInfo{
			Version:  "version",
			Platform: "platform",
			Backend:  "backend",
			Capacity: 2,
		})
		require.NoError(t, err)

		assert.EqualValues(t, 1337, agentID)
	})

	t.Run("When existing agent hostname is present it should not update the hostname", func(t *testing.T) {
		store := store_mocks.NewMockStore(t)
		storeAgent := new(model.Agent)
		storeAgent.ID = 1337
		storeAgent.Name = "originalHostname"
		updatedAgent := model.Agent{
			ID:           1337,
			Created:      0,
			Updated:      0,
			Name:         "originalHostname",
			OwnerID:      0,
			Token:        "",
			LastContact:  0,
			Platform:     "platform",
			Backend:      "backend",
			Capacity:     2,
			Version:      "version",
			ProtoVersion: proto.Version,
			NoSchedule:   false,
		}

		store.On("AgentFind", int64(1337)).Once().Return(storeAgent, nil)
		store.On("AgentUpdate", &updatedAgent).Once().Return(nil)
		grpc := RPC{
			store: store,
		}
		ctx := metadata.NewIncomingContext(
			t.Context(),
			metadata.Pairs("hostname", "newHostname"),
		)
		ctx = context.WithValue(ctx, agentIDKey, int64(1337))
		agentID, err := grpc.RegisterAgent(ctx, rpc.AgentInfo{
			Version:  "version",
			Platform: "platform",
			Backend:  "backend",
			Capacity: 2,
		})
		require.NoError(t, err)

		assert.EqualValues(t, 1337, agentID)
	})
}

// An agent that registers again with more it is able to polls again: its open polls came
// without it.
func TestRegisterAgentAbleToMore(t *testing.T) {
	for name, c := range map[string]struct {
		had, has []string
		polls    bool
	}{
		"more": {nil, []string{"inputs"}, true},
		"same": {[]string{"inputs"}, []string{"inputs"}, false},
		"less": {[]string{"inputs"}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			store, sched := store_mocks.NewMockStore(t), scheduler_mocks.NewMockScheduler(t)
			store.On("AgentFind", int64(7)).Return(&model.Agent{ID: 7, Name: "a", Capabilities: c.had}, nil)
			store.On("AgentUpdate", mock.MatchedBy(func(agent *model.Agent) bool {
				return assert.ObjectsAreEqual(c.has, agent.Capabilities) && agent.Lacks["other"] == "no disk"
			})).Once().Return(nil)
			if c.polls {
				sched.On("KickAgentWorkers", int64(7)).Once()
			}
			var sent []string
			for _, capability := range c.has {
				sent = append(sent, rpc.CapabilitiesHeader, capability)
			}
			ctx := context.WithValue(metadata.NewIncomingContext(t.Context(), metadata.Pairs(append(sent, "hostname", "a")...)), agentIDKey, int64(7))
			_, err := (&RPC{store: store, scheduler: sched}).RegisterAgent(ctx, rpc.AgentInfo{Lacks: map[string]string{"other": "no disk"}})
			require.NoError(t, err)
		})
	}
}

func TestRPCNext(t *testing.T) {
	t.Run("When the agent sends no labels it should poll with the server labels", func(t *testing.T) {
		agent := defaultAgent()
		serverLabels, err := agent.GetServerLabels()
		require.NoError(t, err)

		store := store_mocks.NewMockStore(t)
		store.On("AgentFind", agent.ID).Once().Return(agent, nil)
		sched := scheduler_mocks.NewMockScheduler(t)
		sched.On("Poll", mock.Anything, agent.ID, rpc.Filter{Labels: serverLabels}, mock.Anything, mock.Anything).Once().Return(nil, nil)
		grpc := RPC{
			store:     store,
			scheduler: sched,
		}

		ctx := context.WithValue(t.Context(), agentIDKey, agent.ID)
		workflow, err := grpc.Next(ctx, rpc.Filter{})
		require.NoError(t, err)
		assert.Nil(t, workflow)
	})
}

func TestCompleteChildrenIfParentCompleted(t *testing.T) {
	t.Run("When a service step is still running it should update state so workflow finishes as success", func(t *testing.T) {
		successStep := &model.Step{
			ID:      1,
			State:   model.StatusSuccess,
			Started: 1234567800,
		}
		runningService := &model.Step{
			ID:      2,
			Type:    model.StepTypeService,
			State:   model.StatusRunning,
			Started: 1234567800,
		}
		workflow := model.Workflow{
			ID:       7,
			State:    model.StatusRunning,
			Children: []*model.Step{successStep, runningService},
		}

		mockStore := store_mocks.NewMockStore(t)
		mockStore.On("WorkflowFinish", mock.Anything).Return(true, nil)

		s := RPC{store: mockStore}
		s.completeChildrenIfParentCompleted(&workflow, rpc.WorkflowState{Finished: 1234567900})

		assert.Equal(t, model.StatusSuccess, runningService.State)
		assert.Equal(t, int64(1234567900), runningService.Finished)

		result, err := pipeline.UpdateWorkflowStatusToDone(mockStore, workflow, rpc.WorkflowState{
			Started:  1234567800,
			Finished: 1234567900,
		})
		require.NoError(t, err)
		assert.Equal(t, model.StatusSuccess, result.State)
	})

	t.Run("When the workflow timed out a step that never started is canceled, not killed", func(t *testing.T) {
		pendingStep := &model.Step{ID: 1, State: model.StatusPending}
		runningService := &model.Step{ID: 2, Type: model.StepTypeService, State: model.StatusRunning, Started: 1234567800}
		workflow := model.Workflow{
			ID:       7,
			State:    model.StatusRunning,
			Children: []*model.Step{pendingStep, runningService},
		}

		mockStore := store_mocks.NewMockStore(t)

		s := RPC{store: mockStore}
		s.completeChildrenIfParentCompleted(&workflow, rpc.WorkflowState{Finished: 1234567900, Canceled: true, TimedOut: true})

		assert.Equal(t, model.StatusCanceled, pendingStep.State)
		assert.Equal(t, model.StatusSuccess, runningService.State)
	})

	t.Run("When the workflow was canceled a step that never started is canceled, a running one killed", func(t *testing.T) {
		// Cancel leaves a running workflow's pending steps (its finalizers
		// run after the cancel) to the agent's Done
		pendingStep := &model.Step{ID: 1, State: model.StatusPending}
		runningStep := &model.Step{ID: 2, State: model.StatusRunning, Started: 1234567800}
		workflow := model.Workflow{ID: 7, State: model.StatusRunning, Children: []*model.Step{pendingStep, runningStep}}

		mockStore := store_mocks.NewMockStore(t)

		s := RPC{store: mockStore}
		s.completeChildrenIfParentCompleted(&workflow, rpc.WorkflowState{Finished: 1234567900, Canceled: true})

		assert.Equal(t, model.StatusCanceled, pendingStep.State)
		assert.Equal(t, model.StatusKilled, runningStep.State)
	})

	t.Run("When the workflow ended without a cancel a step that never started is killed", func(t *testing.T) {
		pendingStep := &model.Step{ID: 1, State: model.StatusPending}
		workflow := model.Workflow{ID: 7, State: model.StatusRunning, Children: []*model.Step{pendingStep}}

		mockStore := store_mocks.NewMockStore(t)

		s := RPC{store: mockStore}
		s.completeChildrenIfParentCompleted(&workflow, rpc.WorkflowState{Finished: 1234567900, Error: "backend gone"})

		assert.Equal(t, model.StatusKilled, pendingStep.State)
	})
}

func TestUpdateAgentLastWork(t *testing.T) {
	t.Run("When last work was never updated it should update last work timestamp", func(t *testing.T) {
		agent := model.Agent{
			LastWork: 0,
		}
		store := store_mocks.NewMockStore(t)
		rpc := RPC{
			store: store,
		}
		store.On("AgentSeen", mock.Anything).Once().Return(nil)

		err := rpc.updateAgentLastWork(&agent)
		assert.NoError(t, err)

		assert.NotZero(t, agent.LastWork)
	})

	t.Run("When last work was updated over a minute ago it should update last work timestamp", func(t *testing.T) {
		lastWork := time.Now().Add(-time.Hour).Unix()
		agent := model.Agent{
			LastWork: lastWork,
		}
		store := store_mocks.NewMockStore(t)
		rpc := RPC{
			store: store,
		}
		store.On("AgentSeen", mock.Anything).Once().Return(nil)

		err := rpc.updateAgentLastWork(&agent)
		assert.NoError(t, err)

		assert.NotEqual(t, lastWork, agent.LastWork)
	})

	t.Run("When last work was updated in the last minute it should not update last work timestamp again", func(t *testing.T) {
		lastWork := time.Now().Add(-time.Second * 30).Unix()
		agent := model.Agent{
			LastWork: lastWork,
		}
		rpc := RPC{}

		err := rpc.updateAgentLastWork(&agent)
		assert.NoError(t, err)

		assert.Equal(t, lastWork, agent.LastWork)
	})
}
