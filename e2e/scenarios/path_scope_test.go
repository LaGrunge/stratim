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
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
)

// pathFiles are a workflow for the server, whose tests fail for a commit whose
// message is "break" until they are restarted, one for the web, and one always,
// with a step for the docs.
var pathFiles = []*forge_types.FileMeta{
	{Name: ".woodpecker/server.yaml", Data: []byte(`
skip_clone: true
when: [{event: push, path: 'server/**'}]
steps:
  - name: tests
    image: dummy
    commands: [echo tests]
    environment: {STEP_EXIT_CODE: '1'}
    when: [{evaluate: 'CI_COMMIT_MESSAGE == "break" && CI_PIPELINE_RERUNS == ""'}]
  - name: fine
    image: dummy
    commands: [echo fine]
`)},
	{Name: ".woodpecker/web.yaml", Data: []byte(`
skip_clone: true
when: [{event: push, path: 'web/**'}]
steps:
  - name: held
    image: dummy
    commands: [echo web]
`)},
	{Name: ".woodpecker/lint.yaml", Data: []byte(`
skip_clone: true
steps:
  - name: lint
    image: dummy
    commands: [echo lint]
  - name: spelling
    image: dummy
    commands: [echo spelling]
    when: [{path: {include: ['docs/**'], on_empty: false}}]
`)},
}

type pathScopes struct {
	t   *testing.T
	env *setup.ServerEnv
	s   *agentSession
}

func newPathScopes(t *testing.T, opts ...setup.AgentOption) *pathScopes {
	t.Helper()
	env := setup.StartServer(t.Context(), t, pathFiles)
	setup.WaitForAgentRegistered(t, env.Store, setup.StartAgent(t, env.GRPCAddr, append(opts, setup.WithCapacity(4))...))
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	repo.Branch = "main"
	repo.CancelPreviousPipelineEvents = []model.WebhookEvent{model.EventPush}
	require.NoError(t, env.Store.UpdateRepo(repo))
	s := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(repo, "", "")})
	return &pathScopes{t: t, env: env, s: s}
}

func (e *pathScopes) push(message string, files ...string) *model.Pipeline {
	e.t.Helper()
	p := e.env.DummyPipeline(model.EventPush)
	p.Message, p.ChangedFiles = message, files
	created, err := pipeline.Create(pipeline.InjectWorkflowEnd(e.t.Context(), e.env.WorkflowEnd), e.env.Store, e.env.Fixtures.Repo, p)
	require.NoError(e.t, err)
	return created
}

// ended waits for the pipeline to end so, and gives the workflows it had.
func (e *pathScopes) ended(p *model.Pipeline, status model.StatusValue) []string {
	e.t.Helper()
	setup.WaitForPipelineStatus(e.t, e.env.Store, p.ID, status, 20*time.Second)
	return slices.Sorted(maps.Keys(workflowStates(e.t, e.env, p)))
}

func (e *pathScopes) steps(p *model.Pipeline) (names []string) {
	e.t.Helper()
	steps, err := e.env.Store.StepList(p.ID)
	require.NoError(e.t, err)
	for _, s := range steps {
		names = append(names, s.Name)
	}
	return names
}

func (e *pathScopes) status(p *model.Pipeline) string {
	return e.s.tool("ci_status", map[string]any{"pipeline": p.ID})
}

// TestPathsSinceCanceled: a push that touches the docs cancels the run of the one
// before it, of the web: it runs that one's workflows too.
func TestPathsSinceCanceled(t *testing.T) {
	hold := make(chan struct{})
	e := newPathScopes(t, setup.WithHold(hold))
	web := e.push("web", "web/a.ts")
	setup.WaitForStepRunning(t, e.env.Store, web.ID, "held")
	docs := e.push("docs", "docs/a.md")
	assert.Equal(t, []string{"lint", "web"}, e.ended(web, model.StatusKilled))
	close(hold)
	assert.Equal(t, []string{"lint", "web"}, e.ended(docs, model.StatusSuccess))
	assert.Contains(t, e.steps(docs), "spelling")
	assert.Contains(t, e.status(docs), fmt.Sprintf("path filters: also count the files of #%d: no push to main passed since", web.Number))
	stored, err := e.env.Store.GetPipeline(docs.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"docs/a.md"}, stored.ChangedFiles, "its own")

	// it passed: the count starts anew
	server := e.push("server", "server/a.go")
	assert.Equal(t, []string{"lint", "server"}, e.ended(server, model.StatusSuccess))
	assert.NotContains(t, e.steps(server), "spelling")
	assert.NotContains(t, e.status(server), "path filters")
}

// TestPathsSinceFailed: the tests of a push failed: they run with each later
// push until they pass, there or in a restart.
func TestPathsSinceFailed(t *testing.T) {
	e := newPathScopes(t)
	broken := e.push("break", "server/a.go")
	assert.Equal(t, []string{"lint", "server"}, e.ended(broken, model.StatusFailure))
	web := e.push("break", "web/a.ts")
	assert.Equal(t, []string{"lint", "server", "web"}, e.ended(web, model.StatusFailure))
	docs := e.push("break", "docs/a.md")
	assert.Equal(t, []string{"lint", "server", "web"}, e.ended(docs, model.StatusFailure))

	// the restart is of the second push: it runs the same as that, and that it
	// passed tells nothing of the third
	restarted, err := pipeline.Restart(pipeline.InjectWorkflowEnd(t.Context(), e.env.WorkflowEnd), e.env.Store, reload(t, e.env, web), e.env.Fixtures.Owner, e.env.Fixtures.Repo, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"lint", "server", "web"}, e.ended(restarted, model.StatusSuccess))
	next := e.push("", "server/b.go")
	assert.Equal(t, []string{"lint", "server"}, e.ended(next, model.StatusSuccess), "the web passed in the restart")
	assert.Contains(t, e.steps(next), "spelling", "the docs did not")

	// a restart of the failed workflows only passes for all
	broken = e.push("break", "server/a.go")
	e.ended(broken, model.StatusFailure)
	restarted, err = restartFailed(t, e.env, reload(t, e.env, broken), nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"server"}, e.ended(restarted, model.StatusSuccess))
	assert.Equal(t, []string{"lint", "web"}, e.ended(e.push("", "web/b.ts"), model.StatusSuccess))
}

// TestPathsOfForcePush: what a force push dropped is not told: everything runs.
func TestPathsOfForcePush(t *testing.T) {
	e := newPathScopes(t)
	p := e.env.DummyPipeline(model.EventPush)
	p.ChangedFiles, p.FilesUnknown = []string{"web/a.ts"}, true
	created, err := pipeline.Create(t.Context(), e.env.Store, e.env.Fixtures.Repo, p)
	require.NoError(t, err)
	assert.Equal(t, []string{"lint", "server", "web"}, e.ended(created, model.StatusSuccess))
	assert.Contains(t, e.status(created), "path filters: all match, not all files changed since a push to main passed are known")

	// other branches count their own files only
	p = e.env.DummyPipeline(model.EventPush)
	p.Branch, p.Ref, p.ChangedFiles, p.FilesUnknown = "next", "refs/heads/next", []string{"web/a.ts"}, true
	created, err = pipeline.Create(t.Context(), e.env.Store, e.env.Fixtures.Repo, p)
	require.NoError(t, err)
	assert.Equal(t, []string{"lint", "web"}, e.ended(created, model.StatusSuccess))
}
