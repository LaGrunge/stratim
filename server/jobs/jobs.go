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

// Package jobs runs the work the server must not lose: each job a row of
// the store before it is run, so that it survives a restart, taken by one
// server at a time under a lease, retried with backoff and deleted once
// done. A job queued is run at once, in this process; polling the store
// is what catches the rest: jobs another server queued, retries come due,
// leases expired.
//
// The contract of a kind: its handler is idempotent by the job's key. A
// job done is deleted, so the same key queued again is run again; queued
// while its job is stored, pending or running, it is not queued twice, so
// a key names work written once (a step's end, say): work written again
// takes a key of its own. A job is queued before what it follows is
// written, not in its transaction, and its handler tells the write not
// there yet with NotYet, run again later without a failure counted. A
// server that stops in between leaves the job queued, which is safe, and
// never the write without its job, which would be lost.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// The defaults of Options.
	defaultWorkers = 5
	defaultPoll    = 5 * time.Second
	defaultDrain   = 20 * time.Second

	// The defaults of a kind's Options.
	defaultTimeout     = 2 * time.Minute
	defaultMaxAttempts = 10
	defaultFirstRetry  = 5 * time.Second
	defaultMaxRetry    = 10 * time.Minute
	defaultWaitFor     = time.Hour

	// A lease outlasts its run's timeout by leaseMargin: a server stopped
	// meanwhile leaves the job to the next after it.
	leaseMargin = time.Minute

	// Failed jobs are kept keepFailed to be seen, then purged.
	keepFailed = 7 * 24 * time.Hour
	purgeEvery = time.Hour
	purgeBatch = 1000

	// The longest error kept of a job, in bytes.
	maxErrorLen = 1000

	// A lease of a kind's own is renewed renewals times as long as it lasts.
	renewals = 3
	// How a job of such a kind ended is told the store again, after a wait of
	// settleWait growing to settleWaitMax, for settleFor.
	settleWait    = 500 * time.Millisecond
	settleWaitMax = 5 * time.Second
	settleFor     = 5 * time.Minute

	// How long a stopping server waits for the jobs it stopped after the
	// drain: one that ignores its context is left to its lease.
	stopGrace = 5 * time.Second

	// The wait before a job of a kind no longer handled is looked at again.
	unhandledDelay = time.Minute

	// The longest kind.
	maxKindLen = 50
)

// kindPattern is what a kind is made of: compared alike by every store's
// collation.
var kindPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Job is a job as its handler sees it.
type Job struct {
	Kind string
	// Key is its idempotency key.
	Key string
	// Payload is what it was queued with, JSON.
	Payload []byte
	// Attempt counts the runs the job was ever given, this one among
	// them, from 1; queued again after it failed, it goes on counting.
	Attempt int
	// Failures counts its runs that failed since it was queued.
	Failures int
}

// Decode decodes the payload into v.
func (j Job) Decode(v any) error {
	if err := json.Unmarshal(j.Payload, v); err != nil {
		return Permanent(fmt.Errorf("jobs: payload of %s %q: %w", j.Kind, j.Key, err))
	}
	return nil
}

// checkKind tells why a kind cannot be one.
func checkKind(name string) error {
	if len(name) > maxKindLen || !kindPattern.MatchString(name) {
		return fmt.Errorf("jobs: kind %q: want at most %d of a-z, 0-9, '.', '_' and '-'", name, maxKindLen)
	}
	return nil
}

// Handler runs a job of its kind: nil when done, an error to try it again
// later, a NotYet one to wait for what it follows, a Permanent one to give
// it up. Its context is done at the job's
// timeout or when the server stops after the drain.
type Handler func(ctx context.Context, job Job) error

// KindOptions tune the runs of a kind; zero values take the defaults.
type KindOptions struct {
	// Timeout is how long a run may take.
	Timeout time.Duration
	// MaxAttempts is how many runs of a job may fail, its handler erring
	// or its lease expiring, before it is given up. A run the stopping
	// server stopped and put back does not count; one it could not put
	// back, killed or past the drain, is left to its lease and counts.
	MaxAttempts int
	// WaitFor is how long after it was queued a job may answer NotYet
	// before it is given up.
	WaitFor time.Duration
	// FirstRetry is the wait before the second run, doubling up to
	// MaxRetry.
	FirstRetry time.Duration
	MaxRetry   time.Duration
	// AtOnce is how many jobs of the kind a server runs at once, as many as
	// it has workers if 0: the others stay queued, no run of theirs counted.
	// The lease of a job of a kind with a limit is of its own Timeout, and
	// one whose lease expired goes before those queued: it is found however
	// many are.
	AtOnce int
	// Lease, for a kind with a limit, is how long a job outlives the server
	// that ran it before another runs it again: renewed while it runs, and
	// how it ended is told again when the store does not take it. A run that
	// loses its lease is stopped; one that goes on past its Timeout and a Lease
	// loses it. 0 for one lease of the whole Timeout.
	Lease time.Duration
}

// Options tune a Runner; zero values take the defaults.
type Options struct {
	// Workers is how many jobs run at once.
	Workers int
	// Poll is how often the store is looked at without a job queued here.
	Poll time.Duration
	// Drain is how long a stopping server waits for the jobs it runs
	// before it stops them.
	Drain time.Duration
	// Now is the clock.
	Now func() time.Time
	// Registerer takes the metrics of the Runner; none if nil.
	Registerer prometheus.Registerer
}

// Enqueuer queues jobs: what a producer is given, rather than the Runner.
type Enqueuer interface {
	// Enqueue stores a job of the kind with the key and payload, run
	// after the delay; false if a job of the kind and key is stored
	// already. With a negative delay it goes before those queued less than
	// that ago.
	Enqueue(kind, key string, payload any, delay time.Duration) (bool, error)
}

// errLeaseLost stops a run whose job another may run by now.
var errLeaseLost = errors.New("jobs: the lease of the job was lost")

// errDrained stops the jobs still running when the drain is over.
var errDrained = errors.New("jobs: the server stops")

// notYet is the wait a NotYet asks for.
type notYet struct{ err error }

func (n notYet) Error() string { return n.err.Error() }
func (n notYet) Unwrap() error { return n.err }

// NotYet tells that what the job follows is not written yet: it is run
// again after the kind's FirstRetry, no failure counted, until WaitFor
// after it was queued.
func NotYet(err error) error {
	if err == nil {
		return nil
	}
	return notYet{err}
}

// IsNotYet tells an error made by NotYet.
func IsNotYet(err error) bool {
	var n notYet
	return errors.As(err, &n)
}

type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

// IsPermanent tells that err was marked by Permanent.
func IsPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p)
}

// Permanent marks err as one trying again does not mend: the job is given
// up at once.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanent{err}
}

type kind struct {
	handler Handler
	opts    KindOptions
}

// Runner runs the jobs of the kinds it handles.
type Runner struct {
	store   store.JobStore
	workers int
	poll    time.Duration
	drain   time.Duration
	now     func() time.Time

	mu    sync.Mutex
	kinds map[string]kind
	// names are the kinds without a limit of their own, limited the others
	names   []string
	limited []string
	// taken counts the jobs of the limited kinds that are run now
	taken   map[string]int
	running bool
	// lease is how long a claim holds: the longest timeout of the kinds
	// without a limit, and a margin
	lease time.Duration

	kick    chan struct{}
	free    chan struct{}
	wg      sync.WaitGroup
	metrics *metrics
}

var _ Enqueuer = (*Runner)(nil)

// New makes a Runner of the jobs of s; it fails only if its metrics
// cannot be registered.
func New(s store.JobStore, opts Options) (*Runner, error) {
	m, err := newMetrics(opts.Registerer)
	if err != nil {
		return nil, err
	}
	r := &Runner{
		store:   s,
		workers: opts.Workers,
		poll:    opts.Poll,
		drain:   opts.Drain,
		now:     opts.Now,
		kinds:   make(map[string]kind),
		taken:   make(map[string]int),
		kick:    make(chan struct{}, 1),
		metrics: m,
	}
	if r.workers <= 0 {
		r.workers = defaultWorkers
	}
	if r.poll <= 0 {
		r.poll = defaultPoll
	}
	if r.drain <= 0 {
		r.drain = defaultDrain
	}
	if r.now == nil {
		r.now = time.Now
	}
	r.free = make(chan struct{}, r.workers)
	for range r.workers {
		r.free <- struct{}{}
	}
	return r, nil
}

// Workers is how many jobs it runs at once, of all kinds together.
func (r *Runner) Workers() int { return r.workers }

// ErrRunning is a kind handled after Run started: it would never run.
var ErrRunning = errors.New("jobs: a kind handled after Run")

// Handle has the Runner run the jobs of a kind with h. All kinds are
// handled before Run; jobs of a kind no server handles wait.
func (r *Runner) Handle(name string, h Handler, opts KindOptions) error {
	if err := checkKind(name); err != nil {
		return err
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = defaultMaxAttempts
	}
	if opts.FirstRetry <= 0 {
		opts.FirstRetry = defaultFirstRetry
	}
	if opts.MaxRetry <= 0 {
		opts.MaxRetry = defaultMaxRetry
	}
	if opts.WaitFor <= 0 {
		opts.WaitFor = defaultWaitFor
	}
	if opts.Lease > 0 && opts.AtOnce <= 0 {
		return fmt.Errorf("jobs: kind %q: a lease of its own is for a kind with a limit", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return ErrRunning
	}
	if _, ok := r.kinds[name]; !ok {
		if opts.AtOnce > 0 {
			r.limited = append(r.limited, name)
		} else {
			r.names = append(r.names, name)
		}
	}
	r.kinds[name] = kind{handler: h, opts: opts}
	if opts.AtOnce <= 0 {
		r.lease = max(r.lease, opts.Timeout+leaseMargin)
	}
	return nil
}

// Enqueue stores a job of the kind with the key and payload, run at once
// or, with a delay, after it; false if a job of the kind and key is stored
// already: the same work queued twice is run once.
func (r *Runner) Enqueue(name, key string, payload any, delay time.Duration) (bool, error) {
	if err := checkKind(name); err != nil {
		return false, err
	}
	if key == "" {
		return false, errors.New("jobs: a job needs a key")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return false, fmt.Errorf("jobs: payload of %s: %w", name, err)
	}
	now := r.now().UnixMilli()
	created, err := r.store.JobEnqueue(&model.Job{
		Kind: name, Key: key, Payload: data, State: model.JobPending,
		RunAt: now + delay.Milliseconds(), Created: now, Updated: now,
	})
	if err != nil {
		return false, err
	}
	if created && delay <= 0 {
		r.Kick()
	}
	return created, nil
}

// Kick has Run look for due jobs now.
func (r *Runner) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Run runs the jobs due until ctx is done; then it waits for the ones it
// runs, stopping them after the drain. A job stopped is left to its lease:
// the next server runs it again.
func (r *Runner) Run(ctx context.Context) {
	r.mu.Lock()
	r.running = true
	r.mu.Unlock()

	poll := time.NewTicker(r.poll)
	defer poll.Stop()
	purge := time.NewTicker(purgeEvery)
	defer purge.Stop()
	// not stopped with the server at once: the jobs taken are finished
	// within the drain rather than left to their leases
	work, stopWork := context.WithCancelCause(context.WithoutCancel(ctx))
	defer stopWork(nil)

	r.purge()
	for {
		r.dispatch(ctx, work)
		select {
		case <-ctx.Done():
			drained := make(chan struct{})
			go func() {
				r.wg.Wait()
				close(drained)
			}()
			select {
			case <-drained:
			case <-time.After(r.drain):
				log.Warn().Msg("jobs: stopping the jobs still running")
				stopWork(errDrained)
				select {
				case <-drained:
				case <-time.After(stopGrace):
					// not waited for longer: the store may close under it,
					// and the job is run again after its lease
					log.Error().Msg("jobs: jobs ignore their stop, left to their leases")
				}
			}
			return
		case <-r.kick:
		case <-poll.C:
		case <-purge.C:
			r.purge()
		}
	}
}

// dispatch takes as many jobs due as there are free workers and runs them:
// first those of the kinds with a limit, which leave workers to the others.
func (r *Runner) dispatch(ctx, work context.Context) {
	for _, name := range r.limited {
		r.mu.Lock()
		opts, left := r.kinds[name].opts, r.kinds[name].opts.AtOnce-r.taken[name]
		r.mu.Unlock()
		if ctx.Err() == nil {
			r.claim(work, []string{name}, opts.lease(), left, true)
		}
	}
	for ctx.Err() == nil && len(r.names) > 0 {
		if !r.claim(work, r.names, r.lease, r.workers, false) {
			return
		}
	}
}

// lease is how long a claim of a job of a kind with a limit holds.
func (o KindOptions) lease() time.Duration {
	if o.Lease > 0 {
		return o.Lease
	}
	return o.Timeout + leaseMargin
}

// claim takes at most limit jobs due of the kinds, as far as workers are
// free, and runs them: false when no more are to be taken. With expiredFirst
// those whose lease expired go before those queued.
func (r *Runner) claim(work context.Context, names []string, lease time.Duration, limit int, expiredFirst bool) bool {
	n := 0
take:
	for n < limit {
		select {
		case <-r.free:
			n++
		default:
			break take
		}
	}
	if n == 0 {
		return false
	}
	now := r.now()
	jobs, err := r.store.JobsClaim(names, now.UnixMilli(), now.Add(lease).UnixMilli(), n, expiredFirst)
	if err != nil {
		r.metrics.claimErrors.Inc()
		log.Error().Err(err).Msg("jobs: cannot claim the jobs due")
	}
	for i := len(jobs); i < n; i++ {
		r.free <- struct{}{}
	}
	r.mu.Lock()
	for _, job := range jobs {
		r.taken[job.Kind]++
	}
	r.mu.Unlock()
	for _, job := range jobs {
		r.wg.Add(1)
		go func() {
			defer func() {
				r.mu.Lock()
				r.taken[job.Kind]--
				r.mu.Unlock()
				r.free <- struct{}{}
				// a worker free: more may be due
				r.Kick()
				r.wg.Done()
			}()
			r.run(work, job)
		}()
	}
	return err == nil && len(jobs) == n
}

// run runs a job and settles it: deleted when done, given up, or put back
// to wait. A settle that finds the lease lost changes nothing: another
// server took the job meanwhile, and its run counts.
func (r *Runner) run(work context.Context, job *model.Job) {
	r.mu.Lock()
	k, ok := r.kinds[job.Kind]
	r.mu.Unlock()
	start := r.now()
	var err error
	ran := false
	settling := func() {}
	switch {
	case !ok:
		// claimed by kind, so a store comparing kinds otherwise: looked at
		// again later, not lost
		err = fmt.Errorf("no handler of kind %q", job.Kind)
	case job.Failures >= k.opts.MaxAttempts:
		// failed often enough before: as the claim counts a lease that
		// expired, the last run ended its server or ran past its lease
		err = Permanent(fmt.Errorf("%d runs failed, the last left to its lease", job.Failures))
	default:
		ran = true
		ctx, cancel := context.WithTimeout(work, k.opts.Timeout)
		if k.opts.Lease > 0 {
			var lost context.CancelCauseFunc
			ctx, lost = context.WithCancelCause(ctx)
			var release func()
			settling, release = r.hold(ctx, job, k.opts, lost)
			defer release()
		}
		err = call(ctx, k.handler, Job{
			Kind: job.Kind, Key: job.Key, Payload: job.Payload, Attempt: job.Attempts, Failures: job.Failures,
		})
		settling()
		cancel()
	}
	now := r.now()

	outcome := "done"
	failures := job.Failures
	var settle func() (bool, error)
	var perm permanent
	var wait notYet
	retryAt := func(at time.Time) func() (bool, error) {
		return func() (bool, error) {
			return r.store.JobRetry(job, at.UnixMilli(), now.UnixMilli(), failures, reason(err))
		}
	}
	switch {
	case err == nil:
		settle = func() (bool, error) { return r.store.JobDone(job) }
	case !ok:
		outcome = "unhandled"
		settle = retryAt(now.Add(unhandledDelay))
	case work.Err() != nil:
		// the server stops: the next runs it again at once
		outcome = "stopped"
		settle = retryAt(now)
	case errors.As(err, &wait) && now.Sub(time.UnixMilli(job.Created)) < k.opts.WaitFor:
		outcome = "waiting"
		settle = retryAt(now.Add(k.opts.FirstRetry))
	default:
		if ran {
			failures++
		}
		if errors.As(err, &wait) {
			err = Permanent(fmt.Errorf("still waiting %s after it was queued: %w", k.opts.WaitFor, err))
		}
		if errors.As(err, &perm) || failures >= k.opts.MaxAttempts {
			outcome = "failed"
			settle = func() (bool, error) { return r.store.JobFail(job, now.UnixMilli(), failures, reason(err)) }
			break
		}
		outcome = "retry"
		settle = retryAt(now.Add(retryDelay(k.opts, failures)))
	}
	held, settleErr := settle()
	if k.opts.Lease > 0 {
		held, settleErr = settleAgain(work, settle, held, settleErr)
	}
	r.metrics.runsTotal.WithLabelValues(job.Kind, outcome).Inc()
	r.metrics.runSeconds.WithLabelValues(job.Kind).Observe(now.Sub(start).Seconds())

	logger := log.With().Str("kind", job.Kind).Str("key", job.Key).Int("attempt", job.Attempts).
		Int("failures", failures).Logger()
	switch {
	case settleErr != nil:
		// left to its lease: run again after it
		logger.Error().Err(settleErr).AnErr("run", err).Msg("jobs: cannot settle the job")
	case !held:
		logger.Warn().AnErr("run", err).Msg("jobs: the lease of the job was lost, another run took it")
	case outcome == "failed":
		logger.Error().Err(err).Msg("jobs: job given up")
	case outcome == "retry":
		logger.Warn().Err(err).Msg("jobs: job failed, tried again later")
	case outcome == "waiting":
		logger.Debug().Err(err).Msg("jobs: job waits for what it follows")
	}
}

// hold renews the lease of the job until release is called, and calls lost once
// another took the job, or may have: the lease ran out, whether or not the
// store answers. It renews it for the timeout of the kind and a lease more, so
// that a handler deaf to its context does not hold the job for ever, and, once
// settling is called, as long as how the job ended is not told the store.
func (r *Runner) hold(ctx context.Context, job *model.Job, opts KindOptions, lost context.CancelCauseFunc) (settling, release func()) {
	lease := opts.Lease
	attempt := *job
	end := r.now().Add(opts.Timeout + lease)
	var ended atomic.Bool
	expiry := time.AfterFunc(time.UnixMilli(attempt.RunAt).Sub(r.now()), func() { lost(errLeaseLost) })
	// a run told to stop holds its job until it did
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(lease / renewals)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			next := r.now().Add(lease)
			if !ended.Load() && r.now().After(end) {
				continue
			}
			held, err := r.renew(ctx, &attempt, next, lease/renewals)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				log.Warn().Err(err).Str("kind", attempt.Kind).Str("key", attempt.Key).Msg("jobs: cannot renew the lease of a job")
			case !held:
				lost(errLeaseLost)
				return
			default:
				expiry.Reset(next.Sub(r.now()))
			}
		}
	}()
	return func() { ended.Store(true) }, func() {
		cancel(nil)
		<-stopped
		expiry.Stop()
		lost(nil)
	}
}

// renew leases the job until then, given up after wait: the next is due.
func (r *Runner) renew(ctx context.Context, job *model.Job, until time.Time, wait time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return r.store.JobRenew(ctx, job, until.UnixMilli())
}

// settleAgain settles a job again as long as the store fails to, until work
// ends: its place and its key are not held until the lease runs out.
func settleAgain(work context.Context, settle func() (bool, error), held bool, err error) (bool, error) {
	wait := settleWait
	for until := time.Now().Add(settleFor); err != nil && time.Now().Before(until); wait = min(wait+wait, settleWaitMax) {
		select {
		case <-work.Done():
			return held, err
		case <-time.After(wait):
		}
		held, err = settle()
	}
	return held, err
}

// call runs h, a panic made an error.
func call(ctx context.Context, h Handler, job Job) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	return h(ctx, job)
}

// retryDelay is the wait after the failures-th failed run: FirstRetry,
// doubling up to MaxRetry.
func retryDelay(opts KindOptions, failures int) time.Duration {
	d := opts.FirstRetry
	for i := 1; i < failures && d < opts.MaxRetry; i++ {
		d *= 2
	}
	return min(d, opts.MaxRetry)
}

// reason is the error kept of a run: at most maxErrorLen bytes, cut
// between runes, valid UTF-8 as the stores want it.
func reason(err error) string {
	msg := strings.ToValidUTF8(err.Error(), "?")
	if len(msg) <= maxErrorLen {
		return msg
	}
	cut := maxErrorLen
	for cut > 0 && !utf8.RuneStart(msg[cut]) {
		cut--
	}
	return msg[:cut]
}

// purge deletes the jobs failed long ago.
func (r *Runner) purge() {
	before := r.now().Add(-keepFailed).UnixMilli()
	for {
		n, err := r.store.JobsPurge(before, purgeBatch)
		if err != nil {
			log.Error().Err(err).Msg("jobs: cannot purge the failed jobs")
			return
		}
		if n < purgeBatch {
			return
		}
	}
}
