// Copyright 2026 LaGrunge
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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	log_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/log/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// The commit a clone step reports, on the wire, is its workflow's.
func TestUpdateStoresBuiltCommit(t *testing.T) {
	one, two := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for name, c := range map[string]struct {
		stepType model.StepType
		step     model.StatusValue
		stored   string
		reported string
		running  bool
		want     *string
	}{
		"a clone":                      {stepType: model.StepTypeClone, step: model.StatusRunning, reported: one, want: &one},
		"a second clone":               {stepType: model.StepTypeClone, step: model.StatusRunning, stored: one, reported: two, want: &two},
		"a second clone, not known":    {stepType: model.StepTypeClone, step: model.StatusRunning, stored: one, want: new(string)},
		"an older agent":               {stepType: model.StepTypeClone, step: model.StatusRunning},
		"not a commit":                 {stepType: model.StepTypeClone, step: model.StatusRunning, reported: "main"},
		"the clone starts":             {stepType: model.StepTypeClone, step: model.StatusPending, reported: one, running: true},
		"not a clone":                  {stepType: model.StepTypeCommands, step: model.StatusRunning, reported: one},
		"reported again":               {stepType: model.StepTypeClone, step: model.StatusSuccess, stored: one, reported: one},
		"run again, on another commit": {stepType: model.StepTypeClone, step: model.StatusSuccess, stored: one, reported: two, want: new(string)},
	} {
		t.Run(name, func(t *testing.T) {
			mockStore := store_mocks.NewMockStore(t)
			logStore := log_mocks.NewMockService(t)
			logStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil).Maybe()
			origLogStore := server.Config.Services.LogStore
			server.Config.Services.LogStore = logStore
			t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

			workflow := defaultWorkflow(model.StatusRunning)
			workflow.BuiltCommit = c.stored
			step := defaultStep(c.step)
			step.Type = c.stepType
			mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
			mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
			mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
			mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
			mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
			mockStore.On("StepReport", mock.Anything, mock.Anything).Return(true, nil).Maybe()
			mockStore.On("StepListFromWorkflowFind", workflow).Return([]*model.Step{step}, nil)
			if c.want != nil {
				// the mock fails a call not expected, and one expected not made
				mockStore.On("WorkflowBuiltCommit", int64(30), *c.want).Return(nil).Once()
			}

			peer := newTestRPC(t, mockStore, nil)
			srv := &WoodpeckerServer{peer: peer}
			state := &proto.StepState{StepUuid: "step-uuid-123", Started: 100, BuiltCommit: c.reported}
			if !c.running {
				state.Finished, state.Exited = 110, true
			}
			_, err := srv.Update(context.WithValue(t.Context(), agentIDKey, int64(1)), &proto.UpdateRequest{Id: "30", State: state})
			require.NoError(t, err)
			if c.want != nil {
				assert.Equal(t, *c.want, workflow.BuiltCommit)
			}
		})
	}
}
