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

package router

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
)

// The link of a file opened in a browser without a login leads to a page to
// log in from; a program gets an error, as from the other routes of outputs.
func TestOutputFileRouteLogin(t *testing.T) {
	env := newBotRouterEnv(t)
	require.NoError(t, env.store.ForgeCreate(&model.Forge{Type: model.ForgeTypeGithub, URL: "https://github.com"}))
	output := fmt.Sprintf("/api/v2/steps/%d/outputs/logs", env.steps[env.mine.ID].ID)
	browser := func() http.Header { return http.Header{"Accept": {"text/html,*/*;q=0.8"}} }

	w := env.do(http.MethodGet, output+"/files/a.log", browser())
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, w.Body.String(), "/authorize?")

	for path, header := range map[string]http.Header{output + "/files/a.log": {"Accept": {"*/*"}}, output: browser()} {
		w = env.do(http.MethodGet, path, header)
		assert.Equal(t, http.StatusUnauthorized, w.Code, path)
		assert.Contains(t, w.Header().Get("Content-Type"), "json", path)
	}

	// with a login the browser is told what became of it
	header := sessionAuth(t, env.owner)
	header.Set("Accept", "text/html")
	w = env.do(http.MethodGet, output+"/files/a.log", header)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "the step declares no output of the name")
}

// ci_explain tells of the files of the attempt that is now, not of those an
// earlier one kept: their address needs its number.
func TestMCPExplainOutputs(t *testing.T) {
	env := newBotRouterEnv(t)
	secret := env.token(t, allScopes)
	step := env.steps[env.mine.ID]
	explain := func() string {
		text, isError := env.mcpTool(t, "/api/v2/mcp", secret, "ci_explain", fmt.Sprintf(`{"step":%d}`, step.ID))
		require.False(t, isError, text)
		return text
	}
	keep := func(attempt int, name string) {
		t.Helper()
		require.NoError(t, env.store.OutputsDeclare([]*model.StepOutput{{
			PipelineID: step.PipelineID, StepID: step.ID, Attempt: attempt, Name: name, When: "failure", State: model.OutputPending, Keep: 3600, Created: 1,
		}}))
		blob := &model.Blob{Key: name, SHA256: name, Size: 10, RepoID: env.mine.ID, StoreID: "s", StepID: step.ID, Attempt: attempt, State: model.BlobStored}
		require.NoError(t, env.store.BlobsCreate([]*model.Blob{blob}, model.BlobLimit{Files: 10, Size: 100}))
		missing, err := env.store.OutputsPublish(t.Context(), model.BlobScope{StoreID: "s", RepoID: env.mine.ID, StepID: step.ID, Attempt: attempt}, step.ID, attempt,
			[]*model.OutputResult{{Name: name, State: model.OutputKept, Digest: "d", Files: []model.OutputFile{{Path: "a/" + name + ".1", SHA256: name, Size: 10, Mode: 0o600}}}}, time.Now().Unix())
		require.NoError(t, err)
		require.Empty(t, missing)
	}
	keep(1, "cores")
	assert.Contains(t, explain(), fmt.Sprintf("kept | cores, 1 file, 10 B: GET /api/v2/steps/%d/outputs/cores/files/a/cores.1", step.ID))

	workflows, err := env.store.WorkflowGetTree(env.pipelines[env.mine.ID])
	require.NoError(t, err)
	workflows[0].State = model.StatusRunning
	require.NoError(t, env.store.WorkflowUpdate(workflows[0]))
	_, err = env.store.WorkflowAttemptEnd(workflows[0].ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	assert.NotContains(t, explain(), "kept |")
	keep(2, "traces")
	text := explain()
	assert.Contains(t, text, fmt.Sprintf("GET /api/v2/steps/%d/outputs/traces/files/a/traces.1", step.ID))
	assert.NotContains(t, text, "cores")

	log := func(file string) (string, bool) {
		return env.mcpTool(t, "/api/v2/mcp", secret, "ci_log", fmt.Sprintf(`{"step":%d,"file":%q}`, step.ID, file))
	}
	text, isError := log("traces/a/")
	assert.False(t, isError, text)
	assert.Contains(t, text, "| a/traces.1 · 10 B")
	text, isError = log("traces/a/none")
	assert.True(t, isError)
	assert.Contains(t, text, "not_found: output traces has no such file")
	text, isError = log("traces")
	assert.True(t, isError)
	assert.Contains(t, text, "unavailable: the server keeps no outputs")
}

// The outputs of a public repo are read without a login only if the server is
// set so.
func TestOutputRoutesPublic(t *testing.T) {
	for _, public := range []bool{false, true} {
		env := newBotRouterEnv(t)
		dir, err := file.New(t.TempDir())
		require.NoError(t, err)
		t.Cleanup(func() { dir.Close() })
		server.Config.Services.Outputs, err = outputs.New(env.store, env.store, dir, outputs.Options{MaxStep: 1, MaxFile: 1, MaxFiles: 1, Keep: time.Hour, ReadTimeout: time.Second})
		require.NoError(t, err)
		server.Config.Server.PublicOutputs = public
		env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })
		env.mine.ForgeVisibility = model.VisibilityPublic
		require.NoError(t, env.store.UpdateRepo(env.mine))

		step := env.steps[env.mine.ID]
		require.NoError(t, env.store.OutputsDeclare([]*model.StepOutput{{
			PipelineID: step.PipelineID, StepID: step.ID, Attempt: 1, Name: "logs", State: model.OutputPending, Keep: 3600, Created: 1,
		}}))
		id, err := blob.ID(t.Context(), dir)
		require.NoError(t, err)
		written, err := dir.Put(t.Context(), "outputs/1", strings.NewReader("a line\n"), 7, blob.PutOptions{})
		require.NoError(t, err)
		require.NoError(t, env.store.BlobsCreate([]*model.Blob{{
			Key: "outputs/1", SHA256: written.SHA256, Size: 7, RepoID: env.mine.ID, StoreID: id, StepID: step.ID, Attempt: 1, State: model.BlobStored,
		}}, model.BlobLimit{Files: 10, Size: 100}))
		_, err = env.store.OutputsPublish(t.Context(), model.BlobScope{StoreID: id, RepoID: env.mine.ID, StepID: step.ID, Attempt: 1}, step.ID, 1,
			[]*model.OutputResult{{Name: "logs", State: model.OutputKept, Digest: "d", Files: []model.OutputFile{{Path: "a.log", SHA256: written.SHA256, Size: 7, Mode: 0o600}}}}, time.Now().Unix())
		require.NoError(t, err)

		of := fmt.Sprintf("/api/v2/steps/%d/outputs", step.ID)
		for _, path := range []string{fmt.Sprintf("/api/v2/pipelines/%d/outputs", step.PipelineID), of, of + "/logs", of + "/logs/files/a.log", of + "/logs/text/a.log"} {
			want := http.StatusUnauthorized
			if public {
				want = http.StatusOK
			}
			assert.Equal(t, want, env.do(http.MethodGet, path, http.Header{}).Code, "%s, public %t", path, public)
			assert.Equal(t, http.StatusOK, env.do(http.MethodGet, path, sessionAuth(t, env.owner)).Code, path)
		}
	}
}
