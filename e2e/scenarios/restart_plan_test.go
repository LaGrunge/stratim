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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// TestRestartPlan: a matrix whose test failed in one variant. The plan tells over
// the API and over MCP what of it has to run, and what to add to the config of a step
// without inputs, and makes nothing. A restart does what it told.
func TestRestartPlan(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker/pkg.yaml", Data: []byte(`
matrix:
  CODE: [0, 1]
skip_clone: true
steps:
  - {name: build, image: dummy, commands: ['echo build']}
  - {name: smoke, image: dummy, commands: ['echo smoke'], inputs: []}
  - {name: test, image: dummy, commands: ['echo test'], inputs: [], environment: {STEP_EXIT_CODE: '${CODE}'}}
  - {name: report, image: dummy, commands: ['echo report'], inputs: []}
`)},
		{Name: ".woodpecker/lint.yaml", Data: []byte("skip_clone: true\nsteps: [{name: lint, image: dummy, commands: ['echo lint']}]\n")},
	})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	original, err := pipeline.Create(t.Context(), env.Store, repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	require.Equal(t, model.StatusFailure, setup.WaitForPipeline(t, env.Store, original.ID).Status)

	reasons := func(opt woodpecker.RestartPlanOptions) (woodpecker.RestartPlanWorkflow, []string) {
		t.Helper()
		plan, err := env.OwnerClient(t).RestartPlan(original.ID, opt)
		require.NoError(t, err)
		require.Len(t, plan.Workflows, 1, "only the variant that failed")
		assert.NotEmpty(t, plan.Key)
		assert.Equal(t, opt.Run, plan.Run)
		assert.Len(t, plan.Reused, 2)
		var told []string
		for _, s := range plan.Workflows[0].Steps {
			told = append(told, s.Name+" "+s.Action+" "+s.Reason)
			assert.NotEmpty(t, s.Why, s.Name)
		}
		return plan.Workflows[0], told
	}
	w, told := reasons(woodpecker.RestartPlanOptions{})
	assert.Equal(t, []string{"build credit passed", "smoke credit passed", "test run failed", "report run not_run"}, told)
	assert.Equal(t, "CODE=1", w.Variant)
	assert.Equal(t, "test", w.FromStep)
	assert.Equal(t, "pkg(CODE=1)/smoke", w.Steps[1].Ref)
	w, told = reasons(woodpecker.RestartPlanOptions{Run: []string{w.Steps[1].Ref}})
	assert.Equal(t, []string{"build credit passed", "smoke run asked", "test run failed", "report run not_run"}, told)
	assert.Equal(t, "test", w.FromStep, "what is after the step asked for does not run for that")
	w, _ = reasons(woodpecker.RestartPlanOptions{Run: []string{"build"}})
	assert.Equal(t, "undeclared", w.WholeReason, "it names no inputs, and smoke is credited")
	assert.Equal(t, []string{"build"}, w.WholeOf)
	require.Len(t, w.Mind, 1)
	assert.Equal(t, "add_inputs", w.Mind[0].Code)
	assert.Equal(t, "inputs: []", w.Mind[0].Add)

	_, err = env.OwnerClient(t).RestartPlan(original.ID, woodpecker.RestartPlanOptions{Run: []string{"nope"}})
	var refused *woodpecker.ClientError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, 400, refused.StatusCode)

	s := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(repo, "", "")})
	text := s.tool("ci_restart", map[string]any{"pipeline": original.ID, "plan": true})
	assert.Contains(t, text, fmt.Sprintf("plan of a restart of the failed workflows of pipeline %d; nothing was restarted", original.ID))
	assert.Contains(t, text, "pkg(CODE=1) · goes on from step test")
	assert.Contains(t, text, "run 2: test (failed), report (not run)")
	assert.Contains(t, text, "not run again 2: build, smoke")
	assert.Contains(t, text, fmt.Sprintf("next: ci_restart pipeline=%d plan_key=", original.ID))
	text = s.tool("ci_restart", map[string]any{"pipeline": original.ID, "plan": true, "run": "build"})
	assert.Contains(t, text, "lines added to the config count from the next push on")
	assert.Contains(t, text, `run="build" plan_key=`)
	count, err := env.Store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "a plan makes nothing")

	restarted := ciRestart(t, env, s, original)
	setup.WaitForPipeline(t, env.Store, restarted.ID)
	steps, err := env.Store.StepList(restarted.ID)
	require.NoError(t, err)
	assert.Len(t, steps, 2, "those the plan told to run")
	workflows, err := env.Store.WorkflowGetTree(restarted)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	assert.Len(t, workflows[0].ReusedSteps, 2)
}

// The config of a restart may tell pipelines apart by their numbers: the restart is
// made, and the plan tells of the workflows it runs.
func TestRestartPlanOfNumbers(t *testing.T) {
	for name, when := range map[string]string{
		"its number":        `CI_PIPELINE_NUMBER == "1" && CI_PIPELINE_PARENT == "0" || CI_PIPELINE_NUMBER == "2"`,
		"the one before it": `CI_PIPELINE_NUMBER == "1" && CI_PIPELINE_PARENT == "0" || CI_PREV_PIPELINE_NUMBER == "1"`,
	} {
		t.Run(name, func(t *testing.T) {
			env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
				{Name: ".woodpecker/test.yaml", Data: []byte("skip_clone: true\nwhen: {evaluate: '" + when + "'}\n" +
					"steps: [{name: test, image: dummy, commands: ['echo test'], environment: {STEP_EXIT_CODE: '1'}}]\n")},
				{Name: ".woodpecker/lint.yaml", Data: []byte("skip_clone: true\nsteps: [{name: lint, image: dummy, commands: ['echo lint']}]\n")},
			})
			agent := setup.StartAgent(t, env.GRPCAddr)
			setup.WaitForAgentRegistered(t, env.Store, agent)
			env.AllowOwner(t, true)
			original, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
			require.NoError(t, err)
			require.EqualValues(t, 1, original.Number)
			require.Equal(t, model.StatusFailure, setup.WaitForPipeline(t, env.Store, original.ID).Status)

			plan, err := env.OwnerClient(t).RestartPlan(original.ID, woodpecker.RestartPlanOptions{})
			require.NoError(t, err)
			require.Len(t, plan.Workflows, 1)
			assert.Equal(t, "test", plan.Workflows[0].Name)

			original, err = env.Store.GetPipeline(original.ID)
			require.NoError(t, err)
			restarted, err := pipeline.RestartFailed(t.Context(), env.Store, original, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
			require.NoError(t, err)
			require.EqualValues(t, 2, restarted.Number)
			require.Len(t, restarted.Workflows, 1)
			assert.Equal(t, "test", restarted.Workflows[0].Name)
			setup.WaitForPipeline(t, env.Store, restarted.ID)
		})
	}
}
