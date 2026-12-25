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

package logseal

// The scan finds the logs that are in the log store though they are to be sealed:
// their job was given up, or never queued, as the server ended the step itself,
// or their missing lines were waited for. What it remembers follows one rule, and
// is for this run of the server only.
//
// Looked at are the steps of the pipelines that ended in the last scanFor, or did
// not end yet: by when the server wrote that end, as the clock of an agent may be
// wrong. The position (Sealer.after) passes a step once its pipeline is
// over, so that it has no other attempt and no later line, and no log of it is
// left in the log store, or it is out of that time. All else holds the position:
// the steps after it are looked at each time.
//
// Tried again, each hour, is every log left, whatever kept it from being sealed
// or erased, but for those whose cause is in the log itself (see Sealer.left).
//
// Let go is a log that is left and out of that time now. It stays in the log store
// until it is old enough to be deleted (Options.Keep); a warning and the outcome
// "left" tell so. After a restart it is not known what was left: for another
// tellFor the scan looks. A log that cannot be looked at holds up no other.
//
// It also deletes what is left of the logs that somebody deleted in the last scanFor:
// lines of a deletion that did not end, or that came during it. Nobody reads them.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

const (
	// The scan is queued with every scanTicks-th sweep: each hour.
	scanTicks = 6
	scanBatch = 1000
	// A step that ended less than scanAfter ago is left to its own jobs: they wait
	// for its last lines.
	scanAfter = 10 * time.Minute
	// The logs of a pipeline that ended longer ago than scanFor are let go.
	scanFor = 7 * 24 * time.Hour
	// One not known to be left is looked for so much longer, to tell that it is.
	tellFor = 24 * time.Hour
)

// leftLog is what is known of a log that is left in the log store.
type leftLog int

const (
	// It is tried again.
	leftToRetry leftLog = iota + 1
	// No other run of this server would seal it: the scan does not queue it.
	leftToStay
	// It was let go, and that is told.
	leftForGood
)

// Scan queues the sealing of the logs that are left in the log store, and deletes what is
// left of deleted ones, by the rules above.
func (s *Sealer) Scan(ctx context.Context) error {
	return errors.Join(s.scanDeleted(ctx), s.scanKept(ctx))
}

// scanDeleted deletes what is left of the logs that somebody deleted.
func (s *Sealer) scanDeleted(ctx context.Context) error {
	if s.opts.Delete == nil {
		return nil
	}
	var failed error
	for after := int64(0); ; {
		steps, err := s.store.StepsLogDeleted(ctx, s.opts.Now().Add(-scanFor).Unix(), after, scanBatch)
		if err != nil {
			return errors.Join(failed, err)
		}
		for _, step := range steps {
			after = step.ID
			if err := s.deleteRest(ctx, step); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if failed == nil {
					failed = fmt.Errorf("delete the rest of the log of step %d: %w", step.ID, err)
				}
			}
		}
		if len(steps) < scanBatch {
			return failed
		}
	}
}

// deleteRest deletes the logs that were deleted, of the attempts of the step, and are still there.
func (s *Sealer) deleteRest(ctx context.Context, step *model.Step) error {
	var errs error
	for attempt := range step.LogDeletedThrough {
		of := *step
		of.Attempt = attempt + 1
		object, err := s.store.LogObjectFind(ctx, of.ID, of.Attempt, false)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if object == nil {
			// one that cannot be read is there
			if last, err := s.logs.LogKeptLast(ctx, &of); err == nil && last < 0 {
				continue
			}
		}
		if err := s.opts.Delete(ctx, &of); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		log.Info().Int64("step", of.ID).Int("attempt", of.Attempt).Msg("logseal: what was left of a deleted log is deleted")
	}
	return errs
}

// scanKept queues the sealing of the logs that are left in the log store.
func (s *Sealer) scanKept(ctx context.Context) error {
	if !s.opts.Enabled {
		return nil
	}
	passed := true // all steps up to here
	var failed error
	for after := s.after; ; {
		steps, err := s.store.LogSteps(ctx, after, scanBatch)
		if err != nil {
			return err
		}
		for _, step := range steps {
			after = step.ID
			pass, err := s.scan(ctx, step)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if failed == nil {
					failed = fmt.Errorf("step %d: %w", step.ID, err)
				}
			}
			if passed = passed && pass; passed {
				s.after = step.ID
				for attempt := range max(step.Attempt, 1) {
					s.forget(payload{Step: step.ID, Attempt: attempt + 1})
				}
			}
		}
		if len(steps) < scanBatch {
			return failed
		}
	}
}

// scan queues the sealing of what is left of the logs of the step, and tells
// whether the step is passed.
func (s *Sealer) scan(ctx context.Context, step *model.LogStep) (pass bool, _ error) {
	now := s.opts.Now()
	own := service_log.Believed(step.Finished, step.PipelineCreated, now.Unix())
	// not before the end of the pipeline, whatever the clock of its agent says
	ended := time.Unix(max(own, step.PipelineUpdated), 0)
	over := step.PipelineStatus.IsDone() && ended.Before(now.Add(-service_log.LateFor-settleMargin))
	late := over && ended.Before(now.Add(-scanFor))
	switch {
	case step.LogDeleted:
		return over, nil
	case !late && (!step.State.IsDone() || !over && own == 0 || own > now.Add(-scanAfter).Unix()):
		// one with no end of its own may get lines until its pipeline is over
		return false, nil
	}
	look := !ended.Before(now.Add(-scanFor - tellFor))
	pass = over
	var failed error
	for attempt := range max(step.Attempt, 1) {
		of := &model.Step{ID: step.ID, PipelineID: step.PipelineID, Attempt: attempt + 1, Finished: step.Finished}
		done, err := s.scanLog(ctx, of, late, look)
		if err != nil {
			failed = err
		}
		pass = pass && done
	}
	return pass, failed
}

// scanLog queues the sealing of the log if some of it is left, and tells whether
// it is done with. One that is late is let go, and only looked at if it is known to
// be left, or look is true.
func (s *Sealer) scanLog(ctx context.Context, step *model.Step, late, look bool) (done bool, _ error) {
	p := payload{Pipeline: step.PipelineID, Step: step.ID, Attempt: step.Attempt}
	s.mu.Lock()
	known := s.left[p.key()]
	s.mu.Unlock()
	switch {
	case late && known == leftForGood:
		return true, nil
	case late && known == 0 && !look:
		return true, nil
	case known == leftToStay && !late:
		return false, nil
	}
	isLeft, err := s.isLeft(ctx, step)
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case err == nil && !isLeft:
		s.forget(p)
		return true, nil
	case late:
		s.setLeft(p, leftToRetry) // if what follows fails
		if err := s.leave(ctx, step); err != nil {
			return false, fmt.Errorf("keep since when the log is kept: %w", err)
		}
		s.setLeft(p, leftForGood)
		s.seals.WithLabelValues(outcomeLeft).Inc()
		log.Warn().Err(err).Int64("step", step.ID).Int("attempt", step.Attempt).
			Msg("logseal: the log could not be moved for too long, what the log store has of it stays there")
		return true, nil
	case unreadable(err):
		s.setLeft(p, leftToStay)
		s.seals.WithLabelValues(outcomeUnreadable).Inc()
		log.Warn().Err(err).Int64("step", step.ID).Int("attempt", step.Attempt).Msg("logseal: the log is not sealed, it stays in the log store")
		return false, nil
	}
	s.setLeft(p, leftToRetry)
	if err != nil {
		return false, err
	}
	_, err = s.queue.Enqueue(Kind, p.key(), p, 0)
	return false, err
}

func (s *Sealer) setLeft(p payload, how leftLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left[p.key()] = how
}

func (s *Sealer) forget(p payload) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.left, p.key())
}

// isLeft tells whether the log store has lines of the log that are to be sealed or
// erased.
func (s *Sealer) isLeft(ctx context.Context, step *model.Step) (bool, error) {
	if !s.logs.CanErase() {
		// it is never erased, and may be read whole for its last line
		object, err := s.store.LogObjectFind(ctx, step.ID, step.Attempt, false)
		if err != nil || object != nil {
			return false, err
		}
	}
	last, err := s.logs.LogKeptLast(ctx, step)
	return last >= 0, err
}
