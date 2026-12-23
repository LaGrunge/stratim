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
	"slices"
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
	return u.Login != "" && !u.Bot && !model.IsBot(u.Login)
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
	// Dismissed is what a review was that is PullReviewDismissed now. Who
	// reads a forge must tell it: an approval meant that what the reviewer
	// asked before is settled, also once it is dismissed.
	Dismissed model.PullReviewState
	// Body is the text of a comment or a review. A review without one has
	// only comments on lines, and its threads speak for it: who reads a
	// forge must not leave the text out.
	Body string
}

// Comment is a comment on a line of the code.
type Comment struct {
	Author User
	// At is when it was published: for one sent with a review the time of
	// that, not when it was written, which may be long before. What a
	// reviewer sends with an approval waits for the author, what they
	// published before it does not.
	At int64
}

// Thread is a thread of such comments.
type Thread struct {
	Resolved bool
	// ResolvedBy resolved it, at ResolvedAt; 0 when that is not known. The
	// author resolving it answers who wrote in it.
	ResolvedBy string
	ResolvedAt int64
	Comments   []Comment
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
	// AuthorBot: the author is a bot. What a person pushes is then a move of
	// the author: nobody else answers for it.
	AuthorBot bool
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
func Fold(r Review, now time.Time) (Activity, []string) {
	learned := learnAutomation(r)
	at := now.Unix()
	a := Activity{LastAuthor: min(r.Opened, at)}
	people := make(participants)
	var answeredAll int64 // when the author last said something to everybody
	authorMoved := func(at int64, toAll bool) {
		a.LastAuthor = max(a.LastAuthor, at)
		if toAll {
			answeredAll = max(answeredAll, at)
		}
	}

	times := timesOf(r.Events, at)
	for i, e := range r.Events {
		at := times[i]
		byAuthor := e.Actor.Login != "" && sameLogin(e.Actor.Login, r.Author)
		switch e.Kind {
		case EventPush:
			a.LastPush = max(a.LastPush, at)
			if byAuthor || e.Actor.Login == "" || r.AuthorBot && e.Actor.person() {
				authorMoved(at, true)
			}
		case EventReady:
			a.ReadySince = at
			if byAuthor {
				authorMoved(at, false)
			}
		case EventDraft:
			a.ReadySince = 0
			if byAuthor {
				authorMoved(at, false)
			}
		case EventRequested:
			p := people.of(e.Subject.Login)
			p.RequestedAt, p.WithdrawnAt = at, 0
			if byAuthor {
				authorMoved(at, false) // an answer to who is asked, see settle
			}
		case EventUnrequested:
			p := people.of(e.Subject.Login)
			p.RequestedAt, p.WithdrawnAt = 0, at
			if e.Subject.person() {
				a.WithdrawnAt = max(a.WithdrawnAt, at)
			}
			if byAuthor {
				authorMoved(at, false)
			}
		case EventReview:
			switch {
			case !e.Actor.person() || !submitted(e.State):
			case byAuthor:
				// without a text it only has answers in threads
				authorMoved(at, hasText(e))
			default:
				people.of(e.Actor.Login).review(e, at)
			}
		case EventComment:
			switch {
			case !e.Actor.person() || isNoise(e.Body) ||
				hasLogin(r.Automation, e.Actor.Login) || hasLogin(learned, e.Actor.Login):
			case byAuthor:
				authorMoved(at, true)
			default:
				p := people.of(e.Actor.Login)
				p.words = append(p.words, at)
			}
		}
	}
	for _, u := range r.Requested {
		if u.person() && !sameLogin(u.Login, r.Author) {
			p := people.of(u.Login)
			p.Requested, p.WithdrawnAt = true, 0
		}
	}
	for _, t := range r.Threads {
		if _, found := t.last(); !found {
			continue
		}
		a.Threads++
		if _, open := t.Open(r.Author); open {
			a.OpenThreads++
		}
		a.LastAuthor = max(a.LastAuthor, people.thread(t, r.Author, at))
	}

	for _, p := range people {
		p.settle(a.LastPush, answeredAll, hasLogin(r.Maintainers, p.Login))
		if p.reviews() || p.UnansweredSince != 0 {
			a.Reviewers = append(a.Reviewers, p.Reviewer)
		}
	}
	sortReviewers(a.Reviewers)
	return a, learned
}

// participant is a reviewer, or who might be one, while a review is folded.
type participant struct {
	Reviewer
	// words are when they said something that is for the author to answer,
	// inThreads what is so in the threads that are open.
	words, inThreads []int64
	// contentAt is when they last approved, also if that was dismissed: what
	// they asked before is settled.
	contentAt int64
}

// participants are people by loginKey.
type participants map[string]*participant

func (ps participants) of(login string) *participant {
	key := loginKey(login)
	if ps[key] == nil {
		ps[key] = &participant{Login: login}
	}
	return ps[key]
}

// thread takes in a thread, and tells when the author last wrote in it, or
// resolved it. That answers who wrote before; what others wrote since waits, unless the thread
// is resolved.
func (ps participants) thread(t Thread, author string, now int64) (answered int64) {
	comments := slices.Clone(t.Comments)
	if t.Resolved && t.ResolvedAt != 0 && sameLogin(t.ResolvedBy, author) {
		comments = append(comments, Comment{Author: User{Login: author}, At: t.ResolvedAt})
	}
	slices.SortStableFunc(comments, func(a, b Comment) int { return cmp.Compare(a.At, b.At) })
	var spoke, waiting []Comment
	for _, c := range comments {
		c.At = min(c.At, now)
		switch {
		case !c.Author.person():
		case sameLogin(c.Author.Login, author):
			answered = c.At
			for _, said := range spoke {
				p := ps.of(said.Author.Login)
				p.AnsweredAt = max(p.AnsweredAt, c.At)
			}
			waiting = nil
		default:
			spoke, waiting = append(spoke, c), append(waiting, c)
		}
	}
	if !t.Resolved {
		for _, c := range waiting {
			p := ps.of(c.Author.Login)
			p.inThreads = append(p.inThreads, c.At)
		}
	}
	return answered
}

// review takes a later review: one that only comments leaves the verdict
// before it.
func (p *participant) review(e Event, at int64) {
	p.ReviewedAt = at
	switch {
	case e.State == model.PullReviewApproved,
		e.State == model.PullReviewDismissed && e.Dismissed == model.PullReviewApproved:
		p.words, p.contentAt = nil, at
	case e.State == model.PullReviewChangesRequested, e.State == model.PullReviewCommented && hasText(e):
		p.words = append(p.words, at)
	}
	if e.State != model.PullReviewCommented || p.State == "" {
		p.State, p.StateAt = e.State, at
	}
}

// settle tells what of their words waits for the author.
func (p *participant) settle(lastPush, answeredAll int64, maintainer bool) {
	p.AnsweredAt = max(p.AnsweredAt, answeredAll)
	approves := p.State == model.PullReviewApproved && !p.asked(lastPush)
	takesPart := p.reviews() || maintainer
	// who passes by asks nothing, nor does the thanks of who approves
	if takesPart && !approves {
		for _, at := range p.words {
			if at >= p.AnsweredAt && at >= p.RequestedAt {
				p.UnansweredSince = earlier(p.UnansweredSince, at)
			}
		}
	}
	for _, at := range p.inThreads {
		if at >= p.RequestedAt && at >= p.contentAt { // or sent with the approval
			p.UnansweredSince = earlier(p.UnansweredSince, at)
		}
	}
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

func hasText(e Event) bool { return strings.TrimSpace(e.Body) != "" }

// submitted: a review not submitted yet is seen only by who writes it.
func submitted(s model.PullReviewState) bool {
	switch s {
	case model.PullReviewApproved, model.PullReviewChangesRequested, model.PullReviewCommented, model.PullReviewDismissed:
		return true
	default:
		return false
	}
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
