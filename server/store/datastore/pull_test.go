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
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// newPullStore is a store with an active repo, of several connections where
// the database takes several writes at once.
func newPullStore(t *testing.T) (*storage, *model.Repo) {
	t.Helper()
	store, closer := newTestStore(t, new(model.Org), new(model.Repo), new(model.Secret), new(model.Config), new(model.Perm),
		new(model.Registry), new(model.Redirection), new(model.Pipeline), new(model.Pull), new(model.PullSync), new(model.PullAsk), new(model.PullLimit),
		new(model.StatsPipeline), new(model.StatsDay))
	t.Cleanup(closer)
	if driver, _ := testDriverConfig(); driver != "sqlite3" {
		store.engine.SetMaxOpenConns(8)
	}
	return store, newPullRepo(t, store, "a", true)
}

func newPullRepo(t *testing.T, store *storage, name string, active bool) *model.Repo {
	t.Helper()
	repo := &model.Repo{UserID: 1, Owner: "o", Name: name, FullName: "o/" + name, ForgeRemoteID: model.ForgeRemoteID(name), IsActive: active}
	require.NoError(t, store.CreateRepo(repo))
	return repo
}

func TestPullSave(t *testing.T) {
	store, repo := newPullStore(t)
	_, err := store.PullFind(repo.ID, 7)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)

	pull := &model.Pull{
		RepoID: repo.ID, Number: 7, State: model.PullOpen, Title: "Fix it 🎉", Author: "anna", AuthorAvatar: "https://a", Draft: true,
		URL: "https://f/7", HeadSHA: "a1", HeadRef: "fix", BaseRef: "main", CreatedAt: 1, ForgeUpdatedAt: 2, SyncedAt: 3,
	}
	saved, err := store.PullSave(repo, pull)
	require.NoError(t, err)
	require.True(t, saved)
	assert.EqualValues(t, 1, pull.Rev)
	found, err := store.PullFind(repo.ID, 7)
	require.NoError(t, err)
	assert.Equal(t, pull, found)

	saved, err = store.PullSave(repo, &model.Pull{Number: 7, State: model.PullOpen})
	require.NoError(t, err)
	assert.False(t, saved, "stored already")
	saved, err = store.PullSave(&model.Repo{ID: repo.ID + 100}, &model.Pull{Number: 7, State: model.PullOpen})
	require.NoError(t, err)
	assert.False(t, saved, "of no repo")
	saved, err = store.PullSave(&model.Repo{ID: repo.ID, ForgeRemoteID: "before"}, &model.Pull{Number: 8, State: model.PullOpen})
	require.NoError(t, err)
	assert.False(t, saved, "read of another repo of the forge")

	stale := *found
	found.State, found.Draft, found.MergedAt, found.ClosedAt = model.PullMerged, false, 9, 9
	saved, err = store.PullSave(repo, found)
	require.NoError(t, err)
	require.True(t, saved)
	stale.Title = "older"
	saved, err = store.PullSave(repo, &stale)
	require.NoError(t, err)
	assert.False(t, saved, "written since it was read")
	deleted, err := store.PullDelete(&stale)
	require.NoError(t, err)
	assert.False(t, deleted, "written since it was read")
	now, err := store.PullFind(repo.ID, 7)
	require.NoError(t, err)
	assert.Equal(t, found, now, "with its zero values")
	assert.EqualValues(t, 2, now.Rev)

	open, err := store.PullsOpen(repo.ID)
	require.NoError(t, err)
	assert.Empty(t, open)
	for _, n := range []int64{30, 4} {
		_, err := store.PullSave(repo, &model.Pull{Number: n, State: model.PullOpen})
		require.NoError(t, err)
	}
	open, err = store.PullsOpen(repo.ID)
	require.NoError(t, err)
	require.Len(t, open, 2)
	assert.Equal(t, []int64{4, 30}, []int64{open[0].Number, open[1].Number})

	deleted, err = store.PullDelete(open[0])
	require.NoError(t, err)
	assert.True(t, deleted)
}

// TestPullSaveAtOnce: of the writes made at once of a row as it was read,
// one holds.
func TestPullSaveAtOnce(t *testing.T) {
	store, repo := newPullStore(t)
	for _, rev := range []int64{0, 1} {
		row := model.Pull{RepoID: repo.ID, Number: 7, State: model.PullOpen}
		if rev != 0 {
			found, err := store.PullFind(repo.ID, 7)
			require.NoError(t, err)
			row = *found
		}
		var won atomic.Int32
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				mine := row
				mine.Title = fmt.Sprint("written by ", i)
				saved, err := store.PullSave(repo, &mine)
				assert.NoError(t, err)
				if saved {
					won.Add(1)
				}
			})
		}
		wg.Wait()
		assert.EqualValues(t, 1, won.Load(), "rev %d", rev)
	}
}

func TestPullSync(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	newPullRepo(t, store, "off", false)
	due := func(now int64) []int64 {
		ids, err := store.PullSyncsDue(now, nil, 10)
		require.NoError(t, err)
		return ids
	}
	dueBut := func(now, but int64) []int64 {
		ids, err := store.PullSyncsDue(now, []int64{but}, 10)
		require.NoError(t, err)
		return ids
	}
	assert.Equal(t, []int64{repo.ID, other.ID}, due(0), "the active ones never read")

	_, err := store.PullSyncGet(repo.ID)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
	save := func(sync model.PullSync) bool {
		again, err := store.PullSyncSave(repo, &sync)
		require.NoError(t, err)
		return again
	}
	assert.False(t, save(model.PullSync{RepoID: repo.ID, SeededAt: 10, ListSyncedAt: 10, DueAt: 70}))
	assert.Equal(t, []int64{other.ID}, due(69))
	assert.Equal(t, []int64{other.ID, repo.ID}, due(70), "the longest due first")

	assert.Equal(t, []int64{repo.ID}, dueBut(70, other.ID), "without those queued")

	// asked while it is read: due still once the read ends
	ask := func(now int64) bool {
		due, err := store.PullSyncAsk(repo.ID, 0, now, 30)
		require.NoError(t, err)
		return due
	}
	get := func() *model.PullSync {
		sync, err := store.PullSyncGet(repo.ID)
		require.NoError(t, err)
		return sync
	}
	read := get()
	assert.True(t, ask(75))
	read.TriedAt, read.ListSyncedAt, read.DueAt, read.Calls = 80, 80, 140, 3
	assert.True(t, save(*read), "asked since it was read")
	assert.Equal(t, &model.PullSync{RepoID: repo.ID, SeededAt: 10, ListSyncedAt: 80, TriedAt: 80, Calls: 3, Asks: 1}, get())
	read = get()
	read.DueAt = 140
	assert.False(t, save(*read))

	// a read that failed is made again once retry passed, not before
	read = get()
	ask(85)
	read.TriedAt, read.Error, read.ErrorAt, read.DueAt = 90, "down", 90, 390
	assert.True(t, save(*read))
	assert.EqualValues(t, 390, get().DueAt)
	assert.False(t, ask(100))
	assert.EqualValues(t, 120, get().DueAt)
	assert.False(t, ask(110))
	assert.EqualValues(t, 120, get().DueAt, "not put off")
	assert.True(t, ask(120))

	older := *get()
	older.TriedAt, older.Error = 89, ""
	kept := get()
	assert.False(t, save(older), "an older read")
	assert.Equal(t, kept, get())

	again, err := store.PullSyncSave(&model.Repo{ID: 999}, &model.PullSync{})
	require.NoError(t, err)
	assert.False(t, again)
	_, err = store.PullSyncGet(999)
	assert.ErrorIs(t, err, types.ErrRecordNotExist, "of no repo")

	behind := func(since int64) int64 {
		n, err := store.PullSyncsBehind(since)
		require.NoError(t, err)
		return n
	}
	assert.EqualValues(t, 1, behind(80), "one never read; not the one not active")
	assert.EqualValues(t, 2, behind(81))
}

// TestPullLimit: the repos of an owner whose token is limited are not due
// until then, but one never tried; those of the others are.
func TestPullLimit(t *testing.T) {
	store, repo := newPullStore(t)
	fresh := newPullRepo(t, store, "b", true)
	other := newPullRepo(t, store, "c", true)
	other.UserID = 2
	require.NoError(t, store.UpdateRepo(other))
	for _, r := range []*model.Repo{repo, other} {
		_, err := store.PullSyncSave(r, &model.PullSync{TriedAt: 5, Calls: 4})
		require.NoError(t, err)
	}
	due := func(now int64) []int64 {
		ids, err := store.PullSyncsDue(now, nil, 10)
		require.NoError(t, err)
		return ids
	}
	until, err := store.PullLimit(1)
	require.NoError(t, err)
	assert.Zero(t, until)
	require.NoError(t, store.PullLimitSave(1, 100))
	require.NoError(t, store.PullLimitSave(1, 50), "known to last longer")
	until, err = store.PullLimit(1)
	require.NoError(t, err)
	assert.EqualValues(t, 100, until)
	assert.Equal(t, []int64{fresh.ID, other.ID}, due(99))
	assert.Equal(t, []int64{repo.ID, fresh.ID, other.ID}, due(100))
	require.NoError(t, store.PullLimitSave(1, 200))
	assert.Equal(t, []int64{fresh.ID, other.ID}, due(199))

	calls, err := store.PullSyncCalls(1, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 5, calls, "of the owner's repos, one for one never read")
	calls, err = store.PullSyncCalls(1, repo.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, calls)
}

// TestPullAsks: a pull request asked for waits until told, asked for again
// meanwhile still.
func TestPullAsks(t *testing.T) {
	store, repo := newPullStore(t)
	ask := func(number, now int64) {
		due, err := store.PullSyncAsk(repo.ID, number, now, 30)
		require.NoError(t, err)
		assert.True(t, due, "never read")
	}
	numbers := func() []int64 {
		asks, err := store.PullAsks(repo.ID)
		require.NoError(t, err)
		found := []int64{}
		for _, a := range asks {
			found = append(found, a.Number)
		}
		return found
	}
	ask(7, 1)
	ask(8, 2)
	ask(0, 3)
	assert.Equal(t, []int64{7, 8}, numbers())
	read, err := store.PullAsks(repo.ID)
	require.NoError(t, err)
	ask(7, 4)
	assert.Equal(t, []int64{8, 7}, numbers(), "the longest waiting first")
	require.NoError(t, store.PullAsksDone(read))
	assert.Equal(t, []int64{7}, numbers(), "asked for again since it was read")

	_, err = store.PullSyncAsk(repo.ID+100, 7, 1, 30)
	require.NoError(t, err)
	n, err := store.engine.Count(new(model.PullAsk))
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "none of no repo")
}

// TestPullsOfMovedRepo: a repo that is of another repo of the forge now loses
// the pull requests of the one before; one renamed keeps them.
func TestPullsOfMovedRepo(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	for _, r := range []*model.Repo{repo, other} {
		_, err := store.PullSave(r, &model.Pull{Number: 1, State: model.PullOpen})
		require.NoError(t, err)
		_, err = store.PullSyncSave(r, &model.PullSync{SeededAt: 1})
		require.NoError(t, err)
		_, err = store.PullSyncAsk(r.ID, 1, 1, 30)
		require.NoError(t, err)
	}
	count := func() (n int64) {
		for _, bean := range []any{new(model.Pull), new(model.PullSync), new(model.PullAsk)} {
			found, err := store.engine.Where("repo_id = ?", repo.ID).Count(bean)
			require.NoError(t, err)
			n += found
		}
		return n
	}
	before := *repo
	repo.Name, repo.FullName = "renamed", "o/renamed"
	require.NoError(t, store.UpdateRepo(repo))
	assert.EqualValues(t, 3, count())

	repo.ForgeRemoteID = "another"
	require.NoError(t, store.UpdateRepo(repo))
	assert.Zero(t, count())
	_, err := store.PullFind(other.ID, 1)
	assert.NoError(t, err)

	// a read of the one before that goes on
	saved, err := store.PullSave(&before, &model.Pull{Number: 2, State: model.PullOpen})
	require.NoError(t, err)
	assert.False(t, saved)
	_, err = store.PullSyncSave(&before, &model.PullSync{SeededAt: 1})
	require.NoError(t, err)
	assert.Zero(t, count())
}

// TestPullSyncFirstAtOnce: the first rows of two repos do not wait for each
// other.
func TestPullSyncFirstAtOnce(t *testing.T) {
	store, repo := newPullStore(t)
	if store.engine.DriverName() == "sqlite3" {
		t.Skip("one write at a time")
	}
	other := newPullRepo(t, store, "b", true)
	done := make(chan error, 1)
	require.NoError(t, store.ofRepo(repo.ID, "", func(sess *xorm.Session) error {
		if _, err := store.forUpdate(sess.Where("repo_id = ?", repo.ID)).Get(new(model.PullSync)); err != nil {
			return err
		}
		go func() {
			_, err := store.PullSyncSave(other, &model.PullSync{SeededAt: 1})
			done <- err
		}()
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(5 * time.Second):
			assert.Fail(t, "waits for the other repo")
		}
		_, err := sess.Insert(&model.PullSync{RepoID: repo.ID})
		return err
	}))
}

// TestPullsOfDeletedRepo: a repo goes with its pull requests, those of the
// others stay.
func TestPullsOfDeletedRepo(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	for _, r := range []*model.Repo{repo, other} {
		saved, err := store.PullSave(r, &model.Pull{Number: 1, State: model.PullOpen})
		require.NoError(t, err)
		require.True(t, saved)
		_, err = store.PullSyncSave(r, &model.PullSync{SeededAt: 1})
		require.NoError(t, err)
	}
	require.NoError(t, store.DeleteRepo(repo))
	for _, bean := range []any{new(model.Pull), new(model.PullSync)} {
		n, err := store.engine.Count(bean)
		require.NoError(t, err)
		assert.EqualValues(t, 1, n, "%T", bean)
	}
	_, err := store.PullFind(other.ID, 1)
	assert.NoError(t, err)
}

// TestPullsOfRepoDeletedMeanwhile: of a write of a pull request and the
// deletion of its repo at once, whichever comes first, no row is left.
func TestPullsOfRepoDeletedMeanwhile(t *testing.T) {
	const wait = 200 * time.Millisecond
	assertNone := func(t *testing.T, store *storage) {
		t.Helper()
		for _, bean := range []any{new(model.Pull), new(model.PullSync)} {
			n, err := store.engine.Count(bean)
			require.NoError(t, err)
			assert.Zero(t, n, "%T", bean)
		}
	}

	t.Run("the write first", func(t *testing.T) {
		store, repo := newPullStore(t)
		deleted := make(chan error, 1)
		require.NoError(t, store.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			go func() { deleted <- store.DeleteRepo(repo) }()
			select {
			case err := <-deleted:
				deleted <- err
				assert.Fail(t, "the repo is deleted while a write holds it")
			case <-time.After(wait):
			}
			if _, err := sess.Insert(&model.PullSync{RepoID: repo.ID}); err != nil {
				return err
			}
			_, err := sess.Insert(&model.Pull{RepoID: repo.ID, Number: 1, State: model.PullOpen, Rev: 1})
			return err
		}))
		require.NoError(t, <-deleted)
		assertNone(t, store)
	})

	t.Run("the deletion first", func(t *testing.T) {
		store, repo := newPullStore(t)
		sess := store.engine.NewSession()
		defer sess.Close()
		require.NoError(t, sess.Begin())
		require.NoError(t, deleteRepoRow(sess, repo.ID))
		saved := make(chan bool, 1)
		synced := make(chan error, 1)
		go func() {
			ok, err := store.PullSave(repo, &model.Pull{Number: 1, State: model.PullOpen})
			assert.NoError(t, err)
			saved <- ok
		}()
		go func() {
			_, err := store.PullSyncSave(repo, &model.PullSync{})
			synced <- err
		}()
		time.Sleep(wait)
		require.NoError(t, sess.Commit())
		assert.False(t, <-saved)
		assert.NoError(t, <-synced)
		assertNone(t, store)
	})
}
