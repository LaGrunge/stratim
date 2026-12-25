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

package router

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	queue_mocks "go.woodpecker-ci.org/woodpecker/v3/server/queue/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// configOf gives the pipeline the files as its config.
func (env *botRouterEnv) configOf(t *testing.T, p *model.Pipeline, files map[string]string) {
	t.Helper()
	for name, data := range files {
		kept, err := env.store.ConfigPersist(&model.Config{RepoID: p.RepoID, Name: name, Data: []byte(data), Hash: fmt.Sprintf("%x", data)})
		require.NoError(t, err)
		require.NoError(t, env.store.PipelineConfigCreate(&model.PipelineConfig{PipelineID: p.ID, ConfigID: kept.ID}))
	}
}

// TestMenuRights: who may do what the menus of a pipeline and of a step offer, by the
// right on the repo and by what they are authenticated with.
func TestMenuRights(t *testing.T) {
	env := newBotRouterEnv(t)
	f := env.forge(t)
	f.EXPECT().Name().Return("mock").Maybe()
	f.EXPECT().URL().Return("https://forge.test").Maybe()
	server.Config.Services.LogStore = env.store
	p, step := env.pipelines[env.mine.ID], env.steps[env.mine.ID]
	waiting := &model.Pipeline{RepoID: env.mine.ID, Number: 2, Status: model.StatusPending}
	require.NoError(t, env.store.CreatePipeline(waiting))
	workflow := &model.Workflow{PipelineID: waiting.ID, PID: 1, Name: "build", State: model.StatusPending}
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{workflow}))
	q := queue_mocks.NewMockQueue(t)
	q.EXPECT().PrioritizeAtOnce(mock.Anything, []string{fmt.Sprint(workflow.ID)}, mock.Anything).Return([]string{fmt.Sprint(workflow.ID)}, nil)
	server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), env.store, q, memory.New())

	now := time.Now().Unix()
	stranger := env.person(t, "stranger", false, &model.Perm{Synced: now})
	reader := env.person(t, "reader", false, &model.Perm{Synced: now, Pull: true})
	writer := env.person(t, "writer", false, &model.Perm{Synced: now, Pull: true, Push: true})
	repoAdmin := env.person(t, "repo-admin", false, &model.Perm{Synced: now, Pull: true, Push: true, Admin: true})
	root := env.person(t, "root", true, nil)
	env.owner.Admin = true // of the bot tokens
	require.NoError(t, env.store.UpdateUser(env.owner))
	bot := func(scopes ...model.BotScope) http.Header {
		return http.Header{bottoken.Header: {env.token(t, scopes, env.mine.ID)}}
	}

	const (
		ok           = http.StatusOK
		unauthorized = http.StatusUnauthorized
		forbidden    = http.StatusForbidden
		notFound     = http.StatusNotFound
	)
	for _, who := range []struct {
		name                                   string
		auth                                   http.Header
		config, metadata, download, prioritize int
	}{
		{"nobody", nil, unauthorized, unauthorized, unauthorized, unauthorized},
		{"stranger", sessionAuth(t, stranger), notFound, notFound, notFound, forbidden},
		{"reader", sessionAuth(t, reader), ok, forbidden, ok, forbidden},
		{"writer", sessionAuth(t, writer), ok, ok, ok, forbidden},
		{"admin of the repo", sessionAuth(t, repoAdmin), ok, ok, ok, forbidden},
		{"admin of the server", sessionAuth(t, root), ok, ok, ok, ok},
		{"personal token of a reader", personalAuth(t, reader), ok, forbidden, ok, forbidden},
		{"personal token of an admin", personalAuth(t, root), ok, ok, ok, forbidden},
		{"bot token that reads", bot(model.BotScopeRead), ok, forbidden, ok, forbidden},
		{"bot token of every scope", bot(allScopes...), ok, forbidden, ok, forbidden},
		{"bot token that does not read", bot(model.BotScopeRestart), forbidden, forbidden, forbidden, forbidden},
	} {
		t.Run(who.name, func(t *testing.T) {
			for _, tt := range []struct {
				method, path string
				want         int
			}{
				{http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/config", p.ID), who.config},
				{http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/metadata", p.ID), who.metadata},
				{http.MethodGet, fmt.Sprintf("/api/v2/steps/%d/log/download", step.ID), who.download},
				{http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/prioritize", waiting.ID), who.prioritize},
			} {
				w := env.do(tt.method, tt.path, who.auth)
				assert.Equal(t, tt.want, w.Code, "%s: %s", tt.path, w.Body)
				if tt.want != ok {
					assert.Contains(t, w.Body.String(), `"code":`, "an error of API v2")
				}
			}
		})
	}

	t.Run("a public repo is read by who logged in", func(t *testing.T) {
		env.mine.ForgeVisibility = model.VisibilityPublic
		require.NoError(t, env.store.UpdateRepo(env.mine))
		for _, path := range []string{fmt.Sprintf("/api/v2/pipelines/%d/config", p.ID), fmt.Sprintf("/api/v2/pipelines/%d/metadata", p.ID), fmt.Sprintf("/api/v2/steps/%d/log/download", step.ID)} {
			assert.Equal(t, unauthorized, env.do(http.MethodGet, path, nil).Code, path)
		}
	})
}

func TestPrioritizeV2(t *testing.T) {
	env := newBotRouterEnv(t)
	root := sessionAuth(t, env.person(t, "root", true, nil))
	q := queue_mocks.NewMockQueue(t)
	server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), env.store, q, memory.New())
	made := func(status model.StatusValue, states ...model.StatusValue) (int64, []string) {
		p := &model.Pipeline{RepoID: env.mine.ID, Status: status}
		require.NoError(t, env.store.CreatePipeline(p))
		workflows, waiting := make([]*model.Workflow, len(states)), []string(nil)
		for i, state := range states {
			workflows[i] = &model.Workflow{PipelineID: p.ID, PID: i + 1, Name: fmt.Sprint("w", i), State: state}
		}
		require.NoError(t, env.store.WorkflowsCreate(workflows))
		for _, w := range workflows {
			if w.State == model.StatusPending {
				waiting = append(waiting, fmt.Sprint(w.ID))
			}
		}
		return p.ID, waiting
	}
	post := func(id int64) (int, string) {
		w := env.do(http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/prioritize", id), root)
		return w.Code, w.Body.String()
	}

	id, ids := made(model.StatusRunning, model.StatusPending, model.StatusRunning, model.StatusPending)
	q.EXPECT().PrioritizeAtOnce(mock.Anything, ids, mock.Anything).Return(ids, nil).Once()
	code, body := post(id)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"moved":2}`, body)

	// an agent took one meanwhile
	q.EXPECT().PrioritizeAtOnce(mock.Anything, ids, mock.Anything).Return(ids[:1], nil).Once()
	_, body = post(id)
	assert.JSONEq(t, `{"moved":1}`, body)

	// and then the other
	q.EXPECT().PrioritizeAtOnce(mock.Anything, ids, mock.Anything).Return(nil, nil).Once()
	code, body = post(id)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, body, "nothing of the pipeline waits in the queue")

	running, _ := made(model.StatusRunning, model.StatusRunning)
	code, _ = post(running)
	assert.Equal(t, http.StatusConflict, code, "nothing waits")
	code, _ = post(env.pipelines[env.mine.ID].ID)
	assert.Equal(t, http.StatusConflict, code, "it ended")
	code, _ = post(999)
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, http.StatusBadRequest, env.do(http.MethodPost, "/api/v2/pipelines/x/prioritize", root).Code)
}

// TestPrioritizeTellsAtOnce: who asks right after the answer is told the new order.
func TestPrioritizeTellsAtOnce(t *testing.T) {
	env := newBotRouterEnv(t)
	root := sessionAuth(t, env.person(t, "root", true, nil))
	ctx := t.Context()
	q := queue.NewMemoryQueue(ctx)
	server.Config.Services.Scheduler = scheduler.NewScheduler(ctx, env.store, q, memory.New())
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })
	agent := &model.Agent{Name: "a", Capacity: 1, LastContact: time.Now().Unix(), ProtoVersion: proto.Version, OrgID: model.IDNotSet, OwnerID: model.IDNotSet}
	require.NoError(t, env.store.AgentCreate(agent))

	var ids []int64
	var tasks []*model.Task
	for i := range 4 { // the agent has the first, the others wait
		status := model.StatusPending
		if i == 0 {
			status = model.StatusRunning
		}
		p := &model.Pipeline{RepoID: env.mine.ID, Status: status}
		require.NoError(t, env.store.CreatePipeline(p))
		w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "build", State: status}
		require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{w}))
		ids = append(ids, p.ID)
		tasks = append(tasks, &model.Task{ID: fmt.Sprint(w.ID), PipelineID: p.ID, RepoID: env.mine.ID, Data: []byte("{}"), RunOn: []string{"success"}})
	}
	require.NoError(t, q.PushAtOnce(ctx, tasks))
	_, err := q.Poll(ctx, agent.ID, false, func(*model.Task) (bool, int) { return true, 1 })
	require.NoError(t, err)

	for i := range 50 {
		id := ids[1+i%3]
		require.Equal(t, http.StatusOK, env.do(http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/prioritize", id), root).Code)
		w := env.do(http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d", id), root)
		var got view.PipelineSummary
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), w.Body.String())
		require.Len(t, got.Workflows, 1)
		why := got.Workflows[0].Waiting
		require.NotNil(t, why, w.Body.String())
		require.Equal(t, view.WaitingAllBusy, why.Reason)
		require.Zero(t, why.Ahead, "move %d", i)
		require.Equal(t, "No workflow of another pipeline comes first.", why.Message)
	}
}

func TestPipelineConfigV2(t *testing.T) {
	env := newBotRouterEnv(t)
	auth := personalAuth(t, env.owner)
	first := env.pipelines[env.mine.ID]
	const build = "steps:\n  test:\n    image: alpine\n    environment:\n      TOKEN:\n        from_secret: token\n"
	env.configOf(t, first, map[string]string{".woodpecker/lint.yaml": "steps: {}", ".woodpecker/build.yaml": build})
	restart := func(number, parent int64, files map[string]string) *model.Pipeline {
		p := &model.Pipeline{RepoID: env.mine.ID, Number: number, Parent: parent, Status: model.StatusSuccess, Errors: []*pipeline_errors.PipelineError{
			{Type: pipeline_errors.PipelineErrorTypeLinter, Message: "m", IsWarning: true, Data: &pipeline_errors.LinterErrorData{File: "build", Field: "steps.test.image"}},
			{Type: pipeline_errors.PipelineErrorTypeLinter, Message: "again", IsWarning: true, Data: &pipeline_errors.LinterErrorData{File: "build", Field: "steps.test.image"}},
			{Type: pipeline_errors.PipelineErrorTypeLinter, Message: "n", IsWarning: true, Data: &pipeline_errors.LinterErrorData{File: "gone", Field: "steps.test"}},
			{Type: pipeline_errors.PipelineErrorTypeGeneric, Message: "o"},
		}}
		require.NoError(t, env.store.CreatePipeline(p))
		env.configOf(t, p, files)
		return p
	}
	same := restart(2, 1, map[string]string{".woodpecker/lint.yaml": "steps: {}", ".woodpecker/build.yaml": build})
	other := restart(3, 1, map[string]string{".woodpecker/new.yaml": "steps: {}", ".woodpecker/build.yaml": build + "\n"})
	orphan := restart(4, 77, nil)
	path := func(p *model.Pipeline) string { return fmt.Sprintf("/api/v2/pipelines/%d/config", p.ID) }

	got := tell[view.PipelineConfig](t, env, path(first), auth)
	assert.Equal(t, view.PipelineConfig{PipelineID: first.ID, RepoID: env.mine.ID, Number: 1, Repo: "owner/mine", Files: []view.ConfigFile{
		{Name: ".woodpecker/build.yaml", Data: build, Lines: 6}, {Name: ".woodpecker/lint.yaml", Data: "steps: {}", Lines: 1},
	}}, got)

	got = tell[view.PipelineConfig](t, env, path(same), auth)
	assert.Equal(t, &view.ConfigCompared{Number: 1, Same: true}, got.RestartOf)
	assert.Equal(t, []view.ConfigPlace{{File: "build", Field: "steps.test.image", Name: ".woodpecker/build.yaml", Line: 3}}, got.Places)

	got = tell[view.PipelineConfig](t, env, path(other), auth)
	assert.Equal(t, &view.ConfigCompared{Number: 1, Changed: []string{".woodpecker/build.yaml", ".woodpecker/lint.yaml", ".woodpecker/new.yaml"}}, got.RestartOf)

	w := env.do(http.MethodGet, path(orphan), auth)
	assert.Contains(t, w.Body.String(), `"files":[]`)
	assert.NotContains(t, w.Body.String(), "restart_of", "the pipeline before was deleted")

	w = env.do(http.MethodGet, path(first), auth)
	auth["If-None-Match"] = []string{w.Header().Get("ETag")}
	assert.Equal(t, http.StatusNotModified, env.do(http.MethodGet, path(first), auth).Code)
	delete(auth, "If-None-Match")
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, "/api/v2/pipelines/999/config", auth).Code)
	assert.Equal(t, http.StatusBadRequest, env.do(http.MethodGet, "/api/v2/pipelines/x/config", auth).Code)
}

func TestPipelineMetadataV2(t *testing.T) {
	env := newBotRouterEnv(t)
	f := env.forge(t)
	f.EXPECT().Name().Return("mock").Maybe()
	f.EXPECT().URL().Return("https://forge.test").Maybe()
	p := &model.Pipeline{RepoID: env.mine.ID, Number: 2, Status: model.StatusSuccess}
	require.NoError(t, env.store.CreatePipeline(p))
	path := fmt.Sprintf("/api/v2/pipelines/%d/metadata", p.ID)

	m := tell[metadata.Metadata](t, env, path, personalAuth(t, env.owner))
	assert.Equal(t, int64(2), m.Curr.Number)
	assert.Equal(t, int64(1), m.Prev.Number)
	assert.Equal(t, "mine", m.Repo.Name)
	w := env.do(http.MethodGet, path, personalAuth(t, env.owner))
	assert.Equal(t, `attachment; filename=mine-2-metadata.json`, w.Header().Get("Content-Disposition"))
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, "/api/v2/pipelines/999/metadata", personalAuth(t, env.owner)).Code)
	assert.Equal(t, http.StatusBadRequest, env.do(http.MethodGet, "/api/v2/pipelines/0/metadata", personalAuth(t, env.owner)).Code)
}

func TestStepLogDownloadV2(t *testing.T) {
	env := newBotRouterEnv(t)
	server.Config.Services.LogStore = env.store
	auth := personalAuth(t, env.owner)
	p := &model.Pipeline{RepoID: env.mine.ID, Number: 2, Status: model.StatusSuccess}
	require.NoError(t, env.store.CreatePipeline(p))
	step := func(pid int, name string, attempt int, change func(*model.Step)) *model.Step {
		s := &model.Step{PipelineID: p.ID, PPID: 1, PID: pid, Name: name, State: model.StatusSuccess, Attempt: attempt}
		if change != nil {
			change(s)
		}
		return s
	}
	plain := step(2, "unit tests", 1, nil)
	retried := step(3, "again", 2, nil)
	odd := step(4, "a/b\"\u202e\r\nx", 1, nil)
	expired := step(5, "old", 1, func(s *model.Step) { s.LogDeleted, s.LogExpired, s.LogKeptDays = true, 1798106400, 30 })
	silent := step(6, "silent", 1, nil)
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{{
		PipelineID: p.ID, PID: 1, Name: "build", State: model.StatusSuccess, Children: []*model.Step{plain, retried, odd, expired, silent},
	}}))
	write := func(s *model.Step, attempt int, lines ...string) {
		of := *s
		of.Attempt = attempt
		entries := make([]*model.LogEntry, len(lines))
		for i, line := range lines {
			entries[i] = &model.LogEntry{StepID: s.ID, Line: i, Data: []byte(line)}
		}
		require.NoError(t, env.store.LogAppend(t.Context(), &of, entries))
	}
	write(plain, 1, "\x1b[31mred\x1b[0m", "10%\r100%")
	write(retried, 1, "first")
	write(retried, 2, "second")
	write(odd, 1, "x")

	for _, tt := range []struct {
		name, query string
		step        int64
		want        int
		body, file  string
	}{
		{"plain text", "", plain.ID, http.StatusOK, "red\n100%\n", "mine-2-build-unit tests.log"},
		{"the current attempt", "", retried.ID, http.StatusOK, "second\n", "mine-2-build-again.log"},
		{"the current attempt by its number", "?attempt=2", retried.ID, http.StatusOK, "second\n", "mine-2-build-again.log"},
		{"a past attempt", "?attempt=1", retried.ID, http.StatusOK, "first\n", "mine-2-build-again-attempt-1.log"},
		{"an attempt that was not", "?attempt=3", retried.ID, http.StatusNotFound, "no attempt 3", ""},
		{"no attempt", "?attempt=0", retried.ID, http.StatusBadRequest, "attempt: want a number above 0", ""},
		{"a name no file may have", "", odd.ID, http.StatusOK, "x\n", "mine-2-build-a-b----x.log"},
		{"nothing written", "", silent.ID, http.StatusOK, "", "mine-2-build-silent.log"},
		{"a log not kept any more", "", expired.ID, http.StatusNotFound, "after 30 days", ""},
		{"no step", "", 999, http.StatusNotFound, "not_found", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := env.do(http.MethodGet, fmt.Sprintf("/api/v2/steps/%d/log/download%s", tt.step, tt.query), auth)
			require.Equal(t, tt.want, w.Code, w.Body.String())
			if tt.want != http.StatusOK {
				assert.Contains(t, w.Body.String(), tt.body)
				assert.Empty(t, w.Header().Get("Content-Disposition"))
				assert.Contains(t, w.Header().Get("Content-Type"), "application/json")
				return
			}
			assert.Equal(t, tt.body, w.Body.String())
			assert.Equal(t, "text/plain; charset=utf-8", w.Header().Get("Content-Type"))
			assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
			kind, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
			require.NoError(t, err)
			assert.Equal(t, "attachment", kind)
			assert.Equal(t, tt.file, params["filename"])
			assert.NotContains(t, w.Header().Get("Content-Disposition"), "\n")
		})
	}
}

// TestCanceledV2: a pipeline tells who canceled it, and with which token.
func TestCanceledV2(t *testing.T) {
	env := newBotRouterEnv(t)
	server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), env.store, queue_mocks.NewMockQueue(t), memory.New())
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) {
		c.Set("store", env.store)
		c.Set(pipeline.WorkflowEndKey, pipeline.WorkflowEnd{Store: env.store, Publisher: server.Config.Services.Scheduler})
	})
	secret := env.token(t, allScopes, env.mine.ID)
	for name, tt := range map[string]struct {
		auth http.Header
		want view.CanceledView
	}{
		"by a user":          {personalAuth(t, env.owner), view.CanceledView{By: "user", User: "owner"}},
		"with a bot's token": {http.Header{bottoken.Header: {secret}}, view.CanceledView{By: "user", User: "owner", Token: "bot"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := &model.Pipeline{RepoID: env.mine.ID, Status: model.StatusBlocked}
			require.NoError(t, env.store.CreatePipeline(p))
			path := fmt.Sprintf("/api/v2/pipelines/%d", p.ID)
			assert.Nil(t, tell[view.PipelineSummary](t, env, path, tt.auth).Canceled)
			w := env.do(http.MethodPost, path+"/cancel", tt.auth)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, &tt.want, tell[view.PipelineSummary](t, env, path, tt.auth).Canceled)
			// API v1, which guests may read, names no token
			v1 := env.do(http.MethodGet, fmt.Sprintf("/api/repos/%d/pipelines/%d", env.mine.ID, p.Number), personalAuth(t, env.owner))
			require.Equal(t, http.StatusOK, v1.Code)
			assert.Contains(t, v1.Body.String(), `"canceled_by_user":"owner"`)
			assert.NotContains(t, v1.Body.String(), "by_token")
		})
	}
}
