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
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services"
	log_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/log/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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
	send(http.MethodPatch, second, `{"type":"bitbucket-dc","url":"https://git.example.com","client":"id-3","orgs":["acme"],"additional_options":{"git-username":"other","oauth-enable-project-admin-scope":false}}`, http.StatusOK)
	stored, err := env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, "private-value", stored.OAuthClientSecret)
	assert.Equal(t, map[string]any{"git-username": "other", "git-password": "private-value", "oauth-enable-project-admin-scope": false}, stored.AdditionalOptions)
	assert.Equal(t, []string{"acme"}, stored.Orgs)
	send(http.MethodPatch, second, `{"type":"bitbucket-dc","url":"https://git.example.com","client":"id-3","additional_options":{"git-username":"other","git-password":"next","oauth-enable-project-admin-scope":false}}`, http.StatusOK)
	stored, err = env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, "next", stored.AdditionalOptions["git-password"])
	// another kind has secrets of its own
	send(http.MethodPatch, second, `{"type":"gitea","url":"https://git.example.com","moved":true}`, http.StatusUnprocessableEntity)
	kept, err := env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, stored, kept)
	send(http.MethodPatch, second, `{"type":"gitea","url":"https://git.example.com","oauth_client_secret":"private-value-2","moved":true}`, http.StatusOK)
	stored, err = env.store.ForgeGet(2)
	require.NoError(t, err)
	assert.Equal(t, "private-value-2", stored.OAuthClientSecret)
	assert.Empty(t, stored.AdditionalOptions)

	// the admin is of none of them yet
	send(http.MethodDelete, second, "", http.StatusConflict)
	require.NoError(t, env.store.CreateUser(&model.User{ForgeID: 1, ForgeRemoteID: "9", Login: "first", Hash: "first", Admin: true}))
	send(http.MethodDelete, second, "", http.StatusNoContent)
	send(http.MethodDelete, v1+"/1", "", http.StatusConflict)
	assert.Len(t, tell[view.ForgeList](t, env, all, admin).Items, 1)
	assert.Equal(t, []int64{2, 2, 2, 2}, changed)
}

// TestForgeRights: only an admin of the server changes the forges; others are told what
// the login page needs.
func TestForgeRights(t *testing.T) {
	env := newBotRouterEnv(t)
	forge := &model.Forge{
		Type: model.ForgeTypeGitea, URL: "https://git.example.com", OAuthClientID: "id-1", OAuthClientSecret: "private-value",
		OAuthHost: "https://login.example.com", Orgs: []string{"acme"}, AdditionalOptions: map[string]any{"more": true},
	}
	require.NoError(t, env.store.ForgeCreate(forge))
	owner := personalAuth(t, env.owner)
	one := fmt.Sprintf("/api/forges/%d", forge.ID)
	const body = `{"type":"gitea","url":"https://git.example.com","client":"mine"}`

	for method, path := range map[string]string{http.MethodPost: "/api/forges", http.MethodPatch: one, http.MethodDelete: one} {
		assert.Equal(t, http.StatusForbidden, env.doBody(method, path, body, owner).Code, method)
		assert.Equal(t, http.StatusUnauthorized, env.doBody(method, path, body, nil).Code, method)
	}
	all, err := env.store.ForgeList(&model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	assert.Equal(t, []*model.Forge{forge}, all)

	public := fmt.Sprintf(`{"id":%d,"type":"gitea","url":"https://git.example.com"}`, forge.ID)
	for _, who := range []http.Header{owner, nil} {
		assert.JSONEq(t, public, env.do(http.MethodGet, one, who).Body.String())
		assert.JSONEq(t, "["+public+"]", env.do(http.MethodGet, "/api/forges", who).Body.String())
	}
}

// startedWith is the manager of a server whose environment sets the forge.
func startedWith(t *testing.T, env *botRouterEnv, kind, url string) services.Manager {
	t.Helper()
	manager, err := services.NewManager(&cli.Command{Flags: []cli.Flag{
		&cli.BoolFlag{Name: kind, Value: true}, &cli.StringFlag{Name: "forge-url", Value: url},
		&cli.StringFlag{Name: "forge-oauth-client", Value: "id"}, &cli.UintFlag{Name: "forge-retry", Value: 1},
	}}, env.store, func(*model.Forge) (forge.Forge, error) { return forge_mocks.NewMockForge(t), nil })
	require.NoError(t, err)
	server.Config.Services.Manager = manager
	return manager
}

// TestForgeOfAnotherType: the forge of the environment has nothing of the type it was of,
// and its orgs are set.
func TestForgeOfAnotherType(t *testing.T) {
	env := newBotRouterEnv(t)
	admin := env.person(t, "root", true, nil)
	admin.ForgeID = model.ForgeOfEnv
	require.NoError(t, env.store.UpdateUserCols(admin, "forge_id"))
	startedWith(t, env, "github", "https://github.com")
	is, err := env.store.ForgeGet(model.ForgeOfEnv)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"merge-ref": false, "public-only": false}, is.AdditionalOptions)

	for range 2 {
		startedWith(t, env, "gitea", "https://git.example.com")
		w := env.doBody(http.MethodPatch, "/api/forges/1",
			`{"type":"gitea","url":"https://git.example.com","client":"id","orgs":["acme"],"additional_options":{}}`, personalAuth(t, admin))
		require.Equal(t, http.StatusOK, w.Code, w.Body)
		is, err = env.store.ForgeGet(model.ForgeOfEnv)
		require.NoError(t, err)
		assert.Empty(t, is.AdditionalOptions)
		assert.Equal(t, []string{"acme"}, is.Orgs)
	}
}

// TestWithoutTheForge: once a forge is deleted its users can only log in anew and out,
// however they are authenticated; an admin of another forge deletes its repos.
func TestWithoutTheForge(t *testing.T) {
	env := newBotRouterEnv(t)
	manager := startedWith(t, env, "gitea", "https://git.example.com")
	logs := log_mocks.NewMockService(t)
	logs.EXPECT().LogDelete(mock.Anything, mock.Anything).Return(nil)
	server.Config.Services.LogStore = logs

	gone := &model.Forge{Type: model.ForgeTypeGitea, URL: "https://gone.example.com"}
	require.NoError(t, env.store.ForgeCreate(gone))
	of := func(user *model.User, forgeID int64) *model.User {
		user.ForgeID = forgeID
		require.NoError(t, env.store.UpdateUserCols(user, "forge_id"))
		return user
	}
	owner := of(env.owner, gone.ID)
	goneAdmin, admin := of(env.person(t, "was", true, nil), gone.ID), of(env.person(t, "root", true, nil), model.ForgeOfEnv)
	env.mine.ForgeID = gone.ID
	require.NoError(t, env.store.UpdateRepo(env.mine))
	bot := http.Header{bottoken.Header: {env.token(t, allScopes)}}
	repo := fmt.Sprintf("/api/repos/%d", env.mine.ID)
	const whoami = "/api/v2/whoami"

	for _, who := range []http.Header{personalAuth(t, owner), sessionAuth(t, owner), personalAuth(t, goneAdmin), bot} {
		require.Equal(t, http.StatusOK, env.do(http.MethodGet, whoami, who).Code)
	}
	// a hook has a token of its own, which is of no user
	hook := env.doBody(http.MethodPost, "/api/hook", "{}", personalAuth(t, owner)).Code
	assert.NotEqual(t, http.StatusUnauthorized, hook)
	require.NoError(t, env.store.ForgeDelete(gone))
	manager.ForgeChanged(gone.ID)
	assert.Equal(t, hook, env.doBody(http.MethodPost, "/api/hook", "{}", personalAuth(t, owner)).Code)

	for name, who := range map[string]http.Header{
		"token": personalAuth(t, owner), "session": sessionAuth(t, owner),
		"token of an admin": personalAuth(t, goneAdmin), "session of an admin": sessionAuth(t, goneAdmin),
	} {
		for _, path := range []string{whoami, "/api/user", repo, "/api/v2/forges", "/api/repos", "/version"} {
			assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, who).Code, "%s %s", name, path)
		}
		assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodDelete, repo+"?remove=true", who).Code, name)

		out := env.do(http.MethodGet, "/logout", who)
		assert.Equal(t, http.StatusSeeOther, out.Code, name)
		assert.Contains(t, out.Header().Get("Set-Cookie"), "user_sess=deleted;", name)
		// it goes on to where a wrong forge is told
		assert.Equal(t, http.StatusSeeOther, env.do(http.MethodGet, "/authorize?forge_id=x", who).Code, name)
		config := env.do(http.MethodGet, "/web-config.js", who)
		assert.Equal(t, http.StatusOK, config.Code, name)
		assert.Contains(t, config.Body.String(), "WOODPECKER_USER = null", name)
		assert.JSONEq(t, fmt.Sprintf(`[{"id":%d,"type":"gitea","url":"https://git.example.com"}]`, model.ForgeOfEnv),
			env.do(http.MethodGet, "/api/forges", who).Body.String(), name)
		assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, "/login", who).Code, "%s: the page is no route", name)
		// the page of the login tells by its code that nobody is signed in
		assert.Contains(t, env.do(http.MethodGet, whoami, who).Body.String(), `"code":"unauthorized"`, name)
		assert.Equal(t, "/login?signed_out=true", out.Header().Get("Location"), name)
	}
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, whoami, bot).Code)

	assert.Equal(t, http.StatusOK, env.do(http.MethodDelete, repo+"?remove=true", personalAuth(t, admin)).Code)
	_, err := env.store.GetRepo(env.mine.ID)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// TestForgeFails: a forge that cannot be had now takes nobody's access away.
func TestForgeFails(t *testing.T) {
	env := newBotRouterEnv(t)
	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(nil, errors.New("not now"))
	server.Config.Services.Manager = manager
	for _, who := range []http.Header{personalAuth(t, env.owner), sessionAuth(t, env.owner), {bottoken.Header: {env.token(t, allScopes)}}} {
		assert.Equal(t, http.StatusOK, env.do(http.MethodGet, "/api/v2/whoami", who).Code)
	}
}

// TestSignInWithoutTheForge: whose forge is deleted signs in with another, and is led back.
func TestSignInWithoutTheForge(t *testing.T) {
	env := newBotRouterEnv(t)
	env.owner.ForgeID = 2
	require.NoError(t, env.store.UpdateUserCols(env.owner, "forge_id"))
	is := &model.Forge{Type: model.ForgeTypeGitea, URL: "https://git.example.com"}
	require.NoError(t, env.store.ForgeCreate(is))
	f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
	server.Config.Services.Manager = manager
	server.Config.Server.JWTSecret = "secret"
	server.Config.Server.SessionExpires = time.Hour
	server.Config.Permissions.Open = true
	server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
	server.Config.Permissions.Admins = permissions.NewAdmins(nil)
	manager.EXPECT().ForgeFromUser(mock.Anything).RunAndReturn(func(user *model.User) (forge.Forge, error) {
		if user.ForgeID == 2 {
			return nil, types.ErrRecordNotExist
		}
		return f, nil
	})
	manager.EXPECT().ForgeAsSet(int64(2)).Return(nil, nil, types.ErrRecordNotExist)
	manager.EXPECT().ForgeAsSet(is.ID).Return(f, is, nil)
	f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	var state string
	f.EXPECT().Login(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *forge_types.OAuthRequest) (*model.User, string, error) {
		if r.Code == "" {
			state = r.State
			return nil, "https://git.example.com/", nil
		}
		return &model.User{Login: "new", ForgeRemoteID: "77", AccessToken: "a"}, "", nil
	})
	const page = "/r/a/b?x=1"
	who := sessionAuth(t, env.owner)
	leads := func(query url.Values) (*httptest.ResponseRecorder, string) {
		w := env.do(http.MethodGet, "/authorize?"+query.Encode(), who)
		require.Equal(t, http.StatusSeeOther, w.Code)
		return w, w.Header().Get("Location")
	}

	_, to := leads(url.Values{"forge_id": {"2"}, "return_to": {page}})
	assert.Equal(t, "/login?"+url.Values{"error": {"forge_changed"}, "return_to": {page}}.Encode(), to)
	_, to = leads(url.Values{"forge_id": {fmt.Sprint(is.ID)}, "return_to": {page}})
	assert.Equal(t, "https://git.example.com/", to)
	w, to := leads(url.Values{"code": {"1"}, "state": {state}})
	assert.Equal(t, page, to)
	session, _, _ := strings.Cut(w.Header().Get("Set-Cookie"), ";")
	assert.Contains(t, env.do(http.MethodGet, "/api/v2/whoami", http.Header{"Cookie": {session}}).Body.String(), `"login":"new"`)
}
