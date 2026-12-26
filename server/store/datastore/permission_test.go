// Copyright 2018 Drone.IO Inc.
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
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func TestPermFind(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Perm), new(model.User))
	defer closer()

	user := &model.User{ID: 1}
	repo := &model.Repo{
		UserID:        1,
		FullName:      "bradrydzewski/test",
		Owner:         "bradrydzewski",
		Name:          "test",
		ForgeRemoteID: "1",
	}
	assert.NoError(t, store.CreateRepo(repo))

	err := store.PermUpsert(
		&model.Perm{
			UserID: user.ID,
			RepoID: repo.ID,
			Pull:   true,
			Push:   false,
			Admin:  false,
		},
	)
	assert.NoError(t, err)

	perm, err := store.PermFind(user, repo)
	assert.NoError(t, err)
	assert.True(t, perm.Pull)
	assert.False(t, perm.Push)
	assert.False(t, perm.Admin)
}

func TestPermFindMany(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Perm), new(model.User))
	defer closer()

	user := &model.User{ID: 1}
	var ids []int64
	for i, name := range []string{"a", "b", "c"} {
		repo := &model.Repo{UserID: 1, FullName: "o/" + name, Owner: "o", Name: name, ForgeRemoteID: model.ForgeRemoteID(name)}
		assert.NoError(t, store.CreateRepo(repo))
		ids = append(ids, repo.ID)
		if i < 2 {
			assert.NoError(t, store.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true, Push: i == 1}))
		}
	}
	assert.NoError(t, store.PermUpsert(&model.Perm{UserID: 2, RepoID: ids[2], Pull: true}))

	found, err := store.PermFindMany(user, ids)
	assert.NoError(t, err)
	assert.Len(t, found, 2, "none for c: its permission is another user's")
	assert.False(t, found[ids[0]].Push)
	assert.True(t, found[ids[1]].Push)

	none, err := store.PermFindMany(user, nil)
	assert.NoError(t, err)
	assert.Empty(t, none)
}

// The ids are read in chunks: the permissions of either side of a chunk's
// end are all found.
func TestPermFindManyChunks(t *testing.T) {
	store, closer := newTestStore(t, new(model.Perm))
	defer closer()

	user := &model.User{ID: 1}
	n := permChunk + 1
	ids := make([]int64, 0, n)
	perms := make([]*model.Perm, 0, n)
	for id := int64(1); id <= int64(n); id++ {
		ids = append(ids, id)
		if id != int64(permChunk)/2 { // one without
			perms = append(perms, &model.Perm{UserID: user.ID, RepoID: id, Pull: true})
		}
	}
	_, err := store.engine.Insert(perms)
	require.NoError(t, err)

	found, err := store.PermFindMany(user, ids)
	require.NoError(t, err)
	assert.Len(t, found, n-1)
	for _, id := range []int64{1, int64(permChunk), int64(permChunk) + 1} {
		assert.Contains(t, found, id)
	}
}

func TestPermUpsert(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Perm), new(model.User))
	defer closer()

	user := &model.User{ID: 1}
	repo := &model.Repo{
		UserID:        1,
		FullName:      "bradrydzewski/test",
		Owner:         "bradrydzewski",
		Name:          "test",
		ForgeRemoteID: "1",
	}
	assert.NoError(t, store.CreateRepo(repo))

	err := store.PermUpsert(
		&model.Perm{
			UserID: user.ID,
			RepoID: repo.ID,
			Pull:   true,
			Push:   false,
			Admin:  false,
		},
	)
	assert.NoError(t, err)

	perm, err := store.PermFind(user, repo)
	assert.NoError(t, err)
	assert.True(t, perm.Pull)
	assert.False(t, perm.Push)
	assert.False(t, perm.Admin)

	//
	// this will attempt to replace the existing permissions
	// using the insert or replace logic.
	//

	err = store.PermUpsert(
		&model.Perm{
			UserID: user.ID,
			RepoID: repo.ID,
			Pull:   true,
			Push:   true,
			Admin:  true,
			Synced: 1,
		},
	)
	assert.NoError(t, err)

	perm, err = store.PermFind(user, repo)
	assert.NoError(t, err)
	assert.True(t, perm.Pull)
	assert.True(t, perm.Push)
	assert.True(t, perm.Admin)
}

func TestPermPruneDeleteAll(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Perm), new(model.User))
	defer closer()

	user := &model.User{ID: 1}

	repo1 := &model.Repo{
		UserID:        1,
		FullName:      "woodpecker-ci/woodpecker1",
		Owner:         "woodpecker-ci",
		Name:          "repo1",
		ForgeRemoteID: "101",
	}
	repo2 := &model.Repo{
		UserID:        1,
		FullName:      "woodpecker-ci/woodpecker2",
		Owner:         "woodpecker",
		Name:          "repo2",
		ForgeRemoteID: "102",
	}
	assert.NoError(t, store.CreateRepo(repo1))
	assert.NoError(t, store.CreateRepo(repo2))

	assert.NoError(t, store.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo1.ID, Pull: true}))
	assert.NoError(t, store.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo2.ID, Pull: true}))

	_, err := store.PermFind(user, repo1)
	assert.NoError(t, err)
	_, err = store.PermFind(user, repo2)
	assert.NoError(t, err)

	assert.NoError(t, store.PermPrune(user.ID, []int64{}, 1<<40))

	_, err = store.PermFind(user, repo1)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = store.PermFind(user, repo2)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

func TestPermPruneKeepOne(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Perm), new(model.User))
	defer closer()

	user := &model.User{ID: 1}

	repo1 := &model.Repo{
		UserID:        1,
		FullName:      "woodpecker-ci/woodpecker1",
		Owner:         "woodpecker-ci",
		Name:          "repo1",
		ForgeRemoteID: "101",
	}
	repo2 := &model.Repo{
		UserID:        1,
		FullName:      "woodpecker-ci/woodpecker2",
		Owner:         "woodpecker",
		Name:          "repo2",
		ForgeRemoteID: "102",
	}
	assert.NoError(t, store.CreateRepo(repo1))
	assert.NoError(t, store.CreateRepo(repo2))

	assert.NoError(t, store.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo1.ID, Pull: true}))
	assert.NoError(t, store.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo2.ID, Pull: true}))

	_, err := store.PermFind(user, repo1)
	assert.NoError(t, err)
	_, err = store.PermFind(user, repo2)
	assert.NoError(t, err)

	// Prune everything EXCEPT repo2
	assert.NoError(t, store.PermPrune(user.ID, []int64{repo2.ID}, 1<<40))

	_, err = store.PermFind(user, repo1)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)

	_, err = store.PermFind(user, repo2)
	assert.NoError(t, err)
}

// TestPermOfWhenTheForgeWasAsked: a permission is written over by what the forge
// told as it was asked then or later only, and is pruned only if it was told before.
// One pruned comes back only by what the forge told since.
func TestPermOfWhenTheForgeWasAsked(t *testing.T) {
	store, closer := newTestStore(t, new(model.Perm), new(model.User), new(model.Repo), new(model.Org))
	defer closer()
	user := &model.User{ID: 1}
	repo := &model.Repo{ID: 7}
	write := func(push bool, synced int64) {
		t.Helper()
		assert.NoError(t, store.PermUpsert(&model.Perm{UserID: 1, RepoID: 7, Pull: true, Push: push, Synced: synced}))
	}
	is := func(push bool, synced int64) {
		t.Helper()
		perm, err := store.PermFind(user, repo)
		assert.NoError(t, err)
		assert.Equal(t, push, perm.Push)
		assert.Equal(t, synced, perm.Synced)
	}

	require.NoError(t, store.CreateUser(&model.User{Login: "a"}))
	write(true, 100)
	is(true, 100)
	write(false, 99)
	is(true, 100)
	write(false, 100)
	is(false, 100)
	write(true, 101)
	is(true, 101)
	write(true, 100)
	is(true, 101)

	assert.NoError(t, store.PermPrune(1, nil, 101))
	assert.NoError(t, store.PermPrune(1, []int64{8}, 101))
	is(true, 101)
	assert.NoError(t, store.PermPrune(1, []int64{7}, 102))
	is(true, 101)
	assert.NoError(t, store.PermPrune(1, []int64{8}, 105))
	gone := func() {
		t.Helper()
		_, err := store.PermFind(user, repo)
		assert.ErrorIs(t, err, types.ErrRecordNotExist)
	}
	gone()
	assert.NoError(t, store.PermPrune(1, nil, 103), "an older one that ends later")
	write(true, 104)
	gone()
	stored, err := store.GetUser(1)
	require.NoError(t, err)
	stored.PermsSynced = 0
	require.NoError(t, store.UpdateUser(stored))
	write(true, 104)
	gone()
	write(true, 105)
	is(true, 105)
}

// writersStore is a store that several connections write into at once: on SQLite a file,
// elsewhere the database of the tests.
func writersStore(t *testing.T, tables ...any) *storage {
	t.Helper()
	if len(tables) == 0 {
		tables = []any{new(model.Perm), new(model.User), new(model.Repo), new(model.Org)}
	}
	driver, _ := testDriverConfig()
	if driver != "sqlite3" {
		store, closer := newTestStore(t, tables...)
		store.engine.SetMaxOpenConns(8)
		t.Cleanup(closer)
		return store
	}
	engine, err := xorm.NewEngine(driver, filepath.Join(t.TempDir(), "test.sqlite")+"?_busy_timeout=5000")
	require.NoError(t, err)
	engine.SetMaxOpenConns(8)
	require.NoError(t, engine.Sync(tables...))
	t.Cleanup(func() { _ = engine.Close() })
	return &storage{engine: engine}
}

// TestPermSyncsAtOnce: syncs of a user at once, over several connections, all write;
// what the last of them told holds, whichever ends last.
func TestPermSyncsAtOnce(t *testing.T) {
	store := writersStore(t)
	require.NoError(t, store.CreateUser(&model.User{Login: "a"}))
	const repos = 20
	for round := range int64(8) {
		older, newer := 10*round+10, 10*round+11
		var syncs sync.WaitGroup
		for _, synced := range []int64{older, newer} {
			syncs.Go(func() {
				var keep []int64
				for id := int64(1); id <= repos; id++ {
					if (id+synced)%2 == 0 { // each tells of its own half
						assert.NoError(t, store.PermUpsert(&model.Perm{UserID: 1, RepoID: id, Pull: true, Synced: synced}))
						keep = append(keep, id)
					}
				}
				assert.NoError(t, store.PermPrune(1, keep, synced))
			})
		}
		syncs.Wait()
		for id := int64(1); id <= repos; id++ {
			perm, err := store.PermFind(&model.User{ID: 1}, &model.Repo{ID: id})
			if (id+newer)%2 == 0 {
				require.NoError(t, err, "round %d, repo %d", round, id)
				assert.Equal(t, newer, perm.Synced)
			} else {
				assert.ErrorIs(t, err, types.ErrRecordNotExist, "round %d, repo %d", round, id)
			}
		}
	}
}

// TestPermUpsertBesidePrune: one written as a prune deletes the row is stored.
func TestPermUpsertBesidePrune(t *testing.T) {
	store := writersStore(t)
	require.NoError(t, store.CreateUser(&model.User{Login: "a"}))
	for i := range int64(10) { // where one retries it takes half a second
		require.NoError(t, store.PermUpsert(&model.Perm{UserID: 1, RepoID: 7, Pull: true, Synced: 10 * i}))
		var both sync.WaitGroup
		both.Go(func() { assert.NoError(t, store.PermPrune(1, nil, 10*i+5)) })
		both.Go(func() {
			assert.NoError(t, store.PermUpsert(&model.Perm{UserID: 1, RepoID: 7, Pull: true, Push: true, Synced: 10*i + 5}))
		})
		both.Wait()
		perm, err := store.PermFind(&model.User{ID: 1}, &model.Repo{ID: 7})
		require.NoError(t, err, i)
		assert.True(t, perm.Push)
	}
}

// TestDeleteUserBesidePermWrites: a user who owns a repo is deleted while their
// permissions are written; neither fails, however the two meet.
func TestDeleteUserBesidePermWrites(t *testing.T) {
	if driver, _ := testDriverConfig(); driver == "sqlite3" {
		t.Skip("SQLite locks no rows")
	}
	store := writersStore(t, append([]any{new(model.User), new(model.Org), new(model.BotToken)}, statsTables...)...)
	for i := range int64(10) {
		name := fmt.Sprint("a", i)
		user := &model.User{Login: name, ForgeRemoteID: model.ForgeRemoteID(name), Hash: name}
		require.NoError(t, store.CreateUser(user))
		repo := &model.Repo{UserID: user.ID, OrgID: user.OrgID, Owner: name, Name: "r", FullName: name + "/r", ForgeRemoteID: model.ForgeRemoteID(name)}
		require.NoError(t, store.CreateRepo(repo))

		var written atomic.Int64
		stop := make(chan struct{})
		var writers sync.WaitGroup
		for range 3 {
			writers.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
						assert.NoError(t, store.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true, Synced: written.Add(1)}))
					}
				}
			})
		}
		require.Eventually(t, func() bool { return written.Load() > 6 }, 10*time.Second, time.Millisecond)
		assert.NoError(t, store.DeleteUser(user, []int64{repo.ID}), "round %d", i)
		close(stop)
		writers.Wait()
		_, err := store.GetUser(user.ID)
		assert.ErrorIs(t, err, types.ErrRecordNotExist)
	}
}

// TestPermUpsertAtOnce: of many written at once, the one told last holds.
func TestPermUpsertAtOnce(t *testing.T) {
	store, closer := newTestStore(t, new(model.Perm), new(model.User), new(model.Repo))
	defer closer()
	var writers sync.WaitGroup
	for synced := range int64(12) {
		writers.Go(func() {
			assert.NoError(t, store.PermUpsert(&model.Perm{UserID: 1, RepoID: 7, Pull: true, Push: synced == 11, Synced: synced + 1}))
		})
	}
	writers.Wait()
	perm, err := store.PermFind(&model.User{ID: 1}, &model.Repo{ID: 7})
	assert.NoError(t, err)
	assert.EqualValues(t, 12, perm.Synced)
	assert.True(t, perm.Push)
}

// Of two answers of the same second nobody knows which is the later: the one that
// allows less stays.
func TestPermUpsertOfTheSameSecond(t *testing.T) {
	store, closer := newTestStore(t, new(model.Perm), new(model.User))
	defer closer()
	perm := func(pull, push, admin bool) *model.Perm {
		return &model.Perm{UserID: 1, RepoID: 2, Synced: 100, Pull: pull, Push: push, Admin: admin}
	}
	for _, tt := range []struct{ is, told, want *model.Perm }{
		{perm(true, true, true), perm(true, false, false), perm(true, false, false)},
		{perm(true, false, false), perm(true, true, true), perm(true, false, false)},
		{perm(false, false, false), perm(true, false, false), perm(false, false, false)},
		{perm(true, true, false), perm(false, false, false), perm(false, false, false)},
	} {
		require.NoError(t, store.PermPrune(1, nil, 1<<40))
		require.NoError(t, store.PermUpsert(tt.is))
		require.NoError(t, store.PermUpsert(tt.told))
		stored, err := store.PermFind(&model.User{ID: 1}, &model.Repo{ID: 2})
		require.NoError(t, err)
		assert.Equal(t, [3]bool{tt.want.Pull, tt.want.Push, tt.want.Admin}, [3]bool{stored.Pull, stored.Push, stored.Admin})
	}
}
