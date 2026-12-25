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
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/registry"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestHeldToldByRight: who may push is told the secrets and the registries that hold,
// nobody less, and nobody a value.
func TestHeldToldByRight(t *testing.T) {
	env := newBotRouterEnv(t)
	env.mine.OrgID, env.mine.Branch = 7, "main"
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	file := filepath.Join(t.TempDir(), "docker.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"auths":{"file.io":{"username":"private-user","password":"private-value"}}}`), 0o600))
	f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil).Maybe()
	manager.EXPECT().ForgeFromRepo(mock.Anything).Return(f, nil).Maybe()
	// the service outside is not asked: it has no client
	manager.EXPECT().SecretServiceOf(mock.Anything).Return(secret.NewCombined(secret.NewDB(env.store), nil)).Maybe()
	manager.EXPECT().RegistryServiceOf(mock.Anything).Return(registry.NewCombined(registry.NewDB(env.store), registry.NewFilesystem(file))).Maybe()
	server.Config.Services.Manager = manager

	by := model.ChangedBy{}
	for _, s := range []*model.Secret{
		{RepoID: env.mine.ID, Name: "token", Value: "private-value", Note: "own note"},
		{OrgID: 7, Name: "token", Value: "private-value", Note: "private-note"},
		{OrgID: 7, Name: "of_org", Value: "private-value", Note: "private-note"},
		{OrgID: 8, Name: "foreign", Value: "private-value"},
		{RepoID: env.other.ID, Name: "foreign", Value: "private-value"},
	} {
		require.NoError(t, env.store.SecretCreate(s, by))
	}
	require.NoError(t, env.store.RegistryCreate(&model.Registry{RepoID: env.mine.ID, Address: "own.io", Username: "robot", Password: "private-value"}, by))
	require.NoError(t, env.store.RegistryCreate(&model.Registry{OrgID: 7, Address: "org.io", Username: "private-user", Password: "private-value"}, by))
	require.NoError(t, env.store.SecretAsksPut(env.mine, &model.SecretAsks{Branch: "main", PipelineID: 1, Pipeline: 1, Created: 60, Asks: []model.SecretAsk{{Secret: "token", Workflow: "mtr", Steps: []string{"run"}}}}))

	now := time.Now().Unix()
	secrets, registries := fmt.Sprintf("/api/v2/repos/%d/secrets", env.mine.ID), fmt.Sprintf("/api/v2/repos/%d/registries", env.mine.ID)
	reader := env.person(t, "reader", false, &model.Perm{Synced: now, Pull: true})
	writer := env.person(t, "writer", false, &model.Perm{Synced: now, Pull: true, Push: true})
	stranger := env.person(t, "stranger", false, &model.Perm{Synced: now})
	for _, path := range []string{secrets, registries} {
		assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, personalAuth(t, reader)).Code)
		assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, path, personalAuth(t, stranger)).Code)
		assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, nil).Code)
	}

	bot := env.token(t, []model.BotScope{model.BotScopeRead}, env.mine.ID)
	for name, auth := range map[string]http.Header{"writer": personalAuth(t, writer), "token": {bottoken.Header: {bot}}} {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{secrets, registries} {
				w := env.do(http.MethodGet, path, auth)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.NotContains(t, w.Body.String(), "private")
				assert.NotContains(t, w.Body.String(), "foreign")
			}
			person := name == "writer"
			list := tell[view.SecretList](t, env, secrets, auth)
			assert.True(t, list.External)
			assert.Equal(t, person, list.CanChange)
			require.Len(t, list.Items, 2)
			assert.Equal(t, model.SettingsOrg, list.Items[0].Source)
			assert.Equal(t, "no", list.Items[0].Asked)
			token := list.Items[1]
			assert.Equal(t, []model.SettingsLevel{model.SettingsOrg}, token.Overrides)
			assert.Equal(t, []view.SecretAskedBy{{Workflow: "mtr", Steps: []string{"run"}, Branch: "main", Pipeline: 1, PipelineAt: "1970-01-01T00:01:00Z"}}, token.AskedBy)
			assert.Equal(t, person, token.Note != "")
			assert.Equal(t, person, !token.NoteHidden)
			assert.True(t, list.Items[0].NoteHidden)

			held := tell[view.RegistryList](t, env, registries, auth)
			assert.False(t, held.External)
			require.Len(t, held.Items, 3)
			assert.Equal(t, view.RegistryView{Address: "file.io", Source: model.SettingsServerFile, UsernameHidden: true}, held.Items[0])
			assert.Equal(t, view.RegistryView{Address: "org.io", Source: model.SettingsOrg, UsernameHidden: true}, held.Items[1])
			assert.Equal(t, person, held.Items[2].Username == "robot")
			assert.Equal(t, person, !held.Items[2].UsernameHidden)
		})
	}

	text, isError := env.mcpTool(t, "/api/v2/mcp", bot, "ci_settings", `{"repo":"owner/mine","show": "secrets"}`)
	assert.False(t, isError, text)
	assert.Contains(t, text, "token · of the repo, over that of the org · asked for by mtr")
	assert.NotContains(t, text, "private")
	for _, section := range []string{"secrets", "registries"} {
		text, isError = env.mcpTool(t, "/api/v2/mcp", bot, "ci_settings", `{"repo":"owner/other","show": "`+section+`"}`)
		assert.True(t, isError)
		assert.Contains(t, text, "not_found")
	}
}
