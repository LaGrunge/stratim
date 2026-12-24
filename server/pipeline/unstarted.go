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
	started := false
	var pending, lost []*model.Workflow
	for _, w := range workflows {
		switch w.State {
		case model.StatusPending:
			pending = append(pending, w)
			_, err := end.Store.TaskGet(fmt.Sprint(w.ID))
			switch {
			case failed || errors.Is(err, types.ErrRecordNotExist):
				lost = append(lost, w)
			case err != nil:
				return err
			}
		default:
			// one that never started may be what this left, stopped halfway
			started = started || w.Started != 0 || w.State != model.StatusError
		}
	}

	switch {
	case started:
		return endLost(ctx, end, p, lost, reason)
	case len(lost) == 0 && len(pending) > 0:
		return nil
	}

	if err := evict(ctx, end.Store, pending); err != nil {
		return err
	}
	for _, w := range pending {
		// failed, not skipped: a restart of the failed workflows runs them
		won, err := endWorkflow(end.Store, w, model.StatusError, reason.Error())
		if err != nil {
			return err
		}
		if !won {
			return fmt.Errorf("workflow %d started meanwhile", w.ID)
		}
	}
	repo, err := end.Store.GetRepo(p.RepoID)
	if err != nil {
		return err
	}
	if p.Workflows, err = end.Store.WorkflowGetTree(p); err != nil {
		return err
	}
	ended, err := UpdateToStatusError(InjectWorkflowEnd(ctx, end), end.Store, *p, reason)
	if err != nil {
		return err
	}
	if end.Statuses != nil {
		end.Statuses.Pipeline(ended.ID)
	}
	if err := end.Publisher.PublishPipelineEvent(ctx, repo, ended); err != nil {
		log.Error().Err(err).Int64("pipeline_id", ended.ID).Msg("cannot tell of the end of a pipeline that did not start")
	}
	return nil
}

// endLost ends the workflows of a pipeline that never reached the queue, while others
// of it did, with reason.
func endLost(ctx context.Context, end WorkflowEnd, p *model.Pipeline, lost []*model.Workflow, reason error) error {
	if len(lost) == 0 {
		return nil
	}
	// the queue first: were it not told after their end, nobody would find them again,
	// and it would run or hold what depends on them
	if err := evict(ctx, end.Store, lost); err != nil {
		return err
	}
	if !slices.ContainsFunc(p.Errors, func(e *pipeline_errors.PipelineError) bool { return e != nil && e.Message == reason.Error() }) {
		p.Errors = append(p.Errors, pipeline_errors.GetPipelineErrors(reason)...)
		if _, err := end.Store.PipelineErrorsUpdate(p); err != nil {
			return err
		}
	}
	var errs []error
	for _, w := range lost {
		errs = append(errs, end.endBy(ctx, log.Logger, w, func(_store store.Store, w *model.Workflow) (bool, error) {
			// an error, not killed: the pipeline did not end as asked to
			return endWorkflow(_store, w, model.StatusError, reason.Error())
		}))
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
