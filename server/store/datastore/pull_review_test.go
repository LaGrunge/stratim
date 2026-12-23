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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestPullApplyReview: the reviewers and the threads of a pull request are
// stored with its row; no threads given leaves those kept, an empty list none.
func TestPullApplyReview(t *testing.T) {
	store, repo := newPullStore(t)
	apply := func(threads []*model.PullThread, ok bool) *model.Pull {
		t.Helper()
		_, is, err := store.PullApplyReview(repo, 1, func(row *model.Pull) ([]*model.PullThread, bool) {
			row.State, row.OpenThreads = model.PullOpen, len(threads)
			row.Reviewers = []model.PullReviewer{{Login: "anna", Requested: true, RequestedAt: 7}, {Login: "o/team", Team: true}}
			return threads, ok
		}, nil)
		require.NoError(t, err)
		return is
	}
	ids := func() []string {
		t.Helper()
		threads, err := store.PullThreads(repo.ID, 1, 2)
		require.NoError(t, err)
		ids := []string{}
		for _, thread := range threads {
			ids = append(ids, thread.ForgeID)
		}
		return ids
	}
	assert.Nil(t, apply([]*model.PullThread{{ForgeID: "t1"}}, false))
	assert.Empty(t, ids())

	many := make([]*model.PullThread, 2*threadsAtOnce+1)
	for i := range many {
		many[i] = &model.PullThread{ForgeID: fmt.Sprintf("t%03d", i), Path: "a.go", Line: int64(i), Open: true}
	}
	require.NotNil(t, apply(many, true))
	assert.Len(t, ids(), len(many))
	row, err := store.PullFind(repo.ID, 1)
	require.NoError(t, err)
	assert.Equal(t, []model.PullReviewer{{Login: "anna", Requested: true, RequestedAt: 7}, {Login: "o/team", Team: true}}, row.Reviewers)

	apply([]*model.PullThread{{ForgeID: "t2"}, {ForgeID: "t1"}}, true)
	assert.Equal(t, []string{"t2", "t1"}, ids(), "in the order told")
	apply(nil, true)
	assert.Len(t, ids(), 2)
	apply([]*model.PullThread{}, true)
	assert.Empty(t, ids())

	apply([]*model.PullThread{{ForgeID: "PRRT_kwDOABCD1M5abcdZ"}, {ForgeID: "PRRT_kwDOABCD1M5abcdz"}}, true)
	assert.Equal(t, []string{"PRRT_kwDOABCD1M5abcdZ", "PRRT_kwDOABCD1M5abcdz"}, ids(), "ids that differ by case")

	is := apply([]*model.PullThread{{ForgeID: "t1"}}, true)
	deleted, err := store.PullDelete(repo, is, 0)
	require.NoError(t, err)
	assert.True(t, deleted)
	assert.Empty(t, ids(), "they go with it")
}

// TestPullReviewSync: the reviews of a repo are due once asked for, the earliest
// time asked for counts, and what is asked for while they are read is not lost.
func TestPullReviewSync(t *testing.T) {
	store, repo := newPullStore(t)
	idle := newPullRepo(t, store, "b", false)
	due := func(now int64, except ...int64) []int64 {
		ids, err := store.PullReviewsDue(now, except, 10)
		require.NoError(t, err)
		return ids
	}
	sync := func() *model.PullReviewSync {
		sync, err := store.PullReviewSync(repo.ID)
		require.NoError(t, err)
		return sync
	}
	assert.Zero(t, sync().DueAt)
	require.NoError(t, store.PullReviewAsk(repo.ID, 100))
	require.NoError(t, store.PullReviewAsk(repo.ID, 200))
	require.NoError(t, store.PullReviewAsk(idle.ID, 100))
	assert.Empty(t, due(99))
	assert.Equal(t, []int64{repo.ID}, due(100), "not of a repo that is not active")
	assert.Empty(t, due(100, repo.ID))

	read := sync()
	read.DueAt, read.Automation, read.MergesAt = 0, []string{"carl"}, 110
	require.NoError(t, store.PullReviewSyncSave(repo, read, 110))
	assert.Empty(t, due(1000))
	assert.Equal(t, []string{"carl"}, sync().Automation)

	read = sync()
	require.NoError(t, store.PullReviewAsk(repo.ID, 150))
	read.DueAt = 500
	require.NoError(t, store.PullReviewSyncSave(repo, read, 160))
	assert.Equal(t, []int64{repo.ID}, due(160), "asked for meanwhile")

	read = sync()
	read.DueAt, read.ErrorAt = 300, 170
	require.NoError(t, store.PullReviewSyncSave(repo, read, 170))
	require.NoError(t, store.PullReviewAsk(repo.ID, 180))
	assert.Empty(t, due(299), "the forge failed")
	assert.Equal(t, []int64{repo.ID}, due(300))
}

// TestPullReviewReread: all reviews are read again of what was read before then,
// once for each time, also asked for while they are read.
func TestPullReviewReread(t *testing.T) {
	store, repo := newPullStore(t)
	reread := func(at, due int64) bool {
		asked, err := store.PullReviewReread(repo.ID, at, due)
		require.NoError(t, err)
		return asked
	}
	assert.False(t, reread(50, 60), "they are not read")
	require.NoError(t, store.PullReviewAsk(repo.ID, 100))
	read, err := store.PullReviewSync(repo.ID)
	require.NoError(t, err)
	assert.True(t, reread(110, 120))
	assert.False(t, reread(110, 130))
	read.DueAt = 500
	require.NoError(t, store.PullReviewSyncSave(repo, read, 140))
	sync, err := store.PullReviewSync(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []int64{110, 140}, []int64{sync.RereadAt, sync.DueAt})
}

func TestPullsEndedUnread(t *testing.T) {
	store, repo := newPullStore(t)
	for number, row := range []model.Pull{
		{State: model.PullOpen, ReviewAskedAt: 50},
		{State: model.PullMerged, ReviewAskedAt: 50, ReviewReadAt: 40},
		{State: model.PullClosed, ReviewAskedAt: 50, ReviewReadAt: 50},
		{State: model.PullClosed, ReviewAskedAt: 50, ReviewReadAt: 51},
		{State: model.PullClosed, ReviewAskedAt: 9},
		{State: model.PullClosed},
	} {
		row.Number = int64(number + 1)
		_, err := savePull(store, repo, &row, 0)
		require.NoError(t, err)
	}
	rows, err := store.PullsEndedUnread(repo.ID, 10)
	require.NoError(t, err)
	var numbers []int64
	for _, row := range rows {
		numbers = append(numbers, row.Number)
	}
	assert.Equal(t, []int64{2, 3}, numbers)
}

// TestPullLimits: what the forge told of the limits is kept whichever answer comes
// last, and those of the two kinds of calls do not touch each other.
func TestPullLimits(t *testing.T) {
	store, _ := newPullStore(t)
	is := func(want model.PullLimit) {
		t.Helper()
		limit, err := store.PullLimit(1)
		require.NoError(t, err)
		want.UserID = 1
		assert.Equal(t, &want, limit)
	}
	budget := func(until, left, reset int64) {
		t.Helper()
		require.NoError(t, store.PullReviewBudget(1, until, model.PullBudget{Limit: 5000, Left: left, Reset: reset}))
	}
	require.NoError(t, store.PullReviewLimited(1, 50))
	require.NoError(t, store.PullReviewLimited(1, 40))
	is(model.PullLimit{ReviewUntil: 50})
	require.NoError(t, store.PullLimitSave(1, 70))
	budget(0, 30, 600)
	is(model.PullLimit{Until: 70, ReviewUntil: 50, ReviewLimit: 5000, ReviewLeft: 30, ReviewReset: 600}) // refused since that was asked
	budget(50, 40, 601)
	is(model.PullLimit{Until: 70, ReviewLimit: 5000, ReviewLeft: 30, ReviewReset: 601}) // an answer of before
	budget(0, 20, 599)
	is(model.PullLimit{Until: 70, ReviewLimit: 5000, ReviewLeft: 20, ReviewReset: 601})
	budget(0, 4900, 4200)
	budget(0, 1, 600)
	is(model.PullLimit{Until: 70, ReviewLimit: 5000, ReviewLeft: 4900, ReviewReset: 4200})
	require.NoError(t, store.PullListBudget(1, model.PullBudget{Limit: 60, Left: 5, Reset: 900}))
	is(model.PullLimit{Until: 70, ReviewLimit: 5000, ReviewLeft: 4900, ReviewReset: 4200, ListLimit: 60, ListLeft: 5, ListReset: 900})
	require.NoError(t, store.PullListBudget(2, model.PullBudget{Limit: 60, Left: 5, Reset: 900}))
	other, err := store.PullLimit(2)
	require.NoError(t, err)
	assert.Equal(t, &model.PullLimit{UserID: 2, ListLimit: 60, ListLeft: 5, ListReset: 900}, other)
}
