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
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

// mcpCall posts a JSON-RPC message to an MCP route with a bot token.
func (env *botRouterEnv) mcpCall(t *testing.T, path, secret, body string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	h := http.Header{bottoken.Header: {secret}, "Content-Type": {"application/json"}, "Accept": {"application/json"}}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	maps.Copy(req.Header, h)
	w := httptest.NewRecorder()
	env.engine.ServeHTTP(w, req)
	return w
}

// mcpTool calls a tool and gives its text, and whether it is an error.
func (env *botRouterEnv) mcpTool(t *testing.T, path, secret, tool, args string, header ...string) (string, bool) {
	t.Helper()
	w := env.mcpCall(t, path, secret, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`, header...)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var a struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &a), w.Body.String())
	if a.Error != nil {
		return a.Error.Message, true
	}
	require.Len(t, a.Result.Content, 1)
	return a.Result.Content[0].Text, a.Result.IsError
}

func (env *botRouterEnv) mcpTools(t *testing.T, path, secret string) string {
	t.Helper()
	w := env.mcpCall(t, path, secret, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	return w.Body.String()
}

// The tools answer only of the repos a token may use.
func TestMCPRestrictedToken(t *testing.T) {
	env := newBotRouterEnv(t)
	secret := env.token(t, allScopes, env.mine.ID)
	mine, other := env.pipelines[env.mine.ID], env.pipelines[env.other.ID]

	text, isError := env.mcpTool(t, "/api/v2/mcp", secret, "ci_status", fmt.Sprintf(`{"pipeline":%d}`, mine.ID))
	assert.False(t, isError, text)
	assert.True(t, strings.HasPrefix(text, fmt.Sprintf("pipeline %d #1 failure", mine.ID)), text)

	for tool, args := range map[string]string{
		"ci_status":    fmt.Sprintf(`{"pipeline":%d}`, other.ID),
		"ci_config":    fmt.Sprintf(`{"pipeline":%d}`, other.ID),
		"ci_pipelines": `{"repo":"owner/other"}`,
		"ci_crons":     `{"repo":"owner/other"}`,
		"ci_settings":  `{"repo":"owner/other"}`,
		"ci_wait":      fmt.Sprintf(`{"pipeline":%d,"timeout_s":1}`, other.ID),
		"ci_explain":   fmt.Sprintf(`{"step":%d}`, env.steps[env.other.ID].ID),
		"ci_log":       fmt.Sprintf(`{"step":%d}`, env.steps[env.other.ID].ID),
		"ci_restart":   fmt.Sprintf(`{"pipeline":%d}`, other.ID),
	} {
		text, isError := env.mcpTool(t, "/api/v2/mcp", secret, tool, args)
		assert.True(t, isError, tool)
		assert.True(t, strings.HasPrefix(text, "not_found"), "%s: %s", tool, text)
	}
}

// A token without the restart scope, and the read-only server, offer no
// ci_restart, and refuse it as a tool there is not.
func TestMCPRestartScope(t *testing.T) {
	env := newBotRouterEnv(t)
	readOnly := env.token(t, []model.BotScope{model.BotScopeRead})
	all := env.token(t, allScopes)
	other := env.pipelines[env.other.ID]

	assert.Contains(t, env.mcpTools(t, "/api/v2/mcp", all), `"ci_restart"`)
	assert.NotContains(t, env.mcpTools(t, "/api/v2/mcp", readOnly), `"ci_restart"`)
	assert.NotContains(t, env.mcpTools(t, "/api/v2/mcp/readonly", all), `"ci_restart"`)
	for path, secret := range map[string]string{"/api/v2/mcp": readOnly, "/api/v2/mcp/readonly": all} {
		text, isError := env.mcpTool(t, path, secret, "ci_restart", fmt.Sprintf(`{"pipeline":%d}`, other.ID))
		assert.True(t, isError)
		assert.Equal(t, "unknown tool ci_restart: see tools/list", text, path)
	}

	// a token without the read scope has no MCP at all
	none := env.token(t, []model.BotScope{model.BotScopeAnnotate})
	w := env.mcpCall(t, "/api/v2/mcp", none, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), `"scope":"read"`)
}

// The audit has a line for each tool called, with what it was about, and
// none for how to call them.
func TestMCPAudit(t *testing.T) {
	env := newBotRouterEnv(t)
	secret := env.token(t, allScopes)
	tokens, err := env.store.BotTokenList(env.owner.ID, 0, 10)
	require.NoError(t, err)
	tokenID := tokens[0].ID
	step := env.steps[env.mine.ID]

	env.mcpCall(t, "/api/v2/mcp", secret, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	env.mcpCall(t, "/api/v2/mcp", secret, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	env.mcpTools(t, "/api/v2/mcp", secret)
	queries := datastore.CountQueries(t, env.store)
	_, isError := env.mcpTool(t, "/api/v2/mcp", secret, "ci_explain", fmt.Sprintf(`{"step":%d}`, step.ID))
	assert.False(t, isError)
	// the audit takes the step and its pipeline as the check of the
	// permission read them: each is read once
	var stepReads, pipelineReads int
	for _, sql := range queries.Take() {
		switch {
		case strings.Contains(sql, "FROM `steps` WHERE `id`=?"):
			stepReads++
		case strings.Contains(sql, "FROM `pipelines` WHERE `id`=?"):
			pipelineReads++
		}
	}
	assert.Equal(t, 1, stepReads, "the step is read once")
	assert.Equal(t, 1, pipelineReads, "its pipeline is read once")

	calls, err := env.store.BotTokenCallList(tokenID, model.BotTokenCallCursor{}, 10)
	require.NoError(t, err)
	require.Len(t, calls, 1, "only the tool call")
	assert.Equal(t, "/api/v2/mcp", calls[0].Route)
	assert.Equal(t, "ci_explain", calls[0].Reason)
	assert.Equal(t, step.PipelineID, calls[0].PipelineID)
	assert.Equal(t, env.mine.ID, calls[0].RepoID)

	// a call that fails, or of a tool not offered, is audited too, about
	// nothing
	other := env.steps[env.other.ID]
	restricted := env.token(t, []model.BotScope{model.BotScopeRead}, env.mine.ID)
	env.mcpTool(t, "/api/v2/mcp", restricted, "ci_explain", fmt.Sprintf(`{"step":%d}`, other.ID))
	env.mcpTool(t, "/api/v2/mcp", restricted, "ci_restart", fmt.Sprintf(`{"pipeline":%d}`, other.PipelineID))
	tokens, err = env.store.BotTokenList(env.owner.ID, 0, 10)
	require.NoError(t, err)
	var restrictedID int64
	for _, tok := range tokens {
		if tok.ID != tokenID {
			restrictedID = tok.ID
		}
	}
	calls, err = env.store.BotTokenCallList(restrictedID, model.BotTokenCallCursor{}, 10)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	for _, call := range calls {
		assert.Zero(t, call.PipelineID, call.Reason)
		assert.Zero(t, call.RepoID, call.Reason)
	}
	assert.ElementsMatch(t, []string{"ci_explain", "ci_restart"}, []string{calls[0].Reason, calls[1].Reason})
}

// A tool that tells of a pipeline, the one asked for or the newest, is
// audited about it without the audit reading it again.
func TestMCPAuditPipelineTools(t *testing.T) {
	env := newBotRouterEnv(t)
	secret := env.token(t, allScopes)
	tokens, err := env.store.BotTokenList(env.owner.ID, 0, 10)
	require.NoError(t, err)
	pipeline := env.pipelines[env.mine.ID]
	env.mcpCall(t, "/api/v2/mcp", secret, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	// the reads of the pipeline by id the tool makes itself: the audit adds
	// none (without the pipeline resolved it would add one)
	for args, own := range map[string]int{fmt.Sprintf(`{"pipeline":%d}`, pipeline.ID): 2, `{"repo":"owner/mine"}`: 1} {
		queries := datastore.CountQueries(t, env.store)
		text, isError := env.mcpTool(t, "/api/v2/mcp", secret, "ci_status", args)
		require.False(t, isError, text)
		reads := 0
		for _, sql := range queries.Take() {
			if strings.Contains(sql, "FROM `pipelines` WHERE `id`=?") {
				reads++
			}
		}
		assert.Equal(t, own, reads, "%s: the audit does not read the pipeline again", args)
	}
	calls, err := env.store.BotTokenCallList(tokens[0].ID, model.BotTokenCallCursor{}, 10)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	for _, call := range calls {
		assert.Equal(t, "ci_status", call.Reason)
		assert.Equal(t, pipeline.ID, call.PipelineID)
		assert.Equal(t, env.mine.ID, call.RepoID)
	}
}

// The checkout the bridge tells is what the tools take when not told.
func TestMCPDefaults(t *testing.T) {
	env := newBotRouterEnv(t)
	secret := env.token(t, allScopes)
	// the first repo of the checkout that the token may read: an upstream
	// the server does not know, then the fork
	text, isError := env.mcpTool(t, "/api/v2/mcp", secret, "ci_status", `{}`, "X-Stratim-Repo", "nobody/upstream, owner/mine")
	assert.False(t, isError, text)
	assert.True(t, strings.HasPrefix(text, fmt.Sprintf("pipeline %d #1", env.pipelines[env.mine.ID].ID)), text)
	assert.Contains(t, text, "\nowner/mine · steps")

	restricted := env.token(t, allScopes, env.other.ID)
	text, isError = env.mcpTool(t, "/api/v2/mcp", restricted, "ci_status", `{}`, "X-Stratim-Repo", "owner/mine")
	assert.True(t, isError)
	assert.Equal(t, "invalid_request: repo: the checkout's repos (owner/mine) are not on this server, or not yours to read; give owner/name", text)

	// a name that is not one is passed over
	text, isError = env.mcpTool(t, "/api/v2/mcp", secret, "ci_status", `{}`, "X-Stratim-Repo", "not a repo,owner/mine")
	assert.False(t, isError, text)
	// a commit that is not a sha is none: the newest of the repo
	text, isError = env.mcpTool(t, "/api/v2/mcp", secret, "ci_status", `{}`, "X-Stratim-Repo", "owner/mine", "X-Stratim-Commit", "HEAD")
	assert.False(t, isError, text)

	text, isError = env.mcpTool(t, "/api/v2/mcp", secret, "ci_status", `{}`, "X-Stratim-Repo", "not a repo")
	assert.True(t, isError)
	assert.True(t, strings.HasPrefix(text, "invalid_request: repo: give owner/name"), text)
}

func TestMCPNeedsAUser(t *testing.T) {
	env := newBotRouterEnv(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v2/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	w := httptest.NewRecorder()
	env.engine.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"unauthorized"`)

	req = httptest.NewRequest(http.MethodGet, "/api/v2/mcp", nil)
	w = httptest.NewRecorder()
	env.engine.ServeHTTP(w, req)
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

// A restart's reason is as long as over API v2 at most.
func TestMCPRestartReason(t *testing.T) {
	env := newBotRouterEnv(t)
	secret := env.token(t, allScopes)
	text, isError := env.mcpTool(t, "/api/v2/mcp", secret, "ci_restart",
		fmt.Sprintf(`{"pipeline":%d,"reason":"%s"}`, env.pipelines[env.mine.ID].ID, strings.Repeat("x", 201)))
	assert.True(t, isError)
	assert.Equal(t, "invalid_request: reason: want at most 200 bytes", text)
}

// A pipeline that nobody approved is not restarted with a bot token, and the answer
// tells why it was held.
func TestMCPRestartOfUnapproved(t *testing.T) {
	env := newBotRouterEnv(t)
	secret := env.token(t, allScopes, env.mine.ID)
	held := &model.Pipeline{
		RepoID: env.mine.ID, Number: 5, Status: model.StatusDeclined, Reviewer: "anna",
		Approval: &model.PipelineApproval{RequiredFor: model.RequireApprovalForks, Level: model.SettingsRepo},
	}
	require.NoError(t, env.store.CreatePipeline(held))
	for _, failedOnly := range []bool{false, true} {
		text, isError := env.mcpTool(t, "/api/v2/mcp", secret, "ci_restart", fmt.Sprintf(`{"pipeline":%d,"failed_only":%t}`, held.ID, failedOnly))
		assert.True(t, isError, text)
		assert.Contains(t, text, "a bot token cannot restart a pipeline that nobody approved. It comes from a fork")
	}
}
