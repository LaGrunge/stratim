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
// before it, by the settings of the repo: see Replaces.
func Cancels(repo *model.Repo, is model.SettingsInForce, pipeline *model.Pipeline) bool {
	if !slices.Contains(model.CancelPreviousEvents.In(is), pipeline.Event) {
		return false
	}
	// each push to the default branch is to end, unless the repo asks otherwise
	return pipeline.Event != model.EventPush || pipeline.Branch != repo.Branch || model.CancelPreviousMain.In(is)
}

// Same tells two pipelines of the same event and context: the branch, with
// the cron or the workflow picked by hand, the target of a deployment, or the pull
// request, by its number, else its page: those of two forks may have branches of the
// same name.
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
	case model.EventDeploy:
		return a.DeployTo == b.DeployTo && a.Refspec == b.Refspec
	default:
		return a.Refspec == b.Refspec
	}
}

// first is the number of the pipeline that others were restarted from, its own for one
// that is no restart.
func first(p *model.Pipeline) int64 { return cmp.Or(p.FirstNumber, p.Number) }

// Replaces tells whether p takes the place of the other: it is of its line and made
// after it. The restart of an older pipeline of a pull request is of an older commit,
// and takes no place, whatever its own number.
func Replaces(p, other *model.Pipeline) bool {
	return p.Number > other.Number && Same(p, other) && (!p.OfPull() || first(p) >= first(other))
}

// Newer is the newest pipeline that takes the place of one that waits for an
// approval, nil for none: it would have canceled this one, had it not waited too.
func Newer(store interface {
	GetActivePipelineList(repo *model.Repo) ([]*model.Pipeline, error)
}, repo *model.Repo, is model.SettingsInForce, blocked *model.Pipeline,
) (*model.Pipeline, error) {
	if !Cancels(repo, is, blocked) {
		return nil, nil //nolint:nilnil // none is an answer
	}
	active, err := store.GetActivePipelineList(repo) // the newest first
	if err != nil {
		return nil, err
	}
	for _, p := range active {
		if p.CancelInfo == nil && Replaces(p, blocked) {
			return p, nil
		}
	}
	return nil, nil //nolint:nilnil // as above
}

// key is of the line of a pipeline: those with the same key are of the same line, and
// those of another line have another. Not for one of a pull request whose number is not
// known, which only Same tells.
func key(p *model.Pipeline) (key [3]string, known bool) {
	key[0] = string(p.Event)
	switch p.Event {
	case model.EventPush:
		key[1] = p.Branch
	case model.EventCron:
		key[1], key[2] = p.Branch, p.Cron
	case model.EventManual:
		key[1], key[2] = p.Branch, builder.SanitizePath(p.SelectedWorkflow)
	case model.EventPull, model.EventPullClosed, model.EventPullMetadata:
		key[1] = model.PullRequestOf(p.Event, p.Ref)
		return key, key[1] != ""
	case model.EventDeploy:
		key[1], key[2] = p.Refspec, p.DeployTo
	default:
		key[1] = p.Refspec
	}
	return key, true
}

// Outdated are the ids of those that wait for an approval whose place another took, as
// Newer tells of each. Those active are all of the repo, the newest first.
func Outdated(repo *model.Repo, is model.SettingsInForce, active []*model.Pipeline) map[int64]bool {
	type taken struct {
		any   bool  // by one of no pull request, that takes the place of all before it
		first int64 // of those of a pull request, the newest by the first of its chain
	}
	outdated := make(map[int64]bool)
	lines := make(map[[3]string]*taken)
	var unknown, before []*model.Pipeline // of those seen, that cancel others
	for _, p := range active {
		key, known := key(p)
		of := lines[key]
		if of == nil {
			of = new(taken)
			if known {
				lines[key] = of
			}
		}
		if p.Status == model.StatusBlocked && Cancels(repo, is, p) {
			others := unknown
			if !known {
				others = before
			}
			outdated[p.ID] = of.any || of.first >= first(p) ||
				slices.ContainsFunc(others, func(newer *model.Pipeline) bool { return Replaces(newer, p) })
		}
		if p.CancelInfo != nil {
			continue
		}
		before = append(before, p)
		switch {
		case !known:
			unknown = append(unknown, p)
		case p.OfPull():
			of.first = max(of.first, first(p))
		default:
			of.any = true
		}
	}
	return outdated
}
