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
)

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
		Author: pick(r, "author", "author", "author", ""), Draft: r.IntN(4) == 0, DNM: r.IntN(4) == 0,
		CI:    pick(r, CIGreen, CIGreen, CIGreen, CIRed, CIRunning, CIBlocked, CINone, "", "other"),
		Stale: r.IntN(5) == 0, HeadFinished: at(), MainRed: flip(), MainOwner: pick(r, "merger", ""),
		BaseGone: r.IntN(5) == 0, Mergeable: pick(r, MergeableYes, MergeableYes, MergeableNo, MergeableUnknown, ""),
		MergeState: pick(r, "", "clean", MergeStateBehind, MergeStateBlocked), ReviewKnown: r.IntN(8) != 0, Updated: at(),
	}
	f.LastPush, f.LastAuthor, f.LastFeedback, f.ReadySince = at(), at(), at(), at()
	if flip() {
		f.LastFeedback = 0
	}
	if r.IntN(4) == 0 {
		f.OpenThreads, f.FirstOpenThreadAt = 1+r.IntN(3), at()
	}
	for _, login := range []string{"r1", "r2", "author", ""} {
		if flip() {
			continue
		}
		f.Reviewers = append(f.Reviewers, Reviewer{
			Login: login, Requested: flip(), RequestedAt: at(),
			State:      pick(r, "", "", ReviewApproved, ReviewChangesRequested, ReviewCommented, ReviewDismissed),
			ReviewedAt: at(), StateAt: at(),
		})
	}
	return f
}

// timesAround are the times at which the verdict could change if any rule
// looked at any fact, and some between.
func timesAround(r *rand.Rand, f *Facts) []int64 {
	facts := []int64{
		now, f.HeadFinished, f.LastPush, f.LastAuthor, f.LastFeedback, f.ReadySince, f.FirstOpenThreadAt, f.Updated,
	}
	for _, reviewer := range f.Reviewers {
		facts = append(facts, reviewer.RequestedAt, reviewer.ReviewedAt, reviewer.StateAt)
	}
	var times []int64
	for _, fact := range facts {
		for _, after := range []int64{0, 2 * day, 14 * day} {
			for off := range int64(4) {
				times = append(times, fact+after+off-1)
			}
		}
	}
	for range 20 {
		times = append(times, now+r.Int64N(40*day))
	}
	return append(times, now+1000*day)
}

// TestFlipAt proves that a verdict holds until its FlipAt, and not at it.
func TestFlipAt(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	flips := make(map[[2]Group]int)
	for range 50_000 {
		f := anyFacts(r)
		v := classifyAt(f, now)
		if v.FlipAt != 0 {
			require.Greater(t, v.FlipAt, now, "%+v", f)
			at := classifyAt(f, v.FlipAt)
			flips[[2]Group{v.Group, at.Group}]++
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
	assert.NotZero(t, flips[[2]Group{GroupAwaitingReview, GroupReviewersSilent}])
	assert.NotZero(t, flips[[2]Group{GroupReviewersSilent, GroupDormant}])
	assert.NotZero(t, flips[[2]Group{GroupDNM, GroupDormant}])
	assert.NotZero(t, flips[[2]Group{GroupReadyRed, GroupReadyRed}], "only Also changes")
}

// TestAnyFacts holds for facts of any kind: they are in a group, somebody
// has the move or it is told why nobody has, and who cannot review does not
// count.
func TestAnyFacts(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	orphans := make(map[string]int)
	for range 100_000 {
		f := anyFacts(r)
		given := slices.Clone(f.Reviewers)
		v := classifyAt(f, now)
		require.Equal(t, given, f.Reviewers, "the facts were changed")
		require.Contains(t, allGroups, v.Group)
		require.Equal(t, v.Group.Role(), v.Role)

		want := ""
		switch {
		case v.Role == RoleAuthor && f.Author == "":
			want = OrphanNoAuthor
		case v.Role == RoleMain && f.MainOwner == "":
			want = OrphanNoMainOwner
		case v.Group == GroupDNM && f.ReviewKnown && f.LastAuthor == 0:
			want = OrphanParked
		}
		require.Equal(t, want, v.Orphan, "%+v", f)
		orphans[v.Orphan]++
		if named := v.Role == RoleAuthor || v.Role == RoleMain || v.Role == RoleReviewer; named && want == "" {
			require.NotEmpty(t, v.Movers, "%+v", f)
		} else {
			require.Empty(t, v.Movers, "%+v", f)
		}

		// neither who is not a reviewer nor their order matters
		f.Reviewers = slices.DeleteFunc(slices.Clone(f.Reviewers), func(r Reviewer) bool {
			return r.Login == "" || r.Login == f.Author
		})
		r.Shuffle(len(f.Reviewers), func(i, j int) {
			f.Reviewers[i], f.Reviewers[j] = f.Reviewers[j], f.Reviewers[i]
		})
		require.Equal(t, v, classifyAt(f, now))
	}
	assert.Len(t, orphans, 4)
}
