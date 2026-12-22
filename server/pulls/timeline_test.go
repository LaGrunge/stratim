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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// anyReview is the review of a green pull request of ann in which everybody
// does this and that, an hour after each other. A review meets a request, as
// it does on a forge.
func anyReview(r *rand.Rand) Review {
	people := []User{bo, cy, maxim}
	steps := int64(3 + r.IntN(12))
	at := now - steps*hour*pick[int64](r, 1, 5, 24)
	step := (now - at) / steps
	rev := Review{Author: "ann", Opened: at, Maintainers: []string{"max"}, Events: []Event{pushed(at, ann)}}
	for range steps - 1 {
		at += step
		p := pick(r, people...)
		add := func(e Event) { rev.Events = append(rev.Events, e) }
		switch r.IntN(10) {
		case 0, 1:
			add(pushed(at, pick(r, ann, ann, maxim)))
		case 2, 3:
			add(asked(at, pick(r, ann, ann, maxim), p))
			if !slices.Contains(rev.Requested, p) {
				rev.Requested = append(rev.Requested, p)
			}
		case 4:
			add(Event{Kind: EventUnrequested, At: at, Actor: ann, Subject: p})
			rev.Requested = slices.DeleteFunc(rev.Requested, func(u User) bool { return u == p })
		case 5, 6, 7:
			review := reviewed(at, p, pick(r, model.PullReviewApproved, model.PullReviewApproved, model.PullReviewChangesRequested,
				model.PullReviewCommented, model.PullReviewDismissed), pick(r, "", "why?"))
			if review.State == model.PullReviewDismissed {
				review.Dismissed = pick(r, model.PullReviewApproved, model.PullReviewChangesRequested)
			}
			add(review)
			rev.Requested = slices.DeleteFunc(rev.Requested, func(u User) bool { return u == p })
			if r.IntN(3) == 0 {
				rev.Threads = append(rev.Threads, thread(Comment{p, at}))
			}
		case 8:
			add(said(at, pick(r, ann, p), "so"))
		case 9:
			if len(rev.Threads) > 0 {
				t := &rev.Threads[r.IntN(len(rev.Threads))]
				t.Comments = append(t.Comments, Comment{pick(r, ann, p), at})
				t.Resolved = r.IntN(4) == 0
			}
		}
	}
	return rev
}

// without is the review as if one person never said a word.
func without(r Review, who User) Review {
	r.Events = slices.DeleteFunc(slices.Clone(r.Events), func(e Event) bool {
		return e.Actor == who && (e.Kind == EventReview || e.Kind == EventComment)
	})
	threads := slices.Clone(r.Threads)
	for i := range threads {
		threads[i].Comments = slices.DeleteFunc(slices.Clone(threads[i].Comments), func(c Comment) bool { return c.Author == who })
	}
	r.Threads = threads
	return r
}

// between is what the timeline has between ann and one reviewer, read from
// its beginning and not by the rules: when they last said something and were
// last asked for a review, and whether a word of theirs waits for ann.
type between struct {
	word, asked int64
	waits       bool
	// toApprove: they approved, and were asked to again since.
	toApprove bool
}

func betweenAnnAnd(r *Review, who User) (b between) {
	var answered, question, approved, content, push int64
	reviews, takesPart := false, who == maxim // who passes by may comment
	for _, e := range r.Events {
		switch {
		case e.Kind == EventRequested && e.Subject == who:
			b.asked, takesPart = e.At, true
		case e.Kind == EventUnrequested && e.Subject == who:
			b.asked, takesPart = 0, reviews || who == maxim
		case e.Actor == ann && (e.Kind == EventPush || e.Kind == EventComment):
			answered = e.At
		case e.Actor == who && (e.Kind == EventReview || e.Kind == EventComment):
			b.word = e.At
			reviews = reviews || e.Kind == EventReview
			takesPart = takesPart || reviews
			switch {
			case e.State == model.PullReviewApproved:
				approved, content, question = e.At, e.At, 0
			case e.State == model.PullReviewChangesRequested:
				approved, question = 0, e.At
			case e.State == model.PullReviewDismissed:
				approved = 0
				if e.Dismissed == model.PullReviewApproved {
					content, question = e.At, 0
				}
			case e.Body != "":
				question = e.At
			}
		}
		if e.Kind == EventPush {
			push = e.At
		}
	}
	b.toApprove = approved > 0 && (approved < b.asked || slices.Contains(r.Requested, who) && approved < push)
	if approved > 0 && !b.toApprove {
		question = 0 // the approval stands, and what they said since was thanks
	}
	for _, t := range r.Threads {
		mine, theirs := int64(0), false
		for _, c := range t.Comments {
			switch c.Author {
			case who:
				b.word, mine, theirs = max(b.word, c.At), c.At, true
			case ann:
				if theirs {
					answered = max(answered, c.At)
				}
				mine = 0
			}
		}
		b.waits = b.waits || !t.Resolved && mine > b.asked && mine >= content
	}
	b.waits = b.waits || takesPart && question > answered && question > b.asked
	return b
}

// owesIn tells whether somebody owes a review and whether ann owes them an
// answer.
func owesIn(f *Facts, who User) (owes [2]bool) {
	for _, r := range f.Reviewers {
		if r.Login == who.Login {
			owes = [2]bool{f.owes(&r), r.UnansweredSince != 0}
		}
	}
	return owes
}

// TestTimelines proves on made up timelines what holds of every one.
func TestTimelines(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(5, 6))
	groups := make(map[model.PullGroup]int)
	for range sampled(200_000) {
		rev := anyReview(r)
		f := Facts{
			Author: "ann", CI: CIGreen, HeadFinished: now, Mergeable: model.PullMergeableYes, Updated: now, Reviews: ReviewsRead,
			MergeState: pick(r, model.PullMergeStateReady, model.PullMergeStateReady, model.PullMergeStateBehind, model.PullMergeStateBlocked),
		}
		f.Activity, _ = fold(rev)
		v := classifyAt(f, now)
		groups[v.Group]++
		if len(v.Movers) == 0 && v.Orphan == "" {
			require.Failf(t, "nobody has the move", "%+v\n%+v", rev, v)
		}

		waits := false
		for _, who := range []User{bo, cy, maxim} {
			b := betweenAnnAnd(&rev, who)
			waits = waits || b.waits
			owes := slices.ContainsFunc(v.Tasks, func(task Task) bool { return task.Login == who.Login })
			if (b.toApprove || slices.Contains(rev.Requested, who) && b.asked > b.word) && !owes {
				require.Failf(t, "was asked and owes nothing", "%s\n%+v\n%+v", who.Login, rev, v)
			}

			alone := f
			alone.Activity, _ = fold(without(rev, who))
			for _, other := range []User{bo, cy, maxim} {
				if other != who && owesIn(&alone, other) != owesIn(&f, other) {
					require.Failf(t, "one changes what another owes", "%s, %s\n%+v", who.Login, other.Login, rev)
				}
			}
		}
		if waits != (v.Group == model.PullGroupAwaitingAuthor) && v.Group != model.PullGroupDormant {
			require.Failf(t, "a word waits, or does not", "%t\n%+v\n%+v", waits, rev, v)
		}
	}
	t.Log(groups)
	assert.Len(t, groups, 7)
}
