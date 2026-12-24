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

//go:build test

package scenarios

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// afterRun runs a pipeline of the config on an agent of its own.
func afterRun(t *testing.T, config string, opts ...setup.AgentOption) (*setup.ServerEnv, *model.Pipeline) {
	t.Helper()
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(config)}})
	setup.WaitForAgentRegistered(t, env.Store, setup.StartAgent(t, env.GRPCAddr, opts...))
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	return env, created
}

// findStep is the step of the pipeline, as the API tells it, if it tells of it yet.
func findStep(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, name string) (view.StepView, bool) {
	t.Helper()
	var sum view.PipelineSummary
	env.GetV2(t, fmt.Sprintf("pipelines/%d", p.ID), &sum)
	for _, w := range sum.Workflows {
		for _, s := range w.Steps {
			if s.Name == name {
				return s, true
			}
		}
	}
	return view.StepView{}, false
}

// stepView is the step of the pipeline, which the API tells of.
func stepView(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, name string) view.StepView {
	t.Helper()
	s, ok := findStep(t, env, p, name)
	require.True(t, ok, "no step %s", name)
	return s
}

// waitForStepView waits until the API tells of the step what it is to: it may tell what was
// up to a second ago, of a new pipeline that it has no steps.
func waitForStepView(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, name string, is func(view.StepView) bool, what string) view.StepView {
	t.Helper()
	var s view.StepView
	require.Eventually(t, func() bool {
		var ok bool
		s, ok = findStep(t, env, p, name)
		return ok && is(s)
	}, 30*time.Second, 50*time.Millisecond, "%s is to be told with %s", name, what)
	return s
}

// waitForAfter waits until the after of the step is told to be in the status.
func waitForAfter(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, name, status string) view.StepView {
	t.Helper()
	return waitForStepView(t, env, p, name, func(s view.StepView) bool { return s.After != nil && s.After.Status == status }, "an after "+status)
}

func cancelRunning(t *testing.T, env *setup.ServerEnv, p *model.Pipeline) {
	t.Helper()
	forge, err := env.Manager.ForgeByID(env.Fixtures.Forge.ID)
	require.NoError(t, err)
	running, err := env.Store.GetPipeline(p.ID)
	require.NoError(t, err)
	require.NoError(t, pipeline.Cancel(t.Context(), forge, env.Store, env.WorkflowEnd, env.Fixtures.Repo, env.Fixtures.Owner, running, &model.CancelInfo{CanceledByUser: env.Fixtures.Owner.Login}))
}

// TestAfter: the after runs whether the commands passed, failed or timed out, and a step
// whose after fails fails.
func TestAfter(t *testing.T) {
	const step = `
  - name: %[1]s
    image: dummy
    commands: [echo test]
    failure: ignore
    timeout: 1s
    environment: { %[2]s, AFTER_ECHO_ENV: "STRATIM_STEP_STATUS,STRATIM_STEP_EXIT_CODE" }
    after: { commands: [collect], timeout: 1s }`
	config := "skip_clone: true\nsteps:"
	for _, s := range [][2]string{
		{"passes", "A: b"}, {"fails", "STEP_EXIT_CODE: 3"}, {"hangs", "SLEEP: 30s"}, {"collects-not", "AFTER_STEP_EXIT_CODE: 7"}, {"collects-long", "AFTER_SLEEP: 30s"},
	} {
		config += fmt.Sprintf(step, s[0], s[1])
	}
	env, created := afterRun(t, config)
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	for name, want := range map[string]struct {
		state           model.StatusValue
		commands, after string
		exit            int
		says            string
	}{
		"passes":        {model.StatusSuccess, "success", "success", 0, ""},
		"fails":         {model.StatusFailure, "failure", "success", 3, ""},
		"hangs":         {model.StatusTimeout, "timeout", "success", 124, "1s"},
		"collects-not":  {model.StatusFailure, "success", "failure", 7, "after: exit code 7"},
		"collects-long": {model.StatusFailure, "success", "timeout", 124, "after ran longer than 1s"},
	} {
		step := setup.WaitForStepStatus(t, env.Store, finished, name, want.state, 30*time.Second)
		got := stepView(t, env, finished, name)
		assert.Equal(t, want.after, got.After.Status, name)
		assert.Equal(t, want.commands, got.After.Commands, name)
		assert.Equal(t, want.exit, *got.ExitCode, name)
		assert.Contains(t, got.Error, want.says, name)
		if want.after == "failure" {
			assert.Equal(t, 7, *got.After.ExitCode)
		}
		log := loggedOutputs(t, env, step, "STRATIM_STEP_STATUS=")
		assert.Contains(t, log, fmt.Sprintf("STRATIM_STEP_STATUS=%s\nSTRATIM_STEP_EXIT_CODE=%d\n", want.commands, *got.After.CommandsExitCode), name)
		if want.commands == "success" {
			assert.Zero(t, *got.After.CommandsExitCode, name)
		}
		entries, err := env.Store.LogFind(t.Context(), step)
		require.NoError(t, err)
		require.NotNil(t, got.After.LogFrom)
		for _, e := range entries {
			if strings.HasPrefix(string(e.Data), "STRATIM_STEP_STATUS=") {
				assert.GreaterOrEqual(t, e.Line+1, *got.After.LogFrom, name)
			} else if strings.Contains(string(e.Data), "echo test") {
				assert.Less(t, e.Line+1, *got.After.LogFrom, name)
			}
		}
	}
}

// TestAfterCancel: a cancel stops the commands of two steps beside one another, not their
// after, which the API tells the end of; then the finalizers run.
func TestAfterCancel(t *testing.T) {
	env, created := afterRun(t, `
skip_clone: true
steps:
  - &long
    name: one
    image: dummy
    commands: [echo test]
    depends_on: []
    environment: { SLEEP: 30s, AFTER_SLEEP: 1s, AFTER_ECHO_ENV: STRATIM_STEP_STATUS }
    after: { commands: [collect], timeout: 5m }
  - { <<: *long, name: two }
  - { name: last, image: dummy, commands: [echo], on_finish: true }
`)
	setup.WaitForStepRunning(t, env.Store, created.ID, "one")
	setup.WaitForStepRunning(t, env.Store, created.ID, "two")
	waitForAfter(t, env, created, "one", "pending")
	cancelRunning(t, env, created)
	for _, name := range []string{"one", "two"} {
		s := waitForAfter(t, env, created, name, "running")
		assert.Equal(t, "running", s.Status)
		assert.Equal(t, "killed", s.After.Commands)
		assert.NotEmpty(t, s.After.Until)
	}
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	setup.WaitForWorkflowsDone(t, env.Store, finished)
	for _, name := range []string{"one", "two"} {
		step := setup.WaitForStepStatus(t, env.Store, finished, name, model.StatusKilled, 30*time.Second)
		waitForAfter(t, env, finished, name, "success")
		assert.Contains(t, loggedOutputs(t, env, step, "STRATIM_STEP_STATUS="), "STRATIM_STEP_STATUS=killed")
	}
	setup.WaitForStepStatus(t, env.Store, finished, "last", model.StatusSuccess, 30*time.Second)
}

// TestAfterSecondCancel: the after of a step that passed goes on at the first cancel, and
// is stopped by the second: the step is killed then, not passed.
func TestAfterSecondCancel(t *testing.T) {
	env, created := afterRun(t, `
skip_clone: true
steps:
  - name: test
    image: dummy
    commands: [echo test]
    environment: { AFTER_SLEEP: 30s }
    after: { commands: [collect] }
`)
	assert.Equal(t, "success", waitForAfter(t, env, created, "test", "running").After.Commands)
	cancelRunning(t, env, created)
	time.Sleep(time.Second)
	assert.Equal(t, "running", stepView(t, env, created, "test").After.Status, "the first cancel does not stop it")
	start := time.Now()
	cancelRunning(t, env, created)
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	setup.WaitForWorkflowsDone(t, env.Store, finished)
	assert.Less(t, time.Since(start), 20*time.Second)
	setup.WaitForStepStatus(t, env.Store, finished, "test", model.StatusKilled, 30*time.Second)
	assert.Equal(t, "success", waitForAfter(t, env, finished, "test", "killed").After.Commands)
}

// TestAfterWhileWatched: whoever read the pipeline while the commands ran is told that they
// ended as the after runs, also if the server restarted meanwhile.
func TestAfterWhileWatched(t *testing.T) {
	for name, restart := range map[string]bool{"the same server": false, "a server that restarted": true} {
		t.Run(name, func(t *testing.T) { afterWhileWatched(t, restart) })
	}
}

func afterWhileWatched(t *testing.T, restart bool) {
	env, created := afterRun(t, `
skip_clone: true
steps:
  - name: test
    image: dummy
    commands: [echo test]
    environment: { SLEEP: 3s, STEP_EXIT_CODE: 3, AFTER_SLEEP: 30s }
    after: { commands: [collect] }
`)
	setup.WaitForStepRunning(t, env.Store, created.ID, "test")
	if restart {
		env.RestartServer(t)
	}
	waitForStepView(t, env, created, "test", func(s view.StepView) bool {
		return s.Status == "running" && s.After != nil && s.After.Status == "pending"
	}, "commands that run, which the server keeps")
	assert.Equal(t, "failure", waitForAfter(t, env, created, "test", "running").After.Commands)
	cancelRunning(t, env, created)
	cancelRunning(t, env, created)
	setup.WaitForWorkflowsDone(t, env.Store, setup.WaitForPipeline(t, env.Store, created.ID))
}

// TestAfterFailureCancel: the pipeline is canceled as the commands fail, and the after of
// the step goes on to its end.
func TestAfterFailureCancel(t *testing.T) {
	env, created := afterRun(t, `
skip_clone: true
steps:
  - name: other
    image: dummy
    commands: [echo]
    depends_on: []
    environment: { SLEEP: 30s }
  - name: test
    image: dummy
    commands: [echo test]
    depends_on: []
    failure: cancel
    environment: { STEP_EXIT_CODE: 3, SLEEP: 1s, AFTER_SLEEP: 1s }
    after: { commands: [collect] }
`)
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	setup.WaitForWorkflowsDone(t, env.Store, finished)
	setup.WaitForStepStatus(t, env.Store, finished, "other", model.StatusKilled, 30*time.Second)
	setup.WaitForStepStatus(t, env.Store, finished, "test", model.StatusFailure, 30*time.Second)
	waitForAfter(t, env, finished, "test", "success")
}

// TestAfterRestart: a step whose after failed did not pass: a restart runs it again, and
// not the ones before it.
func TestAfterRestart(t *testing.T) {
	env, created := afterRun(t, `
skip_clone: true
steps:
  - { name: build, image: dummy, commands: [echo], outputs: {} }
  - name: test
    image: dummy
    commands: [echo test]
    inputs: []
    environment: { AFTER_STEP_EXIT_CODE: 7 }
    after: { commands: [collect] }
`)
	setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusFailure, 30*time.Second)
	env.AllowOwner(t, true)
	plan, err := env.OwnerClient(t).RestartPlan(created.ID, woodpecker.RestartPlanOptions{})
	require.NoError(t, err)
	require.Len(t, plan.Workflows, 1)
	actions := make(map[string]string)
	for _, s := range plan.Workflows[0].Steps {
		actions[s.Name] = s.Action
	}
	assert.Equal(t, map[string]string{"build": "credit", "test": "run"}, actions)
}

// TestAfterDocker: the after has a container of its own, with the folder of the step, and
// the outputs are read once it ended, also after a cancel, which stops the services after
// it; nothing of it is left. The code of commands that were stopped tells so.
func TestAfterDocker(t *testing.T) {
	if os.Getenv("STRATIM_E2E_DOCKER") == "" {
		t.Skip("STRATIM_E2E_DOCKER is not set")
	}
	env, created := afterRun(t, `
skip_clone: true
services:
  - { name: db, image: busybox, commands: [&trap "trap 'exit 1' TERM", "mkdir /w", "echo answers > /w/a", "httpd -p 8080 -h /w", &sleep "sleep 60 & wait"] }
steps:
  - name: hangs
    image: busybox
    commands: [*trap, *sleep]
    depends_on: []
    failure: ignore
    timeout: 1s
    after: { commands: ["echo tells $STRATIM_STEP_STATUS $STRATIM_STEP_EXIT_CODE"] }
  - name: test
    depends_on: []
    image: busybox
    commands: ["echo made > made.txt", "touch /only-here", "echo waits", *trap, *sleep]
    inputs: []
    outputs: { logs: logs/ }
    after:
      commands:
        - mkdir logs
        - "[ -e /only-here ] || echo new container"
        - "echo $STRATIM_STEP_STATUS $STRATIM_STEP_EXIT_CODE $(cat made.txt) > logs/collected.txt"
        - "echo tells $(cat logs/collected.txt)"
        - "echo db $(wget -qO- http://db:8080/a)"
`, setup.WithBackend(newDockerBackend(t)))
	hangs := setup.WaitForStepStatus(t, env.Store, created, "hangs", model.StatusTimeout, time.Minute)
	loggedOutputs(t, env, hangs, "tells timeout 124")
	loggedOutputs(t, env, setup.WaitForStepStatus(t, env.Store, created, "test", model.StatusRunning, time.Minute), "\nwaits")
	cancelRunning(t, env, created)
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	setup.WaitForWorkflowsDone(t, env.Store, finished)
	step := setup.WaitForStepStatus(t, env.Store, finished, "test", model.StatusKilled, time.Minute)
	log := loggedOutputs(t, env, step, "db ")
	assert.Contains(t, log, "tells killed 130 made")
	assert.Contains(t, log, "db answers", "the service is there for the after")
	assert.Contains(t, log, "new container")
	logs := keptOutputs(t, env, step, 20*time.Second)["logs"]
	require.NotNil(t, logs)
	assert.Equal(t, model.OutputKept, logs.State)
}
