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

package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// IdempotencyKeyHeader makes a request that creates something safe to
	// send again: the same key answers with what the first request made.
	IdempotencyKeyHeader = "Idempotency-Key"
	// An idempotency key has at most idempotencyKeyMaxLen bytes.
	idempotencyKeyMaxLen = 200
	// A key is kept for idempotencyKeyTTL after its request made a pipeline.
	idempotencyKeyTTL = time.Hour
	// The expired keys are let go of every idempotencySweepEvery new keys.
	idempotencySweepEvery = 100
)

// IdempotencyKeys run what a request with an Idempotency-Key makes once per
// key, see Do.
type IdempotencyKeys interface {
	// Do runs create once for the key: a request with the same key gets the id of
	// the pipeline the first one made, told replayed, or waits for it while it
	// runs, until the context ends. Keys are of their principal, a user and bot
	// token. A key used for another request, as the fingerprint tells, is a
	// conflict.
	//
	// create gives the pipeline it makes the request as its Request: the key is
	// stored with the pipeline, so that it holds whatever happens after, also when
	// the server stops before it answers. A create that failed and left no pipeline, or
	// one that ended, is forgotten, as is one whose pipeline was deleted: the next
	// request with the key runs create again. If it failed and the pipeline is there, that
	// is the answer.
	Do(ctx context.Context, _store store.Store, principal, key, fingerprint string, create CreateOnce) (id int64, replayed bool, err error)
	// DoWithin is Do with a key that is kept for ttl, at most
	// idempotencyKeyTTL, after its request made the pipeline instead.
	DoWithin(ctx context.Context, _store store.Store, principal, key, fingerprint string, ttl time.Duration, create CreateOnce) (id int64, replayed bool, err error)
}

// CreateOnce makes a pipeline, whose Request it sets, and gives its id.
type CreateOnce func(*model.RequestKey) (int64, error)

// NewIdempotencyKeys keeps the keys in the store, for idempotencyKeyTTL. A server has one,
// for all of its routes: of two requests with a key at once it runs one.
func NewIdempotencyKeys() IdempotencyKeys { return newIdempotencyKeys(time.Now) }

// idempotencyKeys has the keys whose requests run; the store has the others.
type idempotencyKeys struct {
	now     func() time.Time
	mu      sync.Mutex
	running map[string]*runningRequest // by hash
	made    int
}

// runningRequest is the request of a key, until done is closed.
type runningRequest struct {
	fingerprint string
	done        chan struct{}
}

func newIdempotencyKeys(now func() time.Time) *idempotencyKeys {
	return &idempotencyKeys{now: now, running: make(map[string]*runningRequest)}
}

func (k *idempotencyKeys) Do(ctx context.Context, _store store.Store, principal, key, fingerprint string, create CreateOnce) (int64, bool, error) {
	return k.DoWithin(ctx, _store, principal, key, fingerprint, idempotencyKeyTTL, create)
}

func (k *idempotencyKeys) DoWithin(ctx context.Context, _store store.Store, principal, key, fingerprint string, ttl time.Duration, create CreateOnce) (int64, bool, error) {
	// hashes: a fingerprint has the values of variables, and a store may take two keys
	// that differ in case for one
	hash, fingerprint := sha256Hex(principal+"\x00"+key), sha256Hex(fingerprint)
	for {
		k.mu.Lock()
		other, ok := k.running[hash]
		if !ok {
			k.running[hash] = &runningRequest{fingerprint: fingerprint, done: make(chan struct{})}
			k.mu.Unlock()
			return k.run(_store, hash, fingerprint, min(ttl, idempotencyKeyTTL), create)
		}
		k.mu.Unlock()
		if other.fingerprint != fingerprint {
			return 0, false, errOtherRequest()
		}
		select {
		case <-other.done:
			// the store has what it made; else it failed, and this one tries
		case <-ctx.Done():
			return 0, false, ctx.Err()
		}
	}
}

func errOtherRequest() error {
	return view.Errorf(view.Conflict, "Idempotency-Key: used for another request")
}

// run gives what the store has of the key, or runs create. No other request with the
// key runs meanwhile in this process; of one in another the store takes the first.
func (k *idempotencyKeys) run(_store store.Store, hash, fingerprint string, ttl time.Duration, create CreateOnce) (int64, bool, error) {
	defer func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		close(k.running[hash].done)
		delete(k.running, hash)
	}()
	made, err := _store.RequestKeyFind(hash)
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
	case err != nil:
		return 0, false, err
	case k.now().Sub(time.Unix(made.Created, 0)) > ttl:
		if err := _store.RequestKeyDelete(hash, made.PipelineID); err != nil {
			return 0, false, err
		}
	case made.Fingerprint != fingerprint:
		return 0, false, errOtherRequest()
	default:
		return made.PipelineID, true, nil
	}
	k.sweep(_store)
	request := &model.RequestKey{Hash: hash, Fingerprint: fingerprint, Created: k.now().Unix()}
	id, err := create(request)
	if err != nil {
		return afterFailure(_store, request, err)
	}
	return id, false, nil
}

// afterFailure tells what became of a request whose create failed with cause: the
// pipeline may be there all the same, by another request with the key, or as the answer
// to its COMMIT was lost.
func afterFailure(_store store.Store, request *model.RequestKey, cause error) (int64, bool, error) {
	unknown := func(err error) (int64, bool, error) {
		log.Error().Err(errors.Join(cause, err)).Msg("cannot tell whether a request that failed made a pipeline")
		return 0, false, view.Errorf(view.Timeout, "it is not known whether it started: send it again with the same Idempotency-Key")
	}
	made, err := _store.RequestKeyFind(request.Hash)
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
		return 0, false, cause
	case err != nil:
		return unknown(err)
	case made.Fingerprint != request.Fingerprint:
		return 0, false, errOtherRequest()
	}
	if made.PipelineID == request.PipelineID {
		p, err := _store.GetPipeline(made.PipelineID)
		if err != nil {
			return unknown(err)
		}
		if p.Status.IsDone() {
			// ended as it could not start, which cause tells: sent again, the request is another try
			if err := _store.RequestKeyDelete(made.Hash, made.PipelineID); err != nil {
				log.Error().Err(err).Msg("cannot delete the idempotency key of a request that failed")
			}
			return 0, false, cause
		}
	}
	log.Warn().Err(cause).Int64("pipeline_id", made.PipelineID).Msg("a request failed, and its pipeline is there")
	return made.PipelineID, true, nil
}

// sweep lets go of the expired keys now and then.
func (k *idempotencyKeys) sweep(_store store.Store) {
	k.mu.Lock()
	due := k.made%idempotencySweepEvery == 0
	k.made++
	k.mu.Unlock()
	if !due {
		return
	}
	if err := _store.RequestKeysDeleteBefore(k.now().Add(-idempotencyKeyTTL).Unix()); err != nil {
		log.Error().Err(err).Msg("cannot delete the expired idempotency keys")
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
