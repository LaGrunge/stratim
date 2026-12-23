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
)

// SweepKind is the kind of the job that deletes the objects that are dead.
const SweepKind = "log.sweep"

const (
	sweepEvery   = 10 * time.Minute
	sweepTimeout = 10 * time.Minute
	sweepBatch   = 1000
	// An object pending for longer was given up by who wrote it.
	pendingFor = 24 * time.Hour
	// Whoever writes an object ends within writtenFor: from then on one that
	// was deleted does not come again.
	writtenFor = sealTimeout + 2*sealLease
)

// Run has the sweep queued, now and every sweepEvery, until ctx is done.
func (s *Sealer) Run(ctx context.Context, queue jobs.Enqueuer) {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		if _, err := queue.Enqueue(SweepKind, "sweep", struct{}{}, 0); err != nil {
			log.Error().Err(err).Msg("logseal: cannot queue the sweep")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sweep gives up the objects that are pending for too long, and deletes those
// that are dead. The row of one that may still be being written stays, so that
// it is deleted again.
func (s *Sealer) Sweep(ctx context.Context) error {
	now := s.opts.Now()
	if err := s.store.LogObjectsAbandon(ctx, now.Add(-pendingFor).Unix()); err != nil {
		return fmt.Errorf("give up the logs that were not written: %w", err)
	}
	storeID := ""
	var errs error
	for after := int64(0); ; {
		rows, err := s.store.LogObjectsDead(ctx, after, sweepBatch)
		if err != nil {
			return err
		}
		if len(rows) > 0 && storeID == "" {
			if storeID, err = blob.ID(ctx, s.blobs); err != nil {
				return err
			}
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
