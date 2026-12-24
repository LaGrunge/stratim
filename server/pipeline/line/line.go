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

// Package line tells which pipelines of a repo take the place of which.
package line

import (
	"cmp"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Cancels tells whether the pipeline cancels those of its line made
// before it: see Same.
func Cancels(repo *model.Repo, pipeline *model.Pipeline) bool {
	if !slices.Contains(repo.CancelPreviousPipelineEvents, pipeline.Event) {
		return false
	}
	// each push to the default branch is to end, unless the repo asks otherwise
	return pipeline.Event != model.EventPush || pipeline.Branch != repo.Branch || repo.CancelPreviousDefaultBranch
}

// Same tells two pipelines of the same event and context: the branch, with
// the cron or the workflow picked by hand, or the pull request, by its number, else
// its page: those of two forks may have branches of the same name.
func Same(a, b *model.Pipeline) bool {
	if a.Event != b.Event {
		return false
	}
	switch a.Event {
	case model.EventPush:
		return a.Branch == b.Branch
	case model.EventCron:
		return a.Cron == b.Cron && a.Branch == b.Branch
	case model.EventManual:
		return builder.SanitizePath(a.SelectedWorkflow) == builder.SanitizePath(b.SelectedWorkflow) && a.Branch == b.Branch
	case model.EventPull, model.EventPullClosed, model.EventPullMetadata:
		if ofA, ofB := model.PullRequestOf(a.Event, a.Ref), model.PullRequestOf(b.Event, b.Ref); ofA != "" && ofB != "" {
			return ofA == ofB
		}
		if a.ForgeURL != "" && b.ForgeURL != "" {
			return a.ForgeURL == b.ForgeURL // its page
		}
		return a.Refspec == b.Refspec
	default:
		return a.Refspec == b.Refspec
	}
}

// first is the number of the pipeline that others were restarted from, its own for one
// that is no restart.
func first(p *model.Pipeline) int64 { return cmp.Or(p.FirstNumber, p.Number) }

// Newer is the newest pipeline that takes the place of one that waits for an
// approval, nil for none: it would have canceled this one, had it not waited too.
// The restart of an older pipeline of a pull request is of an older commit, and takes
// no place, whatever its own number.
func Newer(store interface {
	GetActivePipelineList(repo *model.Repo) ([]*model.Pipeline, error)
}, repo *model.Repo, blocked *model.Pipeline,
) (*model.Pipeline, error) {
	if !Cancels(repo, blocked) {
		return nil, nil //nolint:nilnil // none is an answer
	}
	active, err := store.GetActivePipelineList(repo) // the newest first
	if err != nil {
		return nil, err
	}
	for _, p := range active {
		older := blocked.OfPull() && first(p) < first(blocked)
		if p.Number > blocked.Number && p.CancelInfo == nil && Same(blocked, p) && !older {
			return p, nil
		}
	}
	return nil, nil //nolint:nilnil // as above
}
