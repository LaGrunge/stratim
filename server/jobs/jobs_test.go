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
	"strconv"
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

// failsSeen is a store that tells the failures of each job given up.
type failsSeen struct {
	store.JobStore
	given chan int
}

func seeFails(s store.JobStore) *failsSeen {
	return &failsSeen{JobStore: s, given: make(chan int, 10)}
}

func (f *failsSeen) JobFail(job *model.Job, now int64, failures int, reason string) (bool, error) {
	// told once stored: the job can be queued again from then on
	held, err := f.JobStore.JobFail(job, now, failures, reason)
	f.given <- failures
	return held, err
}

// givenUp is the failures of the next job given up.
func (f *failsSeen) givenUp(t *testing.T) int {
	t.Helper()
	select {
	case n := <-f.given:
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("no job given up")
		return 0
	}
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
	seen := seeFails(s)
	r := newRunner(t, seen, Options{Poll: 5 * time.Millisecond})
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
	assert.Equal(t, fast.MaxAttempts, seen.givenUp(t), "MaxAttempts failures")
	_, err = r.Enqueue("perm", "k", nil, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, seen.givenUp(t))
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
	taken, err := s.JobsClaim([]string{"w"}, now.UnixMilli(), now.Add(100*time.Millisecond).UnixMilli(), 1, false)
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
	jobs, err := s.JobsClaim([]string{"w"}, time.Now().UnixMilli(), time.Now().Add(time.Minute).UnixMilli(), 1, false)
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
	taken, err := s.JobsClaim([]string{"w"}, now, now, 1, false)
	require.NoError(t, err)
	require.Len(t, taken, 1)
	start(t, r)
	assert.Eventually(t, func() bool { return counts(t, s)[model.JobFailed] == 1 }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, int32(fast.MaxAttempts-1), runs.Load(), "the lease lost was a failure")
}

// A run stopped with the server keeps the failures counted before it.
func TestStoppedKeepsFailures(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond, Drain: 10 * time.Millisecond})
	started := make(chan int, 1)
	require.NoError(t, r.Handle("w", func(ctx context.Context, job Job) error {
		started <- job.Failures
		<-ctx.Done()
		return ctx.Err()
	}, fast))
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	now := time.Now().UnixMilli()
	_, err = s.JobsClaim([]string{"w"}, now, now, 1, false)
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	assert.Equal(t, 1, <-started, "the lease expired, told to the handler")
	cancel(nil)
	<-done
	jobs, err := s.JobsClaim([]string{"w"}, time.Now().UnixMilli(), time.Now().Add(time.Minute).UnixMilli(), 1, false)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, 1, jobs[0].Failures, "neither reset nor counted again")
}

// A job queued again after it was given up runs anew: its failures from
// none, its attempts going on.
func TestRequeuedAfterGivenUp(t *testing.T) {
	s := datastore.NewTestStore(t)
	seen := seeFails(s)
	r := newRunner(t, seen, Options{Poll: 5 * time.Millisecond})
	type run struct{ attempt, failures int }
	runs := make(chan run, 10)
	require.NoError(t, r.Handle("w", func(_ context.Context, job Job) error {
		runs <- run{job.Attempt, job.Failures}
		return Permanent(errors.New("no"))
	}, fast))
	start(t, r)
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	seen.givenUp(t)
	created, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	require.True(t, created)
	seen.givenUp(t)
	assert.Equal(t, run{1, 0}, <-runs)
	assert.Equal(t, run{2, 0}, <-runs)
}

// NotYet waits for what the job follows without a failure, until WaitFor.
func TestNotYet(t *testing.T) {
	s := datastore.NewTestStore(t)
	seen := seeFails(s)
	clock := time.Now()
	var mu sync.Mutex
	// a millisecond a reading, so that a retry comes due
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(time.Millisecond)
		return clock
	}
	advance := func(d time.Duration) {
		mu.Lock()
		clock = clock.Add(d)
		mu.Unlock()
	}
	r := newRunner(t, seen, Options{Poll: 5 * time.Millisecond, Now: now})
	var runs atomic.Int32
	failures := make(chan int, 100)
	require.NoError(t, r.Handle("w", func(_ context.Context, job Job) error {
		runs.Add(1)
		failures <- job.Failures
		advance(time.Second)
		return NotYet(errors.New("the step has not ended"))
	}, KindOptions{FirstRetry: time.Millisecond, MaxAttempts: 2, WaitFor: 10 * time.Second}))
	start(t, r)
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, seen.givenUp(t), "given up after WaitFor, the last run its one failure")
	assert.GreaterOrEqual(t, runs.Load(), int32(10), "more runs than MaxAttempts")
	for range runs.Load() {
		assert.Zero(t, <-failures, "waiting counts no failure")
	}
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

	// one taken already: none of the others left behind
	reg = prometheus.NewRegistry()
	taken := prometheus.NewCounter(prometheus.CounterOpts{Namespace: "woodpecker", Name: "job_claim_errors_total"})
	require.NoError(t, reg.Register(taken))
	_, err = New(datastore.NewTestStore(t), Options{Registerer: reg})
	require.Error(t, err)
	r, err := New(datastore.NewTestStore(t), Options{})
	require.NoError(t, err)
	r.metrics.runsTotal.WithLabelValues("k", "done").Inc()
	r.metrics.runSeconds.WithLabelValues("k").Observe(1)
	for _, c := range []prometheus.Collector{r.metrics.runsTotal, r.metrics.runSeconds} {
		assert.NoError(t, reg.Register(c), "not left registered by the New that failed")
	}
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
	seen := seeFails(s)
	r := newRunner(t, seen, Options{Poll: 5 * time.Millisecond})
	var runs atomic.Int32
	require.NoError(t, r.Handle("w", func(context.Context, Job) error {
		runs.Add(1)
		return nil
	}, fast))
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	for range fast.MaxAttempts {
		now := time.Now().UnixMilli()
		taken, err := s.JobsClaim([]string{"w"}, now, now, 1, false)
		require.NoError(t, err)
		require.Len(t, taken, 1)
	}
	start(t, r)
	assert.Equal(t, fast.MaxAttempts, seen.givenUp(t), "the leases expired, not one more")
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
	jobs, err := s.JobsClaim([]string{"gone"}, now.Add(time.Second).UnixMilli(), now.Add(time.Minute).UnixMilli(), 1, false)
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

// TestAtOnce: no more jobs of a kind with a limit run at once than it lets,
// the others are run meanwhile, and the next is taken as one ends; one queued
// with a negative delay goes first.
func TestAtOnce(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Workers: 3, Poll: time.Hour})
	var order []string
	var mu sync.Mutex
	started, end := make(chan string, 10), make(chan struct{})
	require.NoError(t, r.Handle("slow", func(_ context.Context, job Job) error {
		mu.Lock()
		order = append(order, job.Key)
		mu.Unlock()
		started <- job.Key
		<-end
		return nil
	}, KindOptions{AtOnce: 1}))
	other := make(chan struct{}, 10)
	require.NoError(t, r.Handle("quick", func(context.Context, Job) error {
		other <- struct{}{}
		return nil
	}, KindOptions{}))
	queue := func(kind, key string, delay time.Duration) {
		created, err := r.Enqueue(kind, key, nil, delay)
		require.NoError(t, err)
		require.True(t, created)
	}
	queue("slow", "a", 0)
	start(t, r)
	assert.Equal(t, "a", <-started)
	queue("slow", "b", 0)
	queue("slow", "c", -time.Hour)
	for i := range 5 {
		queue("quick", strconv.Itoa(i), 0)
		select {
		case <-other:
		case <-time.After(5 * time.Second):
			t.Fatal("the other kind waits")
		}
	}
	assert.Empty(t, started, "one at once")
	jobs, err := s.JobsOfKind("slow")
	require.NoError(t, err)
	require.Len(t, jobs, 3)
	assert.Equal(t, model.JobRunning, jobs[0].State)
	assert.Equal(t, 0, jobs[1].Attempts, "one that waits counts no run")
	close(end)
	assert.Equal(t, "c", <-started, "at once, no poll waited for")
	assert.Equal(t, "b", <-started)
	assert.Equal(t, []string{"a", "c", "b"}, order)
}

// A job of a kind with a lease of its own is not taken by another while it
// runs, however long; how it ended is told the store until it takes it.
func TestLeaseRenewed(t *testing.T) {
	s := &flakyJobs{Store: datastore.NewTestStore(t)}
	r := newRunner(t, s, Options{Poll: 10 * time.Millisecond, Workers: 4})
	var runs atomic.Int32
	require.NoError(t, r.Handle("w", func(ctx context.Context, _ Job) error {
		runs.Add(1)
		select {
		case <-time.After(1200 * time.Millisecond):
		case <-ctx.Done():
		}
		s.failDone.Store(2)
		return ctx.Err()
	}, KindOptions{AtOnce: 2, Lease: 300 * time.Millisecond}))
	start(t, r)
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return len(counts(t, s.Store)) == 0 }, 10*time.Second, 10*time.Millisecond)
	assert.EqualValues(t, 1, runs.Load())
	assert.Zero(t, s.failDone.Load())
}

// flakyJobs is a store that fails to take that a job is done failDone times,
// and each renewal while failRenew.
type flakyJobs struct {
	store.Store
	failDone  atomic.Int32
	failRenew atomic.Bool
	// hung is told of each renewal, which the store never answers, if any
	hung chan struct{}
}

var errGone = errors.New("connection refused")

func (f *flakyJobs) JobDone(job *model.Job) (bool, error) {
	if f.failDone.Add(-1) >= 0 {
		return false, errGone
	}
	f.failDone.Store(0)
	return f.Store.JobDone(job)
}

func (f *flakyJobs) JobRenew(ctx context.Context, job *model.Job, until int64) (bool, error) {
	if f.failRenew.Load() {
		return false, errGone
	}
	if f.hung != nil {
		f.hung <- struct{}{}
		<-ctx.Done()
		return false, ctx.Err()
	}
	return f.Store.JobRenew(ctx, job, until)
}

// A run whose lease another took, or ran out as the store took no renewal, is
// stopped.
func TestLeaseLostStopsTheRun(t *testing.T) {
	for _, name := range []string{"taken", "not renewed"} {
		t.Run(name, func(t *testing.T) {
			s := &flakyJobs{Store: datastore.NewTestStore(t)}
			s.failRenew.Store(true)
			r := newRunner(t, s, Options{Poll: time.Hour})
			started, cause := make(chan struct{}, 10), make(chan error, 10)
			require.NoError(t, r.Handle("w", func(ctx context.Context, _ Job) error {
				started <- struct{}{}
				<-ctx.Done()
				cause <- context.Cause(ctx)
				return ctx.Err()
			}, KindOptions{AtOnce: 1, Lease: 300 * time.Millisecond, Timeout: 20 * time.Second}))
			_, err := r.Enqueue("w", "k", nil, 0)
			require.NoError(t, err)
			start(t, r)
			<-started
			if name == "taken" {
				later := time.Now().Add(time.Second)
				taken, err := s.JobsClaim([]string{"w"}, later.UnixMilli(), later.Add(time.Hour).UnixMilli(), 1, true)
				require.NoError(t, err)
				require.Len(t, taken, 1)
				s.failRenew.Store(false)
			}
			select {
			case err := <-cause:
				assert.ErrorIs(t, err, errLeaseLost)
			case <-time.After(5 * time.Second):
				t.Fatal("goes on")
			}
		})
	}
	assert.Error(t, newRunner(t, datastore.NewTestStore(t), Options{}).Handle("w", nil, KindOptions{Lease: time.Second}))
}

// A job of a kind with a limit whose server is gone is run again though the
// queue never empties.
func TestOrphanBeforeTheQueue(t *testing.T) {
	s := datastore.NewTestStore(t)
	r := newRunner(t, s, Options{Poll: 5 * time.Millisecond})
	found := make(chan struct{}, 1)
	var n atomic.Int32
	require.NoError(t, r.Handle("w", func(_ context.Context, job Job) error {
		if job.Key == "orphan" {
			found <- struct{}{}
			return nil
		}
		// two more for each
		for range 2 {
			if _, err := r.Enqueue("w", strconv.Itoa(int(n.Add(1))), nil, -time.Hour); err != nil {
				return err
			}
		}
		return nil
	}, KindOptions{AtOnce: 1, Lease: 100 * time.Millisecond}))
	_, err := r.Enqueue("w", "orphan", nil, 0)
	require.NoError(t, err)
	now := time.Now().UnixMilli()
	taken, err := s.JobsClaim([]string{"w"}, now, now+100, 1, false)
	require.NoError(t, err)
	require.Len(t, taken, 1)
	_, err = r.Enqueue("w", "first", nil, 0)
	require.NoError(t, err)
	start(t, r)
	select {
	case <-found:
	case <-time.After(3 * time.Second):
		t.Fatal("the orphan waits for the queue to empty")
	}
}

// A renewal the store never answers does not keep a run going past its lease,
// nor its place once it ended.
func TestRenewalHangs(t *testing.T) {
	t.Run("the run is stopped", func(t *testing.T) {
		r := newRunner(t, deafStore{datastore.NewTestStore(t)}, Options{Poll: time.Hour})
		stopped := make(chan error, 1)
		require.NoError(t, r.Handle("w", func(ctx context.Context, _ Job) error {
			<-ctx.Done()
			stopped <- context.Cause(ctx)
			return ctx.Err()
		}, KindOptions{AtOnce: 1, Lease: 300 * time.Millisecond, Timeout: 20 * time.Second}))
		_, err := r.Enqueue("w", "k", nil, 0)
		require.NoError(t, err)
		start(t, r)
		select {
		case err := <-stopped:
			assert.ErrorIs(t, err, errLeaseLost)
		case <-time.After(1500 * time.Millisecond):
			t.Fatal("goes on past its lease")
		}
	})
	t.Run("its place is free", func(t *testing.T) {
		s := &flakyJobs{Store: datastore.NewTestStore(t), hung: make(chan struct{}, 100)}
		r := newRunner(t, s, Options{Poll: time.Hour})
		ended, second := make(chan time.Time, 1), make(chan time.Time, 1)
		require.NoError(t, r.Handle("w", func(_ context.Context, job Job) error {
			if job.Key == "second" {
				second <- time.Now()
				return nil
			}
			<-s.hung
			ended <- time.Now()
			return nil
		}, KindOptions{AtOnce: 1, Lease: 6 * time.Second}))
		for _, key := range []string{"first", "second"} {
			_, err := r.Enqueue("w", key, nil, 0)
			require.NoError(t, err)
		}
		start(t, r)
		assert.Less(t, (<-second).Sub(<-ended), time.Second)
	})
}

// deafStore answers a renewal two seconds late, whatever its context.
type deafStore struct{ store.JobStore }

func (deafStore) JobRenew(context.Context, *model.Job, int64) (bool, error) {
	time.Sleep(2 * time.Second)
	return false, errGone
}

// A handler deaf to its context holds its job for the timeout and a lease, not
// for ever; how a job ended is told however long that takes.
func TestLeaseEndsWithTheTimeout(t *testing.T) {
	s := &flakyJobs{Store: datastore.NewTestStore(t)}
	r := newRunner(t, s, Options{Poll: time.Hour})
	end := make(chan struct{})
	require.NoError(t, r.Handle("w", func(context.Context, Job) error {
		<-end
		return nil
	}, KindOptions{AtOnce: 1, Lease: 300 * time.Millisecond, Timeout: 500 * time.Millisecond}))
	_, err := r.Enqueue("w", "k", nil, 0)
	require.NoError(t, err)
	start(t, r)
	expired := func() bool {
		jobs, err := s.JobsOfKind("w")
		require.NoError(t, err)
		return len(jobs) == 1 && jobs[0].State == model.JobRunning && jobs[0].RunAt < time.Now().UnixMilli()
	}
	assert.Never(t, expired, 600*time.Millisecond, 10*time.Millisecond, "held while it may run")
	assert.Eventually(t, expired, 5*time.Second, 10*time.Millisecond)

	s.failDone.Store(3) // told after 0.5, 1 and 2 s more
	close(end)
	assert.Eventually(t, func() bool { return !expired() }, time.Second, 5*time.Millisecond, "held again to be told")
	assert.Never(t, expired, time.Second, 10*time.Millisecond)
	assert.Eventually(t, func() bool { return len(counts(t, s.Store)) == 0 }, 10*time.Second, 10*time.Millisecond)
}
