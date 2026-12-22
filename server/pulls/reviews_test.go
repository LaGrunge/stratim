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
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// reviewForge is a pagedForge that tells of reviews.
type reviewForge struct {
	*pagedForge
	snapshots map[int64]*forge_types.PullSnapshot
	budget    forge_types.CallBudget
	err       error // of the calls
	// failed are the ones it fails to tell of, by number
	failed map[int64]error
	// broken has the calls panic
	broken bool
	// read are the numbers of each read of snapshots, merges the reads of what
	// merges
	read   [][]int64
	merges int
	// onRead is called before snapshots are told, onMerges once what merges is
	onRead   func()
	onMerges func()
	// hooks are the calls for the events of the webhook, hookErr what they give
	hooks   int
	hookErr error
	events  string // of HookEvents
}

func (f *reviewForge) PullSnapshots(_ context.Context, _ *model.User, _ *model.Repo, numbers []int64) (*forge_types.PullSnapshots, forge_types.CallBudget, error) {
	f.read = append(f.read, slices.Sorted(slices.Values(numbers)))
	if f.onRead != nil {
		f.onRead()
	}
	if f.broken {
		panic("a bug") //nolint:forbidigo
	}
	told := new(forge_types.PullSnapshots)
	if f.err != nil {
		return told, f.budget, f.err
	}
	for _, n := range numbers {
		switch s := f.snapshots[n]; {
		case f.failed[n] != nil:
			told.Fail(n, f.failed[n])
		case s == nil:
			told.Missing = append(told.Missing, n)
		default:
			of := *s
			of.BaseRepoID, of.State, of.Partial = f.repoID, cmp.Or(s.State, model.PullOpen), true
			told.Told = append(told.Told, &of)
		}
	}
	return told, f.budget, nil
}

func (f *reviewForge) PullMerges(context.Context, *model.User, *model.Repo) ([]forge_types.PullMergeOf, forge_types.CallBudget, error) {
	f.merges++
	var told []forge_types.PullMergeOf
	for n, s := range f.snapshots {
		told = append(told, forge_types.PullMergeOf{Number: n, HeadSHA: s.HeadSHA, PullMerge: s.PullMerge})
	}
	if f.onMerges != nil {
		f.onMerges()
	}
	return told, f.budget, f.err
}

func (f *reviewForge) HookEvents() string { return cmp.Or(f.events, "reviews") }

func (f *reviewForge) EnsureHookEvents(_ context.Context, _ *model.User, _ *model.Repo, link string) ([]string, error) {
	f.hooks++
	if link != "https://ci.example" {
		return nil, errors.New("another server's")
	}
	return nil, f.hookErr
}

func newReviewFixture(t *testing.T) (*fixture, *reviewForge) {
	t.Helper()
	fx, paged := newPagedFixture(t)
	f := &reviewForge{pagedForge: paged, snapshots: make(map[int64]*forge_types.PullSnapshot)}
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return f, nil }
	fx.queue(t)
	return fx, f
}

// told has the forge list the pull request and tell the review of it.
func (f *reviewForge) told(number, updated int64) *forge_types.PullSnapshot {
	p := pr(number, updated, "one")
	p.Author, p.CreatedAt, p.HeadSHA, p.TargetBranch = "anna", 10, "h", "main"
	f.set(append(slices.DeleteFunc(slices.Clone(f.open), func(o *model.PullRequest) bool { return o.Index == p.Index }), p)...)
	s := &forge_types.PullSnapshot{
		PullRequest: forge_types.PullRequest{PullRequest: *p},
		Mergeable:   model.PullMergeableYes, MergeState: model.PullMergeStateReady,
	}
	f.snapshots[number] = s
	return s
}

// after reads the reviews after d, if due.
func (fx *fixture) after(t *testing.T, d time.Duration) *model.PullReviewSync {
	t.Helper()
	fx.at = fx.at.Add(d)
	require.NoError(t, fx.SyncReviews(t.Context(), fx.repo.ID))
	sync, err := fx.store.PullReviewSync(fx.repo.ID)
	require.NoError(t, err)
	return sync
}

func user(login string) forge_types.PullUser { return forge_types.PullUser{Login: login} }

// TestReviewRead: a listed pull request has its review read, and not again
// before something changed or a day passed.
func TestReviewRead(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	s.Requested = []forge_types.PullReviewer{{PullUser: user("carl")}, {PullUser: user("o/team"), Team: true}}
	s.Events = []forge_types.PullEvent{
		{Kind: forge_types.PullEventRequested, At: 500, Actor: user("anna"), Subject: forge_types.PullReviewer{PullUser: user("carl")}},
		{Kind: forge_types.PullEventReview, At: 600, Actor: forge_types.PullUser{Login: "bert", Avatar: "pic"}, State: model.PullReviewChangesRequested, Body: "no"},
	}
	s.Threads = []forge_types.PullThread{
		{ID: "t1", Path: "a.go", Line: 3, Total: 1, Comments: []forge_types.PullComment{{Author: user("bert"), At: 600}}},
		{ID: "t2", Path: "b.go", Total: 1, Resolved: true, ResolvedBy: "anna", Comments: []forge_types.PullComment{{Author: user("bert"), At: 600}}},
	}
	fx.read(t)
	assert.Zero(t, fx.pull(t, 1).ReviewOf)
	fx.after(t, 0)
	row := fx.pull(t, 1)
	assert.Equal(t, [][]int64{{1}}, f.read)
	require.Len(t, row.Reviewers, 3)
	byLogin := make(map[string]model.PullReviewer)
	for _, r := range row.Reviewers {
		byLogin[r.Login] = r
	}
	assert.Equal(t, model.PullReviewer{Login: "bert", Avatar: "pic", State: model.PullReviewChangesRequested, StateAt: 600, ReviewedAt: 600, UnansweredSince: 600}, byLogin["bert"])
	assert.True(t, byLogin["carl"].Requested)
	assert.EqualValues(t, 500, byLogin["carl"].RequestedAt)
	assert.True(t, byLogin["o/team"].Team)
	assert.Equal(t, []int{2, 1}, []int{row.Threads, row.OpenThreads})
	assert.Equal(t, model.PullMergeableYes, row.Mergeable)
	assert.Equal(t, "one", row.Title, "what a snapshot does not tell stays")
	threads, err := fx.store.PullThreads(fx.repo.ID, 1)
	require.NoError(t, err)
	require.Len(t, threads, 2)
	assert.True(t, threads[0].Open)
	assert.Zero(t, threads[1].ResolvedAt, "resolved before it was first read")

	fx.read(t)
	fx.after(t, 0)
	fx.after(t, 5*time.Minute)
	assert.Len(t, f.read, 1, "nothing changed")
	fx.after(t, reviewEvery)
	assert.Len(t, f.read, 2, "to make sure")

	// resolved, which changes nothing the list tells
	s.Threads[0].Resolved, s.Threads[0].ResolvedBy = true, "anna"
	fx.at = fx.at.Add(time.Minute)
	fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
	fx.after(t, reviewSettle)
	row = fx.pull(t, 1)
	assert.Len(t, f.read, 3)
	assert.Zero(t, row.OpenThreads)
	assert.Equal(t, fx.at.Unix(), row.LastAuthorAt, "the author's move")
	threads, err = fx.store.PullThreads(fx.repo.ID, 1)
	require.NoError(t, err)
	assert.Equal(t, fx.at.Unix(), threads[0].ResolvedAt)
	facts := FactsOf(row, true)
	assert.Equal(t, ReviewsRead, facts.Reviews)
	assert.Len(t, facts.Reviewers, 2, "a team is nobody's own turn")
}

// TestReviewOfUnknown: a webhook of a review of one not kept has it read.
func TestReviewOfUnknown(t *testing.T) {
	fx, _ := newReviewFixture(t)
	fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 7})
	asks, err := fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	assert.Len(t, asks, 1)
}

// TestReviewBehind: a review read as it was before the row does not undo it,
// and is read again.
func TestReviewBehind(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	fx.read(t)
	fx.after(t, 0)
	fx.hooked(&forge_types.PullRequest{
		Index: "1", Title: "two", Author: "anna", HeadSHA: "h2", TargetBranch: "main", UpdatedAt: 2000,
		State: model.PullOpen, BaseRepoID: "r1",
	})
	sync := fx.after(t, reviewSettle)
	row := fx.pull(t, 1)
	assert.Equal(t, "h2", row.HeadSHA)
	assert.EqualValues(t, 2000, row.ForgeUpdatedAt)
	assert.EqualValues(t, 1000, row.ReviewOf)
	assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
	assert.LessOrEqual(t, sync.DueAt, fx.at.Add(askRetry).Unix())
	f.told(1, 2000).HeadSHA = "h2"
	fx.after(t, askRetry)
	assert.EqualValues(t, 2000, fx.pull(t, 1).ReviewOf)
}

// TestMergeAskedAgain: while the forge computes whether one merges it is asked
// again soon, then ever less often; a push has it asked anew, and what is told
// right after it does not count.
func TestMergeAskedAgain(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	yes := s.PullMerge
	s.PullMerge = forge_types.PullMerge{Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown}
	fx.read(t)
	start := fx.at
	sync := fx.after(t, 0)
	var asked []time.Duration
	for fx.at.Sub(start) < 12*time.Minute {
		before := f.merges
		sync = fx.after(t, time.Unix(sync.DueAt, 0).Sub(fx.at))
		if f.merges > before {
			asked = append(asked, fx.at.Sub(start))
		}
	}
	assert.Equal(t, []time.Duration{10 * time.Second, time.Minute, 6 * time.Minute, 11 * time.Minute}, asked[:4])
	assert.Len(t, f.read, 1)

	s.PullMerge = forge_types.PullMerge{Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts}
	fx.after(t, mergesEvery)
	conflict := fx.at.Unix()
	assert.Equal(t, conflict, fx.pull(t, 1).ConflictSince)

	fx.at = fx.at.Add(time.Minute)
	fx.BasePushed(fx.repo, "main")
	row := fx.pull(t, 1)
	assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
	assert.Equal(t, conflict, row.ConflictSince, "conflicts until it is known not to")
	merges := f.merges
	fx.after(t, mergeSettle/2)
	assert.Equal(t, merges, f.merges)
	fx.after(t, mergeSettle/2)
	assert.Equal(t, merges+1, f.merges)
	row = fx.pull(t, 1)
	assert.Equal(t, []any{model.PullMergeableNo, conflict}, []any{row.Mergeable, row.ConflictSince})

	s.PullMerge = yes
	fx.after(t, mergesEvery)
	assert.Zero(t, fx.pull(t, 1).ConflictSince)
}

// TestMergeableRightAfterPush: what the forge tells right after a push may be of
// before it.
func TestMergeableRightAfterPush(t *testing.T) {
	at := time.Unix(1000, 0)
	row := &model.Pull{Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown, MergeResetAt: 1000}
	no := &forge_types.PullMerge{Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts}
	assert.False(t, mergeable(row, no, at.Add(9*time.Second), at.Add(20*time.Second)))
	assert.True(t, mergeable(row, no, at.Add(10*time.Second), at.Add(20*time.Second)))
	assert.EqualValues(t, 1020, row.ConflictSince)
	assert.Zero(t, row.MergeResetAt)

	gone := *no
	gone.BaseGone = true
	assert.True(t, mergeable(row, &gone, at.Add(time.Minute), at.Add(time.Minute)))
	assert.EqualValues(t, 1060, row.BaseGoneSince)
	assert.False(t, mergeable(row, &gone, at.Add(time.Hour), at.Add(time.Hour)))
}

// TestMergeOfBeforeBasePush: what the forge was asked before a push to the base
// and told long after it does not tell whether one merges; asked since, it does.
func TestMergeOfBeforeBasePush(t *testing.T) {
	merge := func(row *model.Pull) []any { return []any{row.Mergeable, row.MergeState} }
	unknown := []any{model.PullMergeableUnknown, model.PullMergeStateUnknown}
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	fx.read(t)
	push := func() {
		fx.at = fx.at.Add(time.Second)
		fx.BasePushed(fx.repo, "main")
		fx.at = fx.at.Add(2 * mergeSettle)
	}
	var seen []any
	f.onRead = push
	f.onMerges = func() { seen = merge(fx.pull(t, 1)) }
	fx.after(t, 0)
	assert.Equal(t, unknown, seen, "after the snapshot")
	assert.Equal(t, []any{model.PullMergeableYes, model.PullMergeStateReady}, merge(fx.pull(t, 1)), "asked since")

	s.PullMerge = forge_types.PullMerge{Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts}
	f.onRead, f.onMerges = nil, push
	fx.after(t, mergesEvery)
	assert.Equal(t, unknown, merge(fx.pull(t, 1)), "after the read of all that merge")
	f.onMerges = nil
	fx.after(t, askRetry)
	assert.Equal(t, []any{model.PullMergeableNo, model.PullMergeStateConflicts}, merge(fx.pull(t, 1)))
}

// TestReviewLimits: reads that only make sure stop well before the limit of the
// calls, all of them right before it, and go on once it is reset.
func TestReviewLimits(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	fx.read(t)
	reset := fx.at.Add(26 * time.Hour)
	f.budget = forge_types.CallBudget{Limit: 5000, Left: 1000, Reset: reset}
	fx.after(t, 0)
	merges := f.merges
	fx.after(t, reviewEvery)
	assert.Len(t, f.read, 1, "only to make sure")
	assert.Equal(t, merges, f.merges)

	f.budget.Left = 50
	f.told(1, fx.at.Unix())
	fx.read(t)
	fx.after(t, 0)
	assert.Len(t, f.read, 2, "it changed")
	f.told(1, fx.at.Unix()+1)
	fx.read(t)
	sync := fx.after(t, 0)
	assert.Len(t, f.read, 2, "none left")
	assert.Equal(t, reset.Unix()+1, sync.DueAt)
	f.budget.Left = 5000
	f.budget.Reset = reset.Add(time.Hour)
	fx.after(t, reset.Add(time.Second).Sub(fx.at))
	assert.Len(t, f.read, 3)
}

// TestReviewFailures: a forge that fails to tell reviews, or limits the calls
// for them, is asked again later, and is asked for the list all the same.
func TestReviewFailures(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	f.err = errDown
	fx.read(t)
	sync := fx.after(t, 0)
	assert.Contains(t, sync.Error, errDown.Error())
	assert.Equal(t, fx.at.Add(syncEvery).Unix(), sync.DueAt)
	fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
	fx.after(t, syncEvery/2)
	assert.Len(t, f.read, 1, "a webhook does not have it asked more often")

	f.err = &forge_types.RateLimitError{Reset: fx.at.Add(20 * time.Minute)}
	sync = fx.after(t, syncEvery)
	assert.Len(t, f.read, 2)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, sync.DueAt, limit.ReviewUntil)
	assert.Zero(t, limit.Until, "of these calls only")
	f.err = nil
	fx.read(t)
	assert.Empty(t, fx.status(t).Error)
	sync = fx.after(t, time.Unix(sync.DueAt, 0).Sub(fx.at))
	assert.Empty(t, sync.Error)
	assert.NotZero(t, fx.pull(t, 1).ReviewOf)
}

// TestReviewGone: one the forge does not have is asked for by the list, and its
// review, not known, again a little later.
func TestReviewGone(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	s.Requested = []forge_types.PullReviewer{{PullUser: user("carl")}}
	delete(f.snapshots, 1)
	fx.read(t)
	fx.after(t, 0)
	asks, err := fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	require.Len(t, asks, 1)
	row := fx.pull(t, 1)
	assert.Zero(t, row.ReviewOf, "nothing was told of its review")
	assert.Equal(t, ReviewsUnread, FactsOf(row, true).Reviews)
	fx.after(t, askRetry/2)
	assert.Len(t, f.read, 1)

	f.snapshots[1] = s
	fx.after(t, askRetry/2)
	assert.Len(t, f.read, 2)
	row = fx.pull(t, 1)
	assert.NotZero(t, row.ReviewOf)
	assert.Len(t, row.Reviewers, 1)
	assert.Zero(t, row.ReviewFailedAt)
}

// TestReviewOfOneFails: one pull request the forge fails to tell of holds back
// neither the reviews of the others nor whether they merge, and is itself asked
// for less and less often.
func TestReviewOfOneFails(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	f.told(2, 1000)
	f.failed = map[int64]error{2: errDown}
	fx.read(t)
	start := fx.at
	sync := fx.after(t, 0)
	assert.Zero(t, sync.ErrorAt, "the forge tells")
	for fx.at.Sub(start) < 3*time.Hour {
		sync = fx.after(t, time.Unix(sync.DueAt, 0).Sub(fx.at))
	}
	bad := 0
	for _, numbers := range f.read {
		if slices.Contains(numbers, 2) {
			bad++
		}
	}
	assert.Less(t, bad, 15)
	assert.Greater(t, bad, 7)

	s.PullMerge = forge_types.PullMerge{Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts}
	fx.after(t, mergesEvery)
	assert.NotZero(t, fx.pull(t, 1).ConflictSince)
	s.Threads = []forge_types.PullThread{{ID: "t1", Total: 1, Comments: []forge_types.PullComment{{Author: user("bert"), At: 600}}}}
	fx.at = fx.at.Add(time.Second)
	fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
	fx.after(t, reviewSettle)
	assert.Equal(t, 1, fx.pull(t, 1).OpenThreads, "as soon as with no other")
	assert.Zero(t, fx.pull(t, 2).ReviewOf)
}

// TestReviewBeforeTheEnd: a pull request that ends right after its last review
// has that read, once, also when only the list tells that it ended.
func TestReviewBeforeTheEnd(t *testing.T) {
	for _, by := range []string{"a webhook", "the list", "the review itself"} {
		t.Run("told by "+by, func(t *testing.T) {
			fx, f := newReviewFixture(t)
			s := f.told(1, 1000)
			s.Requested = []forge_types.PullReviewer{{PullUser: user("carl")}}
			fx.read(t)
			fx.after(t, 0)
			assert.True(t, fx.pull(t, 1).Reviewers[0].Requested)

			fx.at = fx.at.Add(time.Minute)
			s.Requested = nil
			s.Events = []forge_types.PullEvent{{Kind: forge_types.PullEventReview, At: 1050, Actor: user("carl"), State: model.PullReviewApproved}}
			s.State, s.UpdatedAt, s.MergedAt, s.ClosedAt = model.PullMerged, 1051, 1051, 1051
			merged := s.PullRequest
			merged.BaseRepoID = f.repoID
			switch by {
			case "a webhook":
				fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
				fx.hooked(&merged)
			case "the list":
				f.set()
				f.ended[1] = &merged
				fx.read(t)
			default:
				fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
			}
			fx.after(t, reviewSettle)
			row := fx.pull(t, 1)
			assert.Equal(t, model.PullMerged, row.State)
			require.Len(t, row.Reviewers, 1)
			assert.Equal(t, []any{false, model.PullReviewApproved}, []any{row.Reviewers[0].Requested, row.Reviewers[0].State})
			assert.Len(t, f.read, 2)
			fx.after(t, askRetry)
			fx.after(t, reviewEvery)
			assert.Len(t, f.read, 2, "once")
		})
	}
}

// TestReviewDoesNotReopen: a review asked for before a webhook told of the end,
// in the same second, does not open the pull request again.
func TestReviewDoesNotReopen(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	fx.read(t)
	f.onRead = func() {
		closed := s.PullRequest
		closed.State, closed.ClosedAt, closed.BaseRepoID = model.PullClosed, 1000, f.repoID
		fx.hooked(&closed)
	}
	fx.after(t, 0)
	assert.Equal(t, model.PullClosed, fx.pull(t, 1).State)
}

// TestReviewsMissed: after webhooks of reviews that did not come all that was
// read before them is read again, once.
func TestReviewsMissed(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	fx.read(t)
	fx.after(t, 0)
	fx.at = fx.at.Add(time.Hour)
	fx.ReviewsMissed(fx.repo, fx.at.Add(-time.Minute))
	fx.after(t, 0)
	assert.Len(t, f.read, 2)
	fx.at = fx.at.Add(time.Minute)
	fx.ReviewsMissed(fx.repo, fx.at.Add(-2*time.Minute))
	fx.after(t, 0)
	assert.Len(t, f.read, 2)
}

// TestReviewPanics: a panic is a failure of the forge: they are due later.
func TestReviewPanics(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	f.broken = true
	fx.read(t)
	sync := fx.after(t, 0)
	assert.Contains(t, sync.Error, "a bug")
	assert.Greater(t, sync.DueAt, fx.at.Unix())
}

// TestSweepReviews: reads that wait to be tried again leave the others their
// place.
func TestSweepReviews(t *testing.T) {
	fx, _ := newReviewFixture(t)
	for id := range int64(queued) {
		_, err := fx.queue(t).Enqueue(ReviewJobKind, fmt.Sprint(1000+id), payload{RepoID: 1000 + id}, time.Hour)
		require.NoError(t, err)
	}
	require.NoError(t, fx.store.PullReviewAsk(fx.repo.ID, fx.at.Unix()))
	fx.sweepReviews()
	stored, err := fx.store.JobsOfKind(ReviewJobKind)
	require.NoError(t, err)
	assert.Len(t, stored, queued+1)
}

// TestReviewsAreStale: what changed and was not read for long is told as stale,
// and all when the forge fails for as long.
func TestReviewsAreStale(t *testing.T) {
	now := time.Unix(100_000, 0)
	old := now.Add(-StaleAfter).Unix()
	read := &model.PullReviewSync{Asks: 1, MergesAt: now.Unix()}
	fine := model.Pull{State: model.PullOpen, ForgeUpdatedAt: 5, ReviewOf: 5, ReviewReadAt: old, SyncedAt: old}
	unread := fine
	unread.ForgeUpdatedAt = 6
	asked := fine
	asked.ReviewAskedAt = old
	lately := unread
	lately.SyncedAt = old + 1
	assert.False(t, ReviewsAreStale(read, &fine, now))
	assert.True(t, ReviewsAreStale(read, &unread, now))
	assert.True(t, ReviewsAreStale(read, &asked, now))
	assert.False(t, ReviewsAreStale(read, &lately, now))
	assert.False(t, ReviewsAreStale(&model.PullReviewSync{}, &unread, now), "of a forge that does not tell them")
	assert.True(t, ReviewsAreStale(&model.PullReviewSync{Asks: 1, ErrorAt: old}, &fine, now))
}

// TestMergesAreStale: whether they merge is told as stale once it is of long ago,
// whatever keeps the forge from being asked or from telling; not of the first
// pull request of a repo that had none for long.
func TestMergesAreStale(t *testing.T) {
	stale := func(t *testing.T, fx *fixture) bool {
		t.Helper()
		sync, err := fx.store.PullReviewSync(fx.repo.ID)
		require.NoError(t, err)
		return ReviewsAreStale(sync, fx.pull(t, 1), fx.at)
	}
	for name, stop := range map[string]func(*testing.T, *fixture, *reviewForge){
		"little left of the limit": func(_ *testing.T, fx *fixture, f *reviewForge) {
			f.budget = forge_types.CallBudget{Limit: 100, Left: sureLeaves, Reset: fx.at.Add(3 * time.Hour)}
		},
		"the limit used up by another repo": func(t *testing.T, fx *fixture, _ *reviewForge) {
			require.NoError(t, fx.store.PullReviewLimitSave(&model.PullLimit{UserID: fx.repo.UserID, ReviewUntil: fx.at.Add(3 * time.Hour).Unix()}))
		},
		"the calls fail": func(_ *testing.T, _ *fixture, f *reviewForge) { f.err = errDown },
		"computed for long": func(_ *testing.T, _ *fixture, f *reviewForge) {
			f.snapshots[1].PullMerge = forge_types.PullMerge{Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown}
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx, f := newReviewFixture(t)
			f.told(1, 1000)
			fx.read(t)
			fx.after(t, 0)
			require.Equal(t, model.PullMergeableYes, fx.pull(t, 1).Mergeable)
			stop(t, fx, f)
			fx.after(t, mergesEvery) // the last told, or the first not
			assert.False(t, stale(t, fx))
			for range 4 {
				fx.after(t, mergesEvery)
			}
			assert.True(t, stale(t, fx))
		})
	}
	t.Run("asked as it is to be", func(t *testing.T) {
		fx, f := newReviewFixture(t)
		f.told(1, 1000)
		fx.read(t)
		for range 12 {
			fx.after(t, mergesEvery)
			assert.False(t, stale(t, fx))
		}
	})
	t.Run("the first after long", func(t *testing.T) {
		fx, f := newReviewFixture(t)
		s := f.told(1, 1000)
		fx.read(t)
		fx.after(t, 0)
		closed := s.PullRequest
		closed.State, closed.UpdatedAt, closed.BaseRepoID = model.PullClosed, 1001, "r1"
		fx.hooked(&closed)
		fx.after(t, reviewSettle)
		fx.at = fx.at.Add(100 * time.Hour)
		again := closed
		again.State, again.UpdatedAt = model.PullOpen, 1002
		fx.hooked(&again)
		assert.False(t, stale(t, fx), "opened just now")
		fx.at = fx.at.Add(StaleAfter)
		assert.True(t, stale(t, fx), "and never asked for")
	})
}

// TestRereadBehind: one read to make sure that the forge tells of as it was
// before is asked for again every askRetry, not at each read.
func TestRereadBehind(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 2000)
	fx.read(t)
	fx.after(t, 0)
	f.told(1, 1000) // of a replica that is late
	fx.at = fx.at.Add(time.Second)
	fx.ReviewsMissed(fx.repo, fx.at)
	fx.at = fx.at.Add(time.Second)
	before := len(f.read)
	for range 60 {
		fx.after(t, 5*time.Second)
	}
	assert.InDelta(t, 10, len(f.read)-before, 2)
}

// TestPushedWhileAsked: a push told of while the forge is asked, in the second of
// the update it tells of, is not undone by what it tells of before it: it is
// asked again.
func TestPushedWhileAsked(t *testing.T) {
	push := func(fx *fixture) {
		fx.at = fx.at.Add(2 * time.Second)
		fx.hooked(&forge_types.PullRequest{
			Index: "1", Title: "one", Author: "anna", HeadSHA: "h2", TargetBranch: "main", UpdatedAt: 1000,
			State: model.PullOpen, BaseRepoID: "r1",
		})
		require.NoError(t, fx.store.PullAsksDone(must(fx.store.PullAsks(fx.repo.ID)))) // of the webhook itself
	}
	t.Run("for its review", func(t *testing.T) {
		fx, f := newReviewFixture(t)
		f.told(1, 1000)
		fx.read(t)
		f.onRead = func() { push(fx) }
		fx.after(t, 0)
		assert.Equal(t, "h2", fx.pull(t, 1).HeadSHA)
		assert.Len(t, must(fx.store.PullAsks(fx.repo.ID)), 1)
	})
	t.Run("for the list", func(t *testing.T) {
		fx, f := newReviewFixture(t)
		s := f.told(1, 1000)
		fx.read(t)
		now := s.PullRequest
		now.HeadSHA, now.State = "h2", model.PullOpen
		f.ended[1] = &now
		f.onList = func(int) { push(fx) }
		fx.read(t)
		assert.Equal(t, "h2", fx.pull(t, 1).HeadSHA)
		assert.Equal(t, []int64{1}, f.asked, "by itself")
	})
	t.Run("for the list of a forge that tells of none by itself", func(t *testing.T) {
		fx := newFixture(t, nil)
		fx.queue(t)
		p := pr(1, 1000, "one")
		p.HeadSHA, p.TargetBranch = "h", "main"
		fx.forge.set(p)
		fx.read(t)
		fx.forge.onList = func(int) { push(fx) }
		fx.read(t)
		assert.Equal(t, "h2", fx.pull(t, 1).HeadSHA)
		assert.Len(t, must(fx.store.PullAsks(fx.repo.ID)), 1)
	})
	t.Run("by itself", func(t *testing.T) {
		fx, f := newReviewFixture(t)
		s := f.told(1, 1000)
		fx.read(t)
		before := s.PullRequest
		before.State, before.Title = model.PullOpen, "renamed"
		f.ended[1] = &before
		f.set() // the list leaves it out
		f.onOne = func() { push(fx) }
		fx.read(t)
		assert.Equal(t, "h2", fx.pull(t, 1).HeadSHA)
		assert.Len(t, must(fx.store.PullAsks(fx.repo.ID)), 1)
	})
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err) //nolint:forbidigo
	}
	return v
}

// TestManyReviews: more than one read asks for are read in turns.
func TestManyReviews(t *testing.T) {
	fx, f := newReviewFixture(t)
	for n := range int64(reviewsAtOnce + 5) {
		f.told(n+1, 1000)
	}
	fx.read(t)
	sync := fx.after(t, 0)
	assert.LessOrEqual(t, sync.DueAt, fx.at.Unix())
	fx.after(t, 0)
	require.Len(t, f.read, 2)
	assert.Len(t, f.read[0], reviewsAtOnce)
	assert.Len(t, f.read[1], 5)
}

// TestHookEvents: the webhook of a repo is made to tell of reviews once; where
// it cannot be, a day later again, and threads are read more often.
func TestHookEvents(t *testing.T) {
	fx, f := newReviewFixture(t)
	fx.UpdateHooks("https://ci.example")
	f.hookErr = fmt.Errorf("no admin: %w", forge_types.ErrHookForbidden)
	s := f.told(1, 1000)
	s.Threads = []forge_types.PullThread{{ID: "t1", Total: 1, Comments: []forge_types.PullComment{{Author: user("bert"), At: 600}}}}
	fx.read(t)
	sync := fx.after(t, 0)
	assert.Empty(t, sync.Error)
	assert.NotZero(t, fx.pull(t, 1).ReviewOf, "read all the same")
	fx.after(t, threadsEvery)
	assert.Len(t, f.read, 2)
	assert.Equal(t, 1, f.hooks)

	f.hookErr = nil
	fx.after(t, hookEvery)
	assert.Equal(t, 2, f.hooks)
	reads := len(f.read)
	fx.after(t, threadsEvery)
	assert.Len(t, f.read, reads)
	assert.Equal(t, 2, f.hooks)

	f.events = "reviews,more"
	fx.after(t, mergesEvery)
	assert.Equal(t, 3, f.hooks, "the server takes other events now")
	f.hookErr = fmt.Errorf("gone: %w", forge_types.ErrHookNotFound)
	sync = fx.after(t, hookEvery)
	assert.Equal(t, 4, f.hooks, "looked at once a day")
	assert.Empty(t, sync.HookEvents)
}

// TestHookEventsFail: a failure that passes has the webhook looked at again
// within minutes; one of the limit of the token is kept for all of its calls.
func TestHookEventsFail(t *testing.T) {
	fx, f := newReviewFixture(t)
	fx.UpdateHooks("https://ci.example")
	f.hookErr = errDown
	f.told(1, 1000)
	fx.read(t)
	fx.after(t, 0)
	fx.after(t, mergeSettle)
	assert.Equal(t, 1, f.hooks)
	f.hookErr = &forge_types.RateLimitError{Reset: fx.at.Add(40 * time.Minute)}
	fx.after(t, hookRetry)
	assert.Equal(t, 2, f.hooks)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, fx.at.Add(35*time.Minute).Unix(), limit.Until)
	fx.after(t, 2*hookRetry)
	assert.Equal(t, 2, f.hooks, "not before the limit is reset")
	f.hookErr = nil
	sync := fx.after(t, 40*time.Minute)
	assert.Equal(t, 3, f.hooks)
	assert.Equal(t, "reviews", sync.HookEvents)
}

// TestAutomationLearned: a login found to report for CI in one pull request
// counts as such in those read before too.
func TestAutomationLearned(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000).Events = []forge_types.PullEvent{{Kind: forge_types.PullEventComment, At: 600, Actor: user("carl"), Body: "plain", Maintainer: true}}
	fx.read(t)
	fx.after(t, 0)
	require.Len(t, fx.pull(t, 1).Reviewers, 1)
	f.told(2, 1000).Events = []forge_types.PullEvent{{Kind: forge_types.PullEventComment, At: 600, Actor: user("carl"), Body: "<!-- ci-report -->\nCI"}}
	fx.read(t)
	sync := fx.after(t, 0)
	assert.Equal(t, []string{"carl"}, sync.Automation)
	fx.after(t, time.Second)
	assert.Empty(t, fx.pull(t, 1).Reviewers)
}

// TestAutomationLearnedAtOnce: also in those of the same read, whatever their
// order.
func TestAutomationLearnedAtOnce(t *testing.T) {
	fx, f := newReviewFixture(t)
	const plain = 10
	for n := range int64(plain) {
		f.told(n+1, 1000).Events = []forge_types.PullEvent{{Kind: forge_types.PullEventComment, At: 600, Actor: user("carl"), Body: "plain", Maintainer: true}}
	}
	f.told(plain+1, 1000).Events = []forge_types.PullEvent{{Kind: forge_types.PullEventComment, At: 600, Actor: user("carl"), Body: "<!-- ci-report -->\nCI"}}
	fx.read(t)
	fx.after(t, 0)
	require.Len(t, f.read, 1)
	for n := range int64(plain) {
		assert.Empty(t, fx.pull(t, n+1).Reviewers)
	}
}

// TestBehindThroughBasePush: one that is behind its base stays so through a push
// to it until it is known not to be.
func TestBehindThroughBasePush(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	ready := s.PullMerge
	s.MergeState = model.PullMergeStateBehind
	fx.read(t)
	fx.after(t, 0)
	since := fx.pull(t, 1).BehindSince
	require.NotZero(t, since)
	fx.at = fx.at.Add(time.Minute)
	fx.BasePushed(fx.repo, "main")
	row := fx.pull(t, 1)
	assert.Equal(t, []any{model.PullMergeStateUnknown, since}, []any{row.MergeState, row.BehindSince})
	fx.after(t, mergeSettle)
	assert.Equal(t, since, fx.pull(t, 1).BehindSince)
	s.PullMerge = ready
	fx.after(t, mergesEvery)
	assert.Zero(t, fx.pull(t, 1).BehindSince)
}

// TestReviewsOfOtherForges: a forge that does not tell of reviews is asked
// nothing more, and a webhook of one is read as before.
func TestReviewsOfOtherForges(t *testing.T) {
	fx, paged := newPagedFixture(t)
	fx.queue(t)
	paged.set(pr(1, 1000, "one"))
	fx.read(t)
	sync := fx.after(t, time.Hour)
	assert.Zero(t, sync.DueAt)
	assert.Equal(t, ReviewsUnsupported, FactsOf(fx.pull(t, 1), false).Reviews)
}
