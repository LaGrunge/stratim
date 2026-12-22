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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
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

	// HistoryDays are the days before the first start that are counted.
	HistoryDays = 28
	// The progress of the history is kept in the server's config.
	historyKey = "stats-history"
	// The history is counted historyBatch pipelines at a time, historyPause
	// apart, by one worker: the jobs of the pipelines that end go between.
	historyBatch = 100
	historyPause = time.Second
	// How long the history may take, and how many of its runs may fail.
	historyWaitFor  = 30 * 24 * time.Hour
	historyAttempts = 50

	// The pipelines created within missedWindow that ended missedGrace ago
	// are looked for every missedEvery.
	missedEvery  = time.Hour
	missedWindow = 3 * 24 * time.Hour
	missedGrace  = 10 * time.Minute
	missedBatch  = 100
)

// Store is what the counting needs of the store.
type Store interface {
	GetPipeline(id int64) (*model.Pipeline, error)
	GetRepo(id int64) (*model.Repo, error)
	WorkflowGetTree(*model.Pipeline) ([]*model.Workflow, error)
	AgentFind(id int64) (*model.Agent, error)
	StatsAdd(ctx context.Context, p *model.StatsPipeline, days []*model.StatsDay) (bool, error)
	StatsUncounted(since, beforeID, endedBefore int64, limit int) ([]int64, error)
	ServerConfigGet(key string) (string, error)
	ServerConfigSet(key, value string) error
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
		r.Handle(KindHistory, c.history, jobs.KindOptions{
			FirstRetry: historyPause, WaitFor: historyWaitFor, MaxAttempts: historyAttempts,
		}),
	)
}

// Run queues the count of the history, unless it was counted, and then, now
// and every hour, of the pipelines missed, until ctx ends. Two servers queue
// one job.
func Run(ctx context.Context, q jobs.Enqueuer, s Store) {
	h, err := readHistory(s)
	if err == nil && !h.Done {
		_, err = q.Enqueue(KindHistory, "history", struct{}{}, historyPause)
	}
	if err != nil {
		// queued at the next start
		log.Error().Err(err).Msg("stats: cannot queue the count of the history")
	}
	tick := time.NewTicker(missedEvery)
	defer tick.Stop()
	for {
		if _, err := q.Enqueue(KindMissed, "missed", struct{}{}, historyPause); err != nil {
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
	if !endedWhole(p) {
		return jobs.NotYet(fmt.Errorf("pipeline %d is %s, or a workflow of it runs", p.ID, p.Status))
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
	return err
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
	ids, err := c.store.StatsUncounted(now.Add(-missedWindow).Unix(), math.MaxInt64, now.Add(-missedGrace).Unix(), missedBatch)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// one that fails keeps none of the others
		if err := c.count(ctx, id); err != nil && !jobs.IsNotYet(err) {
			errs = append(errs, fmt.Errorf("count pipeline %d: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// history is how far the count of the pipelines from before the first start
// is: from the newest to the oldest.
type history struct {
	// Since is the first day counted, unix seconds.
	Since int64 `json:"since"`
	// Before is the id of the last pipeline counted: those below are not yet.
	Before int64 `json:"before"`
	// Whole is the first day of which every pipeline is counted.
	Whole int64 `json:"whole"`
	Done  bool  `json:"done"`
}

type configReader interface {
	ServerConfigGet(key string) (string, error)
}

// readHistory reads the progress stored; none yet, its zero.
func readHistory(s configReader) (history, error) {
	var h history
	value, err := s.ServerConfigGet(historyKey)
	if errors.Is(err, types.ErrRecordNotExist) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	return h, json.Unmarshal([]byte(value), &h)
}

// CountedSince is the first day, unix seconds, since which every day is
// counted; 0 when none is yet. It moves back while the history is counted.
func CountedSince(s configReader) (int64, error) {
	h, err := readHistory(s)
	return h.Whole, err
}

// history counts the next pipelines of the history, and answers NotYet, to be
// run again, until all are. A pipeline it finds running is counted when it
// ends, as any.
func (c *counter) history(ctx context.Context, _ jobs.Job) error {
	h, err := readHistory(c.store)
	if err != nil {
		return err
	}
	if h.Done {
		return nil
	}
	now := c.now().Unix()
	if h.Since == 0 {
		today := model.StatsDayOf(now)
		h = history{Since: today - HistoryDays*model.DaySeconds, Before: math.MaxInt64, Whole: today + model.DaySeconds}
	}
	ids, err := c.store.StatsUncounted(h.Since, h.Before, now+1, historyBatch)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p, err := c.store.GetPipeline(id)
		if err == nil {
			// the older ones of its day are not counted yet
			h.Whole = min(h.Whole, model.StatsDayOf(p.Created)+model.DaySeconds)
		} else if !errors.Is(err, types.ErrRecordNotExist) {
			return err
		}
		if err := c.count(ctx, id); err != nil && !jobs.IsNotYet(err) {
			return fmt.Errorf("count pipeline %d: %w", id, err)
		}
		h.Before = id
	}
	if h.Done = len(ids) < historyBatch; h.Done {
		h.Whole = h.Since
	}
	value, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if err := c.store.ServerConfigSet(historyKey, string(value)); err != nil {
		return err
	}
	if !h.Done {
		return jobs.NotYet(fmt.Errorf("counted down to pipeline %d", h.Before))
	}
	log.Info().Time("since", time.Unix(h.Since, 0)).Msg("stats: the history is counted")
	return nil
}
