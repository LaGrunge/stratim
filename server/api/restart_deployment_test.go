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
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// restartWays are the requests that restart a pipeline: of API v1 and v2, and of the
// tools of agents.
var restartWays = []struct {
	name string
	of   func(env *runEnv, p *model.Pipeline) (path string, body any)
	made int // what a restart answers with
}{
	{"v1", func(_ *runEnv, p *model.Pipeline) (string, any) { return fmt.Sprintf("/v1/%d", p.ID), nil }, http.StatusOK},
	{"v1 failed", func(_ *runEnv, p *model.Pipeline) (string, any) {
		return fmt.Sprintf("/v1/%d/restart-failed", p.ID), nil
	}, http.StatusOK},
	{"v2", func(_ *runEnv, p *model.Pipeline) (string, any) {
		return fmt.Sprintf("/v2/%d", p.ID), RestartRequest{}
	}, http.StatusCreated},
	{"v2 failed_only", func(_ *runEnv, p *model.Pipeline) (string, any) {
		return fmt.Sprintf("/v2/%d", p.ID), RestartRequest{FailedOnly: true}
	}, http.StatusCreated},
	{"MCP", func(_ *runEnv, p *model.Pipeline) (string, any) {
		return fmt.Sprintf("/mcp/%d", p.ID), mcp.RestartHow{}
	}, http.StatusCreated},
	{"MCP failed_only", func(_ *runEnv, p *model.Pipeline) (string, any) {
		return fmt.Sprintf("/mcp/%d", p.ID), mcp.RestartHow{FailedOnly: true}
	}, http.StatusCreated},
}

// restartsOver is a server of restartWays alone. API v1 is closed to bot tokens before its
// handlers: here they answer one themselves.
func (env *runEnv) restartsOver(t *testing.T) http.Handler {
	t.Helper()
	e := gin.New()
	e.Use(func(c *gin.Context) { c.Set("store", env.store) }, session.SetUser(nil), session.MustUser())
	v1 := func(c *gin.Context) {
		p, err := env.store.GetPipeline(pathID(t, c))
		require.NoError(t, err)
		c.Set("repo", env.mine)
		c.Set("pipeline", p)
	}
	e.POST("/v1/:pipeline_id", v1, PostPipeline(env.keys))
	e.POST("/v1/:pipeline_id/restart-failed", v1, PostPipelineRestartFailed(env.keys))
	e.POST("/v2/:pipeline_id", RestartPipelineV2(env.views, env.keys))
	e.POST("/mcp/:pipeline_id", func(c *gin.Context) {
		var how mcp.RestartHow
		require.NoError(t, json.NewDecoder(c.Request.Body).Decode(&how))
		agent := &mcpBackend{c: c, deps: MCPDeps{Views: env.views, Keys: env.keys}, access: v2Access(c)}
		p, _, err := agent.Restart(c, pathID(t, c), how, time.Minute)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.JSON(http.StatusCreated, p)
	})
	return e
}

func pathID(t *testing.T, c *gin.Context) (id int64) {
	t.Helper()
	_, err := fmt.Sscan(c.Param("pipeline_id"), &id)
	require.NoError(t, err)
	return id
}

func (env *runEnv) allowDeployments(t *testing.T, is bool) {
	t.Helper()
	storetest.SetSettings(t, env.store, env.mine, model.AcceptDeployments.Patch(is))
}

// failedDeployment is a deployment to production that failed.
func (env *runEnv) failedDeployment(t *testing.T) *model.Pipeline {
	t.Helper()
	of := env.deployable(t)
	status, body := env.call(t, http.MethodPost, env.path("pipelines"), userAuth(t, env.user), RunRequest{
		Deploy: &DeployRequest{Pipeline: of.Number, To: "production", Task: "migrate"},
	})
	require.Equal(t, http.StatusCreated, status, string(body))
	var made view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &made))
	assert.Equal(t, &view.DeploymentView{To: "production", Task: "migrate"}, made.Deploy)
	p, err := env.store.GetPipeline(made.ID)
	require.NoError(t, err)
	workflows, err := env.store.WorkflowGetTree(p)
	require.NoError(t, err)
	workflows[0].State = model.StatusFailure
	require.NoError(t, env.store.WorkflowUpdate(workflows[0]))
	p.Status = model.StatusFailure
	require.NoError(t, env.store.UpdatePipeline(p))
	return p
}

// A restart of a deployment asks what a deployment asks, over each way, whoever asks
// with a key that made one before.
func TestRestartOfDeployment(t *testing.T) {
	for _, way := range restartWays {
		t.Run(way.name, func(t *testing.T) {
			env := newRunEnv(t)
			routes := env.restartsOver(t)
			bot := botAuth(env.createBot(t, BotTokenRequest{Name: "b", Scopes: []model.BotScope{model.BotScopeRead, model.BotScopeRestart}}).Token)
			person := userAuth(t, env.user)
			deployment, plain := env.failedDeployment(t), env.pipelineThatFailed(t)
			count := func() int64 {
				n, err := env.store.GetPipelineCount()
				require.NoError(t, err)
				return n
			}
			for _, tt := range []struct {
				name   string
				who    http.Header
				of     *model.Pipeline
				key    string
				change func()
				status int
				want   string
				made   int64
			}{
				{"a person", person, deployment, "k", nil, way.made, `"deploy`, 1},
				{
					"a bot token", bot, deployment, "", nil, http.StatusForbidden,
					fmt.Sprintf("a bot token cannot restart a deployment: #%d deploys to production. Somebody who may push to the repo has to restart it.", deployment.Number), 0,
				},
				{"a bot token, no deployment", bot, plain, "", nil, way.made, "", 1},
				{
					"deployments are off", person, deployment, "", func() { env.allowDeployments(t, false) }, http.StatusConflict,
					fmt.Sprintf("#%d is a deployment to production, and the repo does not allow deployments. Who administers the repo can allow them in its settings.", deployment.Number), 0,
				},
				{"the key of before", person, deployment, "k", nil, http.StatusConflict, "does not allow deployments", 0},
				{"a bot token, off", bot, deployment, "", nil, http.StatusForbidden, "a bot token cannot restart a deployment", 0},
				{"no deployment, off", person, env.pipelineThatFailed(t), "", nil, way.made, "", 1},
				{"of a fork", person, deployment, "", func() {
					env.allowDeployments(t, true)
					deployment.FromFork = true
					require.NoError(t, env.store.UpdatePipeline(deployment))
				}, http.StatusConflict, "a pipeline of a fork cannot be deployed", 0},
			} {
				t.Run(tt.name, func(t *testing.T) {
					if tt.change != nil {
						tt.change()
					}
					before := count()
					path, body := way.of(env, tt.of)
					raw, err := json.Marshal(body)
					require.NoError(t, err)
					req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader(raw))
					maps.Copy(req.Header, tt.who)
					req.Header.Set("Content-Type", "application/json")
					if tt.key != "" {
						req.Header.Set(IdempotencyKeyHeader, tt.key)
					}
					w := httptest.NewRecorder()
					routes.ServeHTTP(w, req)
					assert.Equal(t, tt.status, w.Code, w.Body.String())
					assert.Contains(t, w.Body.String(), tt.want)
					assert.Equal(t, before+tt.made, count())
				})
			}
		})
	}
}

// The summary tells who may restart a deployment, and what it deploys to; the plan of
// its restart has no key for who may not.
func TestRestartOfDeploymentIsTold(t *testing.T) {
	env := newRunEnv(t)
	deployment, plain := env.failedDeployment(t), env.pipelineThatFailed(t)
	bot := botAuth(env.createBot(t, BotTokenRequest{Name: "b", Scopes: []model.BotScope{model.BotScopeRead, model.BotScopeRestart}}).Token)
	person := userAuth(t, env.user)
	for _, tt := range []struct {
		name   string
		who    http.Header
		of     *model.Pipeline
		change func()
		may    bool
		next   string
	}{
		{"a person", person, deployment, nil, true, view.RestartPlanNext},
		{"a bot token", bot, deployment, nil, false, "a bot token cannot restart a deployment"},
		{"a bot token, no deployment", bot, plain, nil, true, view.RestartPlanNext},
		{"deployments are off", person, deployment, func() { env.allowDeployments(t, false) }, false, "does not allow deployments"},
		{"no deployment, off", person, plain, nil, true, view.RestartPlanNext},
		{"of a fork", person, deployment, func() {
			env.allowDeployments(t, true)
			deployment.FromFork = true
			require.NoError(t, env.store.UpdatePipeline(deployment))
		}, false, "a pipeline of a fork cannot be deployed"},
		{"who may only read", person, deployment, func() { env.perm(t, env.mine, true) }, false, view.RestartPlanOfReader},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.change != nil {
				tt.change()
			}
			path := fmt.Sprintf("/api/v2/pipelines/%d", tt.of.ID)
			status, body := env.call(t, http.MethodGet, path, tt.who, nil)
			require.Equal(t, http.StatusOK, status, string(body))
			var p view.PipelineSummary
			require.NoError(t, json.Unmarshal(body, &p))
			assert.Equal(t, tt.may, p.MayRestart)
			if tt.of == deployment {
				assert.Equal(t, &view.DeploymentView{To: "production", Task: "migrate"}, p.Deploy)
			} else {
				assert.NotContains(t, string(body), `"deploy"`)
			}

			status, body = env.call(t, http.MethodGet, path+"/restart-plan", tt.who, nil)
			require.Equal(t, http.StatusOK, status, string(body))
			var plan view.RestartPlan
			require.NoError(t, json.Unmarshal(body, &plan))
			assert.Equal(t, tt.may, plan.Key != "")
			assert.Contains(t, plan.Next, tt.next)
		})
	}
}
