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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/cache"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	queue_mocks "go.woodpecker-ci.org/woodpecker/v3/server/queue/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/registry"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

// tell gets the path and decodes what it tells.
func tell[T any](t *testing.T, env *botRouterEnv, path string, header http.Header) T {
	t.Helper()
	w := env.do(http.MethodGet, path, header)
	require.Equal(t, http.StatusOK, w.Code, "%s: %s", path, w.Body)
	var got T
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	return got
}

// person makes a user, with the permission on mine if one is given.
func (env *botRouterEnv) person(t *testing.T, name string, admin bool, perm *model.Perm) *model.User {
	t.Helper()
	user := &model.User{Login: name, ForgeRemoteID: model.ForgeRemoteID("of-" + name), Hash: "hash-" + name, Admin: admin, Expiry: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, env.store.CreateUser(user))
	if perm != nil {
		perm.UserID, perm.RepoID = user.ID, env.mine.ID
		require.NoError(t, env.store.PermUpsert(perm))
	}
	return user
}

// forge has the server ask the forge given.
func (env *botRouterEnv) forge(t *testing.T) *forge_mocks.MockForge {
	t.Helper()
	f := forge_mocks.NewMockForge(t)
	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil).Maybe()
	manager.EXPECT().ForgeFromRepo(mock.Anything).Return(f, nil).Maybe()
	server.Config.Services.Manager = manager
	return f
}

func TestWhoami(t *testing.T) {
	env := newBotRouterEnv(t)
	admin := env.person(t, "root", true, nil)

	who := tell[api.Whoami](t, env, "/api/v2/whoami", personalAuth(t, admin))
	assert.Equal(t, api.WhoamiUser{ID: admin.ID, Login: "root", Admin: true, OrgID: admin.OrgID}, who.User)
	assert.NotZero(t, who.User.OrgID)
	assert.Equal(t, api.WhoamiToken{Kind: "personal"}, who.Token, "it does not end")

	ends := time.Now().Add(time.Hour).Truncate(time.Second)
	session := token.New(token.SessToken)
	session.Set("user-id", strconv.FormatInt(env.owner.ID, 10))
	signed, err := session.SignExpires(env.owner.Hash, ends.Unix())
	require.NoError(t, err)
	who = tell[api.Whoami](t, env, "/api/v2/whoami", http.Header{"Cookie": {"user_sess=" + signed}})
	assert.False(t, who.User.Admin)
	assert.Equal(t, api.WhoamiToken{Kind: "session", ExpiresAt: ends.UTC().Format(time.RFC3339)}, who.Token)

	env.owner.Admin = true
	require.NoError(t, env.store.UpdateUser(env.owner))
	who = tell[api.Whoami](t, env, "/api/v2/whoami", http.Header{bottoken.Header: {env.token(t, allScopes[:1], env.mine.ID)}})
	assert.False(t, who.User.Admin, "a bot token of an admin is none")
	require.NotNil(t, who.Bot)
	assert.Equal(t, api.WhoamiToken{Kind: "bot", Scopes: []string{"read"}, ExpiresAt: who.Token.ExpiresAt}, who.Token)
	assert.NotEmpty(t, who.Token.ExpiresAt)
}

// TestRepoRightsAreThoseGuarded: what a user is told they may do is what the
// routes let them do; one who may not read the repo is told nothing of it.
func TestRepoRightsAreThoseGuarded(t *testing.T) {
	env := newBotRouterEnv(t)
	now := time.Now().Unix()
	env.mine.IsActive, env.mine.OrgID = false, 7
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	storetest.SetSettings(t, env.store, env.mine, model.TimeoutMinutes.Patch(90))
	byID, byName := fmt.Sprintf("/api/v2/repos?repo=%d", env.mine.ID), "/api/v2/repos?repo=owner/mine"
	v1, settings := fmt.Sprintf("/api/repos/%d", env.mine.ID), fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID)

	for name, has := range map[string]*model.Perm{
		"never told": nil,
		"stranger":   {Synced: now},
		"reader":     {Synced: now, Pull: true},
		"writer":     {Synced: now, Pull: true, Push: true},
		"repo admin": {Synced: now, Pull: true, Push: true, Admin: true},
		"root":       nil,
	} {
		t.Run(name, func(t *testing.T) {
			if name == "never told" {
				env.forge(t).EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("not found")).Maybe()
			}
			auth := personalAuth(t, env.person(t, name, name == "root", has))
			var told view.RepoRights
			w := env.do(http.MethodGet, byName, auth)
			if w.Code == http.StatusOK {
				list := tell[view.RepoList](t, env, byID, auth)
				require.Len(t, list.Items, 1)
				is := list.Items[0]
				assert.False(t, is.Active, "told of a repo that is turned off too")
				assert.EqualValues(t, 90, is.TimeoutMinutes)
				assert.EqualValues(t, 7, is.OrgID)
				told = is.Rights
				assert.Equal(t, perm.Fresh, told.State)
				assert.Equal(t, has != nil, told.At != "")
			} else {
				assert.Equal(t, http.StatusNotFound, w.Code)
				assert.NotContains(t, w.Body.String(), "mine")
				unknown := env.do(http.MethodGet, "/api/v2/repos?repo=owner/none", auth)
				assert.Equal(t, unknown.Body.String(), w.Body.String(), "as one there is not")
			}
			assert.Equal(t, told.Pull, env.do(http.MethodGet, v1, auth).Code == http.StatusOK, "pull")
			assert.Equal(t, told.Push, env.do(http.MethodGet, v1+"/cron", auth).Code == http.StatusOK, "push")
			assert.Equal(t, told.Admin, env.doBody(http.MethodPatch, settings, `{"settings":{}}`, auth).Code == http.StatusOK, "admin")
			assert.Empty(t, tell[view.RepoList](t, env, "/api/v2/repos", auth).Items, "turned off, it is not listed")
		})
	}
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, byID, nil).Code)

	// a bot token tells what the token may do, and nothing of another repo
	rights := func(scopes []model.BotScope) view.RepoRights {
		return tell[view.RepoList](t, env, byID, http.Header{bottoken.Header: {env.token(t, scopes, env.mine.ID)}}).Items[0].Rights
	}
	assert.False(t, rights(allScopes[:1]).Push)
	assert.True(t, rights(allScopes).Push)
	w := env.do(http.MethodGet, fmt.Sprintf("/api/v2/repos?repo=%d", env.other.ID), http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}})
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// TestRepoRightsRenewed: rights that are not fresh are told at once as they are
// known, and asked of the forge beside the answer, once.
func TestRepoRightsRenewed(t *testing.T) {
	env := newBotRouterEnv(t)
	env.mine.ForgeVisibility = model.VisibilityPublic
	require.NoError(t, env.store.UpdateRepo(env.mine))
	old := time.Now().Add(-3 * time.Hour)
	stale := personalAuth(t, env.person(t, "stale", false, &model.Perm{Synced: old.Unix(), Pull: true}))
	unknown := personalAuth(t, env.person(t, "unknown", false, nil))
	path := "/api/v2/repos?repo=owner/mine"

	answer := make(chan struct{})
	env.forge(t).EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, "owner", "mine").
		RunAndReturn(func(ctx context.Context, _ *model.User, _ model.ForgeRemoteID, _, _ string) (*model.Repo, error) {
			<-answer
			return &model.Repo{Perm: &model.Perm{Pull: true, Push: true, Admin: true}}, ctx.Err()
		}).Twice()

	assert.Equal(t, perm.Stale, tell[view.RepoList](t, env, "/api/v2/repos", stale).Items[0].Rights.State, "the list renews none")
	for range 2 {
		assert.Equal(t, view.RepoRights{Pull: true, State: perm.Stale, At: old.UTC().Format(time.RFC3339)},
			tell[view.RepoList](t, env, path, stale).Items[0].Rights)
		assert.Equal(t, view.RepoRights{Pull: true, State: perm.Unknown},
			tell[view.RepoList](t, env, path, unknown).Items[0].Rights)
	}
	close(answer)
	for _, auth := range []http.Header{stale, unknown} {
		require.EventuallyWithT(t, func(t *assert.CollectT) {
			rights := tellNow(env, path, auth)
			assert.True(t, rights.Admin)
			assert.Equal(t, perm.Fresh, rights.State)
		}, 5*time.Second, 5*time.Millisecond)
	}
}

// TestRepoRightsGivenLater: somebody given access to a repo after they logged in
// finds it once the forge told so, which their asking for it has done. Until then,
// and for whoever it is not told of, it is as one there is not.
func TestRepoRightsGivenLater(t *testing.T) {
	env := newBotRouterEnv(t)
	given, stranger := env.person(t, "given", false, nil), env.person(t, "stranger", false, nil)
	strangerAsked := make(chan struct{})
	asked := make(chan struct{}, 2)
	env.forge(t).EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, "owner", "mine").
		RunAndReturn(func(_ context.Context, u *model.User, _ model.ForgeRemoteID, _, _ string) (*model.Repo, error) {
			asked <- struct{}{}
			if u.ID != given.ID {
				close(strangerAsked)
				return nil, errors.New("not found")
			}
			return &model.Repo{Perm: &model.Perm{Pull: true}}, nil
		}).Twice()
	path := "/api/v2/repos?repo=owner/mine"
	for _, user := range []*model.User{given, stranger} {
		auth := personalAuth(t, user)
		w := env.do(http.MethodGet, path, auth)
		assert.Equal(t, http.StatusNotFound, w.Code)
		assert.Equal(t, env.do(http.MethodGet, "/api/v2/repos?repo=owner/none", auth).Body.String(), w.Body.String())
	}
	auth := personalAuth(t, given)
	require.EventuallyWithT(t, func(t *assert.CollectT) { assert.True(t, tellNow(env, path, auth).Pull) }, 5*time.Second, 5*time.Millisecond)
	// the forge is asked beside the answers, of each user on their own
	select {
	case <-strangerAsked:
	case <-time.After(5 * time.Second):
		t.Fatal("the forge is not asked about the stranger")
	}
	for range 2 {
		select {
		case <-asked:
		case <-time.After(5 * time.Second):
			require.Fail(t, "the forge was not asked for both")
		}
	}
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, path, personalAuth(t, stranger)).Code)

	// nobody asks the forge for a bot token
	env.owner.Admin = false
	require.NoError(t, env.store.PermPrune(env.owner.ID, nil, 1<<40))
	w := env.do(http.MethodGet, path, http.Header{bottoken.Header: {env.token(t, allScopes)}})
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func tellNow(env *botRouterEnv, path string, auth http.Header) view.RepoRights {
	var list view.RepoList
	_ = json.Unmarshal(env.do(http.MethodGet, path, auth).Body.Bytes(), &list)
	if len(list.Items) == 0 {
		return view.RepoRights{}
	}
	return list.Items[0].Rights
}

// TestOrgsRenewed: what the forge told a while ago of an organization is told as
// that, and asked again beside the answer; for a bot token nothing is asked.
func TestOrgsRenewed(t *testing.T) {
	env := newBotRouterEnv(t)
	acme := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(acme))
	env.mine.OrgID = acme.ID
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	auth := personalAuth(t, env.person(t, "member", false, &model.Perm{Pull: true, Synced: time.Now().Unix()}))
	old := time.Now().Add(-time.Hour)
	server.Config.Services.Membership = agedMembership{cache.NewMembershipService(), old}
	asked := make(chan struct{})
	env.forge(t).EXPECT().OrgMembership(mock.Anything, mock.Anything, "acme").
		RunAndReturn(func(context.Context, *model.User, string) (*model.OrgPerm, error) {
			close(asked)
			return &model.OrgPerm{Member: true}, nil
		}).Once()

	list := tell[view.OrgViewList](t, env, "/api/v2/orgs", auth)
	require.Len(t, list.Items, 2)
	assert.Equal(t, view.OrgRights{Admin: true, State: perm.Stale, At: old.UTC().Format(time.RFC3339)}, list.Items[1].Rights)
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the forge is not asked")
	}
}

// agedMembership tells of every user that they administer every organization, as the
// forge told at a time since when it is to be asked again.
type agedMembership struct {
	cache.MembershipService
	at time.Time
}

func (m agedMembership) Known(*model.User, string) (*model.OrgPerm, time.Time, bool) {
	return &model.OrgPerm{Member: true, Admin: true}, m.at, false
}

// TestReposAsked: how many repos may be asked for, and by what.
func TestReposAsked(t *testing.T) {
	env := newBotRouterEnv(t)
	auth := personalAuth(t, env.owner)
	ids := func(n int, id func(i int) int64) string {
		var list []string
		for i := range n {
			list = append(list, strconv.FormatInt(id(i), 10))
		}
		return "/api/v2/repos?repo=" + strings.Join(list, ",")
	}
	others := func(i int) int64 { return env.mine.ID + int64(i) }
	same := func(int) int64 { return env.mine.ID }
	assert.Len(t, tell[view.RepoList](t, env, ids(21, same), auth).Items, 1, "one repo, however often")
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, ids(20, others), auth).Code, "of those there are not")
	for _, path := range []string{ids(21, others), "/api/v2/repos?repo=", "/api/v2/repos?repo=,", "/api/v2/repos?repo=%20&repo="} {
		w := env.do(http.MethodGet, path, auth)
		assert.Equal(t, http.StatusBadRequest, w.Code, path)
		assert.Contains(t, w.Body.String(), `"param":"repo"`, path)
	}
}

// TestReposOfOneName: of the repos with one name on several forges, the one the
// user may read is meant, whichever came first, by one name and by more.
func TestReposOfOneName(t *testing.T) {
	env := newBotRouterEnv(t)
	double := &model.Repo{ForgeID: 7, UserID: 99, ForgeRemoteID: "double", Owner: "owner", Name: "mine", FullName: "owner/mine", IsActive: true, ForgeVisibility: model.VisibilityPrivate}
	require.NoError(t, env.store.CreateRepo(double))
	now := time.Now().Unix()
	of := env.person(t, "of mine", false, &model.Perm{Pull: true, Synced: now})
	ofDouble := env.person(t, "of double", false, nil)
	ofDouble.ForgeID = 7
	require.NoError(t, env.store.UpdateUser(ofDouble))
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: ofDouble.ID, RepoID: double.ID, Pull: true, Synced: now}))
	for _, path := range []string{"/api/v2/repos?repo=owner/mine", "/api/v2/repos?repo=Owner/Mine,owner/mine"} {
		for user, want := range map[*model.User]int64{of: env.mine.ID, ofDouble: double.ID} {
			list := tell[view.RepoList](t, env, path, personalAuth(t, user))
			require.Len(t, list.Items, 1)
			assert.Equal(t, want, list.Items[0].ID, user.Login)
		}
		// both: that of their own forge
		require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: ofDouble.ID, RepoID: env.mine.ID, Pull: true, Synced: now}))
		assert.Equal(t, double.ID, tell[view.RepoList](t, env, path, personalAuth(t, ofDouble)).Items[0].ID)
		require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: ofDouble.ID, RepoID: env.mine.ID, Synced: now}))
	}
}

// TestOrgs: a user is told of their own organization, and of those they are a
// member of; what they are told they administer is what they may change.
func TestOrgs(t *testing.T) {
	env := newBotRouterEnv(t)
	server.Config.Services.Membership = cache.NewMembershipService()
	acme, hidden := &model.Org{Name: "acme"}, &model.Org{Name: "hidden"}
	require.NoError(t, env.store.OrgCreate(acme))
	require.NoError(t, env.store.OrgCreate(hidden))
	env.mine.OrgID, env.other.OrgID = acme.ID, hidden.ID
	storetest.SetPlace(t, env.store, env.mine)
	storetest.SetPlace(t, env.store, env.other)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	require.NoError(t, env.store.UpdateRepo(env.other))
	perms := map[string]*model.OrgPerm{
		"member": {Member: true}, "org admin": {Member: true, Admin: true}, "collaborator": {},
	}
	env.forge(t).EXPECT().OrgMembership(mock.Anything, mock.Anything, "acme").
		RunAndReturn(func(_ context.Context, u *model.User, _ string) (*model.OrgPerm, error) { return perms[u.Login], nil }).Times(len(perms))

	for name, is := range perms {
		t.Run(name, func(t *testing.T) {
			user := env.person(t, name, false, &model.Perm{Pull: true, Synced: time.Now().Unix()})
			auth := personalAuth(t, user)
			own := view.OrgView{ID: user.OrgID, Name: name, Personal: true, Rights: view.OrgRights{Admin: true, State: perm.Fresh}}
			list := tell[view.OrgViewList](t, env, "/api/v2/orgs", auth)
			assert.Equal(t, []view.OrgView{own, {ID: acme.ID, Name: "acme", Rights: view.OrgRights{State: perm.Unknown}}}, list.Items,
				"before the forge is asked")

			require.EventuallyWithT(t, func(t *assert.CollectT) {
				_ = json.Unmarshal(env.do(http.MethodGet, "/api/v2/orgs", auth).Body.Bytes(), &list)
				for _, org := range list.Items {
					assert.Equal(t, perm.Fresh, org.Rights.State)
				}
			}, 5*time.Second, 5*time.Millisecond)
			assert.Equal(t, own, list.Items[0])
			code := env.doBody(http.MethodPatch, fmt.Sprintf("/api/v2/orgs/%d/settings", acme.ID), `{"settings":{}}`, auth).Code
			if !is.Member {
				assert.Len(t, list.Items, 1, "not a member")
				assert.Equal(t, http.StatusNotFound, code)
				return
			}
			require.Len(t, list.Items, 2)
			assert.NotEmpty(t, list.Items[1].Rights.At)
			assert.Equal(t, is.Admin, list.Items[1].Rights.Admin)
			assert.Equal(t, is.Admin, code == http.StatusOK)
		})
	}

	// a server admin administers those of their repos too, and nobody is asked
	auth := personalAuth(t, env.person(t, "root", true, &model.Perm{Pull: true}))
	queries := datastore.CountQueries(t, env.store)
	list := tell[view.OrgViewList](t, env, "/api/v2/orgs", auth)
	require.Len(t, list.Items, 2)
	assert.Equal(t, view.OrgRights{Admin: true, State: perm.Fresh}, list.Items[1].Rights)
	assert.Len(t, queries.Take(), 2, "the user, and the organizations")

	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, "/api/v2/orgs", nil).Code)
}

// TestSettingsSchema: the schema is the same for everybody, and who it says sees
// and changes what is in a section at a level is who the routes let.
func TestSettingsSchema(t *testing.T) {
	const path = "/api/v2/settings/schema"
	for _, orgAgents := range []bool{true, false} {
		t.Run(fmt.Sprintf("agents of organizations %t", orgAgents), func(t *testing.T) {
			orig := server.Config.Agent.DisableUserRegisteredAgentRegistration
			t.Cleanup(func() { server.Config.Agent.DisableUserRegisteredAgentRegistration = orig })
			server.Config.Agent.DisableUserRegisteredAgentRegistration = !orgAgents
			env := newBotRouterEnv(t)
			q := queue_mocks.NewMockQueue(t)
			q.EXPECT().Line().Return(new(queue.Line)).Maybe()
			q.EXPECT().Pause().Return().Maybe()
			q.EXPECT().Info(mock.Anything).Return(queue.InfoT{}).Maybe()
			server.Config.Services.Scheduler = scheduler.NewScheduler(q)
			server.Config.Permissions.Admins = permissions.NewAdmins(nil)
			env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })
			env.mine.IsActive = true
			acme := &model.Org{Name: "acme"}
			require.NoError(t, env.store.OrgCreate(acme))
			env.mine.OrgID = acme.ID
			storetest.SetPlace(t, env.store, env.mine)
			require.NoError(t, env.store.UpdateRepo(env.mine))
			server.Config.Services.Membership = cache.NewMembershipService()
			members := map[string]*model.OrgPerm{"repo admin": {Member: true, Admin: true}, "writer": {Member: true}}
			f := env.forge(t)
			f.EXPECT().OrgMembership(mock.Anything, mock.Anything, mock.Anything).
				RunAndReturn(func(_ context.Context, u *model.User, _ string) (*model.OrgPerm, error) { return members[u.Login], nil }).Maybe()
			manager, ok := server.Config.Services.Manager.(*manager_mocks.MockManager)
			require.True(t, ok)
			manager.EXPECT().SecretService().Return(secret.NewDB(env.store)).Maybe()
			manager.EXPECT().SecretService().Return(secret.NewDB(env.store)).Maybe()
			manager.EXPECT().RegistryService().Return(registry.NewDB(env.store)).Maybe()
			manager.EXPECT().RegistryService().Return(registry.NewDB(env.store)).Maybe()

			now := time.Now().Unix()
			people := []struct {
				user *model.User
				// at a repo, its organization and the server; "" sees nothing
				rights map[model.SettingsLevel]model.SettingRight
			}{
				{
					env.person(t, "stranger", false, &model.Perm{Synced: now}),
					map[model.SettingsLevel]model.SettingRight{model.SettingsServer: model.SettingForReaders},
				},
				{
					env.person(t, "reader", false, &model.Perm{Synced: now, Pull: true}),
					map[model.SettingsLevel]model.SettingRight{model.SettingsRepo: model.SettingForReaders, model.SettingsServer: model.SettingForReaders},
				},
				{
					env.person(t, "writer", false, &model.Perm{Synced: now, Pull: true, Push: true}),
					map[model.SettingsLevel]model.SettingRight{model.SettingsRepo: model.SettingForPushers, model.SettingsOrg: model.SettingForReaders, model.SettingsServer: model.SettingForReaders},
				},
				{
					env.person(t, "repo admin", false, &model.Perm{Synced: now, Pull: true, Push: true, Admin: true}),
					map[model.SettingsLevel]model.SettingRight{model.SettingsRepo: model.SettingForAdmins, model.SettingsOrg: model.SettingForAdmins, model.SettingsServer: model.SettingForReaders},
				},
				{
					env.person(t, "root", true, nil),
					map[model.SettingsLevel]model.SettingRight{model.SettingsRepo: model.SettingForServerAdmins, model.SettingsOrg: model.SettingForServerAdmins, model.SettingsServer: model.SettingForServerAdmins},
				},
			}

			schema := tell[model.SettingsSchema](t, env, path, personalAuth(t, people[0].user))
			assert.Equal(t, schema, tell[model.SettingsSchema](t, env, path, personalAuth(t, people[4].user)))
			assert.Equal(t, schema, tell[model.SettingsSchema](t, env, path, http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}))
			allowed := func(method, path string, auth http.Header) bool {
				code := env.doBody(method, path, "{", auth).Code
				assert.Less(t, code, http.StatusInternalServerError, "%s %s", method, path)
				switch code {
				case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
					return false
				}
				return true
			}
			for _, section := range schema.Sections {
				for _, at := range section.Levels {
					for _, who := range people {
						right, some := who.rights[at.Level]
						if at.Level == model.SettingsYou {
							right, some = model.SettingForReaders, true
						}
						name := fmt.Sprintf("%s of %s, %q", section.Key, at.Level, right)
						auth := personalAuth(t, who.user)
						see, method, change := sectionRoutes(t, env, section.Key, at.Level, acme.ID, who.user)
						sees := allowed(http.MethodGet, see, auth)
						if i := slices.IndexFunc(schema.Settings, func(s model.SettingSpec) bool {
							return s.Section == section.Key && s.Sees(at.Level, model.SettingForServerAdmins)
						}); i >= 0 {
							sees = strings.Contains(env.do(http.MethodGet, see, auth).Body.String(), `"`+schema.Settings[i].Key+`"`)
						}
						assert.Equal(t, some && at.See.Within(right), sees, "see %s: %s", name, see)
						if at.Change == "" {
							assert.Empty(t, change, name)
							continue
						}
						if section.Key == "tokens" { // made in a web browser only
							auth = sessionAuth(t, who.user)
						}
						assert.Equal(t, some && at.Change.Within(right), allowed(method, change, auth), "change %s: %s", name, change)
					}
				}
			}

			auth := personalAuth(t, people[0].user)
			w := env.do(http.MethodGet, path, auth)
			auth.Set("If-None-Match", w.Header().Get("ETag"))
			assert.Equal(t, http.StatusNotModified, env.do(http.MethodGet, path, auth).Code)
			assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, nil).Code)
		})
	}
}

// sectionRoutes are what a section of the settings at a level is read by, and changed by:
// nothing if there is nothing to change.
func sectionRoutes(t *testing.T, env *botRouterEnv, section string, level model.SettingsLevel, orgID int64, user *model.User) (see, method, change string) {
	t.Helper()
	repo, method := fmt.Sprint(env.mine.ID), http.MethodPost
	if level == model.SettingsYou {
		orgID = user.OrgID // each has an organization of their own
	}
	org := fmt.Sprint(orgID)
	switch section {
	case "pull-requests", "builds", "access", "extensions":
		of := "/api/v2/repos/" + repo + "/settings"
		if level == model.SettingsOrg {
			of = "/api/v2/orgs/" + org + "/settings"
		}
		return of, http.MethodPatch, of
	case "secrets", "registries":
		of := map[model.SettingsLevel]string{
			model.SettingsRepo: "/api/repos/" + repo, model.SettingsOrg: "/api/orgs/" + org, model.SettingsYou: "/api/orgs/" + org, model.SettingsServer: "/api",
		}[level] + "/" + section
		return of, method, of
	case "agents":
		if level == model.SettingsServer {
			return "/api/v2/agents", method, "/api/agents"
		}
		return "/api/v2/orgs/" + org + "/agents", method, "/api/orgs/" + org + "/agents"
	case "crons":
		return "/api/v2/repos/" + repo + "/crons", method, "/api/v2/repos/" + repo + "/crons"
	case "repository":
		return "/api/repos/" + repo, method, "/api/repos/" + repo + "/move"
	case "tokens":
		return "/api/v2/bot-tokens", method, "/api/v2/bot-tokens"
	case "queue":
		return "/api/v2/queue", method, "/api/queue/pause"
	case "users":
		return "/api/v2/users", method, "/api/users"
	case "organizations":
		// one may be deleted there: another each time
		gone := &model.Org{Name: fmt.Sprintf("gone-%s-%d", user.Login, time.Now().UnixNano())}
		require.NoError(t, env.store.OrgCreate(gone))
		return "/api/v2/server/orgs", http.MethodDelete, fmt.Sprintf("/api/orgs/%d", gone.ID)
	case "repositories":
		return "/api/v2/server/repos", http.MethodPut, "/api/v2/repos/" + repo + "/acts-as"
	case "forges":
		return "/api/v2/forges", method, "/api/forges"
	case "about":
		return "/api/v2/meta", "", ""
	}
	require.Fail(t, "tell here how the section is read and changed", section)
	return "", "", ""
}
