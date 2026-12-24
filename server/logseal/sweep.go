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
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// SweepKind is the kind of the jobs that see to what is left: the sweep deletes
// the objects that are dead, the scan finds logs that were not sealed.
const SweepKind = "log.sweep"

// The keys of the two.
const (
	sweepKey = "sweep"
	scanKey  = "scan"
)

const (
	sweepEvery   = 10 * time.Minute
	sweepTimeout = 10 * time.Minute
	sweepBatch   = 1000
	// An object pending for longer was given up by who wrote it.
	pendingFor = 24 * time.Hour
	// An object of which it cannot be told whether it is needed is read again after
	// unknownEvery: somebody may have seen to it.
	unknownEvery = 24 * time.Hour
	// Whoever writes an object ends within writtenFor: from then on one that
	// was deleted does not come again.
	writtenFor = sealTimeout + 2*sealLease
)

// Run has the sweep queued, now and every sweepEvery, and the scan, until ctx is
// done.
func (s *Sealer) Run(ctx context.Context, queue jobs.Enqueuer) {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	enqueue := func(key string) {
		if _, err := queue.Enqueue(SweepKind, key, struct{}{}, 0); err != nil {
			log.Error().Err(err).Msgf("logseal: cannot queue the %s", key)
		}
	}
	for ticks := 0; ; ticks++ {
		if !s.opts.NoSweep {
			enqueue(sweepKey)
		}
		if s.opts.Enabled && ticks%scanTicks == 0 {
			enqueue(scanKey)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sweep sees to the objects that are pending for too long, deletes the logs that
// were kept for long enough, and the objects that are dead. The row of one that may
// still be being written stays, so that it is deleted again.
func (s *Sealer) Sweep(ctx context.Context) error {
	if s.opts.NoSweep {
		return nil
	}
	storeID, err := blob.ID(ctx, s.blobs)
	if err != nil {
		return err
	}
	return errors.Join(s.sweepPending(ctx, storeID), s.expire(ctx), s.sweepDead(ctx, storeID))
}

// expire deletes the logs that were sealed, or left in the log store, longer ago
// than they are kept. Their objects are dead then, and deleted with the others.
func (s *Sealer) expire(ctx context.Context) error {
	if s.opts.Keep <= 0 || s.opts.Delete == nil {
		return nil
	}
	before := s.opts.Now().Add(-s.opts.Keep).Unix()
	var errs error
	for after := int64(0); ; {
		rows, err := s.store.LogObjectsOld(ctx, before, after, sweepBatch)
		if err != nil {
			return err
		}
		for _, row := range rows {
			after = row.ID
			if err := s.expireOne(ctx, row); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				errs = errors.Join(errs, fmt.Errorf("delete the log of step %d, attempt %d: %w", row.StepID, row.Attempt, err))
				continue
			}
			s.expired.Inc()
		}
		if len(rows) < sweepBatch {
			return errs
		}
	}
}

func (s *Sealer) expireOne(ctx context.Context, object *model.LogObject) error {
	step, err := s.store.StepLoad(object.PipelineID, object.StepID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return s.logs.LogDelete(ctx, &model.Step{ID: object.StepID, Attempt: object.Attempt})
	}
	if err != nil {
		return err
	}
	last := object.Attempt >= step.Attempt
	step.Attempt = object.Attempt
	if !last {
		// only this one: what is kept of the step is of its last attempt
		return s.logs.LogDelete(ctx, step)
	}
	// before: once the log is gone, nobody comes back to tell
	if err := s.store.StepLogExpire(ctx, step, s.opts.Now().Unix()); err != nil {
		return err
	}
	return s.opts.Delete(ctx, step)
}

func (s *Sealer) sweepDead(ctx context.Context, storeID string) error {
	now := s.opts.Now()
	var errs error
	for after := int64(0); ; {
		rows, err := s.store.LogObjectsDead(ctx, after, sweepBatch)
		if err != nil {
			return err
		}
		for _, row := range rows {
			after = row.ID
			if row.StoreID != storeID {
				continue // it is not here
			}
			if err := s.blobs.Delete(ctx, row.Key); err != nil {
				if ctx.Err() != nil || errors.Is(err, blob.ErrTemporary) {
					return fmt.Errorf("delete the log %s: %w", row.Key, err)
				}
				errs = errors.Join(errs, fmt.Errorf("delete the log %s: %w", row.Key, err))
				continue
			}
			if row.Created >= now.Add(-writtenFor).Unix() {
				continue
			}
			if err := s.store.LogObjectForget(ctx, row.ID); err != nil {
				return err
			}
			s.deletes.Inc()
		}
		if len(rows) < sweepBatch {
			return errs
		}
	}
}

// sweepPending sees to the objects that were given up by who wrote them. Most
// often there is none, or it is not whole. But with a database that was restored
// it may be a log that was sealed after its backup, and erased where it was.
func (s *Sealer) sweepPending(ctx context.Context, storeID string) error {
	before := s.opts.Now().Add(-pendingFor).Unix()
	var errs error
	unknowns := make(map[int64]time.Time) // those that are still there
	for after := int64(0); ; {
		rows, err := s.store.LogObjectsPending(ctx, before, after, sweepBatch)
		if err != nil {
			return err
		}
		for _, row := range rows {
			after = row.ID
			if row.StoreID != storeID {
				continue // what it is cannot be told here
			}
			if looked, ok := s.unknowns[row.ID]; ok && looked.After(s.opts.Now().Add(-unknownEvery)) {
				unknowns[row.ID] = looked
				continue
			}
			isUnknown, err := s.settle(ctx, row)
			if err != nil {
				err = fmt.Errorf("the object %s, which is not used: %w", row.Key, err)
				if ctx.Err() != nil || errors.Is(err, blob.ErrTemporary) {
					return err
				}
				errs = errors.Join(errs, err)
			}
			if isUnknown {
				unknowns[row.ID] = s.opts.Now()
			}
		}
		if len(rows) < sweepBatch {
			s.unknowns = unknowns
			s.unknown.Set(float64(len(unknowns)))
			return errs
		}
	}
}

// settle has the log read from the object, if that is whole and has lines that
// are nowhere else, and else gives it up. If it cannot tell, it leaves the object,
// says so once, and tells that it is unknown.
func (s *Sealer) settle(ctx context.Context, object *model.LogObject) (isUnknown bool, _ error) {
	step, err := s.store.StepLoad(object.PipelineID, object.StepID)
	if errors.Is(err, types.ErrRecordNotExist) || err == nil && step.LogDeleted {
		return false, s.store.LogObjectDrop(ctx, object.ID)
	}
	if err != nil {
		return false, err
	}
	if !step.State.IsDone() && object.Attempt >= step.Attempt {
		return false, nil // it is not known yet what its log will be
	}
	failed := step.State.IsFailure() || object.Attempt < step.Attempt
	step.Attempt = object.Attempt
	sum, err := read(ctx, s.blobs, object.Key)
	if errors.Is(err, blob.ErrNotFound) || errors.Is(err, ErrMismatch) || err == nil && sum.Lines == 0 {
		return false, s.store.LogObjectDrop(ctx, object.ID)
	}
	if err != nil {
		return false, err
	}
	now, err := s.store.LogObjectFind(ctx, step.ID, step.Attempt, false)
	if err != nil {
		return false, err
	}
	kept, err := s.logs.LogKept(ctx, step)
	if errors.Is(err, errors.ErrUnsupported) {
		return false, s.store.LogObjectDrop(ctx, object.ID) // nothing was erased
	}
	if err != nil {
		return false, err
	}
	s.fill(object, sum, failed)
	switch needed(object, now, kept) {
	case no:
		return false, s.store.LogObjectDrop(ctx, object.ID)
	case unknown:
		if _, told := s.unknowns[object.ID]; told {
			return true, nil
		}
		log.Error().Int64("step", step.ID).Int("attempt", step.Attempt).Str("object", object.Key).
			Msg("logseal: an object that is not used may have lines that the log does not: it is left where it is")
		return true, nil
	}
	from := int64(0)
	if now != nil {
		from = now.ID
	}
	sealed, err := s.store.LogObjectSeal(ctx, object, from)
	if err == nil && sealed {
		log.Warn().Int64("step", step.ID).Int("attempt", step.Attempt).Str("object", object.Key).
			Msg("logseal: the log had lines missing that this object has: it is read from it now")
		s.seals.WithLabelValues(outcomeSealed).Inc()
	}
	return false, err
}

type answer int

const (
	unknown answer = iota
	yes
	no
)

// needed tells whether the log, of which now is the object it is read from, nil
// for none, and kept what the log store has, lacks lines that the object has.
func needed(object, now *model.LogObject, kept service_log.Kept) answer {
	next := 0 // the log has all lines before it
	if now != nil && whole(now) {
		next = now.LastLine + 1
	}
	if kept.Count > 0 && kept.First <= next && kept.Count == kept.Last-kept.First+1 {
		next = max(next, kept.Last+1)
	}
	switch {
	case next > object.LastLine:
		return no
	case whole(object) && (now == nil || now.LastLine < object.LastLine):
		return yes // all that is sealed is in it as well
	case now == nil && kept.Count == 0:
		return yes
	case now != nil && now.LastLine == object.LastLine && now.LineCount == object.LineCount && now.RawSize == object.RawSize:
		return no
	}
	return unknown
}
