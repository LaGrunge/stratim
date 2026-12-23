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

// Package restarts follows a pipeline through the restarts of its failed
// workflows: each is a pipeline made out of the one before it, that runs what
// failed and takes the others over.
package restarts

import (
	"maps"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// maxSameCommit is how many pipelines of the commits, the newest, restarts are
// looked for in.
const maxSameCommit = 2000

// Store is what the restarts are read from.
type Store interface {
	PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error)
	WorkflowsByID(ids ...int64) (map[int64]*model.Workflow, error)
}

// Later are the restarts of failed workflows that go back to the pipeline, the
// oldest first: made out of it, or of one of them, one deleted since too.
// RestartedIn are the numbers of those that ran a workflow of it again.
func Later(s Store, p *model.Pipeline, restartedIn []int64) ([]*model.Pipeline, error) {
	same, err := s.PipelineFind(p.RepoID, &model.PipelineQuery{
		Commits: []string{p.Commit}, Events: []model.WebhookEvent{p.Event}, After: p.ID, Limit: maxSameCommit,
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(same)
	return descendants(p, restartedIn, same), nil
}

// descendants are Later of the pipelines of the commit and event of p made
// after it, the oldest first.
func descendants(p *model.Pipeline, restartedIn []int64, same []*model.Pipeline) []*model.Pipeline {
	exists := make(map[int64]bool, len(same))
	for _, c := range same {
		exists[c.Number] = true
	}
	of := map[int64]bool{p.Number: true}
	for _, number := range restartedIn {
		of[number] = true
	}
	var later []*model.Pipeline
	for _, c := range same {
		if !c.PartialRestart {
			continue
		}
		// one deleted between them was a restart too, as far as is known
		deleted := c.Parent > p.Number && !exists[c.Parent]
		if of[c.Number] || of[c.Parent] || deleted {
			of[c.Number] = true
			later = append(later, c)
		}
	}
	return later
}

// Newest is the newest of the restarts that counts, nil if none does.
func Newest(later []*model.Pipeline) *model.Pipeline {
	for _, p := range slices.Backward(later) {
		if p.RestartCounts() {
			return p
		}
	}
	return nil
}

// State is how the workflows of a pipeline that did not pass stand.
type State struct {
	// In tells, by the id of a workflow, its own or taken over, the number of
	// the restart that ran it again, if one that counts did.
	In map[int64]int64
	// Reused are the workflows it took over, in their states of now.
	Reused []*model.ReusedWorkflow
	// By is the restart to go on with, the newest: once the pipeline ended and
	// a restart ran each workflow again that did not pass.
	By *model.Pipeline
}

// Read tells how the pipelines stand, given with their workflows, by id. Its
// reads are one, and one more for each repo of a pipeline restarted.
func Read(s Store, pipelines ...*model.Pipeline) (map[int64]State, error) {
	var ids []int64
	for _, p := range pipelines {
		for _, w := range p.Workflows {
			if w.State != model.StatusSuccess && w.State.IsDone() {
				ids = append(ids, w.ID)
			}
		}
		for _, r := range p.ReusedWorkflows {
			if r != nil && r.WorkflowID != 0 && r.Outcome() != model.StatusSuccess {
				ids = append(ids, r.WorkflowID)
			}
		}
	}
	states := make(map[int64]State, len(pipelines))
	if len(ids) == 0 {
		return states, nil
	}
	rows, err := s.WorkflowsByID(ids...)
	if err != nil {
		return nil, err
	}

	// the pipelines of which one was restarted, by repo
	restarted := make(map[int64][]*model.Pipeline)
	for _, p := range pipelines {
		states[p.ID] = State{Reused: refreshed(p.ReusedWorkflows, rows)}
		if len(restartedIn(p, rows)) > 0 {
			restarted[p.RepoID] = append(restarted[p.RepoID], p)
		}
	}
	for repoID, ps := range restarted {
		q := &model.PipelineQuery{After: ps[0].ID, Limit: maxSameCommit}
		for _, p := range ps {
			q.After = min(q.After, p.ID)
			if !slices.Contains(q.Commits, p.Commit) {
				q.Commits = append(q.Commits, p.Commit)
			}
		}
		found, err := s.PipelineFind(repoID, q)
		if err != nil {
			return nil, err
		}
		slices.Reverse(found)
		for _, p := range ps {
			var same []*model.Pipeline
			for _, c := range found {
				if c.ID > p.ID && c.Commit == p.Commit && c.Event == p.Event {
					same = append(same, c)
				}
			}
			st := states[p.ID]
			st.settle(p, rows, descendants(p, restartedIn(p, rows), same))
			states[p.ID] = st
		}
	}
	return states, nil
}

// restartedIn are the numbers of the restarts that ran a workflow of the
// pipeline again.
func restartedIn(p *model.Pipeline, rows map[int64]*model.Workflow) []int64 {
	var in []int64
	add := func(id int64) {
		if row := rows[id]; row != nil && row.SupersededBy != 0 {
			in = append(in, row.SupersededBy)
		}
	}
	for _, w := range p.Workflows {
		add(w.ID)
	}
	for _, r := range p.ReusedWorkflows {
		if r != nil {
			add(r.WorkflowID)
		}
	}
	return in
}

// refreshed are the workflows taken over in the states of their rows.
func refreshed(reused []*model.ReusedWorkflow, rows map[int64]*model.Workflow) []*model.ReusedWorkflow {
	out := slices.Clone(reused)
	for i, r := range reused {
		if r == nil || r.State.IsDone() {
			continue
		}
		if row := rows[r.WorkflowID]; row != nil && row.State != r.State {
			now := *r
			now.State = row.State
			out[i] = &now
		}
	}
	return out
}

// settle tells what the later restarts of the pipeline ran of it.
func (st *State) settle(p *model.Pipeline, rows map[int64]*model.Workflow, later []*model.Pipeline) {
	newest := Newest(later)
	if newest == nil {
		return
	}
	st.In = make(map[int64]int64)
	all := p.Status.IsDone()
	for _, w := range p.Workflows {
		if w.State == model.StatusSuccess {
			continue
		}
		// one restarted in a pipeline deleted since was so before the newest
		if row := rows[w.ID]; row != nil && row.SupersededBy != 0 && row.SupersededBy <= newest.Number {
			st.In[w.ID] = row.SupersededBy
		} else {
			all = false
		}
	}
	for _, r := range st.Reused {
		if r == nil || r.Outcome() == model.StatusSuccess {
			continue
		}
		row := rows[r.WorkflowID]
		switch {
		case row != nil && row.SupersededBy != 0 && row.SupersededBy <= newest.Number:
			st.In[r.WorkflowID] = row.SupersededBy
		case row == nil && r.State.IsDone() && slices.ContainsFunc(later, func(c *model.Pipeline) bool { return c.RestartCounts() && !tookOver(c, r) }):
			// new in the config, or deleted: it has no row to tell
		default:
			all = false
		}
	}
	if all {
		st.By = newest
	}
}

// tookOver tells whether the pipeline took the workflow over, not run it again.
func tookOver(p *model.Pipeline, r *model.ReusedWorkflow) bool {
	return slices.ContainsFunc(p.ReusedWorkflows, func(o *model.ReusedWorkflow) bool {
		return o != nil && o.Name == r.Name && maps.Equal(o.Environ, r.Environ)
	})
}
