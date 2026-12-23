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

package pipeline

import (
	"errors"
	"fmt"
	"sync"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// restartSource is the pipeline a restart of failed workflows is made out of.
type restartSource struct {
	pipeline *model.Pipeline
	// workflows are its effective ones, and laterRuns their runs, by key, in
	// the restarts it passes over.
	workflows []ranWorkflow
	laterRuns map[string][]*model.Workflow
}

// findRestartSource finds what a restart of the failed workflows of the
// pipeline is made out of: the newest restart of them, which has the runs of
// what was restarted and the workflows it took over, in their states of now;
// the pipeline itself if there is none.
//
// A restart that was canceled is passed over, its runs with it. So are all if
// the newest one passed: nothing of it is left to restart, and who asks for it
// anyway gets what failed in the pipeline.
func findRestartSource(_store store.Store, repo *model.Repo, pipeline *model.Pipeline) (*restartSource, error) {
	for {
		workflows, err := effectiveWorkflows(_store, pipeline)
		if err != nil {
			return nil, fmt.Errorf("failure to get workflows of pipeline %s#%d: %w", repo.FullName, pipeline.Number, err)
		}
		newest, later, err := restartsOf(_store, repo, workflows)
		if err != nil {
			return nil, fmt.Errorf("failure to get the restarts of pipeline %s#%d: %w", repo.FullName, pipeline.Number, err)
		}
		if newest == nil || newest.Number <= pipeline.Number || newest.Status.IsDone() && !newest.Status.IsFailure() {
			return &restartSource{pipeline: pipeline, workflows: workflows, laterRuns: later}, nil
		}
		pipeline = newest
	}
}

// restartsOf follows each workflow through the pipelines that restarted it. It
// gives the newest of them that was not canceled, nil if there is none, and
// the runs of each workflow, by key, in them.
func restartsOf(_store store.Store, repo *model.Repo, workflows []ranWorkflow) (newest *model.Pipeline, runs map[string][]*model.Workflow, _ error) {
	restarts := make(map[int64][]*model.Workflow)
	load := func(number int64) ([]*model.Workflow, error) {
		if r, ok := restarts[number]; ok {
			return r, nil
		}
		restarts[number] = nil
		p, err := _store.GetPipelineNumber(repo, number)
		if errors.Is(err, types.ErrRecordNotExist) {
			return nil, nil // deleted
		}
		if err != nil {
			return nil, err
		}
		if p.CancelInfo == nil && (newest == nil || p.Number > newest.Number) {
			newest = p
		}
		restarts[number], err = _store.WorkflowList(p)
		return restarts[number], err
	}

	runs = make(map[string][]*model.Workflow)
	for _, wf := range workflows {
		// each restart is newer than the one before: the chain ends
		for number, last := wf.SupersededBy, int64(0); number > last; {
			restarted, err := load(number)
			if err != nil {
				return nil, nil, err
			}
			last, number = number, 0
			for _, run := range restarted {
				if workflowKey(run.Name, run.Environ) == wf.key() {
					runs[wf.key()] = append(runs[wf.key()], run)
					number = run.SupersededBy
				}
			}
		}
	}
	return newest, runs, nil
}

// FailedWorkflows are the ids of the workflows that failed of the pipeline, its
// own and those it took over, restarted since or not.
func FailedWorkflows(_store store.Store, pipeline *model.Pipeline) ([]int64, error) {
	workflows, err := effectiveWorkflows(_store, pipeline)
	if err != nil {
		return nil, err
	}
	var failed []int64
	for _, wf := range workflows {
		if wf.State.IsFailure() {
			failed = append(failed, wf.ID)
		}
	}
	return failed, nil
}

// errBeingRestarted refuses a restart while another one of the same workflows
// is being made: once it is, the next one is made out of it.
var errBeingRestarted = &ErrConflict{Msg: "the failed workflows of this pipeline are being restarted right now: try again in a moment"}

// claimRestartSource finds the source of a restart of the failed workflows of
// the pipeline, and keeps other restarts from it, and from the pipeline, until
// released.
func claimRestartSource(_store store.Store, repo *model.Repo, pipeline *model.Pipeline) (_ *restartSource, release func(), _ error) {
	var claimed []int64
	releaseAll := func() {
		for _, id := range claimed {
			restarting.done(id)
		}
	}
	for of := pipeline; ; {
		if !restarting.start(of.ID) {
			releaseAll()
			return nil, nil, errBeingRestarted
		}
		claimed = append(claimed, of.ID)
		// read once claimed: no other restart is made out of it from now on
		source, err := findRestartSource(_store, repo, of)
		if err != nil {
			releaseAll()
			return nil, nil, err
		}
		if source.pipeline.ID == of.ID {
			return source, releaseAll, nil
		}
		of = source.pipeline
	}
}

// inProgress are the pipelines whose failed workflows are being restarted, and
// the restarts being made: of two restarts at once, the second is refused, not
// made twice.
type inProgress struct {
	mu  sync.Mutex
	ids map[int64]struct{}
}

var restarting = inProgress{ids: make(map[int64]struct{})}

func (p *inProgress) start(id int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.ids[id]; ok {
		return false
	}
	p.ids[id] = struct{}{}
	return true
}

func (p *inProgress) done(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.ids, id)
}
