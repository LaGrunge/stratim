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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

	assert.NoError(t, store.PermPrune(user.ID, []int64{}))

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
	assert.NoError(t, store.PermPrune(user.ID, []int64{repo2.ID}))

	_, err = store.PermFind(user, repo1)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)

	_, err = store.PermFind(user, repo2)
	assert.NoError(t, err)
}
