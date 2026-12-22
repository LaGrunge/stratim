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

package blob

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// After how long without an end a write is left over.
	staleAfter = 24 * time.Hour
	// How often what is left over is deleted.
	sweepEvery = 24 * time.Hour
	// For how long what a caller gave up is cleaned up; Sweep has the rest.
	cleanupTimeout = 3 * time.Second
	// How long a Probe takes, but for the two clean-ups it may end with: 10s
	// in all, which the server waits for before it answers.
	probeTimeout = 4 * time.Second
)

// Probe tells whether a store works, by a small object it writes, reads and
// deletes: it can be reached, all of it is allowed, and it keeps the promise
// of PutOptions.IfAbsent, which not every service that speaks S3 does.
func Probe(ctx context.Context, s Store) (err error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	key := "probe/" + strings.ToLower(rand.Text())
	content := []byte(key)
	defer func() {
		ctx, cancel := Cleanup(ctx)
		defer cancel()
		if dErr := s.Delete(ctx, key); dErr != nil && err == nil {
			err = fmt.Errorf("delete an object: %w", dErr)
		}
	}()

	put := func() error {
		_, err := s.Put(ctx, key, bytes.NewReader(content), int64(len(content)), PutOptions{IfAbsent: true})
		return err
	}
	// nobody else has the key: one that exists is its own, the answer was lost
	if err := put(); err != nil && !errors.Is(err, ErrExists) {
		return fmt.Errorf("write an object: %w", err)
	}
	again := []func() error{put}
	if s, ok := s.(partsProber); ok {
		again = append(again, func() error { return s.ProbeParts(ctx, key, content) })
	}
	for _, put := range again {
		if err := put(); err == nil {
			return errors.New("the store replaces an object it was asked not to: it does not support conditional writes (If-None-Match)")
		} else if !errors.Is(err, ErrExists) {
			return fmt.Errorf("write an object that exists: %w", err)
		}
	}
	r, _, err := s.Get(ctx, key, Range{})
	if err != nil {
		return fmt.Errorf("read an object: %w", err)
	}
	defer r.Close()
	if got, err := io.ReadAll(r); err != nil {
		return fmt.Errorf("read an object: %w", err)
	} else if !bytes.Equal(got, content) {
		return errors.New("an object is read other than it was written")
	}
	if _, err := s.List(ctx, "probe/", "", 1); err != nil {
		return fmt.Errorf("list the objects: %w", err)
	}
	return nil
}

// partsProber is a store that has another way to write a large object, whose
// promise of IfAbsent is another one.
type partsProber interface {
	// ProbeParts writes a small object that way, only if there is none.
	ProbeParts(ctx context.Context, key string, content []byte) error
}

// Cleanup is the context for cleaning up after a write that failed, which
// has to be done also when ctx is.
func Cleanup(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
}

// RunSweep deletes what is left of writes that did not end, now and every
// day, until ctx is done.
func RunSweep(ctx context.Context, s Store) {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		n, err := s.Sweep(ctx, staleAfter)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			log.Warn().Err(err).Msg("blob store: could not delete what is left of unfinished writes")
		case n > 0:
			log.Info().Int("writes", n).Msg("blob store: deleted what was left of unfinished writes")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
