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

// PullHistoryVersion is that of what a History tells: one of an earlier version
// is read again. It grows when more is kept of a pull request.
const PullHistoryVersion = 1

// PullHistoryKind is what an event of the history of a pull request tells.
type PullHistoryKind string

const (
	// PullHistoryForcePush: Who forced a push. Of the others the forge tells no
	// time: the pipelines do.
	PullHistoryForcePush PullHistoryKind = "force_push"
	// PullHistoryReady: it stopped being a draft; PullHistoryDraft: it was made
	// one.
	PullHistoryReady PullHistoryKind = "ready"
	PullHistoryDraft PullHistoryKind = "draft"
	// PullHistoryRequested: a review of Who was asked for;
	// PullHistoryUnrequested: it no longer was.
	PullHistoryRequested   PullHistoryKind = "requested"
	PullHistoryUnrequested PullHistoryKind = "unrequested"
	// PullHistoryReview: Who gave a review of the State. One of the author
	// answers the others.
	PullHistoryReview PullHistoryKind = "review"
	// PullHistoryDismissed: the review of Who, of the State, was dismissed.
	PullHistoryDismissed PullHistoryKind = "dismissed"
	// PullHistoryClosed: Who closed it, also by merging it; PullHistoryReopened:
	// Who opened it again.
	PullHistoryClosed   PullHistoryKind = "closed"
	PullHistoryReopened PullHistoryKind = "reopened"
)

// PullHistoryMax is how many events are kept of a pull request, the last ones.
const PullHistoryMax = 500

// PullHistoryEvent is an event of the review of a pull request that ended.
type PullHistoryEvent struct {
	Kind PullHistoryKind `json:"kind"`
	// At is when it happened, by the forge's clock, unix seconds.
	At int64 `json:"at"`
	// Who is the login of a person or, with Team, the name of a team. It is empty
	// when the forge does not tell it: the account was deleted, or the token may
	// not read the team; and for a bot, whose reviews and requests are left out.
	Who  string `json:"who,omitempty"`
	Team bool   `json:"team,omitempty"`
	// State is what a review was when it was given, also if it was dismissed.
	State PullReviewState `json:"state,omitempty"`
}

// PullHistorySync tells how far the pull requests of a repo that ended are known:
// first the pages of their list are read, then their reviews. Times are unix
// seconds, by the server's clock.
type PullHistorySync struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	// DueAt is when the next of them are read.
	DueAt int64 `xorm:"NOT NULL DEFAULT 0 'due_at'"`
	// ListedAt is when the pass over the list began that last told all of them, 0
	// until one did.
	ListedAt int64 `xorm:"NOT NULL DEFAULT 0 'listed_at'"`
	// BeganAt is when the pass under way began, 0 when none is, Page the last page
	// it read. EndedAt is when it read the last one: whether one was opened again
	// meanwhile, which moves the others to pages already read, is to be known yet.
	BeganAt int64 `xorm:"NOT NULL DEFAULT 0 'began_at'"`
	Page    int   `xorm:"NOT NULL DEFAULT 0 'page'"`
	EndedAt int64 `xorm:"NOT NULL DEFAULT 0 'ended_at'"`
	// Passed tells that a pass read every page once. From then on ReviewsNext is
	// set by a call for the list: the next one is for reviews, if any are unread.
	Passed      bool `xorm:"NOT NULL DEFAULT false 'passed'"`
	ReviewsNext bool `xorm:"NOT NULL DEFAULT false 'reviews_next'"`
	// ListRetryAt and ReviewRetryAt are when the forge is asked again for the list
	// and for reviews after it failed.
	ListRetryAt   int64 `xorm:"NOT NULL DEFAULT 0 'list_retry_at'"`
	ReviewRetryAt int64 `xorm:"NOT NULL DEFAULT 0 'review_retry_at'"`
	// Batch is how many reviews the next call asks for, fewer after one that
	// failed; 0 for as many as ever.
	Batch int `xorm:"NOT NULL DEFAULT 0 'batch'"`
	// ReadAt is the ListedAt all of which were read with their reviews, but for
	// those the forge does not tell of; 0 until then.
	ReadAt int64 `xorm:"NOT NULL DEFAULT 0 'read_at'"`
	// ListError is why the last read of the list failed, empty when it did not;
	// ListErrorAt is when these reads began to, ListLoggedAt when that was last
	// logged. The others are the same of the reads of reviews.
	ListError      string `xorm:"TEXT 'list_error'"`
	ListErrorAt    int64  `xorm:"NOT NULL DEFAULT 0 'list_error_at'"`
	ListLoggedAt   int64  `xorm:"NOT NULL DEFAULT 0 'list_logged_at'"`
	ReviewError    string `xorm:"TEXT 'review_error'"`
	ReviewErrorAt  int64  `xorm:"NOT NULL DEFAULT 0 'review_error_at'"`
	ReviewLoggedAt int64  `xorm:"NOT NULL DEFAULT 0 'review_logged_at'"`
}

// TableName returns the database table name for xorm.
func (PullHistorySync) TableName() string {
	return "pull_history_syncs"
}

// PullHistoryQuery finds the pull requests of a repo that ended since then whose
// History is unread. All times are unix seconds.
type PullHistoryQuery struct {
	RepoID int64
	Since  int64
	// Left out are those the forge failed to tell of Tries times or more, the first
	// time at FailedBy or before.
	FailedBy int64
	Tries    int
	// Left out are those whose review was asked for after AskedBy, and not read
	// since: another read tells of them.
	AskedBy int64
}
