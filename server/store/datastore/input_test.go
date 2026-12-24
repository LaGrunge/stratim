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

package datastore

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func inputAt(step *model.Step, position int, name string, state model.InputState) *model.StepInput {
	return &model.StepInput{PipelineID: step.PipelineID, StepID: step.ID, Position: position, Name: name, State: state, OutputID: int64(10 + position), Created: 1, Updated: 1}
}

func inputStates(t *testing.T, s *storage, stepID int64) map[string]model.InputState {
	t.Helper()
	rows, err := s.InputsOfStep(stepID)
	require.NoError(t, err)
	states := make(map[string]model.InputState)
	for i, in := range rows {
		if i > 0 {
			assert.Greater(t, in.Position, rows[i-1].Position)
		}
		states[in.Name] = in.State
	}
	return states
}

// What was found first stays: asked again, or by two calls at once, a step gets
// the same inputs.
func TestInputsKeepAndSettle(t *testing.T) {
	env := newOutputEnv(t)
	keep := func(name string) ([]*model.StepInput, error) {
		return env.InputsKeep(t.Context(), env.step.ID, 1, []*model.StepInput{
			inputAt(env.step, 1, name+"1", model.InputPending), inputAt(env.step, 0, name+"0", model.InputPending),
		})
	}
	first, err := keep("a")
	require.NoError(t, err)
	require.Len(t, first, 2)
	assert.Equal(t, "a0", first[0].Name)
	assert.NotZero(t, first[1].ID)
	again, err := keep("b")
	require.NoError(t, err)
	assert.Equal(t, first, again)

	done := []*model.InputResult{{Position: 0, State: model.InputDelivered, TookMS: 7}, {Position: 1, State: model.InputFailed, Reason: "no room"}}
	require.NoError(t, env.InputsSettle(t.Context(), env.step.ID, 1, done, 50))
	require.NoError(t, env.InputsSettle(t.Context(), env.step.ID, 1, []*model.InputResult{{Position: 0, State: model.InputFailed}}, 60), "the first told stays")
	rows, err := env.InputsOfPipeline(env.step.PipelineID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, model.InputDelivered, rows[0].State)
	assert.EqualValues(t, 7, rows[0].TookMS)
	assert.EqualValues(t, 50, rows[0].Updated)
	assert.Equal(t, "no room", rows[1].Reason)

	err = env.InputsSettle(t.Context(), env.step.ID, 1, []*model.InputResult{{Position: 5, State: model.InputDelivered}}, 70)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = env.InputsKeep(t.Context(), env.step.ID, 2, nil)
	assert.ErrorIs(t, err, types.ErrStepAttemptOver)
	assert.ErrorIs(t, env.InputsSettle(t.Context(), env.step.ID, 2, done, 70), types.ErrStepAttemptOver)
	_, err = env.OutputGet(999)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// One waited for is as it is found later, in its place.
func TestInputsKeepWaiting(t *testing.T) {
	env := newOutputEnv(t)
	first, err := env.InputsKeep(t.Context(), env.step.ID, 1, []*model.StepInput{inputAt(env.step, 0, "a", model.InputWaiting), inputAt(env.step, 1, "b", model.InputPending)})
	require.NoError(t, err)
	id := first[0].ID
	found := inputAt(env.step, 0, "a", model.InputPending)
	found.Digest, found.Created = "d", 9
	again, err := env.InputsKeep(t.Context(), env.step.ID, 1, []*model.StepInput{found, inputAt(env.step, 1, "c", model.InputPending)})
	require.NoError(t, err)
	rows, err := env.InputsOfStep(env.step.ID)
	require.NoError(t, err)
	assert.Equal(t, rows, again)
	require.Len(t, rows, 2)
	assert.Equal(t, []any{id, "d", int64(1), model.InputPending}, []any{rows[0].ID, rows[0].Digest, rows[0].Created, rows[0].State})
	assert.Equal(t, "b", rows[1].Name)
}

func TestInputsKeepAtOnce(t *testing.T) {
	env := newOutputEnv(t)
	var calls []func()
	got := make([][]*model.StepInput, 4)
	for i := range got {
		calls = append(calls, func() {
			var err error
			got[i], err = env.InputsKeep(t.Context(), env.step.ID, 1, []*model.StepInput{inputAt(env.step, 0, fmt.Sprint("by", i), model.InputPending)})
			assert.NoError(t, err)
		})
	}
	atOnce(calls...)
	for _, inputs := range got {
		require.Len(t, inputs, 1)
		assert.Equal(t, got[0][0].Name, inputs[0].Name)
	}
}

// The next attempt of a step has the files the one before had, but for those its
// own workflow makes again and those that failed.
func TestInputsOfTheNextAttempt(t *testing.T) {
	s := attemptServers(t)[0]
	workflow := attemptGiven(t, s, 2)
	step := workflow.Children[1]
	own := inputAt(step, 3, "own", model.InputPending)
	own.FromStepID = workflow.Children[0].ID
	delivered := inputAt(step, 0, "delivered", model.InputPending)
	delivered.Reason = "its output left out a link"
	_, err := s.InputsKeep(t.Context(), step.ID, 1, []*model.StepInput{
		delivered, inputAt(step, 1, "failed", model.InputFailed), own, inputAt(step, 4, "waiting", model.InputWaiting), inputAt(step, 5, "absent", model.InputAbsent),
	})
	require.NoError(t, err)
	require.NoError(t, s.InputsSettle(t.Context(), step.ID, 1, []*model.InputResult{{Position: 0, State: model.InputDelivered, TookMS: 9}}, 5))
	rows, err := s.InputsOfStep(step.ID)
	require.NoError(t, err)
	assert.Equal(t, "its output left out a link", rows[0].Reason, "it stays though the files are there")
	_, err = s.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	assert.Equal(t, map[string]model.InputState{"delivered": model.InputPending}, inputStates(t, s, step.ID))
	rows, err = s.InputsOfStep(step.ID)
	require.NoError(t, err)
	assert.Equal(t, "its output left out a link", rows[0].Reason)
	assert.EqualValues(t, 10, rows[0].OutputID)
	assert.Zero(t, rows[0].TookMS)
}

func TestDeletePipelineDeletesItsInputs(t *testing.T) {
	env := newOutputEnv(t)
	other := &model.Pipeline{RepoID: 1, Number: 2}
	_, err := env.engine.Insert(other)
	require.NoError(t, err)
	stays := env.addStep(other.ID, 2)
	for _, step := range []*model.Step{env.step, stays} {
		_, err := env.InputsKeep(t.Context(), step.ID, 1, []*model.StepInput{inputAt(step, 0, "p", model.InputPending)})
		require.NoError(t, err)
	}
	pipeline, err := env.GetPipeline(env.step.PipelineID)
	require.NoError(t, err)
	require.NoError(t, env.DeletePipeline(pipeline))
	assert.Empty(t, inputStates(t, env.storage, env.step.ID))
	assert.Len(t, inputStates(t, env.storage, stays.ID), 1)
}

func TestAgentsOf(t *testing.T) {
	s, closer := newTestStore(t, new(model.Agent))
	defer closer()
	for _, a := range []*model.Agent{
		{Name: "a", Token: "a", OrgID: model.IDNotSet, LastContact: 99, NoSchedule: true},
		{Name: "b", Token: "b", OrgID: 3, LastContact: 100, Capabilities: []string{"inputs"}, Capacity: 2, ProtoVersion: proto.Version},
		{Name: "c", Token: "c", OrgID: 4, LastContact: 100},
	} {
		require.NoError(t, s.AgentCreate(a))
	}
	agents, err := s.AgentsOf(3)
	require.NoError(t, err)
	require.Len(t, agents, 2)
	assert.Equal(t, "b", agents[0].Name)
	assert.Equal(t, []string{"inputs"}, agents[0].Capabilities)
	assert.EqualValues(t, 2, agents[0].Capacity)
	assert.EqualValues(t, 100, agents[0].LastContact)
	assert.NotZero(t, agents[0].Created)
	assert.Empty(t, agents[0].Token)
	assert.True(t, agents[1].NoSchedule)
	assert.False(t, agents[0].Outdated)
	assert.True(t, agents[1].Outdated)
}
