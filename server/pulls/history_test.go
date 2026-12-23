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

	"github.com/prometheus/client_golang/prometheus/testutil"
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
	pages      []int
	onPage     func(page int)
	closedErr  error
	listBudget forge_types.CallBudget
	// heavy is the one no call that asks for it succeeds, with heavyErr, or a
	// panic if nil; silent the one it does not tell of
	heavy, silent int64
	heavyErr      error
}

func (f *closedForge) PullSnapshots(ctx context.Context, u *model.User, r *model.Repo, numbers []int64) (*forge_types.PullSnapshots, forge_types.CallBudget, error) {
	if f.heavy != 0 && slices.Contains(numbers, f.heavy) {
		f.read = append(f.read, numbers)
		if f.heavyErr == nil {
			panic("a bug") //nolint:forbidigo
		}
		return new(forge_types.PullSnapshots), forge_types.CallBudget{}, f.heavyErr
	}
	told, budget, err := f.reviewForge.PullSnapshots(ctx, u, r, numbers)
	told.Told = slices.DeleteFunc(told.Told, func(s *forge_types.PullSnapshot) bool {
		return s.Index == model.ForgeRemoteID(strconv.FormatInt(f.silent, 10))
	})
	return told, budget, err
}

func (f *closedForge) PullRequestClosedPage(_ context.Context, _ *model.User, _ *model.Repo, p *model.ListOptions) ([]*forge_types.PullRequest, bool, forge_types.CallBudget, error) {
	if f.onPage != nil {
		f.onPage(p.Page)
	}
	f.pages = append(f.pages, p.Page)
	if f.closedErr != nil {
		return nil, false, f.listBudget, f.closedErr
	}
	all := slices.Clone(f.closed)
	slices.SortStableFunc(all, func(a, b *forge_types.PullRequest) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	from := min((p.Page-1)*f.pageSize, len(all))
	to := min(from+f.pageSize, len(all))
	return all[from:to], to < len(all), f.listBudget, nil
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

// history makes the next read of those that ended after d, if due.
func (fx *fixture) history(t *testing.T, d time.Duration) *model.PullHistorySync {
	t.Helper()
	fx.at = fx.at.Add(d)
	require.NoError(t, fx.SyncHistory(t.Context(), fx.repo.ID))
	return fx.past(t)
}

func (fx *fixture) past(t *testing.T) *model.PullHistorySync {
	t.Helper()
	sync, err := fx.store.PullHistorySync(fx.repo.ID)
	require.NoError(t, err)
	return sync
}

// all reads those that ended until all are known, the open ones as they are due.
func (fx *fixture) all(t *testing.T) *model.PullHistorySync {
	t.Helper()
	for range 500 {
		h, sync := fx.past(t), fx.status(t)
		if h.ReadAt != 0 && h.DueAt > fx.at.Unix() && h.ReadAt >= sync.ResumedAt && h.BeganAt == 0 && h.ReadAt == h.ListedAt {
			return h
		}
		if sync.DueAt <= fx.at.Unix() {
			_, err := fx.Sync(t.Context(), fx.repo.ID)
			require.NoError(t, err)
		}
		fx.history(t, 0)
		fx.at = fx.at.Add(historyPause)
		if next := min(fx.past(t).DueAt, fx.status(t).DueAt); next > fx.at.Unix() {
			fx.at = time.Unix(next, 0)
		}
	}
	require.Fail(t, "never all known")
	return nil
}

// until reads the open ones as they are due until then.
func (fx *fixture) until(t *testing.T, then time.Time) {
	t.Helper()
	for fx.at.Add(syncEveryMax).Before(then) {
		fx.read(t)
	}
	fx.at = then
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
}

// numbersRead are the numbers with a history.
func (fx *fixture) numbersRead(t *testing.T, of ...int64) (read []int64) {
	t.Helper()
	for _, n := range of {
		if fx.pull(t, n).HistoryOf != 0 {
			read = append(read, n)
		}
	}
	return read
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
	f.end(51, fx.at.Add(-91*aDay))
	f.update(51, fx.at.Add(-30*aDay)) // ended before, though somebody wrote since
	for n := range int64(20) {
		f.end(60+n, fx.at.Add(-time.Duration(100+n)*aDay))
	}

	fx.history(t, 0)
	assert.Empty(t, f.pages, "the open ones first")
	fx.read(t)
	assert.Empty(t, f.pages, "not by the read of the open ones")
	began, told := fx.at.Unix(), fx.changed
	sync := fx.history(t, 0)
	fx.history(t, 0)
	assert.Equal(t, []int{1}, f.pages, "with a pause")
	assert.Equal(t, []int64{began, 1, 0, began}, []int64{sync.BeganAt, int64(sync.Page), sync.ListedAt, sync.DueAt})
	assert.Equal(t, []int64{100}, fx.openNumbers(t))

	// another server
	again := New(fx.store, fx.forgeOf, NewWriter(fx.store, fx.itsForge, nil, func(int64) { fx.changed++ }))
	again.now, again.writer.now, again.queue = fx.now, fx.now, fx.queue(t)
	fx.Reader = again
	for fx.past(t).EndedAt == 0 {
		fx.history(t, historyPause)
		require.Less(t, len(f.pages), 20)
	}
	assert.Equal(t, []int{1, 2, 3, 4, 5, 6, 7, 8}, f.pages, "until one ended before")
	assert.Empty(t, f.read, "the list first")
	assert.Equal(t, HistoryReading, HistoryTroubleOf(fx.status(t), fx.past(t), fx.at))
	sync = fx.all(t)
	assert.Equal(t, []int64{began, 0, 0, began}, []int64{sync.ListedAt, sync.BeganAt, int64(sync.Page), sync.ReadAt})
	assert.Equal(t, time.Unix(began, 0).Add(closedEvery).Unix(), sync.DueAt)
	assert.Empty(t, HistoryTroubleOf(fx.status(t), sync, fx.at))
	assert.Equal(t, told, fx.changed, "nobody was told")
	row := fx.pull(t, 50)
	assert.Equal(t, []any{model.PullMerged, "ended", "anna"}, []any{row.State, row.Title, row.Author})
	for _, n := range []int64{51, 60} {
		kept, err := fx.store.PullsKept(fx.repo.ID, n)
		require.NoError(t, err)
		assert.Empty(t, kept, "ended before")
	}
	fx.history(t, time.Hour)
	assert.Len(t, f.pages, 8, "once")
	fx.at = time.Unix(sync.DueAt, 0)
	fx.history(t, 0)
	assert.Len(t, f.pages, 9, "and once a day")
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
	fx.all(t)
	assert.Equal(t, [][]int64{{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, {11, 12, 13}}, f.read)
	assert.Equal(t, told, fx.changed, "nobody was told")

	row := fx.pull(t, 1)
	assert.Equal(t, []model.PullHistoryEvent{
		{Kind: model.PullHistoryRequested, At: row.ClosedAt - 900, Who: "carl"},
		{Kind: model.PullHistoryReview, At: row.ClosedAt - 500, Who: "carl", State: model.PullReviewApproved},
	}, row.History)
	assert.Equal(t, []int64{row.ForgeUpdatedAt, model.PullHistoryVersion}, []int64{row.HistoryOf, int64(row.HistoryVersion)})
	people, err := fx.store.PullPeople([]int64{fx.repo.ID}, 0)
	require.NoError(t, err)
	var logins []string
	for _, p := range people {
		logins = append(logins, p.Login)
	}
	assert.Equal(t, []string{"anna", "carl"}, logins)

	// of a server that kept less of it
	require.NoError(t, savePull(fx.store, fx.repo, func() *model.Pull {
		row.HistoryVersion = model.PullHistoryVersion - 1
		return row
	}()))
	fx.at = fx.at.Add(closedEvery)
	fx.history(t, 0)
	fx.history(t, historyPause)
	assert.Equal(t, []int64{1}, f.read[2], "read again, and no other")
}

// TestClosedOfBot: the list tells whether an author is a bot, whatever the name.
func TestClosedOfBot(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.end(1, fx.at)
	f.closed[0].Author, f.closed[0].AuthorBot = "Copilot", true
	fx.read(t)
	fx.history(t, 0)
	assert.True(t, fx.pull(t, 1).AuthorBot)
	people, err := fx.store.PullPeople([]int64{fx.repo.ID}, 0)
	require.NoError(t, err)
	assert.Empty(t, people)
}

// TestHistoryLeavesTheLimits: once 60 % of a limit are left no such call is made
// that counts for it, while an open one that changed is read; they go on where
// they were once it is reset. What is all known does not wait for a limit.
func TestHistoryLeavesTheLimits(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.pageSize = 2 * historyAtOnce
	for n := range int64(3 * historyAtOnce) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*aDay))
	}
	f.told(100, fx.at.Unix())
	fx.read(t)
	fx.after(t, 0)
	f.read = nil
	reset := fx.at.Add(40 * time.Minute)
	f.listBudget = forge_types.CallBudget{Limit: 5000, Left: 3000, Reset: reset}
	f.budget = forge_types.CallBudget{Limit: 5000, Left: 3001, Reset: reset.Add(time.Minute)}
	fx.history(t, 0)
	assert.Equal(t, []int{1}, f.pages)
	sync := fx.history(t, historyPause)
	assert.Equal(t, []int{1}, f.pages)
	assert.Len(t, f.read, 1, "the reviews of those listed do not wait for the list")
	assert.Equal(t, fx.at.Unix(), sync.DueAt)
	f.budget.Left = 3000
	sync = fx.history(t, historyPause)
	assert.Len(t, f.read, 2)
	assert.Equal(t, reset.Unix()+1, sync.DueAt)
	assert.Equal(t, []float64{2, 0}, []float64{testutil.ToFloat64(fx.Reader.past.WithLabelValues("list", "waiting")), testutil.ToFloat64(fx.Reader.past.WithLabelValues("reviews", "waiting"))})

	f.update(100, fx.at)
	fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 100})
	fx.after(t, reviewSettle)
	assert.Equal(t, []int64{100}, f.read[2], "it changed")
	sync.DueAt = 0
	require.NoError(t, fx.store.PullHistorySyncSave(fx.repo, sync))
	fx.history(t, time.Minute+historyYields)
	assert.Equal(t, []int{1, 3}, []int{len(f.pages), len(f.read)}, "due or not")

	fx.until(t, reset.Add(time.Second))
	f.listBudget.Reset = reset.Add(time.Hour)
	fx.history(t, 0)
	assert.Equal(t, []int{1, 2}, f.pages)
	assert.Len(t, f.read, 3, "that of the reviews is not reset yet")
	f.budget.Reset = reset.Add(time.Hour)
	fx.history(t, time.Minute+historyYields)
	assert.Len(t, f.read, 4)
	fx.read(t)
	sync = fx.history(t, historyPause)
	assert.NotZero(t, sync.ReadAt, "all is known, whatever the limits are")
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.EqualValues(t, 3000, limit.ReviewLeft)
}

// TestHistoryLimited: a forge that limits the token is not asked by any read
// before it said.
func TestHistoryLimited(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.end(1, fx.at)
	fx.read(t)
	until := fx.at.Add(5 * time.Minute)
	f.closedErr = &forge_types.RateLimitError{Reset: until}
	sync := fx.history(t, 0)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, []int64{until.Unix(), until.Unix()}, []int64{limit.Until, sync.DueAt})
	assert.Empty(t, fx.status(t).Error, "of the open ones nothing failed")
	f.closedErr = nil
	fx.until(t, until)
	fx.history(t, 0)
	f.err = &forge_types.RateLimitError{Reset: fx.at.Add(20 * time.Minute)}
	fx.history(t, historyPause)
	limit, err = fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, until.Add(20*time.Minute).Unix(), limit.ReviewUntil)
	fx.read(t)
	sync = fx.history(t, 0)
	assert.Len(t, f.read, 1)
	assert.Equal(t, []int64{0, limit.ReviewUntil}, []int64{sync.BeganAt, sync.DueAt})
}

// TestLimitToldMeanwhile: a read that succeeds does not undo that another was
// refused while it was made.
func TestLimitToldMeanwhile(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.told(100, fx.at.Unix())
	f.budget = forge_types.CallBudget{Limit: 5000, Left: 4900, Reset: fx.at.Add(time.Hour)}
	fx.read(t)
	until := fx.at.Add(20 * time.Minute).Unix()
	f.onRead = func() { require.NoError(t, fx.store.PullReviewLimited(fx.repo.UserID, until)) }
	fx.after(t, 0)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, until, limit.ReviewUntil)
}

// TestHistoryOfOwner: the repos of one owner take turns with a pause, those of
// another do not wait for them, and none is asked while the forge does not answer
// one of them.
func TestHistoryOfOwner(t *testing.T) {
	fx, f := newClosedFixture(t)
	fx.writer.changed = nil
	f.repoID = ""
	for n := range int64(3 * historyAtOnce) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*time.Hour))
	}
	require.NoError(t, fx.store.CreateUser(&model.User{Login: "other", ForgeRemoteID: "u2", Hash: "h2"}))
	stranger, err := fx.store.GetUserByLogin(0, "other")
	require.NoError(t, err)
	second, third := fx.addRepo(t, "n", fx.repo.UserID), fx.addRepo(t, "m", stranger.ID)
	fx.at = fx.at.Add(syncEveryMax)
	for _, repo := range []*model.Repo{fx.repo, second, third} {
		_, err := fx.Sync(t.Context(), repo.ID)
		require.NoError(t, err)
	}
	due := func() []int64 {
		t.Helper()
		ids, err := fx.store.PullHistoriesDue(fx.at.Unix(), nil, 10)
		require.NoError(t, err)
		return ids
	}
	assert.Equal(t, []int64{fx.repo.ID, third.ID}, due(), "one of each owner")
	except, err := fx.store.PullHistoriesDue(fx.at.Unix(), []int64{second.ID}, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{third.ID}, except, "that has none queued")
	fx.history(t, 0)
	assert.Equal(t, []int64{third.ID}, due())
	require.NoError(t, fx.SyncHistory(t.Context(), second.ID))
	assert.Len(t, f.pages, 1, "not before the pause is over")
	fx.at = fx.at.Add(historyPause)
	assert.Equal(t, []int64{second.ID, third.ID}, due(), "the other's turn")

	f.closedErr, f.err = context.DeadlineExceeded, context.DeadlineExceeded
	require.NoError(t, fx.SyncHistory(t.Context(), second.ID))
	assert.Len(t, f.pages, 2)
	fx.at = fx.at.Add(syncEvery - time.Second)
	assert.Equal(t, []int64{third.ID}, due())
	fx.history(t, 0)
	assert.Len(t, f.pages, 2)
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, []int64{0, 0}, []int64{limit.Until, limit.DownSince}, "the open ones are asked for as ever")
	fx.at = fx.at.Add(time.Second)
	assert.Contains(t, due(), fx.repo.ID)
	fx.history(t, 0)
	limit, err = fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.NotZero(t, limit.HistoryDownSince)
	assert.Equal(t, fx.at.Add(syncEvery).Unix(), limit.HistoryUntil)
	f.closedErr, f.err = nil, nil
	fx.history(t, askRetry+syncEvery)
	limit, err = fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Zero(t, limit.HistoryDownSince)
}

// TestHistoryYields: no such read is made while a review of the owner's open ones
// is read or waits to be, for a minute at most.
func TestHistoryYields(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.end(1, fx.at)
	f.told(100, fx.at.Unix())
	fx.read(t)
	fx.after(t, 0)
	fx.history(t, 0)
	f.read = nil
	f.update(100, fx.at)
	fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 100})
	fx.history(t, reviewSettle+historyPause)
	assert.Empty(t, f.read, "one waits to be read")
	f.onRead = func() {
		f.onRead = nil
		require.NoError(t, fx.SyncHistory(t.Context(), fx.repo.ID))
	}
	fx.after(t, 0)
	assert.Equal(t, [][]int64{{100}}, f.read, "one is read")
	fx.history(t, historyPause)
	assert.Equal(t, [][]int64{{100}, {1}}, f.read, "then it is")

	waiting := func() {
		t.Helper()
		fx, f = newClosedFixture(t)
		f.end(1, fx.at)
		fx.read(t)
		fx.history(t, 0)
		require.NoError(t, fx.store.PullReviewAsk(fx.repo.ID, fx.at.Unix()))
	}
	waiting()
	fx.history(t, historyPause)
	assert.Len(t, f.read, 1, "it is due, and nothing reads it yet: with many repos one always is")
	waiting()
	fx.sweepReviews()
	fx.history(t, historyPause)
	assert.Empty(t, f.read)
	fx.history(t, historyYields)
	assert.Len(t, f.read, 1, "else never, with many of them")

	// the job waits for it to end
	waiting()
	fx.sweepReviews()
	fx.at = fx.at.Add(historyPause)
	looks := 0
	fx.now = func() time.Time {
		if looks++; looks == 5 {
			require.NoError(t, fx.SyncReviews(t.Context(), fx.repo.ID))
		}
		return fx.at
	}
	require.NoError(t, fx.runHistory(t.Context(), jobs.Job{Payload: fmt.Appendf(nil, `{"repo_id":%d}`, fx.repo.ID)}))
	assert.Len(t, f.read, 1)
	assert.Greater(t, looks, 5)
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
		before = fx.changed
		fx.history(t, 0)
		sync := fx.history(t, historyPause+historyYields)
		assert.Len(t, f.read, 1, "the read that was asked for tells of it")
		assert.Equal(t, []int64{0, fx.at.Add(askRetry).Unix()}, []int64{sync.ReadAt, sync.DueAt}, "and until then it is not known")
		fx.after(t, 0)
		assert.Greater(t, fx.changed, before, "to who looks at it")
		row := fx.pull(t, 1)
		assert.Len(t, row.History, 2)
		assert.Equal(t, row.ForgeUpdatedAt, row.HistoryOf)
		fx.all(t)
		assert.Len(t, f.read, 2, "by the one read")
	})
	t.Run("opened and closed unseen", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		fx.read(t)
		began := fx.all(t).ListedAt
		f.end(1, fx.at.Add(time.Hour))
		f.end(2, time.Unix(began, 0).Add(-2*time.Hour)) // of before the overlap: not asked for
		fx.at = time.Unix(began, 0).Add(closedEvery)
		fx.history(t, 0)
		fx.all(t)
		assert.Len(t, fx.pull(t, 1).History, 2)
		assert.Equal(t, []int{1, 1}, f.pages)
	})
	t.Run("closed while the list is read", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		f.told(1, fx.at.Unix())
		fx.read(t)
		fx.after(t, 0)
		s := f.end(1, fx.at)
		before := fx.changed
		fx.history(t, 0) // before the webhook and the list of the open ones
		assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)
		assert.Greater(t, fx.changed, before, "told")
		s.UpdatedAt = fx.at.Unix()
		fx.after(t, reviewSettle)
		assert.Len(t, fx.pull(t, 1).History, 2, "read as after a webhook")
	})
	t.Run("opened again", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		f.end(1, fx.at)
		fx.read(t)
		fx.all(t)
		require.Len(t, fx.pull(t, 1).History, 2)
		f.closed = nil
		opened := f.told(1, fx.at.Unix()).PullRequest
		opened.State, opened.BaseRepoID = model.PullOpen, f.repoID
		fx.hooked(&opened)
		fx.after(t, reviewSettle)
		row := fx.pull(t, 1)
		assert.Equal(t, []any{model.PullOpen, int64(0), 0, 0}, []any{row.State, row.HistoryOf, len(row.History), row.HistoryVersion})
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
		began := fx.all(t).ListedAt
		s.Events = append(s.Events, forge_types.PullEvent{Kind: forge_types.PullEventReview, At: fx.at.Unix() + 60, Actor: user("dora"), State: model.PullReviewCommented, Body: "late"})
		f.update(1, fx.at.Add(time.Minute))
		fx.at = time.Unix(began, 0).Add(closedEvery)
		fx.history(t, 0)
		fx.all(t)
		assert.Len(t, fx.pull(t, 1).History, 3, "found by the list of the day")

		s.Events = append(s.Events, forge_types.PullEvent{Kind: forge_types.PullEventReview, At: fx.at.Unix(), Actor: user("emil"), State: model.PullReviewApproved})
		f.update(1, fx.at)
		fx.at = fx.at.Add(time.Minute)
		fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
		fx.after(t, reviewSettle)
		assert.Len(t, fx.pull(t, 1).History, 4, "told by a webhook")
	})
	t.Run("not read for long", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		fx.read(t)
		fx.all(t)
		assert.Empty(t, HistoryTroubleOf(fx.status(t), fx.past(t), fx.at))
		fx.at = fx.at.Add(5 * time.Hour) // the server was off
		f.end(1, fx.at.Add(-time.Hour))
		assert.Empty(t, HistoryTroubleOf(fx.status(t), fx.past(t), fx.at), "the open ones are told as stale")
		fx.read(t)
		assert.Equal(t, HistoryReading, HistoryTroubleOf(fx.status(t), fx.past(t), fx.at))
		ids, err := fx.store.PullHistoriesDue(fx.at.Unix(), nil, 1)
		require.NoError(t, err)
		assert.Equal(t, []int64{fx.repo.ID}, ids, "at once, not once a day passed")
		fx.history(t, 0)
		assert.Equal(t, HistoryReading, HistoryTroubleOf(fx.status(t), fx.past(t), fx.at), "until its review is read")
		sync := fx.all(t)
		assert.Len(t, fx.pull(t, 1).History, 2)
		assert.Empty(t, HistoryTroubleOf(fx.status(t), sync, fx.at))
		assert.Equal(t, HistoryReading, HistoryTroubleOf(fx.status(t), sync, fx.at.Add(HistoryLate)), "its reads stopped")
	})
}

// TestReopenedMeanwhile: one opened again while the list is read moves those after
// it to pages already read: they are not missed.
func TestReopenedMeanwhile(t *testing.T) {
	for name, kept := range map[string]bool{"known": true, "not kept as it ended long ago": false} {
		t.Run(name, func(t *testing.T) {
			fx, f := newClosedFixture(t)
			f.pageSize = 2
			for n := range int64(10) {
				f.end(n+1, fx.at.Add(-time.Duration(n+1)*aDay))
			}
			if !kept {
				f.end(1, fx.at.Add(-100*aDay))
				f.update(1, fx.at.Add(-aDay))
			}
			f.onPage = func(page int) {
				if page == 3 {
					f.onPage = nil
					f.closed = slices.DeleteFunc(f.closed, func(o *forge_types.PullRequest) bool { return o.Index == "1" })
					f.told(1, fx.at.Unix())
				}
			}
			fx.read(t)
			for len(f.pages) < 7 {
				fx.history(t, historyPause)
				fx.read(t)
				fx.after(t, 0)
			}
			assert.NotEmpty(t, fx.numbersRead(t, 2, 3, 4), "the reviews do not wait for the second")
			assert.Zero(t, fx.past(t).ReadAt)
			fx.all(t)
			assert.Equal(t, []int64{1}, fx.openNumbers(t))
			assert.Len(t, fx.numbersRead(t, 2, 3, 4, 5, 6, 7, 8, 9, 10), 9)
			assert.Equal(t, []int{1, 2, 3, 4, 5, 1, 2, 3, 4, 5}, f.pages, "a second pass, and no third")
		})
	}
}

// TestClosedFailures: a forge that fails to list those that ended does not make
// the open ones fail, nor keep the reviews of those listed from being read, and is
// asked again later for the page it failed at.
func TestClosedFailures(t *testing.T) {
	for name, fail := range map[string]func(*closedForge){
		"fails":   func(f *closedForge) { f.closedErr = errDown },
		"a bug":   func(*closedForge) { panic("a bug") }, //nolint:forbidigo
		"no time": func(f *closedForge) { f.closed[2].UpdatedAt, f.closed[2].ClosedAt, f.closed[2].MergedAt = 0, 0, 0 },
	} {
		t.Run(name, func(t *testing.T) {
			fx, f := newClosedFixture(t)
			f.pageSize = 1
			f.told(100, fx.at.Unix())
			for n := range int64(3) {
				f.end(n+1, fx.at.Add(-time.Duration(n+1)*aDay))
			}
			whole := *f.closed[2]
			f.onPage = func(page int) {
				if page == 3 {
					fail(f)
				}
			}
			fx.read(t)
			fx.after(t, 0)
			for range 3 {
				fx.history(t, historyPause)
			}
			sync := fx.past(t)
			assert.NotEmpty(t, sync.ListError)
			began := sync.ListErrorAt
			assert.Equal(t, []int64{2, fx.at.Add(pastRetry).Unix()}, []int64{int64(sync.Page), sync.ListRetryAt})
			fx.read(t)
			assert.Empty(t, fx.status(t).Error)
			assert.Equal(t, []int64{100}, fx.openNumbers(t))
			fx.after(t, 0)
			fx.history(t, historyPause)
			assert.Len(t, fx.numbersRead(t, 1, 2), 2)
			assert.NotEmpty(t, fx.past(t).ListError, "that the reviews are told does not tell of the list")
			assert.Equal(t, began, fx.past(t).ListErrorAt)
			assert.Empty(t, fx.past(t).ReviewError)
			pages := len(f.pages)
			f.onPage, f.closedErr, *f.closed[2] = nil, nil, whole
			fx.history(t, historyPause)
			assert.Len(t, f.pages, pages, "not yet")
			fx.at = time.Unix(fx.past(t).ListRetryAt, 0)
			fx.all(t)
			assert.Equal(t, 3, f.pages[pages])
			assert.NotZero(t, fx.pull(t, 3).HistoryOf)
			assert.Empty(t, fx.past(t).ListError)
		})
	}
}

// TestHistoryUntold: the others do not wait for one the forge fails to tell of,
// which is given up after a day and some tries, until it changes.
func TestHistoryUntold(t *testing.T) {
	fx, f := newClosedFixture(t)
	for n := range int64(5) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*time.Hour))
	}
	gone := f.snapshots[1]
	delete(f.snapshots, 1)
	f.failed = map[int64]error{2: errDown}
	f.snapshots[3].UpdatedAt -= 10 // as it was before
	f.silent = 5
	fx.read(t)
	fx.history(t, 0)
	sync := fx.history(t, historyPause)
	assert.Equal(t, []int64{4}, fx.numbersRead(t, 1, 2, 3, 4, 5))
	assert.Equal(t, fx.at.Add(askRetry).Unix(), sync.DueAt)
	assert.Empty(t, sync.ReviewError)
	f.snapshots[3].UpdatedAt += 10
	f.silent = 0

	// the server is off right after
	fx.at = fx.at.Add(askKeep + time.Hour)
	fx.read(t)
	assert.Zero(t, fx.past(t).ReadAt)
	fx.all(t)
	assert.Equal(t, []int64{3, 4, 5}, fx.numbersRead(t, 1, 2, 3, 4, 5))
	assert.GreaterOrEqual(t, fx.pull(t, 1).ReviewTries, historyTries, "tried, however long ago the first was")
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State, "it stays")

	f.snapshots[1], f.failed = gone, nil
	f.update(1, fx.at)
	fx.at = time.Unix(fx.past(t).DueAt, 0)
	fx.history(t, 0)
	fx.all(t)
	assert.Equal(t, []int64{1, 3, 4, 5}, fx.numbersRead(t, 1, 2, 3, 4, 5), "asked for again as it changed")
}

// TestHistoryFailsWithOne: one that makes the whole call fail is found and does not
// hold the others back; a forge that fails for any marks none.
func TestHistoryFailsWithOne(t *testing.T) {
	for name, err := range map[string]error{"no answer in time": context.DeadlineExceeded, "an error": errDown, "a bug": nil} {
		t.Run(name, func(t *testing.T) {
			fx, f := newClosedFixture(t)
			var all []int64
			for n := range int64(30) {
				f.end(n+1, fx.at.Add(-time.Duration(n+1)*time.Hour))
				all = append(all, n+1)
			}
			f.heavy, f.heavyErr = 3, err
			fx.read(t)
			reads := func() int { return len(f.read) }
			fx.history(t, 0)
			for len(fx.numbersRead(t, all...)) < 29 {
				fx.history(t, historyPause)
				require.Less(t, reads(), 20)
			}
			row := fx.pull(t, 3)
			assert.Zero(t, row.HistoryOf)
			assert.NotZero(t, row.ReviewFailedAt)
			limit, limitErr := fx.store.PullLimit(fx.repo.UserID)
			require.NoError(t, limitErr)
			assert.Zero(t, limit.HistoryDownSince)
		})
	}
	t.Run("any", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		for n := range int64(12) {
			f.end(n+1, fx.at.Add(-time.Duration(n+1)*time.Hour))
		}
		fx.read(t)
		fx.history(t, 0)
		f.err = errDown
		for range 5 {
			fx.history(t, historyPause)
		}
		sync := fx.past(t)
		assert.NotEmpty(t, sync.ReviewError)
		assert.Empty(t, sync.ListError)
		assert.Equal(t, fx.at.Add(-historyPause).Add(pastRetry).Unix(), sync.ReviewRetryAt)
		for n := range int64(12) {
			assert.Zero(t, fx.pull(t, n+1).ReviewFailedAt)
		}
		assert.NotEmpty(t, fx.history(t, askRetry).ReviewError, "no other was read since")
		f.err = nil
		fx.at = fx.at.Add(pastRetry)
		fx.all(t)
		assert.Empty(t, fx.past(t).ReviewError)
	})
	t.Run("the only one", func(t *testing.T) {
		fx, f := newClosedFixture(t)
		f.end(1, fx.at)
		fx.read(t)
		fx.history(t, 0)
		f.err = context.DeadlineExceeded
		sync := fx.history(t, historyPause)
		assert.Zero(t, fx.pull(t, 1).ReviewFailedAt, "the forge answers no other call either")
		assert.NotEmpty(t, sync.ReviewError)
		limit, err := fx.store.PullLimit(fx.repo.UserID)
		require.NoError(t, err)
		assert.Equal(t, []int64{fx.at.Unix(), fx.at.Add(syncEvery).Unix()}, []int64{limit.HistoryDownSince, limit.HistoryUntil})

		f.err, f.heavy, f.heavyErr = nil, 1, context.DeadlineExceeded
		sync = fx.history(t, syncEvery)
		assert.NotZero(t, fx.pull(t, 1).ReviewFailedAt, "it answers another")
		assert.Empty(t, sync.ReviewError)
		limit, err = fx.store.PullLimit(fx.repo.UserID)
		require.NoError(t, err)
		assert.Zero(t, limit.HistoryDownSince)
	})
}

// TestHistoryOvertaken: a read of before another that told of the pull request
// meanwhile does not have it fail.
func TestHistoryOvertaken(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.end(1, fx.at)
	fx.read(t)
	fx.history(t, 0)
	old := *f.snapshots[1]
	f.onRead = func() {
		f.onRead = nil
		fx.at = fx.at.Add(3 * time.Second)
		f.update(1, fx.at)
		later := f.snapshots[1].PullRequest
		fx.hooked(&later)
		fx.at = fx.at.Add(reviewSettle)
		fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
		fx.after(t, reviewSettle)
		f.snapshots[1] = &old
	}
	fx.history(t, historyPause)
	row := fx.pull(t, 1)
	assert.Equal(t, row.ForgeUpdatedAt, row.HistoryOf)
	assert.Zero(t, row.ReviewFailedAt)
}

// TestNoClosedLister: of a forge that does not list them nothing is asked, and
// nothing is missing.
func TestNoClosedLister(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	fx.read(t)
	sync := fx.status(t)
	assert.Equal(t, fx.at.Add(syncEvery).Unix(), sync.DueAt)
	assert.EqualValues(t, 1, sync.Calls)
	assert.Zero(t, sync.ResumedAt)
	calls := f.calls
	past := fx.history(t, 0)
	assert.Equal(t, []int64{fx.at.Add(closedEvery).Unix(), fx.at.Unix()}, []int64{past.DueAt, past.ReadAt})
	assert.Equal(t, calls, f.calls)
	assert.Empty(t, f.read)
}

// listOnlyForge lists those that ended and tells no reviews.
type listOnlyForge struct {
	*pagedForge
	of *closedForge
}

func (f *listOnlyForge) PullRequestClosedPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) ([]*forge_types.PullRequest, bool, forge_types.CallBudget, error) {
	return f.of.PullRequestClosedPage(ctx, u, r, p)
}

// TestClosedWithoutReviews: of a forge that lists them but tells no reviews all
// is known once they are listed.
func TestClosedWithoutReviews(t *testing.T) {
	fx, f := newClosedFixture(t)
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return &listOnlyForge{pagedForge: f.pagedForge, of: f}, nil }
	f.end(1, fx.at)
	fx.read(t)
	fx.all(t)
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)
}

// TestHistoryNotConnected: when it is not known how to ask the forge, the reviews
// that wait are read half an hour later, not on the next day.
func TestHistoryNotConnected(t *testing.T) {
	for name, forgeOf := range map[string]func(*model.Repo) (forge.Forge, error){
		"an error": func(*model.Repo) (forge.Forge, error) { return nil, errDown },
		"a bug":    func(*model.Repo) (forge.Forge, error) { panic("a bug") }, //nolint:forbidigo
	} {
		for of, listed := range map[string]bool{"list": false, "reviews": true} {
			t.Run(name+", the "+of, func(t *testing.T) {
				fx, f := newClosedFixture(t)
				f.end(1, fx.at)
				fx.read(t)
				if listed {
					fx.history(t, 0)
					fx.after(t, 0)
					fx.read(t)
				}
				works := fx.forgeOf
				fx.forgeOf = forgeOf
				sync := fx.history(t, 0)
				assert.NotEmpty(t, sync.ListError)
				assert.Equal(t, []int64{0, fx.at.Add(pastRetry).Unix()}, []int64{sync.ReadAt, sync.DueAt})
				fx.forgeOf = works
				fx.at = time.Unix(sync.DueAt, 0)
				assert.Empty(t, fx.all(t).ListError)
			})
		}
	}
}

// TestHistoryOfBusyOwner: with many repos of an owner whose token runs into its
// limit each hour, the open ones are not read for long time and again, and each
// time the list has to be read anew: the reviews are read all the same.
//
// It is an owner of 200 repos with a call each 11 s, a tenth of both.
func TestHistoryOfBusyOwner(t *testing.T) {
	const repos, call = 20, 110 * time.Second
	fx, f := newClosedFixture(t)
	fx.writer.changed = nil
	f.repoID, f.pageSize = "", 100
	fx.at = fx.at.Truncate(time.Hour)
	for n := range int64(100) {
		f.end(n+1, fx.at.Add(-time.Duration(n+1)*time.Hour))
	}
	all := []*model.Repo{fx.repo}
	for i := range repos - 1 {
		all = append(all, fx.addRepo(t, "n"+strconv.Itoa(i), fx.repo.UserID))
	}
	start := fx.at
	next := start
	for ; fx.at.Before(start.Add(aDay)); fx.at = fx.at.Add(call) {
		f.closedErr, f.err = nil, nil
		if hour := fx.at.Truncate(time.Hour); fx.at.Sub(hour) >= 40*time.Minute {
			f.closedErr = &forge_types.RateLimitError{Reset: hour.Add(time.Hour)}
			f.err = f.closedErr
		} else if !fx.at.Before(next) {
			for _, repo := range all {
				_, err := fx.Sync(t.Context(), repo.ID)
				require.NoError(t, err)
			}
			next = fx.at.Add(syncEveryMax)
		}
		ids, err := fx.store.PullHistoriesDue(fx.at.Unix(), nil, 1)
		require.NoError(t, err)
		for _, id := range ids {
			require.NoError(t, fx.SyncHistory(t.Context(), id))
		}
	}
	for _, repo := range all {
		rows, err := fx.store.PullsHistoryUnread(&model.PullHistoryQuery{RepoID: repo.ID, AskedBy: fx.at.Unix()}, fx.at.Unix(), 100)
		require.NoError(t, err)
		assert.Empty(t, rows, "%s, %d pages and %d reads of reviews", repo.Name, len(f.pages), len(f.read))
		reads, err := fx.store.PullHistorySync(repo.ID)
		require.NoError(t, err)
		assert.NotZero(t, reads.ReadAt, "known, though the next pass is under way")
	}
}

// TestHistoryKnownDuringNextPass: once all that a pass told of are read they are
// known, though the next pass began at once.
func TestHistoryKnownDuringNextPass(t *testing.T) {
	fx, f := newClosedFixture(t)
	f.end(1, fx.at)
	fx.read(t)
	began := fx.history(t, 0).BeganAt
	fx.history(t, historyPause)
	fx.at = fx.at.Add(StaleAfter)
	fx.read(t)
	sync := fx.history(t, 0)
	assert.Equal(t, []int64{fx.at.Unix(), began, began}, []int64{sync.BeganAt, sync.ListedAt, sync.ReadAt})
	assert.Equal(t, HistoryReading, HistoryTroubleOf(fx.status(t), sync, fx.at), "but not those of the gap")
}

// TestHistoriesBehind: the metric counts the repos that are told as not all known.
func TestHistoriesBehind(t *testing.T) {
	fx, _ := newClosedFixture(t)
	fx.read(t)
	now := fx.at.Unix()
	late := now - int64(HistoryLate/time.Second)
	for _, resumed := range []int64{0, now - 5} {
		sync := fx.status(t)
		sync.ResumedAt = resumed
		_, err := fx.store.PullSyncSave(fx.repo, sync)
		require.NoError(t, err)
		for _, readAt := range []int64{0, late - 1, late, late + 1, now - 6, now - 5, now} {
			require.NoError(t, fx.store.PullHistorySyncSave(fx.repo, &model.PullHistorySync{ReadAt: readAt, DueAt: now + 1}))
			n, _, err := fx.store.PullHistoriesBehind(now, late)
			require.NoError(t, err)
			assert.Equal(t, HistoryTroubleOf(sync, fx.past(t), fx.at) != "", n == 1, "read %d, resumed %d", readAt-now, resumed)
		}
	}
}

// TestHistoryStops: a server that stops gives the turn back, and does not tell the
// forge failed.
func TestHistoryStops(t *testing.T) {
	fx, f := newClosedFixture(t)
	fx.read(t)
	ctx, stop := context.WithCancelCause(t.Context())
	f.onPage = func(int) { stop(nil) }
	f.closedErr = context.Canceled
	assert.ErrorIs(t, fx.SyncHistory(ctx, fx.repo.ID), context.Canceled)
	assert.Empty(t, fx.past(t).ListError)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, fx.at.Add(historyPause).Unix(), limit.HistoryUntil)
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
	fx.at = time.Now().Add(-syncEveryMax - 2*historyPause)
	f.end(1, fx.at.Add(-aDay))
	fx.read(t)
	fx.history(t, 0)

	s := New(fx.store, fx.forgeOf, NewWriter(fx.store, fx.itsForge, nil, nil))
	runner, err := jobs.New(fx.store, jobs.Options{Poll: 5 * time.Millisecond})
	require.NoError(t, err)
	require.NoError(t, s.Register(runner, nil))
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
		{Kind: forge_types.PullEventReview, At: 13, State: model.PullReviewApproved}, // of a deleted account
		{Kind: forge_types.PullEventRequested, At: 14, Actor: user("anna")},          // of one, or a team not told
		{Kind: forge_types.PullEventDismissed, At: 15, Actor: bot, Subject: who("dora"), State: model.PullReviewApproved},
		{Kind: forge_types.PullEventDismissed, At: 16, Actor: user("anna"), Subject: forge_types.PullReviewer{PullUser: bot}, State: model.PullReviewApproved},
		{Kind: forge_types.PullEventClosed, At: 17, Actor: bot},
		{Kind: forge_types.PullEventReopened, At: 18, Actor: user("anna")},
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
		{Kind: model.PullHistoryReview, At: 13, State: model.PullReviewApproved},
		{Kind: model.PullHistoryRequested, At: 14},
		{Kind: model.PullHistoryDismissed, At: 15, Who: "dora", State: model.PullReviewApproved},
		{Kind: model.PullHistoryClosed, At: 17},
		{Kind: model.PullHistoryReopened, At: 18, Who: "anna"},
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
