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

// Package backfill goes over the pipelines of which the server has not kept
// something, a batch at a time, by background jobs whose progress is stored:
// once over those that ended before it kept that of each, the newest first,
// and now and then over those missed since.
package backfill

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
)

const (
	// Batch pipelines are done by one run, the runs Pause apart, so that the
	// jobs of the pipelines that end go between.
	Batch = 100
	Pause = time.Second
	// Grace is how long after its end a pipeline is left to its own job, and
	// what is written after that end is waited for.
	Grace = 10 * time.Minute

	// How long it may take, and how many of its runs may fail.
	waitFor     = 30 * 24 * time.Hour
	maxAttempts = 50
)

// Store keeps the progress.
type Store interface {
	BackfillGet(key string) (model.Backfill, error)
	BackfillSet(key string, progress model.Backfill) error
}

// Backfill goes over the pipelines of the last Days before its first run.
type Backfill struct {
	// Key names the progress in the store, Kind the job, and KindMissed that
	// which looks for those missed.
	Key, Kind, KindMissed string
	Days                  int64
	Store                 Store
	// Left lists at most limit pipelines not done yet, the newest first, with
	// their ids and the times they were created: since, with an id below
	// beforeID, ended whole before endedBefore.
	Left func(ctx context.Context, since, beforeID, endedBefore int64, limit int) ([]*model.Pipeline, error)
	// Missed lists as Left does those that ended whole from endedFrom, up to
	// but not at endedBefore, the last to end first, with the times they ended;
	// of those that ended at endedBefore, the ones with an id below beforeID too.
	Missed func(ctx context.Context, endedFrom, endedBefore, beforeID int64, limit int) ([]*model.Pipeline, error)
	// Count counts those not done of the pipelines created since that ended
	// whole before endedBefore: it gives how many ended before givenUp.
	Count func(ctx context.Context, since, endedBefore, givenUp int64) (int64, error)
	// Do does one, once; NotYet for one that did not end whole, which is left
	// to its own job. An error of what it writes is a transient.WriteError.
	Do  func(ctx context.Context, pipelineID int64) error
	Now func() time.Time

	givenUp atomic.Int64 // as last told
}

// Register has the runner run it.
func (b *Backfill) Register(r *jobs.Runner) error {
	return errors.Join(
		r.Handle(b.Kind, b.run, jobs.KindOptions{FirstRetry: Pause, WaitFor: waitFor, MaxAttempts: maxAttempts}),
		r.Handle(b.KindMissed, b.missed, jobs.KindOptions{FirstRetry: Pause, WaitFor: missedWaitFor}),
	)
}

// Run queues, now and every hour, the job for those missed, and that for the
// history until it is done, until ctx ends. Two servers queue one job.
func (b *Backfill) Run(ctx context.Context, q jobs.Enqueuer) { b.runEvery(ctx, q, missedEvery) }

func (b *Backfill) runEvery(ctx context.Context, q jobs.Enqueuer, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := b.Queue(q); err != nil {
			log.Error().Err(err).Str("kind", b.Kind).Msg("backfill: cannot queue the history")
		}
		if _, err := q.Enqueue(b.KindMissed, "missed", struct{}{}, Pause); err != nil {
			log.Error().Err(err).Str("kind", b.KindMissed).Msg("backfill: cannot queue those missed")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Queue queues it unless it is done, or queued already; one given up is tried
// again.
func (b *Backfill) Queue(q jobs.Enqueuer) error {
	progress, err := b.Store.BackfillGet(b.Key)
	if err != nil || progress.Done {
		return err
	}
	_, err = q.Enqueue(b.Kind, "history", struct{}{}, Pause)
	return err
}

// run does the next batch, and answers NotYet, to be run again, until all are
// done.
func (b *Backfill) run(ctx context.Context, _ jobs.Job) error {
	h, err := b.Store.BackfillGet(b.Key)
	if err != nil || h.Done {
		return err
	}
	logger := log.With().Str("kind", b.Kind).Logger()
	now := b.Now()
	if h.Since == 0 {
		today := model.StatsDayOf(now.Unix())
		h = model.Backfill{Since: today - b.Days*model.DaySeconds, Before: math.MaxInt64, Whole: today + model.DaySeconds}
		logger.Info().Str("since", dateOf(h.Since)).Msg("backfill: begins with the pipelines that ended before")
	}
	pipelines, err := b.Left(ctx, h.Since, h.Before, now.Add(-Grace).Unix(), Batch)
	if err != nil {
		return err
	}
	whole := h.Whole
	if err := Each(ctx, b.Store, b.Key, pipelines, func(ctx context.Context, p *model.Pipeline) error {
		// the older ones of its day are not done yet
		h.Whole, h.Before = min(h.Whole, model.StatsDayOf(p.Created)+model.DaySeconds), p.ID
		return b.Do(ctx, p.ID)
	}); err != nil {
		return err
	}
	if h.Done = len(pipelines) < Batch; h.Done {
		h.Whole = h.Since
	}
	if err := b.Store.BackfillSet(b.Key, h); err != nil {
		return err
	}
	for day := whole - model.DaySeconds; day >= h.Whole; day -= model.DaySeconds {
		logger.Info().Str("day", dateOf(day)).Msg("backfill: a day is done")
	}
	if !h.Done {
		return jobs.NotYet(fmt.Errorf("done down to pipeline %d", h.Before))
	}
	logger.Info().Str("since", dateOf(h.Since)).Msg("backfill: done")
	return nil
}

// Each has do done of each pipeline. One that cannot be read, or whose values
// the database refuses, keeps none of the others: it is logged, and passed
// over, as is one that did not end whole. An error is that of ctx, or of a
// store that fails: no pipeline is passed over for it.
func Each(ctx context.Context, s Store, key string, pipelines []*model.Pipeline, do func(context.Context, *model.Pipeline) error) error {
	for _, p := range pipelines {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := do(ctx, p)
		if err == nil || jobs.IsNotYet(err) {
			continue
		}
		err = fmt.Errorf("pipeline %d: %w", p.ID, err)
		if ctx.Err() != nil || transient.IsStoreFailure(err) {
			return err
		}
		if _, asked := s.BackfillGet(key); asked != nil {
			return errors.Join(err, asked)
		}
		log.Error().Err(err).Int64("pipeline_id", p.ID).Str("of", key).Msg("backfill: a pipeline is passed over")
	}
	return nil
}

func dateOf(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.DateOnly) }
