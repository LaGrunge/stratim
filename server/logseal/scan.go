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
// not end yet. The position (Sealer.after) passes a step once its pipeline is
// over, so that it has no other attempt and no later line, and no log of it is
// left in the log store, or it is out of that time. All else holds the position:
// the steps after it are looked at each time.
//
// Tried again, each hour, is every log left, whatever kept it from being sealed
// or erased, but for those whose cause is in the log itself (see Sealer.left).
//
// Let go is a log that was left when the scan looked last, and is out of the time
// now. It stays in the log store until it is old enough to be deleted
// (Options.Keep); a warning and the outcome "left" tell so. A log that cannot be
// looked at holds up no other.

import (
	"context"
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
)

// Scan queues the sealing of the logs that are left in the log store, by the rule
// above.
func (s *Sealer) Scan(ctx context.Context) error {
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
	ended := time.Unix(max(step.Finished, step.PipelineFinished), 0)
	over := step.PipelineStatus.IsDone() && ended.Before(now.Add(-service_log.LateFor-settleMargin))
	late := over && ended.Before(now.Add(-scanFor))
	switch {
	case step.LogDeleted, step.State.IsDone() && step.Finished == 0 && step.Attempt <= 1:
		return over, nil
	case !late && (!step.State.IsDone() || step.Finished > now.Add(-scanAfter).Unix()):
		return false, nil
	}
	pass = over
	var failed error
	for attempt := range max(step.Attempt, 1) {
		of := &model.Step{ID: step.ID, PipelineID: step.PipelineID, Attempt: attempt + 1}
		done, err := s.scanLog(ctx, of, late)
		if err != nil {
			failed = err
		}
		pass = pass && done
	}
	return pass, failed
}

// scanLog queues the sealing of the log if some of it is left, and tells whether
// it is done with. One that is late is let go.
func (s *Sealer) scanLog(ctx context.Context, step *model.Step, late bool) (done bool, _ error) {
	p := payload{Pipeline: step.PipelineID, Step: step.ID, Attempt: step.Attempt}
	s.mu.Lock()
	stays, known := s.left[p.key()]
	s.mu.Unlock()
	switch {
	case late && !known:
		return true, nil
	case stays && !late:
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
		if err := s.leave(ctx, step); err != nil {
			return false, fmt.Errorf("keep since when the log is kept: %w", err)
		}
		s.forget(p)
		s.seals.WithLabelValues(outcomeLeft).Inc()
		log.Warn().Err(err).Int64("step", step.ID).Int("attempt", step.Attempt).
			Msg("logseal: the log could not be moved for too long, what the log store has of it stays there")
		return true, nil
	case unreadable(err):
		s.setLeft(p, true)
		s.seals.WithLabelValues(outcomeUnreadable).Inc()
		log.Warn().Err(err).Int64("step", step.ID).Int("attempt", step.Attempt).Msg("logseal: the log is not sealed, it stays in the log store")
		return false, nil
	}
	s.setLeft(p, false)
	if err != nil {
		return false, err
	}
	_, err = s.queue.Enqueue(Kind, p.key(), p, 0)
	return false, err
}

func (s *Sealer) setLeft(p payload, stays bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left[p.key()] = stays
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
