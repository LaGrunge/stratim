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
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

var (
	author   = User{Login: "author"}
	reviewer = User{Login: "r1"}
	bot      = User{Login: "helper", Bot: true}
	botName  = User{Login: "helper[bot]"}
	deleted  = User{}
)

// fold reads a review at now.
func fold(r Review) (Activity, []string) {
	return Fold(r, time.Unix(now, 0))
}

const report = "<!-- ci-report -->\n# CI"

// reportedByReviewer is a review in which CI reports with the token of the
// reviewer.
func reportedByReviewer() Review {
	return Review{
		Author: author.Login,
		Events: []Event{
			{Kind: EventPush, At: 100},
			{Kind: EventRequested, At: 200, Actor: author, Subject: reviewer},
			{Kind: EventReview, At: 210, Actor: botName, State: model.PullReviewCommented},
			{Kind: EventComment, At: 300, Actor: reviewer, Body: report},
			{Kind: EventReview, At: 400, Actor: reviewer, State: model.PullReviewChangesRequested},
			{Kind: EventComment, At: 500, Actor: reviewer, Body: "<!-- coverage-report -->\n# Coverage"},
		},
	}
}

func TestReporterIsLearned(t *testing.T) {
	t.Parallel()
	r := reportedByReviewer()
	_, learned := fold(r)
	assert.Equal(t, []string{"r1"}, learned)
	r.Automation = learned
	_, learned = fold(r)
	assert.Empty(t, learned, "known already")
}

func TestReviewOfReporterCounts(t *testing.T) {
	t.Parallel()
	r := reportedByReviewer()
	r.Automation = []string{"r1"}
	a, _ := fold(r)
	assert.Equal(t, []Reviewer{{
		Login: "r1", RequestedAt: 200, State: model.PullReviewChangesRequested, ReviewedAt: 400, StateAt: 400,
		UnansweredSince: 400, AnsweredAt: 100,
	}}, a.Reviewers)
	assert.False(t, (&Facts{Activity: a}).approved())
}

func TestReportIsNoFeedback(t *testing.T) {
	t.Parallel()
	r := reportedByReviewer()
	r.Events = slices.Delete(r.Events, 4, 5) // the review
	r.Requested = []User{reviewer}
	a, _ := fold(r)
	assert.Equal(t, []Reviewer{{Login: "r1", Requested: true, RequestedAt: 200, AnsweredAt: 100}}, a.Reviewers)
}

func TestCommentOfReporterIsNoFeedback(t *testing.T) {
	t.Parallel()
	r := Review{
		Author: "author", Automation: []string{"r1"}, Requested: []User{reviewer},
		Events: []Event{{Kind: EventComment, At: 100, Actor: reviewer, Body: "3 commits pushed"}},
	}
	a, _ := fold(r)
	assert.Zero(t, a.Reviewers[0].UnansweredSince)
	r.Automation = nil
	a, _ = fold(r)
	assert.EqualValues(t, 100, a.Reviewers[0].UnansweredSince, "of any other reviewer it is")
}

func TestThreadOfReporterIsOpen(t *testing.T) {
	t.Parallel()
	a, _ := fold(Review{
		Author: "author", Automation: []string{"r1"},
		Threads: []Thread{{Comments: []Comment{{Author: reviewer, At: 100}}}},
	})
	assert.Equal(t, Activity{Reviewers: []Reviewer{{Login: "r1", UnansweredSince: 100}}, Threads: 1, OpenThreads: 1}, a)
}

func TestBotsAndDeletedUsersDoNotCount(t *testing.T) {
	t.Parallel()
	for _, u := range []User{bot, botName, deleted} {
		a, learned := fold(Review{
			Author: "author", Requested: []User{u},
			Events: []Event{
				{Kind: EventRequested, At: 50, Actor: author, Subject: u},
				{Kind: EventUnrequested, At: 60, Subject: u},
				{Kind: EventReview, At: 100, Actor: u, State: model.PullReviewApproved},
				{Kind: EventComment, At: 200, Actor: u, Body: "hello"},
				{Kind: EventComment, At: 300, Actor: u, Body: report},
			},
			Threads: []Thread{{Comments: []Comment{{Author: u, At: 100}}}},
		})
		assert.Equal(t, Activity{LastAuthor: 50}, a, "%+v", u)
		assert.Empty(t, learned)
	}
}

// The deleted author of a pull request is not every deleted user.
func TestDeletedAuthorIsNotEveryDeletedUser(t *testing.T) {
	t.Parallel()
	a, _ := fold(Review{Events: []Event{
		{Kind: EventPush, At: 100},
		{Kind: EventReady, At: 200, Actor: deleted},
		{Kind: EventReview, At: 300, Actor: deleted, State: model.PullReviewApproved},
		{Kind: EventComment, At: 400, Actor: deleted, Body: "bye"},
	}})
	assert.Equal(t, Activity{LastPush: 100, LastAuthor: 100, ReadySince: 200}, a)
}

func TestAuthorReviewsOwn(t *testing.T) {
	t.Parallel()
	a, _ := fold(Review{
		Author: "author", Requested: []User{author},
		Events: []Event{{Kind: EventReview, At: 100, Actor: author, State: model.PullReviewCommented}},
	})
	assert.Equal(t, Activity{LastAuthor: 100}, a, "it is an answer")
}

// The push of a bot is a move of its pull request, its comments are none.
func TestBotAsAuthor(t *testing.T) {
	t.Parallel()
	a, _ := fold(Review{Author: botName.Login, Events: []Event{
		{Kind: EventPush, At: 100, Actor: botName},
		{Kind: EventComment, At: 200, Actor: botName, Body: "rebased"},
	}})
	assert.Equal(t, Activity{LastPush: 100, LastAuthor: 100}, a)
}

func TestVerdictOfReviewer(t *testing.T) {
	t.Parallel()
	review := func(at int64, state model.PullReviewState) Event {
		return Event{Kind: EventReview, At: at, Actor: reviewer, State: state}
	}
	tests := map[string]struct {
		events []Event
		want   Reviewer
	}{
		"a comment leaves an approval": {
			[]Event{review(1, model.PullReviewApproved), review(2, model.PullReviewCommented)},
			Reviewer{Login: "r1", State: model.PullReviewApproved, ReviewedAt: 2, StateAt: 1},
		},
		"an approval takes back a request": {
			[]Event{review(1, model.PullReviewChangesRequested), review(2, model.PullReviewApproved)},
			Reviewer{Login: "r1", State: model.PullReviewApproved, ReviewedAt: 2, StateAt: 2},
		},
		"an approval after a comment": {
			[]Event{review(1, model.PullReviewCommented), review(2, model.PullReviewApproved)},
			Reviewer{Login: "r1", State: model.PullReviewApproved, ReviewedAt: 2, StateAt: 2},
		},
		"a review not submitted does not count": {
			[]Event{review(1, model.PullReviewApproved), review(2, "pending")},
			Reviewer{Login: "r1", State: model.PullReviewApproved, ReviewedAt: 1, StateAt: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, _ := fold(Review{Author: "author", Events: tt.events})
			assert.Equal(t, []Reviewer{tt.want}, a.Reviewers)
		})
	}
}

// Nobody else makes the moves of a bot; those of a person are their own.
func TestPushOfPersonToBot(t *testing.T) {
	t.Parallel()
	for _, isBot := range []bool{true, false} {
		a, _ := fold(Review{
			Author: "updater", AuthorBot: isBot, Opened: 100,
			Events: []Event{{Kind: EventPush, At: 200, Actor: reviewer}, {Kind: EventPush, At: 300, Actor: bot}},
		})
		want := Activity{LastPush: 300, LastAuthor: 100}
		if isBot {
			want.LastAuthor = 200
		}
		assert.Equal(t, want, a, isBot)
	}
}

// What answers whom: r1 and r2 want changes, r1 also in a thread.
func TestAnswers(t *testing.T) {
	t.Parallel()
	second := User{Login: "r2"}
	at := func(r1, r2 int64) [2]int64 { return [2]int64{r1, r2} }
	for name, tt := range map[string]struct {
		then   []Event
		thread []Comment
		want   [2]int64 // since when they wait for an answer
	}{
		"nothing":                 {nil, nil, at(10, 20)},
		"a push":                  {[]Event{{Kind: EventPush, At: 50, Actor: author}}, nil, at(0, 0)},
		"a push of another":       {[]Event{{Kind: EventPush, At: 50, Actor: second}}, nil, at(10, 20)},
		"a comment":               {[]Event{{Kind: EventComment, At: 50, Actor: author, Body: "so"}}, nil, at(0, 0)},
		"a review with a text":    {[]Event{{Kind: EventReview, At: 50, Actor: author, State: model.PullReviewCommented, Body: "so"}}, nil, at(0, 0)},
		"a review without":        {[]Event{{Kind: EventReview, At: 50, Actor: author, State: model.PullReviewCommented}}, nil, at(10, 20)},
		"a request to r1":         {[]Event{{Kind: EventRequested, At: 50, Actor: author, Subject: reviewer}}, nil, at(0, 20)},
		"a request by another":    {[]Event{{Kind: EventRequested, At: 50, Actor: second, Subject: reviewer}}, nil, at(0, 20)},
		"it is ready":             {[]Event{{Kind: EventReady, At: 50, Actor: author}}, nil, at(10, 20)},
		"a push, a thread open":   {[]Event{{Kind: EventPush, At: 50, Actor: author}}, []Comment{{reviewer, 11}}, at(11, 0)},
		"a request, a thread too": {[]Event{{Kind: EventRequested, At: 50, Actor: author, Subject: reviewer}}, []Comment{{reviewer, 11}}, at(0, 20)},
		"in the thread":           {nil, []Comment{{reviewer, 11}, {author, 50}}, at(0, 20)},
		"there, not in order":     {nil, []Comment{{author, 50}, {reviewer, 11}}, at(0, 20)},
		"and again there":         {nil, []Comment{{reviewer, 11}, {author, 50}, {reviewer, 60}, {reviewer, 70}}, at(60, 20)},
	} {
		a, _ := fold(Review{
			Author: "author", Threads: []Thread{{Comments: tt.thread}},
			Events: append([]Event{
				{Kind: EventReview, At: 10, Actor: reviewer, State: model.PullReviewChangesRequested},
				{Kind: EventReview, At: 20, Actor: second, State: model.PullReviewChangesRequested},
			}, tt.then...),
		})
		assert.Equal(t, tt.want, at(a.Reviewers[0].UnansweredSince, a.Reviewers[1].UnansweredSince), name)
	}
}

func TestNothingHappensAfterNow(t *testing.T) {
	t.Parallel()
	later := now + day
	a, _ := fold(Review{
		Author: "author", Opened: later, Requested: []User{reviewer},
		Events: []Event{
			{Kind: EventRequested, At: later, Actor: author, Subject: reviewer},
			{Kind: EventReady, At: later, Actor: author},
			{Kind: EventReview, At: later, Actor: reviewer, State: model.PullReviewChangesRequested},
		},
		Threads: []Thread{{Comments: []Comment{{author, later}, {reviewer, later}}}},
	})
	assert.Equal(t, Activity{
		Reviewers: []Reviewer{{
			Login: "r1", Requested: true, RequestedAt: now, State: model.PullReviewChangesRequested, ReviewedAt: now, StateAt: now,
			UnansweredSince: now,
		}},
		LastAuthor: now, ReadySince: now, Threads: 1, OpenThreads: 1,
	}, a)
}

// A push cannot be later than what followed it.
func TestPushIsBeforeWhatFollows(t *testing.T) {
	t.Parallel()
	review := Event{Kind: EventReview, At: 200, Actor: reviewer, State: model.PullReviewChangesRequested}
	for at, want := range map[int64]int64{100: 100, 200: 200, 300: 199, now + day: 199} {
		a, _ := fold(Review{Author: "author", Events: []Event{
			{Kind: EventPush, At: at, Actor: author}, {Kind: EventReady}, review, // when it was made ready is not known
		}})
		assert.Equal(t, want, a.LastPush, at)
	}
}

func TestNoise(t *testing.T) {
	t.Parallel()
	for _, body := range []string{report, "\n " + report, "/retest", " /ok-to-test", "/rebase now", "/lgtm\nthanks"} {
		assert.True(t, isNoise(body), body)
	}
	for _, body := range []string{
		"", "see " + report, "> " + report, "/etc/hosts is missing", "// a comment", "/ 2", "see /retest", "/2", "/a.txt",
	} {
		assert.False(t, isNoise(body), body)
	}
}

// It keeps the pull request awake, as any move of the author.
func TestAnswerInThreadIsAMove(t *testing.T) {
	t.Parallel()
	a, _ := fold(Review{Author: "author", Opened: 1, Threads: []Thread{{Comments: []Comment{{reviewer, 2}, {author, 3}}}}})
	assert.EqualValues(t, 3, a.LastAuthor)
}

func TestSlashCommandIsNoAnswer(t *testing.T) {
	t.Parallel()
	a, _ := fold(Review{Author: "author", Events: []Event{{Kind: EventComment, At: 1, Actor: author, Body: " /retest"}}})
	assert.Zero(t, a.LastAuthor)
}

func TestDraftForgetsWhenItWasReady(t *testing.T) {
	t.Parallel()
	events := []Event{{Kind: EventReady, At: 1, Actor: author}, {Kind: EventDraft, At: 2, Actor: author}}
	a, _ := fold(Review{Author: "author", Events: events})
	assert.Zero(t, a.ReadySince)
	a, _ = fold(Review{Author: "author", Events: append(events, Event{Kind: EventReady, At: 3, Actor: reviewer})})
	assert.Equal(t, Activity{ReadySince: 3, LastAuthor: 2}, a, "to make it a draft is a move of the author")
}

func TestRequestWithdrawnAndMadeAnew(t *testing.T) {
	t.Parallel()
	events := []Event{
		{Kind: EventRequested, At: 1, Subject: reviewer},
		{Kind: EventUnrequested, At: 2, Subject: reviewer},
	}
	a, _ := fold(Review{Author: "author", Events: events})
	assert.Equal(t, Activity{WithdrawnAt: 2}, a)
	events = append(events, Event{Kind: EventRequested, At: 3, Subject: reviewer})
	a, _ = fold(Review{Author: "author", Events: events, Requested: []User{reviewer}})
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
			{Kind: EventReview, At: now - 3*hour, Actor: reviewer, State: model.PullReviewApproved},
			{Kind: EventPush, At: now - 2*hour},
		},
		Threads: []Thread{{Comments: []Comment{{Author: reviewer, At: now - 3*hour}}}},
	}
	group := func() (model.PullGroup, Activity) {
		a, _ := fold(r)
		f := Facts{Author: "author", CI: CIGreen, Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady, Reviews: ReviewsRead, Activity: a}
		return classifyAt(f, now).Group, a
	}
	g, _ := group()
	assert.Equal(t, model.PullGroupAwaitingAuthor, g)

	r.Threads[0].Resolved = true
	g, a := group()
	assert.Equal(t, model.PullGroupApprovedMerge, g)
	assert.Equal(t, 1, a.Threads)
	assert.Zero(t, a.OpenThreads)
	assert.Zero(t, a.Reviewers[0].UnansweredSince)
}

// TestAuthorResolves: an author who resolves a thread answers who wrote in it,
// whoever else resolving it does not.
func TestAuthorResolves(t *testing.T) {
	t.Parallel()
	r := Review{
		Author: "author", Opened: now - 9*hour,
		Events:  []Event{{Kind: EventReview, At: now - 3*hour, Actor: reviewer, State: model.PullReviewCommented}},
		Threads: []Thread{{Resolved: true, ResolvedBy: "Author", ResolvedAt: now - hour, Comments: []Comment{{Author: reviewer, At: now - 3*hour}}}},
	}
	a, _ := fold(r)
	assert.EqualValues(t, now-hour, a.Reviewers[0].AnsweredAt)
	assert.EqualValues(t, now-hour, a.LastAuthor)
	assert.Zero(t, a.OpenThreads)

	r.Threads[0].ResolvedBy = "r1"
	a, _ = fold(r)
	assert.Zero(t, a.Reviewers[0].AnsweredAt)
	assert.EqualValues(t, now-9*hour, a.LastAuthor)
}
