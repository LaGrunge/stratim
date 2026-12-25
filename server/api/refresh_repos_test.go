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

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// TestRefreshReposTurnedOff: the rights on a repo that is turned off are kept,
// for its admins to find it and turn it on again.
func TestRefreshReposTurnedOff(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u", Hash: "h"}
	require.NoError(t, s.CreateUser(user))
	off := &model.Repo{UserID: user.ID, ForgeRemoteID: "off", Owner: "me", Name: "off", FullName: "me/off"}
	require.NoError(t, s.CreateRepo(off))

	forge := forge_mocks.NewMockForge(t)
	forge.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return([]*model.Repo{
		{ForgeRemoteID: "off", Perm: &model.Perm{Pull: true, Admin: true}}, {ForgeRemoteID: "never on", Perm: &model.Perm{Pull: true}},
	}, nil).Once()
	forge.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Once() // the next page
	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(forge, nil)
	orig := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = orig })
	server.Config.Services.Manager = manager

	tc := newTestContext(t, s)
	withUser(user)(tc)
	RefreshRepos(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Recorder.Code)
	perm, err := s.PermFind(user, off)
	require.NoError(t, err)
	assert.True(t, perm.Admin)
	assert.NotZero(t, perm.Synced)
}

// TestForgeReposTellBothNames: a repo the forge calls otherwise than it is called here is
// told with both names.
func TestForgeReposTellBothNames(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "me", ForgeID: 1, ForgeRemoteID: "u", Hash: "h"}
	require.NoError(t, s.CreateUser(user))
	var told []*model.Repo
	for _, name := range []string{"same", "old"} {
		repo := &model.Repo{ForgeID: 1, UserID: user.ID, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "me", Name: name, FullName: "me/" + name}
		require.NoError(t, s.CreateRepo(repo))
		admin := model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true, Push: true, Admin: true}
		require.NoError(t, s.PermUpsert(&admin))
		told = append(told, &model.Repo{ForgeRemoteID: repo.ForgeRemoteID, Owner: "me", Name: name, FullName: "me/" + name, Perm: &admin})
	}
	told[1].Name, told[1].FullName = "new", "me/new"

	f := forge_mocks.NewMockForge(t)
	f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(told, nil).Once()
	f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil)
	orig := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = orig })
	server.Config.Services.Manager = manager
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(nil)

	tc := newTestContext(t, s)
	withUser(user)(tc)
	tc.Ctx.Request = httptest.NewRequest(http.MethodGet, "/user/repos?all=true", nil)
	GetRepos(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Recorder.Code)
	var list []struct {
		FullName string `json:"full_name"`
		KnownAs  string `json:"known_as"`
	}
	require.NoError(t, json.Unmarshal(tc.Recorder.Body.Bytes(), &list))
	names := make(map[string]string)
	for _, r := range list {
		names[r.FullName] = r.KnownAs
	}
	assert.Equal(t, map[string]string{"me/same": "", "me/new": "me/old"}, names)
}

// syncEnv has the user sync their repos, which the forge tells as repos does, a
// page after the other.
func syncEnv(t *testing.T, repos func(page int) []*model.Repo) (store.Store, *model.User, func()) {
	t.Helper()
	s := newTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u", Hash: "h"}
	require.NoError(t, s.CreateUser(user))
	f := forge_mocks.NewMockForge(t)
	f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *model.User, p *model.ListOptions) ([]*model.Repo, error) {
			return repos(p.Page), nil
		})
	return s, user, func() {
		tc := newTestContext(t, s)
		require.NoError(t, updateRepoPermissions(tc.Ctx, user, s, f, user.ForgeID))
	}
}

func repoNamed(t *testing.T, s store.Store, name string) *model.Repo {
	t.Helper()
	r := &model.Repo{UserID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "me", Name: name, FullName: "me/" + name}
	require.NoError(t, s.CreateRepo(r))
	return r
}

// TestSyncIsOfWhenItAsked: a sync is told by the forge as it began. What was told
// since stays, and so does a repo turned on since; the time told is that.
func TestSyncIsOfWhenItAsked(t *testing.T) {
	var s store.Store
	var user *model.User
	var sync func()
	var mine, newer, since *model.Repo
	began := time.Now().Unix()
	later := began + 60
	s, user, sync = syncEnv(t, func(page int) []*model.Repo {
		if page > 1 {
			return nil
		}
		// while the forge answers
		since = repoNamed(t, s, "since")
		require.NoError(t, s.PermUpsert(&model.Perm{UserID: 1, RepoID: since.ID, Pull: true, Admin: true, Synced: later}))
		require.NoError(t, s.PermUpsert(&model.Perm{UserID: 1, RepoID: newer.ID, Synced: later}))
		time.Sleep(1100 * time.Millisecond)
		return []*model.Repo{
			{ForgeRemoteID: "mine", Perm: &model.Perm{Pull: true}}, {ForgeRemoteID: "newer", Perm: &model.Perm{Pull: true, Push: true}},
		}
	})
	mine, newer = repoNamed(t, s, "mine"), repoNamed(t, s, "newer")
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: 1, RepoID: newer.ID, Pull: true, Push: true, Synced: 1}))
	gone := repoNamed(t, s, "gone")
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: 1, RepoID: gone.ID, Pull: true, Synced: 1}))
	sync()

	perm, err := s.PermFind(user, mine)
	require.NoError(t, err)
	assert.LessOrEqual(t, perm.Synced, began+1, "as it asked, not as it wrote")
	perm, err = s.PermFind(user, newer)
	require.NoError(t, err)
	assert.False(t, perm.Push, "told later")
	perm, err = s.PermFind(user, since)
	require.NoError(t, err)
	assert.True(t, perm.Admin)
	_, err = s.PermFind(user, gone)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// TestSyncDoesNotBringBack: a right a later sync took away is not brought back by
// one that asked before it.
func TestSyncDoesNotBringBack(t *testing.T) {
	var s store.Store
	var user *model.User
	var sync func()
	s, user, sync = syncEnv(t, func(page int) []*model.Repo {
		if page > 1 {
			return nil
		}
		require.NoError(t, s.PermPrune(1, nil, 1<<40))
		return []*model.Repo{{ForgeRemoteID: "mine", Perm: &model.Perm{Pull: true}}}
	})
	mine := repoNamed(t, s, "mine")
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: 1, RepoID: mine.ID, Pull: true, Synced: 1}))
	sync()
	_, err := s.PermFind(user, mine)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// TestReposToTurnOn: only who administers a repo at the forge is offered to turn it
// on, also again; one that is on is told to all who may push.
func TestReposToTurnOn(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u", Hash: "h"}
	require.NoError(t, s.CreateUser(user))
	var told []*model.Repo
	for name, is := range map[string]struct{ kept, active, admin bool }{
		"on": {kept: true, active: true}, "off": {kept: true}, "off-admin": {kept: true, admin: true}, "new": {}, "new-admin": {admin: true},
	} {
		perm := &model.Perm{Pull: true, Push: true, Admin: is.admin}
		told = append(told, &model.Repo{ForgeRemoteID: model.ForgeRemoteID(name), Owner: "me", Name: name, FullName: "me/" + name, Perm: perm})
		if is.kept {
			repo := repoNamed(t, s, name)
			repo.IsActive = is.active
			require.NoError(t, s.UpdateRepo(repo))
			require.NoError(t, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true, Push: true, Admin: is.admin, Synced: 1}))
		}
	}
	f := forge_mocks.NewMockForge(t)
	f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(told, nil).Once()
	f.EXPECT().Repos(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Once()
	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil)
	orig := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = orig })
	server.Config.Services.Manager = manager
	owners := server.Config.Permissions.OwnersAllowlist
	t.Cleanup(func() { server.Config.Permissions.OwnersAllowlist = owners })
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(nil)

	tc := newTestContext(t, s)
	withUser(user)(tc)
	tc.Ctx.Request = httptest.NewRequest(http.MethodGet, "/user/repos?all=true", nil)
	GetRepos(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Recorder.Code)
	var repos []model.Repo
	require.NoError(t, json.Unmarshal(tc.Recorder.Body.Bytes(), &repos))
	var names []string
	for _, repo := range repos {
		names = append(names, repo.Name)
	}
	assert.ElementsMatch(t, []string{"on", "off-admin", "new-admin"}, names)
}

// TestReadRepos: the events of the repos a user may read are streamed to them, not
// those of one the forge tells they have no rights on.
func TestReadRepos(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u", Hash: "h"}
	require.NoError(t, s.CreateUser(user))
	for name, is := range map[string]struct{ active, pull, public bool }{
		"mine": {active: true, pull: true}, "denied": {active: true}, "off": {pull: true}, "public": {active: true, public: true},
	} {
		repo := repoNamed(t, s, name)
		repo.IsActive, repo.ForgeVisibility = is.active, model.VisibilityPrivate
		if is.public {
			repo.ForgeVisibility = model.VisibilityPublic
		}
		require.NoError(t, s.UpdateRepo(repo))
		require.NoError(t, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: is.pull, Synced: 1}))
	}
	repos, err := readRepos(s, user)
	require.NoError(t, err)
	var names []string
	for _, repo := range repos {
		names = append(names, repo.Name)
	}
	assert.Equal(t, []string{"mine", "public"}, names)
}
