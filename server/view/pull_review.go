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

package view

import (
	"cmp"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// PullReviewView is what the forge tells of a pull request beside its CI:
// nothing where a forge does not tell, or was not asked yet.
type PullReviewView struct {
	// Reviews is of an open one whether its reviews are known: read, unread
	// when they will be read, or unsupported when its forge does not tell of
	// them.
	Reviews string `json:"reviews,omitempty"`
	// Reviewers are who was asked for a review or gave one, neither bots nor
	// the author: who requests changes first, then who approved, who only
	// commented, who has yet to review, and the teams.
	Reviewers []PullReviewer `json:"reviewers,omitempty"`
	// ReviewsReadAt is when the forge last told Reviewers and ThreadsOpen, up to
	// a day ago when nothing told of a change since; empty when they are not
	// known. Whether it merges is asked apart. A new one alone does not change an
	// ETag.
	ReviewsReadAt string `json:"reviews_read_at,omitempty"`
	// ThreadsOpen are the threads on its code that are not resolved, the last
	// word not the author's; absent when they are not known.
	ThreadsOpen *int `json:"threads_open,omitempty"`
	// Mergeable is yes or no, unknown while the forge computes whether it merges
	// into its base without conflicts, as after a push to either.
	Mergeable string `json:"mergeable,omitempty"`
	// MergeState is whether the forge lets it be merged: ready, behind when it
	// has to have the newest commits of the base, blocked by a rule of the base,
	// conflicts, or unknown.
	MergeState string `json:"merge_state,omitempty"`
	// ConflictSince is since when it conflicts with its base. It is told until it
	// is known not to: also while Mergeable is unknown.
	ConflictSince string `json:"conflict_since,omitempty"`
	// BehindSince is since when it has to have the newest commits of its base to
	// be merged, told as ConflictSince is.
	BehindSince string `json:"behind_since,omitempty"`
	// ReviewsStale: what is told here is as it was a while ago, though it changed
	// or may have.
	ReviewsStale bool `json:"reviews_stale,omitempty"`
}

// PullReviewer is a reviewer of a pull request.
type PullReviewer struct {
	// Login is the forge's; the full name of a team.
	Login  string `json:"login"`
	Avatar string `json:"avatar,omitempty"`
	Team   bool   `json:"team"`
	// Requested: a review of theirs is asked for now, also one more.
	Requested bool `json:"requested"`
	// State is their verdict: approved, changes_requested, commented or
	// dismissed; none before they gave one.
	State string `json:"state,omitempty"`
	// ReviewedAt is when they gave it.
	ReviewedAt string `json:"reviewed_at,omitempty"`
	// Task is what they owe while it is open: review, their first, or re_review,
	// another; none when they owe none. It is told also while the move is
	// another's, but not while a review can not be given yet, as of a draft or
	// with a red CI. A team owes none.
	Task string `json:"task,omitempty"`
	// TaskSince is since when they owe it.
	TaskSince string `json:"task_since,omitempty"`
} //	@name	PullReviewer

// reviewerOrder is the order of the reviewers by their verdicts.
var reviewerOrder = []model.PullReviewState{
	model.PullReviewChangesRequested, model.PullReviewApproved, model.PullReviewCommented, model.PullReviewDismissed, "",
}

func newPullReviewView(pr *model.Pull) PullReviewView {
	var v PullReviewView
	// unknown also of a forge that never tells, a push to its base sets that:
	// only what one told says it does
	told := pr.ReviewOf != 0 || pr.Mergeable == model.PullMergeableYes || pr.Mergeable == model.PullMergeableNo ||
		pr.ConflictSince != 0 || pr.BehindSince != 0
	if pr.State == model.PullOpen && told {
		v.Mergeable, v.MergeState = string(pr.Mergeable), string(pr.MergeState)
		v.ConflictSince, v.BehindSince = TimeAt(pr.ConflictSince), TimeAt(pr.BehindSince)
	}
	if pr.State == model.PullOpen {
		v.Reviews = string(pr.Reviews)
	}
	if pr.ReviewOf == 0 {
		return v
	}
	v.ReviewsReadAt, v.ThreadsOpen = TimeAt(pr.ReviewReadAt), &pr.OpenThreads
	for _, r := range pr.Reviewers {
		if !r.Requested && r.State == "" {
			continue // only has a question
		}
		reviewer := PullReviewer{
			Login: r.Login, Avatar: r.Avatar, Team: r.Team, Requested: r.Requested, State: string(r.State), ReviewedAt: TimeAt(r.StateAt),
		}
		if i := slices.IndexFunc(pr.Tasks, func(t model.PullTask) bool { return t.Login == r.Login }); i >= 0 && pr.State == model.PullOpen {
			reviewer.Task, reviewer.TaskSince = string(pr.Tasks[i].Kind), TimeAt(pr.Tasks[i].Since)
		}
		v.Reviewers = append(v.Reviewers, reviewer)
	}
	slices.SortStableFunc(v.Reviewers, func(a, b PullReviewer) int {
		if a.Team != b.Team {
			if a.Team {
				return 1
			}
			return -1
		}
		place := func(r PullReviewer) int { return slices.Index(reviewerOrder, model.PullReviewState(r.State)) }
		return cmp.Compare(place(a), place(b))
	})
	return v
}
