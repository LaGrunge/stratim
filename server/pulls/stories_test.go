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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// The people of the stories. Bo and Cy review what Ann wrote, Max maintains
// the repo, Pat passes by.
var (
	ann     = User{Login: "ann"}
	bo      = User{Login: "bo"}
	cy      = User{Login: "cy"}
	maxim   = User{Login: "max"}
	pat     = User{Login: "pat"}
	updater = User{Login: "updater", Bot: true}
)

// days ago.
func days(n float64) int64 { return now - int64(n*float64(day)) }

func pushed(at int64, by User) Event { return Event{Kind: EventPush, At: at, Actor: by} }

func asked(at int64, by, whom User) Event {
	return Event{Kind: EventRequested, At: at, Actor: by, Subject: whom}
}

func reviewed(at int64, by User, state model.PullReviewState, text string) Event {
	return Event{Kind: EventReview, At: at, Actor: by, State: state, Body: text}
}

func said(at int64, by User, text string) Event {
	return Event{Kind: EventComment, At: at, Actor: by, Body: text}
}

func thread(comments ...Comment) Thread { return Thread{Comments: comments} }

func resolved(t Thread) Thread {
	t.Resolved = true
	return t
}

// story is what happened to a pull request. The answers are written by hand:
// what a person who reads the story would say, not what the rules do.
type story struct {
	happened []Event
	threads  []Thread
	// asks are whose reviews are requested now.
	asks []User
	// but is what else there is to know: it is open, green for five days,
	// mergeable and by ann otherwise.
	but func(*Facts, *Review)

	group  model.PullGroup
	movers []string
	// tasks are what reviewers owe, "" when only movers do, all of them.
	owes   []string
	since  int64
	also   []model.PullTag
	orphan model.PullOrphan
}

var stories = map[string]story{
	// the usual way
	"opened, and nobody was asked": {
		happened: []Event{pushed(days(1), ann)},
		group:    model.PullGroupNoReviewer, movers: []string{"ann"}, since: days(1),
	},
	"bo was asked yesterday": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo)}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"bo has not answered for three days": {
		happened: []Event{pushed(days(3), ann), asked(days(3), ann, bo)}, asks: []User{bo},
		group: model.PullGroupReviewersSilent, movers: []string{"ann"}, owes: []string{"bo"}, since: days(3),
	},
	"bo wants changes": {
		happened: []Event{pushed(days(3), ann), reviewed(days(1), bo, model.PullReviewChangesRequested, "no")},
		group:    model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(1),
	},
	"bo wanted changes and got them": {
		happened: []Event{
			pushed(days(3), ann), reviewed(days(2), bo, model.PullReviewChangesRequested, "no"), pushed(days(1), ann),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"bo approved": {
		happened: []Event{pushed(days(3), ann), reviewed(days(1), bo, model.PullReviewApproved, "")},
		group:    model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(1),
	},
	"parked, and bo is still to review": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.DNM = true },
		group: model.PullGroupDNM, owes: []string{"bo"},
	},

	// 1: an approver is asked again
	"bo approved, ann pushed more and asked bo again": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""),
			pushed(days(2), ann), asked(days(1), ann, bo),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"cy approved too, but the forge wants bo again": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""), pushed(days(2), ann),
			reviewed(days(1.5), cy, model.PullReviewApproved, ""), asked(days(1), ann, bo),
		}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.MergeState = model.PullMergeStateBlocked },
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"bo approved, and ann pushed more without a word": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""), pushed(days(2), ann),
		},
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(3),
	},

	// 2: asked in a draft
	"bo was asked in the draft, which became ready today": {
		happened: []Event{
			pushed(days(9), ann), asked(days(8), ann, bo), {Kind: EventReady, At: days(0.5), Actor: ann},
		}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(0.5),
	},

	// 3: asked again without a push
	"bo wanted changes, ann disagreed and asked again": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewChangesRequested, "why?"), asked(days(1), ann, bo),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},

	// 4: an approval asks nothing of the author
	"bo has yet to see the changes, cy approved them": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewChangesRequested, "no"),
			pushed(days(2), ann), reviewed(days(1), cy, model.PullReviewApproved, "nice"),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(2),
	},

	// 5: the threads speak for a review without a text
	"bo asked in the code": {
		happened: []Event{pushed(days(4), ann), reviewed(days(2), bo, model.PullReviewCommented, "")},
		threads:  []Thread{thread(Comment{bo, days(2)})},
		group:    model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(2),
	},
	"bo asked in the code, and ann resolved it without a word": {
		happened: []Event{pushed(days(4), ann), reviewed(days(2), bo, model.PullReviewCommented, " ")},
		threads:  []Thread{resolved(thread(Comment{bo, days(2)}))},
		group:    model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(2),
	},
	"bo asked in the review itself too": {
		happened: []Event{pushed(days(4), ann), reviewed(days(2), bo, model.PullReviewCommented, "and tests?")},
		threads:  []Thread{resolved(thread(Comment{bo, days(2)}))},
		group:    model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(2),
	},

	// 6: not every push is the author's
	"max updated the branch, ann still has to answer bo": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, "and tests?"), pushed(days(1), maxim),
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(3),
	},
	"nobody knows who pushed, so ann did": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, "and tests?"), pushed(days(1), User{}),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},

	// 7: a clock that is ahead
	"ann's clock is a year ahead, bo asked after her push": {
		happened: []Event{
			pushed(now+365*day, ann), reviewed(days(1), bo, model.PullReviewCommented, "and tests?"),
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(1),
	},

	// 8: whose word counts
	"pat passes by and likes it": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo), said(days(0.5), pat, "+1")}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"bo asks before the review": {
		happened: []Event{
			pushed(days(1), ann), asked(days(1), ann, bo), said(days(0.5), bo, "is it for 2.0?"),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"bo"}, since: days(0.5),
	},
	"max asks, who maintains it": {
		happened: []Event{pushed(days(1), ann), said(days(0.5), maxim, "is it for 2.0?")},
		but:      func(_ *Facts, r *Review) { r.Maintainers = []string{"max"} },
		group:    model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(0.5),
		also: []model.PullTag{model.PullTagNoReviewer},
	},

	// 9: an answer in a thread
	"ann answered bo in the thread": {
		happened: []Event{pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewChangesRequested, "see below")},
		threads:  []Thread{thread(Comment{bo, days(3)}, Comment{ann, days(1)})},
		group:    model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},

	// 10: the red of an older head
	"the last pipeline was red, the head has none": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.Stale = CIRed, true },
		group: model.PullGroupNoCI, movers: []string{"ann"}, since: days(1),
	},

	// 11: who sleeps
	"ann pushed three weeks ago, bo approved yesterday": {
		happened: []Event{pushed(days(21), ann), reviewed(days(1), bo, model.PullReviewApproved, "")},
		group:    model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(1),
	},
	"bo approved three weeks ago, and nobody merged": {
		happened: []Event{pushed(days(22), ann), reviewed(days(21), bo, model.PullReviewApproved, "")},
		but:      func(f *Facts, _ *Review) { f.HeadFinished = days(21.5) },
		group:    model.PullGroupDormant, movers: []string{"ann"}, since: days(21),
	},
	"ann answered three weeks ago, bo never came back": {
		happened: []Event{
			pushed(days(23), ann), reviewed(days(22), bo, model.PullReviewCommented, "why?"), said(days(21), ann, "so"),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(21),
	},
	"bo never answered, and ann never pinged": {
		happened: []Event{pushed(days(21), ann), asked(days(21), ann, bo)}, asks: []User{bo},
		group: model.PullGroupDormant, movers: []string{"ann"}, owes: []string{"bo"},
	},

	// 12: a bot answers nobody
	"a bot opened it, and nobody was asked": {
		happened: []Event{pushed(days(1), updater)},
		but:      func(f *Facts, r *Review) { ofBot(f, r) },
		group:    model.PullGroupNoReviewer, orphan: model.PullOrphanBotAuthor, since: days(1),
	},
	"a bot opened it, and bo was asked": {
		happened: []Event{pushed(days(1), updater), asked(days(1), updater, bo)}, asks: []User{bo},
		but:   func(f *Facts, r *Review) { ofBot(f, r) },
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},

	// 13: a conflict behind the red
	"red, and in conflict": {
		happened: []Event{pushed(days(1), ann), reviewed(days(0.5), bo, model.PullReviewApproved, "")},
		but: func(f *Facts, _ *Review) {
			f.CI, f.Mergeable, f.MergeState = CIRed, model.PullMergeableNo, model.PullMergeStateConflicts
		},
		group: model.PullGroupReadyRed, movers: []string{"ann"}, since: days(5), also: []model.PullTag{model.PullTagConflicts},
	},

	// 14: since when
	"bo approved, said thanks later, and CI was green in between": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""),
			reviewed(days(1), bo, model.PullReviewCommented, "thanks"),
		},
		but:   func(f *Facts, _ *Review) { f.HeadFinished = days(2) },
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(2),
	},
	"cy was asked long before bo was": {
		happened: []Event{
			pushed(days(6), ann), asked(days(5), ann, cy), asked(days(2), ann, bo),
			reviewed(days(1), bo, model.PullReviewDismissed, ""),
		}, asks: []User{bo, cy},
		group: model.PullGroupAwaitingReview, movers: []string{"bo", "cy"}, owes: []string{"bo", "cy"}, since: days(5),
	},

	// 15: the forge has not looked yet
	"approved, and the forge computes whether it merges": {
		happened: []Event{pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, "")},
		but: func(f *Facts, _ *Review) {
			f.Mergeable, f.MergeState = model.PullMergeableUnknown, model.PullMergeStateBehind
		},
		group: model.PullGroupInProgress,
	},

	// 16: what only looks like a report or a command
	"bo quotes a report": {
		happened: []Event{
			pushed(days(4), ann), asked(days(2), ann, bo), said(days(1), bo, "this is wrong:\n> <!-- ci-report -->"),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"bo"}, since: days(1),
	},
	"bo begins with a path": {
		happened: []Event{
			pushed(days(4), ann), asked(days(2), ann, bo), said(days(1), bo, "/etc/hosts is not there on macOS"),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"bo"}, since: days(1),
	},

	// 17: a login is the same in any case
	"the forge writes ann as Ann": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, "why?"), said(days(1), User{Login: "Ann"}, "so"),
		}, asks: []User{{Login: "ANN"}, {Login: "Bo"}},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
}

// ofBot makes it the pull request of a bot.
func ofBot(f *Facts, r *Review) {
	f.Author, r.Author, f.AuthorBot, r.AuthorBot = "updater", "updater", true, true
}

func blockedByForge(f *Facts, _ *Review) { f.MergeState = model.PullMergeStateBlocked }

// storiesOfReviewers are of what stands between the author and each reviewer
// by itself.
var storiesOfReviewers = map[string]story{
	// a new request answers what was asked before it, a thread left open too
	"ann fixed what bo asked in a thread and asked bo again": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, ""), pushed(days(2), ann), asked(days(1), ann, bo),
		}, asks: []User{bo}, threads: []Thread{thread(Comment{bo, days(3)})},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
		also: []model.PullTag{model.PullTagOpenThreads},
	},
	"ann pushed, the thread of bo is as it was": {
		happened: []Event{pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, ""), pushed(days(2), ann)},
		threads:  []Thread{thread(Comment{bo, days(3)})},
		group:    model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(3),
	},
	"bo was asked again and wrote more in the thread": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, ""), asked(days(1), ann, bo),
			reviewed(days(0.5), bo, model.PullReviewCommented, ""),
		}, threads: []Thread{thread(Comment{bo, days(3)}, Comment{bo, days(0.5)})},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(0.5),
	},
	"bo approved, was asked again after a push and only said thanks": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewApproved, ""), pushed(days(3), ann),
			asked(days(2), ann, bo), reviewed(days(1), bo, model.PullReviewCommented, ""),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(2),
	},
	"bo wants changes, ann asks cy": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewChangesRequested, "no"), asked(days(2), ann, cy),
		}, asks: []User{cy},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"cy"}, since: days(3),
	},
	"bo has a question, ann asks cy, who approves": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, "and tests?"), asked(days(2), ann, cy),
			reviewed(days(1), cy, model.PullReviewApproved, ""),
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(3),
	},
	"max did what bo wanted and asked bo again": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewChangesRequested, "no"), pushed(days(2), maxim),
			asked(days(1), maxim, bo),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"max did what bo wanted of a bot": {
		happened: []Event{
			pushed(days(4), updater), reviewed(days(3), bo, model.PullReviewChangesRequested, "no"), pushed(days(2), maxim),
		}, but: ofBot,
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(2),
	},
	"bo approved, the forge wants more, and cy has a question": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""),
			reviewed(days(1), cy, model.PullReviewCommented, "and tests?"),
		}, but: blockedByForge,
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(1),
	},
	"bo approved, the forge wants more, and cy got the answer": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""),
			reviewed(days(1), cy, model.PullReviewCommented, "and tests?"), said(days(0.5), ann, "there are"),
		}, but: blockedByForge,
		group: model.PullGroupAwaitingReview, movers: []string{"cy"}, owes: []string{"cy"}, since: days(0.5),
	},
	"bo was asked long ago, ann pushed yesterday": {
		happened: []Event{pushed(days(5), ann), asked(days(5), ann, bo), pushed(days(1), ann)}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(5),
	},
	"bo was asked long ago, cy yesterday": {
		happened: []Event{pushed(days(5), ann), asked(days(5), ann, bo), asked(days(1), maxim, cy)}, asks: []User{bo, cy},
		group: model.PullGroupAwaitingReview, movers: []string{"bo", "cy"}, owes: []string{"bo", "cy"}, since: days(5),
	},
	"the thread of bo is three weeks old, cy approved yesterday": {
		happened: []Event{
			pushed(days(22), ann), reviewed(days(21), bo, model.PullReviewCommented, ""),
			reviewed(days(1), cy, model.PullReviewApproved, ""),
		}, threads: []Thread{thread(Comment{bo, days(21)})},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(21),
	},
	"approved long ago, in conflict since yesterday": {
		happened: []Event{pushed(days(20), ann), reviewed(days(19), bo, model.PullReviewApproved, "")},
		but:      func(f *Facts, _ *Review) { f.Mergeable, f.ConflictSince = model.PullMergeableNo, days(1) },
		group:    model.PullGroupConflicts, movers: []string{"ann"}, since: days(1),
	},
	"in conflict for sixteen days": {
		happened: []Event{pushed(days(20), ann)},
		but:      func(f *Facts, _ *Review) { f.Mergeable, f.ConflictSince = model.PullMergeableNo, days(16) },
		group:    model.PullGroupDormant, movers: []string{"ann"}, since: days(16),
		also: []model.PullTag{model.PullTagConflicts, model.PullTagNoReviewer},
	},
	"the branch below was merged two days ago": {
		happened: []Event{pushed(days(20), ann), asked(days(20), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.BaseGone, f.BaseGoneSince = true, days(2) },
		group: model.PullGroupRetarget, movers: []string{"ann"}, since: days(2),
	},
	"pushed three weeks ago, red since yesterday": {
		happened: []Event{pushed(days(21), ann), asked(days(21), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.HeadFinished = CIRed, days(1) },
		group: model.PullGroupReadyRed, movers: []string{"ann"}, since: days(1),
	},
	"an old draft whose pipeline runs": {
		happened: []Event{pushed(days(21), ann)},
		but:      func(f *Facts, _ *Review) { f.Draft, f.CI = true, CIRunning },
		group:    model.PullGroupInProgress,
	},
	"an old draft whose pipeline nobody approved": {
		happened: []Event{pushed(days(21), ann)},
		but:      func(f *Facts, _ *Review) { f.Draft, f.CI = true, CIBlocked },
		group:    model.PullGroupCIBlocked, since: days(5),
	},
	"bo approved, then cy found that it loses data": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""),
			reviewed(days(1), cy, model.PullReviewCommented, "this loses data"),
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(1),
	},

	// two and three reviewers
	"ann answered only bo, both want changes": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewChangesRequested, ""),
			reviewed(days(3), cy, model.PullReviewChangesRequested, "no"), reviewed(days(2), ann, model.PullReviewCommented, ""),
		}, threads: []Thread{thread(Comment{bo, days(4)}, Comment{ann, days(2)})},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"bo"}, since: days(3),
	},
	"ann pushed what both wanted": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewChangesRequested, "no"),
			reviewed(days(3), cy, model.PullReviewChangesRequested, "no"), pushed(days(1), ann),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo", "cy"}, owes: []string{"bo", "cy"}, since: days(1),
	},
	"bo approved, cy was asked four days ago and is silent": {
		happened: []Event{
			pushed(days(4), ann), asked(days(4), ann, bo), asked(days(4), ann, cy), reviewed(days(3), bo, model.PullReviewApproved, ""),
		}, asks: []User{cy},
		group: model.PullGroupReviewersSilent, movers: []string{"ann"}, owes: []string{"cy"}, since: days(4),
	},
	"bo approved, cy was asked yesterday": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""), asked(days(1), ann, cy),
		}, asks: []User{cy},
		group: model.PullGroupAwaitingReview, movers: []string{"cy"}, owes: []string{"cy"}, since: days(1),
	},
	"bo approved, cy has a question, max was asked": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewApproved, ""),
			reviewed(days(2), cy, model.PullReviewCommented, "why?"), asked(days(1), ann, maxim),
		}, asks: []User{maxim},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"max"}, since: days(2),
	},
	"pat answers bo for ann": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, "why?"), said(days(2), pat, "because"),
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(3),
	},
	"bo and cy are in one thread, bo was asked again": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, ""),
			reviewed(days(2), cy, model.PullReviewCommented, ""), asked(days(1), ann, bo),
		}, asks: []User{bo}, threads: []Thread{thread(Comment{bo, days(3)}, Comment{cy, days(2)})},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"bo"}, since: days(2),
	},
	"bo and cy are in one thread, ann answered": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, ""),
			reviewed(days(2), cy, model.PullReviewCommented, ""), reviewed(days(1), ann, model.PullReviewCommented, ""),
		}, threads: []Thread{thread(Comment{bo, days(3)}, Comment{cy, days(2)}, Comment{ann, days(1)})},
		group: model.PullGroupAwaitingReview, movers: []string{"bo", "cy"}, owes: []string{"bo", "cy"}, since: days(1),
	},
	"bo wanted changes, got them and approved": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewChangesRequested, "no"), pushed(days(3), ann),
			reviewed(days(2), bo, model.PullReviewApproved, ""),
		},
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(2),
	},
	"what bo wanted was dismissed, and cy approved": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewDismissed, "no"),
			reviewed(days(2), cy, model.PullReviewApproved, ""),
		},
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, owes: []string{"bo"}, since: days(2),
	},
	"bo is not asked any more, and cy approved": {
		happened: []Event{
			pushed(days(4), ann), asked(days(3), ann, bo),
			{Kind: EventUnrequested, At: days(2), Actor: ann, Subject: bo},
			reviewed(days(1), cy, model.PullReviewApproved, ""),
		},
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(1),
	},
	"bo approved and is asked once more, with nothing new": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewApproved, ""), asked(days(1), ann, bo),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"bo approved, is asked once more, and only said thanks": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewApproved, ""), asked(days(2), ann, bo),
			reviewed(days(1), bo, model.PullReviewCommented, ""),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(2),
	},
	"bo approved but for a detail in the code": {
		happened: []Event{pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewApproved, "but see below")},
		threads:  []Thread{thread(Comment{bo, days(4)})},
		group:    model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(4),
	},
	"cy wanted changes twice and got them twice": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), cy, model.PullReviewChangesRequested, "no"), pushed(days(3), ann),
			reviewed(days(3), bo, model.PullReviewApproved, ""), reviewed(days(2), cy, model.PullReviewChangesRequested, "nor so"),
			pushed(days(1), ann),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"cy"}, owes: []string{"cy"}, since: days(1),
	},
	"ann answered both, and cy has one more question": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewCommented, "why?"),
			reviewed(days(3), cy, model.PullReviewCommented, "how?"), said(days(2), ann, "so"),
			reviewed(days(1), cy, model.PullReviewCommented, "and then?"),
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"bo"}, since: days(1),
	},
	"parked, bo has a question and cy was asked": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, "why?"), asked(days(1), ann, cy),
		}, asks: []User{cy},
		but:   func(f *Facts, _ *Review) { f.DNM = true },
		group: model.PullGroupDNM, owes: []string{"cy"},
	},
	"bo asked before the review and got the answer": {
		happened: []Event{
			pushed(days(4), ann), asked(days(3), ann, bo), said(days(2), bo, "is it for 2.0?"), said(days(1), ann, "it is"),
		}, asks: []User{bo},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(3),
	},
	"bo asked in the draft, ann only made it ready": {
		happened: []Event{
			pushed(days(4), ann), reviewed(days(3), bo, model.PullReviewCommented, "why?"), {Kind: EventReady, At: days(1), Actor: ann},
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(3),
	},
	"bo is silent, and what pat asked in the code is resolved": {
		happened: []Event{
			pushed(days(5), ann), asked(days(5), ann, bo), reviewed(days(3), pat, model.PullReviewCommented, ""),
		}, asks: []User{bo}, threads: []Thread{resolved(thread(Comment{pat, days(3)}))},
		group: model.PullGroupReviewersSilent, movers: []string{"ann"}, owes: []string{"bo", "pat"},
	},
	"bo approved, and ann answered what pat asked": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewApproved, ""),
			reviewed(days(3), pat, model.PullReviewCommented, "why?"), said(days(2), ann, "so"),
		},
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, owes: []string{"pat"}, since: days(4),
	},
	"cy approved a branch that is behind, bo is asked": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), cy, model.PullReviewApproved, ""), asked(days(1), ann, bo),
		}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.MergeState = model.PullMergeStateBehind },
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
		also: []model.PullTag{model.PullTagBehind},
	},

	// a review meets the request on the forge, but only an approval meets it
	"bo approved, was asked again after a push and found that it loses data": {
		happened: []Event{
			pushed(days(7), ann), reviewed(days(6), bo, model.PullReviewApproved, ""), pushed(days(5), ann),
			asked(days(4), ann, bo), reviewed(days(2), bo, model.PullReviewCommented, "this loses data"),
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, owes: []string{"bo"}, since: days(2),
	},
	"bo approved, was asked again after a push and said nothing of it": {
		happened: []Event{
			pushed(days(7), ann), reviewed(days(6), bo, model.PullReviewApproved, ""), pushed(days(5), ann),
			asked(days(4), ann, bo), reviewed(days(2), bo, model.PullReviewCommented, ""),
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(4),
	},
	"cy only said thanks yesterday, bo was asked long ago": {
		happened: []Event{
			pushed(days(7), ann), reviewed(days(6), cy, model.PullReviewApproved, ""), asked(days(5), ann, bo), asked(days(5), ann, cy),
			reviewed(days(1), cy, model.PullReviewCommented, ""),
		}, asks: []User{bo},
		group: model.PullGroupReviewersSilent, movers: []string{"ann"}, owes: []string{"bo", "cy"}, since: days(5),
	},

	// who approves is content with what they asked before
	"bo commented on a line, ann fixed it, and bo approved": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewCommented, ""), pushed(days(3), ann),
			reviewed(days(2), bo, model.PullReviewApproved, ""),
		}, threads: []Thread{thread(Comment{bo, days(4)})},
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(2),
		also: []model.PullTag{model.PullTagOpenThreads},
	},
	"bo and cy commented on a line, and only bo approved": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewCommented, ""), reviewed(days(3), cy, model.PullReviewCommented, ""),
			reviewed(days(2), bo, model.PullReviewApproved, ""),
		}, threads: []Thread{thread(Comment{bo, days(4)}, Comment{cy, days(3)})},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(3),
	},
	"bo had a question and approved, and the approval was dismissed": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewCommented, "why?"),
			{Kind: EventReview, At: days(3), Actor: bo, State: model.PullReviewDismissed, Dismissed: model.PullReviewApproved},
		}, threads: []Thread{thread(Comment{bo, days(4)})},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(3),
		also: []model.PullTag{model.PullTagOpenThreads},
	},
	"bo had a question and wanted changes, which was dismissed": {
		happened: []Event{
			pushed(days(5), ann), reviewed(days(4), bo, model.PullReviewCommented, "why?"),
			{Kind: EventReview, At: days(3), Actor: bo, State: model.PullReviewDismissed, Dismissed: model.PullReviewChangesRequested},
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(4),
	},

	// how long who waits
	"bo was asked long ago and is silent, cy reviewed yesterday": {
		happened: []Event{
			pushed(days(5), ann), asked(days(5), ann, bo), reviewed(days(1), cy, model.PullReviewCommented, ""),
		}, asks: []User{bo},
		group: model.PullGroupReviewersSilent, movers: []string{"ann"}, owes: []string{"bo", "cy"}, since: days(5),
	},
	"ann answered bo in the draft and made it ready yesterday": {
		happened: []Event{
			pushed(days(7), ann), reviewed(days(6), bo, model.PullReviewCommented, "why?"), said(days(5), ann, "so"),
			{Kind: EventReady, At: days(1), Actor: ann},
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"ann made it a draft again yesterday": {
		happened: []Event{pushed(days(20), ann), {Kind: EventDraft, At: days(1), Actor: ann}},
		but:      func(f *Facts, _ *Review) { f.Draft, f.HeadFinished = true, days(19) },
		group:    model.PullGroupDraftGreen, movers: []string{"ann"}, since: days(19),
	},
	"max made it a draft again yesterday": {
		happened: []Event{pushed(days(20), ann), {Kind: EventDraft, At: days(1), Actor: maxim}},
		but:      func(f *Facts, _ *Review) { f.Draft, f.HeadFinished = true, days(19) },
		group:    model.PullGroupDormant, movers: []string{"ann"}, since: days(19),
	},
	"bo had a question ann answered, and is not asked any more": {
		happened: []Event{
			pushed(days(9), ann), reviewed(days(8), bo, model.PullReviewCommented, "why?"), said(days(7), ann, "so"), asked(days(7), ann, bo),
			{Kind: EventUnrequested, At: days(2), Actor: ann, Subject: bo},
		},
		group: model.PullGroupNoReviewer, movers: []string{"ann"}, since: days(2),
	},
	"bo wants changes ann made, and is not asked any more": {
		happened: []Event{
			pushed(days(9), ann), reviewed(days(8), bo, model.PullReviewChangesRequested, "no"), pushed(days(7), ann), asked(days(7), ann, bo),
			{Kind: EventUnrequested, At: days(2), Actor: ann, Subject: bo},
		},
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(7),
	},
	"bo approved, and it was opened again yesterday": {
		happened: []Event{pushed(days(30), ann), reviewed(days(28), bo, model.PullReviewApproved, "")},
		but:      func(f *Facts, _ *Review) { f.Reopened = days(1) },
		group:    model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(1),
	},
	"bo was asked long ago, and it was opened again yesterday": {
		happened: []Event{pushed(days(30), ann), asked(days(29), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.Reopened = days(1) },
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1),
	},
	"red for ten days, main for two": {
		happened: []Event{pushed(days(11), ann)},
		but: func(f *Facts, _ *Review) {
			f.CI, f.HeadFinished, f.MainRed, f.MainOwner, f.MainOwnerAt = CIRed, days(10), true, "max", days(2)
		},
		group: model.PullGroupMainRed, movers: []string{"max"}, since: days(2), also: []model.PullTag{model.PullTagNoReviewer},
	},
	"red for ten days, main is green since yesterday": {
		happened: []Event{pushed(days(11), ann)},
		but:      func(f *Facts, _ *Review) { f.CI, f.HeadFinished, f.MainOwnerAt = CIRed, days(10), days(1) },
		group:    model.PullGroupReadyRed, movers: []string{"ann"}, since: days(1), also: []model.PullTag{model.PullTagNoReviewer},
	},
	"red, a team is asked": {
		happened: []Event{pushed(days(3), ann)},
		but:      func(f *Facts, _ *Review) { f.CI, f.HeadFinished, f.TeamAsked = CIRed, days(2), true },
		group:    model.PullGroupReadyRed, movers: []string{"ann"}, since: days(2),
	},
	"in conflict and behind": {
		happened: []Event{pushed(days(3), ann), reviewed(days(2), bo, model.PullReviewApproved, "")},
		but: func(f *Facts, _ *Review) {
			f.Mergeable, f.MergeState, f.ConflictSince = model.PullMergeableNo, model.PullMergeStateBehind, days(1)
		},
		group: model.PullGroupConflicts, movers: []string{"ann"}, since: days(1),
	},
	"nothing ran, bo was asked": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.NoRun = CINone, true },
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: days(1), also: []model.PullTag{model.PullTagNoCI},
	},
	"nothing ran yet for one just opened on a commit of yesterday, bo was asked": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.NoRun, f.HeadFinished, f.Opened = CINone, true, days(1), now-599 },
		group: model.PullGroupNoCI, movers: []string{"ann"}, since: days(1),
	},
	"nothing ran yet for one just made ready on a commit of yesterday, bo was asked": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo), {Kind: EventReady, At: now - 599, Actor: ann}}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.NoRun, f.HeadFinished = CINone, true, days(1) },
		group: model.PullGroupNoCI, movers: []string{"ann"}, since: days(1),
	},
	"nothing ran yet for one just opened again on a commit of yesterday, bo was asked": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.NoRun, f.HeadFinished, f.Reopened = CINone, true, days(1), now-599 },
		group: model.PullGroupNoCI, movers: []string{"ann"}, since: now - 599,
	},
	"nothing ran for one opened ten minutes ago on a commit of yesterday, bo was asked": {
		happened: []Event{pushed(days(1), ann), asked(now-601, ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.NoRun, f.HeadFinished, f.Opened = CINone, true, days(1), now-601 },
		group: model.PullGroupAwaitingReview, movers: []string{"bo"}, owes: []string{"bo"}, since: now - 601, also: []model.PullTag{model.PullTagNoCI},
	},
	"nothing ran, bo approved": {
		happened: []Event{pushed(days(3), ann), reviewed(days(2), bo, model.PullReviewApproved, "")},
		but:      func(f *Facts, _ *Review) { f.CI, f.NoRun, f.HeadFinished = CINone, true, days(3) },
		group:    model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(2), also: []model.PullTag{model.PullTagNoCI},
	},
	"nothing ran on what ann pushed last, bo approved": {
		happened: []Event{pushed(days(3), ann), reviewed(days(2), bo, model.PullReviewApproved, ""), pushed(days(1), ann)},
		but:      func(f *Facts, _ *Review) { f.Stale, f.NoRun, f.HeadFinished = true, true, days(1) },
		group:    model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(1), also: []model.PullTag{model.PullTagCIOutdated},
	},
	"nothing ran yet on what ann just pushed, bo approved": {
		happened: []Event{pushed(days(3), ann), reviewed(days(2), bo, model.PullReviewApproved, ""), pushed(now-600, ann)},
		but:      func(f *Facts, _ *Review) { f.Stale, f.NoRun, f.HeadFinished = true, true, now-600 },
		group:    model.PullGroupNoCI, movers: []string{"ann"}, since: now - 600,
	},
	"the pipeline was killed, bo was asked": {
		happened: []Event{pushed(days(1), ann), asked(days(1), ann, bo)}, asks: []User{bo},
		but:   func(f *Facts, _ *Review) { f.CI, f.HeadFinished = CINone, days(1) },
		group: model.PullGroupNoCI, movers: []string{"ann"}, since: days(1),
	},
	"nothing ran for the draft": {
		happened: []Event{pushed(days(1), ann)},
		but:      func(f *Facts, _ *Review) { f.Draft, f.CI, f.NoRun, f.HeadFinished = true, CINone, true, days(1) },
		group:    model.PullGroupDraftNoCI, movers: []string{"ann"}, since: days(1),
	},
	"max asked bo and took it back two days ago": {
		happened: []Event{
			pushed(days(20), ann), asked(days(20), maxim, bo), {Kind: EventUnrequested, At: days(2), Actor: maxim, Subject: bo},
		},
		group: model.PullGroupNoReviewer, movers: []string{"ann"}, since: days(2),
	},
	"bo approved long ago, cy is not asked any more since two days ago": {
		happened: []Event{
			pushed(days(20), ann), asked(days(20), maxim, cy), reviewed(days(19), bo, model.PullReviewApproved, ""),
			{Kind: EventUnrequested, At: days(2), Actor: maxim, Subject: cy},
		},
		group: model.PullGroupApprovedMerge, movers: []string{"ann"}, since: days(2),
	},
	"bo wants changes for three weeks, ann took back what she asked of cy": {
		happened: []Event{
			pushed(days(22), ann), reviewed(days(21), bo, model.PullReviewChangesRequested, "no"), asked(days(20), ann, cy),
			{Kind: EventUnrequested, At: days(1), Actor: ann, Subject: cy},
		},
		group: model.PullGroupAwaitingAuthor, movers: []string{"ann"}, since: days(21),
	},
	"in conflict for sixteen days, bo approved three days ago": {
		happened: []Event{pushed(days(20), ann), reviewed(days(3), bo, model.PullReviewApproved, "")},
		but:      func(f *Facts, _ *Review) { f.Mergeable, f.ConflictSince = model.PullMergeableNo, days(16) },
		group:    model.PullGroupConflicts, movers: []string{"ann"}, since: days(16),
	},
	"the branch below was merged sixteen days ago, bo asked three days ago": {
		happened: []Event{pushed(days(20), ann), reviewed(days(3), bo, model.PullReviewCommented, "why?")},
		but:      func(f *Facts, _ *Review) { f.BaseGone, f.BaseGoneSince = true, days(16) },
		group:    model.PullGroupRetarget, movers: []string{"ann"}, since: days(16),
	},
}

func TestStoriesOfReviewers(t *testing.T) { testStories(t, storiesOfReviewers) }

func TestStories(t *testing.T) { testStories(t, stories) }

func testStories(t *testing.T, stories map[string]story) {
	t.Helper()
	t.Parallel()
	for name, s := range stories {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := Facts{
				Author: "ann", CI: CIGreen, HeadFinished: days(5), Updated: now, Reviews: ReviewsRead,
				Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady,
			}
			r := Review{Author: "ann", Requested: s.asks, Events: s.happened, Threads: s.threads}
			if s.but != nil {
				s.but(&f, &r)
			}
			f.Activity, _ = Fold(r, time.Unix(now, 0))
			v := classifyAt(f, now)
			assert.Equal(t, s.group, v.Group)
			assert.Equal(t, s.movers, v.Movers)
			assert.Equal(t, s.orphan, v.Orphan)
			assert.Equal(t, s.also, v.Also)
			var owes []string
			for _, task := range v.Tasks {
				owes = append(owes, task.Login)
			}
			assert.Equal(t, s.owes, owes)
			if s.since != 0 {
				assert.Equal(t, s.since, v.Since, "%v days ago", float64(now-v.Since)/float64(day))
			}
		})
	}
}
