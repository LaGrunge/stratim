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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// joinFile is a workflow whose first run fails, by its step <name>-fails, and
// whose run in a restart passes, by <name>-passes.
func joinFile(name string, dependsOn ...string) *forge_types.FileMeta {
	return &forge_types.FileMeta{Name: ".woodpecker/" + name + ".yaml", Data: fmt.Appendf(nil, `
skip_clone: true
depends_on: [%[2]s]
steps:
  - name: %[1]s-fails
    image: dummy
    commands: ['echo %[1]s']
    environment:
      STEP_EXIT_CODE: '1'
    when:
      - evaluate: 'CI_PIPELINE_RERUNS == ""'
  - name: %[1]s-passes
    image: dummy
    commands: ['echo %[1]s']
    when:
      - evaluate: 'CI_PIPELINE_RERUNS != ""'
`, name, strings.Join(dependsOn, ", "))}
}

// restartJoin is a pipeline whose first failed and was restarted over MCP,
// while second runs. Second fails, and first passes in the restart, only once
// the test lets them.
type restartJoin struct {
	env                 *setup.ServerEnv
	s                   *agentSession
	original, restarted *model.Pipeline

	secondFails, firstPasses, thirdRuns func()
}

// joinCommit is the commit of the pipelines, whole, as a wait for it takes it.
const joinCommit = "0123456789abcdef0123456789abcdef01234567"

func newRestartJoin(t *testing.T, dependents ...*forge_types.FileMeta) *restartJoin {
	t.Helper()
	return newRestartJoinOf(t, append([]*forge_types.FileMeta{joinFile("first"), joinFile("second")}, dependents...)...)
}

func newRestartJoinOf(t *testing.T, files ...*forge_types.FileMeta) *restartJoin {
	t.Helper()
	gate := func() (<-chan struct{}, func()) {
		hold := make(chan struct{})
		open := sync.OnceFunc(func() { close(hold) })
		t.Cleanup(open)
		return hold, open
	}
	j := &restartJoin{}
	held := make(map[string]<-chan struct{})
	held["second-fails"], j.secondFails = gate()
	held["first-passes"], j.firstPasses = gate()
	held["third-runs"], j.thirdRuns = gate()

	j.env = setup.StartServer(t.Context(), t, files)
	agent := setup.StartAgent(t, j.env.GRPCAddr, setup.WithCapacity(4), setup.WithHeldSteps(held))
	setup.WaitForAgentRegistered(t, j.env.Store, agent)
	j.env.AllowOwner(t, true)
	// one of another repo, so that no id is the number
	other := &model.Repo{FullName: "other/repo", Owner: "other", Name: "repo", ForgeID: j.env.Fixtures.Repo.ForgeID, ForgeRemoteID: "other-repo"}
	require.NoError(t, j.env.Store.CreateRepo(other))
	require.NoError(t, j.env.Store.CreatePipeline(&model.Pipeline{RepoID: other.ID, Status: model.StatusSuccess}))
	draft := j.env.DummyPipeline(model.EventPush)
	draft.Commit = joinCommit
	var err error
	j.original, err = pipeline.Create(t.Context(), j.env.Store, j.env.Fixtures.Repo, draft)
	require.NoError(t, err)
	j.s = startAgentSession(t, &mcp.Bridge{Server: j.env.APIURL(t), Token: j.env.OwnerToken(t), Git: checkoutGit(j.env.Fixtures.Repo, "", "")})
	setup.WaitForStepRunning(t, j.env.Store, j.original.ID, "second-fails")
	waitForState(t, j.env, j.original, "first", model.StatusFailure)
	j.restarted = ciRestart(t, j.env, j.s, j.original)
	return j
}

// failSecond has second fail in the pipeline, after the restart was made.
func (j *restartJoin) failSecond(t *testing.T) {
	t.Helper()
	j.secondFails()
	waitForState(t, j.env, j.original, "second", model.StatusFailure)
}

func waitForState(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, workflow string, state model.StatusValue) {
	t.Helper()
	require.Eventually(t, func() bool { return workflowStates(t, env, p)[workflow] == state }, 20*time.Second, 20*time.Millisecond,
		"%s of #%d %s", workflow, p.Number, state)
}

// ciRestart restarts the failed workflows of the pipeline over MCP and gives
// the pipeline it names.
func ciRestart(t *testing.T, env *setup.ServerEnv, s *agentSession, p *model.Pipeline) *model.Pipeline {
	t.Helper()
	text := s.tool("ci_restart", map[string]any{"pipeline": p.ID})
	var asked, id int64
	_, err := fmt.Sscanf(text, "restarted the failed workflows of pipeline %d as pipeline %d", &asked, &id)
	require.NoError(t, err, text)
	restarted, err := env.Store.GetPipeline(id)
	require.NoError(t, err)
	return restarted
}

// TestRestartJoinsRunningRestart: first failed and runs again when second
// fails. Restarting the same pipeline, right after, runs second again and
// takes the run of first over.
func TestRestartJoinsRunningRestart(t *testing.T) {
	j := newRestartJoin(t)
	env, s, original, restarted := j.env, j.s, j.original, j.restarted
	again := s.tool("ci_restart", map[string]any{"pipeline": original.ID})
	assert.Contains(t, again, fmt.Sprintf("already restarted pipeline %d as pipeline %d", original.ID, restarted.ID), "a call sent again")
	plan, isError, err := s.session.Tool("ci_restart", map[string]any{"pipeline": original.ID, "plan": true})
	require.NoError(t, err)
	assert.True(t, isError)
	assert.Contains(t, plan, fmt.Sprintf("conflict: the failed workflows of this pipeline were restarted in #%d already, "+
		"and none failed since: wait for that one; cancel it only if it hangs, then restart that one: what passed in it does not run again", restarted.Number))
	assert.True(t, strings.HasSuffix(plan, fmt.Sprintf("\nnext: ci_wait pipeline=%d", restarted.ID)), plan)

	_, err = env.OwnerClient(t).RestartPlan(original.ID, woodpecker.RestartPlanOptions{})
	refused, ok := errors.AsType[*woodpecker.ClientError](err)
	require.True(t, ok, err)
	assert.Equal(t, restarted.ID, refused.PipelineID)

	j.failSecond(t)
	joined := ciRestart(t, env, s, original)
	require.NotEqual(t, restarted.ID, joined.ID)
	again = s.tool("ci_restart", map[string]any{"pipeline": original.ID})
	assert.Contains(t, again, fmt.Sprintf("already restarted pipeline %d as pipeline %d", original.ID, joined.ID))
	assert.Contains(t, again, fmt.Sprintf("waits for: first in #%d", restarted.Number))
	_, err = restartFailed(t, env, original, nil)
	require.ErrorIs(t, err, &pipeline.ErrConflict{})
	assert.ErrorContains(t, err, fmt.Sprintf("in #%d already, and none failed since", joined.Number))
	assert.False(t, workflowNamed(t, env, restarted, "first").State.IsDone(), "first is not stopped")
	j.firstPasses()

	finished := setup.WaitForPipelineStatus(t, env.Store, joined.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"second": model.StatusSuccess}, workflowStates(t, env, finished), "first did not run twice")
	require.Len(t, finished.ReusedWorkflows, 1)
	assert.Equal(t, restarted.Number, finished.ReusedWorkflows[0].PipelineNumber)
	ended := setup.WaitForPipeline(t, env.Store, restarted.ID)
	assert.Equal(t, model.StatusFailure, ended.Status, "second failed in the pipeline it took it over from")
	assert.Nil(t, ended.CancelInfo)

	told := s.tool("ci_status", map[string]any{"pipeline": restarted.ID})
	assert.Contains(t, told, fmt.Sprintf("restarted: second in #%d", joined.Number))

	// the two red ones name the one to go on with, and only that one counts for
	// the commit
	assert.Contains(t, told, fmt.Sprintf("next: ci_wait pipeline=%d", joined.ID))
	setup.WaitForPipelineStatus(t, env.Store, original.ID, model.StatusFailure, 20*time.Second)
	told = s.tool("ci_wait", map[string]any{"pipeline": original.ID})
	assert.True(t, strings.HasPrefix(told, "END failure\n"), told)
	assert.Contains(t, told, fmt.Sprintf("next: ci_wait pipeline=%d", joined.ID))
	told = s.tool("ci_wait", map[string]any{"commit": joinCommit})
	assert.True(t, strings.HasPrefix(told, "END success\n"), told)
	assert.Equal(t, 2, strings.Count(told, fmt.Sprintf("superseded by #%d", joined.Number)), told)

	// each workflow has one pipeline that tells the forge its state
	first, second := workflowNamed(t, env, original, "first"), workflowNamed(t, env, original, "second")
	assert.Equal(t, restarted.Number, first.SupersededBy)
	assert.Equal(t, joined.Number, second.SupersededBy)
	env.Statuses.WaitForLast(t, workflowNamed(t, env, restarted, "first").ID, model.StatusSuccess, 10*time.Second)
	env.Statuses.WaitForLast(t, workflowNamed(t, env, joined, "second").ID, model.StatusSuccess, 10*time.Second)
}

// TestRestartJoinsEndedRestart: first passed in the restart, which ended red
// with second: restarting the pipeline runs second only.
func TestRestartJoinsEndedRestart(t *testing.T) {
	j := newRestartJoin(t)
	env, s, original, restarted := j.env, j.s, j.original, j.restarted
	j.firstPasses()
	waitForState(t, env, restarted, "first", model.StatusSuccess)
	j.failSecond(t)
	setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusFailure, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"first": model.StatusSuccess}, workflowStates(t, env, restarted))

	joined := ciRestart(t, env, s, original)
	finished := setup.WaitForPipelineStatus(t, env.Store, joined.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"second": model.StatusSuccess}, workflowStates(t, env, finished), "first did not run again")
	assert.Equal(t, restarted.Number, joined.Parent)
}

// TestRestartJoinsCanceledRestart: a restart canceled is passed over: both run.
func TestRestartJoinsCanceledRestart(t *testing.T) {
	j := newRestartJoin(t)
	env, s, original, restarted := j.env, j.s, j.original, j.restarted
	forge, err := env.Manager.ForgeByID(env.Fixtures.Forge.ID)
	require.NoError(t, err)
	require.NoError(t, pipeline.Cancel(t.Context(), forge, env.Store, env.WorkflowEnd, env.Fixtures.Repo, env.Fixtures.Owner,
		reload(t, env, restarted), &model.CancelInfo{CanceledByUser: "someone"}))
	j.failSecond(t)

	joined := ciRestart(t, env, s, original)
	j.firstPasses()
	finished := setup.WaitForPipelineStatus(t, env.Store, joined.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"first": model.StatusSuccess, "second": model.StatusSuccess}, workflowStates(t, env, finished))
	assert.Equal(t, original.Number, joined.Parent)
}

// TestRestartJoinsWithDependents: what depends on second alone runs with it.
// What depends on both cannot, as first still runs in the restart: it awaits
// one more, which runs nothing else.
func TestRestartJoinsWithDependents(t *testing.T) {
	j := newRestartJoin(t, joinFile("after-second", "second"), joinFile("after-both", "first", "second"))
	env, s, original := j.env, j.s, j.original
	j.failSecond(t)
	joined := ciRestart(t, env, s, original)
	j.firstPasses()
	finished := setup.WaitForPipelineStatus(t, env.Store, joined.ID, model.StatusFailure, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"second": model.StatusSuccess, "after-second": model.StatusSuccess}, workflowStates(t, env, finished))

	last := ciRestart(t, env, s, joined)
	finished = setup.WaitForPipelineStatus(t, env.Store, last.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"after-both": model.StatusSuccess}, workflowStates(t, env, finished))
}

// TestRestartJoinsAtOnce: of two restarts of second at once, of the pipeline
// and of its restart, one is made.
func TestRestartJoinsAtOnce(t *testing.T) {
	j := newRestartJoin(t)
	env, original, restarted := j.env, j.original, j.restarted
	j.failSecond(t)
	original, restarted = reload(t, env, original), reload(t, env, restarted)

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, p := range []*model.Pipeline{original, restarted} {
		wg.Go(func() { _, errs[i] = restartFailed(t, env, p, nil) })
	}
	wg.Wait()
	made := 0
	for _, err := range errs {
		if err == nil {
			made++
			continue
		}
		assert.ErrorIs(t, err, &pipeline.ErrConflict{})
	}
	assert.Equal(t, 1, made)
}

// thirdFile is a workflow that runs until the test lets it pass.
var thirdFile = &forge_types.FileMeta{Name: ".woodpecker/third.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: third-runs
    image: dummy
    commands: [echo third]
`)}

// TestRestartKeepsWhatAwaits: what depends on first and third runs neither in
// the first restart, as third still runs, nor in the second, which only takes
// it over: that one does not pass, though all that ran did.
func TestRestartKeepsWhatAwaits(t *testing.T) {
	j := newRestartJoin(t, thirdFile, joinFile("after", "first", "third"))
	env, s, original := j.env, j.s, j.original
	setup.WaitForStepRunning(t, env.Store, original.ID, "third-runs")
	j.failSecond(t)
	joined := ciRestart(t, env, s, original)
	assert.Equal(t, j.restarted.Number, joined.Parent)
	j.firstPasses()
	j.thirdRuns()
	finished := setup.WaitForPipeline(t, env.Store, joined.ID)
	assert.Equal(t, model.StatusFailure, finished.Status, "after never ran")
	assert.Equal(t, map[string]model.StatusValue{"second": model.StatusSuccess}, workflowStates(t, env, finished))
	assert.Contains(t, s.tool("ci_status", map[string]any{"pipeline": joined.ID}), "awaits another restart: after")

	last := ciRestart(t, env, s, joined)
	finished = setup.WaitForPipelineStatus(t, env.Store, last.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"after": model.StatusSuccess}, workflowStates(t, env, finished))
}

// TestRestartFailureOfTakenOver: a wait for a failure of a restart wakes when a
// workflow it took over fails, in the pipeline that runs it.
func TestRestartFailureOfTakenOver(t *testing.T) {
	j := newRestartJoin(t)
	watching := make(chan struct{})
	signal := sync.OnceFunc(func() { close(watching) })
	view.WaitWatching.Store(&signal)
	defer view.WaitWatching.Store(nil)
	type answer struct {
		text string
		err  error
	}
	waited := make(chan answer, 1)
	go func() {
		text, _, err := j.s.session.Tool("ci_wait", map[string]any{"pipeline": j.restarted.ID, "until": "failed", "timeout_s": 60})
		waited <- answer{text, err}
	}()
	select {
	case <-watching:
	case <-time.After(20 * time.Second):
		t.Fatal("the wait does not watch the events")
	}
	view.WaitWatching.Store(nil)
	j.failSecond(t)
	select {
	case got := <-waited:
		require.NoError(t, got.err)
		assert.True(t, strings.HasPrefix(got.text, "MET failed · workflow_failed"), got.text)
	case <-time.After(20 * time.Second):
		t.Fatal("the wait did not wake")
	}
	assert.False(t, reload(t, j.env, j.restarted).Status.IsDone(), "first still runs in it")
}

// TestRestartMatrixVariant: of a matrix, each variant is restarted by itself, and
// told by its variables.
func TestRestartMatrixVariant(t *testing.T) {
	file := joinFile("${WHO}")
	file.Name = ".woodpecker/matrix.yaml"
	file.Data = append(file.Data, []byte("matrix:\n  WHO: [first, second]\n")...)
	j := newRestartJoinOf(t, file)
	env, s, original := j.env, j.s, j.original
	assert.Equal(t, map[string]model.StatusValue{"first": model.StatusRunning}, startedStates(t, env, j.restarted))
	j.failSecond(t)
	joined := ciRestart(t, env, s, original)
	told := s.tool("ci_status", map[string]any{"pipeline": joined.ID})
	assert.Contains(t, told, fmt.Sprintf("waits for: matrix WHO=first in #%d", j.restarted.Number))
	told = s.tool("ci_status", map[string]any{"pipeline": original.ID})
	assert.Contains(t, told, fmt.Sprintf("matrix WHO=first in #%d · matrix WHO=second in #%d", j.restarted.Number, joined.Number))
	j.firstPasses()
	finished := setup.WaitForPipelineStatus(t, env.Store, joined.ID, model.StatusSuccess, 20*time.Second)
	assert.Equal(t, map[string]model.StatusValue{"second": model.StatusSuccess}, workflowStates(t, env, finished))
}

// startedStates are the workflows of a pipeline, all running.
func startedStates(t *testing.T, env *setup.ServerEnv, p *model.Pipeline) map[string]model.StatusValue {
	t.Helper()
	for name := range workflowStates(t, env, p) {
		waitForState(t, env, p, name, model.StatusRunning)
	}
	return workflowStates(t, env, p)
}

// TestCancelTellsWhoWaits: canceling the pipeline a restart waits for tells so;
// canceling the restart tells what runs on. Each in a server of its own: a
// second one beside it would write the server.Config the first reads.
func TestCancelTellsWhoWaits(t *testing.T) {
	t.Run("what a restart waits for", func(t *testing.T) {
		j := newRestartJoin(t)
		j.failSecond(t)
		joined := ciRestart(t, j.env, j.s, j.original)
		told := j.s.tool("ci_cancel", map[string]any{"pipeline": j.restarted.ID})
		assert.Contains(t, told, fmt.Sprintf("pipeline %d #%d waits for first here and will not pass", joined.ID, joined.Number))
	})
	t.Run("the restart", func(t *testing.T) {
		j := newRestartJoin(t)
		j.failSecond(t)
		joined := ciRestart(t, j.env, j.s, j.original)
		told := j.s.tool("ci_cancel", map[string]any{"pipeline": joined.ID})
		assert.Contains(t, told, fmt.Sprintf("runs on: first in #%d", j.restarted.Number))
	})
}

// TestRestartTakesTheVariablesAsked: a restart has the variables of the pipeline
// it is asked of and those given with it, not those of the restart it goes on
// from.
func TestRestartTakesTheVariablesAsked(t *testing.T) {
	j := newRestartJoinOf(t, joinFile("first"), &forge_types.FileMeta{Name: ".woodpecker/second.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: second-fails
    image: dummy
    commands: [echo second]
    environment:
      STEP_EXIT_CODE: '1'
`)})
	j.firstPasses()
	j.failSecond(t)
	setup.WaitForPipeline(t, j.env.Store, j.original.ID)
	joined, err := restartFailed(t, j.env, j.original, map[string]string{"TIER": "full"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"TIER": "full"}, joined.AdditionalVariables)
	waitForState(t, j.env, joined, "second", model.StatusFailure)

	last, err := restartFailed(t, j.env, reload(t, j.env, j.original), map[string]string{"SEED": "7"})
	require.NoError(t, err)
	assert.Equal(t, joined.Number, last.Parent)
	assert.Equal(t, map[string]string{"SEED": "7"}, last.AdditionalVariables)
	setup.WaitForPipeline(t, j.env.Store, last.ID)
}
