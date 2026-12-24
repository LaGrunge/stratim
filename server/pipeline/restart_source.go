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
	"crypto/sha256"
	"fmt"
	"slices"
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/restarts"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// restartSource is the pipeline a restart of failed workflows is made out of.
type restartSource struct {
	pipeline *model.Pipeline
	// workflows are its effective ones, and laterRuns their runs, by key, in
	// the restarts it passes over.
	workflows []ranWorkflow
	laterRuns map[string][]*model.Workflow
	// later are the restarts of the pipeline asked for, the oldest first.
	later []*model.Pipeline
	// unplaced is a restart not ended that may be one of them.
	unplaced *model.Pipeline
}

// findRestartSource finds what a restart of the failed workflows of the
// pipeline is made out of: the newest restart of them, which has the runs of
// what was restarted and the workflows it took over, in their states of now;
// the pipeline itself if there is none.
//
// A restart that does not count (RestartCounts), as it was canceled, is passed
// over, its runs with it. So are all if the newest one passed: nothing of it is
// left to restart, and who asks for it anyway gets what failed in the pipeline.
func findRestartSource(_store store.Store, repo *model.Repo, pipeline *model.Pipeline) (*restartSource, error) {
	workflowsOf := func(p *model.Pipeline) ([]ranWorkflow, error) {
		workflows, err := effectiveWorkflows(_store, p)
		if err != nil {
			return nil, fmt.Errorf("failure to get workflows of pipeline %s#%d: %w", repo.FullName, p.Number, err)
		}
		return workflows, nil
	}
	source := &restartSource{pipeline: pipeline, laterRuns: make(map[string][]*model.Workflow)}
	var err error
	if source.workflows, err = workflowsOf(pipeline); err != nil {
		return nil, err
	}
	var restartedIn []int64
	for _, wf := range source.workflows {
		if wf.SupersededBy != 0 {
			restartedIn = append(restartedIn, wf.SupersededBy)
		}
	}
	later, unplaced, err := restarts.Later(_store, pipeline, restartedIn)
	if err != nil {
		return nil, fmt.Errorf("failure to get the restarts of pipeline %s#%d: %w", repo.FullName, pipeline.Number, err)
	}
	source.later = later
	for _, p := range unplaced {
		if !p.Status.IsDone() {
			source.unplaced = p
		}
	}
	if newest := restarts.Newest(source.later); newest != nil && (!newest.Status.IsDone() || newest.Status.IsFailure()) {
		source.pipeline = newest
		if source.workflows, err = workflowsOf(newest); err != nil {
			return nil, err
		}
	}
	for _, p := range source.later {
		if p.ID <= source.pipeline.ID { // in the order they were made, as later is
			continue
		}
		runs, err := _store.WorkflowList(p)
		if err != nil {
			return nil, fmt.Errorf("failure to get workflows of pipeline %s#%d: %w", repo.FullName, p.Number, err)
		}
		for _, run := range runs {
			key := workflowKey(run.Name, run.Environ)
			source.laterRuns[key] = append(source.laterRuns[key], run)
		}
	}
	return source, nil
}

// canceled is the newest of the restarts it passes over that was canceled, nil if there
// is none.
func (s *restartSource) canceled() *model.Pipeline {
	for _, p := range slices.Backward(s.later) {
		if p.ID <= s.pipeline.ID {
			break
		}
		if p.Status.IsDone() && p.CancelInfo != nil && !p.RestartCounts() {
			return p
		}
	}
	return nil
}

// lastID is that of the last restart made of the pipeline asked for, 0 without one.
func (s *restartSource) lastID() int64 {
	if n := len(s.later); n > 0 {
		return s.later[n-1].ID
	}
	return 0
}

// counted are the workflows whose outcome counts for whether the pipeline can be
// restarted, see model.ReusedWorkflow.Restartable.
func (s *restartSource) counted() []ranWorkflow {
	return slices.DeleteFunc(slices.Clone(s.workflows), func(wf ranWorkflow) bool {
		return wf.PipelineNumber != s.pipeline.Number && !wf.reused().Restartable(s.pipeline.Status)
	})
}

// canRestart tells whether the pipeline has something of the workflows to
// restart.
func (s *restartSource) canRestart(workflows []ranWorkflow) bool {
	states := make([]model.StatusValue, 0, len(workflows))
	for _, wf := range workflows {
		states = append(states, wf.outcome())
	}
	return model.CanRestartFailed(s.pipeline.Status, states)
}

// refusal is why the failed workflows of the pipeline asked for cannot be
// restarted, nil if they can.
func (s *restartSource) refusal(asked *model.Pipeline) error {
	if p := s.unplaced; p != nil {
		return &ErrConflict{Msg: fmt.Sprintf("pipeline %d #%d runs and may be a restart of this one, but those between them were deleted: "+
			"wait for it or cancel it, so that nothing runs twice", p.ID, p.Number)}
	}
	if !s.canRestart(s.counted()) {
		if s.pipeline.ID != asked.ID {
			return &ErrConflict{PipelineID: s.pipeline.ID, Msg: fmt.Sprintf("the failed workflows of this pipeline were restarted in pipeline %d #%d already, and none failed since: "+
				"wait for that one; cancel it only if it hangs, then restart that one: what passed in it does not run again", s.pipeline.ID, s.pipeline.Number)}
		}
		return &ErrBadRequest{Msg: "pipeline has no failed workflows to restart, or was canceled and still stops"}
	}
	if !s.pipeline.Status.IsDone() && s.pipeline.Event == model.EventDeploy {
		// the forge shows the state of the deployment, one for all workflows
		return &ErrConflict{Msg: "a deployment can be restarted once it ended"}
	}
	return nil
}

// RestartRequest tells what a restart of the failed workflows of a pipeline
// would do now, to tell one asked again from another.
type RestartRequest struct {
	// Key names it: the pipeline it would be made out of, the workflows that
	// failed there and were not restarted, and the newest restart there is.
	Key string
	// Made is the restart that runs them already, nil if none does: nothing
	// failed since it was made.
	Made *model.Pipeline
}

// RestartRequestOf tells what a restart of the failed workflows of the pipeline
// would do now.
func RestartRequestOf(_store store.Store, repo *model.Repo, pipeline *model.Pipeline) (*RestartRequest, error) {
	source, err := findRestartSource(_store, repo, pipeline)
	if err != nil {
		return nil, err
	}
	newest := restarts.Newest(source.later)
	left := slices.DeleteFunc(source.counted(), func(wf ranWorkflow) bool {
		return newest != nil && wf.SupersededBy != 0 && wf.SupersededBy <= newest.Number
	})
	var failed []int64
	for _, wf := range left {
		if wf.outcome().IsFailure() { // one that awaits its rerun did not pass either
			failed = append(failed, wf.ID)
		}
	}
	slices.Sort(failed)
	r := &RestartRequest{Key: fmt.Sprintf("%d/%d/%x", source.pipeline.ID, source.lastID(), sha256.Sum256(fmt.Append(nil, failed)))}
	if len(failed) == 0 && !source.canRestart(left) {
		r.Made = newest
	}
	return r, nil
}

// errBeingRestarted refuses a restart while another one of the same workflows
// is being made: once it is, the next one is made out of it.
var errBeingRestarted = &ErrConflict{
	Msg:        "the failed workflows of this pipeline are being restarted right now: try again in a moment",
	RetryAfter: 2 * time.Second, //nolint:mnd
}

// claimRestartSource finds the source of a restart of the failed workflows of
// the pipeline, and keeps other restarts from it, from the pipeline and from
// the restarts of it, until released.
func claimRestartSource(_store store.Store, repo *model.Repo, pipeline *model.Pipeline) (_ *restartSource, release func(), _ error) {
	claimed := make(map[int64]struct{})
	releaseAll := func() {
		for id := range claimed {
			restarting.done(id)
		}
	}
	claim := func(id int64) (isNew, ok bool) {
		if _, has := claimed[id]; has {
			return false, true
		}
		if !restarting.start(id) {
			return false, false
		}
		claimed[id] = struct{}{}
		return true, true
	}
	if _, ok := claim(pipeline.ID); !ok {
		return nil, nil, errBeingRestarted
	}
	for {
		source, err := findRestartSource(_store, repo, pipeline)
		if err != nil {
			releaseAll()
			return nil, nil, err
		}
		// read once all are claimed: no other restart is made of them from then on
		again := false
		for _, p := range source.later {
			isNew, ok := claim(p.ID)
			if !ok {
				releaseAll()
				return nil, nil, errBeingRestarted
			}
			again = again || isNew
		}
		if !again {
			return source, releaseAll, nil
		}
	}
}

// inProgress are the pipelines something is being done with.
type inProgress struct {
	mu  sync.Mutex
	ids map[int64]struct{}
}

// restarting are the pipelines whose failed workflows are being restarted, and
// the restarts being made: of two restarts at once, the second is refused, not
// made twice.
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

func (p *inProgress) has(id int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.ids[id]
	return ok
}

func (p *inProgress) done(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.ids, id)
}
