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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestStepGroups(t *testing.T) {
	env := newOutputEnv(t)
	step := env.step
	lines := func() string {
		t.Helper()
		got, err := env.StepGroupsFind(t.Context(), step.ID)
		require.NoError(t, err)
		if got == nil {
			return ""
		}
		return string(got.Lines)
	}
	save := func(attempt int, stepID int64, lines string) bool {
		t.Helper()
		saved, err := env.StepGroupsSave(t.Context(), attempt, &model.StepGroups{StepID: stepID, PipelineID: step.PipelineID, Lines: []byte(lines)})
		require.NoError(t, err)
		return saved
	}
	assert.Empty(t, lines())
	assert.True(t, save(step.Attempt, step.ID, "a"))
	assert.True(t, save(step.Attempt, step.ID, "b"), "read again")
	assert.Equal(t, "b", lines())
	assert.False(t, save(step.Attempt+1, step.ID, "c"), "of another attempt")
	assert.Equal(t, "b", lines())
	assert.True(t, save(1, 12345, "c"), "the step is gone")
	gone, err := env.StepGroupsFind(t.Context(), 12345)
	require.NoError(t, err)
	assert.Nil(t, gone)

	sess := env.engine.NewSession()
	defer sess.Close()
	require.NoError(t, env.stepsReset(sess, []*model.Step{step}, model.AttemptAgentLost))
	assert.Empty(t, lines(), "it runs again")
	assert.True(t, save(step.Attempt, step.ID, "d"))

	require.NoError(t, env.StepLogForget(t.Context(), step))
	assert.Empty(t, lines(), "they have text of the log")
	assert.True(t, save(step.Attempt, step.ID, "d"))
	assert.Empty(t, lines(), "read before the log was deleted")
}

func TestStepGroupsAreDeletedWithThePipeline(t *testing.T) {
	env := newOutputEnv(t)
	_, err := env.StepGroupsSave(t.Context(), env.step.Attempt, &model.StepGroups{StepID: env.step.ID, PipelineID: env.step.PipelineID, Lines: []byte("a")})
	require.NoError(t, err)
	pipeline, err := env.GetPipeline(env.step.PipelineID)
	require.NoError(t, err)
	require.NoError(t, env.DeletePipeline(pipeline))
	got, err := env.StepGroupsFind(t.Context(), env.step.ID)
	require.NoError(t, err)
	assert.Nil(t, got)
}
