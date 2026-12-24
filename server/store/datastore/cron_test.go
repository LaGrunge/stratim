// Copyright 2022 Woodpecker Authors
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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func TestCronCreate(t *testing.T) {
	store, closer := newTestStore(t, new(model.Cron))
	defer closer()

	repo := &model.Repo{ID: 1, Name: "repo"}
	cron1 := &model.Cron{RepoID: repo.ID, CreatorID: 1, Name: "sync", NextExec: 10000, Schedule: "@every 1h"}
	assert.NoError(t, store.CronCreate(cron1, model.ChangedBy{}))
	assert.NotEqualValues(t, 0, cron1.ID)

	// cannot insert cron job with same repoID and title
	assert.ErrorIs(t, store.CronCreate(cron1, model.ChangedBy{}), types.ErrInsertDuplicateDetected)

	oldID := cron1.ID
	assert.NoError(t, store.CronDelete(repo, oldID, model.ChangedBy{}))
	cron1.ID = 0
	assert.NoError(t, store.CronCreate(cron1, model.ChangedBy{}))
	assert.NotEqual(t, oldID, cron1.ID)
}

func TestCronListNextExecute(t *testing.T) {
	store, closer := newTestStore(t, new(model.Cron), new(model.Repo))
	defer closer()

	repo1 := &model.Repo{Name: "aaaa", Owner: "a", FullName: "a/aaaa", ForgeRemoteID: "1", IsActive: true}
	repo2 := &model.Repo{Name: "bbbb", Owner: "a", FullName: "a/bbbb", ForgeRemoteID: "2", IsActive: false}
	assert.NoError(t, store.CreateRepo(repo1))
	assert.NoError(t, store.CreateRepo(repo2))

	jobs, err := store.CronListNextExecute(0, 10)
	assert.NoError(t, err)
	assert.Len(t, jobs, 0)

	now := time.Now().Unix()

	assert.NoError(t, store.CronCreate(&model.Cron{Schedule: "@every 1h", Name: "some", RepoID: repo1.ID, NextExec: now, Enabled: true}, model.ChangedBy{}))
	assert.NoError(t, store.CronCreate(&model.Cron{Schedule: "@every 1h", Name: "aaaa", RepoID: repo1.ID, NextExec: now, Enabled: true}, model.ChangedBy{}))
	assert.NoError(t, store.CronCreate(&model.Cron{Schedule: "@every 1h", Name: "bbbb", RepoID: repo1.ID, NextExec: now, Enabled: true}, model.ChangedBy{}))
	assert.NoError(t, store.CronCreate(&model.Cron{Schedule: "@every 1h", Name: "none", RepoID: repo1.ID, NextExec: now + 1000, Enabled: true}, model.ChangedBy{}))
	assert.NoError(t, store.CronCreate(&model.Cron{Schedule: "@every 1h", Name: "test", RepoID: repo1.ID, NextExec: now + 2000, Enabled: true}, model.ChangedBy{}))
	assert.NoError(t, store.CronCreate(&model.Cron{Schedule: "@every 1h", Name: "disabled-repo", RepoID: repo2.ID, NextExec: now, Enabled: true}, model.ChangedBy{}))
	assert.NoError(t, store.CronCreate(&model.Cron{Schedule: "@every 1h", Name: "disabled-cron", RepoID: repo1.ID, NextExec: now, Enabled: false}, model.ChangedBy{}))

	jobs, err = store.CronListNextExecute(now, 10)
	assert.NoError(t, err)
	assert.Len(t, jobs, 3)

	jobs, err = store.CronListNextExecute(now+1500, 10)
	assert.NoError(t, err)
	assert.Len(t, jobs, 4)
}

// The longest due come first: those that cannot start do not keep the others
// from it.
func TestCronListOrder(t *testing.T) {
	store, closer := newTestStore(t, new(model.Cron), new(model.Repo))
	defer closer()
	repo := &model.Repo{Name: "a", Owner: "a", FullName: "a/a", ForgeRemoteID: "1", IsActive: true}
	off := &model.Repo{Name: "b", Owner: "a", FullName: "a/b", ForgeRemoteID: "2"}
	require.NoError(t, store.CreateRepo(repo))
	require.NoError(t, store.CreateRepo(off))
	for _, c := range []*model.Cron{
		{Name: "later", RepoID: repo.ID, NextExec: 300, DueAt: 200, RetryAt: 220, Enabled: true},
		{Name: "first", RepoID: repo.ID, NextExec: 100, Enabled: true},
		{Name: "second", RepoID: repo.ID, NextExec: 200, DueAt: 100, RetryAt: 210, Enabled: true},
		{Name: "disabled", RepoID: repo.ID, NextExec: 50, DueAt: 100, RetryAt: 210},
		{Name: "inactive", RepoID: off.ID, NextExec: 50, DueAt: 100, RetryAt: 210, Enabled: true},
	} {
		c.Schedule = "@daily"
		require.NoError(t, store.CronCreate(c, model.ChangedBy{}))
	}
	names := func(crons []*model.Cron, err error) (names []string) {
		require.NoError(t, err)
		for _, c := range crons {
			names = append(names, c.Name)
		}
		return names
	}
	assert.Equal(t, []string{"first", "second"}, names(store.CronListNextExecute(300, 2)))
	assert.Equal(t, []string{"first"}, names(store.CronListNextExecute(150, 2)))
	assert.Equal(t, []string{"second", "later"}, names(store.CronListRetry(220, 2)))
	assert.Equal(t, []string{"second"}, names(store.CronListRetry(219, 2)))
	assert.Empty(t, names(store.CronListRetry(209, 2)))
}

// Of those that read the same, one changes when the cron runs. What a user saves
// meanwhile and what the scheduler does leave each other alone.
func TestCronSetRun(t *testing.T) {
	store, closer := newTestStore(t, new(model.Cron))
	defer closer()
	repo := &model.Repo{ID: 1}
	require.NoError(t, store.CronCreate(&model.Cron{RepoID: 1, Name: "nightly", NextExec: 1000, Schedule: "@daily", Enabled: true, Managed: true}, model.ChangedBy{}))
	get := func() *model.Cron {
		c, err := store.CronFind(repo, 1)
		require.NoError(t, err)
		return c
	}
	set := func(was *model.Cron, change func(*model.Cron)) bool {
		is := *was
		change(&is)
		ok, err := store.CronSetRun(was, &is)
		require.NoError(t, err)
		return ok
	}
	owe := func(c *model.Cron) {
		c.DueAt, c.NextExec, c.RetryAt, c.RetryUntil, c.Tries = 1000, 2000, 1060, 1700, 1
		c.MissedAt, c.MissedReason = 1000, model.CronMissedForge
	}

	read := get()
	assert.True(t, set(read, owe))
	assert.False(t, set(read, owe), "another did")
	got := get()
	assert.EqualValues(t, []int64{1000, 2000, 1060, 1700, 1, 1000},
		[]int64{got.DueAt, got.NextExec, got.RetryAt, got.RetryUntil, int64(got.Tries), got.MissedAt})
	assert.Equal(t, model.CronMissedForge, got.MissedReason)

	for name, change := range map[string]func(*model.Cron){
		"next_exec": func(c *model.Cron) { c.NextExec-- },
		"due_at":    func(c *model.Cron) { c.DueAt-- },
		"retry_at":  func(c *model.Cron) { c.RetryAt-- },
		"enabled":   func(c *model.Cron) { c.Enabled = !c.Enabled },
	} {
		stale := *got
		change(&stale)
		assert.False(t, set(&stale, func(c *model.Cron) { c.Tries++ }), "read with another %s", name)
	}

	// a setting saved from what was read before
	read.Branch = "next"
	require.NoError(t, store.CronUpdate(repo, read.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *read; return nil }))
	assert.Equal(t, "next", get().Branch)
	assert.EqualValues(t, 1000, get().DueAt)
	assert.EqualValues(t, 2000, get().NextExec)

	// the scheduler, from what it read before, does not undo it
	assert.True(t, set(got, func(c *model.Cron) { c.RetryAt++ }))
	assert.Equal(t, "next", get().Branch)

	// a new schedule: no run is owed any more, one is still missed
	owing, changed := get(), get()
	changed.Schedule, changed.NextExec, changed.Rescheduled = "@hourly", 3000, true
	require.NoError(t, store.CronUpdate(repo, changed.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *changed; return nil }))
	got = get()
	assert.EqualValues(t, []int64{0, 3000, 0, 0, 0, 1000},
		[]int64{got.DueAt, got.NextExec, got.RetryAt, got.RetryUntil, int64(got.Tries), got.MissedAt})
	assert.False(t, set(owing, func(c *model.Cron) { c.RetryAt++ }))

	// disabled: the same
	assert.True(t, set(get(), owe))
	owing = get()
	off := get()
	off.Enabled = false
	require.NoError(t, store.CronUpdate(repo, off.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *off; return nil }))
	assert.Zero(t, get().DueAt)
	assert.EqualValues(t, 2000, get().NextExec)
	assert.False(t, set(owing, func(c *model.Cron) { c.RetryAt++ }))

	assert.True(t, set(get(), func(c *model.Cron) { c.NextExec++; c.MissedAt, c.MissedReason = 0, "" }))
	assert.Zero(t, get().MissedAt)
	assert.Empty(t, get().MissedReason)
}

// A name is taken if the database would not store it again: MariaDB takes
// Nightly for nightly.
func TestCronNameTaken(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Cron))
	defer closer()
	repo := &model.Repo{ID: 1}
	cron := &model.Cron{RepoID: 1, Name: "nightly", Schedule: "@daily"}
	require.NoError(t, store.CronCreate(cron, model.ChangedBy{}))
	for _, name := range []string{"nightly", "Nightly", "nightl\u00fd", "other"} {
		taken, err := store.CronNameTaken(repo, name, 0)
		require.NoError(t, err)
		again := &model.Cron{RepoID: 1, Name: name, Schedule: "@daily"}
		err = store.CronCreate(again, model.ChangedBy{})
		assert.Equal(t, errors.Is(err, types.ErrInsertDuplicateDetected), taken, name)
		if err == nil {
			require.NoError(t, store.CronDelete(repo, again.ID, model.ChangedBy{}))
		}
	}
	taken, err := store.CronNameTaken(repo, "nightly", cron.ID)
	require.NoError(t, err)
	assert.False(t, taken, "its own")
	taken, err = store.CronNameTaken(&model.Repo{ID: 2}, "nightly", 0)
	require.NoError(t, err)
	assert.False(t, taken, "of another repo")
}

// The variables there may be are all stored.
func TestCronManyVariables(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Cron))
	defer closer()
	cron := &model.Cron{RepoID: 1, Name: "nightly", Schedule: "@daily", Variables: map[string]string{"A": strings.Repeat("a", 1<<16-1-len(`{"A":""}`))}}
	require.NoError(t, store.CronCreate(cron, model.ChangedBy{}))
	got, err := store.CronFind(&model.Repo{ID: 1}, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, cron.Variables, got.Variables)
}

// A cron renamed to another one's name is refused as a new one of that name is.
func TestCronRenamedToOneTaken(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Cron))
	defer closer()
	repo := &model.Repo{ID: 1}
	taken, cron := &model.Cron{RepoID: 1, Name: "nightly", Schedule: "@daily"}, &model.Cron{RepoID: 1, Name: "weekly", Schedule: "@daily"}
	require.NoError(t, store.CronCreate(taken, model.ChangedBy{}))
	require.NoError(t, store.CronCreate(cron, model.ChangedBy{}))

	cron.Name = "nightly"
	assert.ErrorIs(t, store.CronUpdate(repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }), types.ErrInsertDuplicateDetected)
	got, err := store.CronFind(repo, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, "weekly", got.Name)
}

func TestCronRunMade(t *testing.T) {
	store, closer := newTestStore(t, new(model.Cron), new(model.Repo), new(model.Pipeline))
	defer closer()
	for _, p := range []*model.Pipeline{
		{RepoID: 1, Number: 1, Event: model.EventCron, Cron: "nightly", Timestamp: 900},
		{RepoID: 1, Number: 2, Event: model.EventCron, Cron: "other", Timestamp: 1000},
		{RepoID: 1, Number: 3, Event: model.EventPush, Cron: "nightly", Timestamp: 1000},
		{RepoID: 2, Number: 1, Event: model.EventCron, Cron: "nightly", Timestamp: 1000},
	} {
		_, err := store.engine.Insert(p)
		require.NoError(t, err)
	}
	early := &model.Cron{RepoID: 1, Name: "nightly", DueAt: time.Now().Add(time.Hour).Unix()}
	_, err := store.engine.Insert(&model.Pipeline{RepoID: 1, Number: 9, Event: model.EventCron, Cron: "nightly", Timestamp: early.DueAt})
	require.NoError(t, err)
	_, err = store.CronRunMade(early)
	require.ErrorIs(t, err, types.ErrRecordNotExist, "made before the run was due")

	cron := &model.Cron{RepoID: 1, Name: "nightly", DueAt: 1000}
	_, err = store.CronRunMade(cron)
	require.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = store.engine.Insert(&model.Pipeline{RepoID: 1, Number: 4, Event: model.EventCron, Cron: "nightly", Timestamp: 1000})
	require.NoError(t, err)
	p, err := store.CronRunMade(cron)
	require.NoError(t, err)
	assert.EqualValues(t, 4, p.Number)
}

func TestCronsOweNone(t *testing.T) {
	store, closer := newTestStore(t, new(model.Cron))
	defer closer()
	for _, repo := range []int64{1, 2} {
		require.NoError(t, store.CronCreate(&model.Cron{
			RepoID: repo, Name: "nightly", Schedule: "@daily", Enabled: true,
			NextExec: 2000, DueAt: 1000, RetryAt: 1100, RetryUntil: 1700, Tries: 2, MissedAt: 1000, MissedReason: model.CronMissedForge,
		}, model.ChangedBy{}))
	}
	require.NoError(t, store.CronsOweNone(&model.Repo{ID: 1}))
	require.NoError(t, store.CronsOweNone(&model.Repo{ID: 1}), "with none that owes")
	for repo, want := range map[int64][]int64{1: {0, 0, 0, 0, 2000, 1000}, 2: {1000, 1100, 1700, 2, 2000, 1000}} {
		c, err := store.CronFind(&model.Repo{ID: repo}, repo)
		require.NoError(t, err)
		assert.Equal(t, want, []int64{c.DueAt, c.RetryAt, c.RetryUntil, int64(c.Tries), c.NextExec, c.MissedAt})
	}
}

// Changes made at once are all kept.
func TestCronUpdateAtOnce(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Cron))
	defer closer()
	if driver, _ := testDriverConfig(); driver == "sqlite3" {
		// one in memory is of one connection
		engine, err := xorm.NewEngine(driver, filepath.Join(t.TempDir(), "crons.sqlite")+"?_busy_timeout=5000")
		require.NoError(t, err)
		defer engine.Close()
		store = &storage{engine: engine}
		require.NoError(t, engine.Sync(new(model.Repo), new(model.Cron), new(model.SettingsEntry)))
	}
	store.engine.SetMaxOpenConns(4)
	repo := &model.Repo{ID: 1}
	cron := &model.Cron{RepoID: 1, Name: "nightly", Schedule: "@daily", Enabled: true}
	require.NoError(t, store.CronCreate(cron, model.ChangedBy{}))

	var changes errgroup.Group
	for _, change := range []func(*model.Cron){
		func(c *model.Cron) { c.Enabled = false },
		func(c *model.Cron) { c.Branch = "next" },
		func(c *model.Cron) { c.Workflow = "build" },
	} {
		changes.Go(func() error {
			return store.CronUpdate(repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error {
				time.Sleep(20 * time.Millisecond)
				change(c)
				return nil
			})
		})
	}
	require.NoError(t, changes.Wait())
	got, err := store.CronFind(repo, cron.ID)
	require.NoError(t, err)
	assert.False(t, got.Enabled)
	assert.Equal(t, "next", got.Branch)
	assert.Equal(t, "build", got.Workflow)
}
