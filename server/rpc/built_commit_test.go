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
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	log_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/log/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

type builtCommitWrite struct {
	commit string
	first  bool
}

// updateStep reports state of a step to a server whose store answers the
// write of the built commit with storeErr, and returns that write, if any,
// and whether the step's end was written after it.
func updateStep(t *testing.T, stepType model.StepType, stepState model.StatusValue, state *proto.StepState, storeErr error, others ...any) (write *builtCommitWrite, ended bool, err error) {
	t.Helper()
	mockStore := store_mocks.NewMockStore(t)
	logStore := log_mocks.NewMockService(t)
	logStore.On("StepFinished", mock.Anything, mock.Anything).Return(nil).Maybe()
	origLogStore := server.Config.Services.LogStore
	server.Config.Services.LogStore = logStore
	t.Cleanup(func() { server.Config.Services.LogStore = origLogStore })

	workflow := defaultWorkflow(model.StatusRunning)
	step := defaultStep(stepState)
	step.Type, step.PID = stepType, 3
	mockStore.On("WorkflowLoad", int64(30)).Return(workflow, nil)
	mockStore.On("GetPipeline", int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
	mockStore.On("AgentFind", int64(1)).Return(defaultAgent(), nil)
	mockStore.On("StepByUUID", "step-uuid-123").Return(step, nil)
	mockStore.On("GetRepo", int64(10)).Return(defaultRepo(), nil)
	steps := []*model.Step{step}
	written := func(*model.Step) {}
	for _, other := range others {
		switch other := other.(type) {
		case *model.Step:
			steps = append(steps, other)
		case func(*model.Step):
			written = other
		}
	}
	mockStore.On("StepListFromWorkflowFind", workflow).Return(steps, nil).Maybe()
	mockStore.EXPECT().WorkflowBuiltCommit(int64(30), 0, mock.Anything, mock.Anything).RunAndReturn(func(_ int64, _ int, commit string, first bool) error {
		assert.False(t, ended, "written before the step's end")
		write = &builtCommitWrite{commit, first}
		return storeErr
	}).Maybe()
	mockStore.EXPECT().StepReport(mock.Anything, mock.Anything).RunAndReturn(func(reported *model.Step, _ model.StatusValue) (bool, error) {
		ended = true
		assert.Equal(t, state.GetImageDigest(), reported.ImageDigest)
		written(reported)
		return true, nil
	}).Maybe()

	state.StepUuid, state.Started = "step-uuid-123", 100
	srv := &WoodpeckerServer{peer: newTestRPC(t, mockStore, nil)}
	_, err = srv.Update(context.WithValue(t.Context(), agentIDKey, int64(1)), &proto.UpdateRequest{Id: "30", State: state})
	return write, ended, err
}

// The commit a clone step reports, on the wire, is written to its workflow.
func TestUpdateStoresBuiltCommit(t *testing.T) {
	const (
		clone   = model.StepTypeClone
		running = model.StatusRunning
	)
	sha := strings.Repeat("a", 40)
	for name, c := range map[string]struct {
		stepType model.StepType
		step     model.StatusValue
		state    *proto.StepState
		want     *builtCommitWrite
	}{
		"a clone":                       {clone, running, &proto.StepState{Exited: true, BuiltCommit: sha}, &builtCommitWrite{sha, true}},
		"not told":                      {clone, running, &proto.StepState{Exited: true}, &builtCommitWrite{"", true}},
		"unknown":                       {clone, running, &proto.StepState{Exited: true, BuiltCommit: "unknown"}, &builtCommitWrite{model.BuiltCommitUnknown, true}},
		"not a commit":                  {clone, running, &proto.StepState{Exited: true, BuiltCommit: "main"}, &builtCommitWrite{model.BuiltCommitUnknown, true}},
		"ended before":                  {clone, model.StatusSuccess, &proto.StepState{Exited: true, BuiltCommit: sha}, &builtCommitWrite{sha, false}},
		"the clone starts":              {clone, model.StatusPending, &proto.StepState{BuiltCommit: sha}, nil},
		"the clone erred":               {clone, running, &proto.StepState{Exited: true, Error: "lost"}, nil},
		"the clone erred, ended before": {clone, model.StatusSuccess, &proto.StepState{Exited: true, Error: "lost"}, nil},
		"the clone left another":        {clone, running, &proto.StepState{Exited: true, Error: "the code is another", BuiltCommit: sha}, &builtCommitWrite{sha, true}},
		"the clone left none told":      {clone, running, &proto.StepState{Exited: true, Error: "the code is another", BuiltCommit: "unknown"}, &builtCommitWrite{model.BuiltCommitUnknown, true}},
		"canceled":                      {clone, running, &proto.StepState{Exited: true, Canceled: true}, nil},
		"canceled, ended before":        {clone, model.StatusSuccess, &proto.StepState{Exited: true, Canceled: true}, nil},
		"the clone failed":              {clone, running, &proto.StepState{Exited: true, ExitCode: 1}, nil},
		"not a clone":                   {model.StepTypeCommands, running, &proto.StepState{Exited: true, BuiltCommit: sha}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := updateStep(t, c.stepType, c.step, c.state, nil)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

// The store away for a while: the agent is to report again, and the step has
// not ended meanwhile. Another error does not hold the workflow up.
func TestUpdateBuiltCommitNotStored(t *testing.T) {
	report := func(storeErr error) (bool, error) {
		_, ended, err := updateStep(t, model.StepTypeClone, model.StatusRunning,
			&proto.StepState{Exited: true, BuiltCommit: strings.Repeat("a", 40)}, storeErr)
		return ended, err
	}
	ended, err := report(types.ErrDatabaseLocked)
	require.ErrorIs(t, err, types.ErrDatabaseLocked)
	assert.False(t, ended)

	ended, err = report(errors.New("no such column"))
	require.NoError(t, err)
	assert.True(t, ended)
}

// The report of a clone lost for good, a step after it tells that it had
// ended: the commit reported now is not known to be that step's.
func TestUpdateBuiltCommitReportLost(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for name, c := range map[string]struct {
		other *model.Step
		first bool
	}{
		"a later step ended":       {&model.Step{PID: 4, State: model.StatusSuccess, Started: 50}, false},
		"a later step runs":        {&model.Step{PID: 4, State: model.StatusRunning, Started: 50}, false},
		"a later step waits":       {&model.Step{PID: 4, State: model.StatusPending}, true},
		"a later step was skipped": {&model.Step{PID: 4, State: model.StatusSkipped}, true},
		"a checkout before it":     {&model.Step{PID: 2, State: model.StatusSuccess, Started: 50}, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := updateStep(t, model.StepTypeClone, model.StatusRunning,
				&proto.StepState{Exited: true, BuiltCommit: sha}, nil, c.other)
			require.NoError(t, err)
			assert.Equal(t, &builtCommitWrite{sha, c.first}, got)
		})
	}
}

// The digest of the image, on the wire, is written with the end of the step.
func TestUpdateStoresImageDigest(t *testing.T) {
	_, ended, err := updateStep(t, model.StepTypeCommands, model.StatusRunning,
		&proto.StepState{Exited: true, ExitCode: 1, ImageDigest: "sha256:" + strings.Repeat("a", 64)}, nil)
	require.NoError(t, err)
	assert.True(t, ended)
}

// How the commands of a step ended and its after goes, on the wire, is written.
func TestUpdateStoresAfter(t *testing.T) {
	want := rpc.AfterState{
		CommandsStatus: "failure", CommandsExitCode: 3, CommandsError: "e", CommandsFinished: 9,
		Status: "timeout", Started: 10, Finished: 20, ExitCode: 124, Error: "late", LogFrom: 7,
	}
	got := new(rpc.AfterState)
	_, _, err := updateStep(t, model.StepTypeCommands, model.StatusRunning, &proto.StepState{Exited: true, ExitCode: 3, After: &proto.AfterState{
		CommandsStatus: want.CommandsStatus, CommandsExitCode: 3, CommandsError: want.CommandsError, CommandsFinished: want.CommandsFinished,
		Status: want.Status, Started: want.Started, Finished: want.Finished, ExitCode: 124, Error: want.Error, LogFrom: 7,
	}}, nil, func(step *model.Step) {
		a := step.After
		*got = rpc.AfterState{
			CommandsStatus: string(a.CommandsState), CommandsExitCode: a.CommandsExitCode, CommandsError: a.CommandsError, CommandsFinished: a.CommandsFinished,
			Status: string(a.State), Started: a.Started, Finished: a.Finished, ExitCode: a.ExitCode, Error: a.Error, LogFrom: a.LogFrom,
		}
	})
	require.NoError(t, err)
	assert.Equal(t, want, *got)
}
