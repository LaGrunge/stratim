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

// inReview is a green pull request pushed an hour ago whose review was asked
// of r1 then.
func inReview() Facts {
	f := Facts{
		Author: "author", CI: CIGreen, HeadFinished: now - hour/2, Mergeable: MergeableYes, MergeState: "clean",
		ReviewKnown: true, Updated: now - hour/2,
	}
	f.LastPush, f.LastAuthor = now-hour, now-hour
	f.Reviewers = []Reviewer{{Login: "r1", Requested: true, RequestedAt: now - hour}}
	return f
}

func TestInReview(t *testing.T) {
	t.Parallel()
	assert.Equal(t, Verdict{
		Group: GroupAwaitingReview, Role: RoleReviewer, Movers: []string{"r1"}, Since: now - hour,
		Tasks: []Task{{Login: "r1", Kind: TaskReview, Since: now - hour}}, FlipAt: now - hour + 2*day + 1,
	}, classifyAt(inReview(), now))
}

func TestCIOf(t *testing.T) {
	t.Parallel()
	want := map[model.StatusValue]CI{
		"":                   CINone,
		"unheard":            CINone,
		model.StatusCreated:  CIRunning,
		model.StatusPending:  CIRunning,
		model.StatusRunning:  CIRunning,
		model.StatusBlocked:  CIBlocked,
		model.StatusSuccess:  CIGreen,
		model.StatusFailure:  CIRed,
		model.StatusTimeout:  CIRed,
		model.StatusError:    CIRed,
		model.StatusKilled:   CINone,
		model.StatusCanceled: CINone,
		model.StatusDeclined: CINone,
		model.StatusSkipped:  CINone,
	}
	for status, ci := range want {
		assert.Equal(t, ci, CIOf(status), "status %q", status)
	}
	for _, status := range model.Statuses {
		assert.Contains(t, want, status)
	}
}

// A killed pipeline is nobody's failure: CI is to be run again, not fixed.
func TestKilledIsNoVerdictNotRed(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.CI, f.MainRed, f.MainOwner = CIOf(model.StatusKilled), true, "merger"
	assert.Equal(t, GroupNoCI, classifyAt(f, now).Group)
	f.Draft = true
	assert.Equal(t, GroupDraftNoCI, classifyAt(f, now).Group)
}

// A pipeline that timed out failed.
func TestTimeoutIsRed(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.CI = CIOf(model.StatusTimeout)
	assert.Equal(t, GroupReadyRed, classifyAt(f, now).Group)
}

// A pipeline just made is under way, not missing.
func TestCreatedIsUnderWay(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.CI = CIOf(model.StatusCreated)
	assert.Equal(t, GroupAwaitingReview, classifyAt(f, now).Group)
}

func TestThresholds(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		change func(*Facts)
		from   int64
		after  time.Duration
		before Group
		then   Group
	}{
		"requested reviewers are silent": {
			func(*Facts) {}, now - hour, SilentAfter, GroupAwaitingReview, GroupReviewersSilent,
		},
		"asked before the last push": {
			func(f *Facts) { f.Reviewers[0].RequestedAt = now - day }, now - day, SilentAfter, GroupAwaitingReview, GroupReviewersSilent,
		},
		"asked when it was made ready": {
			func(f *Facts) { f.Reviewers[0].RequestedAt, f.ReadySince = 0, now-7 }, now - 7, SilentAfter, GroupAwaitingReview, GroupReviewersSilent,
		},
		"asked at a time not known": {
			func(f *Facts) { f.Reviewers[0].RequestedAt, f.LastAuthor = 0, now-60 }, now - 60, SilentAfter, GroupAwaitingReview, GroupReviewersSilent,
		},
		"the first asked counts": {
			func(f *Facts) {
				f.Reviewers = append(f.Reviewers, Reviewer{Login: "r2", Requested: true, RequestedAt: now - 2*hour})
			}, now - 2*hour, SilentAfter, GroupAwaitingReview, GroupReviewersSilent,
		},
		"parked": {
			func(f *Facts) { f.DNM = true }, now - hour, DormantAfter, GroupDNM, GroupDormant,
		},
		"nobody asked": {
			func(f *Facts) { f.Reviewers = nil }, now - hour, DormantAfter, GroupNoReviewer, GroupDormant,
		},
		"a draft": {
			func(f *Facts) { f.Draft = true }, now - hour, DormantAfter, GroupDraftGreen, GroupDormant,
		},
		"the author moves in the future": {
			func(f *Facts) { f.Reviewers, f.LastAuthor = nil, now+hour }, now + hour, DormantAfter, GroupNoReviewer, GroupDormant,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := inReview()
			tt.change(&f)
			last := time.Unix(tt.from, 0).Add(tt.after)
			assert.Equal(t, tt.before, Classify(f, last).Group, "at the threshold")
			assert.Equal(t, tt.before, Classify(f, last.Add(time.Second-1)).Group, "in the second of the threshold")
			assert.Equal(t, tt.then, Classify(f, last.Add(time.Second)).Group, "a second after")
			assert.Equal(t, last.Unix()+1, classifyAt(f, now).FlipAt)
		})
	}
}

// Without a time it is not claimed that anybody is silent.
func TestAskedSinceNobodyKnowsWhen(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Activity = Activity{Reviewers: []Reviewer{{Login: "r1", Requested: true}}}
	f.Updated = 0
	v := classifyAt(f, now)
	assert.Equal(t, GroupAwaitingReview, v.Group)
	assert.Zero(t, v.Since)
	assert.Zero(t, v.FlipAt)
}

func TestNoFacts(t *testing.T) {
	t.Parallel()
	assert.Equal(t, Verdict{Group: GroupNoCI, Role: RoleAuthor, Orphan: OrphanNoAuthor}, Classify(Facts{}, time.Time{}))
	assert.Equal(t, Verdict{Group: GroupPending, Role: RoleNone}, classifyAt(Facts{CI: CIGreen}, now))
}

// Of a review that is not read, nothing counts, whatever is given.
func TestReviewNotRead(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.ReviewKnown, f.LastAuthor, f.OpenThreads = false, now-20*day, 3
	assert.Equal(t, Verdict{Group: GroupPending, Role: RoleNone, Since: f.Updated}, classifyAt(f, now))
}

func TestAuthorAsReviewer(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviewers = []Reviewer{{Login: "author", Requested: true, State: ReviewApproved, ReviewedAt: now}}
	v := classifyAt(f, now)
	assert.Equal(t, GroupNoReviewer, v.Group, "an approval of one's own is none")
	assert.Empty(t, v.Tasks)
}

func TestDeletedReviewer(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviewers = []Reviewer{{Requested: true}, {State: ReviewChangesRequested, ReviewedAt: now, StateAt: now}}
	assert.Equal(t, GroupNoReviewer, classifyAt(f, now).Group, "who is gone owes nothing")
}

func TestDeletedAuthor(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Author = ""
	assert.Empty(t, classifyAt(f, now).Orphan, "the reviewer has the move")
	f.Reviewers = nil
	v := classifyAt(f, now)
	assert.Equal(t, OrphanNoAuthor, v.Orphan)
	assert.Empty(t, v.Movers)
}

func TestReviewerTasks(t *testing.T) {
	t.Parallel()
	push := now - hour
	tests := map[string]struct {
		reviewer Reviewer
		change   func(*Facts)
		want     TaskKind
	}{
		"asked":                       {Reviewer{Requested: true}, nil, TaskReview},
		"asked, not to be merged":     {Reviewer{Requested: true}, func(f *Facts) { f.DNM = true }, TaskReview},
		"asked, red as main is":       {Reviewer{Requested: true}, func(f *Facts) { f.CI, f.MainRed, f.MainOwner = CIRed, true, "m" }, TaskReview},
		"asked, red":                  {Reviewer{Requested: true}, func(f *Facts) { f.CI = CIRed }, ""},
		"asked, parked and red":       {Reviewer{Requested: true}, func(f *Facts) { f.CI, f.DNM = CIRed, true }, ""},
		"asked, parked, conflicts":    {Reviewer{Requested: true}, func(f *Facts) { f.Mergeable, f.DNM = MergeableNo, true }, ""},
		"asked, a draft":              {Reviewer{Requested: true}, func(f *Facts) { f.Draft = true }, ""},
		"commented before the push":   {Reviewer{State: ReviewCommented, ReviewedAt: push - 1}, nil, TaskReReview},
		"dismissed after the push":    {Reviewer{State: ReviewDismissed, ReviewedAt: push + 1}, nil, TaskReReview},
		"approved before the push":    {Reviewer{State: ReviewApproved, ReviewedAt: push - 1}, nil, ""},
		"approved before, asked anew": {Reviewer{State: ReviewApproved, ReviewedAt: push - 1, Requested: true}, nil, TaskReReview},
		"approved after, still asked": {Reviewer{State: ReviewApproved, ReviewedAt: push, Requested: true}, nil, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := inReview()
			tt.reviewer.Login, tt.reviewer.StateAt = "r1", tt.reviewer.ReviewedAt
			f.Reviewers = []Reviewer{tt.reviewer}
			if tt.change != nil {
				tt.change(&f)
			}
			var got TaskKind
			if tasks := classifyAt(f, now).Tasks; len(tasks) > 0 {
				got = tasks[0].Kind
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestChangesRequestedUntilTheAuthorMoves(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviewers = []Reviewer{{Login: "r1", State: ReviewChangesRequested, ReviewedAt: now - 60, StateAt: now - 60}}
	f.LastFeedback = now - 60
	assert.Equal(t, GroupAwaitingAuthor, classifyAt(f, now).Group)
	f.LastAuthor = now - 60
	assert.Equal(t, GroupAwaitingAuthor, classifyAt(f, now).Group, "in the same second")
	f.LastAuthor = now - 59
	v := classifyAt(f, now)
	assert.Equal(t, GroupAwaitingReview, v.Group)
	assert.Equal(t, []Task{{Login: "r1", Kind: TaskReReview, Since: now - 59}}, v.Tasks)
}

func TestDoNotMerge(t *testing.T) {
	t.Parallel()
	for _, title := range []string{"DNM: try it", "[WIP] parser", "wip parser", "parser (do not merge)", "Do Not Merge yet"} {
		assert.True(t, DoNotMerge(title), title)
	}
	for _, title := range []string{"", "swipe left", "WIPE the disk", "do not merge_twice", "merge it"} {
		assert.False(t, DoNotMerge(title), title)
	}
}
