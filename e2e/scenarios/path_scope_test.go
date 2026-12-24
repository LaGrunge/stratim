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
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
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
	// head is the commit of the last push
	head   string
	pushes int
}

// newPathScopes is a repo whose default branch passed at the commit c0.
func newPathScopes(t *testing.T, opts ...setup.AgentOption) *pathScopes {
	t.Helper()
	return newPathScopesOf(t, pathFiles, opts...)
}

func newPathScopesOf(t *testing.T, files []*forge_types.FileMeta, opts ...setup.AgentOption) *pathScopes {
	t.Helper()
	env := setup.StartServer(t.Context(), t, files)
	setup.WaitForAgentRegistered(t, env.Store, setup.StartAgent(t, env.GRPCAddr, append(opts, setup.WithCapacity(4))...))
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	repo.Branch = "main"
	storetest.SetSettings(t, env.Store, repo, model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventPush}))
	require.NoError(t, env.Store.UpdateRepo(repo))
	s := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(repo, "", "")})
	green := env.DummyPipeline(model.EventPush)
	green.RepoID, green.Commit, green.Status, green.PathScope = repo.ID, "c0", model.StatusSuccess, &model.PathScope{}
	require.NoError(t, env.Store.CreatePipeline(green))
	return &pathScopes{t: t, env: env, s: s, head: "c0"}
}

// pushed is the pipeline a webhook makes of a push onto the last one.
func (e *pathScopes) pushed(message string, files ...string) *model.Pipeline {
	p := e.env.DummyPipeline(model.EventPush)
	p.Message, p.ChangedFiles, p.Before = message, files, e.head
	e.pushes++
	e.head = fmt.Sprintf("c%d", e.pushes)
	p.Commit = e.head
	return p
}

func (e *pathScopes) create(s store.Store, p *model.Pipeline) (*model.Pipeline, error) {
	return pipeline.Create(pipeline.InjectWorkflowEnd(e.t.Context(), e.env.WorkflowEnd), s, e.env.Fixtures.Repo, p)
}

func (e *pathScopes) push(message string, files ...string) *model.Pipeline {
	e.t.Helper()
	created, err := e.create(e.env.Store, e.pushed(message, files...))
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
// before it, of the web, where the repo asks for it: it runs that one's workflows
// too.
func TestPathsSinceCanceled(t *testing.T) {
	hold := make(chan struct{})
	e := newPathScopes(t, setup.WithHold(hold))
	storetest.SetSettings(t, e.env.Store, e.env.Fixtures.Repo, model.CancelPreviousMain.Patch(true))
	require.NoError(t, e.env.Store.UpdateRepo(e.env.Fixtures.Repo))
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

// TestPathsOfFrequentPushes: pushes that come faster than the slow workflow of the
// first ends do not keep it from ending.
func TestPathsOfFrequentPushes(t *testing.T) {
	hold := make(chan struct{})
	e := newPathScopes(t, setup.WithHold(hold))
	web := e.push("web", "web/a.ts")
	setup.WaitForStepRunning(t, e.env.Store, web.ID, "held")
	var docs []*model.Pipeline
	for range 4 {
		docs = append(docs, e.push("docs", "docs/a.md"))
	}
	close(hold)
	assert.Equal(t, []string{"lint", "web"}, e.ended(web, model.StatusSuccess))
	for _, p := range docs {
		assert.Equal(t, []string{"lint", "web"}, e.ended(p, model.StatusSuccess))
	}
	assert.Equal(t, []string{"lint"}, e.ended(e.push("docs", "docs/b.md"), model.StatusSuccess))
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
	p := e.pushed("", "web/a.ts")
	p.FilesUnknown = true
	created, err := e.create(e.env.Store, p)
	require.NoError(t, err)
	assert.Equal(t, []string{"lint", "server", "web"}, e.ended(created, model.StatusSuccess))
	assert.Contains(t, e.status(created), "path filters: all match, not all pushes to main since one passed, or their files, are known")

	// other branches count their own files only
	p = e.pushed("", "web/a.ts")
	p.Branch, p.Ref, p.FilesUnknown = "next", "refs/heads/next", true
	created, err = e.create(e.env.Store, p)
	require.NoError(t, err)
	assert.Equal(t, []string{"lint", "web"}, e.ended(created, model.StatusSuccess))
}

// TestPathsOfDeleted: a push that failed is not forgotten with its pipeline, the
// last one or one before others.
func TestPathsOfDeleted(t *testing.T) {
	for _, between := range []bool{false, true} {
		t.Run(fmt.Sprintf("between=%t", between), func(t *testing.T) {
			e := newPathScopes(t)
			broken := e.push("break", "server/a.go")
			e.ended(broken, model.StatusFailure)
			if between {
				// it fails too, by what it counts of the one before
				e.ended(e.push("break", "docs/a.md"), model.StatusFailure)
			}
			require.NoError(t, e.env.Store.DeletePipeline(reload(t, e.env, broken)))
			next := e.push("", "web/a.ts")
			assert.Equal(t, []string{"lint", "server", "web"}, e.ended(next, model.StatusSuccess), between)
			assert.Contains(t, e.status(next), "path filters: all match")
			assert.Equal(t, []string{"lint", "web"}, e.ended(e.push("", "web/b.ts"), model.StatusSuccess), "from then on it is as before")
		})
	}
}

// TestPathsOfSkipped: a push skipped by its message has no pipeline: the next one
// runs what it asks for, not everything.
func TestPathsOfSkipped(t *testing.T) {
	e := newPathScopes(t)
	_, err := e.create(e.env.Store, e.pushed("chore: release [skip ci]", "server/version.go"))
	require.ErrorIs(t, err, pipeline.ErrFiltered)
	docs := e.push("", "docs/a.md")
	assert.Equal(t, []string{"lint", "server"}, e.ended(docs, model.StatusSuccess))
	assert.Contains(t, e.status(docs), "path filters: also count the files of 1 without a pipeline: no push to main passed since")
	assert.Equal(t, []string{"lint", "web"}, e.ended(e.push("", "web/a.ts"), model.StatusSuccess))
}

// TestPathsOfFiltered: a push nothing is to run of has no pipeline either, and
// the next one runs no more for it.
func TestPathsOfFiltered(t *testing.T) {
	e := newPathScopesOf(t, pathFiles[:2])
	_, err := e.create(e.env.Store, e.pushed("", "docs/a.md"))
	require.ErrorIs(t, err, pipeline.ErrFiltered)
	web := e.push("break", "web/a.ts")
	assert.Equal(t, []string{"web"}, e.ended(web, model.StatusSuccess))
	assert.NotContains(t, e.status(web), "path filters")
}

// TestPathsOfNewBranch: until a push that counted all before it passed, all run.
func TestPathsOfNewBranch(t *testing.T) {
	e := newPathScopes(t)
	e.head = strings.Repeat("0", 40)
	for range 2 {
		p := e.push("break", "server/a.go")
		assert.Equal(t, []string{"lint", "server", "web"}, e.ended(p, model.StatusFailure))
		assert.Contains(t, e.status(p), "path filters: all match, no push to main that counted all changes before it passed yet")
	}
	e.ended(e.push("", "server/a.go"), model.StatusSuccess)
	assert.Equal(t, []string{"lint", "web"}, e.ended(e.push("", "web/a.ts"), model.StatusSuccess))
}

// TestPathsOfApproved: a pipeline approved runs what it counted as it came, or
// all once that is not known any more, and tells so.
func TestPathsOfApproved(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		// a test of its own: its server stops before the next one starts
		t.Run(fmt.Sprintf("deleted=%t", deleted), func(t *testing.T) {
			e := newPathScopes(t)
			broken := e.push("break", "server/a.go")
			e.ended(broken, model.StatusFailure)
			storetest.SetSettings(t, e.env.Store, e.env.Fixtures.Repo, model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents))
			require.NoError(t, e.env.Store.UpdateRepo(e.env.Fixtures.Repo))
			docs := e.push("", "docs/a.md")
			require.Equal(t, model.StatusBlocked, docs.Status)
			want, told := []string{"lint", "server"}, fmt.Sprintf("path filters: also count the files of #%d:", broken.Number)
			if deleted {
				require.NoError(t, e.env.Store.DeletePipeline(reload(t, e.env, broken)))
				want, told = []string{"lint", "server", "web"}, "path filters: all match, not all pushes"
			}
			approved, err := pipeline.Approve(pipeline.InjectWorkflowEnd(t.Context(), e.env.WorkflowEnd), e.env.Store, reload(t, e.env, docs), e.env.Fixtures.Owner, e.env.Fixtures.Repo)
			require.NoError(t, err)
			assert.Equal(t, want, e.ended(approved, model.StatusSuccess))
			assert.Contains(t, e.status(approved), told)
		})
	}
}

// storeAway cannot tell the pushes before one.
type storeAway struct{ store.Store }

func (storeAway) PushesBefore(*model.Repo, *model.Pipeline, int) ([]*model.Pipeline, error) {
	return nil, errors.New("away")
}

// TestPathsNotSettled: a pipeline whose earlier pushes could not be read ends
// with an error, and its restart runs everything.
func TestPathsNotSettled(t *testing.T) {
	e := newPathScopes(t)
	e.ended(e.push("break", "server/a.go"), model.StatusFailure)
	web := e.pushed("", "web/a.ts")
	_, err := e.create(storeAway{e.env.Store}, web)
	require.NoError(t, err)
	require.Equal(t, model.StatusError, reload(t, e.env, web).Status)
	restarted, err := pipeline.Restart(pipeline.InjectWorkflowEnd(t.Context(), e.env.WorkflowEnd), e.env.Store, reload(t, e.env, web), e.env.Fixtures.Owner, e.env.Fixtures.Repo, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"lint", "server", "web"}, e.ended(restarted, model.StatusSuccess))
}
