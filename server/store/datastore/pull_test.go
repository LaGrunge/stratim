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
	"cmp"
	"fmt"
	"strings"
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
		new(model.Cron), new(model.Registry), new(model.Redirection), new(model.UnrunPush), new(model.Pipeline), new(model.Pull), new(model.PullSync), new(model.PullAsk), new(model.PullLimit), new(model.PullThread), new(model.PullReviewSync), new(model.MainBreak), new(model.PullPerson), new(model.PullHistorySync),
		new(model.Workflow), new(model.Step),
		new(model.StatsPipeline), new(model.StatsDay), new(model.FlakeWorkflow), new(model.FlakeSeries), new(model.FlakeStep), new(model.FlakeFailure),
		new(model.FlakeDay), new(model.FlakeRepoDay), new(model.FlakeCode), new(model.FlakeLeft))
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

// savePull stores the pull request as given, unless the row was written since it
// was read.
func savePull(st *storage, repo *model.Repo, pull *model.Pull, read int64) (bool, error) {
	pull.Mergeable = cmp.Or(pull.Mergeable, model.PullMergeableUnknown)
	pull.MergeState = cmp.Or(pull.MergeState, model.PullMergeStateUnknown)
	_, is, err := st.PullApply(repo, pull.Number, read, func(row *model.Pull) bool {
		if row.Rev != pull.Rev {
			return false
		}
		*row = *pull
		return true
	}, nil)
	if is != nil {
		*pull = *is
	}
	return is != nil, err
}

func TestPullApply(t *testing.T) {
	store, repo := newPullStore(t)
	_, err := store.PullFind(repo.ID, 7)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)

	pull := &model.Pull{
		RepoID: repo.ID, Number: 7, State: model.PullOpen, Title: "Fix it 🎉", Author: "anna", AuthorAvatar: "https://a", Draft: true,
		URL: "https://f/7", HeadSHA: "a1", HeadRef: "fix", BaseRef: "main", CreatedAt: 1, ForgeUpdatedAt: 2, SyncedAt: 3,
	}
	saved, err := savePull(store, repo, pull, 0)
	require.NoError(t, err)
	require.True(t, saved)
	assert.EqualValues(t, 1, pull.Rev)
	found, err := store.PullFind(repo.ID, 7)
	require.NoError(t, err)
	assert.Equal(t, pull, found)

	saved, err = savePull(store, repo, &model.Pull{Number: 7, State: model.PullOpen}, 0)
	require.NoError(t, err)
	assert.False(t, saved, "stored already")
	saved, err = savePull(store, &model.Repo{ID: repo.ID + 100}, &model.Pull{Number: 7, State: model.PullOpen}, 0)
	require.NoError(t, err)
	assert.False(t, saved, "of no repo")
	saved, err = savePull(store, &model.Repo{ID: repo.ID, ForgeRemoteID: "before"}, &model.Pull{Number: 8, State: model.PullOpen}, 0)
	require.NoError(t, err)
	assert.False(t, saved, "read of another repo of the forge")

	stale := *found
	found.State, found.Draft, found.MergedAt, found.ClosedAt = model.PullMerged, false, 9, 9
	saved, err = savePull(store, repo, found, 0)
	require.NoError(t, err)
	require.True(t, saved)
	stale.Title = "older"
	saved, err = savePull(store, repo, &stale, 0)
	require.NoError(t, err)
	assert.False(t, saved, "written since it was read")
	deleted, err := store.PullDelete(repo, &stale, 0)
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
		_, err := savePull(store, repo, &model.Pull{Number: n, State: model.PullOpen}, 0)
		require.NoError(t, err)
	}
	open, err = store.PullsOpen(repo.ID)
	require.NoError(t, err)
	require.Len(t, open, 2)
	assert.Equal(t, []int64{4, 30}, []int64{open[0].Number, open[1].Number})

	deleted, err = store.PullDelete(repo, open[0], 0)
	require.NoError(t, err)
	assert.True(t, deleted)
}

// TestPullApplyAtOnce: of the writes made at once of a row as it was read,
// one holds.
func TestPullApplyAtOnce(t *testing.T) {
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
				saved, err := savePull(store, repo, &mine, 0)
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
		due, err := store.PullSyncAsk(&model.PullAsk{RepoID: repo.ID, Number: 0, AskedAt: now}, 30)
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
	until := func() int64 {
		limit, err := store.PullLimit(1)
		require.NoError(t, err)
		return limit.Until
	}
	assert.Zero(t, until())
	require.NoError(t, store.PullLimitSave(1, 100))
	require.NoError(t, store.PullLimitSave(1, 50), "known to last longer")
	assert.EqualValues(t, 100, until())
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
		due, err := store.PullSyncAsk(&model.PullAsk{RepoID: repo.ID, Number: number, AskedAt: now}, 30)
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

	_, err = store.PullSyncAsk(&model.PullAsk{RepoID: repo.ID + 100, Number: 7, AskedAt: 1}, 30)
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
		_, err := savePull(store, r, &model.Pull{Number: 1, State: model.PullOpen, Author: "anna"}, 0)
		require.NoError(t, err)
		_, err = store.PullSyncSave(r, &model.PullSync{SeededAt: 1})
		require.NoError(t, err)
		_, err = store.PullSyncAsk(&model.PullAsk{RepoID: r.ID, Number: 1, AskedAt: 1}, 30)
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
	saved, err := savePull(store, &before, &model.Pull{Number: 2, State: model.PullOpen}, 0)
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
		saved, err := savePull(store, r, &model.Pull{Number: 1, State: model.PullOpen, Author: "anna"}, 0)
		require.NoError(t, err)
		require.True(t, saved)
		_, err = store.PullSyncSave(r, &model.PullSync{SeededAt: 1})
		require.NoError(t, err)
		require.NoError(t, store.PullHistorySyncSave(r, &model.PullHistorySync{DueAt: 1}))
		_, _, err = store.PullApplyReview(r, 1, func(*model.Pull) ([]*model.PullThread, bool) {
			return []*model.PullThread{{ForgeID: "t1"}}, true
		}, nil)
		require.NoError(t, err)
		require.NoError(t, store.PullReviewAsk(r.ID, 5))
		_, err = store.engine.Insert(&model.MainBreak{RepoID: r.ID})
		require.NoError(t, err)
	}
	require.NoError(t, store.DeleteRepo(repo))
	for _, bean := range []any{new(model.Pull), new(model.PullSync), new(model.PullThread), new(model.PullReviewSync), new(model.MainBreak), new(model.PullPerson), new(model.PullHistorySync)} {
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
		require.NoError(t, store.deleteRepoRow(sess, repo.ID))
		saved := make(chan bool, 1)
		synced := make(chan error, 1)
		go func() {
			ok, err := savePull(store, repo, &model.Pull{Number: 1, State: model.PullOpen}, 0)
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

// TestPullReadOver: once a read of a repo began, an earlier one writes nothing.
func TestPullReadOver(t *testing.T) {
	store, repo := newPullStore(t)
	first, err := store.PullSyncBegin(repo)
	require.NoError(t, err)
	assert.EqualValues(t, 1, first.Reads)
	row := &model.Pull{Number: 1, State: model.PullOpen}
	saved, err := savePull(store, repo, row, first.Reads)
	require.NoError(t, err)
	require.True(t, saved)

	second, err := store.PullSyncBegin(repo)
	require.NoError(t, err)
	assert.EqualValues(t, 2, second.Reads)
	was := *row
	row.Title = "late"
	_, err = savePull(store, repo, row, first.Reads)
	assert.ErrorIs(t, err, types.ErrPullReadOver)
	_, err = savePull(store, repo, &model.Pull{Number: 2, State: model.PullOpen}, first.Reads)
	assert.ErrorIs(t, err, types.ErrPullReadOver)
	_, err = store.PullDelete(repo, row, first.Reads)
	assert.ErrorIs(t, err, types.ErrPullReadOver)
	_, err = store.PullSyncSave(repo, &model.PullSync{Reads: first.Reads, SeededAt: 9})
	assert.ErrorIs(t, err, types.ErrPullReadOver)
	open, err := store.PullsOpen(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []*model.Pull{&was}, open)
	sync, err := store.PullSyncGet(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, second, sync)

	saved, err = savePull(store, repo, row, second.Reads)
	require.NoError(t, err)
	assert.True(t, saved)
	_, err = store.PullSyncSave(repo, &model.PullSync{Reads: second.Reads, SeededAt: 9})
	require.NoError(t, err)

	_, err = store.PullSyncBegin(&model.Repo{ID: repo.ID, ForgeRemoteID: "before"})
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// TestPullDown: a forge that does not answer holds the repos of the owner back,
// but for one read at a time once it is asked again.
func TestPullDown(t *testing.T) {
	store, _ := newPullStore(t)
	get := func() model.PullLimit {
		limit, err := store.PullLimit(1)
		require.NoError(t, err)
		return *limit
	}
	require.NoError(t, store.PullDownSave(1, 10, 70, 10))
	assert.Equal(t, model.PullLimit{UserID: 1, Until: 70, DownSince: 10}, get())
	was := get()
	let, err := store.PullDownProbe(&was, 160)
	require.NoError(t, err)
	assert.True(t, let)
	let, err = store.PullDownProbe(&was, 161)
	require.NoError(t, err)
	assert.False(t, let, "another asks")
	require.NoError(t, store.PullDownSave(1, 80, 150, 80))
	assert.Equal(t, model.PullLimit{UserID: 1, Until: 150, DownSince: 10}, get(), "as long as the first")
	require.NoError(t, store.PullDownClear(1))
	assert.Equal(t, model.PullLimit{UserID: 1}, get())

	// a limit is not taken for a forge that is down
	require.NoError(t, store.PullLimitSave(1, 500))
	require.NoError(t, store.PullDownSave(1, 90, 150, 90))
	require.NoError(t, store.PullDownClear(1))
	assert.Equal(t, model.PullLimit{UserID: 1, Until: 500}, get())
}

// TestPullAskLatest: what the webhook told that is the latest by the forge's
// clock is kept, whichever came last.
func TestPullAskLatest(t *testing.T) {
	store, repo := newPullStore(t)
	for i, tt := range []struct{ ask, want model.PullAsk }{
		{model.PullAsk{UpdatedAt: 5}, model.PullAsk{UpdatedAt: 5}},
		{model.PullAsk{UpdatedAt: 9, Closed: true}, model.PullAsk{UpdatedAt: 9, Closed: true}},
		{model.PullAsk{UpdatedAt: 7}, model.PullAsk{UpdatedAt: 9, Closed: true}},
		{model.PullAsk{UpdatedAt: 11}, model.PullAsk{UpdatedAt: 11}},
	} {
		tt.ask.RepoID, tt.ask.Number, tt.ask.AskedAt = repo.ID, 7, int64(i)
		_, err := store.PullSyncAsk(&tt.ask, 30)
		require.NoError(t, err)
		asks, err := store.PullAsks(repo.ID)
		require.NoError(t, err)
		require.Len(t, asks, 1)
		tt.want.ID, tt.want.RepoID, tt.want.Number, tt.want.AskedAt, tt.want.Asks = asks[0].ID, repo.ID, 7, int64(i), int64(i+1)
		assert.Equal(t, tt.want, *asks[0])
	}
}

// TestPullApplyHead: a write of a pull request folds the CI of its head into
// it, one that changes nothing writes it only when the CI is another.
func TestPullApplyHead(t *testing.T) {
	store, repo := newPullStore(t)
	run := func(event model.WebhookEvent, number, commit string, status model.StatusValue, finished int64) *model.Pipeline {
		p := &model.Pipeline{
			RepoID: repo.ID, Event: event, Ref: "refs/pull/" + number + "/head", PullRequest: number, Commit: commit,
			Status: status, Started: 5, Finished: finished,
		}
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	same := func(*model.Pull) bool { return false }
	first := run(model.EventPull, "7", "a1", model.StatusFailure, 9)
	run(model.EventPull, "8", "a1", model.StatusSuccess, 10)
	run(model.EventPullClosed, "7", "a1", model.StatusSuccess, 11)

	_, is, err := store.PullApply(repo, 7, 0, same, nil)
	require.NoError(t, err)
	assert.Nil(t, is, "nothing is stored of a pull request nobody told of")

	pull := &model.Pull{Number: 7, State: model.PullOpen, HeadSHA: "a1"}
	saved, err := savePull(store, repo, pull, 0)
	require.NoError(t, err)
	require.True(t, saved)
	head := func() []any { return []any{pull.HeadPipelineID, pull.HeadStatus, pull.HeadFinishedAt, pull.Attempts} }
	assert.Equal(t, []any{first.ID, model.StatusFailure, int64(9), 1}, head())

	_, is, err = store.PullApply(repo, 7, 0, same, nil)
	require.NoError(t, err)
	assert.Nil(t, is, "nothing new")

	second := run(model.EventPull, "7", "a1", model.StatusRunning, 0)
	was, is, err := store.PullApply(repo, 7, 0, same, nil)
	require.NoError(t, err)
	require.NotNil(t, is)
	assert.Equal(t, first.ID, was.HeadPipelineID)
	pull = is
	assert.Equal(t, []any{second.ID, model.StatusRunning, int64(5), 2}, head())
	found, err := store.PullFind(repo.ID, 7)
	require.NoError(t, err)
	assert.Equal(t, is, found)

	pull.HeadSHA = "b2"
	_, err = savePull(store, repo, pull, 0)
	require.NoError(t, err)
	assert.Equal(t, []any{int64(0), model.StatusValue(""), int64(0), 0}, head(), "nothing ran on the new head")

	pull.HeadSHA = ""
	_, err = savePull(store, repo, pull, 0)
	require.NoError(t, err)
	assert.Equal(t, second.ID, pull.HeadPipelineID, "the newest there is, of no head told")
}

// TestPullApplyHeadAtOnce: of a push and a pipeline of the new head stored at
// once, whichever comes first, the row has the CI of the new head.
func TestPullApplyHeadAtOnce(t *testing.T) {
	store, repo := newPullStore(t)
	for i := range int64(20) {
		number, sha := i+1, fmt.Sprint("b", i)
		_, err := savePull(store, repo, &model.Pull{Number: number, State: model.PullOpen, HeadSHA: "a"}, 0)
		require.NoError(t, err)
		var wg sync.WaitGroup
		wg.Go(func() {
			_, _, err := store.PullApply(repo, number, 0, func(row *model.Pull) bool {
				row.HeadSHA = sha
				return true
			}, nil)
			assert.NoError(t, err)
		})
		p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PullRequest: fmt.Sprint(number), Ref: fmt.Sprintf("refs/pull/%d/head", number), Commit: sha, Status: model.StatusPending}
		wg.Go(func() {
			assert.NoError(t, store.CreatePipeline(p))
			_, _, err := store.PullApply(repo, number, 0, func(*model.Pull) bool { return false }, nil)
			assert.NoError(t, err)
		})
		wg.Wait()
		row, err := store.PullFind(repo.ID, number)
		require.NoError(t, err)
		assert.Equal(t, p.ID, row.HeadPipelineID, "pull request %d", number)
	}
}

// TestPullApplySettle: what follows from the whole row is settled after its CI
// is folded, also when nothing else changed.
func TestPullApplySettle(t *testing.T) {
	store, repo := newPullStore(t)
	var saw []model.StatusValue
	settle := func(row *model.Pull, _ model.PullAround) bool {
		saw = append(saw, row.HeadStatus)
		draft := row.HeadStatus == model.StatusFailure
		changed := row.Draft != draft
		row.Draft = draft
		return changed
	}
	push := func(row *model.Pull) bool {
		row.State, row.HeadSHA = model.PullOpen, "b"
		return true
	}
	p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PullRequest: "7", Commit: "b", Status: model.StatusFailure}
	require.NoError(t, store.CreatePipeline(p))
	_, is, err := store.PullApply(repo, 7, 0, push, settle)
	require.NoError(t, err)
	assert.True(t, is.Draft, "the CI of the head just pushed")

	same := func(*model.Pull) bool { return false }
	_, is, err = store.PullApply(repo, 7, 0, same, settle)
	require.NoError(t, err)
	assert.Nil(t, is, "nothing new")

	p.Status = model.StatusSuccess
	require.NoError(t, store.UpdatePipeline(p))
	_, is, err = store.PullApply(repo, 7, 0, same, settle)
	require.NoError(t, err)
	assert.False(t, is.Draft)
	assert.Equal(t, []model.StatusValue{model.StatusFailure, model.StatusFailure, model.StatusSuccess}, saw)

	_, is, err = store.PullApply(repo, 7, 0, same, func(row *model.Pull, _ model.PullAround) bool {
		row.Draft = true
		return true
	})
	require.NoError(t, err)
	require.NotNil(t, is, "what follows changed alone")
	found, err := store.PullFind(repo.ID, 7)
	require.NoError(t, err)
	assert.True(t, found.Draft)
}

// TestPullsBasePushed: a push to a branch makes unknown whether the open pull
// requests into it merge, not the others.
func TestPullsBasePushed(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	for _, r := range []*model.Repo{repo, other} {
		for number, row := range []model.Pull{
			{State: model.PullOpen, BaseRef: "main", Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady},
			{State: model.PullOpen, BaseRef: "next", Mergeable: model.PullMergeableYes},
			{State: model.PullMerged, BaseRef: "main", Mergeable: model.PullMergeableYes},
			{State: model.PullOpen, BaseRef: "main"},
			{State: model.PullOpen, BaseRef: "Main", Mergeable: model.PullMergeableYes},
		} {
			row.Number = int64(number + 1)
			_, err := savePull(store, r, &row, 0)
			require.NoError(t, err)
		}
	}
	n, err := store.PullsBasePushed(repo, "main", 77)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	revs := func(r *model.Repo) (revs []int64, known []bool) {
		for number := range int64(5) {
			row, err := store.PullFind(r.ID, number+1)
			require.NoError(t, err)
			revs, known = append(revs, row.Rev), append(known, row.Mergeable != model.PullMergeableUnknown || row.MergeState != model.PullMergeStateUnknown)
		}
		return revs, known
	}
	got, known := revs(repo)
	assert.Equal(t, []int64{2, 1, 1, 2, 1}, got)
	assert.Equal(t, []bool{false, true, true, false, true}, known)
	row, err := store.PullFind(repo.ID, 4)
	require.NoError(t, err)
	assert.EqualValues(t, 77, row.MergeResetAt, "unknown before, and since then again")
	got, _ = revs(other)
	assert.Equal(t, []int64{1, 1, 1, 1, 1}, got)
}

// TestPullDeleteAfterCI: a pull request the forge does not tell of any more is
// deleted though its CI changed since it was read, not one it told of since.
func TestPullDeleteAfterCI(t *testing.T) {
	store, repo := newPullStore(t)
	for _, tt := range []struct {
		name    string
		since   func(*model.Pull) bool
		deleted bool
	}{
		{"its CI changed", func(*model.Pull) bool { return false }, true},
		{"updated", func(row *model.Pull) bool { row.ForgeUpdatedAt++; return true }, false},
		{"told of with no time", func(row *model.Pull) bool { row.SyncedAt++; return true }, false},
		{"closed", func(row *model.Pull) bool { row.State = model.PullClosed; return true }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			number := newPullRepo(t, store, strings.ReplaceAll(tt.name, " ", "-"), true).ID
			read := &model.Pull{Number: number, State: model.PullOpen, HeadSHA: "a", ForgeUpdatedAt: 5, SyncedAt: 6}
			_, err := savePull(store, repo, read, 0)
			require.NoError(t, err)
			require.NoError(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PullRequest: fmt.Sprint(number), Commit: "a", Status: model.StatusKilled}))
			_, is, err := store.PullApply(repo, number, 0, tt.since, nil)
			require.NoError(t, err)
			require.NotNil(t, is)
			deleted, err := store.PullDelete(repo, read, 0)
			require.NoError(t, err)
			assert.Equal(t, tt.deleted, deleted)
		})
	}
}
