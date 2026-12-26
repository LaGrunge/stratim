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

package datastore

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// TestCreateUsersWithoutID: many who did not sign in yet may be of one forge, each found by
// the login, though all are added at once.
func TestCreateUsersWithoutID(t *testing.T) {
	store := NewTestStoreOfEnv(t)
	const many = 12
	var all sync.WaitGroup
	for i := range many {
		all.Go(func() {
			login := fmt.Sprint("u", i)
			assert.NoError(t, store.CreateUser(&model.User{Login: login, ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID([]string{"", "0"}[i%2]), Hash: login, Admin: i == 3}))
		})
	}
	all.Wait()
	for i := range many {
		is, err := store.GetUserByLogin(1, fmt.Sprint("u", i))
		require.NoError(t, err)
		assert.Equal(t, i == 3, is.Admin)
		assert.False(t, is.ForgeRemoteID.IsValid())
		is.Email = "new"
		require.NoError(t, store.UpdateUser(is), "none has the ID of another")
	}
	require.ErrorIs(t, store.CreateUser(&model.User{Login: "u1", ForgeID: 1, Hash: "other"}), types.ErrInsertDuplicateDetected)
	one, err := store.GetUserByLogin(1, "u2")
	require.NoError(t, err)
	one.ForgeRemoteID = "7"
	require.NoError(t, store.UpdateUserCols(one, "forge_remote_id"), "they sign in")
}

// TestLastAdminStays: of two admins who take the rights of each other, or delete each other,
// at once, one stays.
func TestLastAdminStays(t *testing.T) {
	store, _ := NewTestStoreOfEnv(t).(*storage)
	require.NoError(t, store.CreateUser(&model.User{Login: "added", ForgeID: 1, Hash: "added", Admin: true}), "who does not count")
	for i := range 10 {
		var admins []*model.User
		for _, name := range []string{"a", "b"} {
			login := fmt.Sprint(name, i)
			user := &model.User{Login: login, ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(login), Hash: login, Admin: true}
			require.NoError(t, store.CreateUser(user))
			admins = append(admins, user)
		}
		var both sync.WaitGroup
		errs := make([]error, len(admins))
		for n, user := range admins {
			both.Go(func() {
				if (i+n)%2 == 0 {
					errs[n] = store.DeleteUser(user, nil)
				} else {
					errs[n] = store.UpdateUserCols(&model.User{ID: user.ID}, "admin")
				}
			})
		}
		both.Wait()
		stays := 0
		if errs[0] == nil {
			stays = 1
		}
		require.NoError(t, errs[1-stays])
		require.ErrorIs(t, errs[stays], types.ErrLastAdmin)
		is, err := store.GetUser(admins[stays].ID)
		require.NoError(t, err)
		assert.True(t, is.Admin)
		require.NoError(t, store.CreateUser(&model.User{Login: fmt.Sprint("next", i), ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint("next", i)), Hash: fmt.Sprint("next", i), Admin: true}))
		require.NoError(t, store.DeleteUser(is, nil))
		next, err := store.GetUserByLogin(1, fmt.Sprint("next", i))
		require.NoError(t, err)
		_, err = store.engine.Exec("DELETE FROM users WHERE id = ?", next.ID)
		require.NoError(t, err)
	}
}

// TestOrgDeleteLeavesNothing: no table has a row of the organization any more, and those of
// others stay.
func TestOrgDeleteLeavesNothing(t *testing.T) {
	store, _ := NewTestStoreOfEnv(t).(*storage)
	one, other := &model.Org{Name: "one", ForgeID: 1}, &model.Org{Name: "other", ForgeID: 1}
	for _, org := range []*model.Org{one, other} {
		require.NoError(t, store.OrgCreate(org))
		require.NoError(t, store.SecretCreate(&model.Secret{OrgID: org.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}, model.ChangedBy{}))
		require.NoError(t, store.RegistryCreate(&model.Registry{OrgID: org.ID, Address: "r.example.com", Username: "u", Password: "p"}, model.ChangedBy{}))
		require.NoError(t, store.AgentCreate(&model.Agent{OrgID: org.ID, Name: "a", Token: org.Name}))
		require.NoError(t, store.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(org.Name), Owner: org.Name, Name: "r", FullName: org.Name + "/r", OrgID: org.ID}))
	}
	tables, err := store.engine.DBMetas()
	require.NoError(t, err)
	count := func(id int64) map[string]int64 {
		rows := make(map[string]int64)
		for _, table := range tables {
			if table.GetColumn("org_id") == nil {
				continue
			}
			n, err := store.engine.Table(table.Name).Where("org_id = ?", id).Count()
			require.NoError(t, err)
			if n > 0 {
				rows[table.Name] = n
			}
		}
		return rows
	}
	all := map[string]int64{"secrets": 1, "registries": 1, "agents": 1, "repos": 1}
	require.Equal(t, all, count(one.ID))
	require.NoError(t, store.OrgDelete(one.ID, orgRepoIDs(t, store, one.ID)))
	assert.Empty(t, count(one.ID))
	assert.Equal(t, all, count(other.ID))
}

func TestRepoCounts(t *testing.T) {
	store := NewTestStoreOfEnv(t)
	for i, of := range []struct {
		user, org int64
		active    bool
		state     model.ForgeState
	}{{1, 5, true, model.ForgeOK}, {1, 6, true, model.ForgeNoAccess}, {1, 5, false, model.ForgeNoAccess}, {2, 5, true, ""}} {
		name := fmt.Sprint("r", i)
		repo := &model.Repo{UserID: of.user, OrgID: of.org, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name, IsActive: of.active}
		require.NoError(t, store.CreateRepo(repo))
		require.NoError(t, store.RepoForgeChecked(repo.ID, model.ForgeCheck{State: of.state}, nil))
	}
	byUser, err := store.RepoCountsByUser()
	require.NoError(t, err)
	assert.Equal(t, map[int64]model.RepoCounts{1: {Active: 2, Refused: 1, Off: 1}, 2: {Active: 1}}, byUser)
	byOrg, err := store.RepoCountsByOrg()
	require.NoError(t, err)
	assert.Equal(t, map[int64]model.RepoCounts{5: {Active: 2, Off: 1}, 6: {Active: 1, Refused: 1}}, byOrg)
	acting, err := store.ReposActingAs(1)
	require.NoError(t, err)
	require.Len(t, acting, 2)
	assert.Equal(t, []any{"o/r0", model.ForgeOK, int64(5)}, []any{acting[0].FullName, acting[0].ForgeCheck.State, acting[0].OrgID})
}

// TestOrgLostWithUser: it is the one of the user alone, of which its contents are counted.
func TestOrgLostWithUser(t *testing.T) {
	store, closer := newTestStore(t, new(model.User), new(model.Org), new(model.Repo), new(model.Pipeline), new(model.Agent), new(model.Secret), new(model.Registry))
	t.Cleanup(closer)
	insert := func(beans ...any) {
		t.Helper()
		for _, bean := range beans {
			_, err := store.engine.Insert(bean)
			require.NoError(t, err)
		}
	}
	org := func(name string, remote model.ForgeRemoteID) *model.Org {
		o := &model.Org{Name: name, ForgeID: 1, ForgeRemoteID: remote, IsUser: true}
		require.NoError(t, store.OrgCreate(o))
		return o
	}
	user := func(login string, remote model.ForgeRemoteID, org int64) *model.User {
		u := &model.User{Login: login, ForgeID: 1, ForgeRemoteID: remote, Hash: login, OrgID: org}
		insert(u)
		return u
	}
	ann, other, shared, empty, used := org("ann", "1"), org("other", "9"), org("shared", "3"), org("empty", ""), org("used", "")
	insert(&model.Secret{OrgID: used.ID, Name: "s"})
	for _, test := range []struct {
		user *model.User
		lost *model.Org
	}{
		{user("ann", "1", ann.ID), ann},
		{user("bob", "2", other.ID), nil},
		{user("cid", "3", shared.ID), nil},
		{user("dan", "4", shared.ID), nil},
		{user("eve", "5", empty.ID), empty},
		{user("fay", "6", used.ID), nil},
		{user("gus", "7", 0), nil},
		{user("hal", "8", 999), nil},
	} {
		lost, err := store.OrgLostWithUser(test.user)
		require.NoError(t, err)
		assert.Equal(t, test.lost == nil, lost == nil, test.user.Login)
		if test.lost != nil && lost != nil {
			assert.Equal(t, test.lost.ID, lost.ID)
		}
	}

	for i, of := range []int64{ann.ID, ann.ID, other.ID} {
		name := string(rune('a' + i))
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name, OrgID: of, IsActive: i == 0}
		require.NoError(t, store.CreateRepo(repo))
		insert(&model.Pipeline{RepoID: repo.ID, Number: 1}, &model.Pipeline{RepoID: repo.ID, Number: 2})
	}
	insert(&model.Secret{OrgID: ann.ID, Name: "s"}, &model.Registry{OrgID: ann.ID, Address: "a.io"}, &model.Agent{OrgID: ann.ID, Name: "a"}, &model.Agent{Name: "b"})
	has, err := store.OrgContents(ann.ID)
	require.NoError(t, err)
	assert.Equal(t, &model.OrgContents{Repos: 2, Pipelines: 4, Secrets: 1, Registries: 1, Agents: 1}, has)
}

func TestActiveBotTokens(t *testing.T) {
	store, closer := newTestStore(t, new(model.BotToken))
	t.Cleanup(closer)
	for i, token := range []model.BotToken{{OwnerID: 1, Expires: 200}, {OwnerID: 1, Expires: 200}, {OwnerID: 1, Expires: 200, Revoked: 50}, {OwnerID: 2, Expires: 90}} {
		token.Hash = string(rune('a' + i))
		_, err := store.engine.Insert(&token)
		require.NoError(t, err)
	}
	count, err := store.ActiveBotTokens(100)
	require.NoError(t, err)
	assert.Equal(t, map[int64]int64{1: 2}, count)
}

func orgRepoIDs(t *testing.T, store *storage, orgID int64) []int64 {
	t.Helper()
	repos, err := store.OrgRepoList(&model.Org{ID: orgID}, &model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	ids := make([]int64, 0, len(repos))
	for _, repo := range repos {
		ids = append(ids, repo.ID)
	}
	return ids
}

// TestOrgOfOtherReposStays: with a repo that the caller does not hold nothing is deleted,
// neither the organization nor the user whose it is.
func TestOrgOfOtherReposStays(t *testing.T) {
	store, _ := NewTestStoreOfEnv(t).(*storage)
	ann := &model.User{ForgeID: 1, ForgeRemoteID: "9", Login: "ann", Hash: "a"}
	require.NoError(t, store.CreateUser(ann))
	var ids []int64
	for _, name := range []string{"a", "b"} {
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "ann", Name: name, FullName: "ann/" + name, OrgID: ann.OrgID}
		require.NoError(t, store.CreateRepo(repo))
		ids = append(ids, repo.ID)
	}
	require.NoError(t, store.OrgSetRemoteID(ann.OrgID, "9"))
	require.ErrorIs(t, store.OrgDelete(ann.OrgID, ids[:1]), types.ErrOrgReposChanged)
	require.ErrorIs(t, store.DeleteUser(ann, ids[:1]), types.ErrOrgReposChanged)
	assert.Equal(t, ids, orgRepoIDs(t, store, ann.OrgID))
	_, err := store.GetUser(ann.ID)
	require.NoError(t, err)
	require.NoError(t, store.DeleteUser(ann, ids))
	_, err = store.OrgGet(ann.OrgID)
	require.ErrorIs(t, err, types.ErrRecordNotExist)
}

// TestRepoMovesToAnOrgThatIsDeleted: either the repo is there and the organization stays, or
// that is gone and the repo is where it was.
func TestRepoMovesToAnOrgThatIsDeleted(t *testing.T) {
	store, _ := NewTestStoreOfEnv(t).(*storage)
	from := &model.Org{Name: "from", ForgeID: 1}
	require.NoError(t, store.OrgCreate(from))
	for i := range 20 {
		name := fmt.Sprint("r", i)
		user := &model.User{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Login: name, Hash: name}
		require.NoError(t, store.CreateUser(user))
		require.NoError(t, store.OrgSetRemoteID(user.OrgID, user.ForgeRemoteID))
		held := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID("h" + name), Owner: name, Name: "held", FullName: name + "/held", OrgID: user.OrgID}
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "from", Name: name, FullName: "from/" + name, OrgID: from.ID}
		require.NoError(t, store.CreateRepo(held))
		require.NoError(t, store.CreateRepo(repo))
		var both sync.WaitGroup
		var moved, deleted error
		both.Go(func() {
			moved = store.RepoMove(repo.ID, model.RepoPlace{Owner: name, Name: name, FullName: name + "/" + name, OrgID: user.OrgID}, model.ByServer)
		})
		both.Go(func() {
			if i%2 == 0 {
				deleted = store.OrgDelete(user.OrgID, []int64{held.ID})
			} else {
				deleted = store.DeleteUser(user, []int64{held.ID})
			}
		})
		both.Wait()
		is, err := store.GetRepo(repo.ID)
		require.NoError(t, err)
		_, orgErr := store.OrgGet(user.OrgID)
		if moved == nil {
			require.ErrorIs(t, deleted, types.ErrOrgReposChanged)
			require.NoError(t, orgErr)
			assert.Equal(t, user.OrgID, is.OrgID)
			continue
		}
		require.ErrorIs(t, moved, types.ErrRecordNotExist)
		require.NoError(t, deleted)
		require.ErrorIs(t, orgErr, types.ErrRecordNotExist)
		assert.Equal(t, []any{from.ID, "from/" + name}, []any{is.OrgID, is.FullName})
	}
}
