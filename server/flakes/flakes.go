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

// Package flakes keeps how the steps of each workflow did as it ends, by a
// background job, for the store to tell which of those that failed were
// flakes: failed on code they passed on too, whichever came first. What was
// missed is looked for now and then, and the last weeks before the first
// start are kept once, by the same rules.
package flakes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/backfill"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// The kinds of the jobs.
const (
	// KindWorkflow keeps the steps of a workflow.
	KindWorkflow = "flakes.workflow"
	// KindMissed keeps those of the workflows whose job was lost, or never
	// queued.
	KindMissed = "flakes.missed"
	// KindHistory keeps those from before the first start.
	KindHistory = "flakes.history"
)

const (
	// The wait after a workflow's end before its steps are kept: the ends of
	// some may be written after it.
	keepDelay = 2 * time.Second

	// The pipelines that ended within missedWindow, but for the last
	// backfill.Grace, are looked for every missedEvery.
	missedEvery  = time.Hour
	missedWindow = 3 * 24 * time.Hour
	missedBatch  = 100
)

// Store is what the keeping needs of the store.
type Store interface {
	GetPipeline(id int64) (*model.Pipeline, error)
	GetPipelineNumber(repo *model.Repo, number int64) (*model.Pipeline, error)
	WorkflowGetTree(*model.Pipeline) ([]*model.Workflow, error)
	ConfigsForPipeline(pipelineID int64) ([]*model.Config, error)
	FlakesAdd(ctx context.Context, run *model.FlakeRun) (bool, error)
	FlakesUnkept(ctx context.Context, since, beforeID, endedBefore int64, limit int) ([]*model.Pipeline, error)
	FlakesMissed(ctx context.Context, endedFrom, endedBefore int64, limit int) ([]*model.Pipeline, error)
	backfill.Store
}

type payload struct {
	Pipeline int64 `json:"pipeline"`
	Workflow int64 `json:"workflow"`
}

// Enqueue queues the keeping of the steps of a workflow that ended. Queued
// again, they are kept once.
func Enqueue(q jobs.Enqueuer, pipelineID, workflowID int64) error {
	_, err := q.Enqueue(KindWorkflow, fmt.Sprintf("workflow:%d", workflowID), payload{Pipeline: pipelineID, Workflow: workflowID}, keepDelay)
	return err
}

// Register has the runner keep steps into s, with what tells the image of the
// clone a workflow gets that names none.
func Register(r *jobs.Runner, s Store, clonePlugin func() string) error {
	k := &keeper{store: s, clonePlugin: clonePlugin, now: time.Now}
	return errors.Join(
		r.Handle(KindWorkflow, k.workflow, jobs.KindOptions{}),
		r.Handle(KindMissed, k.missed, jobs.KindOptions{}),
		k.history().Register(r),
	)
}

// Run queues, now and every hour, the keeping of the workflows missed, and
// that of the history until it is done, until ctx ends. Two servers queue one
// job.
func Run(ctx context.Context, q jobs.Enqueuer, s Store) {
	runEvery(ctx, q, s, missedEvery)
}

func runEvery(ctx context.Context, q jobs.Enqueuer, s Store, every time.Duration) {
	history := (&keeper{store: s, now: time.Now}).history()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := history.Queue(q); err != nil {
			log.Error().Err(err).Msg("flakes: cannot queue the keeping of the history")
		}
		if _, err := q.Enqueue(KindMissed, "missed", struct{}{}, backfill.Pause); err != nil {
			log.Error().Err(err).Msg("flakes: cannot queue the keeping of the workflows missed")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

type keeper struct {
	store       Store
	clonePlugin func() string
	now         func() time.Time
}

func (k *keeper) workflow(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	return k.keep(ctx, p.Pipeline, p.Workflow)
}

// keep keeps the steps of a workflow of the pipeline, or of all when 0, each
// once: NotYet until they ended. Those of a pipeline that is gone are not
// kept, nor those of a workflow that never ran.
func (k *keeper) keep(ctx context.Context, pipelineID, workflowID int64) error {
	p, err := k.store.GetPipeline(pipelineID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	workflows, err := k.store.WorkflowGetTree(p)
	if err != nil {
		return err
	}
	of := &told{store: k.store, pipeline: p}
	var errs []error
	for _, w := range workflows {
		if workflowID != 0 && w.ID != workflowID || w.Started == 0 && !w.Running() {
			continue
		}
		if w.Running() {
			errs = append(errs, jobs.NotYet(fmt.Errorf("workflow %d of pipeline %d is %s", w.ID, p.ID, w.State)))
			continue
		}
		if w.StepsLeft() && k.now().Before(time.Unix(w.Finished, 0).Add(backfill.Grace)) {
			errs = append(errs, jobs.NotYet(fmt.Errorf("a step of workflow %d of pipeline %d has not ended", w.ID, p.ID)))
			continue
		}
		run, err := k.runOf(of, w)
		if err != nil {
			return err
		}
		if _, err := k.store.FlakesAdd(ctx, run); err != nil {
			if err = transient.WriteError(err); transient.IsStoreFailure(err) {
				return err
			}
			// one refused keeps none of the others
			errs = append(errs, fmt.Errorf("workflow %d: %w", w.ID, err))
		}
	}
	return joined(errs)
}

// joined is NotYet only if each is: one that failed is told.
func joined(errs []error) error {
	var failed []error
	for _, err := range errs {
		if !jobs.IsNotYet(err) {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 || len(errs) == 0 {
		return errors.Join(failed...)
	}
	return errs[0]
}

// missed keeps the steps of the workflows of pipelines that ended a while ago
// and are not kept.
func (k *keeper) missed(ctx context.Context, _ jobs.Job) error {
	now := k.now()
	pipelines, err := k.store.FlakesMissed(ctx, now.Add(-missedWindow).Unix(), now.Add(-backfill.Grace).Unix(), missedBatch)
	if err != nil {
		return err
	}
	return backfill.Each(ctx, k.store, model.FlakesHistory, pipelines, func(ctx context.Context, p *model.Pipeline) error {
		return k.keep(ctx, p.ID, 0)
	})
}

// history keeps the steps of the pipelines from before the first start.
func (k *keeper) history() *backfill.Backfill {
	return &backfill.Backfill{
		Key: model.FlakesHistory, Kind: KindHistory, Days: model.FlakesHistoryDays, Store: k.store, Left: k.store.FlakesUnkept,
		Do: func(ctx context.Context, pipelineID int64) error { return k.keep(ctx, pipelineID, 0) }, Now: k.now,
	}
}
