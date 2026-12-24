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

package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/cache"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// staleEnv is the server with one stored permission too old to act by, to do
// everything on mine, and a forge that answers with err, or that it still holds.
func staleEnv(t *testing.T, err error) (*botRouterEnv, http.Header) {
	t.Helper()
	env := newBotRouterEnv(t)
	owner := env.owner.ID
	require.NoError(t, env.store.PermPrune(owner, nil, 1<<40))
	require.NoError(t, env.store.UpdateUserCols(&model.User{ID: owner}, "perms_synced"))
	require.NoError(t, env.store.PermUpsert(&model.Perm{
		UserID: owner, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Add(-3 * perm.SyncInterval).Unix(),
	}))
	env.forge(t).EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, "owner", "mine").
		RunAndReturn(func(context.Context, *model.User, model.ForgeRemoteID, string, string) (*model.Repo, error) {
			return &model.Repo{Perm: &model.Perm{Pull: true, Push: true, Admin: true}}, err
		}).Maybe()
	agent := &model.Agent{Name: "builder-7", OrgID: model.IDNotSet, Token: "t"}
	require.NoError(t, env.store.AgentCreate(agent))
	pipeline := &model.Pipeline{RepoID: env.mine.ID, Number: 2, Status: model.StatusSuccess}
	require.NoError(t, env.store.CreatePipeline(pipeline))
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{{PipelineID: pipeline.ID, PID: 1, Name: "build", State: model.StatusSuccess, AgentID: agent.ID}}))
	env.pipelines[env.mine.ID] = pipeline
	return env, personalAuth(t, env.owner)
}

var (
	errForgeDown   = context.DeadlineExceeded
	errForgeDenies = errors.Join(errors.New("404"), forge_types.ErrRepoNotFound)
)

// TestStalePermActs: a permission too old lets nobody act without the forge, on any
// way there is, and shows nothing that a reader may not see.
func TestStalePermActs(t *testing.T) {
	served := func(method, path, body string) func(*testing.T, *botRouterEnv, http.Header) bool {
		return func(t *testing.T, env *botRouterEnv, auth http.Header) bool {
			path := strings.NewReplacer("{repo}", fmt.Sprint(env.mine.ID), "{pipeline}", fmt.Sprint(env.pipelines[env.mine.ID].ID)).Replace(path)
			switch w := env.doBody(method, path, body, auth); w.Code {
			case http.StatusForbidden, http.StatusNotFound, http.StatusServiceUnavailable:
				return false
			default: // past the guard, however far without a queue
				return true
			}
		}
	}
	bot := func(as func(*testing.T, *botRouterEnv, http.Header) bool) func(*testing.T, *botRouterEnv, http.Header) bool {
		return func(t *testing.T, env *botRouterEnv, _ http.Header) bool {
			return as(t, env, http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}})
		}
	}
	shows := func(path, what string) func(*testing.T, *botRouterEnv, http.Header) bool {
		return func(t *testing.T, env *botRouterEnv, auth http.Header) bool {
			w := env.do(http.MethodGet, fmt.Sprintf(strings.Replace(path, "{repo}", fmt.Sprint(env.mine.ID), 1), env.pipelines[env.mine.ID].ID), auth)
			return strings.Contains(w.Body.String(), what)
		}
	}
	cancel := served(http.MethodPost, "/api/v2/pipelines/{pipeline}/cancel", "{}")
	for name, way := range map[string]struct {
		does func(*testing.T, *botRouterEnv, http.Header) bool
		// later: it does not wait for the forge, which is asked beside the answer
		later bool
	}{
		"v1, what pushers may":          {does: served(http.MethodGet, "/api/repos/{repo}/cron", "")},
		"v1, what admins may":           {does: served(http.MethodPatch, "/api/repos/{repo}", "{}")},
		"v2, the settings":              {does: served(http.MethodPatch, "/api/v2/repos/{repo}/settings", "{}")},
		"v2, a cancel":                  {does: cancel},
		"v2, a cancel with a bot token": {does: bot(cancel)},
		"v2, a restart":                 {does: served(http.MethodPost, "/api/v2/pipelines/{pipeline}/restart", `{"failed_only":true}`)},
		"v2, an approval":               {does: served(http.MethodPost, "/api/v2/pipelines/{pipeline}/approve", "")},
		"v2, a decline":                 {does: served(http.MethodPost, "/api/v2/pipelines/{pipeline}/decline", "")},
		"mcp, a restart with a bot token": {does: func(t *testing.T, env *botRouterEnv, _ http.Header) bool {
			text, _ := env.mcpTool(t, "/api/v2/mcp", env.token(t, allScopes, env.mine.ID), "ci_restart",
				fmt.Sprintf(`{"pipeline":%d,"failed_only":true}`, env.pipelines[env.mine.ID].ID))
			return !strings.Contains(text, "push access") && !strings.Contains(text, "not found")
		}},
		"v1, the settings for admins": {does: shows("/api/repos/lookup/owner/mine?%d", `"require_approval":`)},
		"v2, the settings for admins": {does: shows("/api/v2/repos/{repo}/settings?%d", `"approval.required_for":`), later: true},
		"mcp, the settings for admins": {does: func(t *testing.T, env *botRouterEnv, auth http.Header) bool {
			w := env.doBody(http.MethodPost, "/api/v2/mcp/readonly", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ci_settings","arguments":{"repo":"owner/mine"}}}`, auth)
			require.Equal(t, http.StatusOK, w.Code)
			shown := strings.Contains(w.Body.String(), "approval.required_for")
			assert.Equal(t, !shown, strings.Contains(w.Body.String(), "there may be more") || strings.Contains(w.Body.String(), "not found"), w.Body.String())
			return shown
		}, later: true},
		"the names of agents":                 {does: shows("/api/v2/pipelines/%d", "builder-7"), later: true},
		"the names of agents, to a bot token": {does: bot(shows("/api/v2/pipelines/%d", "builder-7")), later: true},
	} {
		t.Run(name, func(t *testing.T) {
			for forge, err := range map[string]error{"down": errForgeDown, "denies": errForgeDenies} {
				env, auth := staleEnv(t, err)
				assert.False(t, way.does(t, env, auth), "the forge %s", forge)
			}
			env, auth := staleEnv(t, nil)
			if !way.later {
				assert.True(t, way.does(t, env, auth), "the forge tells it holds")
				return
			}
			assert.False(t, way.does(t, env, auth), "before the forge told")
			assert.Eventually(t, func() bool { return way.does(t, env, auth) }, 5*time.Second, 5*time.Millisecond)
		})
	}
}

// TestStalePermTold: what is only told of a permission too old is as the forge told
// it, and that it is stale; the user finds their repos. Once the forge denies it,
// there is none.
func TestStalePermTold(t *testing.T) {
	lists := []string{"/api/user/repos", "/api/user/feed", "/api/user/feed?latest=true", "/api/v2/repos"}
	env, auth := staleEnv(t, errForgeDown)
	settings := fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID)
	for range 2 { // the forge is asked in between, for nothing
		rights := tell[view.RepoList](t, env, "/api/v2/repos?repo=owner/mine", auth).Items[0].Rights
		assert.Equal(t, [3]bool{true, true, true}, [3]bool{rights.Pull, rights.Push, rights.Admin})
		assert.Equal(t, perm.Stale, rights.State)
		is := tell[view.SettingsView](t, env, settings, auth)
		assert.False(t, is.CanChange, "what it shows and allows is not merely told")
		assert.Equal(t, perm.Stale, is.RightsState)
		w := env.doBody(http.MethodPatch, settings, "{}", auth)
		assert.Equal(t, http.StatusServiceUnavailable, w.Code, "they may well be an admin")
		assert.Contains(t, w.Body.String(), `"retry_after_s":`)
		for code, scopes := range map[int][]model.BotScope{
			http.StatusForbidden: {model.BotScopeRead, model.BotScopeRestart}, http.StatusServiceUnavailable: allScopes,
		} {
			bot := http.Header{bottoken.Header: {env.token(t, scopes, env.mine.ID)}}
			assert.Equal(t, code, env.doBody(http.MethodPatch, settings, "{}", bot).Code, "%v", scopes)
		}
		for _, list := range lists {
			assert.Contains(t, env.do(http.MethodGet, list, auth).Body.String(), "owner/mine", list)
		}
		assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, fmt.Sprintf("/api/repos/%d/cron", env.mine.ID), auth).Code)
	}

	org := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(org))
	server.Config.Services.Membership = cache.NewMembershipService()
	env.forge(t).EXPECT().OrgMembership(mock.Anything, mock.Anything, "acme").Return(nil, errForgeDown)
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		w := env.doBody(method, fmt.Sprintf("/api/v2/orgs/%d/settings", org.ID), "{}", auth)
		assert.Equal(t, http.StatusServiceUnavailable, w.Code, method)
		assert.NotContains(t, w.Body.String(), "acme", "whether they are a member is not known")
	}

	env, auth = staleEnv(t, errForgeDenies)
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, fmt.Sprintf("/api/repos/%d", env.mine.ID), auth).Code)
	stored, err := env.store.PermFind(env.owner, env.mine)
	require.NoError(t, err)
	assert.Equal(t, [3]bool{}, [3]bool{stored.Pull, stored.Push, stored.Admin})
	assert.Greater(t, stored.Synced, time.Now().Add(-time.Minute).Unix())
	for _, path := range []string{"/api/v2/repos?repo=owner/mine", settings} {
		assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, path, auth).Code, path)
	}
	for _, list := range lists {
		assert.NotContains(t, env.do(http.MethodGet, list, auth).Body.String(), "owner/mine", list)
	}

	// a user the forge denied, of whom nothing was stored, is asked for again
	require.NoError(t, env.store.PermPrune(env.owner.ID, nil, 1<<40))
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, fmt.Sprintf("/api/repos/%d", env.mine.ID), auth).Code)
	_, err = env.store.PermFind(env.owner, env.mine)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}
