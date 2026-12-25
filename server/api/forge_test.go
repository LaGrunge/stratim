// Copyright 2026 Woodpecker Authors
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

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// newForgeCtx builds a gin test context for a forge endpoint, with a mocked
// store. The store itself is unit-tested in its own package.
func newForgeCtx(t *testing.T, method string, body any) (*gin.Context, *httptest.ResponseRecorder, *store_mocks.MockStore) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/", jsonBody(t, body))
	c.Request.Header.Set("Content-Type", "application/json")

	_store := store_mocks.NewMockStore(t)
	c.Set("store", _store)

	manager := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = manager })
	server.Config.Services.Manager = manager_mocks.NewMockManager(t)
	return c, rec, _store
}

// expectChanged has the forge set up anew once it is asked for next.
func expectChanged(id int64) {
	manager, _ := server.Config.Services.Manager.(*manager_mocks.MockManager)
	manager.EXPECT().ForgeChanged(id).Return().Once()
}

func TestPostForge(t *testing.T) {
	t.Run("should store the allowed orgs of the new forge", func(t *testing.T) {
		c, rec, _store := newForgeCtx(t, http.MethodPost, &model.ForgeWithOAuthClientSecret{
			Type:              model.ForgeTypeGithub,
			URL:               "https://github.com",
			Orgs:              []string{"org1", "org2"},
			OAuthClientSecret: "client-secret",
		})

		var created *model.Forge
		_store.On("ForgeCreate", mock.Anything).Run(func(args mock.Arguments) {
			created, _ = args.Get(0).(*model.Forge)
		}).Return(nil)

		PostForge(c)

		assert.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, created)
		assert.Equal(t, []string{"org1", "org2"}, created.Orgs)
	})
}

func TestPatchForge(t *testing.T) {
	t.Run("should update the allowed orgs of the forge", func(t *testing.T) {
		c, rec, _store := newForgeCtx(t, http.MethodPatch, &model.ForgeWithOAuthClientSecret{
			Type: model.ForgeTypeGithub,
			URL:  "https://github.com",
			Orgs: []string{"org2"},
		})
		c.Params = gin.Params{{Key: "forge_id", Value: "1"}}
		expectChanged(1)

		_store.On("ForgeGet", int64(1)).Return(&model.Forge{
			ID:                1,
			Type:              model.ForgeTypeGithub,
			URL:               "https://github.com",
			OAuthClientSecret: "client-secret",
			Orgs:              []string{"org1"},
		}, nil)

		var updated *model.Forge
		_store.On("ForgeUpdate", mock.Anything).Run(func(args mock.Arguments) {
			updated, _ = args.Get(0).(*model.Forge)
		}).Return(nil)

		PatchForge(c)

		assert.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, updated)
		assert.Equal(t, []string{"org2"}, updated.Orgs)
		// an empty client secret must not overwrite the stored one
		assert.Equal(t, "client-secret", updated.OAuthClientSecret)
	})

	t.Run("should clear the allowed orgs of the forge", func(t *testing.T) {
		c, rec, _store := newForgeCtx(t, http.MethodPatch, &model.ForgeWithOAuthClientSecret{
			Type: model.ForgeTypeGithub,
			URL:  "https://github.com",
		})
		c.Params = gin.Params{{Key: "forge_id", Value: "1"}}
		expectChanged(1)

		_store.On("ForgeGet", int64(1)).Return(&model.Forge{
			ID:   1,
			Type: model.ForgeTypeGithub,
			URL:  "https://github.com",
			Orgs: []string{"org1"},
		}, nil)

		var updated *model.Forge
		_store.On("ForgeUpdate", mock.Anything).Run(func(args mock.Arguments) {
			updated, _ = args.Get(0).(*model.Forge)
		}).Return(nil)

		PatchForge(c)

		assert.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, updated)
		assert.Empty(t, updated.Orgs)
	})
}

func TestPatchForgeSecrets(t *testing.T) {
	stored := func() *model.Forge {
		return &model.Forge{
			ID:                2,
			Type:              model.ForgeTypeBitbucketDatacenter,
			URL:               "https://git.example.com",
			OAuthClientSecret: "client-secret",
			OAuthHost:         "https://login.example.com",
			AdditionalOptions: map[string]any{"git-username": "robot", "git-password": "stored"},
		}
	}
	// patch sends the stored fields without the secrets, but for what change makes of them.
	patch := func(t *testing.T, was *model.Forge, change func(in *model.ForgeWithOAuthClientSecret)) (*httptest.ResponseRecorder, *model.Forge) {
		t.Helper()
		in := &model.ForgeWithOAuthClientSecret{Forge: *was}
		in.AdditionalOptions = map[string]any{"git-username": "robot"}
		change(in)
		// ForgeWithOAuthClientSecret hides the secret of the forge in it
		in.Forge.OAuthClientSecret = ""

		c, rec, _store := newForgeCtx(t, http.MethodPatch, in)
		c.Params = gin.Params{{Key: "forge_id", Value: "2"}}
		_store.On("ForgeGet", int64(2)).Return(was, nil)
		var updated *model.Forge
		_store.On("ForgeUpdate", mock.Anything).Run(func(args mock.Arguments) {
			updated, _ = args.Get(0).(*model.Forge)
		}).Return(nil).Maybe()
		manager, _ := server.Config.Services.Manager.(*manager_mocks.MockManager)
		manager.EXPECT().ForgeChanged(int64(2)).Return().Maybe()

		PatchForge(c)
		return rec, updated
	}
	type in = model.ForgeWithOAuthClientSecret
	both := func(f *in) {
		f.OAuthClientSecret = "new-secret"
		f.AdditionalOptions["git-password"] = "new-password"
	}

	for name, change := range map[string]func(f *in){
		"type":               func(f *in) { f.Type = model.ForgeTypeGitea },
		"url":                func(f *in) { f.URL = "https://other.example.com" },
		"scheme of the url":  func(f *in) { f.URL = "http://git.example.com" },
		"oauth host":         func(f *in) { f.OAuthHost = "https://other.example.com" },
		"no more oauth host": func(f *in) { f.OAuthHost = "" },
		"skip verify":        func(f *in) { f.SkipVerify = true },
	} {
		t.Run("should need the secrets again with another "+name, func(t *testing.T) {
			rec, updated := patch(t, stored(), change)
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.Contains(t, rec.Body.String(), "give them again")
			assert.Nil(t, updated)

			rec, updated = patch(t, stored(), func(f *in) { change(f); both(f) })
			assert.Equal(t, http.StatusOK, rec.Code)
			require.NotNil(t, updated)
			assert.Equal(t, "new-secret", updated.OAuthClientSecret)
			assert.Equal(t, "new-password", updated.AdditionalOptions["git-password"])
		})
	}

	for name, change := range map[string]func(f *in){
		"client secret":      func(f *in) { both(f); f.OAuthClientSecret = "" },
		"git password":       func(f *in) { both(f); delete(f.AdditionalOptions, "git-password") },
		"empty git password": func(f *in) { both(f); f.AdditionalOptions["git-password"] = "" },
	} {
		t.Run("should need each of them: "+name, func(t *testing.T) {
			rec, updated := patch(t, stored(), func(f *in) { change(f); f.URL = "https://other.example.com" })
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.Nil(t, updated)
		})
	}

	for name, change := range map[string]func(f *in){
		"nothing":                 func(*in) {},
		"another field":           func(f *in) { f.OAuthClientID = "other"; f.Orgs = []string{"org"} },
		"a slash at the end":      func(f *in) { f.URL += "/" },
		"an empty git password":   func(f *in) { f.AdditionalOptions["git-password"] = "" },
		"skip verify turned off":  func(f *in) { f.SkipVerify = false },
		"skip verify that was on": func(f *in) { f.SkipVerify = true },
	} {
		t.Run("should keep the secrets with "+name, func(t *testing.T) {
			was := stored()
			was.SkipVerify = strings.HasPrefix(name, "skip")
			rec, updated := patch(t, was, change)
			assert.Equal(t, http.StatusOK, rec.Code)
			require.NotNil(t, updated)
			assert.Equal(t, "client-secret", updated.OAuthClientSecret)
			assert.Equal(t, "stored", updated.AdditionalOptions["git-password"])
		})
	}

	t.Run("should keep none that an addon has no use for", func(t *testing.T) {
		rec, updated := patch(t, stored(), func(f *in) { f.Type = model.ForgeTypeAddon })
		assert.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, updated)
		assert.Empty(t, updated.OAuthClientSecret)
		assert.NotContains(t, updated.AdditionalOptions, "git-password")
	})

	t.Run("should need none when none is stored", func(t *testing.T) {
		was := stored()
		was.OAuthClientSecret = ""
		was.AdditionalOptions = nil
		rec, updated := patch(t, was, func(f *in) { f.URL = "https://other.example.com" })
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.NotNil(t, updated)
	})
}
