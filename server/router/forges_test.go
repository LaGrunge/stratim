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
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestForges: an admin of the server is told the forges as they are set and what is of
// them, never a secret, and nobody else is; one is made, changed and deleted.
func TestForges(t *testing.T) {
	env := newBotRouterEnv(t)
	server.Config.Server.OAuthHost = "https://ci.example.com/root"
	manager := manager_mocks.NewMockManager(t)
	var changed []int64
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(forge_mocks.NewMockForge(t), nil).Maybe()
	manager.EXPECT().ForgeChanged(mock.Anything).Run(func(id int64) { changed = append(changed, id) }).Return()
	server.Config.Services.Manager = manager
	require.NoError(t, env.store.ForgeCreate(&model.Forge{
		Type: model.ForgeTypeGithub, URL: "https://github.com", OAuthClientID: "id-1", OAuthClientSecret: "private-value",
		AdditionalOptions: map[string]any{"merge-ref": true},
	}))
	env.mine.ForgeID = model.ForgeOfEnv
	require.NoError(t, env.store.UpdateRepo(env.mine))

	const all, v1 = "/api/v2/forges", "/api/forges"
	admin := personalAuth(t, env.person(t, "root", true, nil))
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, all, nil).Code)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, all, personalAuth(t, env.owner)).Code)
	assert.NotEqual(t, http.StatusOK, env.do(http.MethodGet, all, http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}).Code)

	send := func(method, path, body string, code int) {
		t.Helper()
		w := env.doBody(method, path, body, admin)
		require.Equal(t, code, w.Code, w.Body)
		assert.NotContains(t, w.Body.String(), "private-value")
	}
	send(http.MethodPost, v1, `{"type":"bitbucket-dc","url":"https://git.example.com","client":"id-2","oauth_client_secret":"private-value",
		"additional_options":{"git-username":"robot","git-password":"private-value","oauth-enable-project-admin-scope":false}}`, http.StatusOK)
	second := fmt.Sprintf("%s/%d", v1, 2)
	send(http.MethodGet, second, "", http.StatusOK)
	send(http.MethodGet, v1, "", http.StatusOK)

	told := env.do(http.MethodGet, all, admin)
	assert.NotContains(t, told.Body.String(), "private-value")
	assert.Contains(t, told.Header().Get("Cache-Control"), "no-store")
	list := tell[view.ForgeList](t, env, all, admin)
	assert.Equal(t, "https://ci.example.com/root/authorize", list.RedirectURL)
	assert.Equal(t, []view.ForgeRow{
		{
			ID: 1, Type: "github", URL: "https://github.com", ClientID: "id-1", HasSecret: true, Orgs: []string{},
			Options: map[string]any{"merge-ref": true}, FromEnv: true, Repos: 1,
		},
		{
			ID: 2, Type: "bitbucket-dc", URL: "https://git.example.com", ClientID: "id-2", HasSecret: true, Orgs: []string{},
			Options: map[string]any{"git-username": "robot", "oauth-enable-project-admin-scope": false}, HasGitPassword: true,
		},
	}, list.Items)

	// what is stored and not given stays
	send(http.MethodPatch, second, `{"type":"bitbucket-dc","url":"https://git.example.com","client":"id-3","orgs":["acme"],"additional_options":{"git-username":"other"}}`, http.StatusOK)
	stored, err := env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, "private-value", stored.OAuthClientSecret)
	assert.Equal(t, map[string]any{"git-username": "other", "git-password": "private-value"}, stored.AdditionalOptions)
	assert.Equal(t, []string{"acme"}, stored.Orgs)
	send(http.MethodPatch, second, `{"type":"bitbucket-dc","url":"https://git.example.com","additional_options":{"git-password":"next"}}`, http.StatusOK)
	stored, err = env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, "next", stored.AdditionalOptions["git-password"])
	// another kind has secrets of its own
	send(http.MethodPatch, second, `{"type":"gitea","url":"https://git.example.com"}`, http.StatusUnprocessableEntity)
	kept, err := env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, stored, kept)
	send(http.MethodPatch, second, `{"type":"gitea","url":"https://git.example.com","oauth_client_secret":"private-value-2"}`, http.StatusOK)
	stored, err = env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, "private-value-2", stored.OAuthClientSecret)
	assert.Empty(t, stored.AdditionalOptions)

	send(http.MethodDelete, second, "", http.StatusNoContent)
	send(http.MethodDelete, v1+"/1", "", http.StatusConflict)
	assert.Len(t, tell[view.ForgeList](t, env, all, admin).Items, 1)
	assert.Equal(t, []int64{2, 2, 2, 2}, changed)
}
