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
// Where the rules mean to answer otherwise, departures and foldDepartures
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
		HeadFinished: ago(c[5]), BaseGone: is(6), Mergeable: model.PullMergeable(c[7]), Updated: ago(c[10]),
		MergeState: map[string]model.PullMergeState{
			"clean": model.PullMergeStateReady, "unstable": model.PullMergeStateReady, "has_hooks": model.PullMergeStateReady,
			"behind": model.PullMergeStateBehind, "blocked": model.PullMergeStateBlocked,
			"dirty": model.PullMergeStateConflicts,
		}[c[8]],
	}
	if is(9) {
		f.Reviews = ReviewsRead
	}
	f.LastPush, f.LastAuthor, f.LastFeedback, f.ReadySince = ago(c[11]), ago(c[12]), ago(c[13]), ago(c[14])
	f.OpenThreads, _ = strconv.Atoi(c[15])
	f.FirstOpenThreadAt = ago(c[16])
	for _, r := range list(17) {
		p := strings.Split(r, ":")
		f.Reviewers = append(f.Reviewers, Reviewer{
			Login: p[0], Requested: p[1] == "1", RequestedAt: ago(p[2]),
			State: model.PullReviewState(text(p[3])), ReviewedAt: ago(p[4]), StateAt: ago(p[5]),
		})
	}

	v = Verdict{Group: model.PullGroup(c[18]), Since: ago(c[20])}
	if v.Group == "draft_noci" {
		v.Group = model.PullGroupDraftNoCI
	}
	for _, task := range list(19) {
		p := strings.Split(task, ":")
		v.Tasks = append(v.Tasks, Task{Login: p[0], Kind: model.PullTaskKind(p[1]), Since: ago(p[2])})
	}
	for _, tag := range list(22) {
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
		"dormant is who has had the move for 14 days, not who last moved then",
		func(_ *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group == model.PullGroupDormant
		}, nil,
	},
	{
		"an approval does not stand once another is asked for after a push",
		func(f *Facts, _ model.StatusValue, _ *Verdict) bool {
			return anyReviewer(f, func(r Reviewer) bool {
				return r.Requested && r.State == model.PullReviewApproved && r.ReviewedAt < f.LastPush
			})
		}, nil,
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
		func(v *Verdict) {
			v.Also = slices.DeleteFunc(v.Also, func(tag model.PullTag) bool { return tag == model.PullTagConflicts })
			if len(v.Also) == 0 {
				v.Also = nil
			}
		},
	},
	{
		"it is approved since the approval and the green, not since the last word of who approved",
		func(_ *Facts, _ model.StatusValue, recorded *Verdict) bool {
			return recorded.Group == model.PullGroupApprovedMerge || recorded.Group == model.PullGroupApprovedBlocked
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
			return f.LastFeedback > f.LastAuthor && f.OpenThreads == 0 && !f.objected() &&
				anyReviewer(f, func(r Reviewer) bool { return r.State == "" })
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
		assert.NotZero(t, departed[d.why], "makes no difference: %s", d.why)
	}
}

// foldDepartures are where a review is meant to be folded otherwise than
// recorded.
var foldDepartures = []struct {
	why    string
	of     func(*Review) bool
	forget func(*Activity)
}{
	{
		"an answer in a thread is a move of the author",
		func(r *Review) bool {
			return slices.ContainsFunc(r.Threads, func(t Thread) bool {
				return slices.ContainsFunc(t.Comments, func(c Comment) bool { return c.Author.Login == r.Author })
			})
		},
		func(a *Activity) { a.LastAuthor = 0 },
	},
	{
		"approvals, reviews taken back or without a text, and comments of who passes by ask nothing of the author",
		func(r *Review) bool {
			return slices.ContainsFunc(r.Events, func(e Event) bool {
				return e.Kind == EventComment || e.Kind == EventReview && e.State != model.PullReviewChangesRequested
			})
		},
		func(a *Activity) { a.LastFeedback = 0 },
	},
}

// activityRow is a line of activities.jsonl.
type activityRow struct {
	Review   Review
	Activity Activity
	Approved bool
	Learned  []string
}

func (row *activityRow) check(t *testing.T, line string, departed map[string]int) {
	t.Helper()
	got, learned := fold(row.Review)
	assert.Equal(t, row.Approved, (&Facts{Reviewers: got.Reviewers}).approved(), line)
	assert.ElementsMatch(t, row.Learned, learned, line)
	want := row.Activity
	if len(want.Reviewers) == 0 {
		want.Reviewers = nil // not empty
	}
	for _, d := range foldDepartures {
		if d.of(&row.Review) {
			same := assert.ObjectsAreEqual(want, got)
			d.forget(&want)
			d.forget(&got)
			if !same {
				departed[d.why]++
			}
		}
	}
	assert.Equal(t, want, got, line)
}

func TestActivitiesAsRecorded(t *testing.T) {
	t.Parallel()
	departed := make(map[string]int)
	readLines(t, "testdata/activities.jsonl", func(line string) {
		var row activityRow
		require.NoError(t, json.Unmarshal([]byte(line), &row))
		row.check(t, line, departed)
	})
	for _, d := range foldDepartures {
		assert.NotZero(t, departed[d.why], "makes no difference: %s", d.why)
	}
}
