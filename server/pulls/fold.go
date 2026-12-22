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
	"regexp"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// User is an account of the forge. One that is deleted has no login.
type User struct {
	Login string
	Bot   bool
}

// person tells whether it is somebody who can review and answer.
func (u User) person() bool {
	return u.Login != "" && !u.Bot && !strings.HasSuffix(u.Login, "[bot]")
}

// EventKind is what an event of a timeline tells.
type EventKind string

const (
	// EventPush: Actor pushed commits, forced or not. Without an Actor it is
	// taken for the author's.
	EventPush EventKind = "push"
	// EventReady: it stopped being a draft.
	EventReady EventKind = "ready"
	// EventDraft: it was made a draft.
	EventDraft EventKind = "draft"
	// EventRequested: a review of Subject was requested.
	EventRequested EventKind = "requested"
	// EventUnrequested: the request to Subject was withdrawn.
	EventUnrequested EventKind = "unrequested"
	// EventReview: Actor reviewed, with State.
	EventReview EventKind = "review"
	// EventComment: Actor wrote Body, not on a line of the code.
	EventComment EventKind = "comment"
)

// Event is an event of the timeline of a pull request.
type Event struct {
	Kind EventKind
	// At is by the clock of the forge or the server. For a push it is when
	// one of them first saw the head, not the date of a commit: that is set
	// where the commit was made, and may be long before the push.
	At      int64
	Actor   User
	Subject User
	State   model.PullReviewState
	// Body is the text of a comment or a review. A review without one has
	// only comments on lines, and its threads speak for it: who reads a
	// forge must not leave the text out.
	Body string
}

// Comment is a comment on a line of the code.
type Comment struct {
	Author User
	At     int64
}

// Thread is a thread of such comments.
type Thread struct {
	Resolved bool
	Comments []Comment
}

// last is the last comment of a person, false without one.
func (t Thread) last() (Comment, bool) {
	var last Comment
	found := false
	for _, c := range t.Comments {
		if c.Author.person() && (!found || c.At >= last.At) {
			last, found = c, true
		}
	}
	return last, found
}

// Open tells whether the thread waits for the author, and since when: it is
// not resolved, and the last word is another person's.
func (t Thread) Open(author string) (since int64, open bool) {
	last, found := t.last()
	if !found || t.Resolved || sameLogin(last.Author.Login, author) {
		return 0, false
	}
	return last.At, true
}

// Review is the review of a pull request as the forge has it.
type Review struct {
	Author string
	// Opened is when the author opened it, their first move.
	Opened int64
	// Requested are whose reviews are requested now.
	Requested []User
	// Maintainers are the logins of who maintains the repo, if known: their
	// comments count though nobody asked them.
	Maintainers []string
	// Events are the timeline, the oldest first.
	Events  []Event
	Threads []Thread
	// Automation are the logins whose token CI is known to report with.
	Automation []string
}

var (
	// The comments CI reports with begin with reportMarker.
	reportMarker = regexp.MustCompile(`^\s*<!-- [\w-]+-report -->`)
	// A comment for a bot begins with slashCommand. A path is none.
	slashCommand = regexp.MustCompile(`^\s*/[A-Za-z][\w-]*(\s|$)`)
)

// Fold makes a review, read at now, into its Activity, and tells the logins
// it found CI to report with that Automation does not have.
//
// Bots do not count, nor do reports and slash commands. CI may report with
// the token of a person: then their plain comments are taken for those of
// CI, but their reviews, threads and requests are their own.
//
// What a person pushes to the pull request of a bot is a push, not a move of
// its author.
func Fold(r Review, now time.Time) (Activity, []string) {
	learned := learnAutomation(r)
	var a Activity
	authorMoved := func(at int64) { a.LastAuthor = max(a.LastAuthor, min(at, now.Unix())) }
	asksAuthor := func(at int64) { a.LastFeedback = max(a.LastFeedback, at) }
	authorMoved(r.Opened)

	reviewers := make(map[string]*Reviewer)
	of := func(login string) *Reviewer {
		key := loginKey(login)
		if reviewers[key] == nil {
			reviewers[key] = &Reviewer{Login: login}
		}
		return reviewers[key]
	}
	// the last comment of each person but the author
	commented := make(map[string]int64)

	times := timesOf(r.Events, now.Unix())
	for i, e := range r.Events {
		at := times[i]
		byAuthor := e.Actor.Login != "" && sameLogin(e.Actor.Login, r.Author)
		if byAuthor && (e.Kind == EventPush || e.Kind == EventReady || e.Kind == EventRequested) {
			authorMoved(at)
		}
		switch e.Kind {
		case EventPush:
			a.LastPush = max(a.LastPush, at)
			if e.Actor.Login == "" {
				authorMoved(at)
			}
		case EventReady:
			a.ReadySince = at
		case EventDraft:
			a.ReadySince = 0
		case EventRequested:
			of(e.Subject.Login).RequestedAt = at
		case EventUnrequested:
			of(e.Subject.Login).RequestedAt = 0
		case EventReview:
			switch {
			case !e.Actor.person() || !submitted(e.State):
			case byAuthor:
				authorMoved(at)
			default:
				of(e.Actor.Login).review(e.State, at)
				if asks(e) {
					asksAuthor(at)
				}
			}
		case EventComment:
			switch {
			case !e.Actor.person() || isNoise(e.Body) ||
				hasLogin(r.Automation, e.Actor.Login) || hasLogin(learned, e.Actor.Login):
			case byAuthor:
				authorMoved(at)
			default:
				key := loginKey(e.Actor.Login)
				commented[key] = max(commented[key], at)
			}
		}
	}

	for _, u := range r.Requested {
		if u.person() && !sameLogin(u.Login, r.Author) {
			of(u.Login).Requested = true
		}
	}
	for login, at := range commented {
		// who only passes by asks nothing of the author
		if reviewers[login].takesPart() || hasLogin(r.Maintainers, login) {
			asksAuthor(at)
		}
	}
	for _, reviewer := range reviewers {
		if reviewer.Requested || reviewer.State != "" {
			a.Reviewers = append(a.Reviewers, *reviewer)
		}
	}
	sortReviewers(a.Reviewers)

	for _, t := range r.Threads {
		if _, found := t.last(); !found {
			continue
		}
		a.Threads++
		for _, c := range t.Comments {
			if c.Author.person() && sameLogin(c.Author.Login, r.Author) {
				authorMoved(c.At)
			}
		}
		if since, open := t.Open(r.Author); open {
			a.OpenThreads++
			a.FirstOpenThreadAt = earlier(a.FirstOpenThreadAt, min(since, now.Unix()))
		}
	}
	return a, learned
}

// timesOf are when the events happened: none after now, and no push after
// what follows it. One that seems to was timed by a clock that is ahead.
func timesOf(events []Event, now int64) []int64 {
	times := make([]int64, len(events))
	next := now
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == EventPush {
			times[i] = events[i].At
			if times[i] > next {
				times[i] = next - 1
			}
			continue
		}
		times[i] = min(events[i].At, now)
		next = min(next, cmp.Or(times[i], next))
	}
	return times
}

// asks tells whether a review asks something of the author that no thread
// tells: an approval does not, nor one that was taken back.
func asks(e Event) bool {
	return e.State == model.PullReviewChangesRequested ||
		e.State == model.PullReviewCommented && strings.TrimSpace(e.Body) != ""
}

// submitted: a review not submitted yet is seen only by who writes it.
func submitted(s model.PullReviewState) bool {
	switch s {
	case model.PullReviewApproved, model.PullReviewChangesRequested, model.PullReviewCommented, model.PullReviewDismissed:
		return true
	default:
		return false
	}
}

// review takes a later review: one that only comments leaves the verdict
// before it.
func (r *Reviewer) review(state model.PullReviewState, at int64) {
	r.ReviewedAt = at
	if state == model.PullReviewCommented && r.State != "" {
		return
	}
	r.State, r.StateAt = state, at
}

// takesPart: they are or were asked for a review, or gave one.
func (r *Reviewer) takesPart() bool {
	return r != nil && (r.Requested || r.RequestedAt != 0 || r.State != "")
}

// isNoise tells whether a comment is a report of CI or a slash command.
func isNoise(body string) bool {
	return reportMarker.MatchString(body) || slashCommand.MatchString(body)
}

// learnAutomation are the logins that reported for CI and are not known to.
func learnAutomation(r Review) []string {
	var learned []string
	for _, e := range r.Events {
		login := e.Actor.Login
		if e.Kind == EventComment && e.Actor.person() && reportMarker.MatchString(e.Body) &&
			!hasLogin(r.Automation, login) && !hasLogin(learned, login) {
			learned = append(learned, login)
		}
	}
	return learned
}
