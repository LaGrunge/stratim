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

	"github.com/stretchr/testify/assert"
)

var (
	author   = User{Login: "author"}
	reviewer = User{Login: "r1"}
	bot      = User{Login: "helper", Bot: true}
	botName  = User{Login: "helper[bot]"}
	deleted  = User{}
)

const report = "<!-- ci-report -->\n# CI"

// reportedByReviewer is a review in which CI reports with the token of the
// reviewer.
func reportedByReviewer() Review {
	return Review{
		Author: author.Login,
		Events: []Event{
			{Kind: EventPush, At: 100},
			{Kind: EventRequested, At: 200, Actor: author, Subject: reviewer},
			{Kind: EventReview, At: 210, Actor: botName, State: ReviewCommented},
			{Kind: EventComment, At: 300, Actor: reviewer, Body: report},
			{Kind: EventReview, At: 400, Actor: reviewer, State: ReviewChangesRequested},
			{Kind: EventComment, At: 500, Actor: reviewer, Body: "<!-- coverage-report -->\n# Coverage"},
		},
	}
}

func TestReporterIsLearned(t *testing.T) {
	t.Parallel()
	r := reportedByReviewer()
	_, learned := Fold(r)
	assert.Equal(t, []string{"r1"}, learned)
	r.Automation = learned
	_, learned = Fold(r)
	assert.Empty(t, learned, "known already")
}

func TestReviewOfReporterCounts(t *testing.T) {
	t.Parallel()
	r := reportedByReviewer()
	r.Automation = []string{"r1"}
	a, _ := Fold(r)
	assert.Equal(t, []Reviewer{{
		Login: "r1", RequestedAt: 200, State: ReviewChangesRequested, ReviewedAt: 400, StateAt: 400,
	}}, a.Reviewers)
	assert.False(t, (&Facts{Activity: a}).approved())
}

func TestReportIsNoFeedback(t *testing.T) {
	t.Parallel()
	a, _ := Fold(reportedByReviewer())
	assert.EqualValues(t, 400, a.LastFeedback, "the review is, the report after it is not")
}

func TestCommentOfReporterIsNoFeedback(t *testing.T) {
	t.Parallel()
	r := Review{
		Author: "author", Automation: []string{"r1"},
		Events: []Event{{Kind: EventComment, At: 100, Actor: reviewer, Body: "3 commits pushed"}},
	}
	a, _ := Fold(r)
	assert.Zero(t, a.LastFeedback)
	r.Automation = nil
	a, _ = Fold(r)
	assert.EqualValues(t, 100, a.LastFeedback, "of anybody else it is")
}

func TestThreadOfReporterIsOpen(t *testing.T) {
	t.Parallel()
	a, _ := Fold(Review{
		Author: "author", Automation: []string{"r1"},
		Threads: []Thread{{Comments: []Comment{{Author: reviewer, At: 100}}}},
	})
	assert.Equal(t, Activity{Threads: 1, OpenThreads: 1, FirstOpenThreadAt: 100}, a)
}

func TestBotsAndDeletedUsersDoNotCount(t *testing.T) {
	t.Parallel()
	for _, u := range []User{bot, botName, deleted} {
		a, learned := Fold(Review{
			Author: "author", Requested: []User{u},
			Events: []Event{
				{Kind: EventRequested, At: 50, Actor: author, Subject: u},
				{Kind: EventReview, At: 100, Actor: u, State: ReviewApproved},
				{Kind: EventComment, At: 200, Actor: u, Body: "hello"},
				{Kind: EventComment, At: 300, Actor: u, Body: report},
			},
			Threads: []Thread{{Comments: []Comment{{Author: u, At: 100}}}},
		})
		assert.Equal(t, Activity{}, a, "%+v", u)
		assert.Empty(t, learned)
	}
}

// The deleted author of a pull request is not every deleted user.
func TestDeletedAuthorIsNotEveryDeletedUser(t *testing.T) {
	t.Parallel()
	a, _ := Fold(Review{Events: []Event{
		{Kind: EventPush, At: 100},
		{Kind: EventReady, At: 200, Actor: deleted},
		{Kind: EventReview, At: 300, Actor: deleted, State: ReviewApproved},
		{Kind: EventComment, At: 400, Actor: deleted, Body: "bye"},
	}})
	assert.Equal(t, Activity{LastPush: 100, LastAuthor: 100, ReadySince: 200}, a)
}

func TestAuthorReviewsOwn(t *testing.T) {
	t.Parallel()
	a, _ := Fold(Review{
		Author: "author", Requested: []User{author},
		Events: []Event{{Kind: EventReview, At: 100, Actor: author, State: ReviewCommented}},
	})
	assert.Equal(t, Activity{LastAuthor: 100}, a, "it is an answer")
}

// The push of a bot is a move of its pull request, its comments are none.
func TestBotAsAuthor(t *testing.T) {
	t.Parallel()
	a, _ := Fold(Review{Author: botName.Login, Events: []Event{
		{Kind: EventPush, At: 100, Actor: botName},
		{Kind: EventComment, At: 200, Actor: botName, Body: "rebased"},
	}})
	assert.Equal(t, Activity{LastPush: 100, LastAuthor: 100}, a)
}

func TestVerdictOfReviewer(t *testing.T) {
	t.Parallel()
	review := func(at int64, state ReviewState) Event {
		return Event{Kind: EventReview, At: at, Actor: reviewer, State: state}
	}
	tests := map[string]struct {
		events []Event
		want   Reviewer
	}{
		"a comment leaves an approval": {
			[]Event{review(1, ReviewApproved), review(2, ReviewCommented)},
			Reviewer{Login: "r1", State: ReviewApproved, ReviewedAt: 2, StateAt: 1},
		},
		"an approval takes back a request": {
			[]Event{review(1, ReviewChangesRequested), review(2, ReviewApproved)},
			Reviewer{Login: "r1", State: ReviewApproved, ReviewedAt: 2, StateAt: 2},
		},
		"an approval after a comment": {
			[]Event{review(1, ReviewCommented), review(2, ReviewApproved)},
			Reviewer{Login: "r1", State: ReviewApproved, ReviewedAt: 2, StateAt: 2},
		},
		"a review not submitted does not count": {
			[]Event{review(1, ReviewApproved), review(2, "pending")},
			Reviewer{Login: "r1", State: ReviewApproved, ReviewedAt: 1, StateAt: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, _ := Fold(Review{Author: "author", Events: tt.events})
			assert.Equal(t, []Reviewer{tt.want}, a.Reviewers)
		})
	}
}

func TestSlashCommandIsNoAnswer(t *testing.T) {
	t.Parallel()
	a, _ := Fold(Review{Author: "author", Events: []Event{{Kind: EventComment, At: 1, Actor: author, Body: " /retest"}}})
	assert.Zero(t, a.LastAuthor)
}

func TestDraftForgetsWhenItWasReady(t *testing.T) {
	t.Parallel()
	events := []Event{{Kind: EventReady, At: 1, Actor: author}, {Kind: EventDraft, At: 2, Actor: author}}
	a, _ := Fold(Review{Author: "author", Events: events})
	assert.Zero(t, a.ReadySince)
	a, _ = Fold(Review{Author: "author", Events: append(events, Event{Kind: EventReady, At: 3, Actor: reviewer})})
	assert.Equal(t, Activity{ReadySince: 3, LastAuthor: 1}, a)
}

func TestRequestWithdrawnAndMadeAnew(t *testing.T) {
	t.Parallel()
	events := []Event{
		{Kind: EventRequested, At: 1, Subject: reviewer},
		{Kind: EventUnrequested, At: 2, Subject: reviewer},
	}
	a, _ := Fold(Review{Author: "author", Events: events})
	assert.Empty(t, a.Reviewers)
	events = append(events, Event{Kind: EventRequested, At: 3, Subject: reviewer})
	a, _ = Fold(Review{Author: "author", Events: events, Requested: []User{reviewer}})
	assert.Equal(t, []Reviewer{{Login: "r1", Requested: true, RequestedAt: 3}}, a.Reviewers)
}

func TestThreadOpen(t *testing.T) {
	t.Parallel()
	said := func(users ...User) []Comment {
		var comments []Comment
		for i, u := range users {
			comments = append(comments, Comment{Author: u, At: int64(i + 1)})
		}
		return comments
	}
	tests := map[string]struct {
		thread Thread
		since  int64
		open   bool
	}{
		"empty":                        {Thread{}, 0, false},
		"a question":                   {Thread{Comments: said(reviewer)}, 1, true},
		"answered":                     {Thread{Comments: said(reviewer, author)}, 0, false},
		"asked again":                  {Thread{Comments: said(reviewer, author, reviewer)}, 3, true},
		"a bot spoke last":             {Thread{Comments: said(reviewer, author, bot)}, 0, false},
		"a bot answered":               {Thread{Comments: said(reviewer, bot)}, 1, true},
		"only a bot":                   {Thread{Comments: said(bot)}, 0, false},
		"the later of the same second": {Thread{Comments: []Comment{{reviewer, 5}, {author, 5}}}, 0, false},
		"not in order":                 {Thread{Comments: []Comment{{author, 9}, {reviewer, 5}}}, 0, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			since, open := tt.thread.Open("author")
			assert.Equal(t, tt.open, open)
			assert.Equal(t, tt.since, since)
		})
	}
}

// A thread the forge has as resolved is closed, though nobody answered in it.
func TestResolvedThreadIsClosedWithoutAnswer(t *testing.T) {
	t.Parallel()
	r := Review{
		Author: "author",
		Events: []Event{
			{Kind: EventReview, At: now - 3*hour, Actor: reviewer, State: ReviewApproved},
			{Kind: EventPush, At: now - 2*hour},
		},
		Threads: []Thread{{Comments: []Comment{{Author: reviewer, At: now - 3*hour}}}},
	}
	group := func() (Group, Activity) {
		a, _ := Fold(r)
		f := Facts{Author: "author", CI: CIGreen, Mergeable: MergeableYes, ReviewKnown: true, Activity: a}
		return classifyAt(f, now).Group, a
	}
	g, _ := group()
	assert.Equal(t, GroupAwaitingAuthor, g)

	r.Threads[0].Resolved = true
	g, a := group()
	assert.Equal(t, GroupApprovedMerge, g)
	assert.Equal(t, 1, a.Threads)
	assert.Zero(t, a.OpenThreads)
	assert.Zero(t, a.FirstOpenThreadAt)
}
