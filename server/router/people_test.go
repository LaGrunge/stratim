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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestServerLists: an admin of the server is told who and what is on it, without a secret,
// and nobody else is.
func TestServerLists(t *testing.T) {
	env := newBotRouterEnv(t)
	server.Config.Permissions.Admins, server.Config.Permissions.Open = permissions.NewAdmins([]string{"root", "was"}), true
	require.NoError(t, env.store.ForgeCreate(&model.Forge{Type: model.ForgeTypeGithub, URL: "https://forge.example"}))
	acme, far := &model.Org{Name: "acme"}, &model.Org{Name: "far", ForgeID: 1}
	require.NoError(t, env.store.OrgCreate(acme))
	require.NoError(t, env.store.OrgCreate(far))
	off := &model.Repo{UserID: env.owner.ID, ForgeRemoteID: "off", Owner: "acme", Name: "off", FullName: "acme/off", OrgID: acme.ID}
	require.NoError(t, env.store.CreateRepo(off))
	require.NoError(t, env.store.RepoForgeChecked(env.mine.ID, model.ForgeCheck{State: model.ForgeNoAccess, Reason: "The forge refused.", CheckedAt: 60}, nil))
	env.owner.AccessToken = "SECRET"
	require.NoError(t, env.store.UpdateUserCols(env.owner, "access_token"))
	bot := http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}
	root, was := env.person(t, "root", true, nil), env.person(t, "was", false, nil)
	server.Config.Permissions.Admins.Revoke(was)

	paths := []string{
		"/api/v2/users", fmt.Sprintf("/api/v2/users/%d/contents", env.owner.ID),
		"/api/v2/server/orgs", "/api/v2/server/repos", fmt.Sprintf("/api/v2/orgs/%d/contents", acme.ID),
	}
	auth := personalAuth(t, root)
	for _, path := range paths {
		w := env.do(http.MethodGet, path, auth)
		assert.Equal(t, http.StatusOK, w.Code, path)
		assert.NotContains(t, w.Body.String(), "SECRET")
		assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, personalAuth(t, was)).Code, path)
		assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, nil).Code, path)
		assert.NotEqual(t, http.StatusOK, env.do(http.MethodGet, path, bot).Code, "not with a bot token: %s", path)
	}
	for _, path := range []string{"/api/v2/users/999/contents", "/api/v2/orgs/999/contents"} {
		assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, path, auth).Code)
	}

	users := tell[view.UserList](t, env, paths[0], auth)
	assert.True(t, users.Open)
	assert.Equal(t, []view.ForgeName{{ID: 1, Name: "forge.example"}}, users.Forges)
	require.Len(t, users.Items, 3)
	assert.Equal(t, view.UserRow{ID: env.owner.ID, Login: "owner", ForgeID: env.owner.ForgeID, ForgeRemoteID: "1", SignedIn: true, Repos: 2, Refused: 1, Tokens: 1}, users.Items[0])
	assert.Equal(t, []bool{true, true, false}, []bool{users.Items[1].Admin, users.Items[1].AdminByConfig, users.Items[1].AdminAgain})
	assert.Equal(t, []bool{false, true, true}, []bool{users.Items[2].Admin, users.Items[2].AdminByConfig, users.Items[2].AdminAgain})

	contents := tell[view.UserContents](t, env, paths[1], auth)
	assert.Equal(t, []view.ActingRepo{
		{ID: env.mine.ID, FullName: "owner/mine", State: model.ForgeNoAccess},
		{ID: env.other.ID, FullName: "owner/other", State: model.ForgeUnchecked},
	}, contents.Repos)
	assert.EqualValues(t, 1, contents.Tokens)

	assert.Equal(t, []view.ServerOrg{
		{ID: acme.ID, Name: "acme", ReposOff: 1}, {ID: far.ID, Name: "far", Forge: "forge.example", ForgeID: 1, OtherForge: true},
	}, tell[view.ServerOrgList](t, env, paths[2], auth).Items)
	// the settings of that open too
	assert.Equal(t, http.StatusOK, env.do(http.MethodGet, fmt.Sprintf("/api/v2/orgs/%d/settings", far.ID), auth).Code)
	repos := tell[view.ServerRepoList](t, env, paths[3], auth).Items
	require.Len(t, repos, 3)
	assert.Equal(t, view.ServerRepo{ID: off.ID, FullName: "acme/off", ForgeID: off.ForgeID}, repos[0])
	assert.Equal(t, view.ServerRepo{ID: env.mine.ID, FullName: "owner/mine", ForgeID: env.mine.ForgeID, Active: true, ActsAsID: env.owner.ID, Forge: &view.RepoForge{
		State: model.ForgeNoAccess, Reason: "The forge refused.", CheckedAt: "1970-01-01T00:01:00Z", ActsAs: "owner",
	}}, repos[1])
	assert.Equal(t, view.OrgContents{Name: "acme", Repos: 1, Unfinished: []view.UnfinishedPipeline{}}, tell[view.OrgContents](t, env, paths[4], auth))
	running := &model.Pipeline{RepoID: off.ID, Status: model.StatusRunning}
	require.NoError(t, env.store.CreatePipeline(running))
	assert.Equal(t, []view.UnfinishedPipeline{{ID: running.ID, Number: running.Number, Repo: "off"}}, tell[view.OrgContents](t, env, paths[4], auth).Unfinished)
}

// TestHandOver: a repo is handed over by an admin of the server alone, and to one whom the
// forge tells to administer it.
func TestHandOver(t *testing.T) {
	env := newBotRouterEnv(t)
	root := env.person(t, "root", true, nil)
	to := env.person(t, "bob", false, nil)
	path := fmt.Sprintf("/api/v2/repos/%d/acts-as", env.mine.ID)
	body := func(user *model.User) string { return fmt.Sprintf(`{"user_id":%d}`, user.ID) }
	put := func(body string) (int, string) {
		w := env.doBody(http.MethodPut, path, body, personalAuth(t, root))
		return w.Code, w.Body.String()
	}
	acts := func() int64 {
		repo, err := env.store.GetRepo(env.mine.ID)
		require.NoError(t, err)
		return repo.UserID
	}
	code, says := put(body(to))
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, says, "has not signed in here yet")

	far := &model.User{Login: "far", ForgeID: env.mine.ForgeID + 1, ForgeRemoteID: "far", Hash: "far", AccessToken: "x"}
	require.NoError(t, env.store.CreateUser(far))
	code, says = put(body(far))
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, says, "far is of another forge than owner/mine")

	to.AccessToken = "x"
	require.NoError(t, env.store.UpdateUserCols(to, "access_token"))
	var told *model.Repo
	var fails error
	env.forge(t).EXPECT().Repo(mock.Anything, mock.Anything, env.mine.ForgeRemoteID, "owner", "mine").
		RunAndReturn(func(_ context.Context, u *model.User, _ model.ForgeRemoteID, _, _ string) (*model.Repo, error) {
			assert.Equal(t, "bob", u.Login, "with the access of the new one")
			return told, fails
		})
	is := func(remote model.ForgeRemoteID, admin bool) *model.Repo {
		return &model.Repo{ForgeRemoteID: remote, Perm: &model.Perm{Pull: true, Push: true, Admin: admin}}
	}
	for _, test := range []struct {
		told  *model.Repo
		fails error
		code  int
		says  string
	}{
		{nil, forge_types.ErrRepoNotFound, http.StatusConflict, "does not show owner/mine to bob"},
		{nil, forge_types.ErrRepoDenied, http.StatusConflict, "does not show owner/mine to bob"},
		{nil, forge_types.ErrTokenRefused, http.StatusConflict, "sign in here again"},
		{nil, forge_types.ErrRateLimited, http.StatusServiceUnavailable, "no more calls of bob"},
		{nil, errors.New("private-cause"), http.StatusServiceUnavailable, "does not tell now"},
		{is(env.mine.ForgeRemoteID, false), nil, http.StatusConflict, "bob does not administer owner/mine"},
		{&model.Repo{ForgeRemoteID: env.mine.ForgeRemoteID}, nil, http.StatusConflict, "bob does not administer owner/mine"},
		{is("another", true), nil, http.StatusConflict, "another repository"},
	} {
		told, fails = test.told, test.fails
		code, says := put(body(to))
		assert.Equal(t, test.code, code, says)
		assert.Contains(t, says, test.says)
		assert.NotContains(t, says, "private-cause")
		assert.Equal(t, env.owner.ID, acts())
	}

	told, fails = is(env.mine.ForgeRemoteID, true), nil
	bot := http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}
	assert.Equal(t, http.StatusForbidden, env.doBody(http.MethodPut, path, body(to), personalAuth(t, to)).Code)
	assert.Equal(t, http.StatusUnauthorized, env.doBody(http.MethodPut, path, body(to), nil).Code)
	assert.NotEqual(t, http.StatusNoContent, env.doBody(http.MethodPut, path, body(to), bot).Code)
	for _, bad := range []string{`{"user_id":999}`, `{"user":1}`, ``} {
		code, _ := put(bad)
		assert.Equal(t, http.StatusBadRequest, code, bad)
	}
	assert.Equal(t, env.owner.ID, acts())

	for range 2 { // the second changes nothing
		code, says = put(body(to))
		assert.Equal(t, http.StatusNoContent, code, says)
		assert.Equal(t, to.ID, acts())
	}
	log, err := env.store.SettingsLog(model.SettingsOf{Level: model.SettingsRepo, ID: env.mine.ID}, model.SettingsLogQuery{Keys: []string{model.SectionForge}, Limit: 10})
	require.NoError(t, err)
	require.Len(t, log, 1)
	assert.Equal(t, "root", log[0].Login)
	perm, err := env.store.PermFind(to, env.mine)
	require.NoError(t, err)
	assert.True(t, perm.Admin)
	assert.WithinDuration(t, time.Now(), time.Unix(perm.Synced, 0), time.Minute)
}
