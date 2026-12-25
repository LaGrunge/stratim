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
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/registry"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
)

// newHeldEnv is a router that stores secrets and registries, and an admin of all.
func newHeldEnv(t *testing.T) (*botRouterEnv, http.Header) {
	t.Helper()
	env := newBotRouterEnv(t)
	f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil).Maybe()
	manager.EXPECT().ForgeFromRepo(mock.Anything).Return(f, nil).Maybe()
	manager.EXPECT().ForgeByID(mock.Anything).Return(f, nil).Maybe()
	manager.EXPECT().SecretService().Return(secret.NewDB(env.store)).Maybe()
	manager.EXPECT().RegistryService().Return(registry.NewDB(env.store)).Maybe()
	server.Config.Services.Manager = manager
	return env, personalAuth(t, env.person(t, "root", true, &model.Perm{Synced: time.Now().Unix(), Pull: true, Push: true, Admin: true}))
}

// TestNamesOfHeld: what is made at any level is reached by its name, and what could not
// be reached is not made.
func TestNamesOfHeld(t *testing.T) {
	env, admin := newHeldEnv(t)
	org := &model.Org{Name: "names", ForgeID: 1}
	require.NoError(t, env.store.OrgCreate(org))

	send := func(method, path, body string) int {
		w := env.doBody(method, path, body, admin)
		return w.Code
	}
	for _, level := range []string{"", fmt.Sprintf("/orgs/%d", org.ID), fmt.Sprintf("/repos/%d", env.mine.ID)} {
		for kind, body := range map[string]string{
			"secrets":    `{"name":%q,"value":"x","events":["push"]}`,
			"registries": `{"address":%q,"username":"u","password":"x"}`,
		} {
			list := "/api" + level + "/" + kind
			t.Run(list, func(t *testing.T) {
				for _, name := range []string{".", ".."} {
					assert.Equal(t, http.StatusBadRequest, send(http.MethodPost, list, fmt.Sprintf(body, name)), name)
				}
				names := []string{"...", "a.b", "a/b", "a/", "../a", "a%2Fb", "a?b", "a#b"}
				if kind == "registries" { // a login is of a host
					names = []string{"a.b", "ghcr.io:443", "10.0.1.32:5000", "[::1]:5000", "localhost:5000"}
					require.Equal(t, http.StatusOK, send(http.MethodPost, list, fmt.Sprintf(body, "is.there")))
					for _, no := range []string{
						"...", "ghcr.io/a", "ghcr.io?a", "ghcr.io#a", `ghcr.io\a`, "ghcr.io a", " ghcr.io", "ghcr.io\t", "ghcr.io\n",
						"ghcr.io\x00", "ghcr.io\u00a0", "ghcr.io:", "ghcr.io:a", "[::1", "https://ghcr.io",
					} {
						address, err := json.Marshal(no)
						require.NoError(t, err)
						assert.Equal(t, http.StatusBadRequest,
							send(http.MethodPost, list, fmt.Sprintf(`{"address":%s,"username":"u","password":"x"}`, address)), "%q", no)
						assert.Equal(t, http.StatusBadRequest,
							send(http.MethodPatch, list+"/is.there", fmt.Sprintf(`{"address":%s,"password":"x"}`, address)), "%q", no)
					}
					assert.Equal(t, http.StatusNoContent, send(http.MethodDelete, list+"/is.there", ""))
				}
				for _, name := range names {
					require.Equal(t, http.StatusOK, send(http.MethodPost, list, fmt.Sprintf(body, name)), name)
					one := list + "/" + url.PathEscape(name)
					if kind == "secrets" {
						assert.Equal(t, http.StatusOK, send(http.MethodPatch, one, `{"note":"n"}`), name)
					} else { // the only ones that can be renamed
						assert.Equal(t, http.StatusBadRequest, send(http.MethodPatch, one, `{"address":"..","password":"x"}`))
					}
					assert.Equal(t, http.StatusNoContent, send(http.MethodDelete, one, ""), name)
				}
				if kind == "registries" { // a host is the same in upper and lower case
					for _, as := range []string{"GHCR.io", "ghcr.io"} {
						w := env.doBody(http.MethodPost, list, fmt.Sprintf(body, "GHCR.io"), admin)
						require.Equal(t, http.StatusOK, w.Code)
						made := new(model.Registry)
						require.NoError(t, json.Unmarshal(w.Body.Bytes(), made))
						assert.Equal(t, "ghcr.io", made.Address)
						assert.NotZero(t, made.ID, "it is told as it is stored")
						one := list + "/" + as
						assert.Equal(t, http.StatusOK, send(http.MethodGet, one, ""), as)
						assert.Equal(t, http.StatusOK, send(http.MethodPatch, one, `{"username":"v"}`), as)
						assert.Equal(t, http.StatusNoContent, send(http.MethodDelete, one, ""), as)
					}
					require.Equal(t, http.StatusOK, send(http.MethodPost, list, fmt.Sprintf(body, "GHCR.io")))
					assert.Equal(t, http.StatusOK, send(http.MethodPatch, list+"/ghcr.io", `{"address":"Quay.IO","password":"x"}`))
					assert.Equal(t, http.StatusNoContent, send(http.MethodDelete, list+"/quay.io", ""))
				}
			})
		}
	}
}
