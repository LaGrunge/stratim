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
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// ErrNotStarted is what a pipeline ends with that was stored and did not reach the
// queue, or whose workflow did not.
var ErrNotStarted = errors.New("the server could not start this pipeline: restart it")

// creating are the pipelines being created, restarted or approved: they are on their
// way to the queue.
var creating = inProgress{ids: make(map[int64]struct{})}

// hold keeps the sweep off a pipeline on its way to the queue, until release is
// called.
func hold(id int64) (release func()) {
	if !creating.start(id) {
		return func() {} // another holds it
	}
	return func() { creating.done(id) }
}

// unstartedSweep ends the pipelines that did not reach the queue, as when the server
// stopped before.
type unstartedSweep struct {
	// seen are those the last run found: what is on its way, or ends, is gone from
	// the list by the next one.
	seen map[int64]bool
}

// run ends those found by the last run too, at most SweepBatch of them.
func (s *unstartedSweep) run(ctx context.Context, end WorkflowEnd) error {
	left, err := end.Store.PipelinesLeftUnstarted()
	if err != nil {
		return err
	}
	seen := make(map[int64]bool, len(left))
	ended := 0
	for _, id := range left {
		if creating.has(id) {
			continue
		}
		seen[id] = true
		if !s.seen[id] || ended == SweepBatch {
			continue
		}
		ended++
		logger := log.With().Int64("pipeline_id", id).Logger()
		if err := EndUnstarted(ctx, end, id, false, ErrNotStarted); err != nil {
			logger.Error().Err(err).Msg("cannot end a pipeline that did not reach the queue")
			continue
		}
		logger.Warn().Msg("ended a pipeline that did not reach the queue")
	}
	s.seen = seen
	return nil
}

// EndUnstarted ends the pipeline of id with reason if it was stored and never
// reached the queue: it is still created, or pending with a workflow the queue
// has no task of, and no workflow of it started. Of one that did start, the
// workflows without a task end with that reason, which the pipeline tells too, and the
// others go on; those that depend on them see them killed. A pipeline the queue has, or
// that ended, stays as it is. With failed, creating it is known to have failed: the
// tasks stored of it, if any, do not count.
func EndUnstarted(ctx context.Context, end WorkflowEnd, id int64, failed bool, reason error) error {
	p, err := end.Store.GetPipeline(id)
	if err != nil || p.Status.IsDone() || p.Status == model.StatusBlocked {
		return err
	}
	workflows, err := end.Store.WorkflowGetTree(p)
	if err != nil {
		return err
	}
	started := p.Status == model.StatusRunning
	var queued, lost []*model.Workflow
	for _, w := range workflows {
		if w.State != model.StatusPending {
			// one that never started may be what this left, stopped halfway
			started = started || w.Started != 0 || w.State != model.StatusError
			continue
		}
		_, err := end.Store.TaskGet(fmt.Sprint(w.ID))
		switch {
		case failed || errors.Is(err, types.ErrRecordNotExist):
			lost = append(lost, w)
		case err != nil:
			return err
		default:
			queued = append(queued, w)
		}
	}
	if len(lost) == 0 && (started || len(queued) > 0) {
		return nil
	}

	// written before the queue is told: one that an agent starts, or that ended
	// between the reads above, its task deleted then, goes on, and so does what
	// depends on it
	ended, all, err := endAllUnstarted(end.Store, lost, reason)
	whole := all && !started
	if whole {
		var more []*model.Workflow
		var moreErr error
		more, whole, moreErr = endAllUnstarted(end.Store, queued, reason)
		ended, err = append(ended, more...), errors.Join(err, moreErr)
	}
	// nobody finds these again: an error does not keep the rest from being done
	errs := []error{err}
	if !whole && len(ended) > 0 {
		// before the queue is told: what depends on them may end the pipeline then
		errs = append(errs, tellLost(end.Store, p, reason))
	}
	errs = append(errs, evict(ctx, end.Store, ended))
	if whole {
		errs = append(errs, endWhole(ctx, end, p, ended, reason))
	} else {
		errs = append(errs, followLost(ctx, end, ended))
	}
	return errors.Join(errs...)
}

// endAllUnstarted ends the workflows with reason and returns those it did; all tells
// whether these are all: one that started or ended meanwhile is not.
func endAllUnstarted(_store store.Store, workflows []*model.Workflow, reason error) (ended []*model.Workflow, all bool, _ error) {
	var errs []error
	for _, w := range workflows {
		won, err := endUnstarted(_store, w, reason.Error())
		if err != nil {
			errs = append(errs, err)
		}
		if won {
			ended = append(ended, w)
		}
	}
	return ended, len(ended) == len(workflows), errors.Join(errs...)
}

// endWhole ends with reason a pipeline none of whose workflows started, once they
// ended. One canceled meanwhile stays so; one that an agent told to run meanwhile ends
// by the ends of its workflows.
func endWhole(ctx context.Context, end WorkflowEnd, p *model.Pipeline, ended []*model.Workflow, reason error) error {
	repo, err := end.Store.GetRepo(p.RepoID)
	if err != nil {
		return err
	}
	if p.Workflows, err = end.Store.WorkflowGetTree(p); err != nil {
		return err
	}
	end.endedWhole(log.Logger, p.ID)
	p.Status, p.Errors = model.StatusError, pipeline_errors.GetPipelineErrors(reason)
	p.Started = time.Now().Unix()
	p.Finished = p.Started
	won, err := end.Store.PipelineEndUnstarted(p)
	if err != nil {
		return err
	}
	if !won {
		now, err := end.Store.GetPipeline(p.ID)
		if err != nil || now.Status.IsDone() {
			return err
		}
		return errors.Join(tellLost(end.Store, now, reason), followLost(ctx, end, ended))
	}
	if end.Statuses != nil {
		end.Statuses.Pipeline(p.ID)
	}
	if err := end.Publisher.PublishPipelineEvent(ctx, repo, p); err != nil {
		log.Error().Err(err).Int64("pipeline_id", p.ID).Msg("cannot tell of the end of a pipeline that did not start")
	}
	return nil
}

// tellLost has a pipeline that goes on tell reason, once, why workflows of it ended.
func tellLost(_store store.Store, p *model.Pipeline, reason error) error {
	if slices.ContainsFunc(p.Errors, func(e *pipeline_errors.PipelineError) bool { return e != nil && e.Message == reason.Error() }) {
		return nil
	}
	p.Errors = append(p.Errors, pipeline_errors.GetPipelineErrors(reason)...)
	_, err := _store.PipelineErrorsUpdate(p)
	return err
}

// followLost follows the ends of the workflows of a pipeline that never reached the
// queue, while others of it did.
func followLost(ctx context.Context, end WorkflowEnd, ended []*model.Workflow) error {
	var errs []error
	for _, w := range ended {
		errs = append(errs, end.follow(ctx, log.Logger, w))
	}
	return errors.Join(errs...)
}

// DropUnstarted deletes a pipeline whose creation failed, as if it was never
// made, with the tasks stored of it.
func DropUnstarted(ctx context.Context, _store store.Store, repo *model.Repo, p *model.Pipeline) error {
	workflows, err := _store.WorkflowGetTree(p)
	if err != nil {
		return err
	}
	if err := evict(ctx, _store, workflows); err != nil {
		return err
	}
	if err := Delete(_store, repo, p); err != nil && !errors.Is(err, types.ErrRecordNotExist) {
		return err
	}
	return nil
}

// evict takes the tasks of the workflows, those there are, from the queue and the
// store.
func evict(ctx context.Context, _store store.Store, workflows []*model.Workflow) error {
	ids := make([]string, 0, len(workflows))
	for _, w := range workflows {
		ids = append(ids, fmt.Sprint(w.ID))
	}
	if _, err := server.Config.Services.Scheduler.CancelWorkflows(ctx, ids, false); err != nil && !errors.Is(err, queue.ErrNotFound) {
		return err
	}
	// the queue tells that it has none of a task also when its delete failed
	for _, id := range ids {
		if err := _store.TaskDelete(id); err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			return err
		}
	}
	return nil
}
