// Copyright 2023 Woodpecker Authors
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

package pipeline

import (
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func setApprovalState(is model.SettingsInForce, pipeline *model.Pipeline) {
	if !needsApproval(is, pipeline) {
		return
	}

	// set pipeline status to blocked and require approval
	pipeline.Status = model.StatusBlocked
	rule := model.ApprovalRequiredFor.Is(is)
	pipeline.Approval = &model.PipelineApproval{RequiredFor: rule.Value, Level: rule.From.Level}
}

// NeverApproved tells whether the pipeline was held for an approval nobody gave:
// it waits, was declined, or ended while it waited.
func NeverApproved(p *model.Pipeline) bool {
	return p.Approval != nil && (p.Reviewer == "" || p.Status == model.StatusDeclined)
}

func needsApproval(is model.SettingsInForce, pipeline *model.Pipeline) bool {
	// skip events created by woodpecker itself
	if pipeline.Event == model.EventCron || pipeline.Event == model.EventManual {
		return false
	}

	// skip if user is allowed
	// It's enough to check the username as the repo matches the forge of the pipeline already (no username clashes from different forges possible)
	if slices.Contains(model.ApprovalNeverFor.In(is), pipeline.Author) {
		return false
	}

	switch model.ApprovalRequiredFor.In(is) {
	// repository allows all events without approval
	case model.RequireApprovalNone:
		return false

	// repository requires approval for pull requests from forks
	case model.RequireApprovalForks:
		if pipeline.IsPullRequest() && pipeline.FromFork {
			return true
		}

	// repository requires approval for pull requests
	case model.RequireApprovalPullRequests:
		if pipeline.IsPullRequest() {
			return true
		}

		// repository requires approval for all events
	case model.RequireApprovalAllEvents:
		return true
	}

	return false
}
