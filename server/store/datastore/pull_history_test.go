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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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
	for number, row := range []model.Pull{
		{State: model.PullMerged, ClosedAt: 100, ForgeUpdatedAt: 100},
		{State: model.PullClosed, ClosedAt: 300, ForgeUpdatedAt: 300, HistoryOf: 299},
		{State: model.PullMerged, ClosedAt: 200, ForgeUpdatedAt: 200, HistoryOf: 200},
		{State: model.PullMerged, ClosedAt: 99, ForgeUpdatedAt: 200},
		{State: model.PullOpen, ClosedAt: 200, ForgeUpdatedAt: 200},
		{State: model.PullMerged, ClosedAt: 400, ForgeUpdatedAt: 400, ReviewFailedAt: 51, ReviewRetryAt: 600},
		{State: model.PullMerged, ClosedAt: 400, ForgeUpdatedAt: 400, ReviewFailedAt: 50, ReviewRetryAt: 60},
	} {
		row.Number = int64(number + 1)
		_, err := savePull(store, repo, &row, 0)
		require.NoError(t, err)
	}
	unread := func(now int64, limit int) []int64 {
		numbers, err := store.PullsHistoryUnread(repo.ID, 100, 50, now, limit)
		require.NoError(t, err)
		return numbers
	}
	assert.Equal(t, []int64{2, 1}, unread(599, 10))
	assert.Equal(t, []int64{6, 2, 1}, unread(600, 10))
	assert.Equal(t, []int64{6}, unread(600, 1))
	at, left, err := store.PullHistoryNext(repo.ID, 100, 50)
	require.NoError(t, err)
	assert.Equal(t, []any{int64(0), true}, []any{at, left})
	at, left, err = store.PullHistoryNext(repo.ID, 301, 50)
	require.NoError(t, err)
	assert.Equal(t, []any{int64(600), true}, []any{at, left})
	_, left, err = store.PullHistoryNext(repo.ID, 401, 50)
	require.NoError(t, err)
	assert.False(t, left)
}

// TestPullHistorySync: a read of those that ended has their reviews read, also
// one that ends while the reviews are; no other write of the sync touches when.
func TestPullHistorySync(t *testing.T) {
	store, repo := newPullStore(t)
	idle := newPullRepo(t, store, "b", false)
	due := func(now int64, except ...int64) []int64 {
		ids, err := store.PullHistoriesDue(now, except, 10)
		require.NoError(t, err)
		return ids
	}
	ask := func(repo *model.Repo, at int64) {
		sync, err := store.PullSyncBegin(repo)
		require.NoError(t, err)
		sync.HistoryAsks++
		sync.HistoryDueAt, sync.TriedAt, sync.ClosedPage, sync.ClosedBeganAt, sync.ClosedSyncedAt, sync.ClosedRetryAt = at, at, 3, 4, 5, 6
		_, err = store.PullSyncSave(repo, sync)
		require.NoError(t, err)
	}
	ask(repo, 100)
	ask(idle, 100)
	assert.Empty(t, due(99))
	assert.Equal(t, []int64{repo.ID}, due(100), "not of a repo that is not active")
	assert.Empty(t, due(100, repo.ID))

	reads, err := store.PullSyncBegin(repo) // while the reviews are read
	require.NoError(t, err)
	assert.Equal(t, []int64{3, 4, 5, 6}, []int64{int64(reads.ClosedPage), reads.ClosedBeganAt, reads.ClosedSyncedAt, reads.ClosedRetryAt})
	history, err := store.PullSyncGet(repo.ID)
	require.NoError(t, err)
	history.HistoryDueAt, history.HistoryReadAt = 0, 110
	require.NoError(t, store.PullHistorySave(repo, history))
	_, err = store.PullSyncSave(repo, reads)
	require.NoError(t, err)
	assert.Empty(t, due(1000), "nothing was asked for")
	kept, err := store.PullSyncGet(repo.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 110, kept.HistoryReadAt)

	ask(repo, 200)
	require.NoError(t, store.PullHistorySave(repo, history))
	assert.Equal(t, []int64{repo.ID}, due(200), "asked for meanwhile")
	kept.HistoryAsks, kept.HistoryDueAt, kept.HistoryReadAt = 2, 300, 300
	require.NoError(t, store.PullHistorySave(repo, kept))
	assert.Empty(t, due(299))
	kept, err = store.PullSyncGet(repo.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 110, kept.HistoryReadAt, "since when")

	moved := *repo
	moved.ForgeRemoteID = "another"
	kept.HistoryDueAt = 900
	require.NoError(t, store.PullHistorySave(&moved, kept))
	assert.Equal(t, []int64{repo.ID}, due(300))
	require.NoError(t, store.DeleteRepo(repo))
	require.NoError(t, store.PullHistorySave(repo, kept))
	_, err = store.PullSyncGet(repo.ID)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// TestPullHistoryIndex: those that ended lately are found by their index.
func TestPullHistoryIndex(t *testing.T) {
	store, repo := newPullStore(t)
	rows := make([]model.Pull, 0, 100)
	for number := range int64(3000) {
		rows = append(rows, model.Pull{RepoID: repo.ID + number%3, Number: number + 1, State: model.PullMerged, ClosedAt: number + 1, ForgeUpdatedAt: 5, HistoryOf: 5})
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
	_, err = store.PullsHistoryUnread(repo.ID, 2900, 0, 1, 10)
	require.NoError(t, err)
	sql := ran[0]
	for _, arg := range []string{fmt.Sprint(repo.ID), "2900", "'closed'", "'merged'", "0", "0", "1"} {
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
