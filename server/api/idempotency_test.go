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

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// keysEnv sends requests that make a pipeline each.
type keysEnv struct {
	*idempotencyKeys
	store store.Store
	repo  *model.Repo
	at    time.Time
	made  atomic.Int64
	ttl   time.Duration
}

func newKeysEnv(t *testing.T) *keysEnv {
	t.Helper()
	env := &keysEnv{store: newTestStore(t), repo: &model.Repo{FullName: "o/r", Owner: "o", Name: "r"}, at: time.Unix(1_800_000_000, 0), ttl: idempotencyKeyTTL}
	require.NoError(t, env.store.CreateRepo(env.repo))
	env.anotherServer()
	return env
}

func (env *keysEnv) anotherServer() {
	env.idempotencyKeys = newIdempotencyKeys(func() time.Time { return env.at })
}

func (env *keysEnv) create(request *model.RequestKey) (int64, error) {
	p := &model.Pipeline{RepoID: env.repo.ID, Request: request}
	err := env.store.CreatePipeline(p)
	env.made.Add(1)
	return p.ID, err
}

func (env *keysEnv) do(t *testing.T, principal, key, fingerprint string, create CreateOnce) (int64, bool, error) {
	t.Helper()
	return env.DoWithin(t.Context(), env.store, principal, key, fingerprint, env.ttl, create)
}

func TestIdempotencyKeys(t *testing.T) {
	env := newKeysEnv(t)
	first, replayed, err := env.do(t, "u", "k", "p1", env.create)
	require.NoError(t, err)
	assert.False(t, replayed)

	for range 2 {
		id, replayed, err := env.do(t, "u", "k", "p1", env.create)
		require.NoError(t, err)
		assert.Equal(t, first, id, "the same key, the same id")
		assert.True(t, replayed)

		_, _, err = env.do(t, "u", "k", "p2", env.create)
		e, ok := errors.AsType[*view.Error](err)
		require.True(t, ok)
		assert.Equal(t, view.Conflict, e.Kind, "a key used for another request")
		env.anotherServer() // it has what is stored
	}

	for _, other := range [][2]string{{"other", "k"}, {"u", "K"}, {"u", "k "}} {
		id, replayed, err := env.do(t, other[0], other[1], "p1", env.create)
		require.NoError(t, err)
		assert.False(t, replayed, "%q is another key", other)
		assert.NotEqual(t, first, id)
	}

	env.at = env.at.Add(idempotencyKeyTTL + time.Second)
	id, replayed, err := env.do(t, "u", "k", "p1", env.create)
	require.NoError(t, err)
	assert.NotEqual(t, first, id, "an expired key is new")
	assert.False(t, replayed)
}

func TestIdempotencyKeyOfAFailure(t *testing.T) {
	env := newKeysEnv(t)
	_, _, err := env.do(t, "u", "k", "p", func(*model.RequestKey) (int64, error) { return 0, errors.New("broken") })
	require.Error(t, err)
	_, _, err = env.do(t, "u", "k", "p", func(request *model.RequestKey) (int64, error) {
		id, err := env.create(request)
		require.NoError(t, err)
		p, err := env.store.GetPipeline(id)
		require.NoError(t, err)
		p.Status = model.StatusError
		require.NoError(t, env.store.UpdatePipeline(p))
		return 0, errors.New("it could not start, and ended")
	})
	require.Error(t, err)
	id, replayed, err := env.do(t, "u", "k", "p", env.create)
	require.NoError(t, err)
	assert.False(t, replayed, "a failure is forgotten")

	// the pipeline is deleted, as one with nothing to run is
	pl, err := env.store.GetPipeline(id)
	require.NoError(t, err)
	require.NoError(t, env.store.DeletePipeline(pl))
	_, replayed, err = env.do(t, "u", "k", "p", env.create)
	require.NoError(t, err)
	assert.False(t, replayed)
}

// lossyStore has the answers of the writes lost, and then those of the reads of the
// keys and of the pipelines too.
type lossyStore struct {
	store.Store
	reads, down bool
}

var errLost = errors.New("connection reset")

func (s *lossyStore) CreatePipeline(p *model.Pipeline, steps ...*model.Step) error {
	if err := s.Store.CreatePipeline(p, steps...); err != nil {
		return err
	}
	s.down = s.reads
	return errLost
}

func (s *lossyStore) RequestKeyFind(hash string) (*model.RequestKey, error) {
	if s.down {
		return nil, errLost
	}
	return s.Store.RequestKeyFind(hash)
}

// The answer to the COMMIT is lost: the pipeline is there, and is the answer, or it is
// told that nobody knows; either way the key stays.
func TestIdempotencyKeyOfALostCommit(t *testing.T) {
	env := newKeysEnv(t)
	kept := env.store
	lossy := &lossyStore{Store: kept}
	env.store = lossy
	id, replayed, err := env.do(t, "u", "k", "p", env.create)
	require.NoError(t, err)
	assert.True(t, replayed)
	p, err := kept.GetPipeline(id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, p.Number)

	lossy.reads = true
	_, _, err = env.do(t, "u", "k2", "p", env.create)
	e, ok := errors.AsType[*view.Error](err)
	require.True(t, ok, err)
	assert.Equal(t, view.Timeout, e.Kind)
	assert.Contains(t, e.Msg, "not known whether it started")
	env.store = kept
	id, replayed, err = env.do(t, "u", "k2", "p", env.create)
	require.NoError(t, err)
	assert.True(t, replayed)
	count, err := kept.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
	p, err = kept.GetPipeline(id)
	require.NoError(t, err)
	assert.EqualValues(t, 2, p.Number)
}

// Whether the key made a pipeline cannot be read: nothing is made.
func TestIdempotencyKeyThatCannotBeRead(t *testing.T) {
	env := newKeysEnv(t)
	kept := env.store
	env.store = &lossyStore{Store: kept, down: true}
	_, _, err := env.do(t, "u", "k", "p", env.create)
	require.ErrorIs(t, err, errLost)
	assert.Zero(t, env.made.Load())
	env.store = kept
	_, replayed, err := env.do(t, "u", "k", "p", env.create)
	require.NoError(t, err)
	assert.False(t, replayed)
}

// The expired keys are deleted by the requests with others.
func TestIdempotencyKeysExpire(t *testing.T) {
	env := newKeysEnv(t)
	_, _, err := env.do(t, "u", "old", "p", env.create)
	require.NoError(t, err)
	env.at = env.at.Add(idempotencyKeyTTL / 2)
	_, _, err = env.do(t, "u", "recent", "p", env.create)
	require.NoError(t, err)
	env.at = env.at.Add(idempotencyKeyTTL/2 + time.Second)
	for i := range idempotencySweepEvery {
		_, _, err = env.do(t, "u", fmt.Sprint(i), "p", env.create)
		require.NoError(t, err)
	}
	_, err = env.store.RequestKeyFind(sha256Hex("u\x00old"))
	require.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = env.store.RequestKeyFind(sha256Hex("u\x00recent"))
	require.NoError(t, err)
}

// Two servers over one database: the store takes one of the requests at once.
func TestIdempotencyKeyOfTwoServers(t *testing.T) {
	env := newKeysEnv(t)
	servers := []*idempotencyKeys{newIdempotencyKeys(env.now), newIdempotencyKeys(env.now)}
	var arrived sync.WaitGroup
	arrived.Add(len(servers))
	create := func(request *model.RequestKey) (int64, error) {
		arrived.Done() // a third time it would panic
		arrived.Wait()
		return env.create(request)
	}
	var wg sync.WaitGroup
	var first atomic.Int64
	ids := make([]int64, 20)
	for i := range ids {
		wg.Go(func() {
			id, replayed, err := servers[i%2].Do(t.Context(), env.store, "u", "k", "p", create)
			assert.NoError(t, err)
			if !replayed {
				first.Add(1)
			}
			ids[i] = id
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, first.Load())
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
	count, err := env.store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)

	// the key is of another request there
	arrived.Add(len(servers))
	errs := make([]error, 2)
	for i, server := range servers {
		wg.Go(func() {
			_, _, errs[i] = server.Do(t.Context(), env.store, "u", "k2", []string{"start", "restart"}[i], create)
		})
	}
	wg.Wait()
	lost := errs[0]
	if lost == nil {
		lost = errs[1]
	} else {
		require.NoError(t, errs[1])
	}
	e, ok := errors.AsType[*view.Error](lost)
	require.True(t, ok, lost)
	assert.Equal(t, view.Conflict, e.Kind)
}

// A create that did not come to its end (it panics) leaves the key to the next request, which finds
// the pipeline, if it was made.
func TestIdempotencyKeyOfAPanic(t *testing.T) {
	env := newKeysEnv(t)
	assert.Panics(t, func() {
		_, _, _ = env.do(t, "u", "k", "p", func(*model.RequestKey) (int64, error) { panic("broken") }) //nolint:forbidigo // the test is of one
	})
	_, replayed, err := env.do(t, "u", "k", "p", env.create)
	require.NoError(t, err)
	assert.False(t, replayed)

	assert.Panics(t, func() {
		_, _, _ = env.do(t, "u", "late", "p", func(request *model.RequestKey) (int64, error) {
			_, err := env.create(request)
			require.NoError(t, err)
			panic("broken") //nolint:forbidigo // the test is of one
		})
	})
	made := env.made.Load()
	env.anotherServer()
	_, replayed, err = env.do(t, "u", "late", "p", env.create)
	require.NoError(t, err)
	assert.True(t, replayed)
	assert.Equal(t, made, env.made.Load(), "no second one")
}

// TestIdempotencyKeyAtOnce: requests with one key at once make one thing.
func TestIdempotencyKeyAtOnce(t *testing.T) {
	env := newKeysEnv(t)
	started, release := make(chan struct{}), make(chan struct{})
	create := func(request *model.RequestKey) (int64, error) {
		close(started) // a second time it would panic
		<-release
		return env.create(request)
	}
	var wg sync.WaitGroup
	ids := make([]int64, 8)
	for i := range ids {
		wg.Go(func() {
			id, _, err := env.do(t, "u", "k", "p", create)
			assert.NoError(t, err)
			ids[i] = id
		})
	}
	<-started
	_, _, err := env.do(t, "u", "k", "another", create)
	e, ok := errors.AsType[*view.Error](err)
	require.True(t, ok)
	assert.Equal(t, view.Conflict, e.Kind, "told while the first still runs")
	close(release)
	wg.Wait()
	assert.Equal(t, int64(1), env.made.Load())
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
	assert.Empty(t, env.running)
}

// A key kept for less than the default is made again once that passed,
// counted from when its request made the pipeline, not from any clock's edge.
func TestIdempotencyKeyWithin(t *testing.T) {
	env := newKeysEnv(t)
	env.at, env.ttl = time.Unix(1_000_119, 0), 2*time.Minute // a second before a whole 2 minutes
	first, _, err := env.do(t, "1/0", "k", "f", env.create)
	require.NoError(t, err)
	env.at = env.at.Add(time.Second)
	again, replayed, err := env.do(t, "1/0", "k", "f", env.create)
	require.NoError(t, err)
	assert.True(t, replayed, "a second later, across the edge of a minute")
	assert.Equal(t, first, again)

	env.at = env.at.Add(2*time.Minute + time.Second)
	later, replayed, err := env.do(t, "1/0", "k", "f", env.create)
	require.NoError(t, err)
	assert.False(t, replayed, "made again once its time passed")
	assert.NotEqual(t, first, later)

	env.ttl = 2 * time.Hour
	_, replayed, err = env.do(t, "1/0", "k", "f", env.create)
	require.NoError(t, err)
	assert.True(t, replayed)
	env.at = env.at.Add(idempotencyKeyTTL + time.Second)
	_, replayed, err = env.do(t, "1/0", "k", "f", env.create)
	require.NoError(t, err)
	assert.False(t, replayed, "kept an hour at most")
}
