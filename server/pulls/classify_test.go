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

// inReview is a green pull request pushed an hour ago whose review was asked
// of r1 then.
func inReview() Facts {
	f := Facts{
		Author: "author", CI: CIGreen, HeadFinished: now - hour/2, Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady,
		Reviews: ReviewsRead, Updated: now - hour/2,
	}
	f.LastPush, f.LastAuthor = now-hour, now-hour
	f.Reviewers = []Reviewer{{Login: "r1", Requested: true, RequestedAt: now - hour}}
	return f
}

func TestInReview(t *testing.T) {
	t.Parallel()
	assert.Equal(t, Verdict{
		Group: model.PullGroupAwaitingReview, Role: model.PullRoleReviewer, Movers: []string{"r1"}, Since: now - hour,
		Tasks: []Task{{Login: "r1", Kind: model.PullTaskReview, Since: now - hour}}, FlipAt: now - hour + 2*day + 1,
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
	assert.Equal(t, model.PullGroupNoCI, classifyAt(f, now).Group)
	f.Draft = true
	assert.Equal(t, model.PullGroupDraftNoCI, classifyAt(f, now).Group)
}

// What its title says is told whatever its CI: by its group, or beside another.
func TestDoNotMergeIsTold(t *testing.T) {
	t.Parallel()
	for _, draft := range []bool{false, true} {
		for _, ci := range []CI{CIGreen, CIRed, CIRunning, CIBlocked, CINone} {
			for _, reviews := range []model.PullReviews{ReviewsRead, ReviewsUnread, ReviewsUnsupported} {
				f := inReview()
				f.CI, f.Draft, f.Reviews = ci, draft, reviews
				assert.NotContains(t, classifyAt(f, now).Also, model.PullTagDoNotMerge)
				f.DNM = true
				for _, at := range []int64{now, now + 30*day} { // awake and asleep
					v := classifyAt(f, at)
					told := slices.Contains(v.Also, model.PullTagDoNotMerge)
					assert.Equal(t, v.Group != model.PullGroupDNM, told, "%s, draft %t, %s: %s", ci, draft, reviews, v.Group)
				}
			}
		}
	}
}

// A pipeline that timed out failed.
func TestTimeoutIsRed(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.CI = CIOf(model.StatusTimeout)
	assert.Equal(t, model.PullGroupReadyRed, classifyAt(f, now).Group)
}

// A pipeline that failed something is red since then, though it runs; its end changes
// only that it does not any more.
func TestFailingIsRed(t *testing.T) {
	t.Parallel()
	approved := func(f *Facts) {
		f.Reviewers = []Reviewer{{Login: "r1", State: model.PullReviewApproved, ReviewedAt: now - hour, StateAt: now - hour}}
	}
	for name, tt := range map[string]struct {
		change func(*Facts)
		want   model.PullGroup
	}{
		"asked":         {func(*Facts) {}, model.PullGroupReadyRed},
		"approved":      {approved, model.PullGroupReadyRed},
		"draft":         {func(f *Facts) { f.Draft = true }, model.PullGroupDraftRed},
		"parked":        {func(f *Facts) { f.DNM = true }, model.PullGroupReadyRed},
		"of a bot":      {func(f *Facts) { f.AuthorBot = true }, model.PullGroupReadyRed},
		"review unread": {func(f *Facts) { f.Reviews = ReviewsUnread }, model.PullGroupReadyRed},
	} {
		f := inReview()
		tt.change(&f)
		f.CI, f.HeadCreated, f.HeadFinished = CIRunning, now-hour, now-hour
		assert.NotEqual(t, tt.want, classifyAt(f, now).Group, name)
		f.FailingAt = now - 60
		v := classifyAt(f, now)
		assert.Equal(t, []any{tt.want, model.PullRoleAuthor, now - 60}, []any{v.Group, v.Role, v.Since}, name)
		assert.Contains(t, v.Also, model.PullTagCIRunning, name)
		assert.Empty(t, v.Tasks, name)

		f.CI, f.HeadFinished = CIRed, now-10
		ended := classifyAt(f, now)
		assert.NotContains(t, ended.Also, model.PullTagCIRunning, name)
		ended.Also, v.Also = nil, nil
		assert.Equal(t, v, ended, name)

		f.CI, f.Stale = CIRunning, true
		assert.NotEqual(t, tt.want, classifyAt(f, now).Group, "%s, of an older head", name)
	}
}

// A pipeline just made is under way, not missing.
func TestCreatedIsUnderWay(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.CI = CIOf(model.StatusCreated)
	assert.Equal(t, model.PullGroupAwaitingReview, classifyAt(f, now).Group)
}

func TestThresholds(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		change func(*Facts)
		from   int64
		after  time.Duration
		before model.PullGroup
		then   model.PullGroup
	}{
		"requested reviewers are silent": {
			func(*Facts) {}, now - hour, SilentAfter, model.PullGroupAwaitingReview, model.PullGroupReviewersSilent,
		},
		"asked before the last move of the author": {
			func(f *Facts) { f.Reviewers[0].RequestedAt = now - day }, now - hour, SilentAfter, model.PullGroupAwaitingReview, model.PullGroupReviewersSilent,
		},
		"asked when it was made ready": {
			func(f *Facts) { f.Reviewers[0].RequestedAt, f.ReadySince = 0, now-7 }, now - 7, SilentAfter, model.PullGroupAwaitingReview, model.PullGroupReviewersSilent,
		},
		"asked at a time not known": {
			func(f *Facts) { f.Reviewers[0].RequestedAt, f.LastAuthor = 0, now-60 }, now - 60, SilentAfter, model.PullGroupAwaitingReview, model.PullGroupReviewersSilent,
		},
		"the last asked counts": {
			func(f *Facts) {
				f.Reviewers = append(f.Reviewers, Reviewer{Login: "r2", Requested: true, RequestedAt: now - 60})
			}, now - 60, SilentAfter, model.PullGroupAwaitingReview, model.PullGroupReviewersSilent,
		},
		"parked": {
			func(f *Facts) { f.DNM = true }, now - hour, DormantAfter, model.PullGroupDNM, model.PullGroupDormant,
		},
		"nobody asked": {
			func(f *Facts) { f.Reviewers = nil }, now - hour, DormantAfter, model.PullGroupNoReviewer, model.PullGroupDormant,
		},
		"a draft": {
			func(f *Facts) { f.Draft = true }, now - hour/2, DormantAfter, model.PullGroupDraftGreen, model.PullGroupDormant,
		},
		"the author moves in the future": {
			func(f *Facts) { f.Reviewers, f.LastAuthor = nil, now+hour }, now + hour, DormantAfter, model.PullGroupNoReviewer, model.PullGroupDormant,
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

// The author has the move from when the reviewers fell silent.
func TestSilentThenDormant(t *testing.T) {
	t.Parallel()
	f := inReview()
	silent := classifyAt(f, now).FlipAt
	assert.Equal(t, now-hour+2*day+1, silent)
	v := classifyAt(f, silent)
	assert.Equal(t, model.PullGroupReviewersSilent, v.Group)
	assert.Equal(t, silent+14*day+1, v.FlipAt)
	assert.Equal(t, model.PullGroupReviewersSilent, classifyAt(f, v.FlipAt-1).Group)
	v = classifyAt(f, v.FlipAt)
	assert.Equal(t, model.PullGroupDormant, v.Group)
	assert.Equal(t, silent, v.Since)
	assert.Zero(t, v.FlipAt)
}

// Without a time it is not claimed that anybody is silent.
func TestAskedSinceNobodyKnowsWhen(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Activity = Activity{Reviewers: []Reviewer{{Login: "r1", Requested: true}}}
	f.Updated = 0
	v := classifyAt(f, now)
	assert.Equal(t, model.PullGroupAwaitingReview, v.Group)
	assert.Zero(t, v.Since)
	assert.Zero(t, v.FlipAt)
}

// Nobody is told to merge what the forge may not let them.
func TestUnknownMergeStateWaits(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviewers = []Reviewer{{Login: "r1", State: model.PullReviewApproved, ReviewedAt: now, StateAt: now}}
	assert.Equal(t, model.PullGroupApprovedMerge, classifyAt(f, now).Group)
	for _, state := range []model.PullMergeState{"", model.PullMergeStateUnknown, "unheard"} {
		f.MergeState = state
		assert.Equal(t, model.PullGroupInProgress, classifyAt(f, now).Group, state)
	}
}

// A forge that tells nothing of reviews leaves CI and the base to judge by.
func TestReviewsUnsupported(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		change func(*Facts)
		want   model.PullGroup
	}{
		"green":        {func(*Facts) {}, model.PullGroupCIOnly},
		"running":      {func(f *Facts) { f.CI = CIRunning }, model.PullGroupInProgress},
		"red":          {func(f *Facts) { f.CI = CIRed }, model.PullGroupReadyRed},
		"no pipeline":  {func(f *Facts) { f.CI = CINone }, model.PullGroupNoCI},
		"conflicts":    {func(f *Facts) { f.Mergeable = model.PullMergeableNo }, model.PullGroupConflicts},
		"base gone":    {func(f *Facts) { f.BaseGone = true }, model.PullGroupRetarget},
		"draft":        {func(f *Facts) { f.Draft = true }, model.PullGroupDraftGreen},
		"do not merge": {func(f *Facts) { f.DNM = true }, model.PullGroupDNM},
	} {
		f := inReview()
		f.Reviews, f.LastAuthor = ReviewsUnsupported, now-30*day // which does not count
		tt.change(&f)
		v := classifyAt(f, now)
		assert.Equal(t, tt.want, v.Group, name)
		assert.Empty(t, v.Tasks, name)
		want := model.PullOrphan("")
		if v.Group == model.PullGroupDNM {
			want = model.PullOrphanParked // nobody falls asleep there
		}
		assert.Equal(t, want, v.Orphan, name)
		assert.Zero(t, v.FlipAt, name)
	}
}

// What only the author can end is nobody's move where they never will.
func TestNobodyEndsIt(t *testing.T) {
	t.Parallel()
	for reviews, groups := range map[model.PullReviews][]model.PullGroup{
		ReviewsRead: {model.PullGroupDNM}, ReviewsUnread: {model.PullGroupDNM},
		ReviewsUnsupported: {model.PullGroupDNM, model.PullGroupCIOnly},
	} {
		for _, group := range groups {
			f := inReview()
			f.Reviews, f.DNM = reviews, group == model.PullGroupDNM
			f.AuthorBot = true
			v := classifyAt(f, now)
			assert.Equal(t, []any{group, model.PullOrphanBotAuthor}, []any{v.Group, v.Orphan}, reviews)
			f.Author, f.AuthorBot = "", false
			assert.Equal(t, model.PullOrphanNoAuthor, classifyAt(f, now).Orphan, "%s %s", reviews, group)
			f.Author = "author"
			assert.Equal(t, reviews == ReviewsUnsupported && f.DNM, classifyAt(f, now).Orphan == model.PullOrphanParked, "%s %s", reviews, group)
		}
	}
}

// Of a pipeline of an older head only that it is one is told.
func TestStalePipelineHasNoVerdict(t *testing.T) {
	t.Parallel()
	for _, ci := range []CI{CIGreen, CIRed, CIRunning, CIBlocked} {
		f := inReview()
		f.CI, f.Stale, f.MainRed, f.MainOwner = ci, true, true, "merger"
		assert.Equal(t, model.PullGroupNoCI, classifyAt(f, now).Group, ci)
		f.Draft = true
		assert.Equal(t, model.PullGroupDraftNoCI, classifyAt(f, now).Group, ci)
	}
}

func TestNoFacts(t *testing.T) {
	t.Parallel()
	assert.Equal(t, Verdict{Group: model.PullGroupNoCI, Role: model.PullRoleAuthor, Orphan: model.PullOrphanNoAuthor}, Classify(Facts{}, time.Time{}))
	assert.Equal(t, Verdict{Group: model.PullGroupReviewsUnread, Role: model.PullRoleNone}, classifyAt(Facts{CI: CIGreen}, now))
}

// Of a review that is not read, nothing counts, whatever is given.
func TestReviewNotRead(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviews, f.LastAuthor, f.OpenThreads = ReviewsUnread, now-20*day, 3
	f.Reviewers[0].UnansweredSince = now
	assert.Equal(t, Verdict{Group: model.PullGroupReviewsUnread, Role: model.PullRoleNone, Since: f.Updated}, classifyAt(f, now))
}

func TestAuthorAsReviewer(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviewers = []Reviewer{{Login: "author", Requested: true, State: model.PullReviewApproved, ReviewedAt: now}}
	v := classifyAt(f, now)
	assert.Equal(t, model.PullGroupNoReviewer, v.Group, "an approval of one's own is none")
	assert.Empty(t, v.Tasks)
}

func TestDeletedReviewer(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviewers = []Reviewer{{Requested: true}, {State: model.PullReviewChangesRequested, ReviewedAt: now, StateAt: now}}
	assert.Equal(t, model.PullGroupNoReviewer, classifyAt(f, now).Group, "who is gone owes nothing")
}

func TestDeletedAuthor(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Author = ""
	assert.Empty(t, classifyAt(f, now).Orphan, "the reviewer has the move")
	f.Reviewers = nil
	v := classifyAt(f, now)
	assert.Equal(t, model.PullOrphanNoAuthor, v.Orphan)
	assert.Empty(t, v.Movers)
}

func TestReviewerTasks(t *testing.T) {
	t.Parallel()
	push := now - hour
	tests := map[string]struct {
		reviewer Reviewer
		change   func(*Facts)
		want     model.PullTaskKind
	}{
		"asked":                       {Reviewer{Requested: true}, nil, model.PullTaskReview},
		"asked, not to be merged":     {Reviewer{Requested: true}, func(f *Facts) { f.DNM = true }, model.PullTaskReview},
		"asked, red as main is":       {Reviewer{Requested: true}, func(f *Facts) { f.CI, f.MainRed, f.MainOwner = CIRed, true, "m" }, model.PullTaskReview},
		"asked, red":                  {Reviewer{Requested: true}, func(f *Facts) { f.CI = CIRed }, ""},
		"asked, parked and red":       {Reviewer{Requested: true}, func(f *Facts) { f.CI, f.DNM = CIRed, true }, ""},
		"asked, parked, conflicts":    {Reviewer{Requested: true}, func(f *Facts) { f.Mergeable, f.DNM = model.PullMergeableNo, true }, ""},
		"asked, a draft":              {Reviewer{Requested: true}, func(f *Facts) { f.Draft = true }, ""},
		"commented before the push":   {Reviewer{State: model.PullReviewCommented, ReviewedAt: push - 1}, nil, model.PullTaskReReview},
		"dismissed after the push":    {Reviewer{State: model.PullReviewDismissed, ReviewedAt: push + 1}, nil, model.PullTaskReReview},
		"approved before the push":    {Reviewer{State: model.PullReviewApproved, ReviewedAt: push - 1}, nil, ""},
		"approved before, asked anew": {Reviewer{State: model.PullReviewApproved, ReviewedAt: push - 1, Requested: true}, nil, model.PullTaskReReview},
		"approved after, still asked": {Reviewer{State: model.PullReviewApproved, ReviewedAt: push, Requested: true}, nil, ""},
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
			var got model.PullTaskKind
			if tasks := classifyAt(f, now).Tasks; len(tasks) > 0 {
				got = tasks[0].Kind
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestChangesRequestedUntilTheAuthorMoves(t *testing.T) {
	t.Parallel()
	asked := now - 60
	for answered, want := range map[int64]model.PullGroup{
		asked - 1: model.PullGroupAwaitingAuthor, asked: model.PullGroupAwaitingAuthor, asked + 1: model.PullGroupAwaitingReview,
	} {
		f := inReview()
		f.Activity, _ = fold(Review{Author: "author", Events: []Event{
			{Kind: EventPush, At: now - hour, Actor: author},
			{Kind: EventReview, At: asked, Actor: reviewer, State: model.PullReviewChangesRequested},
			{Kind: EventComment, At: answered, Actor: author, Body: "done"},
		}})
		v := classifyAt(f, now)
		assert.Equal(t, want, v.Group, answered-asked)
		if want == model.PullGroupAwaitingReview {
			assert.Equal(t, []Task{{Login: "r1", Kind: model.PullTaskReReview, Since: answered}}, v.Tasks)
		}
	}
}

// Another review is owed since the push if the last request was met before it.
func TestReviewOwedSinceThePush(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.Reviewers[0] = Reviewer{
		Login: "r1", Requested: true, RequestedAt: now - 3*day, State: model.PullReviewApproved, StateAt: now - 2*day, ReviewedAt: now - 2*day,
	}
	assert.Equal(t, []Task{{Login: "r1", Kind: model.PullTaskReReview, Since: now - hour}}, classifyAt(f, now).Tasks)
}

// The tag tells what the group does where the group is of CI.
func TestDormantTag(t *testing.T) {
	t.Parallel()
	f := inReview()
	f.CI, f.HeadFinished, f.LastPush, f.LastAuthor = CIRed, now-day, now-20*day, now-20*day
	v := classifyAt(f, now)
	assert.Empty(t, v.Also, "red since yesterday")
	assert.Equal(t, now-day+14*day+1, v.FlipAt)
	v = classifyAt(f, v.FlipAt)
	assert.Equal(t, model.PullGroupReadyRed, v.Group)
	assert.Equal(t, []model.PullTag{model.PullTagDormant}, v.Also)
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
