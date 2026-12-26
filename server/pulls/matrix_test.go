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
	"cmp"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	hour = int64(time.Hour / time.Second)
	day  = 24 * hour
	// It could be any time: the rules only know how long ago something was.
	now = int64(1_800_000_000)
)

func classifyAt(f Facts, at int64) Verdict {
	return Classify(f, time.Unix(at, 0))
}

// situation is what the facts of the matrix come to, said without the rules.
type situation struct {
	// in is the groups the pull request is in: each is told by itself, not by
	// what is left when others are not, so that it might be in none or two.
	in []model.PullGroup
	// awaits are who is to review if the move is the reviewers'.
	awaits []string
	// unreviewed: in a group of the approved, nobody approved it.
	unreviewed bool
}

func situationOf(f *Facts, at int64) situation {
	red, green := f.CI == CIRed && !f.Stale, f.CI == CIGreen && !f.Stale
	running, blocked := f.CI == CIRunning && !f.Stale, f.CI == CIBlocked && !f.Stale
	none := f.Stale || f.CI == CINone
	read := f.Reviews == ReviewsRead
	unknown := f.Mergeable == model.PullMergeableUnknown || f.MergeState == model.PullMergeStateUnknown
	behind := !unknown && f.MergeState == model.PullMergeStateBehind
	stuck := !unknown && f.MergeState == model.PullMergeStateBlocked

	var s situation
	var approval, authorOwes, asked, anyReviewer bool
	var approvedAt, wordAt int64
	free := f.ReviewNotRequired && !f.TeamAsked // nobody has to approve
	freeAt := max(cmp.Or(f.ReadySince, f.LastPush), f.WithdrawnAt)
	awaitedAt := f.LastAuthor
	var wroteAt []int64   // when who was asked last wrote
	for pass := range 2 { // whom it waits for depends on whether another approves
		for _, r := range f.Reviewers {
			// they were asked, and what they said is not what they were asked for
			toReview := r.Requested && (r.State == "" || r.RequestedAt > r.ReviewedAt)
			if r.State == model.PullReviewApproved && (r.StateAt < r.RequestedAt || r.Requested && r.StateAt < f.LastPush) {
				toReview = true
			}
			approves := r.State == model.PullReviewApproved && !toReview
			answered := r.State != "" && r.State != model.PullReviewApproved && r.UnansweredSince == 0
			if pass == 0 {
				anyReviewer = anyReviewer || r.Requested || r.State != ""
				authorOwes = authorOwes || r.UnansweredSince > 0
				wordAt = max(wordAt, r.UnansweredSince)
				if approves {
					approval, approvedAt = true, max(approvedAt, r.StateAt)
				}
				free = free && !toReview && !approves && !r.Requested && r.RequestedAt == 0 && r.State != model.PullReviewChangesRequested
				freeAt = max(freeAt, r.ReviewedAt)
				continue
			}
			objects := slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool { return r.State == model.PullReviewChangesRequested })
			if toReview || answered && (!approval && !free || objects || stuck) {
				s.awaits = append(s.awaits, r.Login)
				if toReview {
					asked = true
					wroteAt = append(wroteAt, r.ReviewedAt)
				}
				switch {
				case !toReview: // the others may be silent all the same
				case r.State != "" && r.RequestedAt <= r.StateAt:
					awaitedAt = max(awaitedAt, f.LastPush, f.ReadySince)
				default:
					awaitedAt = max(awaitedAt, r.RequestedAt, f.ReadySince)
				}
			}
		}
	}
	if asked {
		awaitedAt = max(awaitedAt, slices.Min(wroteAt))
	}
	long := func(since ...int64) bool { return read && at-max(f.LastAuthor, slices.Max(since)) > 14*day }

	ready := !f.Draft && (green || running)                              // CI lets it through
	open := ready && !f.DNM && f.Reviews != ReviewsUnread                // it can be judged
	sound := open && !f.BaseGone && f.Mergeable != model.PullMergeableNo // and be merged, as far as is known
	reviewed := sound && read && !authorOwes
	approved := reviewed && (approval || free) && len(s.awaits) == 0
	s.unreviewed = free
	mergeAt := approvedAt
	if free {
		mergeAt = freeAt
	}
	silent := reviewed && asked && at-awaitedAt > 2*day
	ciAt := f.HeadFinished
	if f.Stale {
		ciAt = f.LastPush
	}

	add := func(group model.PullGroup, is, sleeps bool) {
		if is && sleeps {
			group = model.PullGroupDormant
		}
		if is {
			s.in = append(s.in, group)
		}
	}
	add(model.PullGroupMainRed, red && f.MainRed, false)
	add(model.PullGroupDraftRed, red && !f.MainRed && f.Draft, false)
	add(model.PullGroupReadyRed, red && !f.MainRed && !f.Draft, false)
	add(model.PullGroupCIBlocked, blocked, false)
	add(model.PullGroupNoCI, none && !f.Draft, false)
	add(model.PullGroupDraftGreen, f.Draft && green && !f.DNM, long(ciAt))
	add(model.PullGroupDraftNoCI, f.Draft && none, long(ciAt))
	add(model.PullGroupDNM, f.DNM && (ready || f.Draft && (green || running)), long(0))
	add(model.PullGroupReviewsUnread, ready && !f.DNM && f.Reviews == ReviewsUnread, false)
	add(model.PullGroupRetarget, open && f.BaseGone, long(approvedAt, wordAt, f.BaseGoneSince))
	add(model.PullGroupConflicts, open && !f.BaseGone && f.Mergeable == model.PullMergeableNo,
		long(approvedAt, wordAt, f.ConflictSince))
	add(model.PullGroupCIOnly, sound && green && !read, false)
	add(model.PullGroupApprovedBehind, approved && behind, long(mergeAt, f.HeadFinished, f.WithdrawnAt))
	add(model.PullGroupApprovedMerge, approved && !behind && green && !unknown && !stuck,
		long(mergeAt, f.HeadFinished, f.WithdrawnAt))
	add(model.PullGroupApprovedBlocked, approved && green && stuck, long(mergeAt, f.HeadFinished, f.WithdrawnAt))
	add(model.PullGroupAwaitingAuthor, sound && read && authorOwes, long(approvedAt, wordAt))
	add(model.PullGroupNoReviewer, reviewed && !anyReviewer && !free, long(f.LastPush, f.ReadySince, f.WithdrawnAt))
	add(model.PullGroupReviewersSilent, silent, long(awaitedAt+2*day+1))
	add(model.PullGroupAwaitingReview, reviewed && len(s.awaits) > 0 && !silent, false)
	add(model.PullGroupInProgress, approved && !behind && (running || unknown) || sound && !read && running, false)
	add(model.PullGroupInProgress, f.Draft && !f.DNM && running, false)
	return s
}

// drains is why the queue moves though nobody but those named in the verdict
// does anything, or "" when it does not. It does not rely on Orphan.
func drains(f *Facts, v *Verdict, s *situation, at int64) string {
	switch v.Role {
	case model.PullRoleAuthor:
		if slices.Equal(v.Movers, []string{f.Author}) {
			return "author"
		}
	case model.PullRoleMainOwner:
		if slices.Equal(v.Movers, []string{f.MainOwner}) {
			return "main"
		}
	case model.PullRoleAdmin:
		return "admin"
	case model.PullRoleReviewer:
		if len(v.Movers) > 0 && slices.Equal(v.Movers, s.awaits) {
			return "reviewer"
		}
	case model.PullRoleNone:
		switch {
		case v.Group == model.PullGroupCIOnly && f.Reviews == ReviewsUnsupported:
			return "the forge tells no more"
		case f.Reviews == ReviewsUnread && (v.Group == model.PullGroupReviewsUnread || v.Group == model.PullGroupDNM):
			return "the review is being read"
		case f.Reviews == ReviewsUnsupported && v.Group == model.PullGroupDNM:
			return "parked, and the forge tells no more"
		case v.Group == model.PullGroupInProgress && f.CI == CIRunning:
			return "CI runs"
		case v.Group == model.PullGroupInProgress &&
			(f.Mergeable == model.PullMergeableUnknown || f.MergeState == model.PullMergeStateUnknown):
			return "the forge computes"
		case v.Group == model.PullGroupDNM && at-f.LastAuthor <= 14*day &&
			classifyAt(*f, f.LastAuthor+14*day+1).Group == model.PullGroupDormant:
			return "parked for 14 days at most"
		}
	}
	return ""
}

// matrixReviews are the reviews of the matrix: when it was pushed and the
// author last moved, what two reviewers were asked and said, when, and
// whether they wait for an answer. While the coverage is measured they are
// all of those of one reviewer and every 23rd of the others.
func matrixReviews() []Activity {
	type said struct {
		asked bool
		state model.PullReviewState
		when  int // before the last push, between it and the author's last move, after both
		waits bool
	}
	var says []said
	for _, asked := range []bool{false, true} {
		for _, waits := range []bool{false, true} {
			says = append(says, said{asked: asked, waits: waits})
			for _, state := range []model.PullReviewState{
				model.PullReviewApproved, model.PullReviewChangesRequested, model.PullReviewCommented, model.PullReviewDismissed,
			} {
				for when := range 3 {
					says = append(says, said{asked, state, when, waits})
				}
			}
		}
	}
	var reviews []Activity
	n := 0
	for _, push := range []int64{now - 5*day, now - 20*day} {
		for _, author := range []int64{push, push + day} {
			whens := [3]int64{push - day, push + day/2, author + day}
			for _, asked := range []int64{now - day, now - 5*day, now - 19*day} {
				of := func(login string, s said) Reviewer {
					r := Reviewer{Login: login, Requested: s.asked, State: s.state, AnsweredAt: author}
					// a forge forgets the request once there is a review
					if s.asked || s.state == model.PullReviewApproved {
						r.RequestedAt = asked
					}
					if s.state != "" {
						// a word of thanks came later
						r.StateAt, r.ReviewedAt = whens[s.when], whens[s.when]+hour
					}
					if s.waits {
						r.UnansweredSince = max(r.ReviewedAt, author+2*hour)
					}
					return r
				}
				for i, one := range says {
					for j, two := range says[:i+1] { // the reviewers are alike: one order will do
						n++
						if measured() && j > 0 && n%23 != 0 {
							continue
						}
						a := Activity{
							LastPush: push, LastAuthor: author, OpenThreads: n % 2,
							Reviewers: []Reviewer{of("r1", one), of("r2", two)},
						}
						if n%3 == 0 {
							a.WithdrawnAt = now - 3*day
						}
						// ready from the first, or only since yesterday
						for _, a.ReadySince = range []int64{0, now - day - hour} {
							reviews = append(reviews, a)
						}
					}
				}
			}
		}
	}
	return reviews
}

// tally counts what the matrix came to.
type tally struct {
	groups  map[model.PullGroup]int
	tasks   map[model.PullTaskKind]int
	reasons map[string]int
}

func newTally() tally {
	return tally{make(map[model.PullGroup]int), make(map[model.PullTaskKind]int), make(map[string]int)}
}

func (l tally) check(t *testing.T, f *Facts) {
	v := classifyAt(*f, now)
	s := situationOf(f, now)
	if len(s.in) != 1 || s.in[0] != v.Group {
		require.Failf(t, "not in exactly its group", "in %v\n%+v\n%+v", s.in, f, v)
	}
	ready := v.Group == model.PullGroupApprovedBehind || v.Group == model.PullGroupApprovedMerge || v.Group == model.PullGroupApprovedBlocked
	if v.Unreviewed != (ready && s.unreviewed) || f.ReviewNotRequired && slices.Contains(v.Also, model.PullTagNoReviewer) {
		require.Failf(t, "told as not reviewed, or not", "%+v\n%+v", f, v)
	}
	why := drains(f, &v, &s, now)
	// on a forge without reviews nothing ends it: that is told
	parked := v.Group == model.PullGroupDNM && f.Reviews == ReviewsUnsupported
	if why == "" || (v.Orphan != "") != parked || parked && v.Orphan != model.PullOrphanParked {
		require.Failf(t, "nobody's move", "%+v\n%+v", f, v)
	}
	l.groups[v.Group]++
	l.reasons[why]++
	for _, task := range v.Tasks {
		l.tasks[task.Kind]++
	}
}

// TestMatrix goes through every combination of the facts and proves that an
// open pull request is in exactly one group, the one Classify tells, and
// that each is the move of who is named, passes by itself or is parked for
// 14 days at most.
func TestMatrix(t *testing.T) {
	t.Parallel()
	bools := []bool{false, true}
	merges := []struct {
		mergeable model.PullMergeable
		state     model.PullMergeState
	}{
		{model.PullMergeableUnknown, model.PullMergeStateUnknown},
		{model.PullMergeableUnknown, model.PullMergeStateBehind},
		{model.PullMergeableNo, model.PullMergeStateConflicts},
		{model.PullMergeableYes, model.PullMergeStateUnknown},
		{model.PullMergeableYes, model.PullMergeStateReady},
		{model.PullMergeableYes, model.PullMergeStateBehind},
		{model.PullMergeableYes, model.PullMergeStateBlocked},
	}
	reviews := matrixReviews()
	tallies := make(chan tally, 100)

	t.Run("every", func(t *testing.T) {
		for _, draft := range bools {
			for _, ci := range []CI{CIGreen, CIRed, CIRunning, CIBlocked, CINone} {
				for _, stale := range bools {
					t.Run(fmt.Sprintf("draft=%t/ci=%s/stale=%t", draft, ci, stale), func(t *testing.T) {
						t.Parallel()
						l := newTally()
						for _, dnm := range bools {
							for _, mainRed := range bools {
								if mainRed && ci != CIRed {
									continue // red only as main is
								}
								for _, gone := range bools {
									for _, merge := range merges {
										f := Facts{
											Author: "author", Draft: draft, DNM: dnm, CI: ci, Stale: stale,
											HeadFinished: now - 4*day, MainRed: mainRed, MainOwner: "merger", BaseGone: gone,
											Mergeable: merge.mergeable, MergeState: merge.state, Updated: now - 3*day, Reviews: ReviewsUnread,
										}
										if ci == CIGreen {
											f.HeadFinished = now - 19*day
										}
										l.check(t, &f)
										f.Reviews = ReviewsUnsupported
										l.check(t, &f)
										f.Reviews = ReviewsRead
										step := 1
										if measured() && (draft || stale || dnm || gone || ci != CIGreen && ci != CIRunning) {
											step = 397 // the review changes the tasks at most
										}
										for i := 0; i < len(reviews); i += step {
											f.Activity = reviews[i]
											// not known, long ago or lately
											seen := [3]int64{0, now - 16*day, now - 2*day}[i/2%3]
											f.BaseGoneSince, f.ConflictSince = seen, seen
											l.check(t, &f)
											f.ReviewNotRequired = true
											l.check(t, &f)
											if i%5 == 0 {
												f.TeamAsked = true
												l.check(t, &f)
											}
											f.ReviewNotRequired, f.TeamAsked = false, false
										}
									}
								}
							}
						}
						tallies <- l
					})
				}
			}
		}
	})
	close(tallies)

	all := newTally()
	states := 0
	for l := range tallies {
		for k, n := range l.groups {
			all.groups[k] += n
			states += n
		}
		for k, n := range l.tasks {
			all.tasks[k] += n
		}
		for k, n := range l.reasons {
			all.reasons[k] += n
		}
	}
	t.Logf("%d states\n%v\n%v\n%v", states, all.groups, all.tasks, all.reasons)
	for _, g := range Groups() {
		assert.NotZero(t, all.groups[g], "no state is in %s", g)
	}
	assert.Len(t, all.groups, len(Groups()))
	assert.Len(t, all.tasks, 2)
	assert.Len(t, all.reasons, 10)
}

func TestGroupsHaveOneRuleEach(t *testing.T) {
	t.Parallel()
	seen := make(map[model.PullGroup]bool)
	for _, r := range groupRules {
		assert.False(t, seen[r.group], r.group)
		seen[r.group] = true
		assert.NotEmpty(t, r.role, r.group)
		assert.NotNil(t, r.since, r.group)
	}
	// every group there is, by hand: a new one has to get its rule
	for _, g := range []model.PullGroup{
		model.PullGroupMainRed, model.PullGroupDraftRed, model.PullGroupReadyRed, model.PullGroupCIBlocked,
		model.PullGroupNoCI, model.PullGroupDraftGreen, model.PullGroupDraftNoCI, model.PullGroupDormant,
		model.PullGroupDNM, model.PullGroupReviewsUnread, model.PullGroupRetarget, model.PullGroupConflicts,
		model.PullGroupCIOnly, model.PullGroupApprovedBehind, model.PullGroupApprovedMerge,
		model.PullGroupApprovedBlocked, model.PullGroupAwaitingAuthor, model.PullGroupNoReviewer,
		model.PullGroupReviewersSilent, model.PullGroupAwaitingReview, model.PullGroupInProgress,
	} {
		assert.True(t, seen[g], g)
		delete(seen, g)
	}
	assert.Empty(t, seen)
}
