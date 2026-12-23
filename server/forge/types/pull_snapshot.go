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

package types

import (
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// PullSnapshot is a pull request with its review, all as the forge has it at
// one time. Times are unix seconds, 0 when not told.
type PullSnapshot struct {
	PullRequest
	// HeadCommittedAt is when the head commit was made, by the clock of who
	// made it: before it was pushed.
	HeadCommittedAt int64
	PullMerge
	// Requested are whose reviews are requested now.
	Requested []PullReviewer
	// Events are those of the review, the oldest first: no plain push, which
	// the forge does not tell the time of.
	Events  []PullEvent
	Threads []PullThread
}

// PullSnapshots are the pull requests asked for by their numbers.
type PullSnapshots struct {
	Told []*PullSnapshot
	// Missing are those the forge answered it does not have.
	Missing []int64
	// Failed is why the forge failed to tell of one, by its number. That is of
	// this one alone: the others are told.
	Failed map[int64]error
}

// Fail notes why the forge failed to tell of the one with the number.
func (s *PullSnapshots) Fail(number int64, err error) {
	if s.Failed == nil {
		s.Failed = make(map[int64]error)
	}
	s.Failed[number] = err
}

// PullMerge is whether a pull request merges into its base.
type PullMerge struct {
	// Mergeable is unknown while the forge computes it, as it does once asked.
	Mergeable  model.PullMergeable
	MergeState model.PullMergeState
	// BaseGone tells the branch it is to be merged into was deleted.
	BaseGone bool
}

// PullMergeOf is the PullMerge of the pull request of Number with HeadSHA.
type PullMergeOf struct {
	Number  int64
	HeadSHA string
	PullMerge
}

// PullUser is an account of the forge; one that is deleted has no login.
type PullUser struct {
	Login  string
	Avatar string
	Bot    bool
}

// PullReviewer is whose review is requested: a person or, by its full name in
// Login, a team.
type PullReviewer struct {
	PullUser
	Team bool
}

// PullEventKind is what an event of the review of a pull request tells.
type PullEventKind string

const (
	// PullEventForcePush: Actor replaced its commits.
	PullEventForcePush PullEventKind = "force_push"
	PullEventReady     PullEventKind = "ready"
	PullEventDraft     PullEventKind = "draft"
	// PullEventRequested: Actor requested a review of Subject;
	// PullEventUnrequested: the request was withdrawn.
	PullEventRequested   PullEventKind = "requested"
	PullEventUnrequested PullEventKind = "unrequested"
	// PullEventReview: Actor reviewed, with State and Body.
	PullEventReview PullEventKind = "review"
	// PullEventDismissed: Actor dismissed the review of Subject, which was State.
	PullEventDismissed PullEventKind = "dismissed"
	// PullEventClosed: Actor closed it, also by merging it; PullEventReopened:
	// Actor opened it again.
	PullEventClosed   PullEventKind = "closed"
	PullEventReopened PullEventKind = "reopened"
	// PullEventComment: Actor wrote Body, not on a line of the code.
	PullEventComment PullEventKind = "comment"
)

// PullEvent is an event of the review of a pull request.
type PullEvent struct {
	Kind    PullEventKind
	At      int64
	Actor   PullUser
	Subject PullReviewer
	State   model.PullReviewState
	// Dismissed is what a review was that is dismissed now.
	Dismissed model.PullReviewState
	Body      string
	// Maintainer tells the forge has Actor as one who maintains the repo.
	Maintainer bool
}

// PullThread is a thread of comments on a line of the code.
type PullThread struct {
	// ID is the forge's.
	ID string
	// Path and Line are what it is about; Line is 0 for a file, or once the
	// code is gone.
	Path string
	Line int64
	// URL is its page on the forge.
	URL        string
	Resolved   bool
	ResolvedBy string
	// Total counts its comments; Comments are the first and the last of them,
	// the oldest first, none that is not published: the first is who began it.
	Total    int
	Comments []PullComment
}

// PullComment is a comment of a thread. At is when it was published.
type PullComment struct {
	Author PullUser
	At     int64
}

// CallBudget is what the forge told of how many more calls it takes with a
// token, as it counts them.
type CallBudget struct {
	Limit, Left int64
	// Reset is when Left is Limit again; zero when the forge told nothing.
	Reset time.Time
	// Calls are those made of the forge.
	Calls int64
}
