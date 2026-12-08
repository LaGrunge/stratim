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

package view

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// fakeForge answers the reads of a PullSource with what is set, counting
// them; a read waits while gate is set.
type fakeForge struct {
	mu    sync.Mutex
	pulls []*model.PullRequest
	err   error
	gate  chan struct{}
	reads atomic.Int32
}

func (f *fakeForge) set(pulls []*model.PullRequest, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls, f.err = pulls, err
}

func (f *fakeForge) read(ctx context.Context, _ store.Store, _ *model.Repo, page, _ int) ([]*model.PullRequest, error) {
	if page > 1 {
		return nil, nil
	}
	f.reads.Add(1)
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pulls, f.err
}

// clock is a time that moves when told.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

func newTestSource(f *fakeForge) (*PullSource, *clock, *atomic.Int32) {
	c := &clock{at: time.Unix(1_800_000_000, 0)}
	src := NewPullSource(f.read, time.Minute)
	src.now = c.now
	changes := new(atomic.Int32)
	src.OnChange(func(int64) { changes.Add(1) })
	return src, c, changes
}

// settled waits until the source reads nothing.
func settled(t *testing.T, src *PullSource) {
	t.Helper()
	require.Eventually(t, func() bool {
		src.mu.Lock()
		defer src.mu.Unlock()
		for _, e := range src.entries {
			if e.reading {
				return false
			}
		}
		return true
	}, 5*time.Second, time.Millisecond)
}

// TestPullSourceNeverWaits: a repo asked for the first time is told as
// warming at once, while its forge is read in the background; once read,
// it is told from memory without a read.
func TestPullSourceNeverWaits(t *testing.T) {
	f := &fakeForge{gate: make(chan struct{})}
	f.set([]*model.PullRequest{{Index: "1"}}, nil)
	src, _, changes := newTestSource(f)
	repo := &model.Repo{ID: 7}

	for range 3 {
		_, err := src.Open(nil, repo)
		assert.ErrorIs(t, err, ErrWarming, "told at once, while the forge is slow")
	}
	require.Eventually(t, func() bool { return f.reads.Load() == 1 }, 5*time.Second, time.Millisecond)
	close(f.gate)
	settled(t, src)
	assert.EqualValues(t, 1, f.reads.Load(), "one read for the three")
	assert.EqualValues(t, 1, changes.Load(), "the first read is a change")

	for range 3 {
		got, err := src.Open(nil, repo)
		require.NoError(t, err)
		assert.Len(t, got, 1)
	}
	assert.EqualValues(t, 1, f.reads.Load(), "told from memory")
}

// TestPullSourceRefreshes: once older than the TTL, the pull requests read
// are still told at once and read again in the background; only a read
// that tells another list is a change.
func TestPullSourceRefreshes(t *testing.T) {
	f := &fakeForge{}
	f.set([]*model.PullRequest{{Index: "1"}}, nil)
	src, c, changes := newTestSource(f)
	repo := &model.Repo{ID: 7}
	_, _ = src.Open(nil, repo)
	settled(t, src)

	c.add(time.Minute)
	f.set([]*model.PullRequest{{Index: "1"}, {Index: "2"}}, nil)
	got, err := src.Open(nil, repo)
	require.NoError(t, err)
	assert.Len(t, got, 1, "the old list, at once")
	settled(t, src)
	assert.EqualValues(t, 2, f.reads.Load())
	assert.EqualValues(t, 2, changes.Load())
	got, _ = src.Open(nil, repo)
	assert.Len(t, got, 2, "the new list")

	c.add(time.Minute)
	_, _ = src.Open(nil, repo)
	settled(t, src)
	assert.EqualValues(t, 3, f.reads.Load())
	assert.EqualValues(t, 2, changes.Load(), "the same list is no change")
}

// TestPullSourceFailures: a forge that does not answer keeps the list read
// before; one never read is told by its error, and asked again only after
// failTTL.
func TestPullSourceFailures(t *testing.T) {
	f := &fakeForge{}
	f.set(nil, errors.New("down"))
	src, c, changes := newTestSource(f)
	assert.Equal(t, pullsFailTTL, src.failTTL, "shorter than the TTL")
	repo := &model.Repo{ID: 9}
	_, _ = src.Open(nil, repo)
	settled(t, src)
	_, err := src.Open(nil, repo)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrWarming)
	assert.EqualValues(t, 1, changes.Load(), "from warming to failed is a change")
	settled(t, src)
	assert.EqualValues(t, 1, f.reads.Load(), "not asked again at once")

	c.add(pullsFailTTL)
	f.set([]*model.PullRequest{{Index: "1"}}, nil)
	_, _ = src.Open(nil, repo)
	settled(t, src)
	assert.EqualValues(t, 2, f.reads.Load(), "asked again later")
	got, err := src.Open(nil, repo)
	require.NoError(t, err)
	assert.Len(t, got, 1)

	c.add(time.Minute)
	f.set(nil, errors.New("down"))
	_, _ = src.Open(nil, repo)
	settled(t, src)
	got, err = src.Open(nil, repo)
	require.NoError(t, err, "the list read before is kept")
	assert.Len(t, got, 1)

	assert.Zero(t, NewPullSource(nil, 0).failTTL, "no longer than the TTL")
}

// TestPullSourceChanged: a webhook makes a repo asked for read again at
// once, once more when it comes during a read; a repo nobody asked for is
// not read.
func TestPullSourceChanged(t *testing.T) {
	f := &fakeForge{}
	src, _, _ := newTestSource(f)
	src.Changed(5)
	assert.EqualValues(t, 0, f.reads.Load(), "nobody asked for it")

	repo := &model.Repo{ID: 5}
	_, _ = src.Open(nil, repo)
	settled(t, src)
	src.Changed(5)
	settled(t, src)
	assert.EqualValues(t, 2, f.reads.Load(), "read at once, though not old")

	gate := make(chan struct{})
	f.mu.Lock()
	f.gate = gate
	f.mu.Unlock()
	src.Changed(5)
	require.Eventually(t, func() bool { return f.reads.Load() == 3 }, 5*time.Second, time.Millisecond)
	src.Changed(5)
	src.Changed(5)
	f.mu.Lock()
	f.gate = nil
	f.mu.Unlock()
	close(gate)
	settled(t, src)
	assert.EqualValues(t, 4, f.reads.Load(), "once more for those during the read")
}

// TestPullSourceSweep: the repos asked for are read again when due; those
// nobody asked for in a while are forgotten.
func TestPullSourceSweep(t *testing.T) {
	f := &fakeForge{}
	src, c, _ := newTestSource(f)
	_, _ = src.Open(nil, &model.Repo{ID: 1})
	settled(t, src)
	c.add(time.Minute)
	src.sweep()
	settled(t, src)
	assert.EqualValues(t, 2, f.reads.Load(), "due, read again")

	c.add(pullsIdle)
	src.sweep()
	settled(t, src)
	src.mu.Lock()
	assert.Empty(t, src.entries, "forgotten")
	src.mu.Unlock()
}

// TestPullSourceWarm: a repo warmed at start is read once, not again while
// nobody asks for it, and forgotten after the idle time; asked for, it is
// read again after the TTL.
func TestPullSourceWarm(t *testing.T) {
	f := &fakeForge{}
	f.set([]*model.PullRequest{{Index: "1"}}, nil)
	src, c, _ := newTestSource(f)
	warmed, asked := &model.Repo{ID: 1}, &model.Repo{ID: 2}

	src.warm(nil, warmed)
	src.warm(nil, warmed)
	settled(t, src)
	assert.EqualValues(t, 1, f.reads.Load())

	c.add(2 * time.Minute)
	src.sweep()
	settled(t, src)
	assert.EqualValues(t, 1, f.reads.Load(), "not asked for: not read again")

	pulls, err := src.Open(nil, warmed)
	require.NoError(t, err)
	assert.Len(t, pulls, 1, "asked for: told from the warm read")
	settled(t, src)
	assert.EqualValues(t, 2, f.reads.Load(), "older than the TTL: read again once asked for")

	src.warm(nil, asked)
	settled(t, src)
	c.add(pullsIdle)
	src.sweep()
	src.mu.Lock()
	_, kept := src.entries[asked.ID]
	src.mu.Unlock()
	assert.False(t, kept, "warmed and never asked for: forgotten")
}

// TestPullSourcePanic: a forge client that panics fails the read; the
// source reads again later.
func TestPullSourcePanic(t *testing.T) {
	var reads atomic.Int32
	src := NewPullSource(func(context.Context, store.Store, *model.Repo, int, int) ([]*model.PullRequest, error) {
		if reads.Add(1) == 1 {
			panic("a malformed answer") //nolint:forbidigo // a forge client that panics is what is tested
		}
		return nil, nil
	}, time.Minute)
	c := &clock{at: time.Unix(1_800_000_000, 0)}
	src.now = c.now
	repo := &model.Repo{ID: 1}

	_, err := src.Open(nil, repo)
	require.ErrorIs(t, err, ErrWarming)
	settled(t, src)
	_, err = src.Open(nil, repo)
	require.ErrorContains(t, err, "panicked")
	assert.Len(t, src.slots, 0, "the slot is given back")

	c.add(pullsFailTTL)
	_, _ = src.Open(nil, repo)
	settled(t, src)
	pulls, err := src.Open(nil, repo)
	require.NoError(t, err)
	assert.Empty(t, pulls)
}

// TestPullSourceStale: the list read before is told while the forge fails,
// with the error once it failed for longer than PullsStale.
func TestPullSourceStale(t *testing.T) {
	f := &fakeForge{}
	f.set([]*model.PullRequest{{Index: "1"}}, nil)
	src, c, _ := newTestSource(f)
	repo := &model.Repo{ID: 1}
	_, _ = src.Open(nil, repo)
	settled(t, src)

	down := errors.New("down")
	f.set(nil, down)
	c.add(time.Minute)
	_, _ = src.Open(nil, repo)
	settled(t, src)
	pulls, err := src.Open(nil, repo)
	require.NoError(t, err, "failing for less than PullsStale")
	assert.Len(t, pulls, 1)

	c.add(PullsStale)
	pulls, err = src.Open(nil, repo)
	var stale *StaleError
	require.ErrorAs(t, err, &stale)
	assert.ErrorIs(t, err, down)
	assert.Len(t, pulls, 1, "told still, as last read")
	assert.Equal(t, time.Unix(1_800_000_000, 0), stale.ReadAt)
}

// TestPullSourceWait: Wait returns once the reads of a source whose
// context ended end.
func TestPullSourceWait(t *testing.T) {
	f := &fakeForge{gate: make(chan struct{})}
	src, _, _ := newTestSource(f)
	st := mocks.NewMockStore(t)
	st.On("RepoListAll", true, mock.Anything).Return(nil, nil)
	ctx, stop := context.WithCancelCause(t.Context())
	src.Start(ctx, st)
	_, _ = src.Open(nil, &model.Repo{ID: 1})
	require.Eventually(t, func() bool { return f.reads.Load() == 1 }, 5*time.Second, time.Millisecond)
	stop(nil)
	done := make(chan struct{})
	go func() {
		src.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return")
	}
}
