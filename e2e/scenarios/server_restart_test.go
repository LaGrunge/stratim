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

package scenarios

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

var restartBuildYAML = []byte(`
skip_clone: true

steps:
  - name: build
    image: dummy
    environment:
      SLEEP: '4s'
    commands:
      - echo building
`)

var restartTestYAML = []byte(`
skip_clone: true

depends_on:
  - build

steps:
  - name: test
    image: dummy
    commands:
      - echo testing the build
`)

// The server restarts, as on a deploy, while a workflow runs that another
// depends on: the dependent starts only once the dependency finished, its
// agent reporting it done to the restarted server.
func TestServerRestartKeepsWorkflowOrder(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker/build.yaml", Data: restartBuildYAML},
		{Name: ".woodpecker/test.yaml", Data: restartTestYAML},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForStepRunning(t, env.Store, created.ID, "build")

	env.RestartServer(t)

	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	require.Equal(t, model.StatusSuccess, finished.Status)
	build := setup.WaitForStep(t, env.Store, finished, "build")
	test := setup.WaitForStep(t, env.Store, finished, "test")
	require.NotZero(t, build.Finished)
	require.NotZero(t, test.Started)
	assert.GreaterOrEqualf(t, test.Started, build.Finished,
		"test started at %d, build finished at %d: the dependent ran before its dependency after the restart",
		test.Started, build.Finished)
	assert.Equal(t, model.StatusSuccess, build.State)
	assert.Equal(t, model.StatusSuccess, test.State)
}

var restartLongYAML = []byte(`
skip_clone: true

steps:
  - name: long-running
    image: dummy
    environment:
      SLEEP: '60s'
    commands:
      - echo a long job
`)

// After a restart, a cancel reaches the agent of a workflow running: it
// stops it and reports it done, long before the workflow would end.
func TestServerRestartThenCancel(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: restartLongYAML},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForStepRunning(t, env.Store, created.ID, "long-running")

	env.RestartServer(t)
	setup.WaitForWorkersReady(t, env.Queue, 1) // the agent is back

	forge, err := env.Manager.ForgeByID(env.Fixtures.Forge.ID)
	require.NoError(t, err, "resolve forge")
	running, err := env.Store.GetPipeline(created.ID)
	require.NoError(t, err)
	canceledAt := time.Now()
	require.NoError(t, pipeline.Cancel(t.Context(), forge, env.Store, env.WorkflowEnd, env.Fixtures.Repo, env.Fixtures.Owner, running, nil))

	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusKilled, finished.Status)
	workflows := setup.WaitForWorkflowsDone(t, env.Store, finished)
	require.Len(t, workflows, 1)
	// the server alone ends the workflow killed too; only its agent, told,
	// stops the step, which exits as canceled
	require.Eventually(t, func() bool {
		step := setup.WaitForStep(t, env.Store, finished, "long-running")
		return step.ExitCode == dummy.ExitCodeCanceled
	}, 20*time.Second, 100*time.Millisecond, "its agent stopped the step")
	step := setup.WaitForStep(t, env.Store, finished, "long-running")
	assert.Equal(t, model.StatusKilled, step.State)
	assert.Less(t, time.Since(canceledAt), 30*time.Second, "stopped long before the step ran out")
}

// The server stopped before all of a pipeline was in the queue: once it is back the
// pipeline ends with an error that tells to restart it, its commit statuses too, and
// what depends on the workflow that is missing does not run.
func TestServerRestartEndsWhatIsNotQueued(t *testing.T) {
	for _, tt := range []struct {
		name string
		lost []string
	}{
		{"all", []string{"build", "test"}},
		{"what the other depends on", []string{"build"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
				{Name: ".woodpecker/build.yaml", Data: restartBuildYAML},
				{Name: ".woodpecker/test.yaml", Data: restartTestYAML},
			})
			created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
			require.NoError(t, err, "create pipeline")
			env.StopServer()
			workflows, err := env.Store.WorkflowGetTree(created)
			require.NoError(t, err)
			for _, w := range workflows {
				if slices.Contains(tt.lost, w.Name) {
					require.NoError(t, env.Store.TaskDelete(fmt.Sprint(w.ID)))
				}
			}
			env.StartServerAgain(t)
			agent := setup.StartAgent(t, env.GRPCAddr)
			setup.WaitForAgentRegistered(t, env.Store, agent)

			finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusError, 30*time.Second)
			require.Len(t, finished.Errors, 1)
			assert.Equal(t, pipeline.ErrNotStarted.Error(), finished.Errors[0].Message)
			for _, w := range setup.WaitForWorkflowsDone(t, env.Store, finished) {
				assert.Equal(t, model.StatusError, w.State, w.Name)
				assert.Zero(t, w.Started, w.Name)
				env.Statuses.WaitForLast(t, w.ID, w.State, 10*time.Second)
			}
		})
	}
}

// So does a restart of the failed workflows, over the API, also that of v1, and over MCP.
func TestServerRestartKeepsKeysOfFailedRestarts(t *testing.T) {
	env, created := startInputs(t, bySteps)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	overAPI := func() int64 {
		p, err := env.OwnerClient(t).PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{FailedOnly: true, IdempotencyKey: "e2e"})
		require.NoError(t, err)
		return p.ID
	}
	made := overAPI()
	require.Equal(t, model.StatusFailure, setup.WaitForPipeline(t, env.Store, made).Status)
	env.RestartServer(t)
	assert.Equal(t, made, overAPI())

	plan, err := env.OwnerClient(t).RestartPlan(first.ID, woodpecker.RestartPlanOptions{})
	require.NoError(t, err)
	overMCP := func() string {
		s := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(env.Fixtures.Repo, "", "")})
		return s.tool("ci_restart", map[string]any{"pipeline": first.ID, "plan_key": plan.Key})
	}
	var asked, id int64
	text := overMCP()
	_, err = fmt.Sscanf(text, "restarted the failed workflows of pipeline %d as pipeline %d", &asked, &id)
	require.NoError(t, err, text)
	setup.WaitForPipeline(t, env.Store, id)
	env.RestartServer(t)
	assert.Contains(t, overMCP(), fmt.Sprintf("already restarted pipeline %d as pipeline %d", first.ID, id))

	setup.WaitForPipeline(t, env.Store, id)
	overV1 := func() (int64, string) {
		target := fmt.Sprintf("%s/api/repos/%d/pipelines/%d/restart-failed", env.APIURL(t), env.Fixtures.Repo.ID, first.Number)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, target, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
		req.Header.Set("Idempotency-Key", "v1")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var p model.Pipeline
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&p))
		assert.True(t, p.PartialRestart)
		return p.ID, resp.Header.Get("Idempotent-Replayed")
	}
	last, replayed := overV1()
	assert.Empty(t, replayed)
	env.RestartServer(t)
	again, replayed := overV1()
	assert.Equal(t, last, again)
	assert.Equal(t, "true", replayed)
	count, err := env.Store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 4, count)
}

// A client that lost the answer of a restart, as on a deploy, sends it again with its
// key: the restarted server answers with the pipeline the first request made.
func TestServerRestartKeepsIdempotencyKeys(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: simpleSuccessYAML},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	env.AllowOwner(t, true)
	first, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForPipeline(t, env.Store, first.ID)

	again := func() int64 {
		t.Helper()
		p, err := env.OwnerClient(t).PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{IdempotencyKey: "e2e"})
		require.NoError(t, err)
		return p.ID
	}
	made := again()
	setup.WaitForPipeline(t, env.Store, made)
	env.RestartServer(t)
	assert.Equal(t, made, again())
	count, err := env.Store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
}
