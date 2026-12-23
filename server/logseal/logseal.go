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

// Package logseal seals the logs of steps that ended: a background job writes
// each as one object of the store of blobs, in the format of logchunk, and then
// erases it in the log store. See chunked for how such a log is read.
//
// A log is worth more than the room it takes. It is erased only once the object
// was read back and found to be the same, and the log is read from it, and only
// if no line came since. Whatever else happens, the log stays where it was and
// is read from there, as one of a server that does not seal is.
package logseal

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/logchunk"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Kind is the kind of the jobs that seal a log.
const Kind = "log.seal"

const (
	// The wait after a step's end before its log is sealed: the last lines
	// often come right after it.
	sealDelay = 10 * time.Second
	// Lines that come later are sealed together: those of lateEvery by one job,
	// which runs once all of them are kept.
	lateEvery  = 30 * time.Second
	lateMargin = 5 * time.Second

	sealTimeout = 15 * time.Minute
	// How long a sealing outlives its server before another runs it again.
	sealLease = time.Minute
	// The runs that may fail, over about half a day: the store of blobs may be
	// away.
	sealAttempts   = 20
	sealFirstRetry = 15 * time.Second
	sealMaxRetry   = time.Hour
	// The objects that may read back wrong before the log is left as it is.
	maxMismatches = 3
)

// The outcomes the metric counts.
const (
	outcomeSealed     = "sealed"
	outcomeDropped    = "dropped"    // the log was deleted meanwhile
	outcomeRetry      = "retry"      // failed, tried again
	outcomeUnreadable = "unreadable" // stays: it cannot be read, or not be an object
	outcomeMismatch   = "mismatch"   // stays: its objects read back wrong
	outcomeUnerased   = "unerased"   // sealed, and stays as well: the log store cannot erase it safely
	outcomeLater      = "later"      // sealed, and stays: there are lines after those sealed
)

// Store is what the sealing needs of the store.
type Store interface {
	StepLoad(pipelineID, stepID int64) (*model.Step, error)
	GetPipeline(id int64) (*model.Pipeline, error)
	LogObjectCreate(ctx context.Context, object *model.LogObject) error
	LogObjectSeal(ctx context.Context, object *model.LogObject) (bool, error)
	LogObjectFind(ctx context.Context, stepID int64, attempt int, catalog bool) (*model.LogObject, error)
	LogObjectsAbandon(ctx context.Context, before int64) error
	LogObjectsDead(ctx context.Context, after int64, limit int) ([]*model.LogObject, error)
	LogObjectForget(ctx context.Context, id int64) error
}

// Logs are the logs, as chunked.Store has them.
type Logs interface {
	LogStream(ctx context.Context, step *model.Step, fn func(*model.LogEntry) error) error
	LogLastLine(ctx context.Context, step *model.Step) (int, error)
	LogErase(ctx context.Context, step *model.Step, last int) (bool, error)
}

// Options are those of a Sealer.
type Options struct {
	// Enabled has logs sealed. Without it those sealed before are still
	// deleted when they are to be.
	Enabled bool
	// Workers is how many logs are sealed at once, half of the processors if 0.
	Workers int
	// Delay is the wait after a step's end, and LateEvery, whole seconds, how long
	// the lines that come later are gathered. By default 10 and 30 seconds.
	Delay, LateEvery time.Duration
	// Now is the clock.
	Now func() time.Time
}

// Sealer seals logs.
type Sealer struct {
	store   Store
	logs    Logs
	blobs   blob.Store
	opts    Options
	seals   *prometheus.CounterVec
	bytes   *prometheus.CounterVec
	deletes prometheus.Counter
}

// New makes a Sealer.
func New(store Store, logs Logs, blobs blob.Store, opts Options) *Sealer {
	if opts.Workers <= 0 {
		opts.Workers = max(runtime.GOMAXPROCS(0)/2, 1) //nolint:mnd // half of them
	}
	opts.Delay = cmp.Or(opts.Delay, sealDelay)
	opts.LateEvery = cmp.Or(opts.LateEvery, lateEvery)
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Sealer{
		store: store, logs: logs, blobs: blobs, opts: opts,
		seals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "stratim", Name: "log_seals_total",
			Help: "Runs that sealed the log of a step, by outcome: sealed, dropped, retry; and those that left it in the log store: unreadable, mismatch, unerased, later.",
		}, []string{"outcome"}),
		bytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "stratim", Name: "log_sealed_bytes_total",
			Help: "Bytes of the logs sealed: their text, and the objects they are in.",
		}, []string{"of"}),
		deletes: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "stratim", Name: "log_objects_deleted_total",
			Help: "Objects of logs deleted, or replaced by one with later lines.",
		}),
	}
}

// Register has the runner seal logs and delete the objects that are dead;
// before Run. The registerer takes the metrics, none if nil.
func (s *Sealer) Register(r *jobs.Runner, registerer prometheus.Registerer) error {
	if registerer != nil {
		for _, c := range []prometheus.Collector{s.seals, s.bytes, s.deletes} {
			if err := registerer.Register(c); err != nil {
				return err
			}
		}
	}
	if err := r.Handle(Kind, s.handle, jobs.KindOptions{
		Timeout: sealTimeout, MaxAttempts: sealAttempts, FirstRetry: sealFirstRetry, MaxRetry: sealMaxRetry, AtOnce: s.opts.Workers, Lease: sealLease,
	}); err != nil {
		return err
	}
	return r.Handle(SweepKind, func(ctx context.Context, _ jobs.Job) error { return s.Sweep(ctx) },
		jobs.KindOptions{Timeout: sweepTimeout, AtOnce: 1, Lease: sealLease})
}

// payload is a job's: the log it seals.
type payload struct {
	Pipeline int64 `json:"pipeline"`
	Step     int64 `json:"step"`
	Attempt  int   `json:"attempt"`
}

// Ended queues the sealing of the log of a step that ends: before its end is
// written, as the contract of the jobs asks. The attempts before, whose agents
// were lost, had no end of their own.
func (s *Sealer) Ended(q jobs.Enqueuer, step *model.Step) error {
	if !s.opts.Enabled {
		return nil
	}
	var errs error
	for attempt := range max(step.Attempt, 1) {
		p := payload{Pipeline: step.PipelineID, Step: step.ID, Attempt: attempt + 1}
		_, err := q.Enqueue(Kind, p.key(), p, s.opts.Delay)
		errs = errors.Join(errs, err)
	}
	return errs
}

// Logged queues the sealing of the lines that a step that ended is about to
// log. A job that runs may have read the log before them, so they have one of
// another key.
func (s *Sealer) Logged(q jobs.Enqueuer, step *model.Step) error {
	if !s.opts.Enabled {
		return nil
	}
	p := payload{Pipeline: step.PipelineID, Step: step.ID, Attempt: max(step.Attempt, 1)}
	key := fmt.Sprintf("%s:late:%d", p.key(), s.opts.Now().Unix()/int64(s.opts.LateEvery/time.Second))
	_, err := q.Enqueue(Kind, key, p, s.opts.LateEvery+lateMargin)
	return err
}

func (p payload) key() string { return fmt.Sprintf("step:%d:%d", p.Step, p.Attempt) }

func (s *Sealer) handle(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	if !s.opts.Enabled {
		return nil // no more: the log stays where it is
	}
	step, err := s.store.StepLoad(p.Pipeline, p.Step)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil // deleted with its pipeline
	}
	if err != nil {
		return err
	}
	failed := step.State.IsFailure()
	switch {
	case p.Attempt < step.Attempt:
		failed = true // its agent was lost
	case !step.State.IsDone():
		return jobs.NotYet(fmt.Errorf("step %d is %s", step.ID, step.State))
	}
	step.Attempt = p.Attempt

	outcome, err := s.seal(ctx, step, failed)
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return err
	case unreadable(err):
		outcome, err = outcomeUnreadable, s.stays(step, err)
	case errors.Is(err, ErrMismatch) && job.Failures+1 >= maxMismatches:
		outcome, err = outcomeMismatch, s.stays(step, err)
	default:
		outcome = outcomeRetry
	}
	if outcome != "" {
		s.seals.WithLabelValues(outcome).Inc()
	}
	if outcome == outcomeLater {
		return jobs.NotYet(fmt.Errorf("step %d logged more lines", step.ID))
	}
	return err
}

// stays tells of a log that is not sealed, which is no failure of the job.
func (s *Sealer) stays(step *model.Step, err error) error {
	log.Warn().Err(err).Int64("step", step.ID).Int("attempt", step.Attempt).Msg("logseal: the log is not sealed, it stays in the log store")
	return nil
}

// unreadable tells of an error that no retry mends: a record of the log is
// broken or too long, or the format cannot have the log.
func unreadable(err error) bool {
	var (
		syntax  *json.SyntaxError
		typed   *json.UnmarshalTypeError
		encoded base64.CorruptInputError
	)
	return errors.Is(err, logchunk.ErrTooLarge) || errors.Is(err, logchunk.ErrOrder) || errors.Is(err, bufio.ErrTooLong) ||
		errors.As(err, &syntax) || errors.As(err, &typed) || errors.As(err, &encoded)
}

// seal seals the log if it has lines no object has, and erases it. It gives the
// outcome, "" if there was nothing to seal.
func (s *Sealer) seal(ctx context.Context, step *model.Step, failed bool) (string, error) {
	last, err := s.logs.LogLastLine(ctx, step)
	if err != nil || last < 0 {
		return "", err
	}
	object, err := s.store.LogObjectFind(ctx, step.ID, step.Attempt, false)
	if err != nil {
		return "", err
	}
	outcome := ""
	if object == nil || object.LastLine < last {
		if err := s.write(ctx, step, failed); err != nil {
			return "", err
		}
		// not the one written, but the one the log is read from: another run may
		// have sealed it with later lines meanwhile, or somebody deleted it
		if object, err = s.store.LogObjectFind(ctx, step.ID, step.Attempt, false); err != nil {
			return "", err
		}
		if object == nil {
			return outcomeDropped, nil
		}
		outcome = outcomeSealed
	}
	erased, err := s.logs.LogErase(ctx, step, object.LastLine)
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return outcomeUnerased, nil
	case err != nil:
		return "", err
	case erased:
		return outcome, nil
	}
	if last, err = s.logs.LogLastLine(ctx, step); err != nil {
		return "", err
	}
	if last > object.LastLine {
		return outcomeLater, nil
	}
	return outcomeUnerased, nil
}

// write writes the object of the log and has the log read from it, unless the
// log is gone or an object has as much. One whose write failed is left to the
// sweep.
func (s *Sealer) write(ctx context.Context, step *model.Step, failed bool) error {
	pipeline, err := s.store.GetPipeline(step.PipelineID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	storeID, err := blob.ID(ctx, s.blobs)
	if err != nil {
		return err
	}
	object := &model.LogObject{
		StepID: step.ID, Attempt: step.Attempt, RepoID: pipeline.RepoID, PipelineID: step.PipelineID,
		Key: "logs/" + strings.ToLower(rand.Text()), StoreID: storeID, Created: s.opts.Now().Unix(),
	}
	err = s.store.LogObjectCreate(ctx, object)
	if errors.Is(err, types.ErrRecordNotExist) || errors.Is(err, types.ErrLogDeleted) {
		return nil
	}
	if err != nil {
		return err
	}
	sum, err := Seal(ctx, s.blobs, object.Key, func(ctx context.Context, fn func(*model.LogEntry) error) error {
		return s.logs.LogStream(ctx, step, fn)
	})
	if err != nil {
		return err
	}
	if sum.Lines == 0 {
		return nil // deleted meanwhile
	}
	object.Week, object.Failed = model.LogWeek(s.opts.Now()), failed
	object.Size, object.RawSize, object.Catalog = sum.Size, sum.Text, sum.Catalog
	object.LineCount, object.LastLine, object.LastTime = sum.Lines, sum.LastLine, sum.LastTime
	sealed, err := s.store.LogObjectSeal(ctx, object)
	if err != nil || !sealed {
		return err
	}
	s.bytes.WithLabelValues("text").Add(float64(sum.Text))
	s.bytes.WithLabelValues("objects").Add(float64(sum.Size))
	return nil
}
