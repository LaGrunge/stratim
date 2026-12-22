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

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func TestTestsV2(t *testing.T) {
	env := newStepsV2Env(t)
	step := env.mine
	require.NoError(t, errOf(env.store.StepTestsSave(t.Context(), step.ID, 1,
		[]*model.StepTests{{PipelineID: step.PipelineID, RepoID: env.mineRepo.ID, Framework: "mtr", Total: 5, Passed: 3, Failed: 2}},
		[]*model.TestResult{
			{PipelineID: step.PipelineID, RepoID: env.mineRepo.ID, Name: "main.a", Status: model.TestFailed, Line: 3, Framework: "mtr"},
			{PipelineID: step.PipelineID, RepoID: env.mineRepo.ID, Name: "main.b", Status: model.TestFailed, Line: 9, Framework: "mtr"},
		})))

	for _, path := range []string{
		fmt.Sprintf("pipelines/%d/tests?limit=1", step.PipelineID),
		fmt.Sprintf("steps/%d/tests?limit=1", step.ID),
	} {
		code, body := env.get(t, path, true)
		require.Equal(t, http.StatusOK, code, body)
		var page view.TestsPage
		require.NoError(t, json.Unmarshal([]byte(body), &page))
		assert.Equal(t, 2, page.Total.Failed, path)
		require.Len(t, page.Results, 1, path)
		assert.Equal(t, "main.a", page.Results[0].Name)
		assert.True(t, page.More, path)
	}

	for _, q := range []string{"limit=0", "limit=-1", "limit=abc", "status=passed", "status=failed,"} {
		code, body := env.get(t, fmt.Sprintf("steps/%d/tests?%s", step.ID, q), true)
		assert.Equal(t, http.StatusBadRequest, code, q)
		assert.Contains(t, body, `"code":"invalid_request"`, q)
	}
	for _, path := range []string{"pipelines/0/tests", "pipelines/abc/tests", "steps/abc/tests"} {
		code, _ := env.get(t, path, true)
		assert.Equal(t, http.StatusBadRequest, code, path)
	}
	// the history of a test, the step's run the first
	code, body := env.get(t, fmt.Sprintf("steps/%d/tests/history?name=main.a", step.ID), true)
	require.Equal(t, http.StatusOK, code, body)
	var history view.TestHistoryPage
	require.NoError(t, json.Unmarshal([]byte(body), &history))
	assert.Equal(t, "mtr", history.Framework)
	require.Len(t, history.Runs, 1)
	assert.Equal(t, view.TestRunSummary{
		StepID: step.ID, PipelineID: step.PipelineID, Number: history.Runs[0].Number,
		Status: "failed", Line: 3, Created: history.Runs[0].Created,
	}, history.Runs[0])
	code, body = env.get(t, fmt.Sprintf("steps/%d/tests/history?name=main.zz", step.ID), true)
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, `"status":"passed"`, "read, and not among those that did not pass")
	code, body = env.get(t, fmt.Sprintf("steps/%d/tests/history?name=main.a&framework=gtest", step.ID), true)
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, fmt.Sprintf(`{"step_id":%d,"pipeline_id":%d,"repo_id":%d,"name":"main.a","framework":"gtest","runs":[]}`,
		step.ID, step.PipelineID, env.mineRepo.ID), body, "no tests of the framework in the step")
	code, body = env.get(t, fmt.Sprintf("steps/%d/tests/history?name=%s&limit=101", step.ID, strings.Repeat("a", 255)), true)
	require.Equal(t, http.StatusOK, code, "a name of 255 bytes, a limit past the most")
	assert.Contains(t, body, `"status":"passed"`)
	for _, q := range []string{
		"", "name=", "name=main.a&limit=0", "name=main.a&limit=-1", "name=main.a&limit=x",
		"name=main.a&limit=99999999999999999999", "name=" + strings.Repeat("a", 256),
		"name=main.a&framework=" + strings.Repeat("f", 21),
	} {
		code, _ = env.get(t, fmt.Sprintf("steps/%d/tests/history?%s", step.ID, q), true)
		assert.Equal(t, http.StatusBadRequest, code, q)
	}
	code, _ = env.get(t, fmt.Sprintf("steps/%d/tests/history?name=x", env.theirs.ID), true)
	assert.Equal(t, http.StatusNotFound, code)

	code, _ = env.get(t, fmt.Sprintf("steps/%d/tests", env.theirs.ID), true)
	assert.Equal(t, http.StatusNotFound, code, "a repo the user may not read")
	code, _ = env.get(t, fmt.Sprintf("steps/%d/tests", step.ID), false)
	assert.Equal(t, http.StatusUnauthorized, code)
}

// errOf is the error of a call that also tells whether it wrote.
func errOf(_ bool, err error) error { return err }
