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

// Package watch follows a pipeline over /api/v2: one line per event of it,
// until a condition is met, and an exit code that tells how it went.
package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// The exit codes of a watch.
const (
	// ExitSuccess is a pipeline that succeeded, or that ended without
	// failing when watched for a failure.
	ExitSuccess = 0
	// ExitFailed is a pipeline that failed or timed out, or a step or
	// workflow that failed when watched for a failure.
	ExitFailed = 1
	// ExitStopped is a pipeline that ended killed, canceled, declined or in
	// an error.
	ExitStopped = 2
	// ExitError is a wrong usage, a pipeline not found, a server that cannot
	// be reached or does not serve /api/v2, or a login it refuses.
	ExitError = 3
	// ExitTimeout is a watch whose --timeout passed first.
	ExitTimeout = 4
	// ExitStalled is a step that stalled when watched for one.
	ExitStalled = 5
	// ExitInterrupted is a watch stopped by Ctrl-C or a termination signal.
	ExitInterrupted = 130
)

// The conditions a watch ends on.
const (
	// ExitOnFinished ends the watch when the pipeline ended.
	ExitOnFinished = woodpecker.PipelineWaitFinished
	// ExitOnFailed ends the watch on the first failure that is not ignored,
	// or when the pipeline ended.
	ExitOnFailed = woodpecker.PipelineWaitFailed
	// ExitOnStalled ends the watch when a step stalled: it wrote nothing to
	// its log for longer than its stall_after; or when the pipeline ended.
	ExitOnStalled = woodpecker.PipelineWaitStalled
)

// The levels of detail.
const (
	// LevelLine prints a line per event.
	LevelLine = "line"
	// LevelSummary prints the summary of the pipeline when it changed.
	LevelSummary = "summary"
)

// checkTimeoutS is how long a check of the state of the pipeline waits for
// the condition, in seconds.
const checkTimeoutS = 1

// checkSlack is how much longer than that a check may take before it is
// taken for failed.
const checkSlack = 30 * time.Second

// defaultSummaryInterval is the least time between two checks for the
// summary.
const defaultSummaryInterval = 5 * time.Second

// defaultFailedInterval is how often a watch for a failure reads the pipeline,
// beside its events.
const defaultFailedInterval = 30 * time.Second

// Options tell how to watch.
type Options struct {
	// ExitOn is ExitOnFinished, ExitOnFailed or ExitOnStalled.
	ExitOn string
	// Level is LevelLine or LevelSummary.
	Level string
	// Severity is the least severity of the events printed at LevelLine;
	// notice if empty.
	Severity woodpecker.EventSeverity
	// Timeout bounds the whole watch; 0 is none.
	Timeout time.Duration
	// CauseWait is how long to wait for the cause of the failure that ends
	// a watch for a failure; 0 does not wait.
	CauseWait time.Duration

	// Out gets the lines, Err the notes about the connection.
	Out, Err io.Writer
	// Location is the time zone of the times printed; nil is UTC.
	Location *time.Location
	// Now is the clock of the lines that are not events; nil is time.Now.
	Now func() time.Time

	// SummaryInterval is the least time between two checks of the state
	// for the summary; 0 is 5 seconds.
	SummaryInterval time.Duration
	// FailedInterval is how often a watch for a failure reads the state: a
	// workflow a restart took over fails in the pipeline it runs in, whose
	// events are not followed. 0 is 30 seconds.
	FailedInterval time.Duration
	// MaxAttempts, MaxBackoff, IdleTimeout and Jitter tell how to
	// reconnect, as in woodpecker.EventsFollowOptions; MaxAttempts and the
	// backoff bound the retries of a check of the state too.
	MaxAttempts int
	MaxBackoff  time.Duration
	IdleTimeout time.Duration
	Jitter      func(time.Duration) time.Duration
	// RetryBudget bounds the reconnects and the checks once API v2 served
	// the watch: they give up after failures in a row for that long, not
	// after MaxAttempts; 0 is 4 minutes.
	RetryBudget time.Duration

	// served tells whether API v2 served the watch, shared with the lookup
	// of the pipeline; nil is one that has not.
	served *servedTracker
}

// Target is the pipeline to watch.
type Target struct {
	PipelineID int64
	// Name tells which pipeline it is in the header, e.g. "owner/name #3".
	Name string
	// Status is the status of the pipeline when it was looked up.
	Status string
}

// Error is a watch that could not run to its condition.
type Error struct {
	Code int
	Err  error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

// ExitCode is the exit code of the watch.
func (e *Error) ExitCode() int { return e.Code }

var errTimeout = errors.New("the watch timed out")

// withTimeout bounds the context by the timeout, if any, with errTimeout as
// its cause.
func withTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		ctx, cancel := context.WithCancelCause(ctx)
		return ctx, func() { cancel(nil) }
	}
	return context.WithTimeoutCause(ctx, timeout, errTimeout)
}

// exitFor is the exit code and error of a watch that could not go on: of
// the context that ended, else of the error.
func exitFor(ctx context.Context, timeout time.Duration, err error) (int, error) {
	if ctx.Err() != nil {
		if errors.Is(context.Cause(ctx), errTimeout) {
			return ExitTimeout, &Error{Code: ExitTimeout, Err: fmt.Errorf("%w after %s", errTimeout, timeout)}
		}
		return ExitInterrupted, &Error{Code: ExitInterrupted}
	}
	return ExitError, &Error{Code: ExitError, Err: errors.New(describe(err))}
}

// Watch follows the pipeline until the condition of the options is met and
// returns the exit code. An error tells why a watch could not run to its
// condition, with its code; it is printed to Err before the verdict, which
// is the last line of both.
func Watch(ctx context.Context, client woodpecker.Client, target Target, opt Options) (int, error) {
	if opt.Severity == "" {
		opt.Severity = woodpecker.SeverityNotice
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Location == nil {
		opt.Location = time.UTC
	}
	if opt.MaxAttempts <= 0 {
		opt.MaxAttempts = woodpecker.DefaultEventsMaxAttempts
	}
	if opt.MaxBackoff <= 0 {
		opt.MaxBackoff = DefaultMaxBackoff
	}
	if opt.Jitter == nil {
		opt.Jitter = woodpecker.FullJitter
	}
	if opt.served == nil {
		opt.served = newServedTracker(opt.RetryBudget)
	}
	if opt.SummaryInterval <= 0 {
		opt.SummaryInterval = defaultSummaryInterval
	}
	if opt.FailedInterval <= 0 {
		opt.FailedInterval = defaultFailedInterval
	}
	if opt.Out == nil {
		opt.Out = io.Discard
	}
	if opt.Err == nil {
		opt.Err = io.Discard
	}
	ctx, cancel := withTimeout(ctx, opt.Timeout)
	defer cancel()

	w := &watcher{client: client, target: target, opt: opt, served: opt.served, checks: make(chan checkResult, 1), status: target.Status}
	w.tellNext = func() { w.superseded(ctx) }
	w.header()
	w.blockedNote()
	code, err := w.run(ctx)
	if err != nil || code < 0 {
		code, err = exitFor(ctx, opt.Timeout, err)
	}
	if !w.decided {
		if err != nil && err.Error() != "" {
			fmt.Fprintln(opt.Err, err.Error())
		}
		fmt.Fprintln(opt.Out, undecided(code, w.status))
	}
	return code, err
}

type watcher struct {
	// tellNext tells, as the pipeline ended, the one to go on with, if there is.
	tellNext func()

	client woodpecker.Client
	target Target
	// endStatus is the status the pipeline ended with, seen while the cause
	// of a failure was waited for; decided tells a verdict was printed.
	endStatus string
	decided   bool
	opt       Options
	// status is the status of the pipeline seen last; blockedSeen tells
	// that it was told to be blocked. statusSeq counts the statuses the
	// stream told: a check started before the last one is older than it.
	status      string
	blockedSeen bool
	statusSeq   int
	// served tells whether API v2 served the watch, and since when the
	// stream and the checks fail in a row.
	served *servedTracker

	// errMu guards Err, written to by the follower too, and decidedOut.
	errMu sync.Mutex
	// decidedOut is set when the verdict is written: nothing is written
	// after it, so the verdict stays the last line of the combined output.
	decidedOut bool

	// summary is the summary printed last.
	summary string

	// checks gets the result of the check in flight.
	checks   chan checkResult
	checking bool
	// lastCheck is when the last check started.
	lastCheck time.Time
	// recheck asks for another check once the one in flight is done; at
	// once when recheckNow, else no sooner than SummaryInterval.
	recheck, recheckNow bool
	// throttled fires for a check put off for SummaryInterval.
	throttled <-chan time.Time
	// again fires for the next check of a watch for a failure.
	again <-chan time.Time
	// retry fires for a check to try again; checkFailures are the ones
	// that failed in a row.
	retry         <-chan time.Time
	checkFailures int

	// failed is the failure that ends the watch once its cause came or
	// the time to wait for it passed.
	failed                     *woodpecker.PipelineEvent
	failedStatus, failedReason string
	causeTimer                 <-chan time.Time
}

// DefaultMaxBackoff bounds the delay to reconnect or read the state again
// after. It is shorter than the SDK's: a watch tells the end of a pipeline
// to someone waiting for it, so after a server restart it comes back within
// seconds, and one request in 5 seconds per watch is no load.
const DefaultMaxBackoff = 5 * time.Second

type checkResult struct {
	result *woodpecker.PipelineWaitResult
	err    error
	// statusSeq is the statusSeq of the watcher when the check started.
	statusSeq int
}

type followed struct {
	frame *woodpecker.FollowedFrame
	err   error
}

// run follows the stream until the condition is met. A negative code is a
// context that ended.
func (w *watcher) run(ctx context.Context) (int, error) {
	runCtx, stop := context.WithCancelCause(ctx)
	minSeverity := w.streamSeverity()
	follower := woodpecker.NewEventsFollower(w.client, woodpecker.EventsFollowOptions{
		PipelineID:  w.target.PipelineID,
		MinSeverity: &minSeverity,
		MaxAttempts: w.opt.MaxAttempts,
		MaxBackoff:  w.opt.MaxBackoff,
		IdleTimeout: w.opt.IdleTimeout,
		Jitter:      w.opt.Jitter,
		Retryable:   w.served.retryable,
		GiveUp: func(failures int, _ error) bool {
			return w.served.giveUp(failures, w.opt.MaxAttempts)
		},
		OnReconnect: func(delay time.Duration, cause error) {
			w.logf("reconnecting in %s: %s", delay.Round(time.Millisecond), describe(cause))
		},
	})
	frames := make(chan followed)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer follower.Close()
		for {
			frame, err := follower.Next(runCtx)
			select {
			case frames <- followed{frame, err}:
			case <-runCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		stop(nil)
		<-readerDone
	}()

	for {
		select {
		case <-ctx.Done():
			return w.stopped(ctx, nil)
		case <-w.causeTimer:
			return w.finishFailed(nil), nil
		case <-w.throttled:
			w.throttled = nil
			w.wantCheck(runCtx, true)
		case <-w.again:
			w.again = nil
			w.wantCheck(runCtx, true)
		case <-w.retry:
			w.retry = nil
			w.startCheck(runCtx)
		case res := <-w.checks:
			w.checking = false
			if code, end, err := w.checked(runCtx, res); end {
				return code, nil
			} else if err != nil {
				return w.stopped(ctx, err)
			}
		case got := <-frames:
			if got.err != nil {
				return w.stopped(ctx, w.streamError(got.err))
			}
			if code, end := w.frame(runCtx, got.frame); end {
				return code, nil
			}
		}
	}
}

// frame handles a frame of the stream, telling whether it ends the watch.
func (w *watcher) frame(ctx context.Context, f *woodpecker.FollowedFrame) (int, bool) {
	w.served.mark()
	switch f.Kind {
	case woodpecker.FollowedHello:
		// the state when the stream started: met already, or the summary
		// to start from
		w.wantCheck(ctx, false)
	case woodpecker.FollowedReset:
		w.line(w.now(), "reset", "", "", "events missed ("+string(f.Reset.Reason)+"), reading the state of the pipeline")
		w.wantCheck(ctx, false)
	case woodpecker.FollowedUndecodable:
		// it may have been the end of the pipeline
		w.logf("cannot read a %s event, reading the state of the pipeline: %s", f.Name, describe(f.Err))
		w.wantCheck(ctx, false)
	case woodpecker.FollowedEvent:
		if f.Event.PipelineID == w.target.PipelineID {
			return w.event(ctx, f.Event)
		}
	}
	return 0, false
}

// told are the events that tell the status of a pipeline that has not ended.
var told = []woodpecker.PipelineEventType{
	woodpecker.PipelineCreated, woodpecker.PipelineBlocked, woodpecker.PipelineApproved, woodpecker.PipelineStarted,
}

// event handles a pipeline event, telling whether it ends the watch.
func (w *watcher) event(ctx context.Context, e *woodpecker.PipelineEvent) (int, bool) {
	if w.opt.Level == LevelLine && e.Severity.Rank() >= w.opt.Severity.Rank() {
		w.printEvent(e)
	}
	if slices.Contains(told, e.Type) && e.Status != "" {
		w.statusSeq++
		w.seeStatus(e.Status)
	}

	if w.failed != nil {
		// a failure ended the watch: only its cause is waited for, and
		// whether the pipeline ended meanwhile, for the verdict
		if e.Type == woodpecker.PipelineFinished {
			w.endStatus = e.Status
		}
		if e.Type == woodpecker.StepExplained && (w.failed.StepID == 0 || e.StepID == w.failed.StepID) {
			if w.opt.Level == LevelLine && e.Severity.Rank() < w.opt.Severity.Rank() {
				w.printEvent(e)
			}
			return w.finishFailed(e), true
		}
		return 0, false
	}

	switch {
	case e.Type == woodpecker.PipelineFinished:
		return w.end(e.Status, e.Summary), true
	case w.opt.ExitOn == ExitOnFailed && e.Type == woodpecker.StepFailed && !e.Ignored:
		return w.startFailed(e, e.Status, e.Summary)
	case w.opt.ExitOn == ExitOnFailed && e.Type == woodpecker.WorkflowFinished && woodpecker.IsFailureStatus(e.Status):
		return w.finish(ExitFailed, e.Status, e.Summary), true
	case w.opt.ExitOn == ExitOnStalled && e.Type == woodpecker.StepStalled:
		return w.finish(ExitStalled, e.Status, e.Summary), true
	}
	if w.opt.Level == LevelSummary {
		w.wantCheck(ctx, true)
	}
	return 0, false
}

// startFailed takes a failure: it ends the watch at once or once its cause
// came.
func (w *watcher) startFailed(e *woodpecker.PipelineEvent, status, reason string) (int, bool) {
	w.failed, w.failedStatus, w.failedReason = e, status, reason
	if w.opt.CauseWait <= 0 || e.StepID == 0 {
		return w.finishFailed(nil), true
	}
	w.causeTimer = time.After(w.opt.CauseWait)
	return 0, false
}

// finishFailed ends the watch for a failure, with its cause if it came.
func (w *watcher) finishFailed(explained *woodpecker.PipelineEvent) int {
	if explained != nil && explained.Cause != nil && w.opt.Level == LevelSummary {
		w.printCause(explained)
	}
	return w.finish(ExitFailed, w.failedStatus, w.failedReason)
}

// wantCheck asks for a check of the state of the pipeline: whether the
// condition is met already, and its summary. A throttled one comes no sooner
// than SummaryInterval after the last.
func (w *watcher) wantCheck(ctx context.Context, throttled bool) {
	if w.checking {
		w.recheck = true
		w.recheckNow = w.recheckNow || !throttled
		return
	}
	if w.retry != nil {
		return // the retry checks
	}
	if throttled {
		if wait := time.Until(w.lastCheck.Add(w.opt.SummaryInterval)); wait > 0 {
			if w.throttled == nil {
				w.throttled = time.After(wait)
			}
			return
		}
	}
	w.startCheck(ctx)
}

// startCheck reads the state of the pipeline in the background.
func (w *watcher) startCheck(ctx context.Context) {
	w.checking, w.recheck, w.recheckNow = true, false, false
	w.throttled = nil
	w.lastCheck = time.Now()
	until := w.opt.ExitOn
	seq := w.statusSeq
	go func() {
		checkCtx, cancel := context.WithTimeout(ctx, checkTimeoutS*time.Second+checkSlack)
		defer cancel()
		res, err := w.client.PipelineWaitContext(checkCtx, w.target.PipelineID, woodpecker.PipelineWaitOptions{Until: until, TimeoutS: checkTimeoutS})
		select {
		case w.checks <- checkResult{result: res, err: err, statusSeq: seq}:
		case <-ctx.Done():
		}
	}()
}

// checked handles the result of a check.
func (w *watcher) checked(ctx context.Context, res checkResult) (int, bool, error) {
	if res.err != nil {
		if ctx.Err() != nil || w.failed != nil {
			return 0, false, nil // the cause is waited for
		}
		return 0, false, w.checkFailed(res.err)
	}
	w.checkFailures = 0
	w.served.mark()
	r := res.result
	// a check started before the last status the stream told read an
	// older one, which it does not overwrite
	if res.statusSeq == w.statusSeq {
		w.seeStatus(r.Pipeline.Status)
	}
	if !r.Done {
		// the timeout passed, or the server stops: ask again
		w.printSummary("", r.Summary)
		if w.recheck {
			w.wantCheck(ctx, !w.recheckNow)
		}
		if w.opt.ExitOn == ExitOnFailed && w.again == nil {
			w.again = time.After(w.opt.FailedInterval)
		}
		return 0, false, nil
	}
	if w.failed != nil {
		return 0, false, nil // the cause is waited for
	}
	status := r.Pipeline.Status
	if verdict.Ended(status) {
		// the pipeline ended: the verdict and the code are of its end,
		// whatever was met on the way, as ci_wait tells it
		return w.endMet(status, r.Summary, r.Met), true, nil
	}
	if r.Met && w.opt.ExitOn == ExitOnStalled {
		if r.Event != nil {
			return w.finish(ExitStalled, r.Event.Status, r.Event.Summary), true, nil
		}
		return w.finish(ExitStalled, status, r.Summary), true, nil
	}
	// the failure of a step or workflow before the end ends a watch for a
	// failure; the end of the pipeline gives the code of its status
	if r.Met && w.opt.ExitOn == ExitOnFailed && r.Reason != woodpecker.PipelineWaitReasonPipelineFailed {
		if r.Reason == woodpecker.PipelineWaitReasonStepFailed && r.Event != nil {
			code, end := w.startFailed(r.Event, r.Event.Status, r.Summary)
			return code, end, nil
		}
		w.failed = &woodpecker.PipelineEvent{}
		w.failedStatus, w.failedReason = status, r.Summary
		return w.finishFailed(nil), true, nil
	}
	return w.end(status, r.Summary), true, nil
}

// stopped ends a watch whose context ended, or whose stream or check
// failed for good. A failure seen already ends it as one, also when the
// timeout passed while its cause was waited for, but not on Ctrl-C. A
// negative code is a context that ended.
func (w *watcher) stopped(ctx context.Context, err error) (int, error) {
	if w.failed != nil && (ctx.Err() == nil || errors.Is(context.Cause(ctx), errTimeout)) {
		if err != nil {
			w.logf("no cause of the failure: %s", describe(err))
		}
		return w.finishFailed(nil), nil
	}
	if ctx.Err() != nil {
		return -1, nil
	}
	return 0, err
}

// checkFailed takes a check that failed: one that may go away is tried
// again after a backoff, up to MaxAttempts in a row, or once API v2 served
// the watch, for RetryBudget of failures in a row.
func (w *watcher) checkFailed(err error) error {
	if !w.served.retryable(err) {
		if clientErr, ok := errors.AsType[*woodpecker.ClientError](err); ok && clientErr.StatusCode == http.StatusNotFound {
			return fmt.Errorf("the server does not serve /api/v2/pipelines/%d/wait (404): watch needs a server with the pipeline events API", w.target.PipelineID)
		}
		return fmt.Errorf("cannot read the state of the pipeline: %w", err)
	}
	w.checkFailures++
	if w.served.giveUp(w.checkFailures, w.opt.MaxAttempts) {
		if w.served.isServed() {
			return fmt.Errorf("cannot read the state of the pipeline after %s of failures in a row: %w", minutes(w.served.budget), err)
		}
		return fmt.Errorf("cannot read the state of the pipeline after %d attempts in a row: %w", w.checkFailures, err)
	}
	delay := w.opt.Jitter(woodpecker.EventsBackoff(0, w.checkFailures, w.opt.MaxBackoff))
	w.logf("cannot read the state of the pipeline, again in %s: %s", delay.Round(time.Millisecond), describe(err))
	w.retry = time.After(delay)
	return nil
}

// finish prints the last line and returns the exit code.
func (w *watcher) finish(code int, status, summary string) int {
	if w.endStatus != "" {
		// the pipeline ended while the cause of a failure was waited for
		return w.verdict(verdict.EndLine(w.endStatus, w.opt.ExitOn, true), code, status, summary)
	}
	return w.verdict(verdict.Line(verdict.Met, w.opt.ExitOn), code, status, summary)
}

// end ends the watch for the end of the pipeline, with the code of its
// status.
func (w *watcher) end(status, summary string) int {
	return w.endMet(status, summary, w.opt.ExitOn == ExitOnFailed && woodpecker.IsFailureStatus(status))
}

// endMet ends the watch for the end of the pipeline, telling whether the
// condition of --exit-on was met on the way.
func (w *watcher) endMet(status, summary string, met bool) int {
	return w.verdict(verdict.EndLine(status, w.opt.ExitOn, met), statusCode(status), status, summary)
}

// verdict prints the last lines of a watch: the one of its end, and the
// verdict alone, as package verdict words it for ci_wait too.
func (w *watcher) verdict(line string, code int, status, summary string) int {
	w.line(w.now(), "done", "", status, fmt.Sprintf("exit %d: %s", code, summary))
	if code != ExitSuccess && strings.HasPrefix(line, verdict.End+" ") {
		w.tellNext()
	}
	w.errMu.Lock()
	fmt.Fprintln(w.opt.Out, line)
	w.decidedOut = true
	w.errMu.Unlock()
	w.decided = true
	return code
}

// supersededTimeout is how long the end of a watch looks for the restart to go
// on with.
const supersededTimeout = 5 * time.Second

// superseded tells the pipeline to go on with, if this one ended and restarts
// ran again all of it that did not pass: read now, as no event tells it.
func (w *watcher) superseded(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, supersededTimeout)
	defer cancel()
	res, err := w.client.PipelineWaitContext(ctx, w.target.PipelineID, woodpecker.PipelineWaitOptions{Until: ExitOnFinished, TimeoutS: checkTimeoutS})
	if err != nil || res.Pipeline.SupersededBy == 0 {
		return // it is only a hint
	}
	w.line(w.now(), "next", "", "", fmt.Sprintf("all that did not pass was restarted, go on with pipeline %d #%d", res.Pipeline.SupersededByID, res.Pipeline.SupersededBy))
}

// undecided is the verdict of a watch that could not run to its end, by its
// exit code and the status of the pipeline seen last, if any: wait again
// after a timeout or an interrupt, else an error.
func undecided(code int, status string) string {
	switch code {
	case ExitTimeout:
		return verdict.WaitLine(status, "the watch timed out before the end", "watch again")
	case ExitInterrupted:
		return verdict.WaitLine(status, "the watch was interrupted", "watch again")
	default:
		return verdict.Line(verdict.Error, "the watch could not run — see the error")
	}
}

// streamSeverity is the least severity to ask the stream for: the events
// printed, and the ones the condition is decided on, which are notice or
// more; info of a summary, to follow the steps that succeed.
func (w *watcher) streamSeverity() woodpecker.EventSeverity {
	if w.opt.Level == LevelSummary {
		return woodpecker.SeverityInfo
	}
	if w.opt.Severity.Rank() < woodpecker.SeverityNotice.Rank() {
		return w.opt.Severity
	}
	return woodpecker.SeverityNotice
}

// note prints a note about the connection.
func (w *watcher) logf(format string, args ...any) {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	if w.decidedOut {
		return
	}
	fmt.Fprintf(w.opt.Err, "%s  %s\n", w.clock(w.now()), clean(fmt.Sprintf(format, args...)))
}

// seeStatus takes the status of the pipeline as seen now, and tells once
// that it waits for an approval.
func (w *watcher) seeStatus(status string) {
	if status == "" {
		return
	}
	w.status = status
	w.blockedNote()
}

// blockedNote tells, once, that the pipeline is blocked: it waits for the
// approval of a person, and the watch with it.
func (w *watcher) blockedNote() {
	if w.status != verdict.Blocked || w.blockedSeen {
		return
	}
	w.blockedSeen = true
	w.line(w.now(), "blocked", "", w.status, "the pipeline waits for the approval of a person; the watch goes on until it ran")
}

// streamError words an error that ended the stream for good: a follower
// that gave up once API v2 served the watch by the time of the failures.
func (w *watcher) streamError(err error) error {
	if gaveUp, ok := errors.AsType[*woodpecker.EventsGaveUpError](err); ok {
		if w.served.isServed() {
			return fmt.Errorf("gave up on the event stream after %s of failures in a row: %w", minutes(w.served.budget), gaveUp.Err)
		}
		return err
	}
	if clientErr, ok := errors.AsType[*woodpecker.ClientError](err); ok {
		switch clientErr.StatusCode {
		case http.StatusNotFound:
			if clientErr.Code != "" {
				return fmt.Errorf("the server refused the event stream: %w", err)
			}
			return errors.New("the server does not serve /api/v2/events (404): watch needs a server with the pipeline events API")
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("the server refused the login to the event stream (%d)", clientErr.StatusCode)
		}
		return fmt.Errorf("the server refused the event stream: %w", err)
	}
	return err
}

// statusCode is the exit code of a pipeline that ended with the status.
func statusCode(status string) int {
	switch status {
	case woodpecker.StatusSuccess:
		return ExitSuccess
	case woodpecker.StatusFailure, woodpecker.StatusTimeout:
		return ExitFailed
	}
	return ExitStopped
}

func (w *watcher) now() time.Time { return w.opt.Now() }
