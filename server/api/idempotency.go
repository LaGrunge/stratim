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
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// IdempotencyKeyHeader makes a request that creates something safe to
	// send again: the same key answers with what the first request made.
	IdempotencyKeyHeader = "Idempotency-Key"
	// An idempotency key has at most idempotencyKeyMaxLen bytes.
	idempotencyKeyMaxLen = 200
	// A key is kept for idempotencyKeyTTL after its request succeeded.
	idempotencyKeyTTL = time.Hour
	// At most idempotencyKeysMax keys are kept; a request with a new key
	// beyond them is refused as overloaded.
	idempotencyKeysMax = 10000
	// The expired keys are let go of every idempotencySweepEvery new keys.
	idempotencySweepEvery = 100
)

// IdempotencyKeys run what a request with an Idempotency-Key makes once per
// key, see Do.
type IdempotencyKeys interface {
	// Do runs create once for the key: a request with the same key gets
	// the id the first one made, told replayed, or waits for it while it
	// runs, until the context ends. A key used for another request, as the
	// fingerprint tells, is a conflict. A create that failed is forgotten:
	// the next request with the key runs create again.
	Do(ctx context.Context, key, fingerprint string, create func() (int64, error)) (id int64, replayed bool, err error)
}

// NewIdempotencyKeys keeps the keys in memory, for idempotencyKeyTTL.
func NewIdempotencyKeys() IdempotencyKeys { return newIdempotencyKeys(time.Now) }

// idempotencyKeys remembers what the requests with a key made, for a while.
type idempotencyKeys struct {
	now   func() time.Time
	mu    sync.Mutex
	byKey map[string]*idempotent
	added int
}

// idempotent is the request of a key: running until done is closed, then
// what it made, if it succeeded.
type idempotent struct {
	fingerprint string
	done        chan struct{}
	id          int64
	ok          bool
	at          time.Time
}

func newIdempotencyKeys(now func() time.Time) *idempotencyKeys {
	return &idempotencyKeys{now: now, byKey: make(map[string]*idempotent)}
}

func (k *idempotencyKeys) Do(ctx context.Context, key, fingerprint string, create func() (int64, error)) (int64, bool, error) {
	for {
		k.mu.Lock()
		e, ok := k.byKey[key]
		if ok && e.ok && k.now().Sub(e.at) > idempotencyKeyTTL {
			delete(k.byKey, key)
			ok = false
		}
		if !ok {
			if k.added++; k.added%idempotencySweepEvery == 0 {
				k.sweep()
			}
			if len(k.byKey) >= idempotencyKeysMax {
				k.mu.Unlock()
				return 0, false, &view.Error{Kind: view.Overloaded, Msg: "too many idempotency keys, try again later", RetryAfter: time.Minute}
			}
			e = &idempotent{fingerprint: fingerprint, done: make(chan struct{})}
			k.byKey[key] = e
			k.mu.Unlock()
			return k.run(key, e, create)
		}
		k.mu.Unlock()
		if e.fingerprint != fingerprint {
			return 0, false, view.Errorf(view.Conflict, "Idempotency-Key: used for another request")
		}
		select {
		case <-e.done:
		case <-ctx.Done():
			return 0, false, ctx.Err()
		}
		if e.ok {
			return e.id, true, nil
		}
		// it failed and was forgotten: try again
	}
}

// run runs create for the key; a create that fails, or panics, is
// forgotten.
func (k *idempotencyKeys) run(key string, e *idempotent, create func() (int64, error)) (id int64, replayed bool, err error) {
	returned := false
	defer func() {
		k.mu.Lock()
		if returned && err == nil {
			e.id, e.ok, e.at = id, true, k.now()
		} else {
			delete(k.byKey, key)
		}
		k.mu.Unlock()
		close(e.done)
	}()
	id, err = create()
	returned = true
	return id, false, err
}

// sweep lets go of the expired keys. The caller holds mu.
func (k *idempotencyKeys) sweep() {
	now := k.now()
	for key, e := range k.byKey {
		if e.ok && now.Sub(e.at) > idempotencyKeyTTL {
			delete(k.byKey, key)
		}
	}
}
