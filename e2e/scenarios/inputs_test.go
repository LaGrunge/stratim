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
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

// inputFiles are a workflow that makes packages, and one whose step has them as an
// input, twice, and fails once.
var inputFiles = []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: build
    image: dummy
    environment:
      STEP_FILES: '[{"path": "build/a.deb", "content": "a package"}, {"path": "build/big", "size": 5000000}]'
    commands: [echo building]
    outputs: { packages: build }
`)}, {Name: ".woodpecker/test.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: install
    image: dummy
    environment:
      STEP_EXIT_CODE: '${FLAKY_EXIT:-1}'
    commands: [echo installing]
    inputs:
      - { workflow: pkg, step: build, output: packages }
      - { workflow: pkg, step: build, output: packages, path: again }
`)}}

func startInputs(t *testing.T, files []*forge_types.FileMeta, opts ...setup.AgentOption) (*setup.ServerEnv, *model.Pipeline) {
	t.Helper()
	env := setup.StartServer(t.Context(), t, files)
	env.AllowOwner(t, true)
	setup.WaitForAgentRegistered(t, env.Store, setup.StartAgent(t, env.GRPCAddr, opts...))
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	return env, created
}

// settledInputs are the inputs of the step once all are told of.
func settledInputs(t *testing.T, env *setup.ServerEnv, step *model.Step) []*model.StepInput {
	t.Helper()
	var inputs []*model.StepInput
	require.Eventually(t, func() bool {
		var err error
		inputs, err = env.Store.InputsOfStep(step.ID)
		require.NoError(t, err)
		for _, in := range inputs {
			if in.State == model.InputPending || in.State == model.InputWaiting {
				return false
			}
		}
		return len(inputs) > 0
	}, 20*time.Second, 50*time.Millisecond, "the inputs of step %s are not told of", step.Name)
	return inputs
}

// TestInputs: a step starts with the files a step of another workflow left, the
// same ones. A restart of the failed workflows brings those of the pipeline before.
func TestInputs(t *testing.T) {
	env, created := startInputs(t, inputFiles)
	check := func(p *model.Pipeline) {
		step := setup.WaitForStep(t, env.Store, p, "install")
		log := loggedOutputs(t, env, step, "installing")
		for _, dir := range []string{"", "again/"} {
			assert.Regexp(t, fmt.Sprintf(`(?m)^input \S*%sbuild/a.deb 9 644 %x$`, dir, sha256.Sum256([]byte("a package"))), log)
			assert.Regexp(t, fmt.Sprintf(`(?m)^input \S*%sbuild/big 5000000 644 `, dir), log)
		}
		assert.Contains(t, log, fmt.Sprintf("of pipeline #%d (", created.Number))
		inputs := settledInputs(t, env, step)
		require.Len(t, inputs, 2)
		for _, in := range inputs {
			assert.Equal(t, model.InputDelivered, in.State, in.Reason)
			assert.Equal(t, created.Number, in.FromPipeline)
			assert.Equal(t, "pkg", in.FromWorkflow)
			assert.Equal(t, 2, in.Files)
		}
	}
	failed := setup.WaitForPipeline(t, env.Store, created.ID)
	require.Equal(t, model.StatusFailure, failed.Status)
	check(failed)

	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, failed, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{Envs: map[string]string{"FLAKY_EXIT": "0"}})
	require.NoError(t, err)
	finished := setup.WaitForPipeline(t, env.Store, restarted.ID)
	require.Equal(t, model.StatusSuccess, finished.Status)
	assert.Equal(t, map[string]model.StatusValue{"test": model.StatusSuccess}, workflowStates(t, env, finished))
	check(finished)
}

// TestInputsExpired: the step does not start, and tells why.
func TestInputsExpired(t *testing.T) {
	env, created := startInputs(t, inputFiles)
	failed := setup.WaitForPipeline(t, env.Store, created.ID)
	require.Equal(t, model.StatusFailure, failed.Status)
	env.ExpireOutputs()
	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, failed, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{Envs: map[string]string{"FLAKY_EXIT": "0"}})
	require.NoError(t, err)
	finished := setup.WaitForPipeline(t, env.Store, restarted.ID)
	assert.Equal(t, model.StatusFailure, finished.Status)
	step := setup.WaitForStep(t, env.Store, finished, "install")
	assert.Equal(t, model.StatusFailure, step.State)
	assert.Contains(t, step.Error, "the step did not start, for its inputs: ")
	assert.Contains(t, step.Error, "restart the whole pipeline to make them again")
	log := loggedOutputs(t, env, step, "inputs: the step does not start")
	assert.Contains(t, log, "its files expired on ")
	assert.NotContains(t, log, "installing")
	assert.Equal(t, model.InputFailed, settledInputs(t, env, step)[0].State)
}

// TestInputsIgnored: a step that cannot start for its inputs fails, and if its failure
// is ignored the next one runs and the pipeline is a success.
func TestInputsIgnored(t *testing.T) {
	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: build
    image: dummy
    commands: [echo building]
    outputs: { packages: build }
`)}, {Name: ".woodpecker/test.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: install
    image: dummy
    commands: [echo installing]
    failure: ignore
    inputs: [ { workflow: pkg, step: build, output: packages } ]
  - name: after
    image: dummy
    commands: [echo after]
`)}})
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusSuccess, finished.Status)
	step := setup.WaitForStep(t, env.Store, finished, "install")
	assert.Equal(t, model.StatusFailure, step.State)
	assert.Contains(t, step.Error, "the step did not start, for its inputs: build/packages of workflow pkg: ")
	assert.Equal(t, model.StatusSuccess, setup.WaitForStep(t, env.Store, finished, "after").State)
}

// TestInputsOptional: what collects the logs after a failure starts without those of
// the steps that did not get to them, and has the others.
func TestInputsOptional(t *testing.T) {
	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
matrix: { arch: [arm, amd] }
when: { evaluate: 'arch == "amd"' }
steps:
  - { name: build, image: dummy, commands: [echo build], outputs: { logs: build } }
`)}, {Name: ".woodpecker/test.yaml", Data: []byte(`
skip_clone: true
matrix: { arch: [arm] }
steps:
  - name: unit
    image: dummy
    environment:
      STEP_EXIT_CODE: '1'
      STEP_FILES: '[{"path": "unit/log", "content": "a log"}]'
    commands: [echo unit]
    outputs: { logs: { path: unit, when: always } }
  - name: system
    image: dummy
    commands: [echo system]
    outputs: { logs: { path: system, when: always } }
  - name: tagged
    image: dummy
    commands: [echo tagged]
    outputs: { logs: tagged }
    when: { event: tag }
  - name: collect
    image: dummy
    commands: [echo collecting]
    on_finish: true
    inputs:
      - { step: unit, output: logs, path: all, optional: true }
      - { step: system, output: logs, path: all, optional: true }
      - { step: tagged, output: logs, path: all, optional: true }
      - { workflow: pkg, step: build, output: logs, path: all, optional: true }
`)}})
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusFailure, finished.Status)
	step := setup.WaitForStep(t, env.Store, finished, "collect")
	assert.Equal(t, model.StatusSuccess, step.State, step.Error)
	inputs := settledInputs(t, env, step)
	require.Len(t, inputs, 4)
	assert.Equal(t, model.InputDelivered, inputs[0].State, inputs[0].Reason)
	assert.Equal(t, model.InputAbsent, inputs[1].State)
	assert.Equal(t, model.InputAbsent, inputs[2].State)
	assert.Equal(t, model.InputAbsent, inputs[3].State)
	assert.Equal(t, "the workflow did not run in this pipeline", inputs[3].Reason)
	log := loggedOutputs(t, env, step, "collecting")
	assert.Contains(t, log, "all/unit/log 5 ")
	assert.Contains(t, log, "inputs: system/logs: not there, and optional: the step did not run")
	assert.Contains(t, log, "inputs: tagged/logs: not there, and optional: the workflow ran without the step")
}

// TestInputsOfAStepNotReached: a finalizer after the workflow's timeout does not wait
// for the files of a step that is not started any more.
func TestInputsOfAStepNotReached(t *testing.T) {
	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/test.yaml", Data: []byte(`
skip_clone: true
timeout: 2
steps:
  - name: hangs
    image: dummy
    commands: [echo sleeping]
    environment: { SLEEP: 30s }
  - name: unit
    image: dummy
    commands: [echo unit]
    outputs: { logs: { path: unit, when: always } }
  - name: collect
    image: dummy
    commands: [echo collecting]
    on_finish: true
    inputs: [ { step: unit, output: logs, path: all, optional: true } ]
  - name: needs
    image: dummy
    commands: [echo collecting]
    on_finish: true
    inputs: [ { step: unit, output: logs, path: all } ]
`)}}, setup.WithTimeoutUnit(time.Second))
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusTimeout, finished.Status)
	assert.Equal(t, model.StatusCanceled, setup.WaitForStep(t, env.Store, finished, "unit").State)
	step := setup.WaitForStep(t, env.Store, finished, "collect")
	assert.Equal(t, model.StatusSuccess, step.State, step.Error)
	assert.Contains(t, loggedOutputs(t, env, step, "collecting"), "inputs: unit/logs: not there, and optional: the step did not run")
	step = setup.WaitForStep(t, env.Store, finished, "needs")
	assert.Equal(t, model.StatusFailure, step.State)
	assert.Contains(t, step.Error, "the step did not run")
}

// TestInputsWithoutAnAgent: the workflow waits for an agent that is able to bring
// files, and it is told so.
func TestInputsWithoutAnAgent(t *testing.T) {
	env, created := startInputs(t, inputFiles, setup.BringingNoInputs())
	setup.WaitForStepStatus(t, env.Store, created, "build", model.StatusSuccess, 20*time.Second)
	var waiting *view.Waiting
	require.Eventually(t, func() bool {
		var told view.PipelineSummary
		env.GetV2(t, fmt.Sprintf("pipelines/%d", created.ID), &told)
		for _, w := range told.Workflows {
			if w.Name == "test" {
				waiting = w.Waiting
			}
		}
		// the workflow of build ends a little after its step
		return waiting != nil && waiting.Reason != view.WaitingWorkflow
	}, 20*time.Second, 100*time.Millisecond)
	assert.Equal(t, view.WaitingNoCapableAgent, waiting.Reason)
	assert.Contains(t, waiting.Title, "what it needs: inputs")
	assert.Contains(t, waiting.Message, setup.WhyNoInputs, "what the agent itself tells")

	setup.StartAgent(t, env.GRPCAddr, setup.WithHostname("able"))
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.InputDelivered, settledInputs(t, env, setup.WaitForStep(t, env.Store, finished, "install"))[0].State)
}

// TestInputsDocker is the whole way with containers: files of one, in those of
// another workflow, of a plugin too, and a link that would lead them elsewhere. A step
// that names inputs sees nothing else than them and what was cloned. It runs where STRATIM_E2E_DOCKER is set, on the daemon of the docker command.
func TestInputsDocker(t *testing.T) {
	if os.Getenv("STRATIM_E2E_DOCKER") == "" {
		t.Skip("STRATIM_E2E_DOCKER is not set")
	}
	const plugin = "stratim-e2e-plugin:inputs"
	run := func(args ...string) string {
		out, err := exec.CommandContext(context.WithoutCancel(t.Context()), "docker", args...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	// the volumes there are while it runs, with the workspace each is of: of others too
	workspaceOf, watched := make(map[string]string), make(chan struct{})
	stopWatch := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			out, _ := exec.CommandContext(context.WithoutCancel(t.Context()), "docker", "volume", "ls", "--filter", "label=wp_workspace", "--format", `{{.Name}} {{.Label "wp_workspace"}}`).Output()
			for line := range strings.Lines(string(out)) {
				name, workspace, _ := strings.Cut(strings.TrimSpace(line), " ")
				workspaceOf[name] = workspace
			}
			select {
			case <-stopWatch:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	stop := sync.OnceFunc(func() { close(stopWatch); <-watched })
	t.Cleanup(stop)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(`FROM busybox
RUN mkdir /data
VOLUME /data
ENTRYPOINT ["sh", "-c", "cd $CI_WORKSPACE && echo plugin has $(cat for/build/a.deb) && ls -l for/build/run"]
`), 0o600))
	run("build", "-q", "-t", plugin, dir)
	t.Cleanup(func() { run("rmi", plugin) })

	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: build
    image: busybox
    commands:
      - mkdir build && echo a package > build/a.deb && echo run > build/run && chmod 750 build/run
      - head -c 30000000 /dev/urandom > build/big && echo made $(sha256sum < build/big)
    outputs: { packages: build }
`)}, {Name: ".woodpecker/test.yaml", Data: []byte(`
workspace: { base: /src, path: some/repo }
clone:
  - name: git
    image: ` + constant.DefaultClonePlugin + `
    commands:
      - git init -q -b main . && git config user.name a && git config user.email a@example.com
      - git init -q -b main /tmp/sub && cd /tmp/sub && git -c user.name=a -c user.email=a@example.com commit -q --allow-empty -m sub
      - cd /src/some/repo && git -c protocol.file.allow=always submodule --quiet add /tmp/sub sub
      - mkdir build && echo old > build/a.deb && git add . && git commit -q -m all
services:
  - name: db
    image: busybox
    commands: ['touch of-the-service; trap "exit 0" TERM; while true; do sleep 0.1; done']
steps:
  - name: before
    image: busybox
    commands: [echo mine > build/mine && echo changed > build/a.deb && echo shared > kept]
    outputs: { kept: kept }
  - name: install
    image: busybox
    commands:
      - echo step has $(cat build/a.deb) of $(ls build) in $(pwd)
      - echo made $(sha256sum < build/big)
      - test $(find build/a.deb -mmin -10)
      - echo lost > build/a.deb
    inputs: [ { workflow: pkg, step: build, output: packages } ]
  - name: checkout-only
    image: ` + constant.DefaultClonePlugin + `
    commands: ['echo clean: $(git status --porcelain | wc -l) $(git submodule status | wc -l) $(cat build/a.deb) and $(ls)']
    inputs: []
  - name: same
    image: busybox
    commands: ['echo same: $(cat kept) $(ls)']
    inputs: [ before/kept ]
  - name: shared
    image: busybox
    commands: ['echo shared: $(cat build/a.deb) $(ls)']
  - name: publish
    image: ` + plugin + `
    settings: { target: none }
    inputs: [ { workflow: pkg, step: build, output: packages, path: for } ]
  - name: never
    image: busybox
    commands: ["true"]
    when: { status: failure }
    outputs: { logs: left }
  - name: collect
    image: busybox
    on_finish: true
    commands: [echo collected $(ls all)]
    inputs:
      - { workflow: pkg, step: build, output: packages, path: all, optional: true }
      - { step: never, output: logs, path: all, optional: true }
  - name: collect-none
    image: busybox
    on_finish: true
    commands: [echo collected nothing]
    inputs: [ { step: never, output: logs, path: none, optional: true } ]
`)}, {Name: ".woodpecker/link.yaml", Data: []byte(`
clone: [ { name: git, image: busybox, commands: [ln -s /data for] } ]
steps:
  - name: lost
    image: ` + plugin + `
    settings: { target: none }
    inputs: [ { workflow: pkg, step: build, output: packages, path: for } ]
`)}}, setup.WithBackend(newDockerBackend(t)))

	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusFailure, 3*time.Minute)
	steps, err := env.Store.StepList(finished.ID)
	require.NoError(t, err)
	for _, step := range steps {
		if step.State != model.StatusSuccess {
			t.Log(step.Name, step.State, step.Error)
		}
	}
	states := workflowStates(t, env, finished)
	build := loggedOutputs(t, env, setup.WaitForStep(t, env.Store, finished, "build"), "made ")
	install := loggedOutputs(t, env, setup.WaitForStep(t, env.Store, finished, "install"), "made ")
	assert.Equal(t, map[string]model.StatusValue{"pkg": model.StatusSuccess, "test": model.StatusSuccess, "link": model.StatusFailure}, states, install)
	assert.Contains(t, install, "step has a package of a.deb big run in /src/some/repo")
	assert.Equal(t, lineWith(build, "made "), lineWith(install, "made "))
	for name, want := range map[string]string{
		"checkout-only": "clean: 0 1 old and build sub", "same": "same: shared build kept sub", "shared": "shared: changed build kept of-the-service sub",
	} {
		assert.Contains(t, loggedOutputs(t, env, setup.WaitForStep(t, env.Store, finished, name), want), want)
	}
	publish := loggedOutputs(t, env, setup.WaitForStep(t, env.Store, finished, "publish"), "for/build/run")
	assert.Contains(t, publish, "plugin has a package")
	assert.Contains(t, publish, "-rwxr-x---")
	collect := loggedOutputs(t, env, setup.WaitForStep(t, env.Store, finished, "collect"), "collected ")
	assert.Contains(t, collect, "collected build")
	assert.Contains(t, collect, "inputs: never/logs: not there, and optional: the step did not run")
	assert.Equal(t, model.StatusSuccess, setup.WaitForStep(t, env.Store, finished, "collect-none").State)

	lost := setup.WaitForStep(t, env.Store, finished, "lost")
	assert.Contains(t, lost.Error, "for/build/a.deb of build/packages of workflow pkg: it is not there for the step, as a directory on the way is a link out of the workspace, or a volume")
	assert.NotContains(t, loggedOutputs(t, env, lost, "the step does not start"), "plugin has")
	assert.Equal(t, model.InputFailed, settledInputs(t, env, lost)[0].State)

	stop()
	ours := make(map[string]bool)
	for name, workspace := range workspaceOf {
		if slices.ContainsFunc(steps, func(step *model.Step) bool { return strings.Contains(name, step.UUID) }) {
			ours[workspace] = true
		}
	}
	require.NotEmpty(t, ours, "no folder of a step was seen")
	for workspace := range ours {
		assert.Eventually(t, func() bool {
			return run("volume", "ls", "-q", "--filter", "label=wp_workspace="+workspace) == ""
		}, 20*time.Second, 200*time.Millisecond, "the folders are removed")
	}
}

// lineWith is the first line with the text.
func lineWith(log, text string) string {
	for line := range strings.Lines(log) {
		if strings.HasPrefix(line, text) {
			return line
		}
	}
	return "none with " + text
}

// newDockerBackend is the backend of docker, set up by the environment.
func newDockerBackend(t *testing.T) *setup.Docker {
	t.Helper()
	return setup.DockerBackend(t)
}
