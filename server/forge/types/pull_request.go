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

import "go.woodpecker-ci.org/woodpecker/v3/server/model"

// PullRequest is a pull request, open or not.
type PullRequest struct {
	model.PullRequest
	// AuthorBot tells the author is a bot; false may be not told.
	AuthorBot bool
	// State is how it is; empty when the forge tells none the server knows.
	State model.PullState
	// ClosedAt and MergedAt are when it ended, unix seconds, 0 when not told.
	ClosedAt int64
	MergedAt int64
	// BaseRepoID is the forge's id of the repo it is to be merged into, empty
	// when not told: a name may lead to another repo than it did.
	BaseRepoID model.ForgeRemoteID
	// Partial tells that what is empty may be not told rather than empty.
	Partial bool
}

// PullRequestHook is what a webhook tells of a pull request.
type PullRequestHook struct {
	Number int64
	// Pull is all of it as it was then, by its UpdatedAt; nil when the webhook
	// tells only that something of it changed, which is to be read.
	Pull *PullRequest
}
