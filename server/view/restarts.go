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

package view

import (
	"cmp"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// MaxRestartTries is how many tries a PipelineRestart tells, the newest.
	MaxRestartTries = 10
	// At most so many pipelines of a chain of restarts are read.
	maxChain = 100
)

// PipelineRestart is what a restart of failed workflows goes on from.
type PipelineRestart struct {
	// Tries are the pipelines it goes on from, the oldest first, and itself last: at
	// most the newest MaxRestartTries of the TriesTotal. A restart that was canceled
	// is none, unless it was gone on from.
	Tries      []RestartTry `json:"tries"`
	TriesTotal int          `json:"tries_total"`
	// EarlierDeleted: the one the oldest of them went on from was deleted.
	EarlierDeleted bool `json:"earlier_deleted,omitempty"`
	// FromSteps are the steps its workflows go on from, each once; none of those that
	// run from the start.
	FromSteps []string `json:"from_steps,omitempty"`
	// SavedS is about how many seconds the credited steps would take again: of each stage
	// the longest, of the workflow where that is most.
	SavedS int64 `json:"saved_s,omitempty"`
} //	@name	PipelineRestart

// RestartTry is a pipeline of a chain of restarts.
type RestartTry struct {
	ID         int64  `json:"id"`
	Number     int64  `json:"number"`
	Status     string `json:"status"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	// FailedSteps are as in PipelineView: the first with a cause tells why it failed.
	FailedSteps []StepView `json:"failed_steps,omitempty"`
} //	@name	RestartTry

// chainStore is what a chain of restarts is read from.
type chainStore interface {
	StepCauses
	PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error)
	WorkflowTrees(pipelineIDs ...int64) (map[int64][]*model.Workflow, error)
}

// restartOf tells what the pipeline, given with its workflows, goes on from; nil if it
// is no restart of failed workflows, of which nothing is read.
func restartOf(st chainStore, p *model.Pipeline) (*PipelineRestart, error) {
	if !p.PartialRestart {
		return nil, nil
	}
	chain, deleted, err := chainOf(st, p)
	if err != nil {
		return nil, err
	}
	r := &PipelineRestart{TriesTotal: len(chain), EarlierDeleted: deleted}
	chain = chain[max(len(chain)-MaxRestartTries, 0):]
	ids := make([]int64, len(chain))
	for i, c := range chain {
		ids[i] = c.ID
	}
	trees, err := st.WorkflowTrees(ids...)
	if err != nil {
		return nil, err
	}
	causes := causesOf(st, trees, ids)
	for _, c := range chain {
		r.Tries = append(r.Tries, RestartTry{
			ID: c.ID, Number: c.Number, Status: string(c.Status), StartedAt: TimeAt(c.Started), FinishedAt: TimeAt(c.Finished),
			FailedSteps: failedStepsOf(trees[c.ID], causes, MaxFailedSteps),
		})
	}
	for _, w := range p.Workflows {
		if w.Restart != nil && w.Restart.WholeReason == "" {
			for _, name := range w.Restart.Starts {
				if !slices.Contains(r.FromSteps, name) {
					r.FromSteps = append(r.FromSteps, name)
				}
			}
		}
		r.SavedS = max(r.SavedS, creditedSeconds(w))
	}
	return r, nil
}

// chainOf are the pipelines the restart goes on from, each made out of the one before,
// the oldest first, and itself. One that was deleted ends it, which deleted tells: what
// that went on from is not known.
func chainOf(st chainStore, p *model.Pipeline) (chain []*model.Pipeline, deleted bool, _ error) {
	found, err := st.PipelineFind(p.RepoID, &model.PipelineQuery{
		First: cmp.Or(p.FirstNumber, p.Parent), Commits: []string{p.Commit}, Before: p.ID, Limit: maxChain,
	})
	if err != nil {
		return nil, false, err
	}
	chain = []*model.Pipeline{p}
	for of := p; of.PartialRestart; {
		i := slices.IndexFunc(found, func(p *model.Pipeline) bool { return p.Number == of.Parent })
		if i < 0 {
			deleted = len(found) < maxChain
			break
		}
		of = found[i]
		chain = append(chain, of)
	}
	slices.Reverse(chain)
	return chain, deleted, nil
}

// stepsCredited counts the steps the workflows are credited with.
func stepsCredited(workflows []*model.Workflow) int {
	n := 0
	for _, w := range workflows {
		for _, s := range w.ReusedSteps {
			if s.State != model.StatusSkipped {
				n++
			}
		}
	}
	return n
}

// creditedSeconds is how long the steps the workflow is credited with would take again:
// the stages one after another, the steps of each at once, whichever run each ran in.
func creditedSeconds(w *model.Workflow) (total int64) {
	longest := make(map[int]int64)
	for _, s := range w.ReusedSteps {
		if s.Started > 0 && s.Finished > s.Started {
			longest[s.Stage] = max(longest[s.Stage], s.Finished-s.Started)
		}
	}
	for _, seconds := range longest {
		total += seconds
	}
	return total
}
