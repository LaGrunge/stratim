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

import "cmp"

// PullState is the state of a pull request on its forge.
type PullState string

const (
	PullOpen   PullState = "open"
	PullClosed PullState = "closed"
	PullMerged PullState = "merged"
)

// Pull is a pull request of a repo as its forge last told it, kept after it
// ended. Times are unix seconds, 0 when not told.
type Pull struct {
	ID     int64     `xorm:"pk autoincr 'id'"`
	RepoID int64     `xorm:"NOT NULL UNIQUE(pull_number) INDEX(pull_state) INDEX(pull_closed) 'repo_id'"`
	Number int64     `xorm:"NOT NULL UNIQUE(pull_number) 'number'"`
	State  PullState `xorm:"NOT NULL VARCHAR(10) INDEX(pull_state) INDEX(pull_flip) 'state'"`
	Title  string    `xorm:"TEXT 'title'"`
	// Author is the forge login of who opened it; AuthorAvatar the URL of
	// their picture.
	Author       string `xorm:"VARCHAR(255) 'author'"`
	AuthorAvatar string `xorm:"TEXT 'author_avatar'"`
	Draft        bool   `xorm:"'draft'"`
	// URL is its page on the forge.
	URL string `xorm:"TEXT 'url'"`
	// HeadSHA is the sha of the newest commit of HeadRef, its source branch;
	// BaseRef is its target branch.
	HeadSHA string `xorm:"VARCHAR(255) 'head_sha'"`
	HeadRef string `xorm:"TEXT 'head_ref'"`
	BaseRef string `xorm:"TEXT 'base_ref'"`
	// FromFork: HeadRef is a branch of another repo.
	FromFork bool `xorm:"NOT NULL DEFAULT false 'from_fork'"`
	// CreatedAt, ForgeUpdatedAt, ClosedAt and MergedAt are of the forge's
	// clock; ClosedAt is told of one merged too. What the forge tells of an
	// older ForgeUpdatedAt is not taken.
	CreatedAt      int64 `xorm:"'created_at'"`
	ForgeUpdatedAt int64 `xorm:"'forge_updated_at'"`
	ClosedAt       int64 `xorm:"INDEX(pull_closed) 'closed_at'"`
	MergedAt       int64 `xorm:"'merged_at'"`
	// LastPushAt and LastAuthorAt are when it was last pushed to and when its
	// author last did anything, by the forge's clock: a push is of when the
	// forge told of it, so no earlier than it was, and until one is seen both
	// are when it was opened.
	LastPushAt   int64 `xorm:"NOT NULL DEFAULT 0 'last_push_at'"`
	LastAuthorAt int64 `xorm:"NOT NULL DEFAULT 0 'last_author_at'"`
	// Mergeable and MergeState are told together, and of this head and base: a
	// push to either makes both unknown.
	Mergeable  PullMergeable  `xorm:"NOT NULL VARCHAR(20) DEFAULT 'unknown' 'mergeable'"`
	MergeState PullMergeState `xorm:"NOT NULL VARCHAR(20) DEFAULT 'unknown' 'merge_state'"`
	// MergeResetAt is since when, by the server's clock, that is unknown: of a
	// push or of when the forge first told it computes it; 0 when it is known.
	MergeResetAt int64 `xorm:"NOT NULL DEFAULT 0 'merge_reset_at'"`
	// MergeHeld is, while that is unknown, the MergeState last known of this
	// head: a push to the base seldom changes it. Empty once it was pushed to.
	MergeHeld PullMergeState `xorm:"NOT NULL VARCHAR(20) DEFAULT '' 'merge_held'"`
	// ConflictSince is when it was first seen to conflict with its base, 0 once
	// it is known not to: what is unknown leaves it. BaseGoneSince is when its
	// base was first seen deleted, 0 when it is there. BehindSince is as
	// ConflictSince, of when it was first seen to need the commits of its base.
	ConflictSince int64 `xorm:"NOT NULL DEFAULT 0 'conflict_since'"`
	BehindSince   int64 `xorm:"NOT NULL DEFAULT 0 'behind_since'"`
	BaseGoneSince int64 `xorm:"NOT NULL DEFAULT 0 'base_gone_since'"`
	// HeadPipelineID is the newest pipeline of it on its head, 0 for none,
	// HeadStatus its status and HeadFinishedAt when it finished, else started,
	// else was made, HeadCreatedAt when it was made; Attempts counts those on its
	// head. See FoldHead.
	HeadPipelineID int64       `xorm:"NOT NULL DEFAULT 0 'head_pipeline_id'"`
	HeadStatus     StatusValue `xorm:"NOT NULL VARCHAR(20) DEFAULT '' 'head_status'"`
	HeadFinishedAt int64       `xorm:"NOT NULL DEFAULT 0 'head_finished_at'"`
	HeadCreatedAt  int64       `xorm:"NOT NULL DEFAULT 0 'head_created_at'"`
	Attempts       int         `xorm:"NOT NULL DEFAULT 0 'attempts'"`
	// HeadFailingAt is since when, by the server's clock, that pipeline fails: seen
	// to while it ran, and kept once it ended red; 0 when it does not, or ended
	// before that was seen. See PullAround.Failing.
	HeadFailingAt int64 `xorm:"NOT NULL DEFAULT 0 'head_failing_at'"`
	// HeadStale: no pipeline ran on its head, one did on an older one.
	HeadStale bool `xorm:"NOT NULL DEFAULT false 'head_stale'"`
	// MainOwner is who is to repair the default branch, when CI is red only on
	// what that fails too, else empty. See MainBreak. MainOwnerAt is since when
	// that is so, by the server's clock, 0 when it always was nobody.
	MainOwner   string `xorm:"NOT NULL VARCHAR(255) DEFAULT '' 'main_owner'"`
	MainOwnerAt int64  `xorm:"NOT NULL DEFAULT 0 'main_owner_at'"`
	// AuthorBot: the author is a bot.
	AuthorBot bool `xorm:"NOT NULL DEFAULT false 'author_bot'"`
	// HeadPushedAt is when its head was pushed, by the forge's clock, no earlier
	// than it was; 0 when it had that head before it was first told.
	HeadPushedAt int64 `xorm:"NOT NULL DEFAULT 0 'head_pushed_at'"`
	// Reviewers are who reviews it, with what stands between them and the author,
	// as server/pulls.Fold tells it; then the teams that are asked. ReadySince is
	// when it stopped being a draft, WithdrawnAt when a request for a review was
	// last withdrawn. OpenThreads of its Threads wait for the author.
	Reviewers   []PullReviewer `xorm:"json 'reviewers'"`
	ReadySince  int64          `xorm:"NOT NULL DEFAULT 0 'ready_since'"`
	WithdrawnAt int64          `xorm:"NOT NULL DEFAULT 0 'withdrawn_at'"`
	Threads     int            `xorm:"NOT NULL DEFAULT 0 'threads'"`
	OpenThreads int            `xorm:"NOT NULL DEFAULT 0 'open_threads'"`
	// ReviewOf is the ForgeUpdatedAt its review is of, 0 until it was read.
	// ReviewReadAt is when the forge was asked for it, ReviewAskedAt when a
	// webhook last told that it changed, or it ended, by the server's clock.
	ReviewOf      int64 `xorm:"NOT NULL DEFAULT 0 'review_of'"`
	ReviewReadAt  int64 `xorm:"NOT NULL DEFAULT 0 'review_read_at'"`
	ReviewAskedAt int64 `xorm:"NOT NULL DEFAULT 0 'review_asked_at'"`
	// ReviewFailedAt is since when the forge fails to tell its review, or that it
	// has it, 0 when it does; it is not asked for before ReviewRetryAt then.
	ReviewFailedAt int64 `xorm:"NOT NULL DEFAULT 0 'review_failed_at'"`
	ReviewRetryAt  int64 `xorm:"NOT NULL DEFAULT 0 'review_retry_at'"`
	// ReviewTries is how often it failed to since.
	ReviewTries int `xorm:"NOT NULL DEFAULT 0 'review_tries'"`
	// OpenSince is since when the server keeps it as open, by its own clock.
	OpenSince int64 `xorm:"NOT NULL DEFAULT 0 'open_since'"`
	// ReopenedAt is when it was last opened again, 0 when it never was.
	ReopenedAt int64 `xorm:"NOT NULL DEFAULT 0 'reopened_at'"`
	// History is, of one that ended, what happened to it while it was reviewed,
	// the oldest first, as of its ForgeUpdatedAt HistoryOf: 0 until that was read.
	// Lists do not read it. HistoryVersion is the PullHistoryVersion it was made
	// with. Of one open all are empty: its review is still to come.
	History        []PullHistoryEvent `xorm:"json LONGTEXT 'history'"`
	HistoryOf      int64              `xorm:"NOT NULL DEFAULT 0 'history_of'"`
	HistoryVersion int                `xorm:"NOT NULL DEFAULT 0 'history_version'"`
	// PullTurn is what it waits for while it is open, zero else.
	PullTurn `xorm:"extends"`
	// SyncedAt is when the row was last written of what the forge told.
	SyncedAt int64 `xorm:"'synced_at'"`
	// UnlistedAt is, of one open that the last list of the open ones left
	// out, when the forge last told of it; 0 for the others.
	UnlistedAt int64 `xorm:"NOT NULL DEFAULT 0 'unlisted_at'"`
	// Rev counts the writes of the row, 0 for one not stored yet.
	Rev int64 `xorm:"NOT NULL DEFAULT 0 'rev'"`
}

// TableName returns the database table name for xorm.
func (Pull) TableName() string {
	return "pulls"
}

// ByBot tells whether its author is a bot, also before its forge told so.
func (p *Pull) ByBot() bool { return p.AuthorBot || IsBot(p.Author) }

// HistoryUnread tells whether it ended and its History is not known as its forge
// last told of it.
func (p *Pull) HistoryUnread() bool {
	return p.State != PullOpen && (p.HistoryOf < p.ForgeUpdatedAt || p.HistoryVersion < PullHistoryVersion)
}

// FoldHead takes the newest pipeline on its head, nil for none, and how many
// ran there. It tells whether that is new. That the head fails holds for a restart
// of a part of it only: that may have taken over what fails.
func (p *Pull) FoldHead(head *Pipeline, attempts int) bool {
	was := *p
	p.HeadPipelineID, p.HeadStatus, p.HeadFinishedAt, p.HeadCreatedAt, p.Attempts = 0, "", 0, 0, 0
	if head != nil {
		p.HeadPipelineID, p.HeadStatus, p.HeadCreatedAt, p.Attempts = head.ID, head.Status, head.Created, attempts
		p.HeadFinishedAt = cmp.Or(head.Finished, head.Started, head.Created)
	}
	if head == nil || head.ID != was.HeadPipelineID && !head.PartialRestart {
		p.HeadFailingAt = 0
	}
	return p.HeadPipelineID != was.HeadPipelineID || p.HeadStatus != was.HeadStatus ||
		p.HeadFinishedAt != was.HeadFinishedAt || p.HeadCreatedAt != was.HeadCreatedAt || p.Attempts != was.Attempts ||
		p.HeadFailingAt != was.HeadFailingAt
}

// HeadRuns tells whether it is open and its head pipeline runs, or waits to.
func (p *Pull) HeadRuns() bool {
	return p.State == PullOpen && (p.HeadStatus == StatusCreated || p.HeadStatus == StatusPending || p.HeadStatus == StatusRunning)
}

// PullSync tells how far the pull requests of a repo follow its forge. Times
// are unix seconds.
type PullSync struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	// SeededAt is when its open pull requests were first read whole; 0 until
	// then. ListSyncedAt is when they last were.
	SeededAt     int64 `xorm:"NOT NULL DEFAULT 0 'seeded_at'"`
	ListSyncedAt int64 `xorm:"NOT NULL DEFAULT 0 'list_synced_at'"`
	// Error is why the last read failed, empty when it did not; ErrorAt is
	// when the reads began to.
	Error   string `xorm:"TEXT 'error'"`
	ErrorAt int64  `xorm:"NOT NULL DEFAULT 0 'error_at'"`
	// DueAt is when they are read next. Asks counts the times they were asked
	// to be read at once: a read that finds it grown is of before the last.
	DueAt int64 `xorm:"NOT NULL DEFAULT 0 'due_at'"`
	Asks  int64 `xorm:"NOT NULL DEFAULT 0 'asks'"`
	// TriedAt is when they were last read or tried to, 0 for never; Calls the
	// calls of the forge that took.
	TriedAt int64 `xorm:"NOT NULL DEFAULT 0 'tried_at'"`
	Calls   int64 `xorm:"NOT NULL DEFAULT 0 'calls'"`
	// Reads counts the reads that began, the number of the last: what an
	// earlier one writes since is refused.
	Reads int64 `xorm:"NOT NULL DEFAULT 0 'read_no'"`
	// ResumedAt is when they were first listed again after they were not for so
	// long that some may have come and gone unseen, 0 when that never was.
	ResumedAt int64 `xorm:"NOT NULL DEFAULT 0 'resumed_at'"`
}

// TableName returns the database table name for xorm.
func (PullSync) TableName() string {
	return "pull_syncs"
}

// PullAsk is a pull request a webhook told of, to be asked for by its number
// unless the next list of the open ones has it.
type PullAsk struct {
	ID     int64 `xorm:"pk autoincr 'id'"`
	RepoID int64 `xorm:"NOT NULL UNIQUE(pull_ask) 'repo_id'"`
	Number int64 `xorm:"NOT NULL UNIQUE(pull_ask) 'number'"`
	// Asks counts the webhooks; AskedAt is when the last came, unix seconds.
	Asks    int64 `xorm:"NOT NULL DEFAULT 0 'asks'"`
	AskedAt int64 `xorm:"NOT NULL DEFAULT 0 'asked_at'"`
	// Closed tells the webhook told it was closed or merged; UpdatedAt is when
	// it was last updated by then, by the forge's clock, 0 if not told. A forge
	// that tells of it as it was before is asked again.
	Closed    bool  `xorm:"NOT NULL DEFAULT false 'closed'"`
	UpdatedAt int64 `xorm:"NOT NULL DEFAULT 0 'updated_at'"`
}

// TableName returns the database table name for xorm.
func (PullAsk) TableName() string {
	return "pull_asks"
}

// PullLimit is a user with whose token the forge is not asked for the pull
// requests until then, unix seconds: it takes no more calls, or did not answer
// since DownSince. A user is of one forge.
type PullLimit struct {
	UserID int64 `xorm:"pk 'user_id'"`
	Until  int64 `xorm:"NOT NULL DEFAULT 0 'until'"`
	// DownSince is 0 for a forge that answers. One read at a time asks one
	// that does not, the others wait for it.
	DownSince int64 `xorm:"NOT NULL DEFAULT 0 'down_since'"`
	// The calls that tell of reviews have a limit of their own: none is made
	// until ReviewUntil. ReviewLeft of ReviewLimit were left when the forge last
	// told, until ReviewReset.
	ReviewUntil int64 `xorm:"NOT NULL DEFAULT 0 'review_until'"`
	ReviewLimit int64 `xorm:"NOT NULL DEFAULT 0 'review_limit'"`
	ReviewLeft  int64 `xorm:"NOT NULL DEFAULT 0 'review_left'"`
	ReviewReset int64 `xorm:"NOT NULL DEFAULT 0 'review_reset'"`
	// ListLeft of ListLimit were left of the other calls when a list of those that
	// ended last told, until ListReset.
	ListLimit int64 `xorm:"NOT NULL DEFAULT 0 'list_limit'"`
	ListLeft  int64 `xorm:"NOT NULL DEFAULT 0 'list_left'"`
	ListReset int64 `xorm:"NOT NULL DEFAULT 0 'list_reset'"`
	// Of those that ended one read of all repos of the user is made at a time,
	// none before HistoryUntil. HistoryDownSince is since when the forge does not
	// answer them, 0 when it does.
	HistoryUntil     int64 `xorm:"NOT NULL DEFAULT 0 'history_until'"`
	HistoryDownSince int64 `xorm:"NOT NULL DEFAULT 0 'history_down_since'"`
}

// PullBudget is how many calls of one kind a forge told it takes with a token:
// Left of Limit until Reset, unix seconds.
type PullBudget struct {
	Limit, Left, Reset int64
}

// ReviewBudget and ListBudget are those kept.
func (l *PullLimit) ReviewBudget() PullBudget {
	return PullBudget{Limit: l.ReviewLimit, Left: l.ReviewLeft, Reset: l.ReviewReset}
}

func (l *PullLimit) ListBudget() PullBudget {
	return PullBudget{Limit: l.ListLimit, Left: l.ListLeft, Reset: l.ListReset}
}

// TableName returns the database table name for xorm.
func (PullLimit) TableName() string {
	return "pull_limits"
}
