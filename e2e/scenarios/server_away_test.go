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
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
)

// serverAway is how long the server stays away: STRATIM_E2E_SERVER_AWAY,
// minutes on CI's longer job, or 40 s.
func serverAway(t *testing.T) time.Duration {
	t.Helper()
	away := 40 * time.Second
	if v := os.Getenv("STRATIM_E2E_SERVER_AWAY"); v != "" {
		var err error
		away, err = time.ParseDuration(v)
		require.NoError(t, err, "STRATIM_E2E_SERVER_AWAY")
	}
	return away
}

const awayTickYAML = `
skip_clone: true

steps:
  - name: ticking
    image: dummy
    environment:
      SLEEP: '%s'
      TICK: '1s'
    commands:
      - echo ticking
  - name: after
    image: dummy
    commands:
      - echo after
`

// The server goes away for minutes while a step writes its log, the step
// ending meanwhile: the agent waits for it, and once it is back the
// pipeline succeeds, the step's log whole.
func TestServerAwayDuringStep(t *testing.T) {
	away := serverAway(t)
	// the step ends while the server is away: its end waits for its log
	sleep := away / 2
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: fmt.Appendf(nil, awayTickYAML, sleep)},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForStepRunning(t, env.Store, created.ID, "ticking")

	env.StopServer()
	time.Sleep(away)
	env.StartServerAgain(t)

	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 2*time.Minute)
	ticking := setup.WaitForStep(t, env.Store, finished, "ticking")
	assert.Equal(t, model.StatusSuccess, ticking.State)
	assert.Equal(t, model.StatusSuccess, setup.WaitForStep(t, env.Store, finished, "after").State)

	entries, err := env.Store.LogFind(t.Context(), ticking)
	require.NoError(t, err)
	var ticks []string
	for i, e := range entries {
		assert.Equal(t, i, e.Line, "lines in order, none missing")
		assert.False(t, strings.HasPrefix(string(e.Data), "[stratim]"), "no line lost: %s", e.Data)
		if strings.HasPrefix(string(e.Data), "tick ") {
			ticks = append(ticks, string(e.Data))
		}
	}
	require.Len(t, ticks, int(sleep/time.Second), "every tick reached the server")
	for i, tick := range ticks {
		assert.Equal(t, fmt.Sprintf("tick %d", i+1), tick)
	}
}

const outlastYAML = `
skip_clone: true

steps:
  - name: long
    image: dummy
    environment:
      SLEEP: '25s'
    commands:
      - echo longer than the agent waits for a server
`

// The server restarts, as on a deploy, while a workflow runs that has run for
// longer than its agent waits for a server it lost: the agent waits for the
// server from when it lost it, and the workflow goes on.
func TestServerRestartKeepsWorkflowOlderThanRetryTimeout(t *testing.T) {
	const retryTimeout = 10 * time.Second
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte(outlastYAML)},
	})
	agent := setup.StartAgent(t, env.GRPCAddr, setup.WithRetryTimeout(retryTimeout))
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForStepRunning(t, env.Store, created.ID, "long")

	time.Sleep(retryTimeout + 2*time.Second)
	env.RestartServer(t)

	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, time.Minute)
	assert.Equal(t, model.StatusSuccess, setup.WaitForStep(t, env.Store, finished, "long").State)
}

const doneYAML = `
skip_clone: true

steps:
  - name: build
    image: dummy
    environment:
      SLEEP: '2s'
    commands:
      - echo building
`

// The database fails as the agent reports its workflow done: the agent
// tries again, and the workflow's and the pipeline's end reach the store,
// the workflow run once.
func TestDoneSurvivesStoreError(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte(doneYAML)},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForStepRunning(t, env.Store, created.ID, "build")
	env.FailWorkflowFinish(3, mysql.ErrInvalidConn)

	// well before the lease of a workflow not reported done expires, which
	// would run it again
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)
	assert.Equal(t, 3, env.WorkflowFinishFailed(), "the agent tried until the store took it")
	workflows := setup.WaitForWorkflowsDone(t, env.Store, finished)
	require.Len(t, workflows, 1)
	assert.Equal(t, model.StatusSuccess, workflows[0].State)
	build := setup.WaitForStep(t, env.Store, finished, "build")
	entries, err := env.Store.LogFind(t.Context(), build)
	require.NoError(t, err)
	runs := 0
	for _, e := range entries {
		if strings.HasPrefix(string(e.Data), "StepName: build") {
			runs++
		}
	}
	assert.Equal(t, 1, runs, "the workflow ran once")
}

// The handler of an agent's report that its workflow is done panics once the end
// is written: the report made again does what is left, the status on the forge too.
func TestDoneSurvivesAPanic(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte(doneYAML)},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForStepRunning(t, env.Store, created.ID, "build")
	env.PanicAfterWorkflowFinish()

	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)
	workflows := setup.WaitForWorkflowsDone(t, env.Store, finished)
	require.Len(t, workflows, 1)
	env.Statuses.WaitForLast(t, workflows[0].ID, model.StatusSuccess, 10*time.Second)
}

// The database fails as the agent reports a step's end: the agent tries
// again, and the end is told as it was. An end the store never took is not
// told to have been a success.
func TestStepEndSurvivesStoreError(t *testing.T) {
	for name, tt := range map[string]struct {
		failure  string
		err      error
		fails    int
		pipeline model.StatusValue
		step     model.StatusValue
	}{
		"for a while":                      {"fail", mysql.ErrInvalidConn, 3, model.StatusSuccess, model.StatusSuccess},
		"for good":                         {"fail", errors.New("no such column"), 1, model.StatusKilled, model.StatusKilled},
		"for good, of a step that cancels": {"cancel", errors.New("no such column"), 1, model.StatusKilled, model.StatusKilled},
	} {
		t.Run(name, func(t *testing.T) {
			env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
				{Name: ".woodpecker.yaml", Data: []byte(doneYAML + "    failure: " + tt.failure + "\n")},
			})
			agent := setup.StartAgent(t, env.GRPCAddr)
			setup.WaitForAgentRegistered(t, env.Store, agent)

			created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
			require.NoError(t, err, "create pipeline")
			setup.WaitForStepRunning(t, env.Store, created.ID, "build")
			env.FailStepEnd(tt.fails, tt.err)

			finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, tt.pipeline, 30*time.Second)
			workflows := setup.WaitForWorkflowsDone(t, env.Store, finished)
			require.Len(t, workflows, 1)
			assert.Equal(t, tt.pipeline, workflows[0].State)
			assert.Equal(t, tt.step, setup.WaitForStep(t, env.Store, finished, "build").State)
		})
	}
}

// The cancel a failed step makes is written and the database goes away: told
// of the step's end again, the server stops the other workflows then, not
// when the sweep finds them.
func TestStepCancelSurvivesStoreError(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker/fails.yaml", Data: []byte(`
skip_clone: true

steps:
  - name: fails
    image: dummy
    failure: cancel
    environment:
      SLEEP: '3s'
      STEP_EXIT_CODE: '1'
    commands:
      - echo fails
`)},
		{Name: ".woodpecker/long.yaml", Data: []byte(`
skip_clone: true

steps:
  - name: long
    image: dummy
    environment:
      SLEEP: '120s'
    commands:
      - echo long
`)},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	setup.WaitForStepRunning(t, env.Store, created.ID, "long")
	env.LoseCancel(mysql.ErrInvalidConn)

	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusKilled, 30*time.Second)
	workflows := setup.WaitForWorkflowsDone(t, env.Store, finished)
	require.Len(t, workflows, 2)
	assert.Equal(t, model.StatusFailure, setup.WaitForStep(t, env.Store, finished, "fails").State)
	assert.Equal(t, model.StatusKilled, setup.WaitForStep(t, env.Store, finished, "long").State)
}

// The database fails as the agent reports a step skipped: told again, the skip
// leaves the pipeline a success.
func TestStepSkipSurvivesStoreError(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte(doneYAML + `
  - name: on-failure
    image: dummy
    commands:
      - echo on failure
    when:
      status: failure
`)},
	})
	env.FailStepSkip(mysql.ErrInvalidConn)
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")

	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)
	assert.Equal(t, model.StatusSkipped,
		setup.WaitForStepStatus(t, env.Store, finished, "on-failure", model.StatusSkipped, 30*time.Second).State)
}
