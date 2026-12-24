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

package cron

// A cron that cannot start is tried again. Taking a run that is due, the
// scheduler writes down with the next one that the cron owes it (Cron.DueAt),
// until its pipeline is stored or it is given up. Every step is saved only if
// nobody changed what the cron owes since it was read (CronSetRun): of two
// servers, or two rounds, one makes the pipeline.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// A cron that cannot start is tried again for retryFor, unless its next run
	// is due before.
	retryFor = 2 * time.Hour
	// It is tried again after a minute, then twice as long each time,
	// maxRetryWait at most.
	maxRetryWait = 15 * time.Minute
	// A try is over after tryLease: a server that ended meanwhile is not waited
	// for. The forge has askTimeout of it to tell the head of the branch.
	tryLease   = 5 * time.Minute
	askTimeout = time.Minute
	// A schedule that gives no next time is looked at again after badSchedule.
	badSchedule = time.Hour
	// The last try is due at the end of retryFor, and made up to retryGrace
	// after: the scheduler comes each minute, and a round takes its while.
	retryGrace = 15 * time.Minute
)

// The run is not owed any more, or another makes it.
var errTaken = errors.New("the run of the cron was taken over, or is not wanted any more")

// missedError is why a cron cannot start.
type missedError struct {
	reason model.CronMissed
	err    error
}

func missed(reason model.CronMissed, err error) error { return &missedError{reason, err} }

// MissedReason is why the cron cannot start, of an error of CreatePipeline.
func MissedReason(err error) (model.CronMissed, bool) {
	m, ok := errors.AsType[*missedError](err)
	if !ok {
		return "", false
	}
	return m.reason, true
}

func (e *missedError) Error() string { return e.err.Error() }
func (e *missedError) Unwrap() error { return e.err }

// round is one round of the scheduler, begun at now.
type round struct {
	store store.Store
	now   time.Time
	began time.Time
}

// time is now, as long after as the round takes.
func (r *round) time() time.Time { return r.now.Add(time.Since(r.began)) }

// set changes when the cron runs, unless another did.
func (r *round) set(cron *model.Cron, change func(*model.Cron)) (bool, error) {
	is := *cron
	change(&is)
	set, err := r.store.CronSetRun(cron, &is)
	if set && err == nil {
		*cron = is
		server.Config.Services.Board.HeadsChanged(cron.RepoID)
	}
	return set, err
}

// start runs a cron whose next run is due.
func (r *round) start(ctx context.Context, cron *model.Cron) error {
	log.Trace().Msgf("cron: run id[%d]", cron.ID)
	if cron.DueAt != 0 {
		// the run before is dropped now, unless its pipeline is there
		made, err := r.store.CronRunMade(cron)
		switch {
		case err == nil && cron.RetryAt > r.now.Unix():
			return nil // another may be making it: the next round, or the one after
		case err == nil:
			if err := r.settle(ctx, cron, made, false); err != nil {
				return err
			}
		case !errors.Is(err, store_types.ErrRecordNotExist):
			return err
		}
	}
	next, scheduleErr := CalcNewNext(cron.Schedule, cron.Timezone, r.now)
	set, err := r.set(cron, func(c *model.Cron) {
		c.OweNone() // not the one before either
		if scheduleErr != nil {
			c.MissedAt, c.MissedReason = c.NextExec, model.CronMissedSchedule
			c.NextExec = r.now.Add(badSchedule).Unix()
			return
		}
		c.DueAt, c.NextExec = c.NextExec, next.Unix()
		c.RetryAt, c.RetryUntil = r.time().Add(tryLease).Unix(), r.now.Add(retryFor).Unix()
	})
	if err := errors.Join(scheduleErr, err); err != nil || !set {
		return err
	}
	return r.try(ctx, cron)
}

// retry runs a cron that owes a run.
func (r *round) retry(ctx context.Context, cron *model.Cron) error {
	set, err := r.set(cron, r.hold)
	if err != nil || !set {
		return err
	}
	// a server may have ended after it made the pipeline and before it told so
	made, err := r.store.CronRunMade(cron)
	switch {
	case err == nil:
		return r.settle(ctx, cron, made, false)
	case !errors.Is(err, store_types.ErrRecordNotExist):
		return errors.Join(err, r.failed(cron, model.CronMissedStore))
	case r.time().After(time.Unix(cron.RetryUntil, 0).Add(retryGrace)):
		// nobody was there to try it again while there was time
		reason := model.CronMissedStopped
		if cron.MissedAt == cron.DueAt {
			reason = cron.MissedReason
		}
		return r.giveUp(cron, reason)
	}
	return r.try(ctx, cron)
}

// hold keeps the others from the run for a while.
func (r *round) hold(c *model.Cron) {
	c.RetryAt = max(r.time().Add(tryLease).Unix(), c.RetryAt+1) // it has to change
}

// try makes the pipeline of the run the cron owes, held by this round.
func (r *round) try(ctx context.Context, cron *model.Cron) error {
	var stored *model.Pipeline
	err := r.create(ctx, cron, func(p *model.Pipeline) { stored = p })
	switch {
	case err == nil:
		return r.started(cron)
	case errors.Is(err, errTaken):
		return nil
	case ctx.Err() != nil:
		// the server stops: tried again once it is back
		return errors.Join(err, r.putOff(ctx, cron, stored))
	case errors.Is(err, pipeline.ErrNoConfig):
		return r.giveUp(cron, model.CronMissedNoConfig)
	case errors.Is(err, pipeline.ErrNeverRuns):
		return r.giveUp(cron, model.CronMissedFiltered)
	case errors.Is(err, pipeline.ErrFiltered):
		// nothing was to run this time
		return r.started(cron)
	case stored != nil:
		// it is there, and tells what is wrong: no second one
		return errors.Join(err, r.settle(ctx, cron, stored, true))
	}
	reason := model.CronMissedStore
	if m, ok := errors.AsType[*missedError](err); ok {
		reason = m.reason
	}
	return errors.Join(err, r.failed(cron, reason))
}

func (r *round) create(ctx context.Context, cron *model.Cron, stored func(*model.Pipeline)) error {
	askCtx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	repo, p, err := CreatePipeline(askCtx, r.store, cron, cron.DueAt)
	if err != nil {
		return err
	}
	_, err = pipeline.Create(ctx, r.store, repo, p, pipeline.Stoppable(), pipeline.OnStored(stored), pipeline.BeforeStore(func() error {
		// the forge may have taken long
		set, err := r.set(cron, r.hold)
		if err == nil && !set {
			err = errTaken
		}
		return err
	}))
	return err
}

// putOff has the run tried again by the next round, and drops its pipeline, if it
// was stored: it did not reach the queue.
func (r *round) putOff(ctx context.Context, cron *model.Cron, stored *model.Pipeline) error {
	if stored != nil {
		repo, err := r.store.GetRepo(cron.RepoID)
		if err != nil {
			return err
		}
		if err := pipeline.DropUnstarted(context.WithoutCancel(ctx), r.store, repo, stored); err != nil {
			return err
		}
	}
	_, err := r.set(cron, func(c *model.Cron) { c.RetryAt = r.time().Unix() })
	return err
}

// settle ends the pipeline of the run if it never started, failed as creating it
// did or the server stopped; the cron owes the run until that is written.
func (r *round) settle(ctx context.Context, cron *model.Cron, p *model.Pipeline, failed bool) error {
	end, ok := pipeline.WorkflowEndFromContext(ctx)
	if !ok {
		return errors.New("no workflow end to end a pipeline with")
	}
	if err := pipeline.EndUnstarted(ctx, end, p.ID, failed, pipeline.ErrNotStarted); err != nil {
		return err
	}
	return r.started(cron)
}

func (r *round) started(cron *model.Cron) error { return Ran(r.store, cron) }

// ranTries bounds how often Ran reads a cron again that others change.
const ranTries = 10

// Ran writes that the run the cron owes, as read before, is made, or one by hand:
// it owes that one no more, and none up to it is missed. A cron changed meanwhile
// is read again: a run it owes since then stays.
func Ran(_store store.Store, cron *model.Cron) error {
	due := cron.DueAt
	missed := max(due, cron.MissedAt)
	for range ranTries {
		is := *cron
		if is.DueAt == due {
			is.OweNone()
		}
		if is.MissedAt <= missed {
			is.MissedAt, is.MissedReason = 0, ""
		}
		if is.DueAt == cron.DueAt && is.MissedAt == cron.MissedAt {
			return nil
		}
		set, err := _store.CronSetRun(cron, &is)
		if err != nil {
			return err
		}
		if set {
			*cron = is
			server.Config.Services.Board.HeadsChanged(cron.RepoID)
			return nil
		}
		now, err := _store.CronFind(&model.Repo{ID: cron.RepoID}, cron.ID)
		if errors.Is(err, store_types.ErrRecordNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		*cron = *now
	}
	return errors.New("the cron changes too often to write that it ran")
}

func (r *round) giveUp(cron *model.Cron, reason model.CronMissed) error {
	log.Warn().Int64("cronID", cron.ID).Str("reason", string(reason)).Msg("a run of a cron is missed")
	_, err := r.set(cron, func(c *model.Cron) {
		c.MissedAt, c.MissedReason = c.DueAt, reason
		c.OweNone()
	})
	return err
}

// failed has the run tried again, or gives it up when there is no time left.
func (r *round) failed(cron *model.Cron, reason model.CronMissed) error {
	now, until := r.time(), time.Unix(cron.RetryUntil, 0)
	at := now.Add(retryWait(cron.Tries))
	if at.After(until) {
		at = until // once more, at the end
	}
	if !now.Before(until) || at.Unix() >= cron.NextExec {
		return r.giveUp(cron, reason)
	}
	_, err := r.set(cron, func(c *model.Cron) {
		c.MissedAt, c.MissedReason = c.DueAt, reason
		c.RetryAt = at.Unix()
		c.Tries++
	})
	if err != nil {
		return fmt.Errorf("cannot save when the cron is tried again: %w", err)
	}
	return nil
}

// retryWait is how long to wait after tries failed, and one more.
func retryWait(tries int) time.Duration {
	return min(time.Minute<<min(tries, 10), maxRetryWait) //nolint:mnd // no overflow
}
