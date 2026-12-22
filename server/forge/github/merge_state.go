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

package github

import (
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// PullMergeStateOf translates the merge state of a pull request: REST has it
// in lower case, GraphQL in upper. One not known here is unknown.
func PullMergeStateOf(state string) model.PullMergeState {
	switch strings.ToLower(state) {
	case "clean",
		"has_hooks", // mergeable, and there are pre-receive hooks
		"unstable":  // mergeable, a check that is not required fails or runs
		return model.PullMergeStateReady
	case "behind":
		return model.PullMergeStateBehind
	case "blocked",
		"draft": // blocked for being one
		return model.PullMergeStateBlocked
	case "dirty":
		return model.PullMergeStateConflicts
	default: // unknown: it is being computed
		return model.PullMergeStateUnknown
	}
}
