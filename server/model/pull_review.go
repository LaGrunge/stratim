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

// PullReviewer is who was asked to review a pull request, or did, or whose
// word waits for its author. Times are unix seconds, 0 when it never happened.
type PullReviewer struct {
	// Login is the forge's; of a team its full name.
	Login  string `json:"login"`
	Avatar string `json:"avatar,omitempty"`
	// Team: a team is asked, which is nobody's own turn. Only Requested is told
	// of one.
	Team bool `json:"team,omitempty"`
	// Requested: a review of theirs is requested now; RequestedAt is when one
	// last was.
	Requested   bool  `json:"requested,omitempty"`
	RequestedAt int64 `json:"requested_at,omitempty"`
	// WithdrawnAt is when the last request was withdrawn, 0 when it was not.
	WithdrawnAt int64 `json:"withdrawn_at,omitempty"`
	// State is their verdict, empty without one, StateAt the review that gave
	// it, ReviewedAt their last.
	State      PullReviewState `json:"state,omitempty"`
	StateAt    int64           `json:"state_at,omitempty"`
	ReviewedAt int64           `json:"reviewed_at,omitempty"`
	// UnansweredSince is their first word the author has yet to answer,
	// AnsweredAt when the author last answered them.
	UnansweredSince int64 `json:"unanswered_since,omitempty"`
	AnsweredAt      int64 `json:"answered_at,omitempty"`
}

// PullThread is a thread of comments on a line of the code of a pull request.
// What they say is not kept: URL is its page on the forge. Times are unix
// seconds.
type PullThread struct {
	ID     int64 `xorm:"pk autoincr 'id'"`
	RepoID int64 `xorm:"NOT NULL INDEX(pull_thread) 'repo_id'"`
	Number int64 `xorm:"NOT NULL INDEX(pull_thread) 'number'"`
	// ForgeID is the forge's id of it. Not to be a key: ids may differ only by
	// case, which MariaDB compares as equal.
	ForgeID string `xorm:"NOT NULL VARCHAR(255) 'forge_id'"`
	// Path and Line are what it is about; Line is 0 for a file, or once the
	// code is gone.
	Path string `xorm:"TEXT 'path'"`
	Line int64  `xorm:"NOT NULL DEFAULT 0 'line'"`
	URL  string `xorm:"TEXT 'url'"`
	// RootAuthor began it, LastAuthor wrote last, at LastAt.
	RootAuthor string `xorm:"VARCHAR(255) 'root_author'"`
	LastAuthor string `xorm:"VARCHAR(255) 'last_author'"`
	LastAt     int64  `xorm:"NOT NULL DEFAULT 0 'last_at'"`
	Comments   int    `xorm:"NOT NULL DEFAULT 0 'comments'"`
	// Open: it waits for the author, not resolved and the last word another's.
	Open     bool `xorm:"NOT NULL DEFAULT false 'open'"`
	Resolved bool `xorm:"NOT NULL DEFAULT false 'resolved'"`
	// ResolvedAt is when it was first seen resolved, 0 when it was before the
	// thread was first read: the forge does not tell.
	ResolvedAt int64  `xorm:"NOT NULL DEFAULT 0 'resolved_at'"`
	ResolvedBy string `xorm:"VARCHAR(255) 'resolved_by'"`
}

// TableName returns the database table name for xorm.
func (PullThread) TableName() string {
	return "pull_threads"
}

// PullReviewSync tells how the reads of the reviews of the pull requests of a
// repo stand. Times are unix seconds.
type PullReviewSync struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	// DueAt is when they are read next, 0 when nothing is to be read. Asks
	// counts the times they were asked to be: a read that finds it grown leaves
	// them due.
	DueAt int64 `xorm:"NOT NULL DEFAULT 0 'due_at'"`
	Asks  int64 `xorm:"NOT NULL DEFAULT 0 'asks'"`
	// MergesAt is when the forge was last asked which of them merge.
	MergesAt int64 `xorm:"NOT NULL DEFAULT 0 'merges_at'"`
	// Error is why the last read failed, empty when it did not; ErrorAt is
	// when the reads began to.
	Error   string `xorm:"TEXT 'error'"`
	ErrorAt int64  `xorm:"NOT NULL DEFAULT 0 'error_at'"`
	// HookEvents names the events the webhook of the repo was last seen to tell
	// of, as forge.HookUpdater does, empty when it does not tell of all;
	// HookCheckAt is when to look at it again.
	HookEvents  string `xorm:"TEXT 'hook_events'"`
	HookCheckAt int64  `xorm:"NOT NULL DEFAULT 0 'hook_check_at'"`
	// Automation are the logins of people whose token CI reports with.
	Automation []string `xorm:"json 'automation'"`
	// RereadAt: what was read before then is read again, as when one of
	// Automation was found since, or webhooks were missed.
	RereadAt int64 `xorm:"NOT NULL DEFAULT 0 'reread_at'"`
}

// TableName returns the database table name for xorm.
func (PullReviewSync) TableName() string {
	return "pull_review_syncs"
}
