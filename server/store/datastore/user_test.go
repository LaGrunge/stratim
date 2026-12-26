// Copyright 2022 Woodpecker Authors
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

func TestUsers(t *testing.T) {
	store, closer := newTestStore(t, new(model.User), new(model.Org), new(model.Secret), new(model.Registry), new(model.Agent), new(model.Repo), new(model.Perm), new(model.BotToken), new(model.PullLimit))
	defer closer()

	count, err := store.GetUserCount()
	assert.NoError(t, err)
	assert.Zero(t, count)

	user := model.User{
		Login:         "joe",
		ForgeRemoteID: "joe",
		AccessToken:   "f0b461ca586c27872b43a0685cbc2847",
		RefreshToken:  "976f22a5eef7caacb7e678d6c52f49b1",
		Email:         "foo@bar.com",
		Avatar:        "b9015b0857e16ac4d94a0ffd9a0b79c8",
	}
	err = store.CreateUser(&user)
	assert.NoError(t, err)
	assert.NotZero(t, user.ID)

	err2 := store.UpdateUser(&user)
	assert.NoError(t, err2)

	getUser, err := store.GetUser(user.ID)
	assert.NoError(t, err)
	assert.Equal(t, user.ID, getUser.ID)
	assert.Equal(t, user.Login, getUser.Login)
	assert.Equal(t, user.AccessToken, getUser.AccessToken)
	assert.Equal(t, user.RefreshToken, getUser.RefreshToken)
	assert.Equal(t, user.Email, getUser.Email)
	assert.Equal(t, user.Avatar, getUser.Avatar)

	getUser, err = store.GetUserByLogin(user.ForgeID, user.Login)
	assert.NoError(t, err)
	assert.Equal(t, user.ID, getUser.ID)
	assert.Equal(t, user.Login, getUser.Login)

	// check unique login
	user2 := model.User{
		Login:         "Joe",
		ForgeRemoteID: "joe",
		Email:         "foo2@bar.com",
		AccessToken:   "ab20g0ddaf012c744e136da16aa21ad9",
	}
	err2 = store.CreateUser(&user2)
	assert.Error(t, err2)

	user2 = model.User{
		Login:         "jane",
		ForgeRemoteID: "jane",
		Email:         "foo@bar.com",
		AccessToken:   "ab20g0ddaf012c744e136da16aa21ad9",
		Hash:          "A",
	}
	assert.NoError(t, store.CreateUser(&user2))
	users, err := store.GetUserList(&model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 50}})
	assert.NoError(t, err)
	assert.Len(t, users, 2)
	// "jane" user is first due to alphabetic sorting
	assert.Equal(t, user2.Login, users[0].Login)
	assert.Equal(t, user2.Email, users[0].Email)
	assert.Equal(t, user2.AccessToken, users[0].AccessToken)

	count, err = store.GetUserCount()
	assert.NoError(t, err)
	assert.EqualValues(t, 2, count)

	getUser, err1 := store.GetUser(user.ID)
	assert.NoError(t, err1)
	err2 = store.DeleteUser(getUser, nil)
	assert.NoError(t, err2)
	_, err3 := store.GetUser(getUser.ID)
	assert.Error(t, err3)
}

func TestCreateUserWithExistingOrg(t *testing.T) {
	store, closer := newTestStore(t, new(model.User), new(model.Org), new(model.Perm), new(model.Repo), new(model.Agent), new(model.Secret), new(model.Registry))
	defer closer()

	existingOrg := &model.Org{
		ForgeID: 1,
		IsUser:  true,
		Name:    "existingOrg",
		Private: false,
	}

	err := store.OrgCreate(existingOrg)
	assert.NoError(t, err)
	assert.EqualValues(t, "existingOrg", existingOrg.Name)

	// Create a new user with the same name as the existing organization
	newUser := &model.User{
		Login:         "existingOrg",
		ForgeRemoteID: "A",
		Hash:          "A",
		ForgeID:       1,
	}
	err = store.CreateUser(newUser)
	assert.NoError(t, err)

	updatedOrg, err := store.OrgGet(existingOrg.ID)
	assert.NoError(t, err)
	assert.Equal(t, "existingOrg", updatedOrg.Name)

	newUser2 := &model.User{
		Login:         "new-user",
		ForgeRemoteID: "B",
		ForgeID:       1,
		Hash:          "B",
	}
	err = store.CreateUser(newUser2)
	assert.NoError(t, err)

	newOrg, err := store.OrgFindByName("new-user", 1)
	assert.NoError(t, err)
	assert.Equal(t, "new-user", newOrg.Name)
}

// The copy of a user a bot token acts as is never stored.
func TestUpdateUserRefusesTheCopyOfABot(t *testing.T) {
	store, closer := newTestStore(t, new(model.User), new(model.Org))
	defer closer()

	user := &model.User{Login: "admin", ForgeRemoteID: "1", Hash: "h", Admin: true}
	assert.NoError(t, store.CreateUser(user))
	copied := *user
	copied.Admin, copied.ActsForBot = false, true
	assert.Error(t, store.UpdateUser(&copied))
	got, err := store.GetUser(user.ID)
	assert.NoError(t, err)
	assert.True(t, got.Admin)
}

// TestUserWithoutOrg: one made by an admin has none while the name is of another; it is
// kept with them once it is told, and none is deleted with them before.
func TestUserWithoutOrg(t *testing.T) {
	store := NewTestStore(t)
	org := &model.Org{ForgeID: 1, Name: "ann"}
	require.NoError(t, store.OrgCreate(org))
	events := []model.WebhookEvent{model.EventPush}
	require.NoError(t, store.SecretCreate(&model.Secret{OrgID: org.ID, Name: "s", Value: "1", Events: events}, model.ChangedBy{}))
	require.NoError(t, store.SecretCreate(&model.Secret{Name: "of_server", Value: "1", Events: events}, model.ChangedBy{}))
	made := func(hash string) *model.User {
		user := &model.User{ForgeID: 1, ForgeRemoteID: "0", Login: "ann", Hash: hash}
		require.NoError(t, store.CreateUser(user))
		require.Zero(t, user.OrgID)
		return user
	}
	user := made("a")
	require.NoError(t, store.DeleteUser(user, nil))
	require.ErrorIs(t, store.OrgDelete(0, nil), types.ErrRecordNotExist)
	secrets, err := store.GlobalSecretList(&model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	assert.Len(t, secrets, 1)
	_, err = store.OrgGet(org.ID)
	require.NoError(t, err)

	user = made("b")
	require.NoError(t, store.OrgSetRemoteID(org.ID, "9"))
	told := *user
	told.ForgeRemoteID = "9"
	_, err = store.OrgOfUser(&told)
	require.NoError(t, err)
	is, err := store.GetUser(user.ID)
	require.NoError(t, err)
	assert.Equal(t, org.ID, is.OrgID)
	require.NoError(t, store.UpdateUserCols(&told, "forge_remote_id"))
	require.NoError(t, store.DeleteUser(user, nil), "though the copy has none")
	_, err = store.OrgGet(org.ID)
	require.ErrorIs(t, err, types.ErrRecordNotExist)
}

func TestGetUserByLoginInAnyCase(t *testing.T) {
	store, closer := newTestStore(t, new(model.User), new(model.Org))
	defer closer()
	user := &model.User{ForgeID: 1, ForgeRemoteID: "0", Login: "ann", Hash: "a"}
	require.NoError(t, store.CreateUser(user))
	for _, login := range []string{"ann", "Ann"} {
		is, err := store.GetUserByLogin(1, login)
		require.NoError(t, err)
		assert.Equal(t, user.ID, is.ID)
	}
	_, err := store.GetUserByLogin(2, "ann")
	require.ErrorIs(t, err, types.ErrRecordNotExist)
}

// TestDeleteUserAndOrg: the organization is deleted with its user when it is theirs alone,
// and, while its ID is not known, when nothing is of it.
func TestDeleteUserAndOrg(t *testing.T) {
	repo := func(t *testing.T, store *storage, org *model.Org) {
		require.NoError(t, store.CreateRepo(&model.Repo{ForgeID: org.ForgeID, ForgeRemoteID: "20", Owner: "acme", Name: "r", FullName: "acme/r", OrgID: org.ID}))
	}
	for name, test := range map[string]struct {
		id      model.ForgeRemoteID // of the organization
		forgeID int64
		holds   func(*testing.T, *storage, *model.Org)
		shared  bool
		gone    bool
	}{
		"its ID is not known":   {gone: true},
		"nor whose the repo is": {holds: repo},
		"nor the secret": {holds: func(t *testing.T, store *storage, org *model.Org) {
			require.NoError(t, store.SecretCreate(&model.Secret{OrgID: org.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}, model.ChangedBy{}))
		}},
		"nor the registry": {holds: func(t *testing.T, store *storage, org *model.Org) {
			require.NoError(t, store.RegistryCreate(&model.Registry{OrgID: org.ID, Address: "r.example.com", Username: "u", Password: "p"}, model.ChangedBy{}))
		}},
		"nor the agent": {holds: func(t *testing.T, store *storage, org *model.Org) {
			require.NoError(t, store.AgentCreate(&model.Agent{OrgID: org.ID, Name: "a", Token: "t"}))
		}},
		"it has theirs":            {id: "9", holds: repo, gone: true},
		"it has another":           {id: "5"},
		"it has it on another one": {id: "9", forgeID: 2},
		"another user has it":      {id: "9", shared: true},
		"both by the name":         {shared: true},
	} {
		t.Run(name, func(t *testing.T) {
			store, _ := NewTestStoreOfEnv(t).(*storage)
			org := &model.Org{ForgeID: max(test.forgeID, 1), Name: "acme", ForgeRemoteID: test.id}
			require.NoError(t, store.OrgCreate(org))
			if test.holds != nil {
				test.holds(t, store, org)
			}
			made := func(login string, id model.ForgeRemoteID) *model.User {
				user := &model.User{ForgeID: 1, ForgeRemoteID: id, Login: login, Hash: login}
				require.NoError(t, store.CreateUser(user))
				user.OrgID = org.ID
				require.NoError(t, store.UpdateUserCols(user, "org_id"))
				return user
			}
			user := made("ann", "9")
			if test.shared {
				made("bob", "8")
			}
			require.NoError(t, store.DeleteUser(user, orgRepoIDs(t, store, org.ID)))
			_, err := store.GetUser(user.ID)
			require.ErrorIs(t, err, types.ErrRecordNotExist)
			_, err = store.OrgGet(org.ID)
			repos, repoErr := store.GetRepoCount()
			require.NoError(t, repoErr)
			if test.gone {
				require.ErrorIs(t, err, types.ErrRecordNotExist)
				assert.Zero(t, repos)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestDeleteUserAfterTheOrg: the user goes though the organization is gone already.
func TestDeleteUserAfterTheOrg(t *testing.T) {
	store := NewTestStoreOfEnv(t)
	user := &model.User{ForgeID: 1, ForgeRemoteID: "9", Login: "ann", Hash: "a"}
	require.NoError(t, store.CreateUser(user))
	require.NoError(t, store.OrgDelete(user.OrgID, nil))
	require.NoError(t, store.DeleteUser(user, nil))
}
