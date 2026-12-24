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

// Package attempts runs workflows whose agent is lost, on leases of seconds.
package attempts

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

const (
	// The lease is long enough for a loaded machine to extend it in time.
	lease = 5 * time.Second
	// The variable agentAddrEnv has the test binary run as an agent of the server there.
	agentAddrEnv = "STRATIM_E2E_ATTEMPTS_AGENT"
	// The variable machineEnv gives that agent the label machine, and the backend of
	// docker.
	machineEnv = "STRATIM_E2E_ATTEMPTS_MACHINE"
)

func TestMain(m *testing.M) {
	constant.TaskTimeout = lease
	// its own database: the packages of the e2e tests run at once
	if datasource := os.Getenv(setup.DatasourceEnv); datasource != "" {
		os.Setenv(setup.DatasourceEnv, strings.Replace(datasource, "/e2e_test", "/e2e_attempts_test", 1))
	}
	zerolog.SetGlobalLevel(zerolog.WarnLevel)
	log.Logger = zerolog.New(setup.LogWriter(os.Stderr))
	os.Exit(m.Run())
}

// TestAgentProcess is not a test: it is the agent startAgentProcess starts.
func TestAgentProcess(t *testing.T) {
	addr := os.Getenv(agentAddrEnv)
	if addr == "" {
		t.Skip("run by the other tests")
	}
	opts := []setup.AgentOption{setup.WithHostname("lost")}
	if machine := os.Getenv(machineEnv); machine != "" {
		opts = append(opts, setup.WithCustomLabels(map[string]string{"machine": machine}), setup.WithBackend(setup.DockerBackend(t)))
	}
	setup.StartAgent(t, addr, opts...)
	_, _ = io.Copy(io.Discard, os.Stdin) // no longer than who started it
}

// startAgentProcess starts an agent that can be killed, and returns what
// kills it.
func startAgentProcess(t *testing.T, addr string, env ...string) (kill func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestAgentProcess$") //nolint:gosec // this binary
	cmd.Env = append(append(os.Environ(), agentAddrEnv+"="+addr), env...)
	_, err := cmd.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	kill = func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	t.Cleanup(kill)
	return kill
}

const workflowYAML = `
skip_clone: true

steps:
  - name: compile
    image: dummy
    commands:
      - echo compiling
  - name: test
    image: dummy
    environment:
      SLEEP: '%s'
      TICK: '200ms'
      ECHO_ENV: CI_WORKFLOW_ATTEMPT
    commands:
      - echo testing
`

// start starts a server and a pipeline of one workflow, whose second step
// lasts sleep.
func start(t *testing.T, sleep time.Duration) (*setup.ServerEnv, func() *model.Pipeline) {
	t.Helper()
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: fmt.Appendf(nil, workflowYAML, sleep)},
	})
	return env, func() *model.Pipeline {
		created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
		require.NoError(t, err)
		return created
	}
}

func workflowOf(t *testing.T, env *setup.ServerEnv, p *model.Pipeline) *model.Workflow {
	t.Helper()
	workflows, err := env.Store.WorkflowGetTree(p)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	return workflows[0]
}

// waitForSecondAttempt waits for the second attempt to be in the state.
func waitForSecondAttempt(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, state model.StatusValue) *model.Workflow {
	t.Helper()
	var workflow *model.Workflow
	require.Eventually(t, func() bool {
		workflow = workflowOf(t, env, p)
		return workflow.Attempt == 2 && workflow.State == state
	}, 30*time.Second, 50*time.Millisecond, "attempt 2 %s", state)
	return workflow
}

// logOf is the log of the attempt of the step test, its lines in order and
// none missing.
func logOf(t *testing.T, env *setup.ServerEnv, w *model.Workflow, attempt int) []string {
	t.Helper()
	step := *w.Children[1]
	require.Equal(t, "test", step.Name)
	step.Attempt = attempt
	entries, err := env.Store.LogFind(t.Context(), &step)
	require.NoError(t, err)
	lines := make([]string, 0, len(entries))
	for i, e := range entries {
		require.Equal(t, i, e.Line, "of attempt %d: in order, none missing", attempt)
		lines = append(lines, string(e.Data))
	}
	return lines
}

func waitForLines(t *testing.T, env *setup.ServerEnv, w *model.Workflow, attempt, n int) []string {
	t.Helper()
	var lines []string
	require.Eventually(t, func() bool {
		lines = logOf(t, env, w, attempt)
		return len(lines) >= n
	}, 20*time.Second, 50*time.Millisecond, "%d lines of attempt %d", n, attempt)
	return lines
}

// requireRanAgain checks the pipeline ran again once and passed, on the agent.
func requireRanAgain(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, agent *setup.AgentEnv) *model.Workflow {
	t.Helper()
	finished := setup.WaitForPipelineStatus(t, env.Store, p.ID, model.StatusSuccess, time.Minute)
	workflow := workflowOf(t, env, finished)
	assert.Equal(t, 2, workflow.Attempt)
	assert.Equal(t, agent.AgentID, workflow.AgentID)
	assert.Equal(t, model.StatusSuccess, workflow.State)
	for _, step := range workflow.Children {
		assert.Equal(t, model.StatusSuccess, step.State, step.Name)
	}
	attempts, err := env.Store.WorkflowAttempts(p.ID)
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	require.NotEmpty(t, logOf(t, env, workflow, 2))
	assert.Equal(t, model.AttemptAgentLost, attempts[0].Reason)

	env.Statuses.WaitForLast(t, workflow.ID, model.StatusSuccess, 20*time.Second)
	taken := env.Statuses.Taken(workflow.ID)
	for _, state := range taken[:len(taken)-1] {
		assert.False(t, state.IsDone(), "the forge was told of one end: %v", taken)
	}
	return workflow
}

// An agent is killed in the middle of a step: another runs the workflow again
// from its first step, the log of the attempt before stays whole, and who
// follows the events is told once.
func TestAgentKilled(t *testing.T) {
	env, create := start(t, 3*time.Second)
	stream := env.StreamEventsV2(t, "min_severity=debug", "")
	kill := startAgentProcess(t, env.GRPCAddr)
	p := create()
	setup.WaitForStepRunning(t, env.Store, p.ID, "test")
	seen := waitForLines(t, env, workflowOf(t, env, p), 1, 5)
	kill()
	killed := time.Now()

	agent := setup.StartAgent(t, env.GRPCAddr)
	waitForSecondAttempt(t, env, p, model.StatusRunning)
	assert.Less(t, time.Since(killed), 2*lease, "a lease and a little")
	workflow := requireRanAgain(t, env, p, agent)

	assert.Contains(t, strings.Join(logOf(t, env, workflow, 2), "\n"), "CI_WORKFLOW_ATTEMPT=2")
	first := logOf(t, env, workflow, 1)
	require.GreaterOrEqual(t, len(first), len(seen))
	assert.Equal(t, seen, first[:len(seen)])
	assert.Contains(t, strings.Join(first, "\n"), "CI_WORKFLOW_ATTEMPT=1")

	got, _ := stream.Until(t, 20*time.Second, setup.PipelineFinishedEvent(p.ID))
	var told []string
	for _, e := range got {
		if e.Type == events.WorkflowRequeued || e.Type == events.WorkflowStarted || e.Type == events.WorkflowFinished {
			told = append(told, fmt.Sprintf("%s %d %s", e.Type, e.Attempt, e.Reason))
		}
	}
	assert.Equal(t, []string{"workflow.started 0 ", "workflow.requeued 2 agent_lost", "workflow.started 2 ", "workflow.finished 2 "}, told)
}

// An agent is killed once a step has its inputs: the step gets the same ones on the
// next, and the attempt before keeps what it had.
func TestAgentKilledWithInputs(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: build
    image: dummy
    environment: { STEP_FILES: '[{"path": "build/a.deb", "content": "a package"}]' }
    commands: [echo building]
    outputs: { packages: build }
`)}, {Name: ".woodpecker/test.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: test
    image: dummy
    environment: { SLEEP: 3s, TICK: 200ms }
    commands: [echo testing]
    inputs: [ { workflow: pkg, step: build, output: packages } ]
`)}})
	kill := startAgentProcess(t, env.GRPCAddr)
	p, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	setup.WaitForStepRunning(t, env.Store, p.ID, "test")
	logged := func(attempt int) string {
		steps, err := env.Store.StepList(p.ID)
		require.NoError(t, err)
		of := *steps[slices.IndexFunc(steps, func(s *model.Step) bool { return s.Name == "test" })]
		of.Attempt = attempt
		entries, err := env.Store.LogFind(t.Context(), &of)
		require.NoError(t, err)
		var log strings.Builder
		for _, e := range entries {
			log.WriteString(string(e.Data) + "\n")
		}
		return log.String()
	}
	const brought = "inputs: build/packages of workflow pkg: 1 file, 9 B of pipeline #1"
	require.Eventually(t, func() bool { return strings.Contains(logged(1), brought) }, 20*time.Second, 50*time.Millisecond)
	kill()

	setup.StartAgent(t, env.GRPCAddr)
	require.Eventually(t, func() bool { return strings.Contains(logged(2), brought) }, 30*time.Second, 100*time.Millisecond)
	assert.Contains(t, logged(1), brought)
	finished := setup.WaitForPipelineStatus(t, env.Store, p.ID, model.StatusSuccess, time.Minute)
	step := setup.WaitForStep(t, env.Store, finished, "test")
	assert.Equal(t, 2, step.Attempt)
	inputs, err := env.Store.InputsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.Equal(t, model.InputDelivered, inputs[0].State)
	assert.Equal(t, p.Number, inputs[0].FromPipeline)
}

// An agent is killed while two steps with inputs run in containers: what is left of them
// is removed as the workflow runs again on the machine, and another agent of the same
// daemon keeps what it has.
func TestAgentKilledWithInputsDocker(t *testing.T) {
	if os.Getenv("STRATIM_E2E_DOCKER") == "" {
		t.Skip("STRATIM_E2E_DOCKER is not set")
	}
	docker := func(ctx context.Context, args ...string) []string {
		out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.Fields(string(out))
	}
	// the names of the steps are of this test alone, as others may run beside it
	run := strconv.FormatInt(time.Now().UnixNano(), 36)
	names := map[string]string{"a1": "a1-" + run, "a2": "a2-" + run, "b1": "b1-" + run, "b2": "b2-" + run}
	containers := func(name string, more ...string) []string {
		return docker(t.Context(), append([]string{"ps", "-aq", "--no-trunc", "--filter", "label=wp_step=" + names[name]}, more...)...)
	}
	running := func(names ...string) (ids []string) {
		for _, name := range names {
			ids = append(ids, containers(name, "--filter", "status=running")...)
		}
		return ids
	}
	// the workspaces of the workflows, by the label of all volumes of one
	workspaces := make(map[string]bool)
	volumes := func(ctx context.Context) (all []string) {
		for of := range workspaces {
			all = append(all, docker(ctx, "volume", "ls", "-q", "--filter", "label=wp_workspace="+of)...)
		}
		return all
	}
	seen := func(ids ...string) {
		for _, id := range ids {
			for _, volume := range docker(t.Context(), "inspect", "-f", "{{range .Mounts}}{{.Name}} {{end}}", id) {
				for _, of := range docker(t.Context(), "volume", "inspect", "-f", `{{index .Labels "wp_workspace"}}`, volume) {
					workspaces[of] = true
				}
			}
		}
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		for name := range names {
			if ids := docker(ctx, "ps", "-aq", "--filter", "label=wp_step="+names[name]); len(ids) > 0 {
				docker(ctx, append([]string{"rm", "-f"}, ids...)...)
			}
		}
		for of := range workspaces {
			if ids := docker(ctx, "ps", "-aq", "--filter", "label=wp_workspace="+of); len(ids) > 0 {
				docker(ctx, append([]string{"rm", "-f"}, ids...)...)
			}
		}
		if left := volumes(ctx); len(left) > 0 {
			docker(ctx, append([]string{"volume", "rm", "-f"}, left...)...)
		}
	})

	const twoSteps = `
labels: { machine: %[1]s }
skip_clone: true
steps:
  - { name: before, image: busybox, commands: [touch shared] }
  - name: %[1]s1-%[3]s
    image: busybox
    commands: &commands [cat build/a.deb, 'test ! -e shared', 'echo x >mine', sleep %[2]d, ls]
    inputs: &inputs [ { workflow: pkg, step: build, output: packages } ]
    depends_on: [before]
  - { name: %[1]s2-%[3]s, image: busybox, commands: *commands, inputs: *inputs, depends_on: [before] }
`
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
labels: { machine: b }
skip_clone: true
steps:
  - name: build
    image: busybox
    commands: [mkdir build, echo a package >build/a.deb]
    outputs: { packages: build }
`)}, {Name: ".woodpecker/a.yaml", Data: fmt.Appendf(nil, twoSteps, "a", 20, run)}, {Name: ".woodpecker/b.yaml", Data: fmt.Appendf(nil, twoSteps, "b", 60, run)}})
	startAgentProcess(t, env.GRPCAddr, machineEnv+"=b")
	kill := startAgentProcess(t, env.GRPCAddr, machineEnv+"=a")
	p, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	// a container runs only once its files are in place
	for _, name := range []string{"a1", "a2", "b1", "b2"} {
		require.Eventually(t, func() bool { return len(running(name)) == 1 }, time.Minute, 200*time.Millisecond, name)
	}
	left, others := running("a1", "a2"), running("b1", "b2")
	seen(append(left, others...)...)
	volumesLeft := volumes(t.Context())
	require.NotEmpty(t, volumesLeft)
	kill()
	time.Sleep(time.Second)
	t.Logf("left by the agent: %d containers that run, %d volumes of both agents", len(left), len(volumesLeft))
	assert.ElementsMatch(t, left, running("a1", "a2"), "they run on")
	assert.ElementsMatch(t, volumesLeft, volumes(t.Context()))

	startAgentProcess(t, env.GRPCAddr, machineEnv+"=a")
	for _, name := range []string{"a1", "a2"} {
		require.Eventually(t, func() bool {
			now := containers(name)
			return len(now) == 1 && !slices.Contains(left, now[0]) && len(running(name)) == 1
		}, time.Minute, 200*time.Millisecond, "the attempt before is removed, the next one runs")
	}
	seen(running("a1", "a2")...)
	assert.ElementsMatch(t, others, running("b1", "b2"), "the other agent's run on")

	finished := setup.WaitForPipelineStatus(t, env.Store, p.ID, model.StatusSuccess, 3*time.Minute)
	for name, attempt := range map[string]int{"a1": 2, "a2": 2, "b1": 1, "b2": 1} {
		assert.Equal(t, attempt, max(setup.WaitForStep(t, env.Store, finished, names[name]).Attempt, 1), name)
	}
	assert.Eventually(t, func() bool { return len(volumes(t.Context())) == 0 }, 30*time.Second, 200*time.Millisecond, "nothing is left")
	for name := range names {
		assert.Empty(t, containers(name))
	}
}

// A workflow loses its third agent too: it fails, its pipeline with it, and
// the workflows that wait for it are skipped or run by that.
func TestThirdAgentLost(t *testing.T) {
	const after = `
skip_clone: true
depends_on: [build]
%s
steps:
  - name: %s
    image: dummy
    commands:
      - echo %[2]s
`
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker/build.yaml", Data: fmt.Appendf(nil, workflowYAML, time.Minute)},
		{Name: ".woodpecker/deploy.yaml", Data: fmt.Appendf(nil, after, "", "deploy")},
		{Name: ".woodpecker/notify.yaml", Data: fmt.Appendf(nil, after, "when:\n  - status: failure\n    event: push", "notify")},
	})
	kill := startAgentProcess(t, env.GRPCAddr)
	p, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	workflows := func() map[string]*model.Workflow {
		tree, err := env.Store.WorkflowGetTree(p)
		require.NoError(t, err)
		byName := make(map[string]*model.Workflow, len(tree))
		for _, w := range tree {
			byName[w.Name] = w
		}
		return byName
	}
	for attempt := 1; attempt <= 3; attempt++ {
		require.Eventually(t, func() bool {
			build := workflows()["build"]
			return build.Attempt == attempt && build.Children[1].State == model.StatusRunning
		}, 30*time.Second, 50*time.Millisecond, "attempt %d runs", attempt)
		kill()
		if attempt < 3 {
			kill = startAgentProcess(t, env.GRPCAddr)
		}
	}
	setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForPipelineStatus(t, env.Store, p.ID, model.StatusFailure, time.Minute)
	got := workflows()
	assert.Equal(t, model.StatusFailure, got["build"].State)
	assert.Equal(t, "the agent was lost 3 times", got["build"].Error)
	assert.Equal(t, 3, got["build"].Attempt)
	assert.Equal(t, model.StatusSkipped, got["deploy"].State)
	assert.Equal(t, 1, got["deploy"].Attempt)
	assert.Equal(t, model.StatusSuccess, got["notify"].State)
	attempts, err := env.Store.WorkflowAttempts(p.ID)
	require.NoError(t, err)
	assert.Len(t, attempts, 2, "the third is the workflow's own")
}

// An agent is cut from the network for longer than its lease and comes back,
// before another has the workflow or while it runs it, of this version or the
// one before: it is refused, stops, and changes nothing.
func TestAgentCutOff(t *testing.T) {
	for _, tc := range []struct {
		name string
		// taken has the other agent run the workflow before the first is back
		taken bool
		opts  []setup.AgentOption
	}{
		{name: "back before it is given out"},
		{name: "back while another runs it", taken: true},
		{name: "of the version before", taken: true, opts: []setup.AgentOption{setup.NamingNoAttempt()}},
		{name: "of the version before, before it is given out", opts: []setup.AgentOption{setup.NamingNoAttempt()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logged := setup.CaptureLog(t)
			env, create := start(t, 8*time.Second)
			link := setup.NewLink(t, env.GRPCAddr)
			// one workflow at a time: it takes no other before it stopped
			lost := setup.StartAgent(t, link.Addr, append(tc.opts, setup.WithHostname("lost"), setup.WithCapacity(1))...)
			setup.WaitForAgentRegistered(t, env.Store, lost)
			p := create()
			setup.WaitForStepRunning(t, env.Store, p.ID, "test")
			waitForLines(t, env, workflowOf(t, env, p), 1, 5)
			link.Cut()
			workflow := waitForSecondAttempt(t, env, p, model.StatusPending)
			first := logOf(t, env, workflow, 1)

			var agent *setup.AgentEnv
			takes := func() {
				agent = setup.StartAgent(t, env.GRPCAddr, append(tc.opts, setup.WithHostname("other"))...)
				waitForSecondAttempt(t, env, p, model.StatusRunning)
			}
			if tc.taken {
				takes()
				link.Restore()
			} else {
				link.Restore()
				require.Eventually(t, func() bool { return strings.Contains(logged.String(), "refused a call of an agent about a workflow") },
					20*time.Second, 50*time.Millisecond, "the agent is back")
				if len(tc.opts) == 0 {
					// it names attempts: it may have the next one itself
					agent = lost
				} else {
					assert.Equal(t, model.StatusPending, workflowOf(t, env, p).State)
					takes()
				}
			}
			done := requireRanAgain(t, env, p, agent)
			assert.Equal(t, first, logOf(t, env, done, 1), "nothing it logged since is kept")
			assert.Contains(t, logged.String(), "refused a call of an agent about a workflow")
		})
	}
}

// The server restarts between the attempts, and while the second runs: what
// is known of them stays.
func TestServerRestartKeepsAttempts(t *testing.T) {
	env, create := start(t, 3*time.Second)
	kill := startAgentProcess(t, env.GRPCAddr)
	p := create()
	setup.WaitForStepRunning(t, env.Store, p.ID, "test")
	seen := waitForLines(t, env, workflowOf(t, env, p), 1, 5)
	kill()
	waitForSecondAttempt(t, env, p, model.StatusPending)
	env.RestartServer(t)
	assert.Equal(t, 2, workflowOf(t, env, p).Attempt)

	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForStepRunning(t, env.Store, p.ID, "test")
	env.RestartServer(t)
	workflow := requireRanAgain(t, env, p, agent)
	assert.Equal(t, seen, logOf(t, env, workflow, 1)[:len(seen)])
}
