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
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// tokenOwners are the rights an owner of a token may have on a repo.
var tokenOwners = []struct {
	name string
	perm model.Perm
}{
	{"reads", model.Perm{Pull: true}},
	{"pushes", model.Perm{Pull: true, Push: true}},
	{"administers", model.Perm{Pull: true, Push: true, Admin: true}},
}

// TestBotTokenChanges goes over every setting, every scope and every right of the owner:
// a bot token changes with the scope settings those the registry opens to it, and only if
// its owner administers the repo; crons if its owner may push. That the owner
// administers the server changes nothing.
func TestBotTokenChanges(t *testing.T) {
	env := newHistoryEnv(t)
	schema := model.NewSettingsSchema(new(model.ServerSettings), true)
	var open []string
	for _, spec := range schema.Settings {
		if spec.Token {
			open = append(open, spec.Key)
		}
	}
	// one more is opened here on purpose
	assert.Equal(t, []string{
		"review_before_merge", "trackers", "timeout_minutes", "accept.pull_requests", "accept.deployments",
		"cancel_previous.events", "cancel_previous.default_branch",
	}, open)

	crons := fmt.Sprintf("/api/v2/repos/%d/crons", env.mine.ID)
	refused := func(method, path, body string, auth http.Header, says, who string) {
		t.Helper()
		w := env.doBody(method, path, body, auth)
		assert.Equal(t, http.StatusForbidden, w.Code, "%s: %s %s %s", who, method, path, w.Body)
		assert.Contains(t, w.Body.String(), says, "%s: %s %s %s", who, method, path, body)
	}
	synced := time.Now().Unix()
	for _, serverAdmin := range []bool{false, true} {
		env.owner.Admin = serverAdmin
		require.NoError(t, env.store.UpdateUser(env.owner))
		for _, owner := range tokenOwners {
			synced++ // each is newer than the one before
			perm := owner.perm
			perm.UserID, perm.RepoID, perm.Synced = env.owner.ID, env.mine.ID, synced
			require.NoError(t, env.store.PermUpsert(&perm))
			for _, scopes := range [][]model.BotScope{
				{model.BotScopeAnnotate},
				{model.BotScopeRead},
				{model.BotScopeRead, model.BotScopeRestart},
				{model.BotScopeSettings},
				{model.BotScopeRead, model.BotScopeSettings},
				allScopes,
			} {
				who := fmt.Sprintf("%v of one who %s, admin of the server %t", scopes, owner.name, serverAdmin)
				auth := http.Header{bottoken.Header: {env.token(t, scopes, env.mine.ID)}}
				missing := ""
				for _, needed := range []model.BotScope{model.BotScopeRead, model.BotScopeSettings} {
					if !slices.Contains(scopes, needed) {
						missing = "missing scope: " + string(needed)
					}
				}
				for _, spec := range schema.Settings {
					body := fmt.Sprintf(`{"settings":{%q:null},"dry_run":true}`, spec.Key)
					switch {
					case missing != "":
						refused(http.MethodPatch, env.repo, body, auth, missing, who)
					case !perm.Admin:
						refused(http.MethodPatch, env.repo, body, auth, "the owner of the bot token is none", who)
					case !spec.Token:
						refused(http.MethodPatch, env.repo, body, auth, spec.Key+": no bot token changes it: ask an admin of the ", who)
						// nor together with one it may
						refused(http.MethodPatch, env.repo, fmt.Sprintf(`{"settings":{"timeout_minutes":7,%q:null}}`, spec.Key), auth, spec.Key, who)
					default:
						assert.Equal(t, http.StatusOK, env.doBody(http.MethodPatch, env.repo, body, auth).Code, "%s: %s", who, spec.Key)
					}
				}

				if slices.Contains(scopes, model.BotScopeRead) {
					is := told(t, env.do(http.MethodGet, env.repo, auth))
					assert.Equal(t, missing == "" && perm.Admin, is.CanChange, who)
					for key, setting := range is.Settings {
						assert.Equal(t, is.CanChange && slices.Contains(open, key), setting.CanChange, "%s is told of %s", who, key)
					}
				}

				cron := `{"name":"nightly","schedule":"@daily","variables":{"TIER":"a-value"}}`
				switch {
				case missing != "":
					refused(http.MethodPost, crons, cron, auth, missing, who)
				case !perm.Push:
					refused(http.MethodPost, crons, cron, auth, "the owner of the bot token does not have", who)
				default:
					var made struct{ ID int64 }
					answer := env.call(http.MethodPost, crons, cron, auth)
					require.NoError(t, json.Unmarshal([]byte(answer), &made))
					values := slices.Contains(scopes, model.BotScopeRestart)
					assert.Equal(t, values, strings.Contains(answer, "a-value"), "values are told to who may start something with them: %s", who)
					one := fmt.Sprintf("%s/%d", crons, made.ID)
					assert.Equal(t, values, strings.Contains(env.call(http.MethodPatch, one, `{"enabled":false}`, auth), "a-value"), who)
					env.call(http.MethodDelete, one, "", auth)
				}

				// what no scope is for: its own reach first of all
				for _, call := range [][2]string{
					{http.MethodPatch, env.org},
					{http.MethodPatch, env.repoV1},
					{http.MethodPost, env.repoV1 + "/secrets"},
					{http.MethodPost, env.repoV1 + "/registries"},
					{http.MethodPost, "/api/v2/bot-tokens"},
					{http.MethodPost, "/api/v2/bot-tokens/1/renew"},
					{http.MethodGet, "/api/v2/bot-tokens"},
					{http.MethodPost, "/api/user/token"},
				} {
					refused(call[0], call[1], `{"settings":{"timeout_minutes":7}}`, auth, "bot tokens are not accepted here", who)
				}
			}
		}
	}
	settings := told(t, env.do(http.MethodGet, env.repo, env.root)).Settings
	assert.Nil(t, settings["timeout_minutes"].Own, "nothing of what was refused or tried")
}

// TestBotTokenSettingsSaved: a change by a token is as one over the page: with its
// version, tried first, and in the journal with the name of the token.
func TestBotTokenSettingsSaved(t *testing.T) {
	env := newHistoryEnv(t)
	server.Config.Pipeline.Settings.MaxTimeoutMinutes = 120
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix() + 1}))
	secret := env.token(t, []model.BotScope{model.BotScopeRead, model.BotScopeSettings}, env.mine.ID)
	auth := http.Header{bottoken.Header: {secret}}
	set := func(args string) (string, bool) {
		return env.mcpTool(t, "/api/v2/mcp", secret, "ci_settings_set", args)
	}

	before := told(t, env.do(http.MethodGet, env.repo, auth))
	assert.True(t, before.CanChange)
	require.NotEmpty(t, before.Version)
	change := `{"repo":"owner/mine","settings":{"timeout_minutes":90},"version":"` + before.Version + `"`
	text, isError := set(change + `,"dry_run":true}`)
	assert.False(t, isError, text)
	assert.Contains(t, text, "nothing is changed")
	assert.Contains(t, text, "with version "+before.Version)
	assert.Empty(t, env.history(env.repo+"/history", auth).Items)

	text, isError = set(change + "}")
	assert.False(t, isError, text)
	assert.Contains(t, text, "timeout_minutes: 60 -> 90 · set by the repo, was the default · holds from the next pipeline")
	text, isError = set(change + "}")
	assert.True(t, isError)
	assert.Contains(t, text, "timeout_minutes: 90 · set by the repo · owner with the bot token bot")
	assert.NotContains(t, text, "visibility")

	items := env.history(env.repo+"/history", env.root).Items
	require.Len(t, items, 2, "and that the repo is of the organization")
	assert.Equal(t, []string{"owner", "bot"}, []string{items[0].By, items[0].Token})
	text, _ = env.mcpTool(t, "/api/v2/mcp/readonly", secret, "ci_settings", `{"repo":"owner/mine","show":"history"}`)
	assert.Contains(t, text, "owner with the bot token bot")

	// a value that takes an admin of the server, though the owner is one
	env.owner.Admin = true
	require.NoError(t, env.store.UpdateUser(env.owner))
	text, isError = set(`{"repo":"owner/mine","settings":{"timeout_minutes":600}}`)
	assert.True(t, isError)
	assert.Contains(t, text, "only an admin of the server may")
	text, isError = set(`{"repo":"owner/other","settings":{"timeout_minutes":7}}`)
	assert.True(t, isError)
	assert.Contains(t, text, "not_found")
	calls, err := env.store.BotTokenCallList(tokenID(t, env, secret), model.BotTokenCallCursor{}, 100)
	require.NoError(t, err)
	reasons := make(map[string]int64)
	for _, call := range calls {
		reasons[call.Reason] = max(reasons[call.Reason], call.RepoID)
	}
	assert.Equal(t, env.mine.ID, reasons["ci_settings_set"], "the calls of the token tell of it")
}

// TestBotTokenHiddenValues: of the values of a cron it is not told a bot token finds out
// nothing by changing the cron, nor of the settings it is not told by their version.
func TestBotTokenHiddenValues(t *testing.T) {
	env := newHistoryEnv(t)
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix() + 1}))
	header := func(scopes ...model.BotScope) http.Header {
		return http.Header{bottoken.Header: {env.token(t, scopes, env.mine.ID)}}
	}
	auth, starts := header(model.BotScopeRead, model.BotScopeSettings), header(allScopes...)
	crons := fmt.Sprintf("/api/v2/repos/%d/crons", env.mine.ID)
	var made struct{ ID int64 }
	require.NoError(t, json.Unmarshal([]byte(env.call(http.MethodPost, crons, `{"name":"nightly","schedule":"@daily","variables":{"PIN":"1234","TIER":"b"}}`, env.root)), &made))
	one := fmt.Sprintf("%s/%d", crons, made.ID)

	// what decides what runs with them, and what would tell how long they are, or that one
	// was guessed
	for _, change := range []string{
		`{"workflow":"print"}`, `{"branch":"other"}`, `{"name":"weekly"}`, `{"workflow":"print","variables":{"PIN":"1"}}`,
		`{"variables":{"PIN":"1234"}}`, `{"variables":{"PIN":null}}`, `{"variables":{"X":"y"}}`,
		fmt.Sprintf(`{"variables":{"X":%q}}`, strings.Repeat("x", 70000)),
	} {
		w := env.doBody(http.MethodPatch, one, change, auth)
		assert.Equal(t, http.StatusForbidden, w.Code, change)
		assert.Contains(t, w.Body.String(), "missing scope: restart", change)
	}
	env.call(http.MethodPatch, one, `{"variables":{"PIN":"1234","TIER":"c"}}`, auth)
	assert.Equal(t, `owner of repo owner/mine: crons/nightly changed {"variables":["PIN","TIER"]} -> {"variables":["PIN","TIER"]}`,
		lines(t, env.history(env.repo+"/history?key=crons", auth))[0], "the same value too")
	env.call(http.MethodPatch, one, `{"workflow":"print","variables":{"PIN":"1","TIER":null}}`, auth)
	env.call(http.MethodPatch, one, `{"workflow":"other"}`, starts)
	env.call(http.MethodPatch, one, `{"variables":{"PIN":"2"}}`, starts)
	env.call(http.MethodPatch, one, `{"schedule":"@weekly","name":"nightly","enabled":false}`, auth)

	// what the settings are that it is not told: their version counts the changes alone
	versions := make(map[string]bool)
	for _, visibility := range []string{"private", "internal", "private"} {
		env.call(http.MethodPatch, env.repo, `{"settings":{"visibility":"`+visibility+`"}}`, env.root)
		versions[told(t, env.do(http.MethodGet, env.repo, auth)).Version] = true
	}
	assert.Len(t, versions, 3)
}

func tokenID(t *testing.T, env *historyEnv, secret string) int64 {
	t.Helper()
	token, err := env.store.BotTokenFindByHash(model.HashBotToken(secret))
	require.NoError(t, err)
	return token.ID
}
