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

package model

// What an open pull request waits for, as the verdict on it keeps it. The
// rules that tell it are in server/pulls.

// PullGroup is what an open pull request waits for. Each is in one group.
type PullGroup string

const (
	// PullGroupMainRed: CI is red only on what the default branch fails too.
	PullGroupMainRed PullGroup = "main_red"
	// PullGroupDraftRed: a draft whose CI is red, or runs and will be.
	PullGroupDraftRed PullGroup = "draft_red"
	// PullGroupReadyRed: CI is red, or runs and will be.
	PullGroupReadyRed PullGroup = "ready_red"
	// PullGroupCIBlocked: the pipeline waits for an approval.
	PullGroupCIBlocked PullGroup = "ci_blocked"
	// PullGroupNoCI: CI has no verdict on the head commit. One for which none is
	// expected is in the group of its review, see PullTagNoCI.
	PullGroupNoCI PullGroup = "no_ci"
	// PullGroupDraftGreen: a draft whose CI is green.
	PullGroupDraftGreen PullGroup = "draft_green"
	// PullGroupDraftNoCI: a draft on whose head commit CI has no verdict.
	PullGroupDraftNoCI PullGroup = "draft_no_ci"
	// PullGroupDormant: the author has had the move for two weeks.
	PullGroupDormant PullGroup = "dormant"
	// PullGroupDNM: marked as not to be merged.
	PullGroupDNM PullGroup = "dnm"
	// PullGroupReviewsUnread: its reviews are not read yet.
	PullGroupReviewsUnread PullGroup = "reviews_unread"
	// PullGroupRetarget: the branch it is stacked on is gone.
	PullGroupRetarget PullGroup = "retarget"
	// PullGroupConflicts: it conflicts with its base.
	PullGroupConflicts PullGroup = "conflicts"
	// PullGroupCIOnly: CI is green, and the forge tells nothing of reviews.
	PullGroupCIOnly PullGroup = "ci_only"
	// PullGroupApprovedBehind: approved, but behind its base. This and the next
	// two are also those of one that needs no approval, see PullTurn.Unreviewed.
	PullGroupApprovedBehind PullGroup = "approved_behind"
	// PullGroupApprovedMerge: approved, green and mergeable.
	PullGroupApprovedMerge PullGroup = "approved_merge"
	// PullGroupApprovedBlocked: approved and green, but the forge wants more.
	PullGroupApprovedBlocked PullGroup = "approved_blocked"
	// PullGroupAwaitingAuthor: the reviewers wait for an answer.
	PullGroupAwaitingAuthor PullGroup = "awaiting_author"
	// PullGroupNoReviewer: nobody was asked for a review.
	PullGroupNoReviewer PullGroup = "no_reviewer"
	// PullGroupReviewersSilent: no requested reviewer answered for two days.
	PullGroupReviewersSilent PullGroup = "reviewers_silent"
	// PullGroupAwaitingReview: a reviewer is to review.
	PullGroupAwaitingReview PullGroup = "awaiting_review"
	// PullGroupInProgress: CI runs, or the forge computes whether it merges.
	PullGroupInProgress PullGroup = "in_progress"
)

// PullRole is who has the move.
type PullRole string

const (
	PullRoleAuthor   PullRole = "author"
	PullRoleReviewer PullRole = "reviewer"
	// PullRoleAdmin is who may approve pipelines.
	PullRoleAdmin PullRole = "admin"
	// PullRoleMainOwner is who has to repair the default branch.
	PullRoleMainOwner PullRole = "main_owner"
	// PullRoleNone: nobody's, it is parked or passes by itself.
	PullRoleNone PullRole = "none"
)

// PullTag is an obstacle the group of a pull request does not tell of. The
// tags no_ci, no_reviewer, conflicts and dormant say what the groups of that name
// do, do_not_merge what dnm does; a pull request has never both.
type PullTag string

const (
	PullTagOpenThreads PullTag = "open_threads"
	PullTagConflicts   PullTag = "conflicts"
	PullTagBehind      PullTag = "behind"
	// PullTagCIOutdated: the last pipeline ran on an older head.
	PullTagCIOutdated PullTag = "ci_outdated"
	// PullTagNoCI: no pipeline ran for it, and none is waited for any more.
	PullTagNoCI       PullTag = "no_ci"
	PullTagNoReviewer PullTag = "no_reviewer"
	PullTagBaseGone   PullTag = "base_gone"
	PullTagDormant    PullTag = "dormant"
	// PullTagDoNotMerge: its title says not to merge it, though something else has
	// the first word, as a red CI.
	PullTagDoNotMerge PullTag = "do_not_merge"
	// PullTagCIRunning: CI is red already while the head pipeline still runs. More
	// may fail; what failed can be restarted now.
	PullTagCIRunning PullTag = "ci_running"
)

// PullTaskKind is what a reviewer owes.
type PullTaskKind string

const (
	// PullTaskReview: asked, and has not reviewed yet.
	PullTaskReview PullTaskKind = "review"
	// PullTaskReReview: the author moved since their review, asked for
	// another, or it gave no verdict.
	PullTaskReReview PullTaskKind = "re_review"
)

// PullReviews is whether the reviews of a pull request are known.
type PullReviews string

const (
	// PullReviewsUnread: they will be read.
	PullReviewsUnread PullReviews = "unread"
	PullReviewsRead   PullReviews = "read"
	// PullReviewsUnsupported: its forge does not tell of them.
	PullReviewsUnsupported PullReviews = "unsupported"
)

// PullReviewState is the verdict of a reviewer.
type PullReviewState string

const (
	PullReviewApproved         PullReviewState = "approved"
	PullReviewChangesRequested PullReviewState = "changes_requested"
	PullReviewCommented        PullReviewState = "commented"
	PullReviewDismissed        PullReviewState = "dismissed"
)

// PullMergeable is whether a pull request merges into its base without
// conflicts.
type PullMergeable string

const (
	// PullMergeableUnknown: the forge is computing it.
	PullMergeableUnknown PullMergeable = "unknown"
	PullMergeableYes     PullMergeable = "yes"
	PullMergeableNo      PullMergeable = "no"
)

// PullMergeState is whether the forge lets a pull request be merged. It
// tells nothing while PullMergeable is unknown.
type PullMergeState string

const (
	PullMergeStateUnknown PullMergeState = "unknown"
	// PullMergeStateReady: it can be merged now.
	PullMergeStateReady PullMergeState = "ready"
	// PullMergeStateBehind: it lacks commits of the base, and has to have
	// them.
	PullMergeStateBehind PullMergeState = "behind"
	// PullMergeStateBlocked: a rule of the base branch is not met.
	PullMergeStateBlocked PullMergeState = "blocked"
	// PullMergeStateConflicts: it conflicts with its base.
	PullMergeStateConflicts PullMergeState = "conflicts"
)

// PullOrphan is why nobody will ever move a pull request.
type PullOrphan string

const (
	// PullOrphanNoAuthor: the account of the author is deleted.
	PullOrphanNoAuthor PullOrphan = "no_author"
	// PullOrphanBotAuthor: the author is a bot, which answers nobody.
	PullOrphanBotAuthor PullOrphan = "bot_author"
	// PullOrphanNoMainOwner: nobody is told to repair the default branch.
	PullOrphanNoMainOwner PullOrphan = "no_main_owner"
	// PullOrphanNoReviewer: it waits for a review nobody owes.
	PullOrphanNoReviewer PullOrphan = "no_reviewer"
	// PullOrphanParked: it is parked, and nothing tells since when.
	PullOrphanParked PullOrphan = "parked"
)

// PullOrphans are all reasons.
func PullOrphans() []PullOrphan {
	return []PullOrphan{PullOrphanNoAuthor, PullOrphanBotAuthor, PullOrphanNoMainOwner, PullOrphanNoReviewer, PullOrphanParked}
}
