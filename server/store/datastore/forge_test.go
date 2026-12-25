// Copyright 2024 Woodpecker Authors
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

func TestForgeCRUD(t *testing.T) {
	store, closer := newTestStore(t, new(model.Forge), new(model.Repo), new(model.User))
	defer closer()

	forge1 := &model.Forge{
		Type:              "github",
		URL:               "https://github.com",
		OAuthClientID:     "client",
		OAuthClientSecret: "secret",
		SkipVerify:        false,
		AdditionalOptions: map[string]any{
			"foo": "bar",
		},
	}

	// create first forge to play with
	assert.NoError(t, store.ForgeCreate(forge1))
	assert.EqualValues(t, "github", forge1.Type)

	// retrieve it
	forgeOne, err := store.ForgeGet(forge1.ID)
	assert.NoError(t, err)
	assert.EqualValues(t, forge1, forgeOne)

	// change type
	assert.NoError(t, store.ForgeUpdate(&model.Forge{ID: forge1.ID, Type: "gitlab"}))

	// find updated forge by id
	forgeOne, err = store.ForgeGet(forge1.ID)
	assert.NoError(t, err)
	assert.EqualValues(t, "gitlab", forgeOne.Type)

	// create two more forges and repos
	someUser := &model.Forge{Type: "bitbucket"}
	assert.NoError(t, store.ForgeCreate(someUser))
	assert.NoError(t, store.ForgeCreate(&model.Forge{Type: "gitea"}))

	// get all repos for a specific forge
	forges, err := store.ForgeList(&model.ListOptionsWithAll{All: true})
	assert.NoError(t, err)
	assert.Len(t, forges, 3)

	// delete an forge and check if it's gone
	assert.NoError(t, store.ForgeDelete(forge1))
	_, err = store.ForgeGet(forge1.ID)
	assert.Error(t, err)
}

func TestForgeUses(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.User), new(model.Org))
	defer closer()

	uses, err := store.ForgeUses()
	assert.NoError(t, err)
	assert.Empty(t, uses)

	for _, r := range []*model.Repo{
		{ForgeID: 1, ForgeRemoteID: "1", Owner: "acme", Name: "a", FullName: "acme/a", IsActive: true},
		{ForgeID: 1, ForgeRemoteID: "2", Owner: "acme", Name: "b", FullName: "acme/b"},
		{ForgeID: 2, ForgeRemoteID: "1", Owner: "acme", Name: "a", FullName: "acme/a"},
	} {
		assert.NoError(t, store.CreateRepo(r))
	}
	assert.NoError(t, store.CreateUser(&model.User{ForgeID: 1, ForgeRemoteID: "1", Login: "ann", Hash: "a"}))
	assert.NoError(t, store.CreateUser(&model.User{ForgeID: 3, ForgeRemoteID: "1", Login: "ann", Hash: "b"}))

	uses, err = store.ForgeUses()
	assert.NoError(t, err)
	assert.Equal(t, map[int64]model.ForgeUse{1: {Repos: 2, Users: 1}, 2: {Repos: 1}, 3: {Users: 1}}, uses)
}

// The tokens of the users are of the forge as it was: they go with it, or nothing is written.
func TestForgeUpdateClearsTokens(t *testing.T) {
	store, closer := newTestStore(t, new(model.Forge), new(model.User), new(model.Org))
	defer closer()

	forge := &model.Forge{Type: "gitea", URL: "https://git.example.com", OAuthClientID: "client"}
	other := &model.Forge{Type: "gitea", URL: "https://other.example.com"}
	require.NoError(t, store.ForgeCreate(forge))
	require.NoError(t, store.ForgeCreate(other))
	user := func(of int64, hash string) *model.User {
		u := &model.User{ForgeID: of, ForgeRemoteID: "1", Login: "ann", Hash: hash, AccessToken: "a", RefreshToken: "r", Expiry: 7, Admin: true}
		require.NoError(t, store.CreateUser(u))
		return u
	}
	mine, theirs := user(forge.ID, "a"), user(other.ID, "b")

	for _, tt := range []struct {
		name   string
		change func(f *model.Forge)
		clears bool
	}{
		{"client and orgs", func(f *model.Forge) { f.OAuthClientID, f.Orgs = "next", []string{"acme"} }, false},
		{"a slash", func(f *model.Forge) { f.URL += "/" }, false},
		{"type", func(f *model.Forge) { f.Type = "forgejo" }, true},
		{"url", func(f *model.Forge) { f.URL = "https://new.example.com" }, true},
		{"oauth host", func(f *model.Forge) { f.OAuthHost = "https://login.example.com" }, true},
		{"skip verify on", func(f *model.Forge) { f.SkipVerify = true }, true},
		{"skip verify off", func(f *model.Forge) { f.SkipVerify = false }, false},
	} {
		require.NoError(t, store.UpdateUser(mine))
		is, err := store.ForgeGet(forge.ID)
		require.NoError(t, err)
		tt.change(is)
		require.NoError(t, store.ForgeUpdate(is), tt.name)

		want := *mine
		if tt.clears {
			want.AccessToken, want.RefreshToken, want.Expiry = "", "", 0
		}
		got, err := store.GetUser(mine.ID)
		require.NoError(t, err)
		assert.Equal(t, &want, got, tt.name)
		got, err = store.GetUser(theirs.ID)
		require.NoError(t, err)
		assert.Equal(t, theirs, got, tt.name)
	}

	assert.ErrorIs(t, store.ForgeUpdate(&model.Forge{ID: 99, Type: "gitea"}), types.ErrRecordNotExist)

	was, err := store.ForgeGet(forge.ID)
	require.NoError(t, err)
	require.NoError(t, store.engine.DropTables(new(model.User)))
	assert.Error(t, store.ForgeUpdate(&model.Forge{ID: forge.ID, Type: "gitlab", URL: "https://gitlab.com"}))
	is, err := store.ForgeGet(forge.ID)
	require.NoError(t, err)
	assert.Equal(t, was, is)
	require.NoError(t, store.engine.Sync(new(model.User)))
}
