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
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func TestIdempotencyKeys(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	keys := newIdempotencyKeys(func() time.Time { return now })
	var made atomic.Int64
	create := func() (int64, error) { return made.Add(1), nil }

	id, replayed, err := keys.Do(t.Context(), "u", "k", "p1", create)
	require.NoError(t, err)
	assert.Equal(t, int64(1), id)
	assert.False(t, replayed)

	id, replayed, err = keys.Do(t.Context(), "u", "k", "p1", create)
	require.NoError(t, err)
	assert.Equal(t, int64(1), id, "the same key, the same id")
	assert.True(t, replayed)

	_, _, err = keys.Do(t.Context(), "u", "k", "p2", create)
	e, ok := errors.AsType[*view.Error](err)
	require.True(t, ok)
	assert.Equal(t, view.Conflict, e.Kind, "a key used for another request")

	id, _, err = keys.Do(t.Context(), "other", "k", "p1", create)
	require.NoError(t, err)
	assert.Equal(t, int64(2), id, "keys are of their user")

	now = now.Add(idempotencyKeyTTL + time.Second)
	id, replayed, err = keys.Do(t.Context(), "u", "k", "p1", create)
	require.NoError(t, err)
	assert.Equal(t, int64(3), id, "an expired key is new")
	assert.False(t, replayed)
}

func TestIdempotencyKeyOfAFailure(t *testing.T) {
	keys := newIdempotencyKeys(time.Now)
	_, _, err := keys.Do(t.Context(), "u", "k", "p", func() (int64, error) { return 0, errors.New("broken") })
	require.Error(t, err)
	id, replayed, err := keys.Do(t.Context(), "u", "k", "p", func() (int64, error) { return 7, nil })
	require.NoError(t, err)
	assert.Equal(t, int64(7), id, "a failure is forgotten")
	assert.False(t, replayed)
}

// TestIdempotencyKeyAtOnce: requests with one key at once make one thing.
func TestIdempotencyKeyAtOnce(t *testing.T) {
	keys := newIdempotencyKeys(time.Now)
	var made atomic.Int64
	release := make(chan struct{})
	create := func() (int64, error) { //nolint:unparam // the signature Do takes
		<-release
		return made.Add(1), nil
	}
	var wg sync.WaitGroup
	ids := make([]int64, 8)
	for i := range ids {
		wg.Go(func() {
			id, _, err := keys.Do(t.Context(), "u", "k", "p", create)
			assert.NoError(t, err)
			ids[i] = id
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	assert.Equal(t, int64(1), made.Load())
	for _, id := range ids {
		assert.Equal(t, int64(1), id)
	}
}

// TestIdempotencyKeysOfAPrincipalAreBounded: one user cannot take the keys
// of all.
func TestIdempotencyKeysOfAPrincipalAreBounded(t *testing.T) {
	keys := newIdempotencyKeys(time.Now)
	create := func() (int64, error) { return 1, nil }
	for i := range idempotencyKeysPerPrincipal {
		_, _, err := keys.Do(t.Context(), "greedy", fmt.Sprint(i), "p", create)
		require.NoError(t, err)
	}
	_, _, err := keys.Do(t.Context(), "greedy", "one more", "p", create)
	e, ok := errors.AsType[*view.Error](err)
	require.True(t, ok)
	assert.Equal(t, view.Overloaded, e.Kind)
	_, _, err = keys.Do(t.Context(), "other", "k", "p", create)
	assert.NoError(t, err, "another user is not bounded by it")
}

// A key kept for less than the default is made again once that passed,
// counted from when its request succeeded, not from any clock's edge.
func TestIdempotencyKeyWithin(t *testing.T) {
	now := time.Unix(1_000_119, 0) // a second before a whole 2 minutes
	keys := newIdempotencyKeys(func() time.Time { return now })
	made := int64(0)
	create := func() (int64, error) { made++; return made, nil }

	id, replayed, err := keys.DoWithin(t.Context(), "1/0", "k", "f", 2*time.Minute, create)
	require.NoError(t, err)
	assert.False(t, replayed)
	now = now.Add(time.Second)
	again, replayed, err := keys.DoWithin(t.Context(), "1/0", "k", "f", 2*time.Minute, create)
	require.NoError(t, err)
	assert.True(t, replayed, "a second later, across the edge of a minute")
	assert.Equal(t, id, again)

	now = now.Add(2*time.Minute + time.Second)
	later, replayed, err := keys.DoWithin(t.Context(), "1/0", "k", "f", 2*time.Minute, create)
	require.NoError(t, err)
	assert.False(t, replayed, "made again once its time passed")
	assert.NotEqual(t, id, later)

	_, replayed, err = keys.DoWithin(t.Context(), "1/0", "k", "f", 2*time.Hour, create)
	require.NoError(t, err)
	assert.True(t, replayed, "kept an hour at most, and at least as asked")
}
