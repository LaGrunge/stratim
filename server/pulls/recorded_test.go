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
	"bufio"
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// The files of testdata are the answers of an older implementation of these
// rules to made up pull requests. They are frozen: nothing in this
// repository makes them, and they are not to be changed with the rules.
// Where the rules mean to answer otherwise, departures
// say so.

// readLines calls fn with the lines of a file but for the comments.
func readLines(t *testing.T, name string, fn func(string)) {
	t.Helper()
	file, err := os.Open(name)
	require.NoError(t, err)
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if !strings.HasPrefix(lines.Text(), "#") {
			fn(lines.Text())
		}
	}
	require.NoError(t, lines.Err())
}

// fromRow reads a row of verdicts.tsv: the facts, the status of the
// pipeline, and the verdict. Times are how many seconds ago.
func fromRow(line string) (f Facts, status model.StatusValue, v Verdict) {
	c := strings.Split(line, "\t")
	is := func(i int) bool { return c[i] == "1" }
	text := func(s string) string { return strings.TrimPrefix(s, "-") }
	ago := func(s string) int64 {
		if s == "-" {
			return 0
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return -1
		}
		return now - n
	}
	list := func(i int) []string {
		if c[i] == "-" {
			return nil
		}
		return strings.Split(c[i], ";")
	}

	status = model.StatusValue(text(c[2]))
	f = Facts{
		Author: "author", Draft: is(0), DNM: is(1), CI: CIOf(status), Stale: is(3), MainRed: is(4), MainOwner: "merger",
		HeadFinished: ago(c[5]), HeadCreated: ago(c[5]), BaseGone: is(6), Mergeable: model.PullMergeable(c[7]), Updated: ago(c[10]),
		MergeState: map[string]model.PullMergeState{
			"clean": model.PullMergeStateReady, "unstable": model.PullMergeStateReady, "has_hooks": model.PullMergeStateReady,
			"behind": model.PullMergeStateBehind, "blocked": model.PullMergeStateBlocked,
			"dirty": model.PullMergeStateConflicts,
		}[c[8]],
	}
	if is(9) {
		f.Reviews = ReviewsRead
	}
	f.LastPush, f.LastAuthor, f.ReadySince = ago(c[11]), ago(c[12]), ago(c[14])
	f.OpenThreads, _ = strconv.Atoi(c[15])
	for _, r := range list(17) {
		p := strings.Split(r, ":")
		f.Reviewers = append(f.Reviewers, Reviewer{
			Login: p[0], Requested: p[1] == "1", RequestedAt: ago(p[2]),
			State: model.PullReviewState(text(p[3])), ReviewedAt: ago(p[4]), StateAt: ago(p[5]), AnsweredAt: f.LastAuthor,
		})
	}
	// Whose word waits was not told, only when the last was and since when a
	// thread is open: it is of who requested changes then, or of others.
	feedback, threadAt := ago(c[13]), ago(c[16])
	theirs := false
	for i := range f.Reviewers {
		r := &f.Reviewers[i]
		if r.State == model.PullReviewChangesRequested && r.StateAt >= f.LastAuthor {
			theirs = theirs || r.StateAt == feedback
			if r.StateAt >= r.RequestedAt {
				r.UnansweredSince = r.StateAt
			}
		}
	}
	if feedback > f.LastAuthor && !theirs {
		f.Reviewers = append(f.Reviewers, Reviewer{Login: "x-asks", UnansweredSince: feedback})
	}
	if f.OpenThreads > 0 {
		f.Reviewers = append(f.Reviewers, Reviewer{Login: "x-thread", UnansweredSince: cmp.Or(threadAt, 1)})
	}

	v = Verdict{Group: model.PullGroup(c[18]), Since: ago(c[20])}
	renamed := map[model.PullGroup]model.PullGroup{
		"draft_noci": model.PullGroupDraftNoCI, "waiting": model.PullGroupInProgress, "pending": model.PullGroupReviewsUnread,
	}
	v.Group = cmp.Or(renamed[v.Group], v.Group)
	for _, task := range list(19) {
		p := strings.Split(task, ":")
		v.Tasks = append(v.Tasks, Task{Login: p[0], Kind: model.PullTaskKind(p[1]), Since: ago(p[2])})
	}
	for _, tag := range list(22) {
		if tag == "stale" {
			tag = string(model.PullTagCIOutdated)
		}
		v.Also = append(v.Also, model.PullTag(tag))
	}
	return f, status, v
}

// departure is where the rules mean to answer otherwise than recorded.
type departure struct {
	why string
	// of tells for which facts; the verdict is the one recorded.
	of func(f *Facts, status model.StatusValue, recorded *Verdict) bool
	// forget leaves out of a verdict what may differ, nil for all of it.
	forget func(*Verdict)
}

func anyReviewer(f *Facts, is func(Reviewer) bool) bool { return slices.ContainsFunc(f.Reviewers, is) }

func forgetSince(v *Verdict) { v.Since = 0 }

func forgetTasks(v *Verdict) { v.Tasks = nil }

func forgetTag(v *Verdict, forget model.PullTag) {
	v.Also = slices.DeleteFunc(v.Also, func(tag model.PullTag) bool { return tag == forget })
	if len(v.Also) == 0 {
		v.Also = nil
	}
}

// goesToMerge tells whether a verdict is of an approved pull request.
func goesToMerge(v *Verdict) bool {
	return slices.Contains([]model.PullGroup{
		model.PullGroupApprovedBehind, model.PullGroupApprovedMerge, model.PullGroupApprovedBlocked, model.PullGroupInProgress,
	}, v.Group)
}

// requestAnswers is a departure no row of the file has: it takes a request
// by another person than the author. TestAnswers has one.
const requestAnswers = "who requested changes and is asked for a review after that waits no more"

var departures = []departure{
	{
		"a killed pipeline has no verdict, it is not red",
		func(_ *Facts, status model.StatusValue, _ *Verdict) bool { return status == model.StatusKilled }, nil,
	},
	{
		"nor has a pipeline of an older head",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool {
			return f.Stale && (f.Draft || f.CI == CIRed || f.CI == CIBlocked)
		}, nil,
	},
	{
		"a draft whose pipeline is to be approved waits for who approves it",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool { return f.Draft && f.CI == CIBlocked }, nil,
	},
	{
		"dormant is who has had the move for 14 days, not who last moved then",
		func(_ *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group == model.PullGroupDormant
		}, nil,
	},
	{
		"an approval does not stand once another is asked for or, if one still is, after a push",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool {
			return anyReviewer(f, func(r Reviewer) bool {
				return r.State == model.PullReviewApproved && r.asked(f.LastPush)
			})
		}, nil,
	},
	{
		"the word of a reviewer waits for the author though another approves",
		func(f *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return (goesToMerge(recorded) || recorded.Group == model.PullGroupAwaitingReview) && firstWord(f) != 0
		}, nil,
	},
	{
		"so does the review of who is asked, and that of who got an answer while the forge wants more",
		func(f *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return goesToMerge(recorded) && anyReviewer(f, func(r Reviewer) bool {
				return r.asked(f.LastPush) || f.MergeState == model.PullMergeStateBlocked && f.owes(&r)
			})
		}, nil,
	},
	{
		requestAnswers,
		func(f *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return (recorded.Group == model.PullGroupAwaitingAuthor || recorded.Group == model.PullGroupDNM) &&
				firstWord(f) == 0 && anyReviewer(f, func(r Reviewer) bool {
				return r.State == model.PullReviewChangesRequested && r.StateAt >= f.LastAuthor && r.asked(f.LastPush)
			})
		}, nil,
	},
	{
		"reviewers are silent since the last request or the last move of the author, whoever reviewed",
		func(f *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return (recorded.Group == model.PullGroupReviewersSilent || recorded.Group == model.PullGroupAwaitingReview) &&
				firstWord(f) == 0 && anyReviewer(f, func(r Reviewer) bool { return r.asked(f.LastPush) })
		},
		func(v *Verdict) {
			if v.Group == model.PullGroupReviewersSilent {
				v.Group = model.PullGroupAwaitingReview
			}
		},
	},
	{
		"the head has no pipeline since it was pushed, not since that of an older one ended",
		func(f *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return f.Stale && recorded.Group == model.PullGroupNoCI
		}, forgetSince,
	},
	{
		"it awaits the author since the first word they did not answer",
		func(_ *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group == model.PullGroupAwaitingAuthor
		}, forgetSince,
	},
	{
		"dormant is told by the way as it is told by the group",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool { return now-f.LastAuthor > 14*day },
		func(v *Verdict) { forgetTag(v, model.PullTagDormant) },
	},
	{
		"who owes a review is told of an approved one too",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool { return f.approved() }, forgetTasks,
	},
	{
		"who owes another review is told of, also while another reviewer waits for the author or main is red",
		func(f *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group != model.PullGroupAwaitingReview && anyReviewer(f, func(r Reviewer) bool {
				return r.State != "" && f.owes(&r)
			})
		},
		func(v *Verdict) {
			v.Tasks = slices.DeleteFunc(v.Tasks, func(task Task) bool { return task.Kind == model.PullTaskReReview })
			if len(v.Tasks) == 0 {
				v.Tasks = nil
			}
		},
	},
	{
		"nobody has to review before it is ready, or before the last move if it is not known when they were asked",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool {
			return anyReviewer(f, func(r Reviewer) bool {
				return r.Requested && r.State == "" && (r.RequestedAt < f.ReadySince || r.RequestedAt == 0)
			})
		}, nil,
	},
	{
		"a conflict is told in every group",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool { return f.Mergeable == model.PullMergeableNo },
		func(v *Verdict) { forgetTag(v, model.PullTagConflicts) },
	},
	{
		"what its title says is told in every group",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool { return f.DNM },
		func(v *Verdict) { forgetTag(v, model.PullTagDoNotMerge) },
	},
	{
		"it is approved since the approval and the green, not since the last word of who approved",
		func(_ *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group == model.PullGroupApprovedMerge || recorded.Group == model.PullGroupApprovedBlocked
		}, forgetSince,
	},
	{
		"it waits for CI since that began to run, not since the last change of any kind",
		func(f *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group == model.PullGroupInProgress && f.CI == CIRunning
		}, forgetSince,
	},
	{
		"it awaits a review since the first is owed, not since the last move",
		func(_ *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group == model.PullGroupAwaitingReview
		}, forgetSince,
	},
	{
		"another review is owed since it was asked for or the last gave no verdict, if that is later than the last move",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool {
			return anyReviewer(f, func(r Reviewer) bool { return r.State != "" })
		},
		func(v *Verdict) {
			for i := range v.Tasks {
				if v.Tasks[i].Kind == model.PullTaskReReview {
					v.Tasks[i].Since = 0
				}
			}
		},
	},
	{
		"a question to the author does not free who is asked for a review",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool {
			return firstWord(f) != 0 && anyReviewer(f, func(r Reviewer) bool { return r.State == "" })
		}, forgetTasks,
	},
}

// departs leaves out of both verdicts what is meant to differ, and tells the
// departures that made a difference.
func departs(f *Facts, status model.StatusValue, recorded, got *Verdict) []string {
	var why []string
	for _, d := range departures {
		if !d.of(f, status, recorded) {
			continue
		}
		before := differences(recorded, got)
		if d.forget == nil {
			*recorded, *got = Verdict{}, Verdict{}
		} else {
			d.forget(recorded)
			d.forget(got)
		}
		if differences(recorded, got) < before {
			why = append(why, d.why)
		}
		if d.forget == nil {
			break
		}
	}
	return why
}

// differences counts the fields in which verdicts differ.
func differences(a, b *Verdict) int {
	n := 0
	for _, same := range []bool{
		a.Group == b.Group, a.Since == b.Since, slices.Equal(a.Also, b.Also), slices.Equal(a.Tasks, b.Tasks),
	} {
		if !same {
			n++
		}
	}
	return n
}

func TestVerdictsAsRecorded(t *testing.T) {
	t.Parallel()
	groups := make(map[model.PullGroup]int)
	departed := make(map[string]int)
	readLines(t, "testdata/verdicts.tsv", func(line string) {
		f, status, want := fromRow(line)
		got := classifyAt(f, now)
		assert.Empty(t, got.Orphan, line)
		got.Role, got.Movers, got.FlipAt = "", nil, 0
		groups[want.Group]++
		for _, why := range departs(&f, status, &want, &got) {
			departed[why]++
		}
		assert.Equal(t, want, got, line)
	})
	assert.Len(t, groups, len(Groups())-1, "there was no %s", model.PullGroupCIOnly)
	for _, d := range departures {
		assert.Equal(t, d.why != requestAnswers, departed[d.why] > 0, "makes no difference: %s", d.why)
	}
}

// activityRow is a line of activities.jsonl. Who waits for whom it tells for
// the pull request as a whole, not for each reviewer.
type activityRow struct {
	Review   Review
	Activity struct {
		Activity
		LastFeedback, FirstOpenThreadAt int64
	}
	Approved bool
	Learned  []string
}

func (row *activityRow) check(t *testing.T, line string, departed map[string]int) {
	t.Helper()
	got, learned := fold(row.Review)
	if !slices.ContainsFunc(got.Reviewers, func(r Reviewer) bool { return r.State == model.PullReviewApproved && r.asked(0) }) {
		// an approval does not stand once another is asked for
		assert.Equal(t, row.Approved, (&Facts{Reviewers: got.Reviewers}).approved(), line)
	}
	assert.ElementsMatch(t, row.Learned, learned, line)

	var waits int64
	var reviewers []Reviewer
	for _, r := range got.Reviewers {
		waits = max(waits, r.UnansweredSince)
		if r.reviews() {
			r.UnansweredSince, r.AnsweredAt = 0, 0
			reviewers = append(reviewers, r)
		}
	}
	got.Reviewers = reviewers
	assert.LessOrEqual(t, waits, max(row.Activity.LastFeedback, lastInThreads(&row.Review)), "nobody said a word then: %s", line)

	want := row.Activity.Activity
	if len(want.Reviewers) == 0 {
		want.Reviewers = nil // not empty
	}
	differs := want.LastAuthor != got.LastAuthor
	for why, is := range map[string]bool{
		"an answer in a thread is a move of the author":                    answersInThread(&row.Review),
		"so is to make it a draft, and to withdraw a request for a review": withdraws(&row.Review),
	} {
		if is {
			if differs {
				departed[why]++
			}
			assert.GreaterOrEqual(t, got.LastAuthor, want.LastAuthor, line)
			want.LastAuthor, got.LastAuthor = 0, 0
		}
	}
	got.WithdrawnAt = 0 // it does not tell
	for i := range got.Reviewers {
		got.Reviewers[i].WithdrawnAt = 0
	}
	assert.Equal(t, want, got, line)
}

func answersInThread(r *Review) bool {
	return slices.ContainsFunc(r.Threads, func(t Thread) bool {
		return slices.ContainsFunc(t.Comments, func(c Comment) bool { return c.Author.Login == r.Author })
	})
}

func withdraws(r *Review) bool {
	return slices.ContainsFunc(r.Events, func(e Event) bool {
		return e.Actor.Login == r.Author && (e.Kind == EventDraft || e.Kind == EventUnrequested)
	})
}

func lastInThreads(r *Review) int64 {
	var last int64
	for _, t := range r.Threads {
		for _, c := range t.Comments {
			last = max(last, c.At)
		}
	}
	return last
}

func TestActivitiesAsRecorded(t *testing.T) {
	t.Parallel()
	departed := make(map[string]int)
	readLines(t, "testdata/activities.jsonl", func(line string) {
		var row activityRow
		require.NoError(t, json.Unmarshal([]byte(line), &row))
		row.check(t, line, departed)
	})
	assert.Len(t, departed, 2)
}
