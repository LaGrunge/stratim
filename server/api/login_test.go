// Copyright 2024 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package api_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

func TestHandleAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	user := &model.User{
		ID:            1,
		OrgID:         1,
		ForgeID:       1,
		ForgeRemoteID: "remote-id-1",
		Login:         "test",
		Email:         "test@example.com",
		Admin:         false,
	}
	org := &model.Org{
		ID:            1,
		Name:          user.Login,
		ForgeRemoteID: user.ForgeRemoteID,
	}

	server.Config.Server.SessionExpires = time.Hour

	t.Run("should handle errors from the callback", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		query := url.Values{}
		query.Set("error", "invalid_scope")
		query.Set("error_description", "The requested scope is invalid, unknown, or malformed")
		query.Set("error_uri", "https://developer.atlassian.com/cloud/jira/platform/rest/#api-group-OAuth2-ErrorHandling")

		c.Request = &http.Request{
			Header: make(http.Header),
			Method: http.MethodGet,
			URL: &url.URL{
				Scheme:   "https",
				Path:     "/authorize",
				RawQuery: query.Encode(),
			},
		}

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, fmt.Sprintf("/login?%s", query.Encode()), c.Writer.Header().Get("Location"))
	})

	t.Run("should fail if the state is wrong", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)

		query := url.Values{}
		query.Set("code", "assumed_to_be_valid_code")

		wrongToken := token.New(token.OAuthStateToken)
		wrongToken.Set("forge_id", "1")
		signedWrongToken, _ := wrongToken.Sign("wrong_secret")
		query.Set("state", signedWrongToken)

		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme:   "https",
				RawQuery: query.Encode(),
			},
		}

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/login?error=invalid_state", c.Writer.Header().Get("Location"))
	})

	t.Run("should redirect to forge login page", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)

		forgeRedirectURL := ""
		_forge.On("Login", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
			state, ok := args.Get(1).(*forge_types.OAuthRequest)
			if ok {
				forgeRedirectURL = fmt.Sprintf("https://my-awesome-forge.com/oauth/authorize?client_id=client-id&state=%s", state.State)
			}
		}).Return(nil, func(context.Context, *forge_types.OAuthRequest) string {
			return forgeRedirectURL
		}, nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, forgeRedirectURL, c.Writer.Header().Get("Location"))
	})

	t.Run("should register a new user", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		_store.On("GetUserByRemoteID", user.ForgeID, user.ForgeRemoteID).Return(nil, types.ErrRecordNotExist)
		_store.On("GetUserByLogin", user.ForgeID, user.Login).Return(nil, types.ErrRecordNotExist)
		_store.On("CreateUser", mock.Anything).Return(nil)
		_store.On("OrgOfUser", mock.Anything).Return(org, nil)
		_store.On("UserSignIn", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		_store.On("PermPrune", mock.Anything, []int64(nil), mock.Anything).Return(nil)
		_store.On("RepoList", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
		_forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/", c.Writer.Header().Get("Location"))
		assert.NotEmpty(t, c.Writer.Header().Get("Set-Cookie"))
	})

	t.Run("should login an existing user", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		_store.On("GetUserByRemoteID", user.ForgeID, user.ForgeRemoteID).Return(user, nil)
		_store.On("OrgOfUser", mock.Anything).Return(org, nil)
		_store.On("UserSignIn", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		_store.On("PermPrune", mock.Anything, []int64(nil), mock.Anything).Return(nil)
		_store.On("RepoList", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
		_forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/", c.Writer.Header().Get("Location"))
		assert.NotEmpty(t, c.Writer.Header().Get("Set-Cookie"))
	})

	t.Run("should deny a new user if registration is closed", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = false
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		_store.On("GetUserByRemoteID", user.ForgeID, user.ForgeRemoteID).Return(nil, types.ErrRecordNotExist)
		_store.On("GetUserByLogin", user.ForgeID, user.Login).Return(nil, types.ErrRecordNotExist)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/login?error=registration_closed", c.Writer.Header().Get("Location"))
		// a rejected login must not persist any (broken) user/org row, see #6769
		_store.AssertNotCalled(t, "CreateUser", mock.Anything)
		_store.AssertNotCalled(t, "OrgOfUser", mock.Anything)
	})

	t.Run("should deny a login if the forge cannot be loaded", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs([]string{"org1"})
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		// without the forge we cannot tell which orgs are allowed, so the login must fail
		_store.On("ForgeGet", int64(1)).Return(nil, errors.New("no database"))
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/login?error=internal_error", c.Writer.Header().Get("Location"))
		_forge.AssertNotCalled(t, "Teams", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("should stop requesting teams once a page is not full", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs([]string{"org1"})
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}

		teamsCalls := 0
		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		// a single team is less than a full page, so there is nothing more to fetch
		_forge.On("Teams", mock.Anything, user, mock.Anything).Run(func(mock.Arguments) {
			teamsCalls++
		}).Return([]*model.Team{
			{
				Login: "org2",
			},
		}, nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/login?error=org_access_denied", c.Writer.Header().Get("Location"))
		// without stopping early this would walk through all maxPage pages
		assert.Equal(t, 1, teamsCalls)
	})

	t.Run("should stop requesting teams if the forge does not implement it", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs([]string{"org1"})
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}

		teamsCalls := 0
		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		_forge.On("Teams", mock.Anything, user, mock.Anything).Run(func(mock.Arguments) {
			teamsCalls++
		}).Return(nil, forge_types.ErrNotImplemented)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/login?error=org_access_denied", c.Writer.Header().Get("Location"))
		assert.Equal(t, 1, teamsCalls)
	})

	t.Run("should create an user org if it does not exists", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}
		user.OrgID = 0

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		_store.On("GetUserByRemoteID", user.ForgeID, user.ForgeRemoteID).Return(user, nil)
		_store.On("OrgOfUser", mock.Anything).Return(org, nil)
		_store.On("UserSignIn", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		_store.On("PermPrune", mock.Anything, []int64(nil), mock.Anything).Return(nil)
		_store.On("RepoList", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
		_forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/", c.Writer.Header().Get("Location"))
		assert.NotEmpty(t, c.Writer.Header().Get("Set-Cookie"))
	})

	t.Run("should link an user org if it has the same name as the user", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}
		user.OrgID = 0

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		_store.On("GetUserByRemoteID", user.ForgeID, user.ForgeRemoteID).Return(user, nil)
		_store.On("OrgOfUser", mock.Anything).Return(org, nil)
		_store.On("UserSignIn", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		_store.On("PermPrune", mock.Anything, []int64(nil), mock.Anything).Return(nil)
		_store.On("RepoList", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
		_forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/", c.Writer.Header().Get("Location"))
		assert.NotEmpty(t, c.Writer.Header().Get("Set-Cookie"))
	})

	t.Run("should update an user org if the user name was changed", func(t *testing.T) {
		_manager := manager_mocks.NewMockManager(t)
		_forge := forge_mocks.NewMockForge(t)
		_store := store_mocks.NewMockStore(t)
		server.Config.Services.Manager = _manager
		server.Config.Permissions.Open = true
		server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
		server.Config.Permissions.Admins = permissions.NewAdmins(nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", _store)
		c.Request = &http.Request{
			Header: make(http.Header),
			URL: &url.URL{
				Scheme: "https",
			},
		}
		org.Name = "not-the-user-name"

		_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
		_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
		_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)
		_store.On("GetUserByRemoteID", user.ForgeID, user.ForgeRemoteID).Return(user, nil)
		_store.On("OrgOfUser", mock.Anything).Return(org, nil)
		_store.On("UserSignIn", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		_store.On("PermPrune", mock.Anything, []int64(nil), mock.Anything).Return(nil)
		_store.On("RepoList", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
		_forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)

		api.HandleAuth(c)

		assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
		assert.Equal(t, "/", c.Writer.Header().Get("Location"))
		assert.NotEmpty(t, c.Writer.Header().Get("Set-Cookie"))
	})
}

func TestHandleAuthUpdatesTokenExpiry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now()
	server.Config.Server.SessionExpires = time.Hour

	tests := []struct {
		name         string
		storedExpiry int64
		newExpiry    int64
		refreshToken string
	}{
		{
			name:         "replaces later stored expiry",
			storedExpiry: now.Add(7 * 24 * time.Hour).Unix(),
			newExpiry:    now.Add(8 * time.Hour).Unix(),
			refreshToken: "new-refresh-token",
		},
		{
			name:         "replaces expired token",
			storedExpiry: now.Add(-time.Hour).Unix(),
			newExpiry:    now.Add(8 * time.Hour).Unix(),
			refreshToken: "new-refresh-token",
		},
		{
			name:         "enables expiring tokens",
			storedExpiry: 0,
			newExpiry:    now.Add(8 * time.Hour).Unix(),
			refreshToken: "new-refresh-token",
		},
		{
			name:         "clears expiry for non-expiring tokens",
			storedExpiry: now.Add(time.Hour).Unix(),
			newExpiry:    time.Time{}.Unix(),
			refreshToken: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_manager := manager_mocks.NewMockManager(t)
			_forge := forge_mocks.NewMockForge(t)
			_store := store_mocks.NewMockStore(t)
			server.Config.Services.Manager = _manager
			server.Config.Permissions.Open = true
			server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
			server.Config.Permissions.Admins = permissions.NewAdmins(nil)

			stored := &model.User{
				ID: 1, OrgID: 1, ForgeID: 1, ForgeRemoteID: "remote-id-1",
				Login: "test", Email: "test@example.com",
				AccessToken: "old-access-token", RefreshToken: "old-refresh-token", Expiry: tt.storedExpiry,
			}
			// The forge result and database record must be separate objects: a
			// successful login returns a new credential set for an existing user.
			fromForge := *stored
			fromForge.AccessToken = "new-access-token"
			fromForge.RefreshToken = tt.refreshToken
			fromForge.Expiry = tt.newExpiry

			_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
			_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1}, nil)
			_forge.On("Login", mock.Anything, mock.Anything).Return(&fromForge, "", nil)
			_store.On("GetUserByRemoteID", stored.ForgeID, stored.ForgeRemoteID).Return(stored, nil)
			_store.On("OrgOfUser", mock.Anything).Return(&model.Org{ID: stored.OrgID, Name: stored.Login, ForgeRemoteID: stored.ForgeRemoteID}, nil)
			_store.On("UserSignIn", mock.Anything, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
				updated, ok := args.Get(0).(*model.User)
				assert.True(t, ok)
				assert.Equal(t, fromForge.AccessToken, updated.AccessToken)
				assert.Equal(t, fromForge.RefreshToken, updated.RefreshToken)
				assert.Equal(t, fromForge.Expiry, updated.Expiry, "persist the expiry belonging to the new tokens")
			}).Return(nil).Once()
			_store.On("PermPrune", stored.ID, []int64(nil), mock.Anything).Return(nil)
			_store.On("RepoList", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
			_forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("store", _store)
			c.Request = &http.Request{Header: make(http.Header), URL: &url.URL{Scheme: "https"}}

			api.HandleAuth(c)

			assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
			assert.Equal(t, "/", w.Header().Get("Location"))
			assert.NotEmpty(t, w.Header().Get("Set-Cookie"))
		})
	}
}

// TestHandleAuthAllowedOrgs walks through the combinations of WOODPECKER_ORGS
// and the orgs of the forge a user logs in with. The global list applies to
// every forge, the orgs of a forge are allowed in addition to it. Org names are
// only matched against the memberships reported by that very forge, a name
// allowed for one forge never grants access on another one (#6852).
func TestHandleAuthAllowedOrgs(t *testing.T) {
	gin.SetMode(gin.TestMode)

	user := &model.User{
		ID:            1,
		OrgID:         1,
		ForgeID:       1,
		ForgeRemoteID: "remote-id-1",
		Login:         "test",
		Email:         "test@example.com",
	}
	org := &model.Org{
		ID:            1,
		Name:          user.Login,
		ForgeRemoteID: user.ForgeRemoteID,
	}

	server.Config.Server.SessionExpires = time.Hour

	tests := []struct {
		name       string
		globalOrgs []string
		forgeOrgs  []string
		teams      []string
		allow      bool
	}{
		{
			name:  "nothing configured lets everybody in",
			teams: []string{"github-org"},
			allow: true,
		},
		{
			name:       "global org matching a membership of this forge",
			globalOrgs: []string{"github-org"},
			teams:      []string{"github-org"},
			allow:      true,
		},
		{
			name:       "global org matching a membership on another forge only",
			globalOrgs: []string{"github-org"},
			teams:      []string{"gitlab-org"},
			allow:      false,
		},
		{
			name:      "forge org matching a membership of this forge",
			forgeOrgs: []string{"github-org"},
			teams:     []string{"github-org"},
			allow:     true,
		},
		{
			name:  "orgs of another forge do not gate this one",
			teams: []string{"gitlab-org"},
			allow: true,
		},
		{
			name:      "forge org naming a group of another forge",
			forgeOrgs: []string{"gitlab-org"},
			teams:     []string{"github-org"},
			allow:     false,
		},
		{
			name:       "global org while the forge lists other orgs",
			globalOrgs: []string{"github-org"},
			forgeOrgs:  []string{"dummy-org"},
			teams:      []string{"github-org"},
			allow:      true,
		},
		{
			name:       "forge org while the global list holds other orgs",
			globalOrgs: []string{"dummy-org"},
			forgeOrgs:  []string{"gitlab-org"},
			teams:      []string{"gitlab-org"},
			allow:      true,
		},
		{
			name:       "member of neither the global nor the forge orgs",
			globalOrgs: []string{"dummy"},
			forgeOrgs:  []string{"dummy-org"},
			teams:      []string{"github-org"},
			allow:      false,
		},
		{
			name:       "orgs are matched case-insensitively",
			globalOrgs: []string{"GITHUB-ORG"},
			forgeOrgs:  []string{"GITLAB-ORG"},
			teams:      []string{"gitlab-org"},
			allow:      true,
		},
		{
			name:      "membership in a parent group is not membership in a subgroup",
			forgeOrgs: []string{"gitlab-org/some-subgroup"},
			teams:     []string{"gitlab-org"},
			allow:     false,
		},
		{
			name:       "no membership matches although both lists are set",
			globalOrgs: []string{"github-org"},
			forgeOrgs:  []string{"github-org"},
			teams:      []string{"gitlab-org"},
			allow:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_manager := manager_mocks.NewMockManager(t)
			_forge := forge_mocks.NewMockForge(t)
			_store := store_mocks.NewMockStore(t)
			server.Config.Services.Manager = _manager
			server.Config.Permissions.Open = true
			server.Config.Permissions.Orgs = permissions.NewOrgs(tt.globalOrgs)
			server.Config.Permissions.Admins = permissions.NewAdmins(nil)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("store", _store)
			c.Request = &http.Request{
				Header: make(http.Header),
				URL: &url.URL{
					Scheme: "https",
				},
			}

			_manager.On("ForgeAsSet", int64(1)).Return(_forge, &model.Forge{ID: 1}, nil)
			_store.On("ForgeGet", int64(1)).Return(&model.Forge{ID: 1, Orgs: tt.forgeOrgs}, nil)
			_forge.On("Login", mock.Anything, mock.Anything).Return(user, "", nil)

			// memberships are only requested if there is a list to check against
			if len(tt.globalOrgs)+len(tt.forgeOrgs) > 0 {
				teams := make([]*model.Team, 0, len(tt.teams))
				for _, team := range tt.teams {
					teams = append(teams, &model.Team{Login: team})
				}
				_forge.On("Teams", mock.Anything, user, mock.Anything).Return(teams, nil)
			}

			if tt.allow {
				_store.On("GetUserByRemoteID", user.ForgeID, user.ForgeRemoteID).Return(user, nil)
				_store.On("OrgOfUser", mock.Anything).Return(org, nil)
				_store.On("UserSignIn", mock.Anything, mock.Anything, mock.Anything).Return(nil)
				_store.On("PermPrune", mock.Anything, []int64(nil), mock.Anything).Return(nil)
				_store.On("RepoList", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
				_forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
			}

			api.HandleAuth(c)

			assert.Equal(t, http.StatusSeeOther, c.Writer.Status())
			if tt.allow {
				assert.Equal(t, "/", c.Writer.Header().Get("Location"))
			} else {
				assert.Equal(t, "/login?error=org_access_denied", c.Writer.Header().Get("Location"))
			}
		})
	}
}

// TestSignInTakesTheOwnOrg: who signs in has the organization with their ID on the forge,
// or that with their name once it is told to be theirs; else they are refused, and
// nothing is changed.
func TestSignInTakesTheOwnOrg(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server.Config.Server.SessionExpires = time.Hour
	const refused = "is of another user or organization here"
	secret := func(t *testing.T, s store.Store, org *model.Org) {
		require.NoError(t, s.SecretCreate(&model.Secret{OrgID: org.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}, model.ChangedBy{}))
	}
	for name, test := range map[string]struct {
		org     *model.Org  // that there is, with a secret
		empty   bool        // it has none
		taken   string      // the name of one more, which has the ID 7
		takenID string      // or that, "-" for none
		user    *model.User // that there is, of org if that is told
		linked  bool
		owner   string // that the forge tells of a repo of org
		ownerID string
		refused bool
		orgName string // of the organization there was, then
		orgID   string
		own     bool // the user has it
	}{
		"nobody has the name":                {},
		"it is theirs by the ID":             {org: &model.Org{Name: "was", ForgeRemoteID: "9"}, orgName: "ann", orgID: "9", own: true},
		"it has another ID":                  {org: &model.Org{Name: "ann", ForgeRemoteID: "5"}, refused: true, orgName: "ann", orgID: "5"},
		"it has another ID, though empty":    {org: &model.Org{Name: "ann", ForgeRemoteID: "5"}, empty: true, refused: true, orgName: "ann", orgID: "5"},
		"it is empty":                        {org: &model.Org{Name: "ann"}, empty: true, orgName: "ann", orgID: "9", own: true},
		"it is not known whose it is":        {org: &model.Org{Name: "ann"}, refused: true, orgName: "ann"},
		"a repo of it is theirs":             {org: &model.Org{Name: "ann"}, owner: "ann", ownerID: "9", orgName: "ann", orgID: "9", own: true},
		"a repo of it is theirs by the name": {org: &model.Org{Name: "ann"}, owner: "ann", orgName: "ann", orgID: "9", own: true},
		"a repo of it is of another ID":      {org: &model.Org{Name: "ann"}, owner: "ann", ownerID: "5", refused: true, orgName: "ann"},
		"a user made by an admin":            {org: &model.Org{Name: "ann"}, empty: true, linked: true, user: &model.User{Login: "ann", ForgeRemoteID: "0"}, orgName: "ann", orgID: "9", own: true},
		"another user has the name":          {user: &model.User{Login: "ann", ForgeRemoteID: "5"}, refused: true},
		"renamed":                            {org: &model.Org{Name: "was", ForgeRemoteID: "9"}, linked: true, user: &model.User{Login: "was", ForgeRemoteID: "9"}, orgName: "ann", orgID: "9", own: true},
		"renamed to a name of another":       {org: &model.Org{Name: "was", ForgeRemoteID: "9"}, taken: "ann", linked: true, user: &model.User{Login: "was", ForgeRemoteID: "9"}, refused: true, orgName: "was", orgID: "9"},
		"and in another case":                {org: &model.Org{Name: "was", ForgeRemoteID: "9"}, taken: "Ann", linked: true, user: &model.User{Login: "was", ForgeRemoteID: "9"}, refused: true, orgName: "was", orgID: "9"},
		"the user has none yet":              {org: &model.Org{Name: "ann"}, owner: "ann", ownerID: "9", user: &model.User{Login: "ann", ForgeRemoteID: "0"}, orgName: "ann", orgID: "9", own: true},
		"the ID of theirs is learned":        {org: &model.Org{Name: "ann"}, linked: true, owner: "ann", ownerID: "9", user: &model.User{Login: "ann", ForgeRemoteID: "9"}, orgName: "ann", orgID: "9", own: true},
		"theirs with nothing on the forge":   {org: &model.Org{Name: "was"}, linked: true, user: &model.User{Login: "was", ForgeRemoteID: "9"}, orgName: "ann", orgID: "9", own: true},
		"the name is of another user":        {org: &model.Org{Name: "ann"}, linked: true, user: &model.User{Login: "ann", ForgeRemoteID: "5"}, refused: true, orgName: "ann"},
		"made by an admin in another case":   {org: &model.Org{Name: "ANN"}, linked: true, empty: true, user: &model.User{Login: "ANN", ForgeRemoteID: "0"}, orgName: "ann", orgID: "9", own: true},
		"their two, by the ID":               {org: &model.Org{Name: "was"}, taken: "ann", takenID: "9", linked: true, user: &model.User{Login: "was", ForgeRemoteID: "9"}, orgName: "was"},
		"their two, by a repo":               {org: &model.Org{Name: "was", ForgeRemoteID: "9"}, taken: "ann", takenID: "-", owner: "ann", ownerID: "9", linked: true, user: &model.User{Login: "was", ForgeRemoteID: "9"}, orgName: "was", orgID: "9", own: true},
		"theirs is of another ID":            {org: &model.Org{Name: "was", ForgeRemoteID: "5"}, linked: true, user: &model.User{Login: "was", ForgeRemoteID: "9"}, orgName: "was", orgID: "5"},
	} {
		t.Run(name, func(t *testing.T) {
			s := datastore.NewTestStoreOfEnv(t)
			forgeRow := &model.Forge{Type: model.ForgeTypeGithub}
			require.NoError(t, s.ForgeCreate(forgeRow))
			require.EqualValues(t, 1, forgeRow.ID)
			if test.org != nil {
				test.org.ForgeID = 1
				require.NoError(t, s.OrgCreate(test.org))
				if !test.empty {
					secret(t, s, test.org)
				}
				if test.owner != "" && test.taken == "" {
					require.NoError(t, s.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: "20", Owner: test.org.Name, Name: "r", FullName: test.org.Name + "/r", OrgID: test.org.ID}))
				}
			}
			if test.taken != "" {
				taken := &model.Org{ForgeID: 1, Name: test.taken, ForgeRemoteID: model.ForgeRemoteID(cmp.Or(test.takenID, "7"))}
				if test.takenID == "-" {
					taken.ForgeRemoteID = ""
				}
				require.NoError(t, s.OrgCreate(taken))
				if test.takenID == "-" {
					require.NoError(t, s.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: "20", Owner: test.taken, Name: "r", FullName: test.taken + "/r", OrgID: taken.ID}))
				}
			}
			if test.user != nil {
				test.user.ForgeID, test.user.Hash = 1, "hash"
				_, engineErr := s.OrgFindByName(test.user.Login, 1)
				if test.linked && engineErr == nil {
					// by the ID, or as it was when nothing was of it
					id := test.user.ForgeRemoteID
					test.user.ForgeRemoteID = "0"
					require.NoError(t, s.CreateUser(test.user))
					test.user.ForgeRemoteID, test.user.OrgID = id, test.org.ID
					require.NoError(t, s.UpdateUserCols(test.user, "forge_remote_id", "org_id"))
				} else {
					require.NoError(t, s.CreateUser(test.user))
				}
			}

			f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
			manager.EXPECT().ForgeAsSet(int64(1)).Return(f, &model.Forge{ID: 1, Type: model.ForgeTypeGithub}, nil)
			server.Config.Services.Manager = manager
			server.Config.Permissions.Open = true
			server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
			server.Config.Permissions.Admins = permissions.NewAdmins(nil)
			f.EXPECT().Login(mock.Anything, mock.Anything).Return(&model.User{Login: "ann", ForgeRemoteID: "9", AccessToken: "new"}, "", nil)
			f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			f.EXPECT().Repo(mock.Anything, mock.MatchedBy(func(u *model.User) bool { return u.AccessToken == "new" }), model.ForgeRemoteID("20"), mock.Anything, mock.Anything).
				Return(&model.Repo{ForgeRemoteID: "20", Owner: test.owner, Name: "r", FullName: test.owner + "/r", OwnerRemoteID: model.ForgeRemoteID(test.ownerID)}, nil).Maybe()

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("store", s)
			c.Request = httptest.NewRequest(http.MethodGet, "/authorize", nil)
			api.HandleAuth(c)

			to, err := url.Parse(w.Header().Get("Location"))
			require.NoError(t, err)
			user, err := s.GetUserByRemoteID(1, "9")
			if test.taken != "" {
				taken, err := s.OrgFindByName("ann", 1)
				require.NoError(t, err)
				assert.Equal(t, test.taken, taken.Name)
			}
			if test.refused {
				assert.Equal(t, "name_taken", to.Query().Get("error"))
				assert.Contains(t, to.Query().Get("error_description"), refused)
				assert.Empty(t, w.Header().Get("Set-Cookie"))
				if test.user == nil {
					require.ErrorIs(t, err, types.ErrRecordNotExist)
				} else {
					is, err := s.GetUser(test.user.ID)
					require.NoError(t, err)
					assert.Equal(t, test.user, is, "nothing is changed")
				}
			} else {
				require.NoError(t, err)
				assert.Equal(t, "/", to.String())
				org, err := s.OrgGet(user.OrgID)
				require.NoError(t, err)
				if test.takenID != "-" {
					assert.Equal(t, "ann", org.Name)
				}
				assert.Equal(t, "ann", user.Login)
				if test.user != nil {
					assert.Equal(t, test.user.ID, user.ID, "none is made")
				}
				assert.Equal(t, test.own, test.org != nil && org.ID == test.org.ID)
			}
			if test.org != nil {
				org, err := s.OrgGet(test.org.ID)
				require.NoError(t, err)
				assert.Equal(t, test.orgName, org.Name)
				assert.Equal(t, model.ForgeRemoteID(test.orgID), org.ForgeRemoteID)
			}
		})
	}
}

// TestSignInFailsWithTheOrg: nothing of the user is written when their organization
// cannot be given.
func TestSignInFailsWithTheOrg(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager, f, s := manager_mocks.NewMockManager(t), forge_mocks.NewMockForge(t), store_mocks.NewMockStore(t)
	server.Config.Services.Manager = manager
	server.Config.Permissions.Open = true
	server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
	server.Config.Permissions.Admins = permissions.NewAdmins(nil)
	manager.EXPECT().ForgeAsSet(int64(1)).Return(f, &model.Forge{ID: 1, Type: model.ForgeTypeGithub}, nil)
	f.EXPECT().Login(mock.Anything, mock.Anything).Return(&model.User{Login: "ann", ForgeRemoteID: "9"}, "", nil)
	s.EXPECT().ForgeGet(int64(1)).Return(&model.Forge{ID: 1}, nil)
	s.EXPECT().GetUserByRemoteID(int64(1), model.ForgeRemoteID("9")).Return(&model.User{ID: 2, OrgID: 3, ForgeID: 1, ForgeRemoteID: "9", Login: "was"}, nil)
	s.EXPECT().GetUserByLogin(int64(1), "ann").Return(nil, types.ErrRecordNotExist)
	s.EXPECT().OrgOfUser(mock.Anything).Return(nil, errors.New("the database is gone"))

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", s)
	c.Request = httptest.NewRequest(http.MethodGet, "/authorize", nil)
	api.HandleAuth(c) // a write of the user fails the test
	assert.Equal(t, "/login?error=internal_error", w.Header().Get("Location"))
	assert.Empty(t, w.Header().Get("Set-Cookie"))
}

// signInAnn has ann, whose ID is 9, sign in, and tells where that leads.
func signInAnn(t *testing.T, s store.Store) *url.URL {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", s)
	c.Request = httptest.NewRequest(http.MethodGet, "/authorize", nil)
	api.HandleAuth(c)
	to, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	return to
}

func signInStore(t *testing.T) (store.Store, *forge_mocks.MockForge) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s := datastore.NewTestStoreOfEnv(t)
	require.NoError(t, s.ForgeCreate(&model.Forge{Type: model.ForgeTypeGithub}))
	f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeAsSet(int64(1)).Return(f, &model.Forge{ID: 1, Type: model.ForgeTypeGithub}, nil)
	server.Config.Services.Manager = manager
	server.Config.Server.SessionExpires = time.Hour
	server.Config.Permissions.Open = true
	server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
	server.Config.Permissions.Admins = permissions.NewAdmins(nil)
	f.EXPECT().Login(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *forge_types.OAuthRequest) (*model.User, string, error) {
		return &model.User{Login: "ann", ForgeRemoteID: "9"}, "", nil
	})
	f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	return s, f
}

// TestSignInWithoutAnAnswer: when the forge does not tell whose the organization is, that
// is not told to be of another.
func TestSignInWithoutAnAnswer(t *testing.T) {
	for _, fails := range []error{errors.New("502 bad gateway"), &forge_types.RateLimitError{}} {
		t.Run(fails.Error(), func(t *testing.T) {
			s, f := signInStore(t)
			org := &model.Org{ForgeID: 1, Name: "ann"}
			require.NoError(t, s.OrgCreate(org))
			require.NoError(t, s.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: "20", Owner: "ann", Name: "r", FullName: "ann/r", OrgID: org.ID}))
			f.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, fails).Once()
			to := signInAnn(t, s).Query()
			assert.Equal(t, "forge_unanswered", to.Get("error"))
			assert.Contains(t, to.Get("error_description"), "Try again later")
			_, err := s.GetUserByRemoteID(1, "9")
			require.ErrorIs(t, err, types.ErrRecordNotExist)
		})
	}
}

// TestSignInWithoutAnID: who the forge tells no ID of is not signed in, nor as the user of
// the name an admin made.
func TestSignInWithoutAnID(t *testing.T) {
	for _, id := range []model.ForgeRemoteID{"", "0"} {
		t.Run(string(id), func(t *testing.T) {
			s, f := signInStore(t)
			f.ExpectedCalls = nil
			f.EXPECT().Login(mock.Anything, mock.Anything).Return(&model.User{Login: "ann", ForgeRemoteID: id}, "", nil)
			made := &model.User{ForgeID: 1, ForgeRemoteID: id, Login: "ann", Hash: "a"}
			require.NoError(t, s.CreateUser(made))
			assert.Equal(t, "oauth_error", signInAnn(t, s).Query().Get("error"))
			is, err := s.GetUser(made.ID)
			require.NoError(t, err)
			assert.Equal(t, made, is)
		})
	}
}

func TestSignInAfterTheOrgWasDeleted(t *testing.T) {
	s, _ := signInStore(t)
	require.Equal(t, "/", signInAnn(t, s).String())
	user, err := s.GetUserByRemoteID(1, "9")
	require.NoError(t, err)
	require.NoError(t, s.OrgDelete(user.OrgID, nil))
	require.Equal(t, "/", signInAnn(t, s).String())
	user, err = s.GetUserByRemoteID(1, "9")
	require.NoError(t, err)
	org, err := s.OrgGet(user.OrgID)
	require.NoError(t, err)
	assert.Equal(t, "ann", org.Name)
}

// TestSignInTwiceAtOnce: both first sign-ins of a person are of the one user.
func TestSignInTwiceAtOnce(t *testing.T) {
	s, _ := signInStore(t)
	var wait sync.WaitGroup
	for range 4 {
		wait.Go(func() { assert.Equal(t, "/", signInAnn(t, s).String()) })
	}
	wait.Wait()
	count, err := s.GetUserCount()
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
}

// TestSignInRenamedToAUser: who has on the forge now the name of a user here is refused,
// and nothing is changed, though no organization has the name any more.
func TestSignInRenamedToAUser(t *testing.T) {
	s, _ := signInStore(t)
	made := func(login string, id model.ForgeRemoteID) *model.User {
		user := &model.User{ForgeID: 1, ForgeRemoteID: id, Login: login, Hash: login}
		require.NoError(t, s.CreateUser(user))
		return user
	}
	was, holder := made("was", "9"), made("ann", "5")
	// the other was renamed too, and a webhook told it of the organization alone
	org, err := s.OrgGet(holder.OrgID)
	require.NoError(t, err)
	org.Name = "robert"
	require.NoError(t, s.OrgUpdate(org, "name"))

	unchanged := func() {
		for _, user := range []*model.User{was, holder} {
			is, err := s.GetUser(user.ID)
			require.NoError(t, err)
			assert.Equal(t, user, is)
		}
		org, err := s.OrgGet(was.OrgID)
		require.NoError(t, err)
		assert.Equal(t, "was", org.Name)
	}
	to := signInAnn(t, s).Query()
	assert.Equal(t, "name_taken", to.Get("error"))
	assert.Contains(t, to.Get("error_description"), "is of another user or organization here")
	unchanged()

	// or the other got the name since it was looked for
	told := *was
	told.Login = "ann"
	_, err = s.OrgOfUser(&told)
	require.ErrorIs(t, err, types.ErrInsertDuplicateDetected)
	require.ErrorIs(t, s.UpdateUserCols(&told, "login"), types.ErrInsertDuplicateDetected)
	unchanged()

	holder.Login = "robert"
	require.NoError(t, s.UpdateUserCols(holder, "login"))
	assert.Equal(t, "/", signInAnn(t, s).String())
	is, err := s.GetUser(was.ID)
	require.NoError(t, err)
	assert.Equal(t, "ann", is.Login)
}

// TestSignInWhileTheForgeMoves: tokens got of the forge as it was are not stored once it is
// another target; the next sign-in is.
func TestSignInWhileTheForgeMoves(t *testing.T) {
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprintf("known %t", known), func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			s := datastore.NewTestStoreOfEnv(t)
			was := &model.Forge{Type: model.ForgeTypeGitea, URL: "https://git.example.com"}
			require.NoError(t, s.ForgeCreate(was))
			now := *was
			now.URL = "https://code.example.com"
			if known {
				require.NoError(t, s.CreateUser(&model.User{ForgeID: 1, ForgeRemoteID: "9", Login: "ann", Hash: "h", AccessToken: "first"}))
			}
			f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
			manager.EXPECT().ForgeAsSet(int64(1)).Return(f, was, nil).Once()
			server.Config.Services.Manager = manager
			server.Config.Server.SessionExpires = time.Hour
			server.Config.Permissions.Open = true
			server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
			server.Config.Permissions.Admins = permissions.NewAdmins(nil)
			f.EXPECT().Login(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *forge_types.OAuthRequest) (*model.User, string, error) {
				require.NoError(t, s.ForgeUpdate(&now))
				return &model.User{Login: "ann", ForgeRemoteID: "9", AccessToken: "of before", RefreshToken: "of before"}, "", nil
			})
			f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()

			to := signInAnn(t, s).Query()
			assert.Equal(t, "forge_changed", to.Get("error"))
			assert.Contains(t, to.Get("error_description"), "Sign in again")
			user, err := s.GetUserByRemoteID(1, "9")
			require.NoError(t, err)
			assert.Empty(t, user.AccessToken+user.RefreshToken)

			manager.EXPECT().ForgeAsSet(int64(1)).Return(f, &now, nil).Once()
			assert.Equal(t, "/", signInAnn(t, s).String())
			user, err = s.GetUserByRemoteID(1, "9")
			require.NoError(t, err)
			assert.Equal(t, "of before", user.AccessToken)
		})
	}
}

// TestSignInWhileTheForgeIsDeleted: one that is gone once it has told who it is is told as changed.
func TestSignInWhileTheForgeIsDeleted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := datastore.NewTestStoreOfEnv(t)
	forge := &model.Forge{Type: model.ForgeTypeGitea, URL: "https://git.example.com"}
	require.NoError(t, s.ForgeCreate(forge))
	f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeAsSet(forge.ID).Return(f, forge, nil).Once()
	server.Config.Services.Manager = manager
	f.EXPECT().Login(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *forge_types.OAuthRequest) (*model.User, string, error) {
		require.NoError(t, s.ForgeDelete(forge))
		return &model.User{Login: "ann", ForgeRemoteID: "9"}, "", nil
	})
	assert.Equal(t, "forge_changed", signInAnn(t, s).Query().Get("error"))
}

func TestSignInOfAnAdminMadeOneAgain(t *testing.T) {
	s, _ := signInStore(t)
	admins := permissions.NewAdmins([]string{"ann"})
	server.Config.Permissions.Admins = admins
	require.NoError(t, s.CreateUser(&model.User{Login: "root", ForgeID: 1, ForgeRemoteID: "1", Hash: "root", Admin: true}))
	signInAnn(t, s)
	ann, err := s.GetUserByLogin(1, "ann")
	require.NoError(t, err)
	require.True(t, ann.Admin)

	patch := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", s)
		c.Params = gin.Params{{Key: "login", Value: "ann"}}
		c.Request = httptest.NewRequest(http.MethodPatch, "/api/users/ann", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		api.PatchUser(c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}
	patch(`{"admin": false}`)
	signInAnn(t, s)
	ann, err = s.GetUserByLogin(1, "ann")
	require.NoError(t, err)
	assert.False(t, ann.Admin, "nor at the next sign in")
	assert.False(t, admins.IsAdmin(ann))
	patch(`{"email": "ann@example.com"}`)
	assert.False(t, admins.IsAdmin(ann), "another column grants nothing")
	patch(`{"admin": true}`)
	assert.True(t, admins.IsAdmin(ann))
	assert.False(t, admins.IsRevoked(ann))

	// who is deleted then comes in though the registration is closed
	require.NoError(t, s.DeleteUser(ann, nil))
	server.Config.Permissions.Open = false
	assert.Empty(t, signInAnn(t, s).Query().Get("error"))
	ann, err = s.GetUserByLogin(1, "ann")
	require.NoError(t, err)
	assert.True(t, ann.Admin)
}

// TestFailedSignInKeepsWhereItLeads: the page of the login is told where the one that failed
// was to lead, if that is an address of this server.
func TestFailedSignInKeepsWhereItLeads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	was := server.Config
	t.Cleanup(func() { server.Config = was })
	server.Config.Server.JWTSecret = "secret"
	const page = "/r/a/b/p/1?step=2"
	signIn := func(t *testing.T, query url.Values) url.Values {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", store_mocks.NewMockStore(t))
		c.Request = httptest.NewRequest(http.MethodGet, "/authorize?"+query.Encode(), nil)
		api.HandleAuth(c)
		to, err := url.Parse(w.Header().Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "/login", to.Path)
		return to.Query()
	}
	state := func(next, secret string) string {
		s := token.New(token.OAuthStateToken)
		s.Set("forge-id", "1")
		s.Set("return_to", next)
		signed, err := s.Sign(secret)
		require.NoError(t, err)
		return signed
	}
	for name, test := range map[string]struct {
		query url.Values
		want  url.Values
	}{
		"the forge refuses":          {url.Values{"error": {"access_denied"}, "state": {state(page, "secret")}}, url.Values{"error": {"access_denied"}, "return_to": {page}}},
		"it was to lead to nowhere":  {url.Values{"error": {"access_denied"}, "state": {state("", "secret")}}, url.Values{"error": {"access_denied"}}},
		"or out of here":             {url.Values{"error": {"access_denied"}, "state": {state("//evil.example.com", "secret")}}, url.Values{"error": {"access_denied"}}},
		"the state is not ours":      {url.Values{"error": {"access_denied"}, "state": {state(page, "other")}}, url.Values{"error": {"access_denied"}}},
		"it is not asked of a forge": {url.Values{"forge_id": {"x"}, "return_to": {page}}, url.Values{"error": {"invalid_state"}, "return_to": {page}}},
		"nor from here":              {url.Values{"forge_id": {"x"}, "return_to": {"//evil.example.com"}}, url.Values{"error": {"invalid_state"}}},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, test.want, signIn(t, test.query)) })
	}
	t.Run("the forge does not answer", func(t *testing.T) {
		manager, f := manager_mocks.NewMockManager(t), forge_mocks.NewMockForge(t)
		server.Config.Services.Manager = manager
		manager.EXPECT().ForgeAsSet(int64(1)).Return(f, &model.Forge{ID: 1}, nil)
		f.EXPECT().Login(mock.Anything, mock.Anything).Return(nil, "", errors.New("502"))
		want := url.Values{"error": {"oauth_error"}, "return_to": {page}}
		assert.Equal(t, want, signIn(t, url.Values{"code": {"1"}, "state": {state(page, "secret")}}))
		assert.Equal(t, want, signIn(t, url.Values{"return_to": {page}}), "nor when it is asked first")
	})
}

func TestLogoutLeadsToTheLogin(t *testing.T) {
	was := server.Config.Server.RootPath
	t.Cleanup(func() { server.Config.Server.RootPath = was })
	server.Config.Server.RootPath = "/ci"
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/ci/logout", nil)
	api.GetLogout(c)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/ci/login?signed_out=true", w.Header().Get("Location"))
	assert.Contains(t, w.Header().Get("Set-Cookie"), "user_sess=deleted; Path=/; Max-Age=0")
}

// TestSignInAfterTheStateEnded: who took longer on the forge signs in there again, once,
// and is led to where the sign in was to lead; only a state of ours begins one.
func TestSignInAfterTheStateEnded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	was := server.Config
	t.Cleanup(func() { server.Config = was })
	server.Config.Server.JWTSecret = "secret"
	server.Config.Server.RootPath = "/ci"
	const page = "/ci/cli/auth?port=8080"
	leads := func(t *testing.T, query url.Values) *url.URL {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", store_mocks.NewMockStore(t))
		c.Request = httptest.NewRequest(http.MethodGet, "/ci/authorize?"+query.Encode(), nil)
		api.HandleAuth(c)
		assert.Empty(t, w.Header().Get("Set-Cookie"))
		to, err := url.Parse(w.Header().Get("Location"))
		require.NoError(t, err)
		return to
	}
	again := url.Values{"forge_id": {"2"}, "return_to": {page}, "again": {"true"}}
	for name, test := range map[string]struct {
		kind    token.Type
		secret  string
		again   string
		refused bool
		path    string
		want    url.Values
	}{
		"ours":              {token.OAuthStateToken, "secret", "", false, "/ci/authorize", again},
		"for the second":    {token.OAuthStateToken, "secret", "true", false, "/ci/login", url.Values{"error": {"invalid_state"}, "return_to": {page}}},
		"of another":        {token.OAuthStateToken, "other", "", false, "/ci/login", url.Values{"error": {"invalid_state"}}},
		"of another kind":   {token.SessToken, "secret", "", false, "/ci/login", url.Values{"error": {"invalid_state"}}},
		"the forge refuses": {token.OAuthStateToken, "secret", "", true, "/ci/login", url.Values{"error": {"access_denied"}, "return_to": {page}}},
	} {
		t.Run(name, func(t *testing.T) {
			state := token.New(test.kind)
			state.Set("forge-id", "2")
			state.Set("return_to", page)
			if test.again != "" {
				state.Set("again", test.again)
			}
			signed, err := state.SignExpires(test.secret, time.Now().Add(-time.Minute).Unix())
			require.NoError(t, err)
			query := url.Values{"code": {"1"}, "state": {signed}}
			if test.refused {
				query = url.Values{"error": {"access_denied"}, "state": {signed}}
			}
			to := leads(t, query)
			assert.Equal(t, test.path, to.Path)
			assert.Equal(t, test.want, to.Query())
		})
	}
	t.Run("the state of the second", func(t *testing.T) {
		manager, f := manager_mocks.NewMockManager(t), forge_mocks.NewMockForge(t)
		server.Config.Services.Manager = manager
		manager.EXPECT().ForgeAsSet(int64(2)).Return(f, &model.Forge{ID: 2}, nil)
		f.EXPECT().Login(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *forge_types.OAuthRequest) (*model.User, string, error) {
			state, err := token.Parse([]token.Type{token.OAuthStateToken}, r.State, func(*token.Token) (string, error) { return "secret", nil })
			require.NoError(t, err)
			assert.Equal(t, "true", state.Get("again"))
			assert.Equal(t, page, state.Get("return_to"))
			return nil, "https://forge.example.com/", nil
		})
		assert.Equal(t, "forge.example.com", leads(t, again).Host)
	})
}
