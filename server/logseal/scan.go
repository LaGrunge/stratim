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

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// scanTicks is every how many sweeps the scan is queued: each hour.
	scanTicks = 6
	scanBatch = 1000
	// A step that ended less than scanAfter ago is left to its own jobs: they wait
	// for its last lines.
	scanAfter = 10 * time.Minute
	// A step that ended longer ago than scanFor is not looked at any more.
	scanFor = 7 * 24 * time.Hour

	// progressKey is where the server config has the progress of the scan.
	progressKey = "log-seal-scan"
)

// progress is what the scan keeps.
type progress struct {
	// Since is when the sealing was turned on, in unix seconds: logs of steps that
	// ended before stay where they are.
	Since int64 `json:"since"`
	// After is the ID of the last step up to which all are done with.
	After int64 `json:"after"`
}

// begin keeps since when logs are sealed, and forgets it once they are not.
func (s *Sealer) begin() error {
	if s.opts.Enabled {
		_, err := s.progress()
		return err
	}
	err := s.store.ServerConfigDelete(progressKey)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	return err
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

// Scan queues the sealing of the logs that are still in the log store though
// their steps ended: whose job was given up, or never queued, as the server ended
// the step itself, or whose missing lines were waited for. It looks at the steps
// that ended since the sealing was turned on, and goes on after those that it
// found done with before.
func (s *Sealer) Scan(ctx context.Context) error {
	if !s.opts.Enabled {
		return nil
	}
	p, err := s.progress()
	if err != nil {
		return fmt.Errorf("since when logs are sealed: %w", err)
	}
	before := p
	passed := true // all steps up to here are done with
	for after := p.After; ; {
		steps, err := s.store.LogSteps(ctx, after, scanBatch)
		if err != nil {
			return err
		}
		for _, step := range steps {
			after = step.ID
			done, err := s.scan(ctx, p.Since, step)
			if err != nil {
				return fmt.Errorf("step %d: %w", step.ID, err)
			}
			if passed = passed && done; passed {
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
			return nil
		}
	}
}

// scan queues the sealing of what is left of the logs of the step, and tells
// whether it is done with.
func (s *Sealer) scan(ctx context.Context, since int64, step *model.Step) (done bool, _ error) {
	now := s.opts.Now()
	switch {
	case !step.State.IsDone():
		return false, nil
	case step.LogDeleted, step.Finished == 0 && step.Attempt <= 1:
		return true, nil
	case step.Finished != 0 && (step.Finished < since || step.Finished < now.Add(-scanFor).Unix()):
		return true, nil
	case step.Finished > now.Add(-scanAfter).Unix():
		return false, nil
	}
	done = true
	for attempt := range max(step.Attempt, 1) {
		of := *step
		of.Attempt = attempt + 1
		p := payload{Pipeline: step.PipelineID, Step: step.ID, Attempt: of.Attempt}
		s.mu.Lock()
		stays := s.stay[p.key()]
		s.mu.Unlock()
		if stays {
			continue
		}
		left, err := s.left(ctx, &of)
		if err != nil {
			return false, err
		}
		if !left {
			continue
		}
		done = false
		if _, err := s.queue.Enqueue(Kind, p.key(), p, 0); err != nil {
			return false, err
		}
	}
	return done, nil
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
