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
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
)

const checkoutEcho = "CI_CHECKOUT_SERVER_SHA,CI_CHECKOUT_SERVER_REF,CI_CHECKOUT_TOOLS_SHA,CI_CHECKOUT_TOOLS_REF,CI_CHECKOUT_ENGINE_SHA,CI_CHECKOUT_ENGINE_REF"

func checkoutWorkflow(name, extra string) string {
	return `skip_clone: true
` + extra + `checkout:
  - repo: o/server
    fallback: '11.8'
  - repo: o/tools
  - repo: o/mariadb-engine
    name: engine
    fallback: '11.8'
steps:
  - name: ` + name + `
    image: dummy
    commands: [echo ` + name + `]
    environment:
      ECHO_ENV: ` + checkoutEcho + `
`
}

// checkoutEnv is what a step was given of the checkouts, from its log.
func checkoutEnv(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, step string) map[string]string {
	t.Helper()
	s := setup.WaitForStep(t, env.Store, p, step)
	got := make(map[string]string)
	require.Eventually(t, func() bool {
		entries, err := env.Store.LogFind(t.Context(), s)
		require.NoError(t, err)
		for _, e := range entries {
			for line := range strings.SplitSeq(string(e.Data), "\n") {
				if k, v, ok := strings.Cut(line, "="); ok && strings.HasPrefix(k, "CI_CHECKOUT_") {
					got[k] = v
				}
			}
		}
		return len(got) == 6
	}, 10*time.Second, 50*time.Millisecond, "the checkout of step %s", step)
	return got
}

// TestCheckout: three repositories, each by its rule, resolved once when
// the pipeline is created: a workflow that runs after the branch moved,
// and a restart, get the same; the next pipeline tells what moved.
func TestCheckout(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker/a.yaml", Data: []byte(checkoutWorkflow("a", ""))},
		{Name: ".woodpecker/b.yaml", Data: []byte(checkoutWorkflow("b", "depends_on: [a]\n"))},
	})
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-1", "11.8": "server-118"})
	env.Remotes.Set("o/tools", "trunk", map[string]string{"trunk": "tools-1"})
	env.Remotes.Set("o/mariadb-engine", "develop", map[string]string{"develop": "engine-dev", "11.8": "engine-118"})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	calls := env.Remotes.Calls()
	// a Repo of each; main of the server; main (missing) and trunk of the
	// tools; main (missing) and 11.8 of the engine: once for both workflows
	assert.Equal(t, 8, calls)
	// the server's branch moves while the pipeline runs
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-2", "11.8": "server-118"})

	first := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)
	want := map[string]string{
		"CI_CHECKOUT_SERVER_SHA": "server-1", "CI_CHECKOUT_SERVER_REF": "main", // the pipeline's branch
		"CI_CHECKOUT_TOOLS_SHA": "tools-1", "CI_CHECKOUT_TOOLS_REF": "trunk", // no main: its default branch
		"CI_CHECKOUT_ENGINE_SHA": "engine-118", "CI_CHECKOUT_ENGINE_REF": "11.8", // no main: the fallback
	}
	assert.Equal(t, want, checkoutEnv(t, env, first, "a"))
	assert.Equal(t, want, checkoutEnv(t, env, first, "b"), "b ran after the branch moved")
	rules := make(map[string]string)
	for _, c := range first.Checkout {
		rules[c.Name] = c.Rule
	}
	assert.Equal(t, map[string]string{
		"SERVER": model.CheckoutRuleSameBranch, "TOOLS": model.CheckoutRuleDefault, "ENGINE": model.CheckoutRuleFallback,
	}, rules, "stored with the pipeline")

	restarted, err := pipeline.Restart(t.Context(), env.Store, first, env.Fixtures.Owner, env.Fixtures.Repo, nil)
	require.NoError(t, err)
	restarted = setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusSuccess, 30*time.Second)
	assert.Equal(t, want, checkoutEnv(t, env, restarted, "b"), "a restart takes the pipeline's revisions")
	assert.Equal(t, calls, env.Remotes.Calls(), "without asking the forge")

	created, err = pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	next := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)
	assert.Equal(t, "server-2", checkoutEnv(t, env, next, "a")["CI_CHECKOUT_SERVER_SHA"])
	moved := make(map[string]*model.CheckoutRepo)
	for _, c := range next.Checkout {
		moved[c.Name] = c
	}
	require.Len(t, moved, 3)
	assert.True(t, moved["SERVER"].Moved, "the server moved")
	assert.Equal(t, "server-1", moved["SERVER"].PrevSHA)
	assert.Equal(t, restarted.Number, moved["SERVER"].PrevNumber, "since the last pipeline of the branch")
	assert.False(t, moved["TOOLS"].Moved)
	assert.False(t, moved["ENGINE"].Moved)
}

// TestCheckoutRestartFailed: a restart of the failed workflows, which
// parses the config twice, takes the pipeline's revisions, and asks the
// forge nothing.
func TestCheckoutRestartFailed(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker/a.yaml", Data: []byte(checkoutWorkflow("a", ""))},
		{Name: ".woodpecker/b.yaml", Data: []byte(strings.Replace(checkoutWorkflow("b", ""), "ECHO_ENV:", "STEP_EXIT_CODE: '${CODE:-1}'\n      ECHO_ENV:", 1))},
	})
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-1"})
	env.Remotes.Set("o/tools", "main", map[string]string{"main": "tools-1"})
	env.Remotes.Set("o/mariadb-engine", "main", map[string]string{"main": "engine-1"})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	failed := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusFailure, 30*time.Second)
	calls := env.Remotes.Calls()
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-2"})

	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, failed, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{Envs: map[string]string{"CODE": "0"}})
	require.NoError(t, err)
	restarted = setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusSuccess, 30*time.Second)
	assert.Equal(t, "server-1", checkoutEnv(t, env, restarted, "b")["CI_CHECKOUT_SERVER_SHA"])
	assert.Equal(t, calls, env.Remotes.Calls(), "the forge is not asked")
	stored, err := env.Store.GetPipeline(restarted.ID)
	require.NoError(t, err)
	assert.Len(t, stored.Checkout, 3, "stored with the restart")
}

// TestCheckoutRefMissing: a ref the workflow names and the repository has
// not stops the pipeline, which tells why.
func TestCheckoutRefMissing(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(`skip_clone: true
checkout:
  - repo: o/server
    ref: '12.0'
steps:
  - name: a
    image: dummy
    commands: [echo a]
`)}})
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-1"})

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusError, finished.Status)
	var messages []string
	for _, e := range finished.Errors {
		messages = append(messages, e.Message)
	}
	assert.Contains(t, messages, "workflow 'woodpecker': checkout: o/server has no branch 12.0")
}

// TestCheckoutClone runs a checkout with a path as a step of its own, before
// the workflow's own clone and steps, on the commit the server resolved.
func TestCheckoutClone(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(`workspace:
  path: server/storage/engine
checkout:
  - repo: o/server
    fallback: '11.8'
    path: server
    submodules: true
  - repo: o/tools
steps:
  - name: a
    image: dummy
    commands: [echo a]
`)}})
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-main", "11.8": "server-1"})
	env.Remotes.Set("o/tools", "main", map[string]string{"main": "tools-1"})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)

	server := setup.WaitForStep(t, env.Store, finished, "checkout-server")
	clone := setup.WaitForStep(t, env.Store, finished, "clone")
	a := setup.WaitForStep(t, env.Store, finished, "a")
	assert.Equal(t, model.StatusSuccess, server.State)
	assert.Less(t, server.PID, clone.PID)
	assert.Less(t, clone.PID, a.PID)
	steps, err := env.Store.StepList(finished.ID)
	require.NoError(t, err)
	for _, s := range steps {
		assert.NotEqual(t, "checkout-tools", s.Name, "a checkout without a path is not cloned")
	}
}

// TestCheckoutRestartFailedResolvesOnce: a restart of a pipeline without revisions
// finds them as it is planned, once: what is stored is what its steps get.
func TestCheckoutRestartFailedResolvesOnce(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker/a.yaml", Data: []byte(strings.Replace(checkoutWorkflow("a", ""), "ECHO_ENV:", "STEP_EXIT_CODE: '${CODE:-1}'\n      ECHO_ENV:", 1))},
	})
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-1"})
	env.Remotes.Set("o/tools", "main", map[string]string{"main": "tools-1"})
	env.Remotes.Set("o/mariadb-engine", "main", map[string]string{"main": "engine-1"})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	once := env.Remotes.Calls()
	failed := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusFailure, 30*time.Second)
	failed.Checkout = nil
	env.Remotes.Set("o/server", "main", map[string]string{"main": "server-2"})

	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, failed, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{Envs: map[string]string{"CODE": "0"}})
	require.NoError(t, err)
	assert.Equal(t, 2*once, env.Remotes.Calls(), "the forge is asked once more")
	restarted = setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusSuccess, 30*time.Second)
	assert.Equal(t, "server-2", checkoutEnv(t, env, restarted, "a")["CI_CHECKOUT_SERVER_SHA"])
	stored := make(map[string]string)
	for _, c := range restarted.Checkout {
		stored[c.Name] = c.SHA
	}
	assert.Equal(t, map[string]string{"SERVER": "server-2", "TOOLS": "tools-1", "ENGINE": "engine-1"}, stored)
}
