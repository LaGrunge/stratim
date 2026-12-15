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

package jobs

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

var fast = KindOptions{FirstRetry: 10 * time.Millisecond, MaxRetry: 20 * time.Millisecond, MaxAttempts: 3}

// start runs r until the test ends, waiting for it to stop.
func start(t *testing.T, r *Runner) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel(nil)
		<-done
	})
}

func counts(t *testing.T, s store.Store) map[model.JobState]int64 {
	t.Helper()
	c, err := s.JobsCount()
	require.NoError(t, err)
	return c
}

// newRunner is New, failing the test on an error.
func newRunner(t *testing.T, s store.JobStore, opts Options) *Runner {
	t.Helper()
	r, err := New(s, opts)
	require.NoError(t, err)
	return r
}

func TestEnqueueRunsAtOnceAndDeletes(t *testing.T) {
	s := datastore.NewTestStore(t)
	// polling would take an hour: the job runs on the kick
	r := newRunner(t, s, Options{Poll: time.Hour})
	got := make(chan string, 1)
	require.NoError(t, r.Handle("echo", func(_ context.Context, job Job) error {
		var p struct{ Msg string }
		if err := job.Decode(&p); err != nil {
			return err
		}
		got <- p.Msg
		return nil
	}, KindOptions{}))
	start(t, r)

	created, err := r.Enqueue("echo", "k1", map[string]string{"Msg": "hi"}, 0)
	require.NoError(t, err)
	require.True(t, created)
	select {
	case msg := <-got:
		assert.Equal(t, "hi", msg)
	case <-time.After(5 * time.Second):
		t.Fatal("the job did not run")
	}
	assert.Eventually(t, func() bool { return len(counts(t, s)) == 0 }, 5*time.Second, 10*time.Millisecond,
		"a job done is deleted")
}

func TestEnqueueOnce(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{})
	created, err := r.Enqueue("echo", "k", 1, time.Hour)
	require.NoError(t, err)
	assert.True(t, created)
	created, err = r.Enqueue("echo", "k", 2, time.Hour)
	require.NoError(t, err)
	assert.False(t, created)
	_, err = r.Enqueue("echo", "", 1, 0)
	assert.Error(t, err, "a job needs a key")
	for _, kind := range []string{"", "Echo", "e cho", strings.Repeat("e", 51), "-e"} {
		_, err = r.Enqueue(kind, "k", 1, 0)
		assert.Error(t, err, "kind %q", kind)
		assert.Error(t, r.Handle(kind, nil, KindOptions{}), "kind %q", kind)
	}
	_, err = r.Enqueue(strings.Repeat("e", 50), "k", 1, time.Hour)
	assert.NoError(t, err)
}

func TestRetryUntilDone(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	var runs atomic.Int32
	var panicked atomic.Bool
	require.NoError(t, r.Handle("flaky", func(_ context.Context, job Job) error {
		n := runs.Add(1)
		assert.Equal(t, int(n), job.Attempt, "each run is an attempt")
		switch n {
		case 1:
			return errors.New("first")
		case 2:
			panicked.Store(true)
			panic("second") //nolint:forbidigo // a handler panicking is what is tested
		}
		return nil
	}, fast))
	start(t, r)

	_, err := r.Enqueue("flaky", "k", nil, 0)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return runs.Load() == 3 && len(counts(t, s)) == 0 }, 5*time.Second, 5*time.Millisecond)
	assert.True(t, panicked.Load(), "a panic is retried, not the server's end")
}

func TestGivenUp(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	var always, perm atomic.Int32
	require.NoError(t, r.Handle("always", func(context.Context, Job) error {
		always.Add(1)
		return errors.New("nope")
	}, fast))
	require.NoError(t, r.Handle("perm", func(context.Context, Job) error {
		perm.Add(1)
		return Permanent(errors.New("bad payload"))
	}, fast))
	start(t, r)

	_, err := r.Enqueue("always", "k", nil, 0)
	require.NoError(t, err)
	_, err = r.Enqueue("perm", "k", nil, 0)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return counts(t, s)[model.JobFailed] == 2 }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, int32(3), always.Load(), "MaxAttempts runs")
	assert.Equal(t, int32(1), perm.Load(), "a permanent error is not retried")
}

// Two servers on one store run each job once.
func TestTwoRunnersRunEachOnce(t *testing.T) {
	s := datastore.NewTestStore(t)
	var mu sync.Mutex
	ran := make(map[string]int)
	h := func(_ context.Context, job Job) error {
		mu.Lock()
		ran[job.Key]++
		mu.Unlock()
		return nil
	}
	a := newRunner(t, s, Options{Poll: 5 * time.Millisecond, Workers: 3})
	b := newRunner(t, s, Options{Poll: 5 * time.Millisecond, Workers: 3})
	require.NoError(t, a.Handle("w", h, KindOptions{}))
	require.NoError(t, b.Handle("w", h, KindOptions{}))
	const total = 100
	for i := range total {
		_, err := a.Enqueue("w", string(rune('a'+i%26))+string(rune('0'+i/26)), nil, time.Millisecond)
		require.NoError(t, err)
	}
	start(t, a)
	start(t, b)
	assert.Eventually(t, func() bool { return len(counts(t, s)) == 0 }, 10*time.Second, 10*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, ran, total)
	for key, n := range ran {
		assert.Equal(t, 1, n, key)
	}
}

// A job a stopped server held is run by the next once its lease expires,
// as the next attempt.
func TestLeaseExpiredRunAgain(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	attempt := make(chan int, 1)
	require.NoError(t, r.Handle("w", func(_ context.Context, job Job) error {
		attempt <- job.Attempt
		return nil
	}, KindOptions{}))
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	// the server that took it went away
	now := time.Now()
	taken, err := s.JobsClaim([]string{"w"}, now.UnixMilli(), now.Add(100*time.Millisecond).UnixMilli(), 1)
	require.NoError(t, err)
	require.Len(t, taken, 1)

	start(t, r)
	select {
	case n := <-attempt:
		assert.Equal(t, 2, n)
		assert.GreaterOrEqual(t, time.Since(now), 100*time.Millisecond, "not before the lease expired")
	case <-time.After(5 * time.Second):
		t.Fatal("the job was not run again")
	}
}

// A stopping server waits for the jobs it runs.
func TestStopWaitsForRunning(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond, Drain: 5 * time.Second})
	started := make(chan struct{})
	var finished atomic.Bool
	require.NoError(t, r.Handle("w", func(ctx context.Context, _ Job) error {
		close(started)
		time.Sleep(100 * time.Millisecond)
		finished.Store(true)
		return ctx.Err()
	}, KindOptions{}))
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	<-started
	cancel(nil)
	<-done
	assert.True(t, finished.Load(), "Run returned before its job ended")
	assert.Empty(t, counts(t, s), "the job finished and was deleted")
}

// A job that outlasts the drain is stopped and left for the next server
// to run at once, not after a backoff.
func TestStopAfterDrainLeavesForNext(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond, Drain: 50 * time.Millisecond})
	started := make(chan struct{})
	require.NoError(t, r.Handle("w", func(ctx context.Context, _ Job) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}, fast))
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	<-started
	cancel(nil)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after the drain")
	}
	jobs, err := s.JobsClaim([]string{"w"}, time.Now().UnixMilli(), time.Now().Add(time.Minute).UnixMilli(), 1)
	require.NoError(t, err)
	require.Len(t, jobs, 1, "due at once for the next server")
	assert.Equal(t, 2, jobs[0].Attempts)
	assert.Zero(t, jobs[0].Failures, "a run stopped with the server is no failure")
}

// The failures of a job are its handler's errors and its leases expired,
// together: MaxAttempts of them give it up.
func TestLeaseLostAndErrorsCountTogether(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	var runs atomic.Int32
	require.NoError(t, r.Handle("w", func(context.Context, Job) error {
		runs.Add(1)
		return errors.New("nope")
	}, fast))
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	// the server that took it went away
	now := time.Now().UnixMilli()
	taken, err := s.JobsClaim([]string{"w"}, now, now, 1)
	require.NoError(t, err)
	require.Len(t, taken, 1)
	start(t, r)
	assert.Eventually(t, func() bool { return counts(t, s)[model.JobFailed] == 1 }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, int32(fast.MaxAttempts-1), runs.Load(), "the lease lost was a failure")
}

// The metrics of a Runner go to its registerer, once.
func TestMetricsRegistered(t *testing.T) {
	reg := prometheus.NewRegistry()
	_ = newRunner(t, datastore.NewTestStore(t), Options{Registerer: reg})
	families, err := reg.Gather()
	require.NoError(t, err)
	names := make([]string, 0, len(families))
	for _, f := range families {
		names = append(names, f.GetName())
	}
	assert.Contains(t, names, "woodpecker_job_claim_errors_total")
	_, err = New(datastore.NewTestStore(t), Options{Registerer: reg})
	assert.Error(t, err, "registered twice")
}

func TestTimeout(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	var runs atomic.Int32
	require.NoError(t, r.Handle("slow", func(ctx context.Context, _ Job) error {
		if runs.Add(1) == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}, KindOptions{Timeout: 20 * time.Millisecond, FirstRetry: time.Millisecond}))
	start(t, r)
	_, err := r.Enqueue("slow", "k", nil, 0)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return runs.Load() == 2 && len(counts(t, s)) == 0 }, 5*time.Second, 5*time.Millisecond)
}

// An error cut to the length kept stays valid UTF-8, so the store takes
// it and the job ends failed, not run forever.
func TestLongErrorKept(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	msg := "x" + strings.Repeat("ж", 750)
	require.NoError(t, r.Handle("w", func(context.Context, Job) error {
		return Permanent(errors.New(msg))
	}, fast))
	start(t, r)
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return counts(t, s)[model.JobFailed] == 1 }, 5*time.Second, 5*time.Millisecond)

	kept := reason(errors.New(msg))
	assert.True(t, utf8.ValidString(kept))
	assert.LessOrEqual(t, len(kept), maxErrorLen)
	assert.Equal(t, maxErrorLen-1, len(kept), "cut before the rune that crosses the limit")
	assert.Equal(t, "a?b", reason(errors.New("a\xffb")))
}

// A job whose leases kept expiring, each run ending its server, is given
// up once past MaxAttempts, not run again forever.
func TestLeaseLostTooOftenGivenUp(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	var runs atomic.Int32
	require.NoError(t, r.Handle("w", func(context.Context, Job) error {
		runs.Add(1)
		return nil
	}, fast))
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	for range fast.MaxAttempts {
		now := time.Now().UnixMilli()
		taken, err := s.JobsClaim([]string{"w"}, now, now, 1)
		require.NoError(t, err)
		require.Len(t, taken, 1)
	}
	start(t, r)
	assert.Eventually(t, func() bool { return counts(t, s)[model.JobFailed] == 1 }, 5*time.Second, 5*time.Millisecond)
	assert.Zero(t, runs.Load())
}

// A job of a kind this server does not handle, as one a store comparing
// kinds otherwise gave it, is put back, not left running.
func TestUnhandledPutBack(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{})
	now := time.Now()
	_, err := s.JobEnqueue(&model.Job{
		Kind: "gone", Key: "k", State: model.JobRunning, Attempts: 1,
		RunAt: now.UnixMilli(), Created: now.UnixMilli(), Updated: now.UnixMilli(),
	})
	require.NoError(t, err)
	jobs, err := s.JobsClaim([]string{"gone"}, now.Add(time.Second).UnixMilli(), now.Add(time.Minute).UnixMilli(), 1)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	r.run(t.Context(), jobs[0])
	c := counts(t, s)
	assert.Equal(t, int64(1), c[model.JobPending])
	assert.Equal(t, "no handler of kind \"gone\"", jobs[0].Error)
}

func TestRetryDelay(t *testing.T) {
	opts := KindOptions{FirstRetry: time.Second, MaxRetry: 10 * time.Second}
	assert.Equal(t, time.Second, retryDelay(opts, 1))
	assert.Equal(t, 2*time.Second, retryDelay(opts, 2))
	assert.Equal(t, 8*time.Second, retryDelay(opts, 4))
	assert.Equal(t, 10*time.Second, retryDelay(opts, 5))
	assert.Equal(t, 10*time.Second, retryDelay(opts, 1000))
}

func TestHandleAfterRunRefused(t *testing.T) {
	r := newRunner(t, datastore.NewTestStore(t), Options{Poll: time.Hour})
	require.NoError(t, r.Handle("a", func(context.Context, Job) error { return nil }, KindOptions{}))
	start(t, r)
	assert.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.running
	}, time.Second, time.Millisecond)
	assert.ErrorIs(t, r.Handle("b", nil, KindOptions{}), ErrRunning)
}
