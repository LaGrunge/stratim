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

//go:build test

package pulls

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// closedForge is a reviewForge that lists those that ended.
type closedForge struct {
	*reviewForge
	closed []*forge_types.PullRequest
	// pages are the pages asked for, onPage is called before each is told
	pages     []int
	onPage    func(page int)
	closedErr error
}

func (f *closedForge) PullRequestClosedPage(_ context.Context, _ *model.User, _ *model.Repo, p *model.ListOptions) ([]*forge_types.PullRequest, bool, error) {
	if f.onPage != nil {
		f.onPage(p.Page)
	}
	f.pages = append(f.pages, p.Page)
	if f.closedErr != nil {
		return nil, false, f.closedErr
	}
	all := slices.Clone(f.closed)
	slices.SortStableFunc(all, func(a, b *forge_types.PullRequest) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	from := min((p.Page-1)*f.pageSize, len(all))
	to := min(from+f.pageSize, len(all))
	return all[from:to], to < len(all), nil
}

// end has the forge tell the pull request ended at then, by its list of those and
// by its review.
func (f *closedForge) end(number int64, then time.Time) *forge_types.PullSnapshot {
	at := then.Unix()
	told := endedPR(number, at, model.PullMerged)
	told.Author, told.CreatedAt, told.BaseRepoID = "anna", at-1000, f.repoID
	f.closed = append(slices.DeleteFunc(f.closed, func(o *forge_types.PullRequest) bool { return o.Index == told.Index }), told)
	f.open = slices.DeleteFunc(slices.Clone(f.open), func(o *model.PullRequest) bool { return o.Index == told.Index })
	s := &forge_types.PullSnapshot{PullRequest: *told, Events: []forge_types.PullEvent{
		{Kind: forge_types.PullEventRequested, At: at - 900, Actor: user("anna"), Subject: forge_types.PullReviewer{PullUser: user("carl")}},
		{Kind: forge_types.PullEventReview, At: at - 500, Actor: user("carl"), State: model.PullReviewApproved},
	}}
	f.snapshots[number] = s
	return s
}

// update has the forge tell the pull request that ended was updated at then.
func (f *closedForge) update(number int64, then time.Time) {
	for _, told := range f.closed {
		if told.Index == model.ForgeRemoteID(strconv.FormatInt(number, 10)) {
			told.UpdatedAt = then.Unix()
		}
	}
	f.snapshots[number].UpdatedAt = then.Unix()
}

func newClosedFixture(t *testing.T) (*fixture, *closedForge) {
	t.Helper()
	fx, review := newReviewFixture(t)
	f := &closedForge{reviewForge: review}
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return f, nil }
	return fx, f
}

// history reads the reviews of those that ended after d, if due.
func (fx *fixture) history(t *testing.T, d time.Duration) *model.PullSync {
	t.Helper()
	fx.at = fx.at.Add(d)
	require.NoError(t, fx.SyncHistory(t.Context(), fx.repo.ID))
	return fx.status(t)
}

const aDay = 24 * time.Hour

// TestClosedLoad: those that ended are read page by page, a server that starts
// again goes on where the last one stopped, and nobody is told of them.
func TestClosedLoad(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.pageSize = 2
	f.told(100, fx.at.Unix())
	for n := range int64(13) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*aDay))
	}
	f.end(50, fx.at.Add(-89*aDay))
	f.end(51, fx.at.Add(-91*aDay)).UpdatedAt = fx.at.Unix()
	f.update(51, fx.at.Add(-30*aDay)) // ended before, though somebody wrote since
	for n := range int64(20) {
		f.end(60+n, fx.at.Add(-time.Duration(100+n)*aDay))
	}

	fx.read(t)
	began, told := fx.at.Unix(), fx.changed
	assert.Equal(t, []int{1, 2, 3}, f.pages)
	sync := fx.status(t)
	assert.Equal(t, []any{began, 3, int64(0)}, []any{sync.ClosedBeganAt, sync.ClosedPage, sync.ClosedSyncedAt})
	assert.Equal(t, fx.at.Add(askRetry).Unix(), sync.DueAt, "soon goes on")
	assert.Equal(t, []int64{100}, fx.openNumbers(t))

	// another server
	again := New(fx.store, fx.forgeOf, NewWriter(fx.store, fx.itsForge, nil, func(int64) { fx.changed++ }))
	again.now, again.writer.now, again.queue = fx.now, fx.now, fx.queue(t)
	fx.Reader = again
	for fx.status(t).ClosedSyncedAt == 0 {
		fx.at = fx.at.Add(askRetry)
		_, err := fx.Sync(t.Context(), fx.repo.ID)
		require.NoError(t, err)
		require.Less(t, len(f.pages), 20)
	}
	assert.Equal(t, []int{1, 2, 3, 3, 4, 5, 5, 6, 7, 7, 8}, f.pages, "the last page again, until one ended before")
	sync = fx.status(t)
	assert.Equal(t, []any{began, 0, int64(0)}, []any{sync.ClosedSyncedAt, sync.ClosedPage, sync.ClosedBeganAt})
	assert.Equal(t, fx.at.Add(syncEvery).Unix(), sync.DueAt, "as ever")
	assert.Equal(t, told, fx.changed, "nobody was told")
	row := fx.pull(t, 50)
	assert.Equal(t, []any{model.PullMerged, "ended", "anna"}, []any{row.State, row.Title, row.Author})
	for _, n := range []int64{51, 60} {
		kept, err := fx.store.PullsKept(fx.repo.ID, n)
		require.NoError(t, err)
		assert.Empty(t, kept, "ended before")
	}

	fx.read(t)
	assert.Len(t, f.pages, 11, "once")
}

// TestHistory: the reviews of those that ended are read, the last ended first, a
// few at once, and nobody is told of them.
func TestHistory(t *testing.T) {
	fx, f := newClosedFixture(t)
	for n := range int64(historyAtOnce + 3) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*aDay))
	}
	f.snapshots[1].Events = append(f.snapshots[1].Events, forge_types.PullEvent{Kind: forge_types.PullEventComment, At: 5, Actor: user("dora"), Body: "words"})
	fx.read(t)
	told := fx.changed
	sync := fx.history(t, 0)
	assert.Equal(t, [][]int64{{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}}, f.read)
	assert.Equal(t, fx.at.Unix(), sync.HistoryDueAt)
	assert.Zero(t, sync.HistoryReadAt)
	sync = fx.history(t, 0)
	assert.Equal(t, []int64{11, 12, 13}, f.read[1])
	assert.Zero(t, sync.HistoryDueAt)
	assert.Equal(t, fx.at.Unix(), sync.HistoryReadAt)
	assert.Equal(t, told, fx.changed, "nobody was told")

	row := fx.pull(t, 1)
	assert.Equal(t, []model.PullHistoryEvent{
		{Kind: model.PullHistoryRequested, At: row.ClosedAt - 900, Who: "carl"},
		{Kind: model.PullHistoryReview, At: row.ClosedAt - 500, Who: "carl", State: model.PullReviewApproved},
	}, row.History)
	assert.Equal(t, row.ForgeUpdatedAt, row.HistoryOf)
	people, err := fx.store.PullPeople([]int64{fx.repo.ID}, 0)
	require.NoError(t, err)
	var logins []string
	for _, p := range people {
		logins = append(logins, p.Login)
	}
	assert.Equal(t, []string{"anna", "carl"}, logins)

	fx.history(t, time.Hour)
	fx.read(t)
	fx.history(t, 0)
	assert.Len(t, f.read, 2, "once")
}

// TestHistoryLeavesTheLimit: they are not read once 30 % of the limit are left,
// while an open one that changed is, and go on where they were once it is reset.
func TestHistoryLeavesTheLimit(t *testing.T) {
	fx, f := newClosedFixture(t)
	for n := range int64(2 * historyAtOnce) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*aDay))
	}
	f.told(100, fx.at.Unix())
	fx.read(t)
	reset := fx.at.Add(40 * time.Minute)
	f.budget = forge_types.CallBudget{Limit: 5000, Left: 1500, Reset: reset}
	sync := fx.history(t, 0)
	require.Len(t, f.read, 1)
	assert.Equal(t, reset.Unix()+1, sync.HistoryDueAt)
	fx.after(t, 0)
	assert.Equal(t, []int64{100}, f.read[1], "it changed")
	require.NoError(t, fx.store.PullHistorySave(fx.repo, &model.PullSync{HistoryDueAt: 1, HistoryAsks: sync.HistoryAsks}))
	sync = fx.history(t, time.Minute)
	assert.Len(t, f.read, 2, "asked for or not")
	assert.Equal(t, reset.Unix()+1, sync.HistoryDueAt)

	f.budget.Left, f.budget.Reset = 5000, reset.Add(time.Hour)
	sync = fx.history(t, reset.Add(time.Second).Sub(fx.at))
	require.Len(t, f.read, 3)
	assert.EqualValues(t, historyAtOnce+1, f.read[2][0])
	assert.Zero(t, sync.HistoryDueAt)

	f.end(200, fx.at)
	fx.at = fx.at.Add(closedEvery)
	fx.read(t)
	f.err = &forge_types.RateLimitError{Reset: fx.at.Add(20 * time.Minute)}
	sync = fx.history(t, 0)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, fx.at.Add(20*time.Minute).Unix(), limit.ReviewUntil)
	assert.Equal(t, limit.ReviewUntil, sync.HistoryDueAt)
}

// TestHistoryKept: what is known of one that ended follows the forge, whatever
// did not reach the server.
func TestHistoryKept(t *testing.T) {
	t.Run("closed by a webhook", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		f.told(1, fx.at.Unix())
		fx.read(t)
		fx.after(t, 0)
		assert.Zero(t, fx.pull(t, 1).HistoryOf, "it is open")
		s := f.end(1, fx.at)
		merged := s.PullRequest
		before := fx.changed
		fx.hooked(&merged)
		assert.Greater(t, fx.changed, before, "told")
		fx.after(t, reviewSettle)
		row := fx.pull(t, 1)
		assert.Len(t, row.History, 2)
		assert.Equal(t, row.ForgeUpdatedAt, row.HistoryOf)
		reads := len(f.read)
		fx.history(t, 0)
		assert.Len(t, f.read, reads, "by the one read")
	})
	t.Run("opened and closed unseen", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		fx.read(t)
		fx.history(t, 0)
		f.end(1, fx.at.Add(time.Hour))
		f.end(2, fx.at.Add(-2*time.Hour)) // of before the overlap: not asked for
		fx.at = fx.at.Add(closedEvery)
		fx.read(t)
		sync := fx.history(t, 0)
		assert.Len(t, fx.pull(t, 1).History, 2)
		assert.Zero(t, sync.HistoryDueAt)
		assert.Equal(t, []int{1, 1}, f.pages)
	})
	t.Run("opened again", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		f.end(1, fx.at)
		fx.read(t)
		fx.history(t, 0)
		require.Len(t, fx.pull(t, 1).History, 2)
		f.closed = nil
		opened := f.told(1, fx.at.Unix()).PullRequest
		opened.State, opened.BaseRepoID = model.PullOpen, f.repoID
		fx.hooked(&opened)
		fx.after(t, reviewSettle)
		row := fx.pull(t, 1)
		assert.Equal(t, []any{model.PullOpen, int64(0), 0}, []any{row.State, row.HistoryOf, len(row.History)})
		merged := f.end(1, fx.at.Add(time.Minute)).PullRequest
		fx.at = fx.at.Add(time.Minute)
		fx.hooked(&merged)
		fx.after(t, reviewSettle)
		assert.Len(t, fx.pull(t, 1).History, 2)
	})
	t.Run("a review after the merge", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		s := f.end(1, fx.at)
		fx.read(t)
		fx.history(t, 0)
		s.Events = append(s.Events, forge_types.PullEvent{Kind: forge_types.PullEventReview, At: fx.at.Unix() + 60, Actor: user("dora"), State: model.PullReviewCommented, Body: "late"})
		f.update(1, fx.at.Add(time.Minute))
		fx.at = fx.at.Add(closedEvery)
		fx.read(t)
		fx.history(t, 0)
		assert.Len(t, fx.pull(t, 1).History, 3, "found by the list of the day")

		s.Events = append(s.Events, forge_types.PullEvent{Kind: forge_types.PullEventReview, At: fx.at.Unix(), Actor: user("emil"), State: model.PullReviewApproved})
		f.update(1, fx.at)
		fx.at = fx.at.Add(time.Minute)
		fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
		fx.after(t, reviewSettle)
		assert.Len(t, fx.pull(t, 1).History, 4, "told by a webhook")
	})
}

// TestClosedFailures: a forge that fails to list those that ended does not make
// the open ones fail, and is asked again later from the page it failed at.
func TestClosedFailures(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.pageSize = 1
	f.told(100, fx.at.Unix())
	for n := range int64(3) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*aDay))
	}
	f.onPage = func(page int) {
		f.closedErr = nil
		if page == 3 {
			f.closedErr = errDown
		}
	}
	fx.read(t)
	sync := fx.status(t)
	assert.Equal(t, []any{"", 2, fx.at.Add(pastRetry).Unix()}, []any{sync.Error, sync.ClosedPage, sync.ClosedRetryAt})
	assert.Equal(t, []int64{100}, fx.openNumbers(t))
	fx.read(t)
	assert.Equal(t, []int{1, 2, 3}, f.pages, "not yet")

	limited := false
	f.onPage = func(page int) {
		f.closedErr = nil
		if page == 3 && !limited {
			limited, f.closedErr = true, &forge_types.RateLimitError{Reset: fx.at.Add(20 * time.Minute)}
		}
	}
	fx.at = fx.at.Add(pastRetry)
	fx.read(t)
	sync = fx.status(t)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, []any{fx.at.Add(20 * time.Minute).Unix(), limit.Until, 2}, []any{sync.DueAt, sync.DueAt, sync.ClosedPage}, "of all calls with the token")
	assert.Equal(t, fx.at.Unix(), sync.ListSyncedAt, "the open ones were read")
	fx.at = fx.at.Add(20 * time.Minute)
	fx.read(t)
	assert.Equal(t, []int{1, 2, 3, 2, 3, 2, 3}, f.pages)
	assert.NotZero(t, fx.status(t).ClosedSyncedAt)
}

// TestHistoryFailures: the others do not wait for one the forge fails to tell of,
// which is given up after a day.
func TestHistoryFailures(t *testing.T) {
	fx, f := newClosedFixture(t)
	for n := range int64(4) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*time.Hour))
	}
	delete(f.snapshots, 1)
	f.failed = map[int64]error{2: errDown}
	f.snapshots[3].UpdatedAt -= 10 // as it was before
	fx.read(t)
	sync := fx.history(t, 0)
	assert.NotZero(t, fx.pull(t, 4).HistoryOf)
	assert.Zero(t, fx.pull(t, 3).HistoryOf)
	assert.Equal(t, fx.at.Add(askRetry).Unix(), sync.HistoryDueAt)
	assert.Zero(t, sync.HistoryReadAt)

	f.err = errDown
	sync = fx.history(t, askRetry)
	assert.Equal(t, fx.at.Add(pastRetry).Unix(), sync.HistoryDueAt)
	assert.Empty(t, sync.Error, "the open ones are told")
	f.err, f.broken = nil, true
	sync = fx.history(t, pastRetry)
	assert.Equal(t, fx.at.Add(pastRetry).Unix(), sync.HistoryDueAt, "a bug of the client")
	f.broken = false
	f.snapshots[3].UpdatedAt += 10
	reads := len(f.read)
	for sync.HistoryDueAt != 0 {
		sync = fx.history(t, time.Unix(sync.HistoryDueAt, 0).Sub(fx.at))
		require.Less(t, len(f.read), reads+100)
	}
	assert.NotZero(t, fx.pull(t, 3).HistoryOf)
	assert.NotZero(t, sync.HistoryReadAt, "all that can be known is")
	assert.Zero(t, fx.pull(t, 1).HistoryOf)
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State, "it stays")
}

// TestNoClosedLister: of a forge that does not list them nothing is read.
func TestNoClosedLister(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	fx.read(t)
	sync := fx.status(t)
	assert.Equal(t, []int64{0, 0, 0, 0, 0}, []int64{sync.ClosedSyncedAt, sync.ClosedBeganAt, sync.ClosedRetryAt, sync.HistoryDueAt, sync.HistoryAsks})
	assert.Equal(t, fx.at.Add(syncEvery).Unix(), sync.DueAt)
	assert.EqualValues(t, 1, sync.Calls)
	fx.sweepHistory()
	stored, err := fx.store.JobsOfKind(HistoryJobKind)
	require.NoError(t, err)
	assert.Empty(t, stored)
}

// listOnlyForge lists those that ended and tells no reviews.
type listOnlyForge struct {
	*pagedForge
	of *closedForge
}

func (f *listOnlyForge) PullRequestClosedPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) ([]*forge_types.PullRequest, bool, error) {
	return f.of.PullRequestClosedPage(ctx, u, r, p)
}

// TestClosedWithoutReviews: of a forge that lists them but tells no reviews all
// is known once they are listed.
func TestClosedWithoutReviews(t *testing.T) {
	fx, f := newClosedFixture(t)
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return &listOnlyForge{pagedForge: f.pagedForge, of: f}, nil }
	f.end(1, fx.at)
	fx.read(t)
	sync := fx.history(t, 0)
	assert.Equal(t, []int64{fx.at.Unix(), 0}, []int64{sync.HistoryReadAt, sync.HistoryDueAt})
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)
}

// slowForge is a closedForge whose answer to a read of a pull request that ended
// waits.
type slowForge struct {
	*closedForge
	mu      sync.Mutex
	waiting chan struct{}
	answer  chan struct{}
	once    sync.Once
}

func (f *slowForge) PullSnapshots(ctx context.Context, u *model.User, r *model.Repo, numbers []int64) (*forge_types.PullSnapshots, forge_types.CallBudget, error) {
	if slices.Contains(numbers, 1) {
		f.once.Do(func() { close(f.waiting) })
		<-f.answer
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closedForge.PullSnapshots(ctx, u, r, numbers)
}

func (f *slowForge) PullMerges(ctx context.Context, u *model.User, r *model.Repo) ([]forge_types.PullMergeOf, forge_types.CallBudget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closedForge.PullMerges(ctx, u, r)
}

// TestOpenDoNotWaitForHistory: while the forge takes its time for the reviews of
// those that ended, a webhook of an open one has it listed and its review read.
func TestOpenDoNotWaitForHistory(t *testing.T) {
	fx, closed := newClosedFixture(t)
	f := &slowForge{closedForge: closed, waiting: make(chan struct{}), answer: make(chan struct{})}
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return f, nil }
	fx.at = time.Now()
	f.end(1, fx.at.Add(-aDay))
	fx.read(t)

	s := New(fx.store, fx.forgeOf, NewWriter(fx.store, fx.itsForge, nil, nil))
	runner, err := jobs.New(fx.store, jobs.Options{Poll: 5 * time.Millisecond})
	require.NoError(t, err)
	require.NoError(t, s.Register(runner, nil))
	require.NoError(t, fx.store.PullHistorySave(fx.repo, &model.PullSync{HistoryDueAt: 1, HistoryAsks: fx.status(t).HistoryAsks}))
	ctx, stop := context.WithCancelCause(t.Context())
	var running sync.WaitGroup
	running.Go(func() { runner.Run(ctx) })
	defer func() {
		stop(nil)
		running.Wait()
	}()
	s.sweepHistory()
	<-f.waiting
	f.mu.Lock()
	f.told(100, time.Now().Unix())
	f.mu.Unlock()
	s.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 0})
	require.Eventually(t, func() bool {
		rows, err := fx.store.PullsKept(fx.repo.ID, 100)
		return err == nil && len(rows) == 1 && rows[0].ReviewOf != 0
	}, 30*time.Second, 5*time.Millisecond)
	assert.Zero(t, fx.pull(t, 1).HistoryOf, "still asked for")
	close(f.answer)
	require.Eventually(t, func() bool { return fx.pull(t, 1).HistoryOf != 0 }, 30*time.Second, 5*time.Millisecond)
}

// TestHistoryTakesTurns: a repo with many that ended leaves the others their turn.
func TestHistoryTakesTurns(t *testing.T) {
	fx, f := newClosedFixture(t)
	for n := range int64(3 * historyAtOnce) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*time.Hour))
	}
	fx.writer.changed = nil
	fx.read(t)
	other := fx.addRepo(t, "n", fx.repo.UserID)
	fx.at = fx.at.Add(time.Second)
	_, err := fx.store.PullSyncSave(other, &model.PullSync{HistoryAsks: 1, HistoryDueAt: fx.at.Unix()})
	require.NoError(t, err)
	first := func() int64 {
		due, err := fx.store.PullHistoriesDue(fx.at.Unix(), nil, 1)
		require.NoError(t, err)
		require.Len(t, due, 1)
		return due[0]
	}
	assert.Equal(t, fx.repo.ID, first())
	fx.history(t, time.Second)
	assert.Equal(t, other.ID, first())
}

// TestHistoryOf: what is kept of the events: no words, no bots.
func TestHistoryOf(t *testing.T) {
	bot := forge_types.PullUser{Login: "helper", Bot: true}
	who := func(login string) forge_types.PullReviewer { return forge_types.PullReviewer{PullUser: user(login)} }
	told := []forge_types.PullEvent{
		{Kind: forge_types.PullEventReady, At: 1, Actor: bot},
		{Kind: forge_types.PullEventDraft, At: 2, Actor: user("anna")},
		{Kind: forge_types.PullEventForcePush, At: 3, Actor: user("anna")},
		{Kind: forge_types.PullEventRequested, At: 4, Actor: bot, Subject: who("carl")},
		{Kind: forge_types.PullEventRequested, At: 5, Actor: user("anna"), Subject: forge_types.PullReviewer{PullUser: bot}},
		{Kind: forge_types.PullEventRequested, At: 6, Actor: user("anna"), Subject: forge_types.PullReviewer{PullUser: user("o/team"), Team: true}},
		{Kind: forge_types.PullEventUnrequested, At: 7, Actor: user("anna"), Subject: who("carl")},
		{Kind: forge_types.PullEventReview, At: 8, Actor: user("dora"), State: model.PullReviewDismissed, Dismissed: model.PullReviewApproved, Body: "words"},
		{Kind: forge_types.PullEventReview, At: 9, Actor: bot, State: model.PullReviewCommented},
		{Kind: forge_types.PullEventReview, At: 10, Actor: user("dora"), State: "pending"},
		{Kind: forge_types.PullEventReview, At: 11, Actor: user("anna"), State: model.PullReviewCommented},
		{Kind: forge_types.PullEventComment, At: 12, Actor: user("anna"), Body: "words"},
	}
	assert.Equal(t, []model.PullHistoryEvent{
		{Kind: model.PullHistoryReady, At: 1},
		{Kind: model.PullHistoryDraft, At: 2, Who: "anna"},
		{Kind: model.PullHistoryForcePush, At: 3, Who: "anna"},
		{Kind: model.PullHistoryRequested, At: 4, Who: "carl"},
		{Kind: model.PullHistoryRequested, At: 6, Who: "o/team", Team: true},
		{Kind: model.PullHistoryUnrequested, At: 7, Who: "carl"},
		{Kind: model.PullHistoryReview, At: 8, Who: "dora", State: model.PullReviewApproved},
		{Kind: model.PullHistoryReview, At: 11, Who: "anna", State: model.PullReviewCommented},
	}, historyOf(told))
	assert.Empty(t, historyOf(nil))

	var many []forge_types.PullEvent
	for i := range model.PullHistoryMax + 7 {
		many = append(many, forge_types.PullEvent{Kind: forge_types.PullEventReady, At: int64(i), Actor: user(fmt.Sprint(i))})
	}
	kept := historyOf(many)
	assert.Len(t, kept, model.PullHistoryMax)
	assert.EqualValues(t, 7, kept[0].At, "the last ones")
}
