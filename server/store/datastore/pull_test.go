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
		new(model.Registry), new(model.Redirection), new(model.Pipeline), new(model.Pull), new(model.PullSync),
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
	saved, err := store.PullSave(pull)
	require.NoError(t, err)
	require.True(t, saved)
	assert.EqualValues(t, 1, pull.Rev)
	found, err := store.PullFind(repo.ID, 7)
	require.NoError(t, err)
	assert.Equal(t, pull, found)

	saved, err = store.PullSave(&model.Pull{RepoID: repo.ID, Number: 7, State: model.PullOpen})
	require.NoError(t, err)
	assert.False(t, saved, "stored already")
	saved, err = store.PullSave(&model.Pull{RepoID: repo.ID + 100, Number: 7, State: model.PullOpen})
	require.NoError(t, err)
	assert.False(t, saved, "of no repo")

	stale := *found
	found.State, found.Draft, found.MergedAt, found.ClosedAt = model.PullMerged, false, 9, 9
	saved, err = store.PullSave(found)
	require.NoError(t, err)
	require.True(t, saved)
	stale.Title = "older"
	saved, err = store.PullSave(&stale)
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
		_, err := store.PullSave(&model.Pull{RepoID: repo.ID, Number: n, State: model.PullOpen})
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
				saved, err := store.PullSave(&mine)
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
		ids, err := store.PullSyncsDue(now, 10)
		require.NoError(t, err)
		return ids
	}
	assert.Equal(t, []int64{repo.ID, other.ID}, due(0), "the active ones never read")

	_, err := store.PullSyncGet(repo.ID)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
	save := func(sync model.PullSync) bool {
		again, err := store.PullSyncSave(&sync)
		require.NoError(t, err)
		return again
	}
	assert.False(t, save(model.PullSync{RepoID: repo.ID, SeededAt: 10, ListSyncedAt: 10, DueAt: 70}))
	assert.Equal(t, []int64{other.ID}, due(69))
	assert.Equal(t, []int64{other.ID, repo.ID}, due(70), "the longest due first")

	// asked while it is read: due still once the read ends
	read, err := store.PullSyncGet(repo.ID)
	require.NoError(t, err)
	require.NoError(t, store.PullSyncAsk(repo.ID))
	read.ListSyncedAt, read.DueAt, read.Error, read.ErrorAt = 80, 140, "down", 80
	assert.True(t, save(*read), "asked since it was read")
	now, err := store.PullSyncGet(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, &model.PullSync{RepoID: repo.ID, SeededAt: 10, ListSyncedAt: 80, Error: "down", ErrorAt: 80, Asks: 1}, now)

	now.DueAt, now.Error, now.ErrorAt = 140, "", 0
	assert.False(t, save(*now))
	older := *now
	older.ListSyncedAt, older.DueAt = 79, 0
	assert.False(t, save(older), "an older read")
	kept, err := store.PullSyncGet(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, now, kept)

	assert.False(t, save(model.PullSync{RepoID: 999}))
	_, err = store.PullSyncGet(999)
	assert.ErrorIs(t, err, types.ErrRecordNotExist, "of no repo")
}

// TestPullsOfDeletedRepo: a repo goes with its pull requests, those of the
// others stay.
func TestPullsOfDeletedRepo(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	for _, r := range []*model.Repo{repo, other} {
		saved, err := store.PullSave(&model.Pull{RepoID: r.ID, Number: 1, State: model.PullOpen})
		require.NoError(t, err)
		require.True(t, saved)
		_, err = store.PullSyncSave(&model.PullSync{RepoID: r.ID, SeededAt: 1})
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
		require.NoError(t, store.ofRepo(repo.ID, func(sess *xorm.Session) error {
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
			ok, err := store.PullSave(&model.Pull{RepoID: repo.ID, Number: 1, State: model.PullOpen})
			assert.NoError(t, err)
			saved <- ok
		}()
		go func() {
			_, err := store.PullSyncSave(&model.PullSync{RepoID: repo.ID})
			synced <- err
		}()
		time.Sleep(wait)
		require.NoError(t, sess.Commit())
		assert.False(t, <-saved)
		assert.NoError(t, <-synced)
		assertNone(t, store)
	})
}
