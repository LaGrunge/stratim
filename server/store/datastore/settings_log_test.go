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
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

type logged struct {
	*storage
	org  *model.Org
	repo *model.Repo
	by   model.ChangedBy
}

func newLogged(t *testing.T) *logged {
	store, closer := newTestStore(t, new(model.Repo), new(model.Org), new(model.Secret), new(model.Registry), new(model.Agent), new(model.Cron))
	t.Cleanup(closer)
	l := &logged{storage: store, org: &model.Org{Name: "acme"}, by: model.ChangedBy{UserID: 3, Login: "Ann", TokenID: 5, Token: "agent"}}
	require.NoError(t, store.OrgCreate(l.org))
	l.repo = &model.Repo{UserID: 1, OrgID: l.org.ID, FullName: "acme/a", Owner: "acme", Name: "a"}
	require.NoError(t, store.CreateRepo(l.repo))
	return l
}

func (l *logged) log(t *testing.T, level model.SettingsLevel, id int64, change func(*model.SettingsLogQuery)) []*model.SettingsEntry {
	t.Helper()
	q := model.SettingsLogQuery{Keys: append(model.SettingKeys(), model.SectionSecrets, model.SectionRegistries, model.SectionCrons), Limit: 100}
	if change != nil {
		change(&q)
	}
	log, err := l.SettingsLog(model.SettingsOf{Level: level, ID: id}, q)
	require.NoError(t, err)
	return log
}

func newValue(value string) func(*model.Secret) error {
	return func(s *model.Secret) error { s.Value, s.NewValue = value, true; return nil }
}

// changes are all that are to be in the journal, each made of what those before it left.
func (l *logged) changes() []func() error {
	secret := &model.Secret{RepoID: l.repo.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}
	registry := &model.Registry{OrgID: l.org.ID, Address: "docker.io", Username: "u", Password: "p"}
	cron := &model.Cron{RepoID: l.repo.ID, Name: "nightly", Schedule: "@daily", Timezone: "UTC", Enabled: true}
	return []func() error{
		func() error {
			_, _, err := l.SettingsPatch(model.SettingsOf{Level: model.SettingsRepo, ID: l.repo.ID}, model.TimeoutMinutes.Patch(7), "", false, l.by)
			return err
		},
		func() error { return l.SecretCreate(secret, l.by) },
		func() error { return l.SecretUpdate(secret, l.by, newValue("1")) },
		func() error { return l.SecretDelete(secret, l.by) },
		func() error { return l.RegistryCreate(registry, l.by) },
		func() error {
			return l.RegistryUpdate(registry, l.by, func(r *model.Registry) error { r.Username = "v"; return nil })
		},
		func() error { return l.RegistryDelete(registry, l.by) },
		func() error { return l.CronCreate(cron, l.by) },
		func() error {
			return l.CronUpdate(l.repo, cron.ID, l.by, func(c *model.Cron) error { c.Enabled = !c.Enabled; return nil })
		},
		func() error { return l.CronDelete(l.repo, cron.ID, l.by) },
	}
}

// stored is all that is stored of what the changes are of.
func (l *logged) stored(t *testing.T) []any {
	var all []any
	for _, table := range []string{"repos", "secrets", "registries", "crons"} {
		rows, err := l.engine.Table(table).QueryString()
		require.NoError(t, err)
		all = append(all, rows)
	}
	return all
}

// TestSettingsLogged: each change is in the journal with who made it; one that cannot be
// written there is not made.
func TestSettingsLogged(t *testing.T) {
	l := newLogged(t)
	total := func() int {
		return len(l.log(t, model.SettingsRepo, l.repo.ID, nil)) + len(l.log(t, model.SettingsOrg, l.org.ID, nil))
	}
	for i, change := range l.changes() {
		before := l.stored(t)
		_, err := l.engine.Exec("ALTER TABLE settings_log RENAME COLUMN note TO gone")
		require.NoError(t, err)
		assert.Error(t, change(), i)
		assert.Equal(t, before, l.stored(t), i)
		_, err = l.engine.Exec("ALTER TABLE settings_log RENAME COLUMN gone TO note")
		require.NoError(t, err)

		require.NoError(t, change(), i)
		assert.Equal(t, i+1, total())
	}
	log := l.log(t, model.SettingsRepo, l.repo.ID, nil)
	require.Len(t, log, 7)
	assert.Equal(t, []any{model.SectionCrons, "nightly", model.SettingsDeleted}, []any{log[0].Key, log[0].Name, log[0].Action}, "the newest first")
	changes := make(map[string]bool)
	for _, e := range log {
		assert.Equal(t, l.by, model.ChangedBy{UserID: e.UserID, Login: e.Login, TokenID: e.TokenID, Token: e.Token})
		assert.NotZero(t, e.At)
		changes[e.Change] = true
	}
	assert.Len(t, changes, 7, "each a save of its own")

	// what is refused, only tried, or changes nothing is not told
	of := model.SettingsOf{Level: model.SettingsRepo, ID: l.repo.ID}
	_, _, err := l.SettingsPatch(of, model.TimeoutMinutes.Patch(8), "", true, l.by)
	require.NoError(t, err)
	_, _, err = l.SettingsPatch(of, model.TimeoutMinutes.Patch(7), "", false, l.by)
	require.NoError(t, err)
	assert.ErrorIs(t, l.SecretDelete(&model.Secret{ID: 99}, l.by), types.ErrRecordNotExist)
	assert.ErrorIs(t, l.CronDelete(l.repo, 99, l.by), types.ErrRecordNotExist)
	secret := model.Secret{RepoID: l.repo.ID, Name: "twice", Value: "1"}
	require.NoError(t, l.SecretCreate(new(secret), l.by))
	assert.ErrorIs(t, l.SecretCreate(new(secret), l.by), types.ErrInsertDuplicateDetected)
	assert.Len(t, l.log(t, model.SettingsRepo, l.repo.ID, nil), 8)
}

func TestSettingsLogAsked(t *testing.T) {
	l := newLogged(t)
	repo, org := model.SettingsOf{Level: model.SettingsRepo, ID: l.repo.ID}, model.SettingsOf{Level: model.SettingsOrg, ID: l.org.ID}
	set := func(of model.SettingsOf, by string, patches ...model.SettingsPatch) {
		t.Helper()
		all := make(model.SettingsPatch)
		for _, patch := range patches {
			maps.Copy(all, patch)
		}
		_, _, err := l.SettingsPatch(of, all, "", false, model.ChangedBy{Login: by})
		require.NoError(t, err)
	}
	set(repo, "Ann", model.TimeoutMinutes.Patch(7), model.AcceptPulls.Patch(false))
	set(repo, "bob", model.TimeoutMinutes.Patch(8))
	set(org, "bob", model.TimeoutMinutes.Patch(9))

	log := l.log(t, model.SettingsRepo, l.repo.ID, nil)
	require.Len(t, log, 3)
	assert.Equal(t, log[1].Change, log[2].Change, "of one save")
	assert.NotEqual(t, log[0].Change, log[1].Change)
	assert.Equal(t, []string{"7", "8"}, []string{log[0].Was, log[0].Is})
	ask := func(change func(*model.SettingsLogQuery)) (ids []int64) {
		for _, e := range l.log(t, model.SettingsRepo, l.repo.ID, change) {
			ids = append(ids, e.ID)
		}
		return ids
	}
	assert.Equal(t, []int64{log[0].ID, log[1].ID}, ask(func(q *model.SettingsLogQuery) { q.Limit = 2 }))
	assert.Equal(t, []int64{log[2].ID}, ask(func(q *model.SettingsLogQuery) { q.Before = log[1].ID }))
	assert.Equal(t, []int64{log[1].ID, log[2].ID}, ask(func(q *model.SettingsLogQuery) { q.By = "ann" }))
	assert.Equal(t, []int64{log[0].ID}, ask(func(q *model.SettingsLogQuery) { q.Keys, q.By = []string{model.TimeoutMinutes.Key()}, "BOB" }))
	assert.Empty(t, ask(func(q *model.SettingsLogQuery) { q.Keys = nil }), "of no key nothing")

	last, err := l.SettingsLast(repo.Level, repo.ID)
	require.NoError(t, err)
	by := make(map[string]string)
	for _, e := range last {
		by[e.Key] = e.Login
	}
	assert.Equal(t, map[string]string{model.TimeoutMinutes.Key(): "bob", model.AcceptPulls.Key(): "Ann"}, by)
}

// The journal goes with the repo, or the organization, alone.
func TestSettingsLogDeleted(t *testing.T) {
	l := &logged{storage: statsServers(t, append(slices.Clone(statsTables), new(model.Org))...)[0], org: &model.Org{Name: "acme"}}
	require.NoError(t, l.OrgCreate(l.org))
	for _, name := range []string{"a", "b"} {
		repo := &model.Repo{UserID: 1, OrgID: l.org.ID, ForgeRemoteID: model.ForgeRemoteID(name), FullName: "acme/" + name, Owner: "acme", Name: name}
		require.NoError(t, l.CreateRepo(repo))
		require.NoError(t, l.SecretCreate(&model.Secret{RepoID: repo.ID, Name: "s", Value: "1"}, l.by))
		if name == "a" {
			l.repo = repo
		}
	}
	require.NoError(t, l.SecretCreate(&model.Secret{OrgID: l.org.ID, Name: "s", Value: "1"}, l.by))
	require.NoError(t, l.SecretCreate(&model.Secret{Name: "s", Value: "1"}, l.by))
	left := func() (all []string) {
		require.NoError(t, l.engine.Table("settings_log").Asc("id").Cols("level").Find(&all))
		return all
	}
	assert.Equal(t, []string{"repo", "repo", "org", "server"}, left())
	require.NoError(t, l.DeleteRepo(l.repo))
	assert.Empty(t, l.log(t, model.SettingsRepo, l.repo.ID, nil))
	assert.Equal(t, []string{"repo", "org", "server"}, left())
	require.NoError(t, l.OrgDelete(l.org.ID, orgRepoIDs(t, l.storage, l.org.ID)))
	assert.Equal(t, []string{"server"}, left())
}

// TestSettingsLogOrder: of changes made at once the journal tells what each left to the
// next.
func TestSettingsLogOrder(t *testing.T) {
	l := newLogged(t)
	of := model.SettingsOf{Level: model.SettingsRepo, ID: l.repo.ID}
	var all sync.WaitGroup
	for i := range 6 {
		all.Go(func() {
			_, _, err := l.SettingsPatch(of, model.TimeoutMinutes.Patch(int64(i+1)), "", false, l.by)
			assert.NoError(t, err)
		})
	}
	all.Wait()
	log := l.log(t, model.SettingsRepo, l.repo.ID, nil)
	require.Len(t, log, 6)
	for i := range log[1:] {
		assert.Equal(t, log[i+1].Is, log[i].Was)
	}
}

// TestSecretChangesKept: of two changes of a secret or a registry at once, each of what
// was read before the other, both hold in either order, and each is told by who made it.
func TestSecretChangesKept(t *testing.T) {
	l := newLogged(t)
	bob := model.ChangedBy{UserID: 4, Login: "Bob"}
	pull := func(s *model.Secret) error { s.Events = []model.WebhookEvent{model.EventPull}; return nil }
	password := func(r *model.Registry) error { r.Password, r.NewPassword = "2", true; return nil }
	username := func(r *model.Registry) error { r.Username = "v"; return nil }
	for i, order := range []string{"value first", "value last", "at once", "at once", "at once", "at once", "at once", "at once"} {
		name := fmt.Sprintf("s%d", i)
		secret := &model.Secret{RepoID: l.repo.ID, Name: name, Value: "1", Images: []string{"plugin"}, Events: []model.WebhookEvent{model.EventPush, model.EventPull}}
		registry := &model.Registry{RepoID: l.repo.ID, Address: name, Username: "u", Password: "1"}
		require.NoError(t, l.SecretCreate(secret, l.by))
		require.NoError(t, l.RegistryCreate(registry, l.by))
		secret2, registry2 := *secret, *registry
		value := func() {
			assert.NoError(t, l.SecretUpdate(secret, l.by, newValue("2")))
			assert.NoError(t, l.RegistryUpdate(registry, l.by, password))
		}
		rest := func() {
			assert.NoError(t, l.SecretUpdate(&secret2, bob, pull))
			assert.NoError(t, l.RegistryUpdate(&registry2, bob, username))
		}
		switch order {
		case "value first":
			value()
			rest()
		case "value last":
			rest()
			value()
		default:
			var both sync.WaitGroup
			both.Go(value)
			both.Go(rest)
			both.Wait()
		}

		kept, err := l.SecretFind(l.repo, name)
		require.NoError(t, err)
		assert.Equal(t, "2", kept.Value, order)
		assert.Equal(t, []model.WebhookEvent{model.EventPull}, kept.Events, order)
		assert.Equal(t, []string{"plugin"}, kept.Images, order)
		login, err := l.RegistryFind(l.repo, name)
		require.NoError(t, err)
		assert.Equal(t, []string{"2", "v"}, []string{login.Password, login.Username}, order)

		told := make(map[string]int)
		for _, e := range l.log(t, model.SettingsRepo, l.repo.ID, nil) {
			if e.Name == name && e.Action == model.SettingsSet {
				told[fmt.Sprintf("%s: %s %s -> %s", e.Login, e.Key, e.Was, e.Is)]++
			}
		}
		assert.Equal(t, map[string]int{
			`Ann: secrets  -> {"value":"new"}`:                                               1,
			`Ann: registries  -> {"password":"new"}`:                                         1,
			`Bob: secrets {"events":["pull_request","push"]} -> {"events":["pull_request"]}`: 1,
			`Bob: registries {"username":"u"} -> {"username":"v"}`:                           1,
		}, told, order)

		no := errors.New("no")
		assert.ErrorIs(t, l.SecretUpdate(secret, l.by, func(s *model.Secret) error { s.Value = "3"; return no }), no)
		kept, err = l.SecretFind(l.repo, name)
		require.NoError(t, err)
		assert.Equal(t, "2", kept.Value, "a refused change changes nothing")
		require.NoError(t, l.SecretDelete(secret, l.by))
		assert.ErrorIs(t, l.SecretUpdate(secret, l.by, newValue("3")), types.ErrRecordNotExist)
	}
}

// TestRegistryAddressLogged: that a registry got another address, and nothing else, is in
// the journal of its repo or organization.
func TestRegistryAddressLogged(t *testing.T) {
	l := newLogged(t)
	for level, registry := range map[model.SettingsLevel]*model.Registry{
		model.SettingsRepo: {RepoID: l.repo.ID}, model.SettingsOrg: {OrgID: l.org.ID},
	} {
		registry.Address, registry.Username, registry.Password = "docker.io", "u", "p"
		require.NoError(t, l.RegistryCreate(registry, l.by))
		require.NoError(t, l.RegistryUpdate(registry, l.by, func(r *model.Registry) error { r.Address = "ghcr.io"; return nil }))
		log := l.log(t, level, registry.RepoID+registry.OrgID, nil)
		require.Len(t, log, 2, level)
		assert.Equal(t, []string{"docker.io", `{"address":"docker.io"}`, `{"address":"ghcr.io"}`}, []string{log[0].Name, log[0].Was, log[0].Is}, level)
	}
}

// TestOrgDeleteWhileChanged: a change of the settings at the same time leaves no entry of
// an organization there is not.
func TestOrgDeleteWhileChanged(t *testing.T) {
	l := newLogged(t)
	for i := range 20 {
		org := &model.Org{Name: fmt.Sprintf("org%d", i)}
		require.NoError(t, l.OrgCreate(org))
		of := model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}
		var both sync.WaitGroup
		for minutes := range int64(3) {
			both.Go(func() {
				if _, _, err := l.SettingsPatch(of, model.TimeoutMinutes.Patch(minutes+1), "", false, l.by); err != nil {
					assert.ErrorIs(t, err, types.ErrRecordNotExist)
				}
			})
		}
		both.Go(func() { assert.NoError(t, l.OrgDelete(org.ID, orgRepoIDs(t, l.storage, org.ID))) })
		both.Wait()
		assert.Empty(t, l.log(t, model.SettingsOrg, org.ID, nil))
	}
}
