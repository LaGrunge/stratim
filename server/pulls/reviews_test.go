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
	"context"
	"errors"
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
	err       error // of the snapshots
	// read are the numbers of each read of snapshots, merges the reads of what
	// merges
	read   [][]int64
	merges int
	// onRead is called before snapshots are told
	onRead func()
	// hooks are the calls for the events of the webhook, hookErr what they give
	hooks   int
	hookErr error
}

func (f *reviewForge) PullSnapshots(_ context.Context, _ *model.User, _ *model.Repo, numbers []int64) ([]*forge_types.PullSnapshot, forge_types.CallBudget, error) {
	f.read = append(f.read, slices.Sorted(slices.Values(numbers)))
	if f.onRead != nil {
		f.onRead()
	}
	if f.err != nil {
		return nil, f.budget, f.err
	}
	var told []*forge_types.PullSnapshot
	for _, n := range numbers {
		if s := f.snapshots[n]; s != nil {
			of := *s
			of.BaseRepoID, of.State, of.Partial = f.repoID, model.PullOpen, true
			told = append(told, &of)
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
	return told, f.budget, f.err
}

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

// TestReviewGone: one the forge does not have is asked for by the list.
func TestReviewGone(t *testing.T) {
	fx, f := newReviewFixture(t)
	f.told(1, 1000)
	delete(f.snapshots, 1)
	fx.read(t)
	fx.after(t, 0)
	asks, err := fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	require.Len(t, asks, 1)
	fx.after(t, time.Minute)
	assert.Len(t, f.read, 1)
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
	f.hookErr = errors.New("no admin")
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
	fx.after(t, hookRetry)
	assert.Equal(t, 2, f.hooks)
	reads := len(f.read)
	fx.after(t, threadsEvery)
	assert.Len(t, f.read, reads)
	fx.after(t, 2*hookRetry)
	assert.Equal(t, 2, f.hooks)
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
