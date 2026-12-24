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
// was read back and found to be the same, the log is read from it, it is in the
// store of blobs there is now, and has each line that is erased. Whatever else
// happens, the log stays where it was and is read from there, as one of a server
// that does not seal is.
//
// A log with lines missing is sealed only once the agent cannot send them any
// more. Logs that were left are found by a scan, see Scan.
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
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/logchunk"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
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
	// After service_log.LateFor nothing is stored any more but what was under way.
	settleMargin = time.Minute
	// How long it may take to tell the store that an object was not written.
	dropTimeout = 10 * time.Second
	// The workers of the runner that are left to jobs of other kinds.
	otherWorkers = 2
)

// The outcomes the metric counts.
const (
	outcomeSealed     = "sealed"
	outcomeDropped    = "dropped"    // the log was deleted meanwhile
	outcomeRetry      = "retry"      // failed, tried again
	outcomeTimeout    = "timeout"    // took too long, tried again
	outcomeGivenUp    = "given_up"   // failed for the last time: stays until the scan finds it
	outcomeUnreadable = "unreadable" // stays: it cannot be read, or not be an object
	outcomeMismatch   = "mismatch"   // stays: its objects read back wrong
	outcomeUnerased   = "unerased"   // sealed, and stays as well: it cannot be erased safely
	outcomeLater      = "later"      // sealed, and stays until the lines after those sealed are too
	outcomeGap        = "gap"        // stays while its missing lines may still come
	outcomeLeft       = "left"       // stays: it could not be sealed for scanFor
	outcomePartial    = "partial"    // stays: its first lines are missing, it may be the end of a log that is elsewhere
)

// Store is what the sealing needs of the store.
type Store interface {
	StepLoad(pipelineID, stepID int64) (*model.Step, error)
	GetPipeline(id int64) (*model.Pipeline, error)
	LogObjectCreate(ctx context.Context, object *model.LogObject) error
	LogObjectSeal(ctx context.Context, object *model.LogObject, from int64) (bool, error)
	LogObjectLeave(ctx context.Context, object *model.LogObject) error
	LogObjectFind(ctx context.Context, stepID int64, attempt int, catalog bool) (*model.LogObject, error)
	LogObjectDrop(ctx context.Context, id int64) error
	LogObjectsPending(ctx context.Context, before, after int64, limit int) ([]*model.LogObject, error)
	LogObjectsOld(ctx context.Context, before, after int64, limit int) ([]*model.LogObject, error)
	LogObjectsDead(ctx context.Context, after int64, limit int) ([]*model.LogObject, error)
	LogObjectForget(ctx context.Context, id int64) error
	LogSteps(ctx context.Context, after int64, limit int) ([]*model.LogStep, error)
}

// Logs are the logs, as chunked.Store has them.
type Logs interface {
	LogStream(ctx context.Context, step *model.Step, fn func(*model.LogEntry) error) error
	LogLastLine(ctx context.Context, step *model.Step) (int, error)
	// What follows is about the store that the logs are erased in.
	CanErase() bool
	LogKept(ctx context.Context, step *model.Step) (service_log.Kept, error)
	LogKeptLast(ctx context.Context, step *model.Step) (int, error)
	LogErase(ctx context.Context, step *model.Step, kept service_log.Kept) (bool, error)
}

// Options are those of a Sealer.
type Options struct {
	// Enabled has logs sealed. Without it those sealed before are still
	// deleted when they are to be.
	Enabled bool
	// NoSweep keeps the objects that are dead, or were given up.
	NoSweep bool
	// Keep is how long the logs are kept that were sealed, or found not to be fit
	// for it, from the end of their step on, for ever if 0.
	Keep time.Duration
	// Delete deletes the log of the attempt of a step, and what is kept of it
	// elsewhere. The step has its IDs, LogExpired and LogKeptDays only.
	Delete func(ctx context.Context, step *model.Step) error
	// Workers is how many logs are sealed at once, half of the processors if 0. It
	// is at most as many as leave some workers of the runner to other jobs.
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
	expired prometheus.Counter
	unknown prometheus.Gauge
	queue   jobs.Enqueuer

	mu sync.Mutex
	// mismatches counts the objects of a log that read back wrong, by job.
	mismatches map[string]int
	// left are the logs known to be left in the log store, by job.
	left map[string]leftLog

	// What follows is for the jobs of ScanKind and SweepKind, of each of which one
	// runs at a time: after is the scan's, the rest the sweep's.

	// batch is how many old logs are asked for at once.
	batch int
	// after is the ID of the last step up to which the scan passed all.
	after int64
	// unknowns are the objects the sweep told of, by ID, and when it looked last.
	unknowns map[int64]time.Time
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
		store: store, logs: logs, blobs: blobs, opts: opts, batch: sweepBatch,
		mismatches: make(map[string]int), left: make(map[string]leftLog), unknowns: make(map[int64]time.Time),
		seals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "stratim", Name: "log_seals_total",
			Help: "What came of the runs that seal the log of a step, by outcome: sealed, dropped, retry, timeout; and those that left it in the log store: given_up, unreadable, mismatch, unerased, later, gap, partial, left.",
		}, []string{"outcome"}),
		bytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "stratim", Name: "log_sealed_bytes_total",
			Help: "Bytes of the logs sealed: their text, and the objects they are in.",
		}, []string{"of"}),
		deletes: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "stratim", Name: "log_objects_deleted_total",
			Help: "Objects of logs deleted, or replaced by one with later lines.",
		}),
		expired: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "stratim", Name: "logs_expired_total",
			Help: "Logs of steps deleted as they were kept for long enough.",
		}),
		unknown: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "stratim", Name: "log_objects_unknown",
			Help: "Objects that are not used and may have lines that the log lacks. They stay until somebody looks at them.",
		}),
	}
}

// Register has the runner seal logs and delete the objects that are dead;
// before Run. The registerer takes the metrics, none if nil.
func (s *Sealer) Register(r *jobs.Runner, registerer prometheus.Registerer) error {
	if registerer != nil {
		for _, c := range []prometheus.Collector{s.seals, s.bytes, s.deletes, s.expired, s.unknown} {
			if err := registerer.Register(c); err != nil {
				return err
			}
		}
	}
	s.queue = r
	if err := r.Handle(Kind, s.handle, jobs.KindOptions{
		Timeout: sealTimeout, MaxAttempts: sealAttempts, FirstRetry: sealFirstRetry, MaxRetry: sealMaxRetry, AtOnce: min(s.opts.Workers, max(r.Workers()-otherWorkers, 1)), Lease: sealLease,
	}); err != nil {
		return err
	}
	if err := r.Handle(ScanKind, func(ctx context.Context, _ jobs.Job) error { return s.Scan(ctx) },
		jobs.KindOptions{Timeout: sweepTimeout, AtOnce: 1, Lease: sealLease}); err != nil {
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
		return nil // the log stays where it is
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
	why := err
	switch {
	case err == nil:
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		outcome = outcomeTimeout
	case ctx.Err() != nil:
		return err // the server stops
	case unreadable(err):
		outcome, err = outcomeUnreadable, nil
	case errors.Is(err, ErrMismatch) && s.mismatched(p.key()) >= maxMismatches:
		outcome, err = outcomeMismatch, nil
	default:
		outcome = outcomeRetry
	}
	if err != nil && job.Failures+1 >= sealAttempts {
		outcome = outcomeGivenUp
	}
	if outcome == outcomePartial {
		why = errPartial
	}
	if why != nil && (err == nil || outcome == outcomeGivenUp) {
		log.Warn().Err(why).Int64("step", step.ID).Int("attempt", step.Attempt).Msg("logseal: the log is not sealed, it stays in the log store")
	}
	switch outcome {
	case outcomeUnreadable, outcomeMismatch, outcomePartial, outcomeGivenUp:
		if leaveErr := s.leave(ctx, step); leaveErr != nil {
			err = errors.Join(err, fmt.Errorf("keep since when the log is kept: %w", leaveErr))
		}
	}
	if outcome != "" {
		s.seals.WithLabelValues(outcome).Inc()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil || outcome == outcomeGivenUp {
		delete(s.mismatches, p.key())
	}
	switch outcome {
	case outcomeUnreadable, outcomeMismatch, outcomePartial:
		s.left[p.key()] = leftToStay
	case "", outcomeDropped:
		delete(s.left, p.key())
	default:
		s.left[p.key()] = leftToRetry
	}
	return err
}

// leave has a log that stays in the log store deleted there by its age.
func (s *Sealer) leave(ctx context.Context, step *model.Step) error {
	pipeline, err := s.store.GetPipeline(step.PipelineID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	object, err := s.newObject(ctx, pipeline, step)
	if err != nil {
		return err
	}
	return s.store.LogObjectLeave(ctx, object)
}

func (s *Sealer) newObject(ctx context.Context, pipeline *model.Pipeline, step *model.Step) (*model.LogObject, error) {
	storeID, err := blob.ID(ctx, s.blobs)
	if err != nil {
		return nil, err
	}
	now := s.opts.Now().Unix()
	return &model.LogObject{
		StepID: step.ID, Attempt: step.Attempt, RepoID: pipeline.RepoID, PipelineID: step.PipelineID,
		// the name tells of what it is, also if its row is lost
		Key:     fmt.Sprintf("logs/%d.%d.%s", step.ID, step.Attempt, strings.ToLower(rand.Text())),
		StoreID: storeID, Created: now,
		Ended: cmp.Or(believed(step.Finished, pipeline.Created, now), believed(pipeline.Finished, pipeline.Created, now), now),
	}, nil
}

// believed gives the time of an end, 0 if it cannot be right. Ends are told by the
// clock of the agent, which may be wrong by years: one before the pipeline was
// created, by the clock of the server, or after now is not to be counted from.
func believed(end, created, now int64) int64 {
	if end < created || end > now {
		return 0
	}
	return end
}

// mismatched counts an object of the log that read back wrong.
func (s *Sealer) mismatched(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mismatches[key]++
	return s.mismatches[key]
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

var (
	errGap     = errors.New("lines of the log are missing, and may still come")
	errPartial = errors.New("the first lines of the log are missing")
)

// seal seals the log if it has lines no object has, and erases it. It gives the
// outcome, "" if there is nothing to tell.
func (s *Sealer) seal(ctx context.Context, step *model.Step, failed bool) (string, error) {
	last, err := s.logs.LogKeptLast(ctx, step)
	if err != nil || last < 0 {
		return "", err
	}
	// before the log is read: another run may seal it while this one does
	object, err := s.store.LogObjectFind(ctx, step.ID, step.Attempt, false)
	if err != nil {
		return "", err
	}
	outcome := ""
	if object == nil || object.LastLine < last {
		sealed, err := s.write(ctx, step, failed, object)
		if errors.Is(err, errGap) {
			return outcomeGap, nil
		}
		if errors.Is(err, errPartial) {
			return outcomePartial, nil
		}
		if err != nil {
			return "", err
		}
		if sealed {
			// counted at once: what follows may fail
			s.seals.WithLabelValues(outcomeSealed).Inc()
		}
		// not the one written, but the one the log is read from
		if object, err = s.store.LogObjectFind(ctx, step.ID, step.Attempt, false); err != nil {
			return "", err
		}
		if object == nil {
			return outcomeDropped, nil
		}
	}
	if !s.logs.CanErase() {
		return outcomeUnerased, nil
	}
	kept, err := s.logs.LogKept(ctx, step)
	switch {
	case err != nil:
		return "", err
	case kept.Last > object.LastLine:
		return outcomeLater, nil // they have a job of their own, or the scan finds them
	}
	if kept.Count > 0 {
		why, err := s.uncovered(ctx, object, kept)
		if err != nil {
			return "", err
		}
		if why != "" {
			log.Error().Int64("step", step.ID).Int("attempt", step.Attempt).Str("object", object.Key).
				Msg("logseal: the log is not erased in the log store: " + why)
			return outcomeUnerased, nil
		}
	}
	erased, err := s.logs.LogErase(ctx, step, kept)
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return outcomeUnerased, nil
	case err != nil:
		return "", err
	case erased:
		return outcome, nil
	}
	if last, err = s.logs.LogKeptLast(ctx, step); err != nil {
		return "", err
	}
	if last > object.LastLine {
		return outcomeLater, nil
	}
	return outcomeUnerased, nil
}

// uncovered tells why the lines kept are not to be erased, "" if the object has
// them all, and is where the log is read from.
func (s *Sealer) uncovered(ctx context.Context, object *model.LogObject, kept service_log.Kept) (string, error) {
	storeID, err := blob.ID(ctx, s.blobs)
	if err != nil {
		return "", err
	}
	if object.StoreID != storeID {
		return "its object is in another blob store", nil
	}
	info, err := s.blobs.Stat(ctx, object.Key)
	switch {
	case errors.Is(err, blob.ErrNotFound):
		return "its object is not in the blob store any more", nil
	case err != nil:
		return "", err
	case info.Size != object.Size:
		return "its object has another size", nil
	}
	if kept.First < 0 || kept.Last > object.LastLine || kept.Count > kept.Last-kept.First+1 {
		return "it has other lines", nil
	}
	if whole(object) {
		return "", nil
	}
	r, err := logchunk.Open(ctx, logchunk.FromBlob(s.blobs, object.Key), object.Size)
	if err != nil {
		return "", fmt.Errorf("read the object: %w", err)
	}
	count := 0
	if err := r.Lines(ctx, kept.First, kept.Last+1, func(*model.LogEntry) error {
		count++
		return nil
	}); err != nil {
		return "", fmt.Errorf("read the object: %w", err)
	}
	if count != kept.Count {
		return "its object does not have all of its lines", nil
	}
	return "", nil
}

// whole tells that the object has all lines up to its last.
func whole(object *model.LogObject) bool { return object.LineCount == object.LastLine+1 }

// settled tells that no line of a step that ended comes any more. The end of the
// pipeline is taken from when its row was last written, by the clock of the server.
func (s *Sealer) settled(pipeline *model.Pipeline, step *model.Step) bool {
	now := s.opts.Now()
	ended := time.Unix(max(pipeline.Updated, believed(step.Finished, pipeline.Created, now.Unix())), 0)
	return pipeline.Status != model.StatusRunning && ended.Add(service_log.LateFor+settleMargin).Before(now)
}

// write writes the object of the log and has the log read from it, unless the
// log is gone, or its object is another by then than before, nil for none. It
// tells whether the log is read from it.
func (s *Sealer) write(ctx context.Context, step *model.Step, failed bool, before *model.LogObject) (sealed bool, _ error) {
	pipeline, err := s.store.GetPipeline(step.PipelineID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// told before the log is read
	settled := s.settled(pipeline, step)
	object, err := s.newObject(ctx, pipeline, step)
	if err != nil {
		return false, err
	}
	err = s.store.LogObjectCreate(ctx, object)
	if errors.Is(err, types.ErrRecordNotExist) || errors.Is(err, types.ErrLogDeleted) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() {
		if sealed {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dropTimeout)
		defer cancel()
		if err := s.store.LogObjectDrop(ctx, object.ID); err != nil {
			log.Warn().Err(err).Str("object", object.Key).Msg("logseal: an object that is not used is left for a day")
		}
	}()
	sum, err := Seal(ctx, s.blobs, object.Key, func(ctx context.Context, fn func(*model.LogEntry) error) error {
		return s.logs.LogStream(ctx, step, fn)
	})
	switch {
	case err != nil:
		return false, err
	case sum.Lines == 0:
		return false, nil // deleted meanwhile
	case sum.First != 0:
		return false, errPartial
	case !settled && sum.Lines != sum.LastLine+1:
		return false, errGap
	}
	s.fill(object, sum, failed)
	from := int64(0)
	if before != nil {
		from = before.ID
	}
	sealed, err = s.store.LogObjectSeal(ctx, object, from)
	if err != nil || !sealed {
		return false, err
	}
	s.bytes.WithLabelValues("text").Add(float64(sum.Text))
	s.bytes.WithLabelValues("objects").Add(float64(sum.Size))
	return true, nil
}

// fill has the object tell what was written.
func (s *Sealer) fill(object *model.LogObject, sum Sealed, failed bool) {
	object.Week, object.Failed = model.LogWeek(s.opts.Now()), failed
	object.Size, object.RawSize, object.Catalog = sum.Size, sum.Text, sum.Catalog
	object.LineCount, object.LastLine, object.LastTime = sum.Lines, sum.LastLine, sum.LastTime
}
