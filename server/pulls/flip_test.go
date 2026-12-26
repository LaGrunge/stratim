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

package pulls

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// measured tells whether the coverage is measured. With the race detector
// that takes twenty times as long: the tests that try many cases then try a
// sample of them.
func measured() bool { return testing.CoverMode() != "" }

// sampled is how many of n random cases to try.
func sampled(n int) int {
	if measured() {
		return n / 25
	}
	return n
}

func pick[T any](r *rand.Rand, of ...T) T {
	return of[r.IntN(len(of))]
}

// anyFacts are facts of any kind, those the store never has too: unknown
// times, times to come, reviewers without a login, the author among them.
func anyFacts(r *rand.Rand) Facts {
	flip := func() bool { return r.IntN(2) == 0 }
	at := func() int64 {
		switch r.IntN(6) {
		case 0:
			return 0
		case 1: // on the edge of a threshold
			return now - pick[int64](r, 0, 2, 14)*day + r.Int64N(5) - 2
		default:
			return now - r.Int64N(20*day) + day
		}
	}
	f := Facts{
		Author: pick(r, "author", "author", "author", ""), AuthorBot: r.IntN(5) == 0, Draft: r.IntN(4) == 0, DNM: r.IntN(4) == 0,
		CI:    pick(r, CIGreen, CIGreen, CIGreen, CIRed, CIRunning, CIBlocked, CINone, "", "other"),
		Stale: r.IntN(5) == 0, HeadFinished: at(), HeadCreated: at(), FailingAt: at() * int64(r.IntN(2)), MainRed: flip(), MainOwner: pick(r, "merger", ""), MainOwnerAt: at() * int64(r.IntN(2)),
		Opened: at(), Reopened: at() * int64(r.IntN(2)), TeamAsked: flip(), NoRun: r.IntN(4) == 0,
		BaseGone: r.IntN(5) == 0, Mergeable: pick(r, model.PullMergeableYes, model.PullMergeableYes, model.PullMergeableYes, model.PullMergeableNo, model.PullMergeableUnknown, ""),
		MergeState: pick(r, "", model.PullMergeStateReady, model.PullMergeStateReady, model.PullMergeStateBehind, model.PullMergeStateBlocked, model.PullMergeStateConflicts), Reviews: pick(r, ReviewsRead, ReviewsRead, ReviewsRead, ReviewsRead, ReviewsUnread, ReviewsUnsupported), Updated: at(),
	}
	f.LastPush, f.LastAuthor, f.ReadySince, f.BaseGoneSince, f.ConflictSince = at(), at(), at(), at(), at()
	f.OpenThreads, f.WithdrawnAt, f.BehindSince = r.IntN(2), at(), at()
	f.Was, f.WasSince = pick(r, model.PullGroupInProgress, model.PullGroupReviewsUnread, model.PullGroupDNM, ""), at()
	for _, login := range []string{"r1", "R2", "Author", ""} {
		if flip() {
			continue
		}
		f.Reviewers = append(f.Reviewers, Reviewer{
			Login: login, Requested: flip(), RequestedAt: at(),
			State:      pick(r, "", "", model.PullReviewApproved, model.PullReviewChangesRequested, model.PullReviewCommented, model.PullReviewDismissed),
			ReviewedAt: at(), StateAt: at(), AnsweredAt: at(), WithdrawnAt: at() * int64(r.IntN(2)), UnansweredSince: at() * int64(r.IntN(4)/3),
		})
	}
	return f
}

// timesAround are the times at which the verdict could change if any rule
// looked at any fact, and some between.
func timesAround(r *rand.Rand, f *Facts) []int64 {
	facts := []int64{
		now, f.HeadFinished, f.FailingAt, f.LastPush, f.LastAuthor, f.ReadySince, f.BaseGoneSince, f.ConflictSince, f.WithdrawnAt, f.Updated, f.Opened, f.Reopened, f.MainOwnerAt,
	}
	for _, reviewer := range f.Reviewers {
		facts = append(facts, reviewer.RequestedAt, reviewer.ReviewedAt, reviewer.StateAt, reviewer.AnsweredAt, reviewer.UnansweredSince)
	}
	var times []int64
	for _, fact := range facts {
		for _, after := range []int64{0, 10 * 60, 2 * day, 14 * day} {
			for off := range int64(4) {
				times = append(times, fact+after+off-1)
			}
		}
	}
	for range 20 {
		times = append(times, now+r.Int64N(40*day))
	}
	times = append(times, now+1000*day)
	if measured() {
		r.Shuffle(len(times), func(i, j int) { times[i], times[j] = times[j], times[i] })
		times = times[:len(times)/8]
	}
	return times
}

// TestFlipAt proves that a verdict holds until its FlipAt, and not at it.
func TestFlipAt(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	flips := make(map[[2]model.PullGroup]int)
	for range sampled(50_000) {
		f := anyFacts(r)
		v := classifyAt(f, now)
		if v.FlipAt != 0 {
			require.Greater(t, v.FlipAt, now, "%+v", f)
			at := classifyAt(f, v.FlipAt)
			flips[[2]model.PullGroup{v.Group, at.Group}]++
			before := v
			before.FlipAt, at.FlipAt = 0, 0
			require.NotEqual(t, before, at, "the same at its flip: %+v", f)
			require.Equal(t, v, Classify(f, time.Unix(v.FlipAt, 0).Add(-1)), "%+v", f)
		}
		for _, at := range timesAround(r, &f) {
			if at >= now && (v.FlipAt == 0 || at < v.FlipAt) {
				if got := classifyAt(f, at); !assert.ObjectsAreEqual(v, got) {
					require.Equal(t, v, got, "changed %ds after now: %+v", at-now, f)
				}
			}
		}
	}
	t.Log(flips)
	assert.NotZero(t, flips[[2]model.PullGroup{model.PullGroupAwaitingReview, model.PullGroupReviewersSilent}])
	assert.NotZero(t, flips[[2]model.PullGroup{model.PullGroupReviewersSilent, model.PullGroupDormant}])
	assert.NotZero(t, flips[[2]model.PullGroup{model.PullGroupDNM, model.PullGroupDormant}])
	assert.NotZero(t, flips[[2]model.PullGroup{model.PullGroupReadyRed, model.PullGroupReadyRed}], "only Also changes")
	if !measured() { // too rare for a sample
		assert.NotZero(t, flips[[2]model.PullGroup{model.PullGroupNoCI, model.PullGroupApprovedMerge}])
	}
}

// TestAnyFacts holds for facts of any kind: they are in a group, somebody
// has the move or it is told why nobody has, and who cannot review does not
// count.
func TestAnyFacts(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	orphans := make(map[model.PullOrphan]int)
	for range sampled(100_000) {
		f := anyFacts(r)
		given := slices.Clone(f.Reviewers)
		v := classifyAt(f, now)
		require.Equal(t, given, f.Reviewers, "the facts were changed")
		require.Contains(t, Groups(), v.Group)

		want := model.PullOrphan("")
		// their move, or theirs alone to end
		ofAuthor := v.Role == model.PullRoleAuthor || v.Group == model.PullGroupDNM || v.Group == model.PullGroupCIOnly
		switch {
		case ofAuthor && f.Author == "":
			want = model.PullOrphanNoAuthor
		case ofAuthor && f.AuthorBot:
			want = model.PullOrphanBotAuthor
		case v.Role == model.PullRoleMainOwner && f.MainOwner == "":
			want = model.PullOrphanNoMainOwner
		case v.Group == model.PullGroupDNM && f.Reviews == ReviewsRead && f.LastAuthor == 0 && f.Reopened == 0:
			want = model.PullOrphanParked
		case v.Group == model.PullGroupDNM && f.Reviews == ReviewsUnsupported:
			want = model.PullOrphanParked
		}
		require.Equal(t, want, v.Orphan, "%+v", f)
		orphans[v.Orphan]++
		if named := v.Role == model.PullRoleAuthor || v.Role == model.PullRoleMainOwner || v.Role == model.PullRoleReviewer; named && want == "" {
			require.NotEmpty(t, v.Movers, "%+v", f)
		} else {
			require.Empty(t, v.Movers, "%+v", f)
		}

		// neither who is not a reviewer nor their order matters
		f.Reviewers = slices.DeleteFunc(slices.Clone(f.Reviewers), func(r Reviewer) bool {
			return r.Login == "" || sameLogin(r.Login, f.Author)
		})
		r.Shuffle(len(f.Reviewers), func(i, j int) {
			f.Reviewers[i], f.Reviewers[j] = f.Reviewers[j], f.Reviewers[i]
		})
		require.Equal(t, v, classifyAt(f, now))
	}
	assert.Len(t, orphans, 5)
}
