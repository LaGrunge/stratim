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

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// EndUnstarted ends the pipeline of id with reason if it was stored and never
// reached the queue: it is still created, or pending with a workflow the queue
// has no task of, and no workflow of it started. Of one that did start, the
// workflows without a task are killed, and the others go on. A pipeline the
// queue has, or that ended, stays as it is. With failed, creating it is known to
// have failed: the tasks stored of it, if any, do not count.
func EndUnstarted(ctx context.Context, end WorkflowEnd, id int64, failed bool, reason error) error {
	p, err := end.Store.GetPipeline(id)
	if err != nil || p.Status.IsDone() {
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
		case model.StatusSkipped:
			// as this leaves them, if it was stopped halfway
		default:
			started = true
		}
	}

	switch {
	case started:
		var errs []error
		for _, w := range lost {
			errs = append(errs, end.KillAndEnd(ctx, log.Logger, w))
		}
		return errors.Join(errs...)
	case len(lost) == 0 && len(pending) > 0:
		return nil
	}

	if err := evict(ctx, end.Store, pending); err != nil {
		return err
	}
	for _, w := range pending {
		_, won, err := UpdateWorkflowToStatusSkipped(end.Store, *w)
		if err != nil {
			return err
		}
		if !won {
			return fmt.Errorf("workflow %d started meanwhile", w.ID)
		}
		for _, step := range w.Children {
			if _, _, err := UpdateStepToStatusSkipped(end.Store, *step, 0, model.StatusCanceled); err != nil {
				return err
			}
		}
	}
	repo, err := end.Store.GetRepo(p.RepoID)
	if err != nil {
		return err
	}
	if p.Workflows, err = end.Store.WorkflowGetTree(p); err != nil {
		return err
	}
	return updatePipelineWithErr(ctx, end.Store, p, repo, reason)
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
