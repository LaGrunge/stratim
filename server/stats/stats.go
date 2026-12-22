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

// Package stats counts what the pipelines took, by UTC days: each once, by a
// background job when it ended whole. What was missed is looked for now and
// then, and the last weeks before the first start are counted once, by the
// same count.
package stats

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
	// KindPipeline counts a pipeline.
	KindPipeline = "stats.pipeline"
	// KindMissed counts the pipelines whose job was lost, or never queued.
	KindMissed = "stats.missed"
	// KindHistory counts the pipelines from before the first start.
	KindHistory = "stats.history"
)

const (
	// The wait after a pipeline's end before it is counted: the end is
	// written right after the job is queued.
	countDelay = 2 * time.Second

	// The pipelines that ended within missedWindow, but for the last
	// backfill.Grace, are looked for every missedEvery.
	missedEvery  = time.Hour
	missedWindow = 3 * 24 * time.Hour
	missedBatch  = 100
)

// Store is what the counting needs of the store.
type Store interface {
	GetPipeline(id int64) (*model.Pipeline, error)
	GetRepo(id int64) (*model.Repo, error)
	WorkflowGetTree(*model.Pipeline) ([]*model.Workflow, error)
	AgentFind(id int64) (*model.Agent, error)
	StatsAdd(ctx context.Context, p *model.StatsPipeline, days []*model.StatsDay) (bool, error)
	StatsUncounted(ctx context.Context, since, beforeID, endedBefore int64, limit int) ([]*model.Pipeline, error)
	StatsMissed(ctx context.Context, endedFrom, endedBefore int64, limit int) ([]*model.Pipeline, error)
	backfill.Store
}

type payload struct {
	Pipeline int64 `json:"pipeline"`
}

// Enqueue queues the count of a pipeline that ends whole. Queued again, it is
// counted once.
func Enqueue(q jobs.Enqueuer, pipelineID int64) error {
	_, err := q.Enqueue(KindPipeline, fmt.Sprintf("pipeline:%d", pipelineID), payload{Pipeline: pipelineID}, countDelay)
	return err
}

// Register has the runner count pipelines into s.
func Register(r *jobs.Runner, s Store) error {
	c := &counter{store: s, now: time.Now}
	return errors.Join(
		r.Handle(KindPipeline, c.pipeline, jobs.KindOptions{}),
		r.Handle(KindMissed, c.missed, jobs.KindOptions{}),
		c.history().Register(r),
	)
}

// Run queues, now and every hour, the count of the pipelines missed, and that
// of the history until it is done, until ctx ends. Two servers queue one job.
func Run(ctx context.Context, q jobs.Enqueuer, s Store) {
	runEvery(ctx, q, s, missedEvery)
}

func runEvery(ctx context.Context, q jobs.Enqueuer, s Store, every time.Duration) {
	history := (&counter{store: s, now: time.Now}).history()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := history.Queue(q); err != nil {
			log.Error().Err(err).Msg("stats: cannot queue the count of the history")
		}
		if _, err := q.Enqueue(KindMissed, "missed", struct{}{}, backfill.Pause); err != nil {
			log.Error().Err(err).Msg("stats: cannot queue the count of the pipelines missed")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

type counter struct {
	store Store
	now   func() time.Time
}

func (c *counter) pipeline(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	return c.count(ctx, p.Pipeline)
}

// count counts the pipeline, once; NotYet until it ended whole. One gone,
// with its repo or not, is not counted.
func (c *counter) count(ctx context.Context, id int64) error {
	p, err := c.store.GetPipeline(id)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.Status == model.StatusDeclined {
		return nil
	}
	if p.Workflows, err = c.store.WorkflowGetTree(p); err != nil {
		return err
	}
	if len(p.Workflows) == 0 && p.Status != model.StatusError {
		// deleted with its workflows meanwhile, those first?
		if again, err := c.store.GetPipeline(id); errors.Is(err, types.ErrRecordNotExist) {
			return nil
		} else if err != nil {
			return err
		} else if again.Started > 0 {
			return jobs.NotYet(fmt.Errorf("pipeline %d started, and has no workflow", id))
		}
	}
	if !p.EndedWhole() {
		return jobs.NotYet(fmt.Errorf("pipeline %d is %s, or a workflow of it runs", p.ID, p.Status))
	}
	for _, w := range p.Workflows {
		if w.StepsLeft() && c.now().Before(time.Unix(max(w.Finished, p.Finished), 0).Add(backfill.Grace)) {
			return jobs.NotYet(fmt.Errorf("a step of workflow %d of pipeline %d has not ended", w.ID, p.ID))
		}
	}
	repo, err := c.store.GetRepo(p.RepoID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	archs, err := c.archs(p.Workflows)
	if err != nil {
		return err
	}
	row, days := count(repo, p, func(w *model.Workflow) string { return archs[w.ID] })
	_, err = c.store.StatsAdd(ctx, row, days)
	return transient.WriteError(err)
}

// archs are the architectures the workflows ran on, by id: of the platform
// kept with each as it started, or of its agent, if that is still there.
func (c *counter) archs(workflows []*model.Workflow) (map[int64]string, error) {
	archs := make(map[int64]string, len(workflows))
	agents := make(map[int64]string)
	for _, w := range workflows {
		platform := w.Platform
		if platform == "" && w.AgentID > 0 {
			var ok bool
			if platform, ok = agents[w.AgentID]; !ok {
				agent, err := c.store.AgentFind(w.AgentID)
				switch {
				case err == nil:
					platform = agent.Platform
				case !errors.Is(err, types.ErrRecordNotExist):
					return nil, err
				}
				agents[w.AgentID] = platform
			}
		}
		archs[w.ID] = archOfPlatform(platform)
	}
	return archs, nil
}

// missed counts the pipelines that ended a while ago and were not counted.
func (c *counter) missed(ctx context.Context, _ jobs.Job) error {
	now := c.now()
	pipelines, err := c.store.StatsMissed(ctx, now.Add(-missedWindow).Unix(), now.Add(-backfill.Grace).Unix(), missedBatch)
	if err != nil {
		return err
	}
	return backfill.Each(ctx, c.store, model.StatsHistory, pipelines, func(ctx context.Context, p *model.Pipeline) error {
		return c.count(ctx, p.ID)
	})
}

// history counts the pipelines from before the first start.
func (c *counter) history() *backfill.Backfill {
	return &backfill.Backfill{
		Key: model.StatsHistory, Kind: KindHistory, Days: model.StatsHistoryDays,
		Store: c.store, Left: c.store.StatsUncounted, Do: c.count, Now: c.now,
	}
}
