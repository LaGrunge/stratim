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
	"cmp"
	"maps"
	"slices"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// commitPage is how many pipelines of the commits are read at once. All are: one
// not read would be taken for deleted.
const commitPage = 2000

// Store is what the restarts are read from.
type Store interface {
	PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error)
	WorkflowsByID(ids ...int64) (map[int64]*model.Workflow, error)
	WorkflowList(p *model.Pipeline) ([]*model.Workflow, error)
}

// Later are the restarts of failed workflows that go back to the pipeline, the
// oldest first: made out of it, or of one of them; those that ended by an error of
// their own with their workflows, see RestartCounts. RestartedIn are the numbers
// of those that ran a workflow of it again, none of one never restarted.
//
// Unplaced are restarts that may go back to it too: what they were made out of
// is not known, as it was deleted, and neither is all that restarted it.
func Later(s Store, p *model.Pipeline, restartedIn []int64) (later, unplaced []*model.Pipeline, _ error) {
	if len(restartedIn) == 0 {
		return nil, nil, nil
	}
	same, err := madeAfter(s, p.RepoID, &model.PipelineQuery{Commits: []string{p.Commit}, Events: []model.WebhookEvent{p.Event}, After: p.ID})
	if err != nil {
		return nil, nil, err
	}
	return descendants(s, p, restartedIn, same)
}

// restartPage is how many restarts are read at once by their ids.
const restartPage = 500

// madeAfter are all pipelines the query selects, the oldest first: of those that
// are no restarts of failed workflows only the id and the number, which tell
// that they are there.
func madeAfter(s Store, repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error) {
	q.Limit, q.Bare = commitPage, true
	var all []*model.Pipeline
	for {
		page, err := s.PipelineFind(repoID, q)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < commitPage {
			break
		}
		q.Before = page[len(page)-1].ID
	}
	slices.Reverse(all)

	var ids []int64
	for _, p := range all {
		if p.PartialRestart {
			ids = append(ids, p.ID)
		}
	}
	whole := make(map[int64]*model.Pipeline, len(ids))
	for page := range slices.Chunk(ids, restartPage) {
		found, err := s.PipelineFind(repoID, &model.PipelineQuery{IDs: page, Limit: len(page)})
		if err != nil {
			return nil, err
		}
		for _, p := range found {
			whole[p.ID] = p
		}
	}
	made := all[:0]
	for _, p := range all {
		if p.PartialRestart {
			p = whole[p.ID]
		}
		if p != nil { // deleted since
			made = append(made, p)
		}
	}
	return made, nil
}

// descendants are Later of the pipelines made after p, the oldest first. One is
// told to go back to p only by what is written: its parent, a workflow it took
// over, or one it ran again.
func descendants(s Store, p *model.Pipeline, restartedIn []int64, made []*model.Pipeline) (later, unplaced []*model.Pipeline, _ error) {
	exists := map[int64]*model.Pipeline{p.Number: p}
	var left []*model.Pipeline
	for _, c := range made {
		exists[c.Number] = c
		if c.PartialRestart && sameRun(p, c) {
			left = append(left, c)
		}
	}
	// of are the numbers of the chain, those of deleted ones too
	of := map[int64]bool{p.Number: true}
	for _, number := range restartedIn {
		of[number] = true
	}
	isOf := func(c *model.Pipeline) bool {
		return of[c.Number] || of[c.Parent] || slices.ContainsFunc(c.ReusedWorkflows, func(r *model.ReusedWorkflow) bool {
			return r != nil && of[r.PipelineNumber]
		})
	}
	// ofAnother tells whether the pipeline goes back to one made since p that is
	// none of the chain: it is no restart, or was made out of one before p, or
	// goes back to such a one, by its parent or a workflow it took over.
	var ofAnother func(c *model.Pipeline) bool
	ofAnother = func(c *model.Pipeline) bool {
		switch parent := exists[c.Parent]; {
		case of[c.Number]:
			return false
		case !c.PartialRestart || c.Parent < p.Number:
			return true
		case parent != nil && parent.Number < c.Number:
			return ofAnother(parent)
		}
		return slices.ContainsFunc(c.ReusedWorkflows, func(r *model.ReusedWorkflow) bool {
			if r == nil {
				return false
			}
			ran := exists[r.PipelineNumber]
			return ran != nil && ran.Number < c.Number && ofAnother(ran)
		})
	}
	read := 0 // how many of later the workflows were read of
	for {
		rest := left[:0:0]
		for _, c := range left {
			if isOf(c) {
				of[c.Number] = true
				later = append(later, c)
			} else {
				rest = append(rest, c)
			}
		}
		left = slices.DeleteFunc(rest, ofAnother)
		if len(left) == 0 || read == len(later) {
			break
		}
		// one made out of one deleted: which were, the workflows of the others tell
		for ; read < len(later); read++ {
			workflows, err := s.WorkflowList(later[read])
			if err != nil {
				return nil, nil, err
			}
			for _, w := range workflows {
				if w.SupersededBy != 0 {
					of[w.SupersededBy] = true
				}
			}
		}
	}
	for i, c := range later {
		if !c.EndedByError() {
			continue
		}
		// whether it counts, they tell
		whole := *c
		var err error
		if whole.Workflows, err = s.WorkflowList(c); err != nil {
			return nil, nil, err
		}
		later[i] = &whole
	}
	slices.SortFunc(later, func(a, b *model.Pipeline) int { return cmp.Compare(a.ID, b.ID) })
	for number := range of {
		if exists[number] == nil {
			return later, left, nil
		}
	}
	return later, nil, nil // all that restarted it are known
}

// sameRun tells whether the pipelines run the same for the same: a restart does
// for what it was made out of.
func sameRun(a, b *model.Pipeline) bool {
	return a.Commit == b.Commit && a.Event == b.Event && a.Ref == b.Ref && a.Branch == b.Branch && a.PullRequest == b.PullRequest &&
		a.Cron == b.Cron && a.DeployTo == b.DeployTo && a.DeployTask == b.DeployTask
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
// reads are one, and two more for each repo of a pipeline restarted; more only
// for restarts made out of a deleted one.
func Read(s Store, pipelines ...*model.Pipeline) (map[int64]State, error) {
	var ids []int64
	for _, p := range pipelines {
		for _, w := range p.Workflows {
			// one of a pipeline that ended may be told not to have yet
			if w.State != model.StatusSuccess && (w.State.IsDone() || p.Status.IsDone()) {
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
		q := &model.PipelineQuery{After: ps[0].ID}
		for _, p := range ps {
			q.After = min(q.After, p.ID)
			if !slices.Contains(q.Commits, p.Commit) {
				q.Commits = append(q.Commits, p.Commit)
			}
		}
		found, err := madeAfter(s, repoID, q)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			made := slices.DeleteFunc(slices.Clone(found), func(c *model.Pipeline) bool { return c.ID <= p.ID })
			later, _, err := descendants(s, p, restartedIn(p, rows), made)
			if err != nil {
				return nil, err
			}
			st := states[p.ID]
			st.settle(p, rows, later)
			states[p.ID] = st
		}
	}
	return states, nil
}

// Annotate sets which workflows of the pipeline, given with them, were restarted,
// for the restart it offers while it runs. One that cannot be read is left as
// it is.
func Annotate(s Store, p *model.Pipeline) {
	if p.Status.IsDone() || len(p.Workflows) == 0 {
		return
	}
	states, err := Read(s, p)
	if err != nil {
		log.Warn().Err(err).Int64("pipeline_id", p.ID).Msg("cannot read which workflows of a pipeline were restarted")
		return
	}
	p.Restarted = make(map[int64]int64)
	maps.Copy(p.Restarted, states[p.ID].In)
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
		row := rows[w.ID]
		if w.State == model.StatusSuccess || row != nil && row.State == model.StatusSuccess {
			continue
		}
		// one restarted in a pipeline deleted since was so before the newest
		if row != nil && row.SupersededBy != 0 && row.SupersededBy <= newest.Number {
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
