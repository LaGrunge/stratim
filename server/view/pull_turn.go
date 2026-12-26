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
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
)

// PullTurnView is what an open pull request waits for: nothing of another, nor
// before that is first told.
type PullTurnView struct {
	// Group is what it waits for, each in one: main_red, draft_red, ready_red,
	// ci_blocked, no_ci, draft_green, draft_no_ci, dormant, dnm,
	// reviews_unread, retarget, conflicts, ci_only, approved_behind, approved_merge,
	// approved_blocked, awaiting_author, no_reviewer, reviewers_silent,
	// awaiting_review or in_progress. More may come.
	Group string `json:"group,omitempty"`
	// MoverRole is who has the move: author, reviewer, admin (who may approve
	// pipelines), main_owner (who is to repair the default branch), or none
	// when it passes by itself or is parked.
	MoverRole string `json:"mover_role,omitempty"`
	// Movers are the logins of those who have the move: none of admin and none,
	// nor when Orphan is told.
	Movers []string `json:"movers,omitempty"`
	// WaitingSince is since when it waits for that, of those who have the move
	// now: not since before it became theirs, nor before it was last reopened.
	WaitingSince string `json:"waiting_since,omitempty"`
	// Also are the other obstacles: open_threads, conflicts, behind,
	// ci_outdated (the last pipeline ran on an older head), no_ci (none ran, and
	// none is waited for any more), no_reviewer, base_gone, dormant, do_not_merge (its
	// title says so, whatever its CI; the group dnm tells it alone), ci_running
	// (the head pipeline still runs: more may fail, and what failed can be
	// restarted now).
	Also []string `json:"also,omitempty"`
	// Orphan is why nobody will ever move it: no_author, bot_author,
	// no_main_owner, no_reviewer or parked.
	Orphan string `json:"orphan,omitempty"`
	// Unreviewed: it is in approved_behind, approved_merge or approved_blocked
	// though nobody approved it: its repo requires no review, and nobody was
	// asked for one.
	Unreviewed bool `json:"unreviewed,omitempty"`
	// Unanswered are those whose word the author has yet to answer, the one who
	// waits the longest first: reviewers, and who only has a question.
	Unanswered []PullUnanswered `json:"unanswered,omitempty"`
}

// PullUnanswered is somebody who waits for an answer of the author.
type PullUnanswered struct {
	Login  string `json:"login"`
	Avatar string `json:"avatar,omitempty"`
	// Since is when they said the first word not answered.
	Since string `json:"since"`
} //	@name	PullUnanswered

func newPullTurnView(pr *model.Pull) PullTurnView {
	if pr.State != model.PullOpen {
		return PullTurnView{}
	}
	v := PullTurnView{
		Group: string(pr.Group), MoverRole: string(pr.MoverRole), Movers: pr.Movers,
		WaitingSince: TimeAt(pr.WaitingSince), Orphan: string(pr.Orphan), Unreviewed: pr.Unreviewed,
	}
	for _, tag := range pr.Also {
		v.Also = append(v.Also, string(tag))
	}
	for _, r := range pulls.Unanswered(pr) {
		v.Unanswered = append(v.Unanswered, PullUnanswered{Login: r.Login, Avatar: r.Avatar, Since: TimeAt(r.UnansweredSince)})
	}
	return v
}

// loginOf is a forge login as asked for: also as @login.
func loginOf(asked string) string {
	return strings.TrimPrefix(strings.TrimSpace(asked), "@")
}

// concerns tells whether an open pull request is of the person with the login:
// theirs, theirs to move, or one they owe a review or await an answer in.
func concerns(pr *model.Pull, login string) bool {
	is := func(other string) bool { return strings.EqualFold(login, other) }
	return is(pr.Author) || slices.ContainsFunc(pr.Movers, is) ||
		slices.ContainsFunc(pr.Tasks, func(t model.PullTask) bool { return is(t.Login) }) ||
		slices.ContainsFunc(pulls.Unanswered(pr), func(r model.PullReviewer) bool { return is(r.Login) })
}
