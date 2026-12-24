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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
)

// Crons are set over MCP by people; a bot token of any scope reads them, and is
// told why it sets none.
func TestMCPCrons(t *testing.T) {
	env := newBotRouterEnv(t)
	forge := forge_mocks.NewMockForge(t)
	forge.EXPECT().BranchHead(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, forge_types.ErrTokenRefused).Maybe()
	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(forge, nil).Maybe()
	manager.EXPECT().ForgeFromRepo(mock.Anything).Return(forge, nil).Maybe()
	server.Config.Services.Manager = manager
	person := func(tool, args string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v2/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`,
		))
		req.Header = personalAuth(t, env.owner)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		env.engine.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		return w.Body.String()
	}
	crons := func() []*model.Cron {
		t.Helper()
		list, err := env.store.CronList(env.mine, &model.ListOptionsWithAll{All: true})
		require.NoError(t, err)
		return list
	}

	dry := person("ci_cron_set", `{"repo":"owner/mine","cron":"nightly","schedule":"@daily","dry_run":true}`)
	assert.Contains(t, dry, "it would make cron nightly")
	assert.Empty(t, crons(), "nothing is made")

	made := person("ci_cron_set", `{"repo":"owner/mine","cron":"nightly","schedule":"@daily","workflow":"test.yaml","variables":{"TIER":"a-value"}}`)
	assert.Contains(t, made, "made: nightly")
	assert.Contains(t, made, "problem, it can be saved: repo")
	require.Len(t, crons(), 1)
	assert.Equal(t, "test", crons()[0].Workflow)
	assert.Equal(t, env.owner.ID, crons()[0].CreatorID)

	bot := env.token(t, []model.BotScope{model.BotScopeRead})
	text, isError := env.mcpTool(t, "/api/v2/mcp", bot, "ci_crons", `{"repo":"owner/mine","cron":"nightly"}`)
	assert.False(t, isError, text)
	assert.Contains(t, text, "sets TIER")
	assert.NotContains(t, text, "a-value")
	assert.NotContains(t, env.mcpTools(t, "/api/v2/mcp", bot), `"ci_cron_set"`)
	text, isError = env.mcpTool(t, "/api/v2/mcp", bot, "ci_cron_set", `{"repo":"owner/mine","cron":"nightly","enabled":false}`)
	assert.True(t, isError)
	assert.Contains(t, text, "missing scope: settings")
	assert.True(t, crons()[0].Enabled)
	bot = env.token(t, []model.BotScope{model.BotScopeRead, model.BotScopeSettings})
	assert.Contains(t, env.mcpTools(t, "/api/v2/mcp", bot), `"ci_cron_set"`)
	assert.NotContains(t, env.mcpTools(t, "/api/v2/mcp/readonly", bot), `"ci_cron_set"`)
	text, isError = env.mcpTool(t, "/api/v2/mcp", bot, "ci_cron_set", `{"repo":"owner/mine","cron":"nightly","schedule":"@weekly"}`)
	assert.False(t, isError, text)
	assert.Equal(t, "@weekly", crons()[0].Schedule)
	text, isError = env.mcpTool(t, "/api/v2/mcp", bot, "ci_cron_set", `{"repo":"owner/mine","cron":"nightly","workflow":"other","dry_run":true}`)
	assert.True(t, isError, "tried, it is refused as it would be made: %s", text)
	assert.Contains(t, text, "missing scope: restart")
	assert.NotContains(t, text, "a-value")

	assert.Contains(t, person("ci_cron_set", `{"repo":"owner/mine","cron":"nightly","enabled":false}`), "changed: nightly")
	assert.False(t, crons()[0].Enabled)
	assert.Contains(t, person("ci_cron_set", `{"repo":"owner/mine","cron":"nightly","delete":true}`), "deleted: nightly")
	assert.Empty(t, crons())
}
