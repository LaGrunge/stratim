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
// or their missing lines were waited for. What it remembers follows one rule.
//
// Passed, and never looked at again, also by the next server (progress.After), is
// a step whose pipeline is over, so that it has no other attempt and no later
// line, and that has no log left in the log store, or whose logs were let go.
// All else holds the position: the steps after it are looked at each time.
//
// Tried again, each hour, is every log left, whatever kept it from being sealed
// or erased, but for those of Sealer.stay. Their cause is in the log: they
// are tried again by the next server.
//
// Let go is a log still left scanFor after its pipeline ended. It stays in the
// log store; a warning and the outcome "left" tell so, once per start of the
// server at most. A log that cannot be looked at holds up no other.
//
// Not looked for are logs of steps that ended before the sealing was turned on.
// A server without the setting changes nothing of this: see begin.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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

	// The key of the progress of the scan in the server config.
	progressKey = "log-seal-scan"
)

// progress is what the scan keeps.
type progress struct {
	// Since is when the sealing was turned on, in unix seconds: logs of steps that
	// ended before stay where they are.
	Since int64 `json:"since"`
	// Off is since when it is turned off, in unix seconds, 0 while it is on.
	Off int64 `json:"off,omitempty"`
	// After is the ID of the last step up to which all are passed.
	After int64 `json:"after"`
}

// begin keeps since when logs are sealed, and since when they are not any more. A
// server that ran without the setting for a while forgets nothing: the logs of
// the last scanFor are sealed once it is back.
func (s *Sealer) begin() error {
	now := s.opts.Now()
	if !s.opts.Enabled {
		_, err := s.store.ServerConfigGet(progressKey)
		if errors.Is(err, types.ErrRecordNotExist) {
			return nil // it never was turned on
		}
		if err != nil {
			return err
		}
	}
	p, err := s.progress()
	if err != nil || s.opts.Enabled == (p.Off == 0) {
		return err
	}
	if !s.opts.Enabled {
		p.Off = now.Unix()
		return s.save(p)
	}
	if oldest := now.Add(-scanFor); time.Unix(p.Off, 0).Before(oldest) {
		p.Since = max(p.Since, oldest.Unix())
		log.Warn().Time("since", time.Unix(p.Since, 0)).
			Msg("logseal: the sealing was off for long: logs of steps that ended before stay in the log store, unless they were queued")
	}
	p.Off = 0
	return s.save(p)
}

func (s *Sealer) progress() (progress, error) {
	var p progress
	value, err := s.store.ServerConfigGet(progressKey)
	if errors.Is(err, types.ErrRecordNotExist) {
		p.Since = s.opts.Now().Unix()
		return p, s.save(p)
	}
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal([]byte(value), &p)
}

func (s *Sealer) save(p progress) error {
	value, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.store.ServerConfigSet(progressKey, string(value))
}

// Scan queues the sealing of the logs that are left in the log store, by the rule
// above.
func (s *Sealer) Scan(ctx context.Context) error {
	if !s.opts.Enabled {
		return nil
	}
	p, err := s.progress()
	if err != nil {
		return fmt.Errorf("since when logs are sealed: %w", err)
	}
	oldest := s.opts.Now().Add(-scanFor).Unix()
	before := p
	passed := true // all steps up to here
	var failed error
	for after := p.After; ; {
		steps, err := s.store.LogSteps(ctx, after, scanBatch)
		if err != nil {
			return err
		}
		for _, step := range steps {
			after = step.ID
			done, err := s.scan(ctx, p.Since, oldest, step)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if failed == nil {
					failed = fmt.Errorf("step %d: %w", step.ID, err)
				}
			}
			if passed = passed && done && err == nil; passed {
				p.After = step.ID
			}
		}
		if p != before {
			if err := s.save(p); err != nil {
				return err
			}
			before = p
		}
		if len(steps) < scanBatch {
			s.letGo = oldest
			return failed
		}
	}
}

// scan queues the sealing of what is left of the logs of the step, and tells
// whether the step is passed. Logs of pipelines that ended before oldest are let
// go.
func (s *Sealer) scan(ctx context.Context, since, oldest int64, step *model.LogStep) (pass bool, _ error) {
	now := s.opts.Now()
	ended := max(step.Finished, step.PipelineFinished)
	over := step.PipelineStatus.IsDone() && ended < now.Add(-service_log.LateFor-settleMargin).Unix()
	late := over && ended < oldest
	switch {
	case step.LogDeleted, step.Finished == 0 && step.Attempt <= 1 && step.State.IsDone(), step.Finished != 0 && step.Finished < since:
		return over, nil
	case over && ended < since, late && ended < s.letGo:
		return true, nil
	case !late && (!step.State.IsDone() || step.Finished > now.Add(-scanAfter).Unix()):
		return false, nil
	}
	pass = over
	for attempt := range max(step.Attempt, 1) {
		of := &model.Step{ID: step.ID, PipelineID: step.PipelineID, Attempt: attempt + 1}
		p := payload{Pipeline: of.PipelineID, Step: of.ID, Attempt: of.Attempt}
		s.mu.Lock()
		stays := s.stay[p.key()]
		s.mu.Unlock()
		if stays && !late {
			pass = false
			continue
		}
		left, err := s.left(ctx, of)
		switch {
		case ctx.Err() != nil:
			return false, ctx.Err()
		case err == nil && !left:
			continue
		case late:
			s.seals.WithLabelValues(outcomeLeft).Inc()
			log.Warn().Err(err).Int64("step", step.ID).Int("attempt", of.Attempt).
				Msg("logseal: the log could not be moved for too long, what the log store has of it stays there")
			continue
		case unreadable(err):
			s.seals.WithLabelValues(outcomeUnreadable).Inc()
			log.Warn().Err(err).Int64("step", step.ID).Int("attempt", of.Attempt).Msg("logseal: the log is not sealed, it stays in the log store")
			s.mu.Lock()
			s.stay[p.key()] = true
			s.mu.Unlock()
			pass = false
			continue
		case err != nil:
			return false, err
		}
		pass = false
		if _, err := s.queue.Enqueue(Kind, p.key(), p, 0); err != nil {
			return false, err
		}
	}
	return pass, nil
}

// left tells whether the log store has lines of the log that are to be sealed or
// erased.
func (s *Sealer) left(ctx context.Context, step *model.Step) (bool, error) {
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
