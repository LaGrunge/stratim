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
		group: model.PullGroupNoCI, movers: []string{"ann"}, since: days(5),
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
		but:      func(f *Facts, r *Review) { f.Author, r.Author, f.AuthorBot = "updater", "updater", true },
		group:    model.PullGroupNoReviewer, orphan: model.PullOrphanBotAuthor, since: days(1),
	},
	"a bot opened it, and bo was asked": {
		happened: []Event{pushed(days(1), updater), asked(days(1), updater, bo)}, asks: []User{bo},
		but:   func(f *Facts, r *Review) { f.Author, r.Author, f.AuthorBot = "updater", "updater", true },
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
		group: model.PullGroupWaiting,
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

func TestStories(t *testing.T) {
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
