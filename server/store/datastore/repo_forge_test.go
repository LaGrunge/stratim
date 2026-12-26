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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func newRepoForgeStore(t *testing.T) (*storage, *model.Org, *model.Repo) {
	t.Helper()
	store, closer := newTestStore(t, new(model.User), new(model.Agent), new(model.Secret), new(model.Registry), new(model.Repo), new(model.Org), new(model.Redirection), new(model.WebhookDelivery))
	t.Cleanup(closer)
	org := &model.Org{ForgeID: 1, Name: "acme", ForgeRemoteID: "5"}
	require.NoError(t, store.OrgCreate(org))
	repo := &model.Repo{ForgeID: 1, ForgeRemoteID: "1", OrgID: org.ID, Owner: "acme", Name: "a", FullName: "acme/a", WebhookSecret: "secret", IsActive: true}
	require.NoError(t, store.CreateRepo(repo))
	return store, org, repo
}

func setOrg(t *testing.T, store *storage, repo *model.Repo) {
	t.Helper()
	_, err := store.engine.ID(repo.ID).Cols("org_id").Update(&model.Repo{OrgID: repo.OrgID})
	require.NoError(t, err)
}

func forgeLog(t *testing.T, store *storage, repo *model.Repo) []*model.SettingsEntry {
	t.Helper()
	log, err := store.SettingsLog(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, model.SettingsLogQuery{Keys: []string{model.SectionForge}, Limit: 9})
	require.NoError(t, err)
	return log
}

func TestRepoForgeChecked(t *testing.T) {
	store, _, repo := newRepoForgeStore(t)
	is := model.ForgeCheck{State: model.ForgeRestored, Reason: "The webhook was missing.", CheckedAt: 7, RestoredAt: 6}
	require.NoError(t, store.RepoForgeChecked(repo.ID, is, model.WebhookEntry("The webhook was missing")))
	log := forgeLog(t, store, repo)
	require.Len(t, log, 1)
	assert.Equal(t, "server", log[0].Login)

	// one read before does not write back what was then
	repo.Branch = "main"
	require.NoError(t, store.UpdateRepo(repo))
	stored, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, is, stored.ForgeCheck)
	assert.Equal(t, "main", stored.Branch)
	assert.Equal(t, "secret", stored.WebhookSecret)

	is = model.ForgeCheck{State: model.ForgeOK, CheckedAt: 8}
	for range 2 { // the same again too
		require.NoError(t, store.RepoForgeChecked(repo.ID, is, nil))
	}
	stored, err = store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, is, stored.ForgeCheck, "what is empty is written")
	assert.Len(t, forgeLog(t, store, repo), 1)
}

func TestRepoMove(t *testing.T) {
	store, org, repo := newRepoForgeStore(t)
	place := func(owner, name string, orgID int64, renamed model.ForgeRemoteID) model.RepoPlace {
		return model.RepoPlace{Owner: owner, Name: name, FullName: owner + "/" + name, OrgID: orgID, OrgRenamed: renamed}
	}
	leads := func(name string) {
		t.Helper()
		found, err := store.GetRepoName(name)
		require.NoError(t, err, name)
		assert.Equal(t, repo.ID, found.ID, name)
	}

	// there and back: a name it had already is no obstacle
	for _, name := range []string{"b", "a", "b"} {
		require.NoError(t, store.RepoMove(repo.ID, place("acme", name, org.ID, ""), model.ByServer))
	}
	leads("acme/a")
	leads("acme/b")

	// the organization is renamed, once by each of its repos
	require.NoError(t, store.RepoMove(repo.ID, place("Emca", "b", org.ID, "5"), model.ByServer))
	require.NoError(t, store.RepoMove(repo.ID, place("Emca", "b", org.ID, "5"), model.ByServer))
	is, err := store.OrgGet(org.ID)
	require.NoError(t, err)
	assert.Equal(t, "Emca", is.Name)
	leads("acme/b")

	// transferred
	other := &model.Org{ForgeID: 1, Name: "other"}
	require.NoError(t, store.OrgCreate(other))
	require.NoError(t, store.RepoMove(repo.ID, place("other", "b", other.ID, ""), model.ByServer))
	assert.Error(t, store.RepoMove(repo.ID, place("last", "b", org.ID, "6"), model.ByServer), "of another ID")
	stored, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, other.ID, stored.OrgID)
	assert.Equal(t, "other/b", stored.FullName)
	assert.Equal(t, "secret", stored.WebhookSecret)
	assert.True(t, stored.IsActive)

	log := forgeLog(t, store, repo)
	require.Len(t, log, 5, "what changes nothing is not in it")
	assert.JSONEq(t, `{"name":"Emca/b","organization":"Emca"}`, log[0].Was)
	assert.JSONEq(t, `{"name":"other/b","organization":"other"}`, log[0].Is)
	assert.Contains(t, log[0].Note, "of another organization")
	assert.Contains(t, log[1].Note, "was renamed")
	assert.Empty(t, log[2].Note)

	// a name that is taken: nothing of it is written
	require.NoError(t, store.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: "2", Owner: "other", Name: "c", FullName: "other/c"}))
	require.ErrorIs(t, store.RepoMove(repo.ID, place("other", "c", other.ID, ""), model.ByServer), types.ErrInsertDuplicateDetected)
	led, err := store.HasRedirectionForRepo(repo.ID, "other/b")
	require.NoError(t, err)
	assert.False(t, led)
	assert.Len(t, forgeLog(t, store, repo), 5)
	require.ErrorIs(t, store.RepoMove(99, place("other", "d", other.ID, ""), model.ByServer), types.ErrRecordNotExist)
}

func TestWebhookLastReceived(t *testing.T) {
	store, _, _ := newRepoForgeStore(t)
	for i, repoID := range []int64{1, 1, 2, 1} {
		_, err := store.WebhookDeliveryCreate(&model.WebhookDelivery{ForgeID: 1, RepoID: repoID, GUID: string(rune('a' + i)), State: model.DeliveryDone, Received: int64(10 + i)})
		require.NoError(t, err)
	}
	last, err := store.WebhookLastReceived(1, 2, 3)
	require.NoError(t, err)
	assert.Equal(t, map[int64]int64{1: 13, 2: 12}, last)
	last, err = store.WebhookLastReceived()
	require.NoError(t, err)
	assert.Empty(t, last)
}

func TestOrgRemoteID(t *testing.T) {
	store, org, _ := newRepoForgeStore(t)
	other := &model.Org{ForgeID: 1, Name: "other"}
	require.NoError(t, store.OrgCreate(other))
	_, err := store.OrgOfOwner(1, "")
	require.ErrorIs(t, err, types.ErrRecordNotExist, "one that has none is not found by that")

	require.NoError(t, store.OrgSetRemoteID(other.ID, "6"))
	require.NoError(t, store.OrgSetRemoteID(other.ID, "6"), "it is given already")
	require.ErrorIs(t, store.OrgSetRemoteID(other.ID, "7"), types.ErrRecordNotExist, "it has one: that stays")
	require.NoError(t, store.OrgUpdate(other), "read before")
	found, err := store.OrgOfOwner(1, "6")
	require.NoError(t, err)
	assert.Equal(t, other.ID, found.ID)
	found, err = store.OrgOfOwner(1, "5")
	require.NoError(t, err)
	assert.Equal(t, org.ID, found.ID)
	_, err = store.OrgOfOwner(2, "5")
	require.ErrorIs(t, err, types.ErrRecordNotExist, "of another forge")
}

func TestOrgIsEmpty(t *testing.T) {
	store, closer := newTestStore(t, new(model.Org), new(model.Repo), new(model.User), new(model.Agent), new(model.Secret), new(model.Registry))
	defer closer()
	for name, fill := range map[string]func(id int64) error{
		"": func(int64) error { return nil },
		"repo": func(id int64) error {
			return store.CreateRepo(&model.Repo{Owner: "a", Name: "b", FullName: "a/b", OrgID: id})
		},
		"agent":  func(id int64) error { return store.AgentCreate(&model.Agent{Name: "a", Token: "t", OrgID: id}) },
		"secret": func(id int64) error { _, err := store.engine.Insert(&model.Secret{OrgID: id, Name: "s"}); return err },
		"registry": func(id int64) error {
			_, err := store.engine.Insert(&model.Registry{OrgID: id, Address: "r"})
			return err
		},
		"its own user": func(id int64) error {
			_, err := store.engine.Insert(&model.User{Login: "own", ForgeRemoteID: "5", Hash: "own", OrgID: id})
			return err
		},
		"user": func(id int64) error {
			_, err := store.engine.Insert(&model.User{Login: "u", ForgeRemoteID: "6", OrgID: id})
			return err
		},
		"settings": func(id int64) error {
			_, err := store.engine.ID(id).Cols("settings").Update(&model.Org{Settings: `{"timeout_minutes":5}`})
			return err
		},
		"agents only": func(id int64) error {
			_, err := store.engine.ID(id).Cols("require_org_agents").Update(&model.Org{RequireOrgAgents: true})
			return err
		},
	} {
		org := &model.Org{ForgeID: 1, Name: "org " + name}
		require.NoError(t, store.OrgCreate(org))
		require.NoError(t, fill(org.ID), name)
		empty, err := store.OrgIsEmpty(org.ID, "5")
		require.NoError(t, err)
		assert.Equal(t, name == "" || name == "its own user", empty, name)
	}
	_, err := store.OrgIsEmpty(99, "5")
	require.ErrorIs(t, err, types.ErrRecordNotExist)

	// the organization made with a user has the ID of it, unless that is not known
	for id, want := range map[model.ForgeRemoteID]model.ForgeRemoteID{"8": "8", "0": ""} {
		user := &model.User{ForgeID: 1, ForgeRemoteID: id, Login: "made " + string(id), Hash: string(id)}
		require.NoError(t, store.CreateUser(user))
		org, err := store.OrgGet(user.OrgID)
		require.NoError(t, err)
		assert.Equal(t, want, org.ForgeRemoteID)
	}
}

// TestOrgRemoteIDUnique: an ID is of one organization of a forge, and many have none.
func TestOrgRemoteIDUnique(t *testing.T) {
	store, _, _ := newRepoForgeStore(t)
	var none []*model.Org
	for _, name := range []string{"one", "two"} {
		org := &model.Org{ForgeID: 1, Name: name}
		require.NoError(t, store.OrgCreate(org))
		none = append(none, org)
	}
	require.NoError(t, store.engine.Sync(new(model.Org)), "with rows that have none")
	require.ErrorIs(t, store.OrgCreate(&model.Org{ForgeID: 1, Name: "three", ForgeRemoteID: "5"}), types.ErrInsertDuplicateDetected)
	require.NoError(t, store.OrgCreate(&model.Org{ForgeID: 2, Name: "three", ForgeRemoteID: "5"}), "of another forge")
	require.ErrorIs(t, store.OrgSetRemoteID(none[0].ID, "5"), types.ErrInsertDuplicateDetected)
	require.NoError(t, store.OrgSetRemoteID(none[0].ID, "7"))
	org, err := store.OrgGet(none[1].ID)
	require.NoError(t, err)
	assert.Empty(t, org.ForgeRemoteID)
}

// TestUpdateRepoLeavesThePlace: a copy read before a move does not take it back.
func TestUpdateRepoLeavesThePlace(t *testing.T) {
	store, _, repo := newRepoForgeStore(t)
	other := &model.Org{ForgeID: 1, Name: "other"}
	require.NoError(t, store.OrgCreate(other))
	stale := *repo
	require.NoError(t, store.RepoMove(repo.ID, model.RepoPlace{Owner: "other", Name: "b", FullName: "other/b", OrgID: other.ID}, model.ByServer))
	stale.Branch = "trunk"
	require.NoError(t, store.UpdateRepo(&stale))
	is, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []any{"other", "b", "other/b", other.ID, "trunk"}, []any{is.Owner, is.Name, is.FullName, is.OrgID, is.Branch})
}

func TestRepoMoveOrgNameTaken(t *testing.T) {
	store, org, repo := newRepoForgeStore(t)
	require.NoError(t, store.OrgCreate(&model.Org{ForgeID: 1, Name: "other"}))
	err := store.RepoMove(repo.ID, model.RepoPlace{Owner: "other", Name: "a", FullName: "other/a", OrgID: org.ID, OrgRenamed: "5"}, model.ByServer)
	require.ErrorIs(t, err, types.ErrOrgNameTaken)
	is, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, "acme/a", is.FullName)
}

func TestOrgUpdateOfColumns(t *testing.T) {
	store, org, _ := newRepoForgeStore(t)
	stale := *org
	org.Name = "renamed"
	require.NoError(t, store.OrgUpdate(org, "name"))
	stale.RequireOrgAgents = true
	require.NoError(t, store.OrgUpdate(&stale, "require_org_agents"))
	is, err := store.OrgGet(org.ID)
	require.NoError(t, err)
	assert.Equal(t, "renamed", is.Name)
	assert.True(t, is.RequireOrgAgents)
}

func TestOrgUpdateNameTaken(t *testing.T) {
	store, org, _ := newRepoForgeStore(t)
	require.NoError(t, store.OrgCreate(&model.Org{ForgeID: 1, Name: "other"}))
	require.NoError(t, store.OrgCreate(&model.Org{ForgeID: 2, Name: "free"}))
	was := org.Name
	for _, name := range []string{"other", "Other"} {
		org.Name = name
		require.ErrorIs(t, store.OrgUpdate(org, "name"), types.ErrOrgNameTaken)
		require.ErrorIs(t, store.OrgUpdate(org), types.ErrOrgNameTaken)
	}
	is, err := store.OrgGet(org.ID)
	require.NoError(t, err)
	assert.Equal(t, was, is.Name)
	_, err = store.engine.ID(org.ID).Cols("name").Update(&model.Org{Name: "other"})
	require.ErrorIs(t, orgNameErr(0, err), types.ErrOrgNameTaken, "told by the index alone")
	org.Name = "Free"
	require.NoError(t, store.OrgUpdate(org, "name"), "of another forge")
}

// TestRepoTold: a webhook writes what it tells alone.
func TestRepoTold(t *testing.T) {
	store, _, repo := newRepoForgeStore(t)
	stale := *repo
	repo.IsActive, repo.UserID, repo.WebhookSecret = !repo.IsActive, 77, "newer"
	require.NoError(t, store.UpdateRepo(repo))
	stale.Branch, stale.ForgeURL = "trunk", "https://forge/a"
	require.NoError(t, store.RepoTold(&stale))
	is, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	repo.Branch, repo.ForgeURL = "trunk", "https://forge/a"
	assert.Equal(t, repo, is)
}

// TestOrgOfOwnerByTheUser: an organization without an ID is of its user, as long as it has
// no other.
func TestOrgOfOwnerByTheUser(t *testing.T) {
	store, _, _ := newRepoForgeStore(t)
	with := func(name string, id model.ForgeRemoteID, orgID int64) *model.User {
		user := &model.User{ForgeID: 1, ForgeRemoteID: id, Login: name, Hash: name, OrgID: orgID}
		_, err := store.engine.Insert(user)
		require.NoError(t, err)
		return user
	}
	made := func(name string) *model.Org {
		org := &model.Org{ForgeID: 1, Name: name}
		require.NoError(t, store.OrgCreate(org))
		return org
	}
	is := func(id model.ForgeRemoteID) *model.Org {
		org, err := store.OrgOfOwner(1, id)
		if err != nil {
			require.ErrorIs(t, err, types.ErrRecordNotExist)
			return nil
		}
		stored, err := store.OrgGet(org.ID)
		require.NoError(t, err)
		assert.Equal(t, id, stored.ForgeRemoteID)
		return stored
	}
	bobs := made("bob")
	with("bob", "7", bobs.ID)
	assert.Nil(t, is("8"))
	assert.Equal(t, bobs.ID, is("7").ID)
	with("eve", "9", bobs.ID)
	assert.Nil(t, is("9"), "it has another ID")

	shared := made("shared")
	one := with("one", "10", shared.ID)
	two := with("two", "11", shared.ID)
	assert.Nil(t, is("10"))
	assert.Nil(t, is("11"))
	require.NoError(t, store.UpdateUserCols(&model.User{ID: two.ID}, "org_id"))
	assert.Equal(t, shared.ID, is("10").ID)
	assert.Equal(t, shared.ID, one.OrgID)
	with("none", "12", 0)
	with("gone", "13", 999)
	assert.Nil(t, is("12"))
	assert.Nil(t, is("13"))
}

// TestRepoMoveOfAnother: a repo that is of another of the forge by now stays where it is.
func TestRepoMoveOfAnother(t *testing.T) {
	store, org, repo := newRepoForgeStore(t)
	to := model.RepoPlace{Owner: "acme", Name: "old", FullName: "acme/old", OrgID: org.ID, Of: repo.ForgeRemoteID}
	stale := *repo
	repo.ForgeRemoteID, repo.Branch = "2", "main"
	_, err := store.engine.ID(repo.ID).Cols("forge_remote_id", "branch").Update(repo)
	require.NoError(t, err)
	require.ErrorIs(t, store.RepoMove(repo.ID, to, model.ByServer), types.ErrRecordNotExist)
	stale.Branch = "old"
	require.NoError(t, store.RepoTold(&stale))
	is, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/a", "main"}, []string{is.FullName, is.Branch})
	assert.Empty(t, forgeLog(t, store, repo))
}

// TestRepoContents: what is of the repo itself is counted, of no other repo, and no cron of
// its config.
func TestRepoContents(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Secret), new(model.Registry), new(model.Cron))
	t.Cleanup(closer)
	for repo, n := range map[int64]int{1: 2, 2: 1} {
		for i := range n {
			name := string(rune('a' + i))
			for _, bean := range []any{
				&model.Pipeline{RepoID: repo, Number: int64(i + 1)},
				&model.Secret{RepoID: repo, Name: name, Value: "x"},
				&model.Registry{RepoID: repo, Address: name + ".io"},
				&model.Cron{RepoID: repo, Name: name, Schedule: "@daily"},
				&model.Cron{RepoID: repo, Name: "file-" + name, Schedule: "@daily", Managed: true},
			} {
				_, err := store.engine.Insert(bean)
				require.NoError(t, err)
			}
		}
	}
	has, err := store.RepoContents(1)
	require.NoError(t, err)
	assert.Equal(t, &model.RepoContents{Pipelines: 2, Secrets: 2, Registries: 2, Crons: 2}, has)
	has, err = store.RepoContents(3)
	require.NoError(t, err)
	assert.Zero(t, *has)
}

// TestRepoActsAs: another user is written with who did it, and nothing else of the repo; what
// the access of the one before did not let the server see is forgotten, the rest is looked at
// again.
func TestRepoActsAs(t *testing.T) {
	store, closer := newTestStore(t, new(model.User), new(model.Org), new(model.Repo))
	t.Cleanup(closer)
	ann, bob := &model.User{Login: "ann", ForgeRemoteID: "1", Hash: "1"}, &model.User{Login: "bob", ForgeRemoteID: "2", Hash: "2"}
	require.NoError(t, store.CreateUser(ann))
	require.NoError(t, store.CreateUser(bob))
	repo := &model.Repo{UserID: ann.ID, ForgeRemoteID: "1", Owner: "o", Name: "r", FullName: "o/r", Branch: "main", IsActive: true}
	require.NoError(t, store.CreateRepo(repo))
	by := model.ChangedBy{UserID: 9, Login: "root"}
	for stood, stands := range map[model.ForgeCheck]model.ForgeCheck{
		{State: model.ForgeNoAccess, Reason: "refused", CheckedAt: 60, RestoredAt: 30}: {RestoredAt: 30},
		{State: model.ForgeUnsettled, Reason: "a name", CheckedAt: 60}:                 {State: model.ForgeUnsettled, Reason: "a name"},
		{State: model.ForgeOK, CheckedAt: 60}:                                          {State: model.ForgeOK},
	} {
		require.NoError(t, store.RepoForgeChecked(repo.ID, stood, nil))
		require.NoError(t, store.RepoActsAs(repo.ID, bob.ID, by))
		is, err := store.GetRepo(repo.ID)
		require.NoError(t, err)
		assert.Equal(t, stands, is.ForgeCheck)
		assert.Equal(t, []any{bob.ID, "main", true}, []any{is.UserID, is.Branch, is.IsActive})
	}
	log, err := store.SettingsLog(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, model.SettingsLogQuery{Keys: []string{model.SectionForge}, Limit: 10})
	require.NoError(t, err)
	require.Len(t, log, 1, "the same user again is no change")
	assert.Equal(t, []string{"root", `{"acts_as":"ann"}`, `{"acts_as":"bob"}`}, []string{log[0].Login, log[0].Was, log[0].Is})
	require.ErrorIs(t, store.RepoActsAs(repo.ID, 999, by), types.ErrRecordNotExist)
	require.ErrorIs(t, store.RepoActsAs(999, bob.ID, by), types.ErrRecordNotExist)
}
