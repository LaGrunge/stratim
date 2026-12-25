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

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	runSteps = "steps: [{name: a, image: a, commands: [a]}]\n"
	byHand   = "when: {event: [push, manual]}\n"
	runBuild = byHand + "matrix: {OS: [rocky, debian]}\nparams: {SAN: {default: none, options: [none, asan]}}\n" + runSteps
	runFull  = "params: {TIER: {default: light, options: [light, full], description: how much}}\nwhen: {event: manual, evaluate: 'TIER == \"full\"'}\ndepends_on: [build]\n" + runSteps
	runCron  = "when: {event: cron}\n" + runSteps
)

// runEnv is a server whose repo has the branches main and next, main with the
// configs.
type runEnv struct {
	*eventsV2Env
	configs  map[string]string
	fetchErr error
	fetched  int
	// restarts are the configs stored that the config was asked with, of each restart
	restarts [][]*forge_types.FileMeta
	headErr  error
	repoErr  error // what the forge answers of a repo
	// onHead, if set, is called as the forge is asked for the head of a branch
	onHead    func(context.Context) error
	started   int
	startErr  error
	scheduler *scheduler_mocks.MockScheduler
}

func newRunEnv(t *testing.T) *runEnv {
	t.Helper()
	env := &runEnv{repoErr: forge_types.ErrRepoNotFound, eventsV2Env: newEventsV2Env(t), configs: map[string]string{"build": runBuild, "full": runFull, "nightly": runCron}}
	env.pushTo(t, env.mine)
	org, err := env.store.OrgFindByName(env.user.Login, 0)
	require.NoError(t, err)
	env.mine.Branch, env.mine.OrgID = "main", org.ID
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))

	forgeMock := forge_mocks.NewMockForge(t)
	forgeMock.On("Name").Return("mock").Maybe()
	forgeMock.On("URL").Return("https://forge.example.test").Maybe()
	// what a guest of a public repo may do is asked beside the answer
	forgeMock.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, *model.User, model.ForgeRemoteID, string, string) (*model.Repo, error) {
			return nil, env.repoErr
		}).Maybe()
	forgeMock.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil).Maybe()
	forgeMock.EXPECT().BranchHead(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ *model.User, _ *model.Repo, branch string) (*model.Commit, error) {
			if env.onHead != nil {
				if err := env.onHead(ctx); err != nil {
					return nil, err
				}
			}
			switch {
			case env.headErr != nil:
				return nil, env.headErr
			case branch != "main" && branch != "next":
				return nil, forge_types.ErrBranchNotFound
			}
			return &model.Commit{SHA: "sha-" + branch, ForgeURL: "https://forge.example.test/" + branch}, nil
		}).Maybe()
	forgeMock.EXPECT().Branches(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ *model.User, _ *model.Repo, p *model.ListOptions) ([]string, error) {
			if env.onHead != nil {
				if err := env.onHead(ctx); err != nil {
					return nil, err
				}
			}
			if env.headErr != nil {
				return nil, env.headErr
			}
			return map[int][]string{1: {"a", "main"}, 2: {"next"}}[p.Page], nil
		}).Maybe()

	configs := config_service_mocks.NewMockService(t)
	configs.EXPECT().Fetch(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ forge.Forge, _ *model.User, _ *model.Repo, _ string, _ *model.Pipeline, stored []*forge_types.FileMeta, restart bool) ([]*forge_types.FileMeta, error) {
			env.fetched++
			if restart {
				env.restarts = append(env.restarts, stored)
			}
			if env.fetchErr != nil {
				return nil, env.fetchErr
			}
			var files []*forge_types.FileMeta
			for name, data := range env.configs {
				files = append(files, &forge_types.FileMeta{Name: name, Data: []byte(data)})
			}
			return files, nil
		}).Maybe()
	secrets := secret_service_mocks.NewMockService(t)
	secrets.On("SecretListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Secret{}, nil).Maybe()
	registries := registry_service_mocks.NewMockService(t)
	registries.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Registry{}, nil).Maybe()

	manager := manager_mocks.NewMockManager(t)
	manager.On("ForgeFromRepo", mock.Anything).Return(forgeMock, nil).Maybe()
	manager.On("ForgeFromUser", mock.Anything).Return(forgeMock, nil).Maybe()
	manager.On("ConfigServiceOf", mock.Anything).Return(configs).Maybe()
	manager.On("SecretServiceOf", mock.Anything).Return(secrets).Maybe()
	manager.On("RegistryServiceOf", mock.Anything).Return(registries).Maybe()
	manager.On("EnvironmentService").Return(nil).Maybe()
	server.Config.Services.Manager = manager

	env.scheduler = scheduler_mocks.NewMockScheduler(t)
	env.scheduler.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	env.scheduler.EXPECT().StartPipeline(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *model.Repo, _ *model.Pipeline, _ []*model.Task) error {
			env.started++
			return env.startErr
		}).Maybe()
	previous := server.Config.Services.Scheduler
	server.Config.Services.Scheduler = env.scheduler
	t.Cleanup(func() { server.Config.Services.Scheduler = previous })
	return env
}

func (env *runEnv) path(what string) string {
	return fmt.Sprintf("/api/v2/repos/%d/%s", env.mine.ID, what)
}

// pipelineThatFailed is one whose first workflow is red.
func (env *runEnv) pipelineThatFailed(t *testing.T) *model.Pipeline {
	t.Helper()
	status, body := env.call(t, http.MethodPost, env.path("pipelines"), userAuth(t, env.user), RunRequest{Branch: "main"})
	require.Equal(t, http.StatusCreated, status, string(body))
	var made view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &made))
	p, err := env.store.GetPipeline(made.ID)
	require.NoError(t, err)
	workflows, err := env.store.WorkflowGetTree(p)
	require.NoError(t, err)
	workflows[0].State = model.StatusFailure
	require.NoError(t, env.store.WorkflowUpdate(workflows[0]))
	return p
}

func (env *runEnv) preview(t *testing.T, req RunRequest) view.RunPreview {
	t.Helper()
	status, body := env.call(t, http.MethodPost, env.path("pipelines/preview"), userAuth(t, env.user), req)
	require.Equal(t, http.StatusOK, status, string(body))
	var p view.RunPreview
	require.NoError(t, json.Unmarshal(body, &p))
	return p
}

func TestPreviewRunV2(t *testing.T) {
	env := newRunEnv(t)
	san := view.RunParam{Name: "SAN", Default: "none", Options: []string{"none", "asan"}, Workflows: []string{"build"}}
	tier := view.RunParam{Name: "TIER", Description: "how much", Default: "light", Options: []string{"light", "full"}, Workflows: []string{"full"}}
	onCron := view.RunWorkflow{Name: "nightly", State: view.RunStateLeftOut, Why: &view.RunLeftOut{Kind: "event", Want: []string{"cron"}}}
	notFull := view.RunWorkflow{Name: "full", State: view.RunStateLeftOut, After: []string{"build"}, Why: &view.RunLeftOut{Kind: "evaluate", Want: []string{`TIER == "full"`}}}

	assert.Equal(t, view.RunPreview{
		Branch: "main", Commit: "sha-main", CommitURL: "https://forge.example.test/main", Starts: true,
		Workflows: []view.RunWorkflow{{Name: "build", State: view.RunStateRuns, Count: 2}, notFull, onCron},
		Params:    []view.RunParam{san, tier},
	}, env.preview(t, RunRequest{}), "the default branch, all workflows")

	p := env.preview(t, RunRequest{Variables: map[string]string{"TIER": "full"}})
	assert.Equal(t, view.RunWorkflow{Name: "full", State: view.RunStateRuns, Count: 1, After: []string{"build"}}, p.Workflows[1], "a parameter adds it")

	p = env.preview(t, RunRequest{Workflow: "build"})
	assert.True(t, p.Starts)
	assert.Equal(t, []view.RunParam{san}, p.Params, "those of the workflow picked")
	assert.Equal(t, []view.RunWorkflow{{Name: "build", State: view.RunStateRuns, Count: 2}, notFull, onCron}, p.Workflows)

	byFile := env.preview(t, RunRequest{Workflow: ".woodpecker/build.yaml"})
	assert.Equal(t, p, byFile, "told by its file")

	p = env.preview(t, RunRequest{Workflow: "full"})
	assert.False(t, p.Starts, "it is picked, but left out")
	assert.Empty(t, p.Errors, "why is told by the workflow")
	assert.Equal(t, []view.RunWorkflow{{Name: "build", State: view.RunStateNotPicked}, notFull, onCron}, p.Workflows)

	p = env.preview(t, RunRequest{Workflow: "gone"})
	assert.False(t, p.Starts)
	require.Len(t, p.Errors, 1)
	assert.Contains(t, p.Errors[0].Message, "'gone' does not exist")

	p = env.preview(t, RunRequest{Variables: map[string]string{"SAN": "tsan"}})
	assert.False(t, p.Starts)
	require.Len(t, p.Errors, 1)
	assert.Contains(t, p.Errors[0].Message, `parameter SAN: "tsan" is not one of none, asan`)
	assert.Len(t, p.Params, 2, "the parameters are told")

	assert.Equal(t, 1, env.fetched, "the files of a commit are read once")
	assert.Equal(t, "sha-next", env.preview(t, RunRequest{Branch: "next"}).Commit)
	assert.Equal(t, 2, env.fetched)

	pipelines, err := env.store.GetPipelineList(env.mine, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	assert.Empty(t, pipelines, "nothing is stored")
	assert.Zero(t, env.started)
}

func TestPreviewRunV2Config(t *testing.T) {
	for _, tt := range []struct {
		name    string
		configs map[string]string
		req     RunRequest
		check   func(t *testing.T, p view.RunPreview)
	}{
		{"a file that cannot be read", map[string]string{"build": runBuild, "mtr": "steps: [{name: a\n", "docs": "depends_on: {\n"}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			assert.False(t, p.Starts)
			require.Len(t, p.Errors, 2, "each is told")
			assert.Equal(t, "docs", p.Errors[0].File)
			assert.Equal(t, "mtr", p.Errors[1].File)
			assert.Equal(t, []view.RunWorkflow{
				{Name: "build", State: view.RunStateRuns}, {Name: "docs", State: view.RunStateUnread}, {Name: "mtr", State: view.RunStateUnread},
			}, p.Workflows)
			assert.Len(t, p.Params, 1)
		}},
		{"a file the workflow picked does without", map[string]string{"build": runBuild, "mtr": "steps: [{name: a\n"}, RunRequest{Workflow: "build"}, func(t *testing.T, p view.RunPreview) {
			assert.True(t, p.Starts)
			assert.Empty(t, p.Errors)
		}},
		{"an error of the linter", map[string]string{"build": "steps: [{name: a}]\n"}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			assert.False(t, p.Starts, "as a start would end")
			require.NotEmpty(t, p.Errors)
			assert.Equal(t, "linter", p.Errors[0].Type)
		}},
		{"nothing runs", map[string]string{"nightly": runCron, "after": byHand + "depends_on: [nightly]\n" + runSteps}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			assert.False(t, p.Starts)
			assert.Empty(t, p.Errors)
			assert.Equal(t, &view.RunLeftOut{Kind: "needs", Want: []string{"nightly"}}, p.Workflows[0].Why)
		}},
		{"one that needs what is left out by its need", map[string]string{
			"a": runCron, "b": byHand + "depends_on: [a]\n" + runSteps, "c": byHand + "depends_on: [b]\n" + runSteps, "d": byHand + runSteps,
		}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			assert.True(t, p.Starts, "d runs")
			require.Len(t, p.Workflows, 4)
			assert.Equal(t, view.RunStateLeftOut, p.Workflows[2].State)
			assert.Equal(t, &view.RunLeftOut{Kind: "needs", Want: []string{"b"}}, p.Workflows[2].Why)
			assert.Equal(t, view.RunStateRuns, p.Workflows[3].State)
		}},
		{"the workflow picked needs one left out", map[string]string{"nightly": runCron, "after": byHand + "depends_on: [nightly]\n" + runSteps, "d": byHand + runSteps}, RunRequest{Workflow: "after"}, func(t *testing.T, p view.RunPreview) {
			assert.False(t, p.Starts)
			assert.Empty(t, p.Errors, "why is told by the workflow")
			assert.Equal(t, view.RunStateLeftOut, p.Workflows[0].State)
			assert.Equal(t, &view.RunLeftOut{Kind: "needs", Want: []string{"nightly"}}, p.Workflows[0].Why)
		}},
		{"a parameter of a workflow that never runs by hand", map[string]string{"build": runBuild, "nightly": "params: {DEEP: {default: 'no'}}\n" + runCron}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			require.Len(t, p.Params, 1)
			assert.Equal(t, "SAN", p.Params[0].Name)
		}},
		{"a warning", map[string]string{"build": runSteps}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			require.NotEmpty(t, p.Errors)
			for _, e := range p.Errors {
				assert.True(t, e.IsWarning, e.Message)
			}
			assert.True(t, p.Starts, "it stops nothing")
		}},
		{"jsonnet", map[string]string{"all.jsonnet": `{a: {when: {event: 'manual'}, steps: [{name: 'a', image: 'a', commands: ['a']}]}, b: {when: {event: 'manual'}, depends_on: ['a'], steps: [{name: 'b', image: 'a', commands: ['a']}]}}`}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			require.Empty(t, p.Errors)
			assert.True(t, p.Starts)
			require.Len(t, p.Workflows, 2)
			assert.Equal(t, view.RunStateRuns, p.Workflows[1].State)
		}},
		{"a parameter that has to be given", map[string]string{"build": byHand + "params: {TO: {options: [a, b]}}\n" + runSteps}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			assert.False(t, p.Starts)
			assert.True(t, p.Params[0].Required)
		}},
		{"a parameter of two workflows", map[string]string{
			"a": byHand + "params: {TO: {default: x, options: [x, y, z]}}\n" + runSteps, "b": byHand + "params: {TO: {default: y, options: [y, x]}}\n" + runSteps,
		}, RunRequest{}, func(t *testing.T, p view.RunPreview) {
			assert.Equal(t, []view.RunParam{{
				Name: "TO", Options: []string{"x", "y"}, Workflows: []string{"a", "b"},
				Defaults: []view.RunParamDefault{{Workflow: "a", Default: "x"}, {Workflow: "b", Default: "y"}},
			}}, p.Params)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := newRunEnv(t)
			env.configs = tt.configs
			tt.check(t, env.preview(t, tt.req))
		})
	}

	env := newRunEnv(t)
	env.fetchErr = &forge_types.ErrConfigNotFound{}
	p := env.preview(t, RunRequest{})
	assert.True(t, p.NoConfig)
	assert.False(t, p.Starts)
	assert.Equal(t, "sha-main", p.Commit)
}

// What a start would cancel is told: of the same branch and choice only.
func TestPreviewRunV2Cancels(t *testing.T) {
	env := newRunEnv(t)
	storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventManual}))
	for i, p := range []*model.Pipeline{
		{Branch: "main"}, {Branch: "next"}, {Branch: "main", SelectedWorkflow: ".woodpecker/build.yaml"},
	} {
		p.RepoID, p.Number, p.Event, p.Status = env.mine.ID, int64(i+1), model.EventManual, model.StatusRunning
		require.NoError(t, env.store.CreatePipeline(p))
	}
	assert.Equal(t, []int64{1}, env.preview(t, RunRequest{}).Cancels)
	assert.Equal(t, []int64{3}, env.preview(t, RunRequest{Workflow: "build"}).Cancels)
	assert.Empty(t, env.preview(t, RunRequest{Workflow: "gone"}).Cancels, "nothing starts")
}

func TestStartRunV2(t *testing.T) {
	env := newRunEnv(t)
	req := RunRequest{Branch: "next", Workflow: "build", Variables: map[string]string{"SAN": "asan"}, Message: " for the report "}
	auth := userAuth(t, env.user)
	maps.Copy(auth, http.Header{IdempotencyKeyHeader: {"k1"}})
	status, body := env.call(t, http.MethodPost, env.path("pipelines"), auth, req)
	require.Equal(t, http.StatusCreated, status, string(body))
	var p view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &p))
	assert.Equal(t, "next", p.Branch)
	assert.Equal(t, "build", p.PickedWorkflow)
	assert.Equal(t, []string{"SAN"}, p.VariableNames)
	assert.Equal(t, map[string]string{"SAN": "asan"}, p.Variables)
	assert.Len(t, p.Workflows, 2)
	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, "MANUAL: for the report @ next", stored.Message)
	assert.Equal(t, model.EventManual, stored.Event)
	assert.Equal(t, "sha-next", stored.Commit)
	assert.Equal(t, env.user.Login, stored.Author)

	// sent again, it is the same one; a changed one is not the same request
	status, body = env.call(t, http.MethodPost, env.path("pipelines"), auth, req)
	require.Equal(t, http.StatusCreated, status, string(body))
	var again view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &again))
	assert.Equal(t, p.ID, again.ID)
	req.Variables["SAN"] = "none"
	status, _ = env.call(t, http.MethodPost, env.path("pipelines"), auth, req)
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, 1, env.started)

	// nothing runs: told, and nothing is left
	env.configs = map[string]string{"nightly": runCron}
	status, body = env.call(t, http.MethodPost, env.path("pipelines"), userAuth(t, env.user), RunRequest{})
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, string(body), "no workflow of main would run")
	pipelines, err := env.store.GetPipelineList(env.mine, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	assert.Len(t, pipelines, 1)
}

// Two files whose paths are the same once cut to what is stored of them, with the same
// text, are one config of the pipeline, which starts.
func TestStartRunV2LongPaths(t *testing.T) {
	env := newRunEnv(t)
	long := "/" + strings.Repeat("x", 250) + ".yaml"
	env.configs = map[string]string{"a" + long: runBuild, "b" + long: runBuild}
	p := env.pipelineThatFailed(t)
	status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/restart", p.ID), userAuth(t, env.user), RestartRequest{})
	assert.Equal(t, http.StatusCreated, status, string(body))
}

// The forge gives the head of the branch, and then not the files: the pipeline is
// there and tells why, and the same start sent again makes no second one.
func TestStartRunV2WithoutFiles(t *testing.T) {
	env := newRunEnv(t)
	env.fetchErr = errors.New("502")
	auth := userAuth(t, env.user)
	maps.Copy(auth, http.Header{IdempotencyKeyHeader: {"k1"}})
	var ids [2]int64
	for i := range ids {
		status, body := env.call(t, http.MethodPost, env.path("pipelines"), auth, RunRequest{})
		require.Equal(t, http.StatusCreated, status, string(body))
		var p view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &p))
		assert.EqualValues(t, model.StatusError, p.Status)
		require.Len(t, p.Errors, 1)
		assert.Contains(t, p.Errors[0].Message, "could not load config")
		ids[i] = p.ID
	}
	assert.Equal(t, ids[0], ids[1])
	pipelines, err := env.store.GetPipelineList(env.mine, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	assert.Len(t, pipelines, 1)
}

// A pipeline that was stored and could not be started is there too, ended.
func TestStartRunV2NotQueued(t *testing.T) {
	env := newRunEnv(t)
	env.startErr = errors.New("the queue is closed")
	env.scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	auth := userAuth(t, env.user)
	maps.Copy(auth, http.Header{IdempotencyKeyHeader: {"k1"}})
	var ids [2]int64
	for i := range ids {
		status, body := env.call(t, http.MethodPost, env.path("pipelines"), auth, RunRequest{})
		require.Equal(t, http.StatusCreated, status, string(body))
		var p view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &p))
		assert.True(t, model.StatusValue(p.Status).IsDone(), p.Status)
		ids[i] = p.ID
	}
	assert.Equal(t, ids[0], ids[1])
}

// unread is a store that cannot read the pipeline a request makes.
type unread struct {
	store.Store
	made *model.Pipeline
}

func (s *unread) CreatePipeline(p *model.Pipeline, steps ...*model.Step) error {
	s.made = p
	return s.Store.CreatePipeline(p, steps...)
}

func (s *unread) GetPipeline(id int64) (*model.Pipeline, error) {
	if s.made != nil && s.made.ID == id {
		return nil, errors.New("database is locked")
	}
	return s.Store.GetPipeline(id)
}

// A pipeline that is made and cannot be read is no failure: the client is told to send
// the request again, and gets it.
func TestMadeAndNotRead(t *testing.T) {
	env := newRunEnv(t)
	status, body := env.call(t, http.MethodPost, env.path("pipelines"), userAuth(t, env.user), RunRequest{})
	require.Equal(t, http.StatusCreated, status, string(body))
	var p view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &p))

	made := int64(1)
	for name, path := range map[string]string{
		"start": env.path("pipelines"), "restart": fmt.Sprintf("/api/v2/pipelines/%d/restart", p.ID),
	} {
		t.Run(name, func(t *testing.T) {
			auth := userAuth(t, env.user)
			auth.Set(IdempotencyKeyHeader, name)
			env.wrap = func(s store.Store) store.Store { return &unread{Store: s} }
			status, body := env.call(t, http.MethodPost, path, auth, struct{}{})
			made++
			require.Equal(t, http.StatusGatewayTimeout, status, string(body))
			assert.Contains(t, string(body), "send it again with the same Idempotency-Key")
			env.wrap = nil
			status, body, header := env.callHeader(t, http.MethodPost, path, auth, struct{}{})
			require.Equal(t, http.StatusCreated, status, string(body))
			assert.Equal(t, "true", header.Get("Idempotent-Replayed"))
			count, err := env.store.GetPipelineCount()
			require.NoError(t, err)
			assert.Equal(t, made, count)
		})
	}
}

// A restart whose config has a mistake makes a pipeline that ends with it: that is the
// answer, over v1 and v2 and to an agent, and one key makes one of them.
func TestRestartOfABrokenConfigOnce(t *testing.T) {
	const broken = "steps: [{name: a, image: b, unknown: {from_secret: [}]"
	newEnv := func(t *testing.T) (*runEnv, int64) {
		env := newRunEnv(t)
		status, body := env.call(t, http.MethodPost, env.path("pipelines"), userAuth(t, env.user), RunRequest{})
		require.Equal(t, http.StatusCreated, status, string(body))
		var p view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &p))
		env.configs = map[string]string{"build": broken}
		return env, p.ID
	}
	newContext := func(t *testing.T, env *runEnv) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		c.Set("store", env.store)
		c.Set("user", env.user)
		return c, w
	}
	// ended tells the newest pipeline, the only one made after the first
	ended := func(t *testing.T, env *runEnv) *model.Pipeline {
		t.Helper()
		list, err := env.store.GetPipelineList(env.mine, &model.ListOptionsWithAll{All: true}, nil)
		require.NoError(t, err)
		require.Len(t, list, 2)
		assert.Equal(t, model.StatusError, list[0].Status)
		assert.NotEmpty(t, list[0].Errors)
		return list[0]
	}

	t.Run("v2", func(t *testing.T) {
		env, first := newEnv(t)
		auth := userAuth(t, env.user)
		auth.Set(IdempotencyKeyHeader, "k")
		for i := range 3 {
			status, body, header := env.callHeader(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/restart", first), auth, RestartRequest{})
			require.Equal(t, http.StatusCreated, status, string(body))
			var p view.PipelineSummary
			require.NoError(t, json.Unmarshal(body, &p))
			assert.Equal(t, ended(t, env).ID, p.ID)
			assert.EqualValues(t, model.StatusError, p.Status)
			assert.Equal(t, i > 0, header.Get("Idempotent-Replayed") == "true")
			env.anotherServer()
		}
	})

	t.Run("v1", func(t *testing.T) {
		env, first := newEnv(t)
		pl, err := env.store.GetPipeline(first)
		require.NoError(t, err)
		c, w := newContext(t, env)
		c.Set("repo", env.mine)
		c.Set("pipeline", pl)
		PostPipeline(NewIdempotencyKeys())(c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), fmt.Sprintf(`"id":%d,`, ended(t, env).ID))
	})

	t.Run("MCP", func(t *testing.T) {
		env, first := newEnv(t)
		for range 3 {
			c, _ := newContext(t, env)
			agent := &mcpBackend{c: c, deps: MCPDeps{Views: env.views, Keys: env.keys}, access: v2Access(c)}
			p, _, err := agent.Restart(t.Context(), first, mcp.RestartHow{}, time.Minute)
			require.NoError(t, err)
			assert.Equal(t, ended(t, env).ID, p.ID)
			env.anotherServer()
		}
	})
}

// What failed is restarted, fails again, and is restarted of the first pipeline once
// more: made out of the restart, the new pipeline has the key of its own request.
func TestRestartFailedAgainOnce(t *testing.T) {
	env := newRunEnv(t)
	send := func(path string, req any, key string) (int64, bool) {
		t.Helper()
		auth := userAuth(t, env.user)
		auth.Set(IdempotencyKeyHeader, key)
		status, body, header := env.callHeader(t, http.MethodPost, path, auth, req)
		require.Equal(t, http.StatusCreated, status, string(body))
		var p view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &p))
		return p.ID, header.Get("Idempotent-Replayed") == "true"
	}
	fail := func(id int64) {
		t.Helper()
		p, err := env.store.GetPipeline(id)
		require.NoError(t, err)
		workflows, err := env.store.WorkflowGetTree(p)
		require.NoError(t, err)
		workflows[0].State = model.StatusFailure
		require.NoError(t, env.store.WorkflowUpdate(workflows[0]))
	}
	first, _ := send(env.path("pipelines"), RunRequest{}, "start")
	restart := fmt.Sprintf("/api/v2/pipelines/%d/restart", first)
	fail(first)
	second, _ := send(restart, RestartRequest{FailedOnly: true}, "k1")
	fail(second)
	third, replayed := send(restart, RestartRequest{FailedOnly: true}, "k2")
	assert.False(t, replayed)
	assert.NotContains(t, []int64{first, second}, third)
	for range 2 {
		again, replayed := send(restart, RestartRequest{FailedOnly: true}, "k2")
		assert.True(t, replayed)
		assert.Equal(t, third, again)
		env.anotherServer()
	}
	again, _ := send(restart, RestartRequest{FailedOnly: true}, "k1")
	assert.Equal(t, second, again)
	count, err := env.store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 3, count)
}

// A start and a restart at once with one key: one runs, the other is refused.
func TestRunV2OneKeyOfTwoRoutes(t *testing.T) {
	env := newRunEnv(t)
	auth := userAuth(t, env.user)
	status, body := env.call(t, http.MethodPost, env.path("pipelines"), auth, RunRequest{})
	require.Equal(t, http.StatusCreated, status, string(body))
	var p view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &p))

	auth.Set(IdempotencyKeyHeader, "k")
	paths := []string{env.path("pipelines"), fmt.Sprintf("/api/v2/pipelines/%d/restart", p.ID)}
	got := make([]int, len(paths))
	made := make([]view.PipelineSummary, len(paths))
	send := func(i int) http.Header {
		status, body, header := env.callHeader(t, http.MethodPost, paths[i], auth, struct{}{})
		got[i] = status
		_ = json.Unmarshal(body, &made[i]) // a refusal has no id
		return header
	}
	var wg sync.WaitGroup
	for i := range paths {
		wg.Go(func() { send(i) })
	}
	wg.Wait()
	assert.ElementsMatch(t, []int{http.StatusCreated, http.StatusConflict}, got)
	won := slices.Index(got, http.StatusCreated)
	id := made[won].ID
	assert.Equal(t, "true", send(won).Get("Idempotent-Replayed"))
	assert.Equal(t, id, made[won].ID)
	count, err := env.store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
}

// The server that made it stopped before it answered: another one answers with it, for a
// start and for a restart of all of it or of what failed.
func TestRunV2OnceOverServers(t *testing.T) {
	env := newRunEnv(t)
	send := func(path string, req any, key string) (int64, http.Header) {
		t.Helper()
		auth := userAuth(t, env.user)
		auth.Set(IdempotencyKeyHeader, key)
		status, body, header := env.callHeader(t, http.MethodPost, path, auth, req)
		require.Equal(t, http.StatusCreated, status, string(body))
		var p view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &p))
		return p.ID, header
	}
	first, _ := send(env.path("pipelines"), RunRequest{}, "start")
	pl, err := env.store.GetPipeline(first)
	require.NoError(t, err)
	restart := fmt.Sprintf("/api/v2/pipelines/%d/restart", first)

	for name, tt := range map[string]struct {
		path  string
		req   any
		other any
	}{
		"start":       {env.path("pipelines"), RunRequest{}, RunRequest{Message: "another"}},
		"restart":     {restart, RestartRequest{}, RestartRequest{FailedOnly: true}},
		"what failed": {restart, RestartRequest{FailedOnly: true}, RestartRequest{}},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "what failed" {
				workflows, err := env.store.WorkflowGetTree(pl)
				require.NoError(t, err)
				workflows[0].State = model.StatusFailure
				require.NoError(t, env.store.WorkflowUpdate(workflows[0]))
			}
			made, header := send(tt.path, tt.req, name)
			if name != "start" {
				assert.Empty(t, header.Get("Idempotent-Replayed"))
			}
			env.anotherServer()
			again, header := send(tt.path, tt.req, name)
			assert.Equal(t, made, again)
			assert.Equal(t, "true", header.Get("Idempotent-Replayed"))

			auth := userAuth(t, env.user)
			auth.Set(IdempotencyKeyHeader, name)
			status, _ := env.call(t, http.MethodPost, tt.path, auth, tt.other)
			assert.Equal(t, http.StatusConflict, status, "the key is of another request")
		})
	}
	pipelines, err := env.store.GetPipelineList(env.mine, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	assert.Len(t, pipelines, 3, "one of each")
}

// Any other field makes it another request, which the key of the first is not for.
func TestRunFingerprint(t *testing.T) {
	of := func(repo int64, req RunRequest) string {
		return (&manualRun{repo: &model.Repo{ID: repo}}).fingerprint(&req)
	}
	whole := RunRequest{Branch: "b", Workflow: "w", Message: "m", Variables: map[string]string{"A": "1", "B": "2"}}
	same := whole
	same.Variables = map[string]string{"B": "2", "A": "1"}
	assert.Equal(t, of(1, whole), of(1, same))
	others := map[string]string{"repo": of(2, whole)}
	for name, change := range map[string]func(*RunRequest){
		"branch":            func(r *RunRequest) { r.Branch = "c" },
		"workflow":          func(r *RunRequest) { r.Workflow = "" },
		"message":           func(r *RunRequest) { r.Message = "n" },
		"value":             func(r *RunRequest) { r.Variables = map[string]string{"A": "1", "B": "3"} },
		"name":              func(r *RunRequest) { r.Variables = map[string]string{"A": "1", "C": "2"} },
		"one less":          func(r *RunRequest) { r.Variables = map[string]string{"A": "1"} },
		"a deployment":      func(r *RunRequest) { r.Deploy = &DeployRequest{Pipeline: 1, To: "a"} },
		"another target":    func(r *RunRequest) { r.Deploy = &DeployRequest{Pipeline: 1, To: "b"} },
		"another task":      func(r *RunRequest) { r.Deploy = &DeployRequest{Pipeline: 1, To: "a", Task: "t"} },
		"another pipeline":  func(r *RunRequest) { r.Deploy = &DeployRequest{Pipeline: 2, To: "a"} },
		"one more, empty":   func(r *RunRequest) { r.Variables = map[string]string{"A": "1", "B": "2", "C": ""} },
		"a field in a name": func(r *RunRequest) { r.Variables = map[string]string{`A"="1"/"B`: "2"} },
	} {
		req := whole
		change(&req)
		others[name] = of(1, req)
	}
	seen := map[string]string{of(1, whole): "the first"}
	for name, of := range others {
		assert.Empty(t, seen[of], name)
		seen[of] = name
	}
}

func TestRepoBranchesV2(t *testing.T) {
	env := newRunEnv(t)
	status, body := env.call(t, http.MethodGet, env.path("branches"), userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"items":["main","a","next"]}`, string(body), "the default one first, each once")
}

const (
	onDeploy   = "when: {event: deployment}\nparams: {CHANNEL: {default: stable, options: [stable, testing]}}\n" + runSteps
	onStaging  = "when: {event: deployment, evaluate: 'CI_PIPELINE_DEPLOY_TARGET == \"staging\"'}\n" + runSteps
	ofItsMaker = "when: {event: deployment, evaluate: 'CI_PIPELINE_AUTHOR == \"guest\"'}\n" + runSteps
)

// deployable is a pipeline of a push that passed, of a repo that allows deployments.
func (env *runEnv) deployable(t *testing.T) *model.Pipeline {
	t.Helper()
	storetest.SetSettings(t, env.store, env.mine, model.AcceptDeployments.Patch(true))
	env.configs = map[string]string{"build": runBuild, "publish": onDeploy, "staging": onStaging, "guest": ofItsMaker}
	status, body := env.call(t, http.MethodPost, env.path("pipelines"), userAuth(t, env.user), RunRequest{
		Branch: "next", Workflow: "build", Variables: map[string]string{"OLD": "1"},
	})
	require.Equal(t, http.StatusCreated, status, string(body))
	var made view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &made))
	p, err := env.store.GetPipeline(made.ID)
	require.NoError(t, err)
	p.Status, p.Author, p.Sender = model.StatusSuccess, "guest", "guest"
	require.NoError(t, env.store.UpdatePipeline(p))
	return p
}

func TestDeployV2(t *testing.T) {
	env := newRunEnv(t)
	of := env.deployable(t)
	ask := func(to string) RunRequest {
		return RunRequest{Deploy: &DeployRequest{Pipeline: of.Number, To: to, Task: "a task"}, Variables: map[string]string{"CHANNEL": "testing"}}
	}
	states := func(p view.RunPreview) map[string]string {
		of := make(map[string]string)
		for _, w := range p.Workflows {
			of[w.Name] = w.State
		}
		return of
	}

	p := env.preview(t, ask(""))
	assert.True(t, p.Starts, "told before there is a target")
	assert.Equal(t, "next", p.Branch)
	assert.Equal(t, "sha-next", p.Commit)
	assert.Empty(t, p.Targets)
	require.Len(t, p.Params, 1)
	assert.Equal(t, "CHANNEL", p.Params[0].Name)
	assert.Equal(t, map[string]string{
		"build": view.RunStateLeftOut, "guest": view.RunStateLeftOut, "publish": view.RunStateRuns, "staging": view.RunStateLeftOut,
	}, states(p), "the author is who deploys")
	assert.Equal(t, view.RunStateRuns, states(env.preview(t, ask("staging")))["staging"], "the target is known to the config")
	require.Len(t, env.restarts, 1, "the config is read once")
	assert.Len(t, env.restarts[0], 4, "it is the one stored with the pipeline")
	started := env.started

	auth := userAuth(t, env.user)
	auth.Set(IdempotencyKeyHeader, "k")
	var made view.PipelineSummary
	for range 2 {
		status, body := env.call(t, http.MethodPost, env.path("pipelines"), auth, ask(" production "))
		require.Equal(t, http.StatusCreated, status, string(body))
		require.NoError(t, json.Unmarshal(body, &made))
	}
	assert.Equal(t, started+1, env.started, "once for a key")
	require.Len(t, made.Workflows, 1)
	assert.Equal(t, "publish", made.Workflows[0].Name)
	stored, err := env.store.GetPipeline(made.ID)
	require.NoError(t, err)
	assert.Equal(t, model.EventDeploy, stored.Event)
	assert.Equal(t, "production", stored.DeployTo)
	assert.Equal(t, "a task", stored.DeployTask)
	assert.Equal(t, env.user.Login, stored.Author)
	assert.Equal(t, env.user.Login, stored.Sender)
	assert.Equal(t, "sha-next", stored.Commit)
	assert.Equal(t, of.Number, stored.Parent)
	assert.Empty(t, stored.SelectedWorkflow)
	assert.Equal(t, map[string]string{"CHANNEL": "testing"}, stored.AdditionalVariables, "those of the request alone")
	assert.Equal(t, []string{"production"}, env.preview(t, ask("")).Targets)

	// nothing runs on it: told, and nothing is left
	env.configs = map[string]string{"build": runBuild}
	assert.True(t, env.preview(t, ask("prod")).Starts, "what was read is kept")
	status, body := env.call(t, http.MethodPost, env.path("pipelines"), userAuth(t, env.user), ask("prod"))
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, string(body), fmt.Sprintf("no workflow of #%d would run on a deployment to prod", of.Number))
	pipelines, err := env.store.GetPipelineList(env.mine, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	assert.Len(t, pipelines, 2)
}

func TestDeployV2Refused(t *testing.T) {
	env := newRunEnv(t)
	of := env.deployable(t)
	whole := func() RunRequest { return RunRequest{Deploy: &DeployRequest{Pipeline: of.Number, To: "prod"}} }
	passed := func(status model.StatusValue) {
		of.Status = status
		require.NoError(t, env.store.UpdatePipeline(of))
	}
	fork := func(is bool) {
		of.FromFork = is
		require.NoError(t, env.store.UpdatePipeline(of))
	}
	allowed := func(is bool) { storetest.SetSettings(t, env.store, env.mine, model.AcceptDeployments.Patch(is)) }
	long := strings.Repeat("a", deployTextMaxLen+1)
	started := env.started
	for _, tt := range []struct {
		name   string
		change func(*RunRequest)
		before func()
		status int
		want   string
		start  bool // a preview is not refused
	}{
		{"no target", func(r *RunRequest) { r.Deploy.To = " " }, nil, http.StatusBadRequest, "want a target", true},
		{"a long target", func(r *RunRequest) { r.Deploy.To = long }, nil, http.StatusBadRequest, "at most 250 bytes", false},
		{"a long task", func(r *RunRequest) { r.Deploy.Task = long }, nil, http.StatusBadRequest, "at most 250 bytes", false},
		{"a NUL in the target", func(r *RunRequest) { r.Deploy.To = "pr\x00od" }, nil, http.StatusBadRequest, "no control or format characters", false},
		{"a target read from the right", func(r *RunRequest) { r.Deploy.To = "\u202eprod" }, nil, http.StatusBadRequest, "no control or format characters", false},
		{"two lines of a task", func(r *RunRequest) { r.Deploy.Task = "a\nb" }, nil, http.StatusBadRequest, "no control or format characters", false},
		{"a branch", func(r *RunRequest) { r.Branch = "main" }, nil, http.StatusBadRequest, `"param":"deploy"`, false},
		{"a workflow", func(r *RunRequest) { r.Workflow = "build" }, nil, http.StatusBadRequest, `"param":"deploy"`, false},
		{"a message", func(r *RunRequest) { r.Message = "m" }, nil, http.StatusBadRequest, `"param":"deploy"`, false},
		{"no such pipeline", func(r *RunRequest) { r.Deploy.Pipeline = 99 }, nil, http.StatusBadRequest, "there is no pipeline #99", false},
		{"one of a fork", nil, func() { fork(true) }, http.StatusConflict, "a pipeline of a fork cannot be deployed", false},
		{"one that failed", nil, func() { fork(false); passed(model.StatusFailure) }, http.StatusConflict, "did not pass", false},
		{"one that runs", nil, func() { passed(model.StatusRunning) }, http.StatusConflict, "did not pass", false},
		{"the repo allows none", nil, func() { passed(model.StatusSuccess); allowed(false) }, http.StatusConflict, "does not allow deployments", false},
		{"who may only read", nil, func() { allowed(true); env.perm(t, env.mine, true) }, http.StatusForbidden, "push access", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := whole()
			if tt.change != nil {
				tt.change(&req)
			}
			if tt.before != nil {
				tt.before()
			}
			for _, path := range []string{"pipelines", "pipelines/preview"} {
				status, body := env.call(t, http.MethodPost, env.path(path), userAuth(t, env.user), req)
				if tt.start && path == "pipelines/preview" {
					assert.Equal(t, http.StatusOK, status, string(body))
					continue
				}
				assert.Equal(t, tt.status, status, string(body))
				assert.Contains(t, string(body), tt.want)
			}
		})
	}
	assert.Equal(t, started, env.started)
}

// The preview of a deployment tells what the config stored has wrong, and the deployments
// it cancels: to its target only.
func TestPreviewDeployV2(t *testing.T) {
	env := newRunEnv(t)
	of := env.deployable(t)
	storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventDeploy}))
	for i, p := range []*model.Pipeline{
		{Event: model.EventDeploy, DeployTo: "production"}, {Event: model.EventDeploy, DeployTo: "staging"}, {Event: model.EventManual},
	} {
		p.RepoID, p.Number, p.Status, p.Branch = env.mine.ID, of.Number+int64(i)+1, model.StatusRunning, of.Branch
		require.NoError(t, env.store.CreatePipeline(p))
	}
	ask := RunRequest{Deploy: &DeployRequest{Pipeline: of.Number, To: "production"}}
	p := env.preview(t, ask)
	assert.True(t, p.Starts)
	assert.Equal(t, []int64{of.Number + 1}, p.Cancels)

	broken := env.deployable(t)
	ask.Deploy.Pipeline = broken.Number
	env.configs = map[string]string{"publish": "steps: [{name: a, image: b, unknown: {from_secret: [}]"}
	p = env.preview(t, ask)
	assert.False(t, p.Starts)
	assert.Empty(t, p.Cancels, "nothing starts")
	require.NotEmpty(t, p.Errors)
	assert.False(t, p.Errors[0].IsWarning)
	assert.Equal(t, "next", p.Branch, "what is deployed is told all the same")
}

// A target that a start is refused is not offered: the forge may have made a deployment
// to one.
func TestPreviewDeployV2Targets(t *testing.T) {
	env := newRunEnv(t)
	of := env.deployable(t)
	for i, to := range []string{
		"0", "1", "2", "3", "4", "5", "pr\u202eod", "a\nb", " spaced", strings.Repeat("a", deployTextMaxLen+1), strings.Repeat("b", deployTextMaxLen),
	} {
		require.NoError(t, env.store.CreatePipeline(&model.Pipeline{
			RepoID: env.mine.ID, Number: of.Number + int64(i) + 1, Event: model.EventDeploy, DeployTo: to, Status: model.StatusSuccess,
		}))
	}
	p := env.preview(t, RunRequest{Deploy: &DeployRequest{Pipeline: of.Number}})
	assert.Equal(t, []string{strings.Repeat("b", deployTextMaxLen), "5", "4", "3", "2"}, p.Targets)
}

func TestMayDeployV2(t *testing.T) {
	env := newRunEnv(t)
	of := env.deployable(t)
	may := func(header http.Header) bool {
		t.Helper()
		status, body := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d", of.ID), header, nil)
		require.Equal(t, http.StatusOK, status, string(body))
		var p view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &p))
		return p.MayDeploy
	}
	bot := env.createBot(t, BotTokenRequest{Name: "b", Scopes: []model.BotScope{model.BotScopeRead, model.BotScopeRestart}})
	assert.True(t, may(userAuth(t, env.user)))
	assert.False(t, may(botAuth(bot.Token)), "a bot token cannot")
	storetest.SetSettings(t, env.store, env.mine, model.AcceptDeployments.Patch(false))
	assert.False(t, may(userAuth(t, env.user)), "the repo allows none")
	storetest.SetSettings(t, env.store, env.mine, model.AcceptDeployments.Patch(true))
	for _, status := range []model.StatusValue{model.StatusFailure, model.StatusRunning} {
		of.Status = status
		require.NoError(t, env.store.UpdatePipeline(of))
		assert.False(t, may(userAuth(t, env.user)), "one that did not pass: %s", status)
	}
	of.Event, of.Status = model.EventPull, model.StatusSuccess
	require.NoError(t, env.store.UpdatePipeline(of))
	assert.True(t, may(userAuth(t, env.user)), "one of a pull request of the repo itself")
	of.FromFork = true
	require.NoError(t, env.store.UpdatePipeline(of))
	assert.False(t, may(userAuth(t, env.user)), "one of a fork")
	of.FromFork = false
	require.NoError(t, env.store.UpdatePipeline(of))
	env.perm(t, env.mine, true)
	assert.False(t, may(userAuth(t, env.user)), "who may only read")
}

// A restart whose config has nothing to run any more is not made: nothing would end it.
func TestRestartV2OfNothing(t *testing.T) {
	env := newRunEnv(t)
	of := env.deployable(t)
	of.SelectedWorkflow = ""
	require.NoError(t, env.store.UpdatePipeline(of))
	env.configs = map[string]string{"nightly": runCron}
	status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/restart", of.ID), userAuth(t, env.user), RestartRequest{})
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, string(body), "selects none of its workflows any more")
	pipelines, err := env.store.GetPipelineList(env.mine, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	assert.Len(t, pipelines, 1)
}

func TestRunV2Refused(t *testing.T) {
	env := newRunEnv(t)
	start, preview := env.path("pipelines"), env.path("pipelines/preview")
	bot := env.createBot(t, BotTokenRequest{Name: "b", Scopes: []model.BotScope{model.BotScopeRestart}})
	for _, tt := range []struct {
		name, method, path string
		header             http.Header
		body               any
		headErr            error
		status             int
		want               string
	}{
		{"no login", http.MethodPost, start, nil, RunRequest{}, nil, http.StatusUnauthorized, ""},
		{"a bot token", http.MethodPost, start, botAuth(bot.Token), RunRequest{}, nil, http.StatusForbidden, ""},
		{"another's repo", http.MethodPost, fmt.Sprintf("/api/v2/repos/%d/pipelines", env.theirs.ID), userAuth(t, env.user), RunRequest{}, nil, http.StatusNotFound, "not found"},
		{"no body", http.MethodPost, preview, userAuth(t, env.user), nil, nil, http.StatusBadRequest, `"param":"body"`},
		{"a field misspelled, preview", http.MethodPost, preview, userAuth(t, env.user), map[string]any{"vars": 1}, nil, http.StatusBadRequest, `"param":"vars"`},
		{"a field misspelled", http.MethodPost, start, userAuth(t, env.user), map[string]any{"vars": 1}, nil, http.StatusBadRequest, `"param":"vars"`},
		{"no such branch", http.MethodPost, preview, userAuth(t, env.user), RunRequest{Branch: "gone"}, nil, http.StatusBadRequest, `"param":"branch"`},
		{"the forge is away", http.MethodPost, preview, userAuth(t, env.user), RunRequest{}, errors.New("502"), http.StatusServiceUnavailable, `"retryable":true`},
		{"the forge is away, a start", http.MethodPost, start, userAuth(t, env.user), RunRequest{}, errors.New("502"), http.StatusServiceUnavailable, `"code":"unavailable"`},
		{"the forge is away, branches", http.MethodGet, env.path("branches"), userAuth(t, env.user), nil, errors.New("502"), http.StatusServiceUnavailable, "the forge did not answer as it should"},
		{"the forge limits", http.MethodPost, preview, userAuth(t, env.user), RunRequest{}, &forge_types.RateLimitError{Reset: time.Now().Add(time.Hour)}, http.StatusServiceUnavailable, `"message":"the forge limits the calls until `},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env.headErr = tt.headErr
			status, body := env.call(t, tt.method, tt.path, tt.header, tt.body)
			assert.Equal(t, tt.status, status, string(body))
			assert.Contains(t, string(body), tt.want)
		})
	}
	env.headErr = nil

	t.Run("the files cannot be read", func(t *testing.T) {
		env.fetchErr = errors.New("502")
		status, body := env.call(t, http.MethodPost, preview, userAuth(t, env.user), RunRequest{})
		assert.Equal(t, http.StatusServiceUnavailable, status)
		assert.Contains(t, string(body), "the service of the config did not answer: try again")
		env.fetchErr = nil
	})
	t.Run("other configs are being built", func(t *testing.T) {
		release, err := acquireConfigBuild(t.Context(), configBuildsV2, time.Minute)
		require.NoError(t, err)
		defer release()
		was := configBuildWait
		configBuildWait = time.Millisecond
		defer func() { configBuildWait = was }()
		status, body := env.call(t, http.MethodPost, preview, userAuth(t, env.user), RunRequest{})
		assert.Equal(t, http.StatusTooManyRequests, status, string(body))
		assert.Contains(t, string(body), `"code":"overloaded"`)
	})
	t.Run("a repo turned off", func(t *testing.T) {
		env.mine.IsActive = false
		require.NoError(t, env.store.UpdateRepo(env.mine))
		status, body := env.call(t, http.MethodPost, start, userAuth(t, env.user), RunRequest{})
		assert.Equal(t, http.StatusConflict, status)
		assert.Contains(t, string(body), "turned off")
	})
	t.Run("a repo to be settled first", func(t *testing.T) {
		env.mine.IsActive = true
		require.NoError(t, env.store.UpdateRepo(env.mine))
		unsettled := model.ForgeCheck{State: model.ForgeUnsettled, Reason: "settle it"}
		require.NoError(t, env.store.RepoForgeChecked(env.mine.ID, unsettled, nil))
		env.headErr = errors.New("the forge was asked")
		for _, path := range []string{start, preview} {
			status, body := env.call(t, http.MethodPost, path, userAuth(t, env.user), map[string]any{"branch": "main"})
			assert.Equal(t, http.StatusConflict, status, path)
			assert.Contains(t, string(body), "settle it", path)
		}
		env.headErr = nil
		require.NoError(t, env.store.RepoForgeChecked(env.mine.ID, model.ForgeCheck{}, nil))
	})
	t.Run("who may only read", func(t *testing.T) {
		env.perm(t, env.mine, true)
		for _, path := range []string{start, preview} {
			status, body := env.call(t, http.MethodPost, path, userAuth(t, env.user), RunRequest{})
			assert.Equal(t, http.StatusForbidden, status)
			assert.Contains(t, string(body), "push access")
		}
	})
}

// The values of the variables of a pipeline are told to those who may push, and
// nowhere to those who only read it: these are told the names.
func TestPipelineV2Variables(t *testing.T) {
	env := newRunEnv(t)
	const value = "a-value-of-a-run"
	of := make(map[int64]string, 2)
	for _, repo := range []*model.Repo{env.mine, env.open} {
		p := &model.Pipeline{
			RepoID: repo.ID, Number: 1, Event: model.EventManual, Branch: "main", Status: model.StatusSuccess,
			AdditionalVariables: map[string]string{"TO": value, "A": value},
		}
		require.NoError(t, env.store.CreatePipeline(p))
		of[repo.ID] = fmt.Sprintf("/api/v2/pipelines/%d", p.ID)
	}
	reads := env.createBot(t, BotTokenRequest{Name: "reads", Scopes: []model.BotScope{model.BotScopeRead}})
	restarts := env.createBot(t, BotTokenRequest{Name: "restarts", Scopes: []model.BotScope{model.BotScopeRead, model.BotScopeRestart}})
	told := func(repo *model.Repo, header http.Header) bool {
		t.Helper()
		status, body := env.call(t, http.MethodGet, of[repo.ID], header, nil)
		require.Equal(t, http.StatusOK, status, string(body))
		var p view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &p))
		assert.Equal(t, []string{"A", "TO"}, p.VariableNames)
		if p.Variables == nil {
			assert.NotContains(t, string(body), value)
			return false
		}
		assert.Equal(t, map[string]string{"TO": value, "A": value}, p.Variables)
		return true
	}

	assert.True(t, told(env.mine, userAuth(t, env.user)), "who may push")
	assert.False(t, told(env.mine, botAuth(reads.Token)), "a bot token that only reads, of one who may push")
	assert.True(t, told(env.mine, botAuth(restarts.Token)), "a bot token that may restart")
	assert.False(t, told(env.open, userAuth(t, env.user)), "a guest of a public repo")
	assert.False(t, told(env.open, botAuth(restarts.Token)), "a bot token that may restart, of a guest")
	status, list := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines?repo=%d", env.mine.ID), userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, string(list), `"trigger":"manual"`)
	assert.NotContains(t, string(list), value, "the list has none")

	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Synced: env.synced()}))
	assert.False(t, told(env.mine, userAuth(t, env.user)), "a reader")
	assert.False(t, told(env.mine, botAuth(restarts.Token)), "a bot token that may restart, of a reader")
}
