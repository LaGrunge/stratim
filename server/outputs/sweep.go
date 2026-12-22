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

package outputs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Kind is the kind of the job that deletes what is not kept any more.
const Kind = "outputs.sweep"

const (
	// How often it is run, and what the blobs take is counted.
	sweepEvery   = 10 * time.Minute
	sweepTimeout = 10 * time.Minute
	// The rows one transaction changes.
	sweepBatch = 1000
	// The objects deleted at a time.
	deletesAtOnce = 8
)

// Register has the runner sweep.
func (s *Service) Register(r *jobs.Runner) error {
	return r.Handle(Kind, func(ctx context.Context, _ jobs.Job) error { return s.Sweep(ctx) }, jobs.KindOptions{Timeout: sweepTimeout})
}

// Run has the sweep queued and what the blobs take counted, now and every
// sweepEvery, until ctx is done. It tries the links of the store out, until
// it can tell.
func (s *Service) Run(ctx context.Context, queue jobs.Enqueuer) {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	linksKnown := false
	for {
		s.count(ctx)
		if !linksKnown {
			linksKnown = s.tryLinks(ctx)
		}
		if _, err := queue.Enqueue(Kind, "sweep", struct{}{}, 0); err != nil {
			log.Error().Err(err).Msg("outputs: cannot queue the sweep")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// count counts what the blobs take. What is created meanwhile is counted
// next time.
func (s *Service) count(ctx context.Context) {
	size, err := s.store.BlobsSize(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Error().Err(err).Msg("outputs: cannot count what they take")
		}
		return
	}
	s.used.Store(size)
}

// tryLinks has the links to write used if they do as they should. It tells
// whether it could tell.
func (s *Service) tryLinks(ctx context.Context) bool {
	err := blob.CheckPutLinks(ctx, s.blobs)
	switch {
	case err == nil:
		s.putLinks.Store(true)
	case errors.Is(err, blob.ErrUnsupported):
	case ctx.Err() != nil:
		return false
	case errors.Is(err, blob.ErrTemporary) || errors.Is(err, context.DeadlineExceeded):
		log.Warn().Err(err).Msg("outputs: the links of the blob store could not be tried out, agents write through the server for now")
		return false
	default:
		log.Warn().Err(err).Msg("outputs: agents write through the server, not by links of the blob store")
	}
	return true
}

// Sweep settles the outputs nobody will tell of any more and deletes the files
// that expired and the blobs nothing refers to, until there are none.
func (s *Service) Sweep(ctx context.Context) error {
	if err := s.settle(ctx); err != nil {
		return fmt.Errorf("settle the outputs not told of: %w", err)
	}
	now := s.now()
	for more := true; more; {
		var err error
		if more, err = s.store.FileSetsExpire(ctx, now.Unix(), sweepBatch); err != nil {
			return fmt.Errorf("delete the files that expired: %w", err)
		}
	}
	for n := int64(sweepBatch); n == sweepBatch; {
		var err error
		if n, err = s.store.BlobsAbandon(now.Add(-abandonAfter).Unix(), sweepBatch); err != nil {
			return fmt.Errorf("give up the blobs nothing refers to: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	for {
		dead, err := s.store.BlobsDead(sweepBatch)
		if err != nil {
			return err
		}
		if len(dead) == 0 {
			s.count(ctx)
			return nil
		}
		if err := s.delete(ctx, dead); err != nil {
			return fmt.Errorf("delete the blobs nothing refers to: %w", err)
		}
	}
}

// delete deletes the objects of the blobs, each before its row.
func (s *Service) delete(ctx context.Context, blobs []*model.Blob) error {
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(deletesAtOnce)
	for _, b := range blobs {
		group.Go(func() error {
			if err := s.blobs.Delete(ctx, b.Key); err != nil {
				return err
			}
			return s.store.BlobForget(b.ID)
		})
	}
	return group.Wait()
}

// settle has the outputs failed that are not told of and will not be.
func (s *Service) settle(ctx context.Context) error {
	now := s.now()
	for after := int64(0); ; {
		rows, err := s.store.OutputsPending(after, sweepBatch)
		if err != nil {
			return err
		}
		var gone, notRun, lost []int64
		for _, o := range rows {
			after = o.ID
			switch {
			case o.StepState == "":
				gone = append(gone, o.ID)
			case o.StepState == model.StatusSkipped || o.StepState == model.StatusCanceled:
				notRun = append(notRun, o.ID)
			case o.Finished > 0 && now.After(time.Unix(o.Finished, 0).Add(lateFor)):
				lost = append(lost, o.ID)
			}
		}
		if err := errors.Join(
			s.store.OutputsForget(gone),
			s.store.OutputsFail(notRun, "the step did not run", now.Unix()),
			s.store.OutputsFail(lost, "the agent did not send the files: it stopped or was lost", now.Unix()),
		); err != nil {
			return err
		}
		if len(rows) < sweepBatch {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}
