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
	"strconv"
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
		c.Params = gin.Params{{Key: "forge_id", Value: "2"}}
		expectChanged(2)

		_store.On("ForgeGet", int64(2)).Return(&model.Forge{
			ID:                2,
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
		c.Params = gin.Params{{Key: "forge_id", Value: "2"}}
		expectChanged(2)

		_store.On("ForgeGet", int64(2)).Return(&model.Forge{
			ID:   2,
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
			OAuthClientID:     "client",
			OAuthClientSecret: "client-secret",
			OAuthHost:         "https://login.example.com",
			AdditionalOptions: map[string]any{"git-username": "robot", "git-password": "stored"},
		}
	}
	// patch sends the stored fields without the secrets, but for what change makes of them.
	patch := func(t *testing.T, was *model.Forge, change func(in *model.ForgePatch)) (*httptest.ResponseRecorder, *model.Forge) {
		t.Helper()
		in := &model.ForgePatch{Moved: true}
		in.Forge = *was
		in.AdditionalOptions = map[string]any{"git-username": "robot", "oauth-enable-project-admin-scope": false}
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
	type in = model.ForgePatch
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
		rec, updated := patch(t, stored(), func(f *in) {
			f.Type = model.ForgeTypeAddon
			f.AdditionalOptions = map[string]any{"executable": "sh"}
		})
		assert.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, updated)
		assert.Empty(t, updated.OAuthClientSecret)
		assert.NotContains(t, updated.AdditionalOptions, "git-password")
	})

	t.Run("should need none when none is stored", func(t *testing.T) {
		was := stored()
		was.Type = model.ForgeTypeGitea
		was.OAuthClientSecret = ""
		was.AdditionalOptions = nil
		rec, updated := patch(t, was, func(f *in) { f.URL = "https://other.example.com" })
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.NotNil(t, updated)
	})
}

// changeStored sends a change of a stored forge, and tells what was written.
func changeStored(t *testing.T, was *model.Forge, in *model.ForgePatch) (*httptest.ResponseRecorder, *model.Forge) {
	t.Helper()
	c, rec, _store := newForgeCtx(t, http.MethodPatch, in)
	c.Params = gin.Params{{Key: "forge_id", Value: strconv.FormatInt(was.ID, 10)}}
	_store.On("ForgeGet", was.ID).Return(was, nil)
	var updated *model.Forge
	_store.On("ForgeUpdate", mock.Anything).Run(func(args mock.Arguments) {
		updated, _ = args.Get(0).(*model.Forge)
	}).Return(nil).Maybe()
	manager, _ := server.Config.Services.Manager.(*manager_mocks.MockManager)
	manager.EXPECT().ForgeChanged(was.ID).Return().Maybe()
	PatchForge(c)
	return rec, updated
}

func TestPatchForgeMoved(t *testing.T) {
	change := func(typ model.ForgeType, url string, moved bool) *model.ForgePatch {
		in := &model.ForgePatch{Moved: moved}
		in.Type, in.URL, in.OAuthClientSecret = typ, url, "new"
		return in
	}
	stored := func(url string) *model.Forge {
		return &model.Forge{ID: 2, Type: model.ForgeTypeGitea, URL: url, OAuthClientSecret: "old"}
	}
	const at = "https://git.example.com"
	for name, in := range map[string]func(moved bool) *model.ForgePatch{
		"type": func(moved bool) *model.ForgePatch { return change(model.ForgeTypeForgejo, at, moved) },
		"url": func(moved bool) *model.ForgePatch {
			return change(model.ForgeTypeGitea, "https://new.example.com", moved)
		},
	} {
		t.Run("another "+name+" needs that it has moved", func(t *testing.T) {
			rec, updated := changeStored(t, stored(at), in(false))
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.Contains(t, rec.Body.String(), "moved")
			assert.Nil(t, updated)
			rec, updated = changeStored(t, stored(at), in(true))
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.NotNil(t, updated)
		})
	}
	t.Run("the same url in other words is no move", func(t *testing.T) {
		rec, updated := changeStored(t, stored(at+"/"), change(model.ForgeTypeGitea, " Git.example.com ", false))
		assert.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, updated)
		assert.Equal(t, at, updated.URL)
	})
}

func TestPatchForgeOfEnv(t *testing.T) {
	stored := func() *model.Forge {
		return &model.Forge{
			ID: model.ForgeOfEnv, Type: model.ForgeTypeBitbucketDatacenter, URL: "https://git.example.com/",
			OAuthClientID: "client", OAuthClientSecret: "secret",
			AdditionalOptions: map[string]any{"git-username": "robot", "git-password": "stored"},
		}
	}
	as := func(change func(in *model.ForgePatch)) *model.ForgePatch {
		in := new(model.ForgePatch)
		in.Forge = *stored()
		in.AdditionalOptions = map[string]any{"git-username": "robot"}
		in.Orgs = []string{"acme"}
		change(in)
		return in
	}
	rec, updated := changeStored(t, stored(), as(func(*model.ForgePatch) {}))
	assert.Equal(t, http.StatusOK, rec.Code)
	want := stored()
	want.Orgs = []string{"acme"}
	assert.Equal(t, want, updated)

	for name, change := range map[string]func(in *model.ForgePatch){
		"type":         func(in *model.ForgePatch) { in.Type, in.Moved = model.ForgeTypeGitea, true },
		"url":          func(in *model.ForgePatch) { in.URL, in.Moved = "https://new.example.com", true },
		"client":       func(in *model.ForgePatch) { in.OAuthClientID = "other" },
		"secret":       func(in *model.ForgePatch) { in.OAuthClientSecret = "other" },
		"oauth host":   func(in *model.ForgePatch) { in.OAuthHost = "https://login.example.com" },
		"skip verify":  func(in *model.ForgePatch) { in.SkipVerify = true },
		"option":       func(in *model.ForgePatch) { in.AdditionalOptions["git-username"] = "other" },
		"new option":   func(in *model.ForgePatch) { in.AdditionalOptions["more"] = true },
		"git password": func(in *model.ForgePatch) { in.AdditionalOptions["git-password"] = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			rec, updated := changeStored(t, stored(), as(change))
			assert.Equal(t, http.StatusConflict, rec.Code)
			assert.Nil(t, updated)
		})
	}
}

func TestForgeIsCheckedBeforeItIsWritten(t *testing.T) {
	for name, to := range map[string]model.Forge{
		"no type":             {URL: "https://git.example.com"},
		"no url":              {Type: model.ForgeTypeGitea},
		"no address":          {Type: model.ForgeTypeGitea, URL: "ftp://git.example.com"},
		"oauth host":          {Type: model.ForgeTypeGitea, URL: "https://git.example.com", OAuthHost: "https:/x"},
		"no login for git":    {Type: model.ForgeTypeBitbucketDatacenter, URL: "https://git.example.com"},
		"no such addon":       {Type: model.ForgeTypeAddon, AdditionalOptions: map[string]any{"executable": "/no/such/addon"}},
		"no program of addon": {Type: model.ForgeTypeAddon},
	} {
		t.Run(name, func(t *testing.T) {
			// the store has no ForgeCreate to be called
			in := &model.ForgeWithOAuthClientSecret{Forge: to, OAuthClientSecret: "s"}
			c, rec, _ := newForgeCtx(t, http.MethodPost, in)
			PostForge(c)
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.NotEmpty(t, rec.Body.String())

			was := &model.Forge{ID: 2, Type: model.ForgeTypeGitea, URL: "https://git.example.com"}
			rec, updated := changeStored(t, was, &model.ForgePatch{ForgeWithOAuthClientSecret: *in, Moved: true})
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.Nil(t, updated)
		})
	}
}

func TestDeleteForge(t *testing.T) {
	forges := []*model.Forge{
		{ID: 1, Type: model.ForgeTypeGithub, URL: "https://github.com", OAuthClientID: "id", OAuthClientSecret: "s"},
		{ID: 2, Type: model.ForgeTypeGitea, URL: "https://git.example.com", OAuthClientID: "id", OAuthClientSecret: "s"},
		{ID: 3, Type: model.ForgeTypeGitea, URL: "https://broken.example.com"},
	}
	admin := func(forge int64) *model.User { return &model.User{ID: forge, ForgeID: forge, Admin: true} }
	for name, tc := range map[string]struct {
		by    int64
		users []*model.User
		code  int
	}{
		"by an admin of another":              {1, []*model.User{admin(1), admin(2)}, http.StatusNoContent},
		"the one the admin signed in with":    {2, []*model.User{admin(1), admin(2)}, http.StatusConflict},
		"the last with an admin":              {9, []*model.User{admin(9), admin(2), {ID: 5, ForgeID: 1}}, http.StatusConflict},
		"when nobody can sign in with others": {3, []*model.User{admin(3), admin(2)}, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, _store := newForgeCtx(t, http.MethodDelete, nil)
			c.Params = gin.Params{{Key: "forge_id", Value: "2"}}
			c.Set("user", admin(tc.by))
			_store.On("ForgeGet", int64(2)).Return(forges[1], nil)
			_store.On("ForgeList", mock.Anything).Return(forges, nil).Maybe()
			_store.On("GetUserList", mock.Anything).Return(tc.users, nil).Maybe()
			if tc.code == http.StatusNoContent {
				_store.On("ForgeDelete", forges[1]).Return(nil).Once()
				expectChanged(2)
			}
			DeleteForge(c)
			assert.Equal(t, tc.code, c.Writer.Status())
		})
	}
}
