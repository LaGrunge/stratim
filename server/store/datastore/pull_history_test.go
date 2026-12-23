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
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// statements keeps the statements run.
type statements []string

func (s *statements) BeforeProcess(c *contexts.ContextHook) (context.Context, error) {
	*s = append(*s, c.SQL)
	return c.Ctx, nil
}

func (s *statements) AfterProcess(*contexts.ContextHook) error { return nil }

// TestPullHistoryNotListed: the history of a pull request is kept as given, also
// when something else of the row is written, and lists do not read it.
func TestPullHistoryNotListed(t *testing.T) {
	store, repo := newPullStore(t)
	history := []model.PullHistoryEvent{
		{Kind: model.PullHistoryRequested, At: 5, Who: "o/team", Team: true},
		{Kind: model.PullHistoryReview, At: 6, Who: "anna", State: model.PullReviewApproved},
	}
	for number, state := range map[int64]model.PullState{1: model.PullOpen, 2: model.PullMerged} {
		_, err := savePull(store, repo, &model.Pull{Number: number, State: state, History: history, HistoryOf: 7, ReviewAskedAt: 9}, 0)
		require.NoError(t, err)
	}
	_, _, err := store.PullApply(repo, 2, 0, func(row *model.Pull) bool {
		row.Title = "new"
		return true
	}, nil)
	require.NoError(t, err)
	row, err := store.PullFind(repo.ID, 2)
	require.NoError(t, err)
	assert.Equal(t, history, row.History)

	var ran statements
	store.engine.AddHook(&ran)
	open, err := store.PullsOpen(repo.ID)
	require.NoError(t, err)
	ended, err := store.PullsEndedUnread(repo.ID, 0)
	require.NoError(t, err)
	kept, err := store.PullsKept(repo.ID, 1, 2, 3)
	require.NoError(t, err)
	assert.Equal(t, []int{1, 1, 2}, []int{len(open), len(ended), len(kept)})
	assert.Empty(t, open[0].History)
	assert.EqualValues(t, 7, open[0].HistoryOf)
	require.Len(t, ran, 3)
	for _, sql := range ran {
		assert.Contains(t, sql, "history_of")
		for _, quote := range []string{"`history`", `"history"`} {
			assert.NotContains(t, sql, quote)
		}
		assert.NotContains(t, sql, "*")
	}
}

func TestPullsHistoryUnread(t *testing.T) {
	store, repo := newPullStore(t)
	const v = model.PullHistoryVersion
	for number, row := range []model.Pull{
		{State: model.PullMerged, ClosedAt: 100, ForgeUpdatedAt: 100, HistoryVersion: v},
		{State: model.PullClosed, ClosedAt: 300, ForgeUpdatedAt: 300, HistoryOf: 299, HistoryVersion: v},
		{State: model.PullMerged, ClosedAt: 200, ForgeUpdatedAt: 200, HistoryOf: 200, HistoryVersion: v},
		{State: model.PullMerged, ClosedAt: 99, ForgeUpdatedAt: 200},
		{State: model.PullOpen, ClosedAt: 200, ForgeUpdatedAt: 200},
		{State: model.PullMerged, ClosedAt: 400, ForgeUpdatedAt: 400, ReviewFailedAt: 51, ReviewTries: 5, ReviewRetryAt: 600},
		{State: model.PullMerged, ClosedAt: 400, ForgeUpdatedAt: 400, ReviewFailedAt: 50, ReviewTries: 5, ReviewRetryAt: 60},
		{State: model.PullMerged, ClosedAt: 250, ForgeUpdatedAt: 250, HistoryOf: 250, HistoryVersion: v - 1},
		{State: model.PullMerged, ClosedAt: 401, ForgeUpdatedAt: 401, ReviewAskedAt: 71, ReviewReadAt: 71},
		{State: model.PullMerged, ClosedAt: 260, ForgeUpdatedAt: 260, ReviewAskedAt: 70, ReviewReadAt: 60},
		{State: model.PullMerged, ClosedAt: 120, ForgeUpdatedAt: 120, ReviewAskedAt: 80, ReviewReadAt: 81, ReviewOf: 119},
		{State: model.PullMerged, ClosedAt: 110, ForgeUpdatedAt: 110, ReviewFailedAt: 50, ReviewTries: 4, ReviewRetryAt: 60},
	} {
		row.Number = int64(number + 1)
		_, err := savePull(store, repo, &row, 0)
		require.NoError(t, err)
	}
	of := &model.PullHistoryQuery{RepoID: repo.ID, Since: 100, FailedBy: 50, Tries: 5, AskedBy: 70}
	unread := func(now int64, limit int) (numbers []int64) {
		rows, err := store.PullsHistoryUnread(of, now, limit)
		require.NoError(t, err)
		for _, row := range rows {
			numbers = append(numbers, row.Number)
		}
		return numbers
	}
	assert.Equal(t, []int64{2, 10, 8, 11, 1, 12}, unread(599, 10))
	assert.Equal(t, []int64{2, 10, 8, 11, 1, 6, 12}, unread(600, 10), "those that failed after the others")
	assert.Equal(t, []int64{2}, unread(600, 1))
	next := func(since int64) []any {
		later := *of
		later.Since = since
		at, left, err := store.PullHistoryNext(&later)
		require.NoError(t, err)
		return []any{at, left}
	}
	assert.Equal(t, []any{int64(0), true}, next(100))
	assert.Equal(t, []any{int64(600), true}, next(301))
	assert.Equal(t, []any{int64(0), false}, next(401))

	probe := func(except int64) int64 {
		number, err := store.PullHistoryProbe(of, except)
		require.NoError(t, err)
		return number
	}
	assert.EqualValues(t, 11, probe(2), "told before")
	assert.EqualValues(t, 1, probe(11), "else any other")
}

func TestPullsReopened(t *testing.T) {
	store, repo := newPullStore(t)
	reopened := func(since int64) bool {
		again, err := store.PullsReopened(repo.ID, since)
		require.NoError(t, err)
		return again
	}
	for number, row := range []model.Pull{
		{State: model.PullOpen, CreatedAt: 5, OpenSince: 100},
		{State: model.PullOpen, CreatedAt: 150, OpenSince: 151},
		{State: model.PullMerged, CreatedAt: 5, OpenSince: 170},
	} {
		row.Number = int64(number + 1)
		_, err := savePull(store, repo, &row, 0)
		require.NoError(t, err)
	}
	assert.True(t, reopened(99), "made before, first seen open since")
	assert.False(t, reopened(120), "one made since is on no page")
	_, err := savePull(store, repo, &model.Pull{Number: 4, State: model.PullMerged, CreatedAt: 5, ReopenedAt: 160}, 0)
	require.NoError(t, err)
	assert.True(t, reopened(160), "and closed since")
	assert.False(t, reopened(161))
}

// TestPullHistoriesDue: one repo of each owner is due, the longest first, that was
// read open before, and at once after it was not for long.
func TestPullHistoriesDue(t *testing.T) {
	store, first := newPullStore(t)
	second, idle, unread := newPullRepo(t, store, "b", true), newPullRepo(t, store, "c", false), newPullRepo(t, store, "d", true)
	stranger := &model.Repo{UserID: 2, Owner: "o", Name: "e", FullName: "o/e", ForgeRemoteID: "e", IsActive: true}
	require.NoError(t, store.CreateRepo(stranger))
	_ = unread
	for _, repo := range []*model.Repo{first, second, idle, stranger} {
		_, err := store.PullSyncSave(repo, &model.PullSync{SeededAt: 50})
		require.NoError(t, err)
	}
	due := func(now int64, limit int, except ...int64) []int64 {
		t.Helper()
		ids, err := store.PullHistoriesDue(now, except, limit)
		require.NoError(t, err)
		return ids
	}
	behind := func(now int64) []int64 {
		t.Helper()
		n, since, err := store.PullHistoriesBehind(now, 0)
		require.NoError(t, err)
		return []int64{n, since}
	}
	save := func(repo *model.Repo, sync model.PullHistorySync) {
		t.Helper()
		require.NoError(t, store.PullHistorySyncSave(repo, &sync))
	}
	assert.Equal(t, []int64{first.ID, stranger.ID}, due(100, 10))
	assert.Equal(t, []int64{first.ID}, due(100, 1))
	assert.Equal(t, []int64{stranger.ID}, due(100, 10, second.ID))
	assert.Equal(t, []int64{3, 50}, behind(100))
	save(first, model.PullHistorySync{DueAt: 200, ListedAt: 90, ReadAt: 90})
	save(stranger, model.PullHistorySync{DueAt: 90, ListedAt: 90})
	assert.Equal(t, []int64{second.ID, stranger.ID}, due(100, 10))
	save(second, model.PullHistorySync{DueAt: 300, ListedAt: 95, ReadAt: 95})
	assert.Equal(t, []int64{stranger.ID}, due(100, 10))
	assert.Equal(t, []int64{1, 90}, behind(100))
	assert.Equal(t, []int64{1, 0}, behind(80))
	sync, err := store.PullSyncBegin(second)
	require.NoError(t, err)
	sync.SeededAt, sync.ResumedAt = 50, 97
	_, err = store.PullSyncSave(second, sync)
	require.NoError(t, err)
	assert.Equal(t, []int64{stranger.ID, second.ID}, due(100, 10), "not read for long")
	assert.Equal(t, []int64{2, 90}, behind(100))
	save(second, model.PullHistorySync{DueAt: 300, ListedAt: 95, ReadAt: 95, BeganAt: 98})
	assert.Equal(t, []int64{stranger.ID}, due(100, 10), "the pass under way tells of them")
	require.NoError(t, store.PullHistoryTurnOver(stranger.UserID, 101, 0))
	assert.Empty(t, due(100, 10))
	assert.Equal(t, []int64{stranger.ID}, due(101, 10))

	all := []int64{first.ID, second.ID, unread.ID}
	syncs, err := store.PullHistorySyncs(all)
	require.NoError(t, err)
	assert.Len(t, syncs, 2)
	none, err := store.PullHistorySync(unread.ID)
	require.NoError(t, err)
	assert.Equal(t, &model.PullHistorySync{RepoID: unread.ID}, none)
}

func TestPullHistorySync(t *testing.T) {
	store, repo := newPullStore(t)
	sync := model.PullHistorySync{RepoID: repo.ID, DueAt: 1, ListedAt: 2, BeganAt: 3, Page: 4, EndedAt: 5, ListRetryAt: 6, ReviewRetryAt: 7, Batch: 8, ReadAt: 9, Passed: true, ReviewsNext: true, ListError: "e", ListErrorAt: 10, ListLoggedAt: 11, ReviewError: "f", ReviewErrorAt: 12, ReviewLoggedAt: 13}
	kept := func() *model.PullHistorySync {
		t.Helper()
		kept, err := store.PullHistorySync(repo.ID)
		require.NoError(t, err)
		return kept
	}
	require.NoError(t, store.PullHistorySyncSave(repo, &sync))
	assert.Equal(t, &sync, kept())
	require.NoError(t, store.PullHistorySyncSave(repo, &model.PullHistorySync{DueAt: 20}))
	assert.Equal(t, &model.PullHistorySync{RepoID: repo.ID, DueAt: 20}, kept())

	moved := *repo
	moved.ForgeRemoteID = "another"
	require.NoError(t, store.PullHistorySyncSave(&moved, &sync))
	assert.EqualValues(t, 20, kept().DueAt)
	require.NoError(t, store.DeleteRepo(repo))
	require.NoError(t, store.PullHistorySyncSave(repo, &sync))
	assert.Zero(t, kept().DueAt)
}

// TestPullHistoryTurn: of many that take the turn one gets it.
func TestPullHistoryTurn(t *testing.T) {
	store, repo := newPullStore(t)
	var got atomic.Int32
	var takers sync.WaitGroup
	for range 8 {
		takers.Go(func() {
			if let, err := store.PullHistoryTurn(1, 1000, 1100); assert.NoError(t, err) && let {
				got.Add(1)
			}
		})
	}
	takers.Wait()
	assert.EqualValues(t, 1, got.Load())
	let, err := store.PullHistoryTurn(1, 1099, 1200)
	require.NoError(t, err)
	assert.False(t, let)
	require.NoError(t, store.PullHistoryTurnOver(1, 1010, 5))
	limit, err := store.PullLimit(1)
	require.NoError(t, err)
	assert.Equal(t, &model.PullLimit{UserID: 1, HistoryUntil: 1010, HistoryDownSince: 5}, limit)
	let, err = store.PullHistoryTurn(1, 1010, 1200)
	require.NoError(t, err)
	assert.True(t, let)

	require.NoError(t, store.PullReviewAsk(repo.ID, 1020))
	wait := func(user, now int64, repos ...int64) bool {
		t.Helper()
		wait, err := store.PullReviewsWait(user, repos, now)
		require.NoError(t, err)
		return wait
	}
	assert.True(t, wait(1, 1020, 99, repo.ID))
	assert.False(t, wait(1, 1019, repo.ID), "not due yet")
	assert.False(t, wait(2, 1020, repo.ID), "of another user")
	assert.False(t, wait(1, 1020, 99), "nothing reads it")
	assert.False(t, wait(1, 1020))
}

// TestPullHistoryIndex: those that ended lately are found by their index.
func TestPullHistoryIndex(t *testing.T) {
	store, repo := newPullStore(t)
	rows := make([]model.Pull, 0, 100)
	for number := range int64(3000) {
		rows = append(rows, model.Pull{RepoID: repo.ID + number%3, Number: number + 1, State: model.PullMerged, ClosedAt: number + 1, ForgeUpdatedAt: 5, HistoryOf: 5, HistoryVersion: model.PullHistoryVersion})
		if len(rows) == cap(rows) {
			_, err := store.engine.Insert(&rows)
			require.NoError(t, err)
			rows = rows[:0]
		}
	}
	explain, analyze := "EXPLAIN QUERY PLAN ", "ANALYZE"
	switch driver, _ := testDriverConfig(); driver {
	case "mysql":
		explain, analyze = "EXPLAIN ", "ANALYZE TABLE pulls"
	case "postgres":
		explain, analyze = "EXPLAIN ", "ANALYZE pulls"
	}
	_, err := store.engine.Query(analyze)
	require.NoError(t, err)
	var ran statements
	store.engine.AddHook(&ran)
	_, err = store.PullsHistoryUnread(&model.PullHistoryQuery{RepoID: repo.ID, Since: 2900}, 1, 10)
	require.NoError(t, err)
	sql := ran[0]
	for _, arg := range []string{fmt.Sprint(repo.ID), "2900", "'closed'", "'merged'", "1", "0", "0", "0", "1"} {
		at := strings.IndexAny(sql, "?$")
		require.GreaterOrEqual(t, at, 0, sql)
		end := at + 1
		for end < len(sql) && sql[end] >= '0' && sql[end] <= '9' {
			end++
		}
		sql = sql[:at] + arg + sql[end:]
	}
	plan, err := store.engine.QueryString(explain + sql)
	require.NoError(t, err)
	assert.Contains(t, fmt.Sprint(plan), "pull_closed", sql)
}
