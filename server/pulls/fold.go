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
	"regexp"
	"slices"
	"strings"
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
	// EventPush: a commit, or a forced push.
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
	Kind    EventKind
	At      int64
	Actor   User
	Subject User
	State   ReviewState
	Body    string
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
	if !found || t.Resolved || last.Author.Login == author {
		return 0, false
	}
	return last.At, true
}

// Review is the review of a pull request as the forge has it.
type Review struct {
	Author string
	// Requested are whose reviews are requested now.
	Requested []User
	// Events are the timeline, the oldest first.
	Events  []Event
	Threads []Thread
	// Automation are the logins whose token CI is known to report with.
	Automation []string
}

// reportMarker is in the comments CI reports with.
var reportMarker = regexp.MustCompile(`<!-- [\w-]+-report -->`)

// Fold makes a review into its Activity, and tells the logins it found CI to
// report with that Automation does not have.
//
// Bots do not count, nor do reports and slash commands. CI may report with
// the token of a person: then their plain comments are taken for those of
// CI, but their reviews, threads and requests are their own.
func Fold(r Review) (Activity, []string) {
	learned := learnAutomation(r)
	var a Activity
	reviewers := make(map[string]*Reviewer)
	of := func(login string) *Reviewer {
		if reviewers[login] == nil {
			reviewers[login] = &Reviewer{Login: login}
		}
		return reviewers[login]
	}

	for _, e := range r.Events {
		byAuthor := e.Actor.Login != "" && e.Actor.Login == r.Author
		switch e.Kind {
		case EventPush:
			a.LastPush = max(a.LastPush, e.At)
		case EventReady:
			a.ReadySince = e.At
			if byAuthor {
				a.LastAuthor = max(a.LastAuthor, e.At)
			}
		case EventDraft:
			a.ReadySince = 0
		case EventRequested:
			of(e.Subject.Login).RequestedAt = e.At
		case EventUnrequested:
			of(e.Subject.Login).RequestedAt = 0
		case EventReview:
			switch {
			case !e.Actor.person() || !e.State.submitted():
			case byAuthor:
				a.LastAuthor = max(a.LastAuthor, e.At)
			default:
				of(e.Actor.Login).review(e)
				a.LastFeedback = max(a.LastFeedback, e.At)
			}
		case EventComment:
			switch {
			case !e.Actor.person() || isNoise(e.Body) ||
				slices.Contains(r.Automation, e.Actor.Login) || slices.Contains(learned, e.Actor.Login):
			case byAuthor:
				a.LastAuthor = max(a.LastAuthor, e.At)
			default:
				a.LastFeedback = max(a.LastFeedback, e.At)
			}
		}
	}
	a.LastAuthor = max(a.LastAuthor, a.LastPush)

	for _, u := range r.Requested {
		if u.person() && u.Login != r.Author {
			of(u.Login).Requested = true
		}
	}
	for _, reviewer := range reviewers {
		if reviewer.Requested || reviewer.State != "" {
			a.Reviewers = append(a.Reviewers, *reviewer)
		}
	}
	slices.SortFunc(a.Reviewers, func(x, y Reviewer) int { return strings.Compare(x.Login, y.Login) })

	for _, t := range r.Threads {
		if _, found := t.last(); !found {
			continue
		}
		a.Threads++
		if since, open := t.Open(r.Author); open {
			if a.OpenThreads == 0 || since < a.FirstOpenThreadAt {
				a.FirstOpenThreadAt = since
			}
			a.OpenThreads++
		}
	}
	return a, learned
}

// submitted: a review not submitted yet is seen only by who writes it.
func (s ReviewState) submitted() bool {
	switch s {
	case ReviewApproved, ReviewChangesRequested, ReviewCommented, ReviewDismissed:
		return true
	default:
		return false
	}
}

// review takes a later review: one that only comments leaves the verdict
// before it.
func (r *Reviewer) review(e Event) {
	r.ReviewedAt = e.At
	if e.State == ReviewCommented && r.State != "" {
		return
	}
	r.State, r.StateAt = e.State, e.At
}

// isNoise tells whether a comment is a report of CI or a slash command.
func isNoise(body string) bool {
	return reportMarker.MatchString(body) || strings.HasPrefix(strings.TrimSpace(body), "/")
}

// learnAutomation are the logins that reported for CI and are not known to.
func learnAutomation(r Review) []string {
	var learned []string
	for _, e := range r.Events {
		login := e.Actor.Login
		if e.Kind == EventComment && e.Actor.person() && reportMarker.MatchString(e.Body) &&
			!slices.Contains(r.Automation, login) && !slices.Contains(learned, login) {
			learned = append(learned, login)
		}
	}
	return learned
}
