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
)

// PullHistoryMax is how many events are kept of a pull request, the last ones.
const PullHistoryMax = 500

// PullHistoryEvent is an event of the review of a pull request that ended.
type PullHistoryEvent struct {
	Kind PullHistoryKind `json:"kind"`
	// At is when it happened, by the forge's clock, unix seconds.
	At int64 `json:"at"`
	// Who is the login of a person or, with Team, the name of a team. Empty when
	// the account is deleted, or a bot's.
	Who  string `json:"who,omitempty"`
	Team bool   `json:"team,omitempty"`
	// State is what a review was when it was given, also if it was dismissed.
	State PullReviewState `json:"state,omitempty"`
}
