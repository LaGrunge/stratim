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

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func TestStepInputsV2(t *testing.T) {
	env := newOutputsV2Env(t, false)
	for _, step := range []*model.Step{env.mine, env.theirs} {
		_, err := env.store.InputsKeep(t.Context(), step.ID, step.Attempt, []*model.StepInput{
			{PipelineID: step.PipelineID, StepID: step.ID, Name: "packages", State: model.InputFailed, Reason: "expired", FromWorkflow: "pkg", FromStep: "build", Created: 1},
			{PipelineID: step.PipelineID, StepID: step.ID, Position: 1, Name: "logs", State: model.InputDelivered, FromWorkflow: "test", FromStep: "unit", Created: 1},
		})
		require.NoError(t, err)
	}
	status, body := env.get(t, fmt.Sprintf("steps/%d/inputs", env.mine.ID), true)
	require.Equal(t, http.StatusOK, status, body)
	var page view.InputsPage
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	require.Len(t, page.Inputs, 2)
	assert.Equal(t, "expired", page.Inputs[0].Reason)
	assert.Equal(t, view.InputFrom{Workflow: "test", Step: "unit"}, page.Inputs[1].From)

	status, body = env.get(t, fmt.Sprintf("steps/%d/inputs", env.open.ID), true)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"inputs": []}`, body)
	for path, want := range map[string]int{
		fmt.Sprintf("steps/%d/inputs", env.theirs.ID): http.StatusNotFound, "steps/999/inputs": http.StatusNotFound, "steps/x/inputs": http.StatusBadRequest,
	} {
		status, _ := env.get(t, path, true)
		assert.Equal(t, want, status, path)
	}
	status, _ = env.get(t, fmt.Sprintf("steps/%d/inputs", env.mine.ID), false)
	assert.Equal(t, http.StatusUnauthorized, status)
}
