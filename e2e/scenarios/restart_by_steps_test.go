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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// bySteps is a workflow whose test takes the packages of its build and passes in
// pipeline 4.
var bySteps = []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: build
    image: dummy
    environment: { STEP_FILES: '[{"path": "build/a.deb", "content": "a package"}]' }
    commands: [echo building]
    outputs: { packages: build }
  - name: smoke
    image: dummy
    commands: [echo smoke]
    inputs: []
  - name: test
    image: dummy
    environment: { STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/4/0}' }
    commands: [echo testing]
    inputs: [build/packages]
  - name: report
    image: dummy
    commands: [echo report]
    inputs: []
  - name: logs
    image: dummy
    commands: [echo logs]
    on_finish: true
    inputs: []
`)}}

// TestRestartOnOtherCode: the clone of each pipeline leaves another commit. The restart
// does not go on with that, and the next one runs all of it on the code there is.
func TestRestartOnOtherCode(t *testing.T) {
	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
clone: [ { name: git, image: docker.io/woodpeckerci/plugin-git:latest, failure: ignore, environment: { STEP_BUILT_COMMIT: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa${CI_PIPELINE_NUMBER}' } } ]
steps:
  - name: build
    image: dummy
    commands: [echo building]
    inputs: []
  - name: test
    image: dummy
    environment: { STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/3/0}' }
    commands: [echo testing]
    inputs: []
`)}})
	restart := func(p *model.Pipeline) *model.Pipeline {
		t.Helper()
		restarted, err := pipeline.RestartFailed(t.Context(), env.Store, p, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
		require.NoError(t, err)
		return setup.WaitForPipeline(t, env.Store, restarted.ID)
	}
	second := restart(setup.WaitForPipeline(t, env.Store, created.ID))
	assert.Equal(t, model.StatusFailure, second.Status)
	assert.Equal(t, map[string]model.StatusValue{"git": model.StatusFailure, "test": model.StatusSkipped}, stepStates(t, env, second))
	clone := setup.WaitForStep(t, env.Store, second, "git")
	assert.Contains(t, clone.Error, "the steps that passed ran on "+strings.Repeat("a", 39)+"1, the clone has "+strings.Repeat("a", 39)+"2 now")

	third := restart(second)
	assert.Equal(t, model.StatusSuccess, third.Status)
	assert.Equal(t, map[string]model.StatusValue{"git": model.StatusSuccess, "build": model.StatusSuccess, "test": model.StatusSuccess}, stepStates(t, env, third))
	workflows, err := env.Store.WorkflowList(third)
	require.NoError(t, err)
	assert.Equal(t, "checkout_changed", workflows[0].Restart.WholeReason)
}

func stepStates(t *testing.T, env *setup.ServerEnv, p *model.Pipeline) map[string]model.StatusValue {
	t.Helper()
	steps, err := env.Store.StepList(p.ID)
	require.NoError(t, err)
	states := make(map[string]model.StatusValue, len(steps))
	for _, s := range steps {
		states[s.Name] = s.State
	}
	return states
}

// TestRestartBySteps: what passed does not run again, in the first restart nor in the
// one of that, and tells where it ran.
func TestRestartBySteps(t *testing.T) {
	env, created := startInputs(t, bySteps)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	require.Equal(t, model.StatusFailure, first.Status)
	build := setup.WaitForStep(t, env.Store, first, "build")
	client := env.OwnerClient(t)

	plan, err := client.RestartPlan(first.ID, woodpecker.RestartPlanOptions{})
	require.NoError(t, err)
	summary, err := client.PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{FailedOnly: true, PlanKey: plan.Key})
	require.NoError(t, err)
	require.Len(t, summary.Workflows, 1)
	goes := summary.Workflows[0].Restart
	require.NotNil(t, goes)
	assert.Equal(t, "goes on from test, 2 steps not run again (#1)", goes.Text)
	require.Len(t, goes.Credited, 2)
	assert.Equal(t, woodpecker.CreditedStepView{
		StepID: build.ID, PipelineNumber: 1, PipelineID: first.ID, Name: "build", Kind: "step", Status: "success", StartedAt: goes.Credited[0].StartedAt, FinishedAt: goes.Credited[0].FinishedAt,
	}, goes.Credited[0])
	second := setup.WaitForPipeline(t, env.Store, summary.ID)
	require.Equal(t, model.StatusFailure, second.Status)
	assert.Equal(t, map[string]model.StatusValue{
		"test": model.StatusFailure, "report": model.StatusSkipped, "logs": model.StatusSuccess,
	}, stepStates(t, env, second))

	// its page has what it goes on from, and the files of the step it credits
	var page view.PipelineSummary
	readAPI(t, env, fmt.Sprintf("/api/v2/pipelines/%d", second.ID), &page)
	assert.True(t, page.MayRestart)
	assert.Equal(t, 2, page.StepsCredited)
	assert.Equal(t, first.ID, page.Workflows[0].Restart.Credited[0].PipelineID)
	require.NotNil(t, page.Restart)
	assert.Equal(t, []string{"test"}, page.Restart.FromSteps)
	assert.Equal(t, 2, page.Restart.TriesTotal)
	require.Len(t, page.Restart.Tries, 2)
	assert.Equal(t, []int64{first.ID, second.ID}, []int64{page.Restart.Tries[0].ID, page.Restart.Tries[1].ID})
	require.Len(t, page.Restart.Tries[0].FailedSteps, 1)
	assert.Equal(t, "test", page.Restart.Tries[0].FailedSteps[0].Name)
	var kept view.OutputsPage
	readAPI(t, env, fmt.Sprintf("/api/v2/pipelines/%d/outputs", second.ID), &kept)
	require.Len(t, kept.Outputs, 1)
	assert.Equal(t, []any{"packages", build.ID, int64(1)}, []any{kept.Outputs[0].Name, kept.Outputs[0].StepID, kept.Outputs[0].PipelineNumber})
	require.Len(t, plan.Workflows, 1)
	assert.Equal(t, ".woodpecker/pkg.yaml", plan.Workflows[0].File)

	// that plan is done: it is told what is to do now, and nothing is made
	_, err = client.PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{FailedOnly: true, PlanKey: plan.Key})
	var refused *woodpecker.ClientError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, 409, refused.StatusCode)
	require.NotNil(t, refused.Plan)
	assert.Equal(t, second.ID, refused.Plan.FromID)
	assert.NotEqual(t, plan.Key, refused.Plan.Key)
	count, err := env.Store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 2, count, "though its number, 3, is given")

	// asked of the first, over MCP, it goes on from the second
	s := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(env.Fixtures.Repo, "", "")})
	text := s.tool("ci_restart", map[string]any{"pipeline": first.ID})
	var asked, id int64
	_, err = fmt.Sscanf(text, "restarted the failed workflows of pipeline %d as pipeline %d", &asked, &id)
	require.NoError(t, err, text)
	assert.Contains(t, text, "pkg goes on from test, 2 steps not run again (#1)")
	assert.Contains(t, s.tool("ci_status", map[string]any{"pipeline": id}), "try 3, after #2 failure at test · #1 failure at test")
	third := setup.WaitForPipeline(t, env.Store, id)
	require.Equal(t, model.StatusSuccess, third.Status)
	assert.Equal(t, map[string]model.StatusValue{
		"test": model.StatusSuccess, "report": model.StatusSuccess, "logs": model.StatusSuccess,
	}, stepStates(t, env, third))
	inputs := settledInputs(t, env, setup.WaitForStep(t, env.Store, third, "test"))
	require.Len(t, inputs, 1)
	assert.Equal(t, model.InputDelivered, inputs[0].State, inputs[0].Reason)
	assert.EqualValues(t, 1, inputs[0].FromPipeline)

	// a log that is gone is told of, and no step runs for it
	require.NoError(t, env.Store.DeletePipeline(first))
	summary, err = client.PipelineSummary(third.ID)
	require.NoError(t, err)
	assert.True(t, summary.Workflows[0].Restart.Credited[0].LogGone)
}

// TestRestartOfTheLogsOfATest: a step that collects the logs of a test failed, so the test
// runs again with it, and the build does not. Then a finalizer did that names the test it
// looks at. What notifies runs alone.
func TestRestartOfTheLogsOfATest(t *testing.T) {
	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
steps:
  build: { image: dummy, commands: [echo building], depends_on: [], inputs: [] }
  test: { image: dummy, commands: [echo testing], depends_on: [build], inputs: [] }
  testlog:
    image: dummy
    environment: { STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/2/0}' }
    commands: [echo logs]
    depends_on: [test]
    inputs: []
    when: { status: [success, failure] }
  notify:
    image: dummy
    environment: { STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/3/0}' }
    commands: [echo told]
    depends_on: [build]
    inputs: []
    when: { status: [success, failure] }
    on_restart: alone
  crash:
    image: dummy
    environment: { STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/3/0}' }
    commands: [echo cores]
    on_finish: true
    depends_on: [test]
    inputs: []
`)}})
	restart := func(p *model.Pipeline) (*woodpecker.PipelineSummary, *model.Pipeline) {
		t.Helper()
		restarted, err := env.OwnerClient(t).PipelineRestart(p.ID, woodpecker.PipelineRestartOptions{FailedOnly: true})
		require.NoError(t, err)
		return restarted, setup.WaitForPipeline(t, env.Store, restarted.ID)
	}
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	require.Equal(t, model.StatusFailure, first.Status)

	told, second := restart(first)
	goes := told.Workflows[0].Restart
	require.NotNil(t, goes)
	assert.Contains(t, goes.Text, "goes on from test")
	assert.Equal(t, []woodpecker.StepAgainView{{
		Step: "test", Reason: "judged", Why: "it passed, but testlog runs again, which may look at what it left on the machine",
	}}, goes.Again)
	assert.Equal(t, map[string]model.StatusValue{
		"test": model.StatusSuccess, "testlog": model.StatusSuccess, "notify": model.StatusFailure, "crash": model.StatusFailure,
	}, stepStates(t, env, second))

	_, third := restart(second)
	assert.Equal(t, model.StatusSuccess, third.Status)
	assert.Equal(t, map[string]model.StatusValue{
		"test": model.StatusSuccess, "notify": model.StatusSuccess, "crash": model.StatusSuccess,
	}, stepStates(t, env, third), "the logs of the test passed, and need not run again")
}

// TestRestartOfTwoWorkflows: of two workflows with steps of the same names, that failed at
// different ones, each goes on from its own in one restart; the one that passed is taken over.
func TestRestartOfTwoWorkflows(t *testing.T) {
	env, created := startInputs(t, []*forge_types.FileMeta{
		{Name: ".woodpecker/a.yaml", Data: []byte(`
skip_clone: true
steps:
  - { name: prep, image: dummy, commands: [x], outputs: { data: out }, environment: { STEP_FILES: '[{"path": "out/a", "content": "of a"}]' } }
  - { name: build, image: dummy, commands: [x], inputs: [prep/data] }
  - { name: smoke, image: dummy, commands: [x], inputs: [prep/data], environment: { STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/2/0}' } }
`)},
		{Name: ".woodpecker/b.yaml", Data: []byte(`
skip_clone: true
steps:
  - { name: prep, image: dummy, commands: [x], outputs: { data: out }, environment: { STEP_FILES: '[{"path": "out/a", "content": "of b"}]' } }
  - { name: build, image: dummy, commands: [x], inputs: [prep/data], environment: { STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/2/0}' } }
  - { name: smoke, image: dummy, commands: [x], inputs: [prep/data] }
`)},
		{Name: ".woodpecker/c.yaml", Data: []byte(`
skip_clone: true
steps:
  - { name: prep, image: dummy, commands: [x], outputs: { data: out }, environment: { STEP_FILES: '[{"path": "out/a", "content": "of c"}]' } }
  - { name: build, image: dummy, commands: [x], inputs: [prep/data] }
  - { name: smoke, image: dummy, commands: [x], inputs: [prep/data] }
`)},
	})
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	require.Equal(t, model.StatusFailure, first.Status)
	client := env.OwnerClient(t)
	ran, err := client.PipelineSummary(first.ID)
	require.NoError(t, err)
	stepID := make(map[string]int64) // of the first run, by workflow/step
	for _, w := range ran.Workflows {
		for _, s := range w.Steps {
			stepID[w.Name+"/"+s.Name] = s.ID
		}
	}

	plan, err := client.RestartPlan(first.ID, woodpecker.RestartPlanOptions{})
	require.NoError(t, err)
	assert.Nil(t, plan.EstimateS, "b/smoke never ran: how long it takes is not known")

	made, err := client.PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{FailedOnly: true})
	require.NoError(t, err)
	second := setup.WaitForPipeline(t, env.Store, made.ID)
	assert.Equal(t, model.StatusSuccess, second.Status)
	assert.EqualValues(t, 2, second.Number)

	// a summary may be of a moment ago
	var summary *woodpecker.PipelineSummary
	require.Eventually(t, func() bool {
		summary, err = client.PipelineSummary(second.ID)
		return err == nil && summary.StepsOK == 3
	}, 10*time.Second, 50*time.Millisecond)
	type went struct {
		from     string
		credited []int64
		steps    []string
	}
	got := make(map[string]went)
	for _, w := range summary.Workflows {
		require.NotNil(t, w.Restart, w.Name)
		is := went{from: w.Restart.FromStep}
		for _, s := range w.Restart.Credited {
			is.credited = append(is.credited, s.StepID)
		}
		for _, s := range w.Steps {
			is.steps = append(is.steps, s.Name)
			// with the files of its own workflow, though step and output have one name in both
			inputs := settledInputs(t, env, &model.Step{ID: s.ID})
			require.Len(t, inputs, 1)
			assert.Equal(t, model.InputDelivered, inputs[0].State)
			assert.Equal(t, stepID[w.Name+"/prep"], inputs[0].FromStepID, "%s/%s", w.Name, s.Name)
		}
		got[w.Name] = is
	}
	assert.Equal(t, map[string]went{
		"a": {"smoke", []int64{stepID["a/prep"], stepID["a/build"]}, []string{"smoke"}},
		"b": {"build", []int64{stepID["b/prep"]}, []string{"build", "smoke"}},
	}, got)
	require.Len(t, summary.Reused, 1)
	assert.Equal(t, "c", summary.Reused[0].Name)
	require.NotNil(t, summary.Restart)
	assert.ElementsMatch(t, []string{"build", "smoke"}, summary.Restart.FromSteps)
	assert.Equal(t, 3, summary.StepsCredited)
}

// TestRestartSaves: what a restart saves is no more than the whole run took, though steps
// ran at once.
func TestRestartSaves(t *testing.T) {
	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
skip_clone: true
steps:
  - { name: build, image: dummy, commands: [x], environment: { SLEEP: 2s }, depends_on: [] }
  - { name: lint, image: dummy, commands: [x], environment: { SLEEP: 2s }, depends_on: [] }
  - { name: test, image: dummy, commands: [x], environment: { STEP_EXIT_CODE: '1' }, depends_on: [build, lint], inputs: [] }
`)}})
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, first, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
	require.NoError(t, err)
	setup.WaitForPipeline(t, env.Store, restarted.ID)
	summary, err := env.OwnerClient(t).PipelineSummary(restarted.ID)
	require.NoError(t, err)
	require.NotNil(t, summary.Restart)
	assert.Equal(t, 2, summary.StepsCredited)
	assert.Positive(t, summary.Restart.SavedS)
	assert.LessOrEqual(t, summary.Restart.SavedS, first.Finished-first.Started)
}

// TestPlanOfAReader: who may only read gets the plan, without its key, and no restart.
func TestPlanOfAReader(t *testing.T) {
	env, created := startInputs(t, bySteps)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	env.AllowOwner(t, false)
	client := env.OwnerClient(t)
	plan, err := client.RestartPlan(first.ID, woodpecker.RestartPlanOptions{})
	require.NoError(t, err)
	assert.Empty(t, plan.Key)
	assert.Equal(t, view.RestartPlanOfReader, plan.Next)
	require.Len(t, plan.Workflows, 1)
	assert.Equal(t, "test", plan.Workflows[0].FromStep)
	assert.Equal(t, 2, plan.Workflows[0].Credited)
	_, err = client.PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{FailedOnly: true})
	require.ErrorContains(t, err, "push access")
}

// TestPlanOfAReadingBot: a bot token that only reads gets the plan as a reader does, though
// its owner may push.
func TestPlanOfAReadingBot(t *testing.T) {
	env, created := startInputs(t, bySteps)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	for scope, may := range map[string]bool{woodpecker.BotScopeRead: false, woodpecker.BotScopeRestart: true} {
		bot, err := env.OwnerBrowserClient(t).BotTokenCreate(woodpecker.BotTokenCreateOptions{Name: scope, Scopes: []string{scope}})
		require.NoError(t, err)
		client := env.BotClient(t, bot.Token)
		plan, err := client.RestartPlan(first.ID, woodpecker.RestartPlanOptions{})
		require.NoError(t, err, scope)
		require.Len(t, plan.Workflows, 1, scope)
		assert.Equal(t, "test", plan.Workflows[0].FromStep, scope)
		assert.Equal(t, may, plan.Key != "", scope)
		assert.Equal(t, !may, plan.Next == view.RestartPlanOfReader, scope)
		if !may {
			_, err = client.PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{FailedOnly: true})
			require.ErrorContains(t, err, "missing scope")
		}
	}
}

// TestStatusOfARestart: the forge is told where a workflow that went on failed, and from
// where one passed.
func TestStatusOfARestart(t *testing.T) {
	env := setup.StartDescribedServer(t.Context(), t, bySteps, forge.Capabilities{StatusDescriptionMax: 140})
	setup.WaitForAgentRegistered(t, env.Store, setup.StartAgent(t, env.GRPCAddr))
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	last := setup.WaitForPipeline(t, env.Store, created.ID)
	for _, want := range []string{"Failed at test, 2 steps not run again (#1)", "Failed at test, 2 steps not run again (#1)", "Passed from test on, 2 steps not run again (#1)"} {
		restarted, err := pipeline.RestartFailed(t.Context(), env.Store, last, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
		require.NoError(t, err)
		last = setup.WaitForPipeline(t, env.Store, restarted.ID)
		workflows, err := env.Store.WorkflowList(last)
		require.NoError(t, err)
		assert.Eventually(t, func() bool { return slices.Contains(env.Statuses.Described(workflows[0].ID), want) },
			10*time.Second, 20*time.Millisecond, "%q", want)
	}
}

// readAPI reads what the API answers the owner.
func readAPI(t *testing.T, env *setup.ServerEnv, path string, to any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.APIURL(t)+path, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.NewDecoder(resp.Body).Decode(to))
}

// TestRestartByAKeyOverMCP: the key of a plan makes that restart or none, whoever made
// another since. A call with it sent again tells the pipeline it made.
func TestRestartByAKeyOverMCP(t *testing.T) {
	files := []*forge_types.FileMeta{{Name: bySteps[0].Name, Data: bytes.Replace(bySteps[0].Data, []byte("NUMBER/4/0"), []byte("NUMBER/5/0"), 1)}}
	env, created := startInputs(t, files)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	client := env.OwnerClient(t)
	s := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(env.Fixtures.Repo, "", "")})
	keyed := func(key string) map[string]any { return map[string]any{"pipeline": first.ID, "plan_key": key} }
	plan, err := client.RestartPlan(first.ID, woodpecker.RestartPlanOptions{})
	require.NoError(t, err)

	other, err := client.PipelineRestart(first.ID, woodpecker.PipelineRestartOptions{FailedOnly: true, FromStart: true})
	require.NoError(t, err)
	setup.WaitForPipeline(t, env.Store, other.ID)
	for _, key := range []string{plan.Key, "zzz"} {
		text, isError, err := s.session.Tool("ci_restart", keyed(key))
		require.NoError(t, err)
		assert.True(t, isError, text)
		assert.NotContains(t, text, "already restarted")
		assert.Contains(t, text, "goes on from step test", "the plan of now")
	}

	plan, err = client.RestartPlan(first.ID, woodpecker.RestartPlanOptions{})
	require.NoError(t, err)
	assert.Equal(t, other.ID, plan.FromID)
	text := s.tool("ci_restart", keyed(plan.Key))
	var asked, id int64
	_, err = fmt.Sscanf(text, "restarted the failed workflows of pipeline %d as pipeline %d", &asked, &id)
	require.NoError(t, err, text)
	already := fmt.Sprintf("already restarted pipeline %d as pipeline %d", first.ID, id)
	assert.Contains(t, s.tool("ci_restart", keyed(plan.Key)), already)
	require.Equal(t, model.StatusSuccess, setup.WaitForPipeline(t, env.Store, id).Status)
	assert.Contains(t, s.tool("ci_restart", keyed(plan.Key)), already)
	assert.Contains(t, s.tool("ci_restart", map[string]any{"pipeline": first.ID}), already)
	told := s.tool("ci_restart", map[string]any{"pipeline": first.ID, "plan": true})
	assert.Contains(t, told, "its failed workflows passed in #5 already")
	assert.Contains(t, told, fmt.Sprintf("\npassed already: pipeline %d #5", id))
	assert.NotContains(t, s.tool("ci_restart", map[string]any{"pipeline": first.ID, "run": "smoke"}), "already", "another restart than the one made")
}

// TestRestartWithAnIdempotencyKey: the key is that of one request, with all it asks.
func TestRestartWithAnIdempotencyKey(t *testing.T) {
	env, created := startInputs(t, bySteps)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	ask := func(body string) (status int, replayed string, id int64) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			fmt.Sprintf("%s/api/v2/pipelines/%d/restart", env.APIURL(t), first.ID), strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "one")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		var made struct {
			ID int64 `json:"id"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&made))
		return resp.StatusCode, resp.Header.Get("Idempotent-Replayed"), made.ID
	}
	status, replayed, id := ask(`{"failed_only":true}`)
	require.Equal(t, http.StatusCreated, status)
	assert.Empty(t, replayed)
	status, replayed, again := ask(`{"failed_only":true}`)
	assert.Equal(t, http.StatusCreated, status)
	assert.Equal(t, "true", replayed)
	assert.Equal(t, id, again)
	for _, other := range []string{`{"failed_only":true,"run":["build"]}`, `{"failed_only":true,"from_start":true}`, `{"failed_only":true,"plan_key":"x"}`} {
		status, replayed, _ = ask(other)
		assert.Equal(t, http.StatusConflict, status, other)
		assert.Empty(t, replayed, other)
	}
}

// TestRestartFromStart: asked for, every step runs.
func TestRestartFromStart(t *testing.T) {
	env, created := startInputs(t, bySteps)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, first, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{FromStart: true})
	require.NoError(t, err)
	ended := setup.WaitForPipeline(t, env.Store, restarted.ID)
	workflows, err := env.Store.WorkflowGetTree(ended)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	require.NotNil(t, workflows[0].Restart)
	assert.Equal(t, "asked", workflows[0].Restart.WholeReason)
	assert.Empty(t, workflows[0].ReusedSteps)
	assert.Len(t, stepStates(t, env, ended), 5)
}

// noOrg is a store that reads no org: the tasks of a pipeline stored are not made.
type noOrg struct{ store.Store }

func (noOrg) OrgGet(int64) (*model.Org, error) { return nil, errors.New("no room") }

// TestRestartThatFailsIsNone: one that could not be set up took nothing over, and the
// next goes on from what it was made out of.
func TestRestartThatFailsIsNone(t *testing.T) {
	env, created := startInputs(t, bySteps)
	first := setup.WaitForPipeline(t, env.Store, created.ID)
	failed, err := pipeline.RestartFailed(t.Context(), noOrg{env.Store}, first, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
	require.NoError(t, err)
	assert.Equal(t, model.StatusError, failed.Status)
	workflows, err := env.Store.WorkflowList(first)
	require.NoError(t, err)
	assert.Zero(t, workflows[0].SupersededBy)

	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, first, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
	require.NoError(t, err)
	ended := setup.WaitForPipeline(t, env.Store, restarted.ID)
	assert.EqualValues(t, 3, ended.Number)
	assert.Equal(t, map[string]model.StatusValue{ // as in every pipeline before the 4th
		"test": model.StatusFailure, "report": model.StatusSkipped, "logs": model.StatusSuccess,
	}, stepStates(t, env, ended))
	workflows, err = env.Store.WorkflowList(first)
	require.NoError(t, err)
	assert.Equal(t, restarted.Number, workflows[0].SupersededBy)
}

// expiredOutputs is a store where the time of the files of the step is over.
type expiredOutputs struct {
	store.Store
	step int64
}

func (s expiredOutputs) OutputsOfStep(id int64) ([]*model.StepOutput, error) {
	outputs, err := s.Store.OutputsOfStep(id)
	if id == s.step {
		for _, o := range outputs {
			o.Expires = 1
		}
	}
	return outputs, err
}

// TestRestartByStepsDocker: each pipeline runs on an agent of its own, that ends with
// it: the next one has nothing of it but the packages of the build. Once their time is
// over the build runs again with what comes after it, not what passed before. It runs where
// STRATIM_E2E_DOCKER is set, as TestInputsDocker.
func TestRestartByStepsDocker(t *testing.T) {
	if os.Getenv("STRATIM_E2E_DOCKER") == "" {
		t.Skip("STRATIM_E2E_DOCKER is not set")
	}
	// a clone plugin the server knows
	const plugin = "stratim-e2e-clone:1"
	build := exec.CommandContext(t.Context(), "docker", "build", "-t", plugin, "-")
	build.Stdin = strings.NewReader(`FROM busybox
ENTRYPOINT ["sh", "-c", "mkdir .git && echo 1234567890123456789012345678901234567890 > .git/HEAD && echo cloned in $CI_PIPELINE_NUMBER > source"]
`)
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	t.Cleanup(func() { _ = exec.CommandContext(context.WithoutCancel(t.Context()), "docker", "rmi", plugin).Run() })
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(`
clone: [ { name: git, image: 'stratim-e2e-clone:1' } ]
steps:
  - name: smoke
    image: busybox
    commands: [test -f source]
    inputs: []
  - name: build
    image: busybox
    commands: [mkdir build && echo a package of $CI_PIPELINE_NUMBER > build/a.deb && echo left > leftover]
    inputs: []
    outputs: { packages: build }
  - name: test
    image: busybox
    commands:
      - echo "tests $(cat build/a.deb), $(cat source), of" $(ls)
      - test $CI_PIPELINE_NUMBER -eq 3
    inputs: [build/packages]
  - name: logs
    image: busybox
    commands: [echo collected]
    on_finish: true
    inputs: []
`)}})
	server.Config.Pipeline.TrustedClonePlugins = append(server.Config.Pipeline.TrustedClonePlugins, plugin)
	// run waits for the pipeline, which an agent new for it runs, and tells what its
	// test had and which steps it ran.
	run := func(id int64, want model.StatusValue) (*model.Pipeline, string, map[string]model.StatusValue) {
		t.Helper()
		agent := setup.StartAgent(t, env.GRPCAddr, setup.WithBackend(newDockerBackend(t)), setup.WithSingleWorkflow(), setup.WithHostname(fmt.Sprintf("agent-%d", id)))
		ended := setup.WaitForPipelineStatus(t, env.Store, id, want, 2*time.Minute)
		select {
		case <-agent.Ended():
		case <-time.After(time.Minute):
			require.Fail(t, "the agent does not end")
		}
		workflows, err := env.Store.WorkflowGetTree(ended)
		require.NoError(t, err)
		assert.Equal(t, agent.AgentID, workflows[0].AgentID)
		return ended, lineWith(loggedOutputs(t, env, setup.WaitForStep(t, env.Store, ended, "test"), "tests "), "tests "), stepStates(t, env, ended)
	}
	restart := func(s store.Store, p *model.Pipeline) int64 {
		t.Helper()
		restarted, err := pipeline.RestartFailed(t.Context(), s, p, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
		require.NoError(t, err)
		return restarted.ID
	}
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)

	first, had, states := run(created.ID, model.StatusFailure)
	assert.Contains(t, had, "tests a package of 1, cloned in 1, of build source")
	assert.Len(t, states, 5)

	second, had, states := run(restart(env.Store, first), model.StatusFailure)
	assert.Contains(t, had, "tests a package of 1, cloned in 2, of build source")
	assert.Equal(t, map[string]model.StatusValue{"git": model.StatusSuccess, "test": model.StatusFailure, "logs": model.StatusSuccess}, states)

	third, had, states := run(restart(env.Store, second), model.StatusSuccess)
	assert.Contains(t, had, "tests a package of 1, cloned in 3, of build source")
	assert.Equal(t, map[string]model.StatusValue{"git": model.StatusSuccess, "test": model.StatusSuccess, "logs": model.StatusSuccess}, states)
	workflows, err := env.Store.WorkflowGetTree(third)
	require.NoError(t, err)
	require.Len(t, workflows[0].ReusedSteps, 2)
	for _, s := range workflows[0].ReusedSteps {
		assert.EqualValues(t, 1, s.PipelineNumber, s.Name)
	}

	created, err = pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	fourth, _, _ := run(created.ID, model.StatusFailure)
	built := setup.WaitForStep(t, env.Store, fourth, "build")
	_, had, states = run(restart(expiredOutputs{env.Store, built.ID}, fourth), model.StatusFailure)
	assert.Contains(t, had, "tests a package of 5, cloned in 5, of build source")
	assert.Equal(t, map[string]model.StatusValue{
		"git": model.StatusSuccess, "build": model.StatusSuccess, "test": model.StatusFailure, "logs": model.StatusSuccess,
	}, states)
}
