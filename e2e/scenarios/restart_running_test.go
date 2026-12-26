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
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

// flaky fails at once unless the run gets FLAKY_EXIT=0; slow runs on for
// seconds, and fails with SLOW_EXIT=1.
var restartRunningFiles = []*forge_types.FileMeta{
	{Name: ".woodpecker/flaky.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: flaky
    image: dummy
    commands: [echo flaky]
    environment:
      STEP_EXIT_CODE: '${FLAKY_EXIT:-1}'
`)},
	{Name: ".woodpecker/slow.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: slow
    image: dummy
    commands: [echo slow]
    environment:
      SLEEP: 10s
      STEP_EXIT_CODE: '${SLOW_EXIT:-0}'
`)},
}

// afterBothFile depends on both.
var afterBothFile = &forge_types.FileMeta{Name: ".woodpecker/after.yaml", Data: []byte(`
skip_clone: true
depends_on: [flaky, slow]
steps:
  - name: after
    image: dummy
    commands: [echo after]
`)}

var flakyPasses = map[string]string{"FLAKY_EXIT": "0"}

// failedWhileRunning starts a pipeline and returns it once flaky failed and
// slow runs, on a server where a push cancels the previous pipelines.
func failedWhileRunning(t *testing.T, vars map[string]string, extra ...*forge_types.FileMeta) (*setup.ServerEnv, *model.Pipeline) {
	t.Helper()
	files := append([]*forge_types.FileMeta{}, extra...)
	for _, f := range restartRunningFiles {
		if !slices.ContainsFunc(extra, func(e *forge_types.FileMeta) bool { return e.Name == f.Name }) {
			files = append(files, f)
		}
	}
	env := setup.StartServer(t.Context(), t, files)
	agent := setup.StartAgent(t, env.GRPCAddr, setup.WithCapacity(4))
	setup.WaitForAgentRegistered(t, env.Store, agent)
	storetest.SetSettings(t, env.Store, env.Fixtures.Repo, model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventPush}))
	storetest.SetSettings(t, env.Store, env.Fixtures.Repo, model.CancelPreviousMain.Patch(true))
	require.NoError(t, env.Store.UpdateRepo(env.Fixtures.Repo))

	draft := env.DummyPipeline(model.EventPush)
	draft.AdditionalVariables = vars
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, draft)
	require.NoError(t, err)
	setup.WaitForStepRunning(t, env.Store, created.ID, "slow")
	require.Eventually(t, func() bool {
		return workflowStates(t, env, created)["flaky"] == model.StatusFailure
	}, 3*time.Second, 20*time.Millisecond, "flaky failed")
	return env, reload(t, env, created)
}

func reload(t *testing.T, env *setup.ServerEnv, p *model.Pipeline) *model.Pipeline {
	t.Helper()
	p, err := env.Store.GetPipeline(p.ID)
	require.NoError(t, err)
	return p
}

func restartFailed(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, vars map[string]string) (*model.Pipeline, error) {
	t.Helper()
	ctx := pipeline.InjectWorkflowEnd(t.Context(), env.WorkflowEnd)
	return pipeline.RestartFailed(ctx, env.Store, p, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{Envs: vars})
}

func workflowNamed(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, name string) *model.Workflow {
	t.Helper()
	workflows, err := env.Store.WorkflowGetTree(p)
	require.NoError(t, err)
	for _, w := range workflows {
		if w.Name == name {
			return w
		}
	}
	require.Fail(t, "no workflow", name)
	return nil
}

// TestRestartFailedWhileRunning: the failed workflow runs again at once, the
// one still running is neither stopped nor run twice, and the new pipeline
// ends with it, green.
func TestRestartFailedWhileRunning(t *testing.T) {
	env, original := failedWhileRunning(t, nil)
	require.Equal(t, model.StatusRunning, original.Status)
	slow := workflowNamed(t, env, original, "slow")

	restarted, err := restartFailed(t, env, original, flakyPasses)
	require.NoError(t, err)

	require.False(t, reload(t, env, restarted).ReusedWorkflows[0].State.IsDone(), "slow was taken over running")
	_, err = restartFailed(t, env, original, flakyPasses)
	require.ErrorIs(t, err, &pipeline.ErrConflict{}, "restarted already")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		fmt.Sprintf("%s/api/v2/pipelines/%d/restart", env.APIURL(t), original.ID), strings.NewReader(`{"failed_only":true}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
	req.Header.Set("Content-Type", "application/json")
	env.AllowOwner(t, true)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	require.Eventually(t, func() bool {
		return workflowStates(t, env, restarted)["flaky"] == model.StatusSuccess
	}, 3*time.Second, 20*time.Millisecond, "flaky passed")
	assert.Equal(t, model.StatusRunning, workflowNamed(t, env, original, "slow").State, "slow runs on")
	assert.Equal(t, model.StatusRunning, reload(t, env, restarted).Status, "not green before slow ended")
	assert.Equal(t, model.StatusRunning, reload(t, env, original).Status, "not canceled by the restart")

	finished := setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"flaky": model.StatusSuccess}, workflowStates(t, env, finished), "slow did not run twice")
	require.Len(t, finished.ReusedWorkflows, 1)
	assert.Equal(t, model.StatusSuccess, finished.ReusedWorkflows[0].State)
	ended := setup.WaitForPipeline(t, env.Store, original.ID)
	assert.Equal(t, model.StatusFailure, ended.Status)
	assert.Nil(t, ended.CancelInfo)

	env.Statuses.WaitForLast(t, slow.ID, model.StatusSuccess, 10*time.Second)
	env.Statuses.WaitForLast(t, workflowNamed(t, env, finished, "flaky").ID, model.StatusSuccess, 10*time.Second)
	// a start of the server does not send the failure over the success
	candidates, err := env.Store.ForgeStatusCandidates(0, 0, 100)
	require.NoError(t, err)
	for _, c := range candidates {
		assert.NotEqual(t, workflowNamed(t, env, original, "flaky").ID, c.WorkflowID)
	}
}

// TestRestartFailedWhileRunningThenFails: a workflow taken over that fails
// fails the new pipeline, whose failed workflows can be restarted in turn.
func TestRestartFailedWhileRunningThenFails(t *testing.T) {
	env, original := failedWhileRunning(t, map[string]string{"SLOW_EXIT": "1"})
	restarted, err := restartFailed(t, env, original, flakyPasses)
	require.NoError(t, err)
	failed := setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusFailure, 20*time.Second)

	again, err := restartFailed(t, env, failed, map[string]string{"SLOW_EXIT": "0"})
	require.NoError(t, err)
	finished := setup.WaitForPipelineStatus(t, env.Store, again.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"slow": model.StatusSuccess}, workflowStates(t, env, finished))
}

// TestRestartFailedWhileRunningDependent: a workflow that depends on both the
// failed and the running one does not pass unseen: the new pipeline is not
// green without it, says why, and one more restart runs it.
func TestRestartFailedWhileRunningDependent(t *testing.T) {
	env, original := failedWhileRunning(t, nil, afterBothFile)
	restarted, err := restartFailed(t, env, original, flakyPasses)
	require.NoError(t, err)
	failed := setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusFailure, 20*time.Second)
	waits := func(p *model.Pipeline) (told []string) {
		for _, e := range p.Errors {
			assert.True(t, e.IsWarning, e.Message)
			if e.Type == pipeline_errors.PipelineErrorTypeGeneric { // the others are of the config
				told = append(told, e.Message)
			}
		}
		return told
	}
	require.Len(t, waits(failed), 2)
	assert.Contains(t, waits(failed)[0], "still running in the pipeline restarted: after.")
	assert.Contains(t, waits(failed)[1], "ran with other variables than this restart has, and not run again: slow (FLAKY_EXIT).")

	again, err := restartFailed(t, env, failed, nil)
	require.NoError(t, err)
	finished := setup.WaitForPipelineStatus(t, env.Store, again.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"after": model.StatusSuccess}, workflowStates(t, env, finished))
	require.Len(t, waits(finished), 1, "the first warning is not carried over")
	assert.Contains(t, waits(finished)[0], "not run again: slow", "it ran without the variable all the same")
}

// TestRestartFailedWhileRunningCanceled: canceling the old pipeline ends the
// new one, not green; a new push cancels both.
func TestRestartFailedWhileRunningCanceled(t *testing.T) {
	t.Run("the old pipeline", func(t *testing.T) {
		env, original := failedWhileRunning(t, nil)
		restarted, err := restartFailed(t, env, original, flakyPasses)
		require.NoError(t, err)
		forge, err := env.Manager.ForgeByID(env.Fixtures.Forge.ID)
		require.NoError(t, err)
		require.NoError(t, pipeline.Cancel(t.Context(), forge, env.Store, env.WorkflowEnd, env.Fixtures.Repo, env.Fixtures.Owner,
			reload(t, env, original), &model.CancelInfo{CanceledByUser: "someone"}))
		setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusKilled, 20*time.Second)
	})
	t.Run("a new push", func(t *testing.T) {
		env, original := failedWhileRunning(t, nil)
		restarted, err := restartFailed(t, env, original, flakyPasses)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			return workflowStates(t, env, restarted)["flaky"] == model.StatusSuccess
		}, 3*time.Second, 20*time.Millisecond, "it only waits for slow")
		_, err = pipeline.Create(pipeline.InjectWorkflowEnd(t.Context(), env.WorkflowEnd), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
		require.NoError(t, err)
		for _, p := range []*model.Pipeline{original, restarted} {
			killed := setup.WaitForPipelineStatus(t, env.Store, p.ID, model.StatusKilled, 20*time.Second)
			assert.NotNil(t, killed.CancelInfo)
		}
	})
}

// alarmFile waits for slow, and runs only if that fails.
var alarmFile = &forge_types.FileMeta{Name: ".woodpecker/alarm.yaml", Data: []byte(`
skip_clone: true
depends_on: [slow]
when:
  - status: [failure]
steps:
  - name: alarm
    image: dummy
    commands: [echo alarm]
`)}

// TestRestartFailedWhileRunningSkipped: a workflow that the restart took over waiting,
// and that is skipped, is told to the forge by how the restart ended, in either order.
func TestRestartFailedWhileRunningSkipped(t *testing.T) {
	for name, flaky := range map[string]string{"the original ends first": "13s", "about at once": "0s"} {
		t.Run(name, func(t *testing.T) {
			yaml := strings.Replace(string(restartRunningFiles[0].Data), "STEP_EXIT_CODE", "SLEEP: '${FLAKY_SLEEP:-0s}'\n      STEP_EXIT_CODE", 1)
			slept := &forge_types.FileMeta{Name: restartRunningFiles[0].Name, Data: []byte(yaml)}
			env, original := failedWhileRunning(t, nil, slept, alarmFile)
			alarm := workflowNamed(t, env, original, "alarm")
			restarted, err := restartFailed(t, env, original, map[string]string{"FLAKY_EXIT": "0", "FLAKY_SLEEP": flaky})
			require.NoError(t, err)

			ended := setup.WaitForPipelineStatus(t, env.Store, original.ID, model.StatusFailure, 20*time.Second)
			require.Equal(t, model.StatusSkipped, workflowNamed(t, env, ended, "alarm").State)
			setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusSuccess, 20*time.Second)
			assertTold(t, env, alarm, "Skipped: the pipeline passed without it", model.StatusPending, model.StatusSuccess)
		})
	}
}
