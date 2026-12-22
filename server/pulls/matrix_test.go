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
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	hour = int64(time.Hour / time.Second)
	day  = 24 * hour
	// It could be any time: the rules only know how long ago something was.
	now = int64(1_800_000_000)
)

var allGroups = []Group{
	GroupMainRed, GroupDraftRed, GroupReadyRed, GroupCIBlocked, GroupNoCI, GroupDormant, GroupDraftGreen,
	GroupDraftNoCI, GroupDNM, GroupPending, GroupRetarget, GroupConflicts, GroupApprovedBehind, GroupApprovedMerge,
	GroupApprovedBlocked, GroupAwaitingAuthor, GroupNoReviewer, GroupReviewersSilent, GroupAwaitingReview, GroupWaiting,
}

func classifyAt(f Facts, at int64) Verdict {
	return Classify(f, time.Unix(at, 0))
}

// conditions say of each group, by its place in allGroups, when a pull
// request is in it. Unlike the rules of Classify they do not depend on their
// order: that exactly one holds is what TestMatrix proves.
func conditions(f *Facts, at int64) [20]bool {
	red, green, running, blocked := f.CI == CIRed, f.CI == CIGreen, f.CI == CIRunning, f.CI == CIBlocked
	none := !red && !green && !running && !blocked
	dormant := f.ReviewKnown && f.LastAuthor > 0 && at-f.LastAuthor > 14*day

	var asked, askedPending, reviewed, approval, objection, unanswered bool
	firstAsked := at
	for _, r := range f.Reviewers {
		if r.Requested {
			asked = true
			askedPending = askedPending || r.State != ReviewApproved
			firstAsked = min(firstAsked, r.RequestedAt)
		}
		reviewed = reviewed || r.State != ""
		approval = approval || r.State == ReviewApproved
		objection = objection || r.State == ReviewChangesRequested
		unanswered = unanswered || r.State == ReviewChangesRequested && r.StateAt >= f.LastAuthor
	}
	silent := asked && at-firstAsked > 2*day

	// CI lets a ready one through; nothing parks it; it can be merged as far
	// as is known; then it is approved or not
	passed := !f.Draft && (green || running) && !f.Stale
	active := passed && !dormant && !f.DNM
	sound := active && f.ReviewKnown && !f.BaseGone && f.Mergeable != MergeableNo
	approved := sound && approval && !objection
	settled := approved && f.MergeState != "behind" && f.OpenThreads == 0
	mergeable := settled && green && f.Mergeable == MergeableYes
	reviewing := sound && !approved
	authorOwes := f.OpenThreads > 0 || f.LastFeedback > f.LastAuthor || unanswered
	reviewersOwe := reviewing && !authorOwes

	return [20]bool{
		red && f.MainRed,
		red && !f.MainRed && f.Draft,
		red && !f.MainRed && !f.Draft,
		blocked && !f.Draft,
		!f.Draft && (none || f.Stale && (green || running)),
		dormant && (f.Draft && !red || passed),
		f.Draft && green && !dormant && !f.DNM,
		f.Draft && none && !dormant,
		f.DNM && !dormant && (f.Draft && (green || running || blocked) || passed),
		active && !f.ReviewKnown,
		active && f.ReviewKnown && f.BaseGone,
		active && f.ReviewKnown && !f.BaseGone && f.Mergeable == MergeableNo,
		approved && f.MergeState == "behind",
		mergeable && f.MergeState != "blocked",
		mergeable && f.MergeState == "blocked" && !askedPending,
		approved && f.MergeState != "behind" && f.OpenThreads > 0 || reviewing && authorOwes,
		reviewersOwe && !asked && !reviewed,
		reviewersOwe && !reviewed && silent,
		mergeable && f.MergeState == "blocked" && askedPending || reviewersOwe && (reviewed || asked && !silent),
		settled && (running || f.Mergeable == MergeableUnknown) || f.Draft && !dormant && !f.DNM && (running || blocked),
	}
}

// drains is why the queue moves though nobody but those named in the verdict
// does anything, or "" when it does not. It does not rely on Orphan.
func drains(f *Facts, v *Verdict, at int64) string {
	switch v.Role {
	case RoleAuthor:
		if slices.Equal(v.Movers, []string{f.Author}) {
			return "author"
		}
	case RoleMain:
		if slices.Equal(v.Movers, []string{f.MainOwner}) {
			return "main"
		}
	case RoleAdmin:
		return "admin"
	case RoleReviewer:
		known := len(v.Movers) > 0 && len(v.Movers) == len(v.Tasks)
		for _, login := range v.Movers {
			known = known && slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool { return r.Login == login })
		}
		if known {
			return "reviewer"
		}
	case RoleNone:
		switch {
		case !f.ReviewKnown && (v.Group == GroupPending || v.Group == GroupDNM):
			return "the review is being read"
		case v.Group == GroupWaiting && (f.CI == CIRunning || f.CI == CIBlocked):
			return "CI runs"
		case v.Group == GroupWaiting && f.Mergeable == MergeableUnknown:
			return "the forge computes"
		case v.Group == GroupDNM && at-f.LastAuthor <= 14*day &&
			classifyAt(*f, f.LastAuthor+14*day+1).Group == GroupDormant:
			return "parked for 14 days at most"
		}
	}
	return ""
}

// eachReview calls fn with every review of the matrix: whether it is
// dormant, who spoke last, what two reviewers were asked and said, and when.
func eachReview(fn func(Activity)) {
	type said struct {
		state ReviewState
		when  int // before the last push, between it and the author's last move, after both
	}
	says := []said{{}}
	for _, state := range []ReviewState{ReviewApproved, ReviewChangesRequested, ReviewCommented, ReviewDismissed} {
		for when := range 3 {
			says = append(says, said{state, when})
		}
	}
	bools := []bool{false, true}
	for _, push := range []int64{now - 5*day, now - 20*day} {
		for _, author := range []int64{push, push + day} {
			whens := [3]int64{push - day, push + day/2, author + day}
			for _, asked := range []int64{now - day, now - 5*day} {
				of := func(login string, s said, requested bool) Reviewer {
					r := Reviewer{Login: login, Requested: requested, State: s.state}
					if requested {
						r.RequestedAt = asked
					}
					if s.state != "" {
						r.ReviewedAt, r.StateAt = whens[s.when], whens[s.when]
					}
					return r
				}
				for i := range says {
					for _, askedOne := range bools {
						for j := range i + 1 { // the reviewers are alike: one order will do
							for _, askedTwo := range bools {
								a := Activity{LastPush: push, LastAuthor: author, ReadySince: push}
								a.Reviewers = []Reviewer{of("r1", says[i], askedOne), of("r2", says[j], askedTwo)}
								feedback := max(a.Reviewers[0].ReviewedAt, a.Reviewers[1].ReviewedAt)
								// or a comment that is no review
								for _, a.LastFeedback = range []int64{feedback, author + 2*day} {
									for a.OpenThreads = range 2 {
										fn(a)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

// TestMatrix goes through every combination of the facts and proves that an
// open pull request is in exactly one group, the one Classify tells, and
// that each is somebody's move, passes by itself or is parked for 14 days at
// most.
func TestMatrix(t *testing.T) {
	t.Parallel()
	bools := []bool{false, true}

	var reviews []Activity
	eachReview(func(a Activity) { reviews = append(reviews, a) })

	type result struct {
		states  int
		groups  map[Group]int
		tasks   map[TaskKind]int
		reasons map[string]int
	}
	newResult := func() result {
		return result{groups: make(map[Group]int), tasks: make(map[TaskKind]int), reasons: make(map[string]int)}
	}
	results := make(chan result, 100)

	t.Run("every", func(t *testing.T) {
		for _, draft := range bools {
			for _, ci := range []CI{CIGreen, CIRed, CIRunning, CIBlocked, CINone} {
				for _, stale := range bools {
					t.Run(fmt.Sprintf("draft=%t/ci=%s/stale=%t", draft, ci, stale), func(t *testing.T) {
						t.Parallel()
						res := newResult()
						check := func(f Facts) {
							res.states++
							v := classifyAt(f, now)
							holds := conditions(&f, now)
							in := slices.Index(holds[:], true)
							if in < 0 || slices.Contains(holds[in+1:], true) || allGroups[in] != v.Group {
								require.Failf(t, "not in exactly its group", "%v of %+v\n%+v", holds, f, v)
							}
							why := drains(&f, &v, now)
							if why == "" || v.Orphan != "" {
								require.Failf(t, "nobody's move", "%+v\n%+v", f, v)
							}
							res.groups[v.Group]++
							res.reasons[why]++
							for _, task := range v.Tasks {
								res.tasks[task.Kind]++
							}
						}
						for _, dnm := range bools {
							for _, mainRed := range bools {
								if mainRed && ci != CIRed {
									continue // red only as main is
								}
								for _, gone := range bools {
									for _, mergeable := range []Mergeable{MergeableUnknown, MergeableYes, MergeableNo} {
										for _, state := range []string{"clean", MergeStateBehind, MergeStateBlocked} {
											f := Facts{
												Author: "author", Draft: draft, DNM: dnm, CI: ci, Stale: stale,
												HeadFinished: now - 3*day, MainRed: mainRed, MainOwner: "merger",
												BaseGone: gone, Mergeable: mergeable, MergeState: state, Updated: now - 3*day,
											}
											check(f)
											f.ReviewKnown = true
											for _, f.Activity = range reviews {
												check(f)
											}
										}
									}
								}
							}
						}
						results <- res
					})
				}
			}
		}
	})
	close(results)

	all := newResult()
	for res := range results {
		all.states += res.states
		for k, n := range res.groups {
			all.groups[k] += n
		}
		for k, n := range res.tasks {
			all.tasks[k] += n
		}
		for k, n := range res.reasons {
			all.reasons[k] += n
		}
	}
	t.Logf("%d states\n%v\n%v\n%v", all.states, all.groups, all.tasks, all.reasons)
	for _, g := range allGroups {
		assert.NotZero(t, all.groups[g], "no state is in %s", g)
	}
	assert.Len(t, all.groups, len(allGroups))
	assert.Len(t, all.tasks, 2)
	assert.Len(t, all.reasons, 8)
}
