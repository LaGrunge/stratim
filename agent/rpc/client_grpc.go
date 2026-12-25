// Copyright 2023 Woodpecker Authors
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

package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/rs/zerolog/log"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/status"
	grpc_proto "google.golang.org/protobuf/proto"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

var (
	ErrConnectionLost = errors.New("connection to server lost")
	errNotConnected   = errors.New("grpc: not connected")
)

const (
	// Set grpc version on compile time to compare against server version response.
	ClientGrpcVersion int32 = proto.Version

	// Maximum size of an outgoing log message.
	// Picked to prevent it from going over GRPC size limit (4 MiB) with a large safety margin.
	maxLogBatchSize int = 1 * 1024 * 1024

	// Maximum amount of time between sending consecutive batched log messages.
	// Controls the delay between the CI job generating a log record, and web users receiving it.
	maxLogFlushPeriod time.Duration = 500 * time.Millisecond

	// The end of a step waits at least maxLogFlushWait for the log lines
	// queued before it to be sent, longer while the server is unreachable
	// (see flushWait).
	maxLogFlushWait = 30 * time.Second

	// The ends of the steps of a workflow wait maxLogRefusedWait in all for lines
	// that the server, though it answers, cannot store, as when its disk is full, or
	// fails on: the build goes on then, and the lines are sent once there is room.
	maxLogRefusedWait = 2 * time.Minute
	// The waits between the tries to send lines.
	minLogRetryWait = 10 * time.Millisecond
	maxLogRetryWait = 10 * time.Second

	// DefaultConnectionRetryTimeout is how long an agent waits by default for
	// the server it lost: its workflows keep running meanwhile, as a deploy
	// or a database restart takes the server away for minutes.
	DefaultConnectionRetryTimeout = 30 * time.Minute

	// How long a long poll runs at least to count as held by a
	// server the agent reached: longer than connecting to a server away takes
	// to fail (gRPC's 20 s). A server that takes as long to fail renews the
	// limit of a long poll too: it answered, and the other calls keep theirs.
	heldCall = 30 * time.Second
)

// lostServerError wraps the error of a long poll that lost its server: the
// agent has been without it only since then.
type lostServerError struct{ error }

func (e lostServerError) Unwrap() error { return e.error }

// maxInternalTries is how often a call is made that something in the server failed:
// what an agent reports is not lost for one failure, nor is a call that always fails
// made for ever. The waits between them are about a minute in all.
const maxInternalTries = 20

// internalTries counts the answers codes.Internal to a call.
type internalTries int

// limit gives err as one that ends the tries once there were enough.
func (t *internalTries) limit(err error) error {
	if status.Code(err) != codes.Internal {
		return err
	}
	if *t++; *t >= maxInternalTries {
		return backoff.Permanent(err)
	}
	return err
}

type client struct {
	client proto.WoodpeckerClient
	conn   *grpc.ClientConn
	logs   chan *proto.LogEntry
	// flushes asks processLogs to send what is queued and to tell once it did.
	flushes chan *logFlush
	// connectionRetryTimeout is the maximum time to wait for a connection to be
	// restored before the agent gives up and exits. Zero means infinite.
	// Maps directly onto backoff.WithMaxElapsedTime.
	connectionRetryTimeout time.Duration
	// logEntryBufferSize sets the buffer size before the log reader is blocking.
	// If you have enough memory and log bursts, set it higher.
	logEntryBufferSize int
	// spool holds the log batches not sent yet; made by processLogs in
	// spoolDir, keeping at most spoolMaxBytes on disk.
	spool         *logSpool
	spoolDir      string
	spoolMaxBytes int64
}

// NewGrpcClient returns a new grpc Client.
func NewGrpcClient(ctx context.Context, conn *grpc.ClientConn, opts ...ClientOption) rpc.Peer {
	client := new(client)
	client.client = proto.NewWoodpeckerClient(conn)
	client.conn = conn
	client.logEntryBufferSize = 100
	client.connectionRetryTimeout = DefaultConnectionRetryTimeout
	client.spoolMaxBytes = DefaultLogSpoolMaxBytes

	for _, opt := range opts {
		opt(client)
	}

	client.logs = make(chan *proto.LogEntry, client.logEntryBufferSize) // max memory use: buffer count * 1 MiB
	client.flushes = make(chan *logFlush)

	go client.processLogs(ctx)
	return client
}

type ClientOption func(c *client)

func SetConnectionRetryTimeout(d time.Duration) ClientOption {
	if d == 0 {
		log.Warn().Msg("connection retry timeout set to infinite")
	}
	return func(c *client) {
		c.connectionRetryTimeout = d
	}
}

// SetLogSpool sets the directory the log batches not sent yet wait in, the
// system's temporary one if empty, and how many bytes of them it keeps.
func SetLogSpool(dir string, maxBytes int64) ClientOption {
	return func(c *client) {
		c.spoolDir = dir
		c.spoolMaxBytes = maxBytes
	}
}

func SetLogEntryBufferSize(count int) ClientOption {
	return func(c *client) {
		if count < 0 {
			log.Error().Msgf("LogEntry Buffer can not be negative")
			return
		}
		log.Info().Msgf("log-entry stream buffer size set to max %dMb", count)
		c.logEntryBufferSize = count
	}
}

// IsConnected reports whether the underlying gRPC connection is currently up.
// It is a pure observer with no side effects.
func (c *client) IsConnected() bool {
	state := c.conn.GetState()
	return state == connectivity.Ready || state == connectivity.Idle
}

// retryOpts returns the backoff options used for every retry loop in this
// file. The exponential backoff parameters preserve the original tuning
// (10 ms initial, 10 s cap), and connectionRetryTimeout is wired straight into
// WithMaxElapsedTime — when it elapses, backoff.Retry returns the last error,
// which we translate into ErrConnectionLost in retryRPC. It counts the
// time the calls run too: see retryLongPoll for those a server holds.
func (c *client) retryOpts(op string) []backoff.RetryOption {
	b := backoff.NewExponentialBackOff()
	b.MaxInterval = 10 * time.Second          //nolint:mnd
	b.InitialInterval = 10 * time.Millisecond //nolint:mnd

	return []backoff.RetryOption{
		backoff.WithBackOff(b),
		backoff.WithMaxElapsedTime(c.connectionRetryTimeout),
		backoff.WithNotify(func(err error, next time.Duration) { logRetry(op, err, next) }),
	}
}

// logRetry logs a call that failed and is made again after next.
func logRetry(op string, err error, next time.Duration) {
	// The "too_many_pings" GOAWAY is well-known noise; demote to trace.
	// See https://github.com/woodpecker-ci/woodpecker/issues/717
	if strings.Contains(err.Error(), `"too_many_pings"`) {
		log.Trace().Err(err).Dur("retry_in", next).Msgf("grpc: %s(): too many keepalive pings without sending data", op)
		return
	}
	if errors.Is(err, errNotConnected) {
		log.Warn().Dur("retry_in", next).Msgf("grpc: %s() waiting for server connection...", op)
		return
	}
	log.Warn().Err(err).Dur("retry_in", next).Msgf("grpc error: %s(): code: %v", op, status.Code(err))
}

// retryRPC is the workhorse used by every RPC method in this file. It runs op
// under backoff.Retry with the standard options, and translates the few
// special outcomes the callers care about:
//
//   - op succeeds          -> (result, nil)
//   - ctx canceled         -> (zero, nil)            same contract as before
//   - MaxElapsedTime hit   -> (zero, ErrConnectionLost)
//   - permanent (fatal)    -> (zero, underlying err)
//
// The op closure is responsible for:
//   - returning errNotConnected when IsConnected() is false (Retry will sleep
//     and call again — same effect as the old "if !c.IsConnected()" preamble)
//   - returning backoff.Permanent(err) for unrecoverable gRPC codes
//   - returning the raw error for retryable codes (Aborted/DataLoss/...)
func retryRPC[T any](ctx context.Context, c *client, opName string, op backoff.Operation[T]) (T, error) {
	var internal internalTries
	attempt := func() (T, error) {
		res, err := op()
		return res, internal.limit(err)
	}
	res, err := backoff.Retry(ctx, attempt, c.retryOpts(opName)...)
	return retryResult(opName, res, err)
}

// retryLongPoll is retryRPC for a call the server holds until it has
// something to tell, as Wait is for as long as its workflow runs. The time it
// was held is no time without the server: connectionRetryTimeout counts from
// when the call lost it, anew each time the server held it again.
func retryLongPoll[T any](ctx context.Context, c *client, opName string, op backoff.Operation[T]) (T, error) {
	first := true
	var internal internalTries
	attempt := func() (T, error) {
		started := time.Now()
		res, err := op()
		held := time.Since(started) >= heldCall
		lost := first || held
		first = false
		if held {
			internal = 0
		}
		err = internal.limit(err)
		if err != nil && lost && !errors.Is(err, backoff.ErrPermanent) && ctx.Err() == nil {
			err = backoff.Permanent(lostServerError{err})
		}
		return res, err
	}

	res, err := backoff.Retry(ctx, attempt, c.retryOpts(opName)...)
	for lost := (lostServerError{}); errors.As(err, &lost); {
		logRetry(opName, lost.error, 0)
		res, err = backoff.Retry(ctx, attempt, c.retryOpts(opName)...)
	}
	return retryResult(opName, res, err)
}

// retryResult translates the outcome of backoff.Retry, see retryRPC.
func retryResult[T any](opName string, res T, err error) (T, error) {
	if err == nil {
		return res, nil
	}

	var zero T

	// Context canceled while inside Retry: callers historically swallowed this
	// and returned a zero-value error, so preserve that contract.
	if errors.Is(err, context.Canceled) {
		log.Debug().Err(err).Msgf("grpc: %s(): context canceled", opName)
		return zero, nil
	}

	if proto.IsAgentVersion(err) {
		return zero, err // the agent ends and tells it once
	}

	re := backoff.AsRetryError(err)

	// MaxElapsedTime exhausted while we were still in errNotConnected — give up.
	if errors.Is(re.LastErr, errNotConnected) {
		log.Error().Msg("grpc: connection lost, giving up")
		return zero, ErrConnectionLost
	}

	log.Error().Err(err).Msgf("grpc error: %s(): code: %v", opName, status.Code(err))
	return zero, err
}

// classifyRPCErr inspects a gRPC error and returns either the same error (for
// retryable codes) or a backoff.Permanent wrapping it (for fatal codes). It is
// the single source of truth for which gRPC codes are worth retrying.
func classifyRPCErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if proto.IsAttemptOver(err) {
		return backoff.Permanent(fmt.Errorf("%w: %w", rpc.ErrAttemptOver, err))
	}
	switch status.Code(err) {
	case codes.Canceled:
		// If our own ctx is dead, surface that as the cause so Retry's
		// context.Cause(ctx) check exits cleanly. Otherwise it's a server-side
		// cancel that we treat as permanent.
		if ctx.Err() != nil {
			return backoff.Permanent(ctx.Err())
		}
		return backoff.Permanent(err)
	case codes.Internal:
		if notStored, _ := proto.IsLogNotStored(err); notStored {
			return backoff.Permanent(err) // nor would it be the next time
		}
		return err // see internalTries
	case codes.Aborted,
		codes.DataLoss,
		codes.DeadlineExceeded,
		codes.Unauthenticated,
		codes.Unavailable:
		return err
	default:
		return backoff.Permanent(err)
	}
}

// Version returns the server- & grpc-version.
func (c *client) Version(ctx context.Context) (*rpc.Version, error) {
	res, err := c.client.Version(ctx, &proto.Empty{})
	if err != nil {
		return nil, err
	}
	return &rpc.Version{
		GrpcVersion:   res.GrpcVersion,
		ServerVersion: res.ServerVersion,
	}, nil
}

// Next returns the next workflow in the queue.
func (c *client) Next(ctx context.Context, filter rpc.Filter) (*rpc.Workflow, error) {
	req := &proto.NextRequest{Filter: &proto.Filter{Labels: filter.Labels}, Attempts: filter.Attempts}

	res, err := retryLongPoll(ctx, c, "next", func() (*proto.NextResponse, error) {
		if !c.IsConnected() {
			return nil, errNotConnected
		}
		r, err := c.client.Next(ctx, req)
		return r, classifyRPCErr(ctx, err)
	})
	if err != nil {
		return nil, err
	}
	if res == nil || res.GetWorkflow() == nil {
		return nil, nil
	}

	w := &rpc.Workflow{
		ID:      res.GetWorkflow().GetId(),
		Timeout: res.GetWorkflow().GetTimeout(),
		Attempt: int(res.GetWorkflow().GetAttempt()),
		Config:  new(backend_types.Config),
	}
	if err := json.Unmarshal(res.GetWorkflow().GetPayload(), w.Config); err != nil {
		log.Error().Err(err).Msgf("could not unmarshal workflow config of '%s'", w.ID)
	}
	return w, nil
}

// Wait blocks until the workflow with the given ID is marked as completed or canceled by the server.
func (c *client) Wait(ctx context.Context, workflowID string, attempt int) (canceled bool, err error) {
	return c.wait(ctx, &proto.WaitRequest{Id: workflowID, Attempt: int32(attempt)})
}

// WaitKilled blocks, for a workflow canceled, until its finalizers are to be
// stopped too.
func (c *client) WaitKilled(ctx context.Context, workflowID string, attempt int) (killed bool, err error) {
	return c.wait(ctx, &proto.WaitRequest{Id: workflowID, Attempt: int32(attempt), AfterCancel: true})
}

func (c *client) wait(ctx context.Context, req *proto.WaitRequest) (bool, error) {
	resp, err := retryLongPoll(ctx, c, "wait", func() (*proto.WaitResponse, error) {
		if !c.IsConnected() {
			return nil, errNotConnected
		}
		r, err := c.client.Wait(ctx, req)
		return r, classifyRPCErr(ctx, err)
	})
	if err != nil {
		return false, err
	}
	if resp == nil {
		return false, nil
	}
	return resp.GetCanceled(), nil
}

// Init signals the workflow is initialized.
func (c *client) Init(ctx context.Context, workflowID string, attempt int, state rpc.WorkflowState) error {
	req := &proto.InitRequest{
		Id:      workflowID,
		Attempt: int32(attempt),
		State: &proto.WorkflowState{
			Started:  state.Started,
			Finished: state.Finished,
			Error:    state.Error,
			Canceled: state.Canceled,
		},
	}

	_, err := retryRPC(ctx, c, "init", func() (*proto.Empty, error) {
		if !c.IsConnected() {
			return nil, errNotConnected
		}
		r, err := c.client.Init(ctx, req)
		return r, classifyRPCErr(ctx, err)
	})
	return err
}

// Done let agent signal to server the workflow has stopped.
func (c *client) Done(ctx context.Context, workflowID string, attempt int, state rpc.WorkflowState) error {
	req := &proto.DoneRequest{
		Id:      workflowID,
		Attempt: int32(attempt),
		State: &proto.WorkflowState{
			Started:  state.Started,
			Finished: state.Finished,
			Error:    state.Error,
			Canceled: state.Canceled,
			TimedOut: state.TimedOut,
		},
	}

	_, err := retryRPC(ctx, c, "done", func() (*proto.Empty, error) {
		if !c.IsConnected() {
			return nil, errNotConnected
		}
		r, err := c.client.Done(ctx, req)
		return r, classifyRPCErr(ctx, err)
	})
	return err
}

// Extend extends the workflow deadline.
func (c *client) Extend(ctx context.Context, workflowID string, attempt int) error {
	return c.extend(ctx, &proto.ExtendRequest{Id: workflowID, Attempt: int32(attempt)})
}

// ExtendFinalizing extends the lease, telling when the finalizers' time ends,
// as how long it still lasts (see finalizeLeft).
func (c *client) ExtendFinalizing(ctx context.Context, workflowID string, attempt int, finalizeDeadline time.Time) error {
	return c.extendWith(ctx, func() *proto.ExtendRequest {
		left := finalizeLeft(finalizeDeadline, time.Now())
		return &proto.ExtendRequest{Id: workflowID, Attempt: int32(attempt), FinalizeLeftMs: &left}
	})
}

// finalizeLeft is how long, in milliseconds, from now until deadline, both
// of the agent's clock: the server counts it from its own.
func finalizeLeft(deadline, now time.Time) int64 {
	return deadline.Sub(now).Milliseconds()
}

func (c *client) extend(ctx context.Context, req *proto.ExtendRequest) error {
	return c.extendWith(ctx, func() *proto.ExtendRequest { return req })
}

// extendWith extends the lease with the request newReq builds for each try.
func (c *client) extendWith(ctx context.Context, newReq func() *proto.ExtendRequest) error {
	_, err := retryRPC(ctx, c, "extend", func() (*proto.Empty, error) {
		if !c.IsConnected() {
			return nil, errNotConnected
		}
		r, err := c.client.Extend(ctx, newReq())
		return r, classifyRPCErr(ctx, err)
	})
	return err
}

// Update let agent updates the step state at the server.
func (c *client) Update(ctx context.Context, workflowID string, attempt int, state rpc.StepState) error {
	if state.Exited {
		// the server reads the log of a step that ended, e.g. for why it
		// failed: it gets all of it first
		c.flushLogs(ctx, workflowID, attempt)
	}
	req := &proto.UpdateRequest{
		Id:      workflowID,
		Attempt: int32(attempt),
		State: &proto.StepState{
			StepUuid: state.StepUUID,
			Started:  state.Started,
			Finished: state.Finished,
			Exited:   state.Exited,
			ExitCode: int32(state.ExitCode),
			Error:    state.Error,
			Canceled: state.Canceled,
			Skipped:  state.Skipped,
			TimedOut: state.TimedOut,

			BuiltCommit: state.BuiltCommit,
			ImageDigest: state.ImageDigest,
		},
	}
	if after := state.After; after != nil {
		req.State.After = &proto.AfterState{
			CommandsStatus:   after.CommandsStatus,
			CommandsExitCode: int32(after.CommandsExitCode),
			CommandsError:    after.CommandsError,
			CommandsFinished: after.CommandsFinished,
			Status:           after.Status,
			Started:          after.Started,
			Finished:         after.Finished,
			ExitCode:         int32(after.ExitCode),
			Error:            after.Error,
			LogFrom:          int32(after.LogFrom),
		}
	}

	_, err := retryRPC(ctx, c, "update", func() (*proto.Empty, error) {
		if !c.IsConnected() {
			return nil, errNotConnected
		}
		r, err := c.client.Update(ctx, req)
		return r, classifyRPCErr(ctx, err)
	})
	return err
}

// EnqueueLog queues the log entry to be written in a batch later.
func (c *client) EnqueueLog(logEntry *rpc.LogEntry) {
	c.logs <- &proto.LogEntry{
		StepUuid: logEntry.StepUUID,
		Data:     logEntry.Data,
		Line:     int32(logEntry.Line),
		Time:     logEntry.Time,
		Type:     int32(logEntry.Type),
		Taken:    logEntry.Taken,
		Attempt:  int32(logEntry.Attempt),
	}
}

// FlushLogs sends the log entries queued so far, as long as ctx lasts, for the
// attempt of the workflow.
func (c *client) FlushLogs(ctx context.Context, workflowID string, attempt int) {
	c.flushLogs(ctx, workflowID, attempt)
}

// flushLogs sends the log entries queued so far, waiting at most
// maxLogFlushWait for processLogs to take the flush, and flushWait for them
// to be sent; but only maxLogRefusedWait in all for the attempt of the workflow
// if the server answers and cannot store them.
func (c *client) flushLogs(ctx context.Context, workflowID string, attempt int) {
	if c.flushes == nil {
		return
	}
	// done once nobody waits any more
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	flush := &logFlush{over: make(chan struct{}), gone: ctx.Done(), since: time.Now(), run: fmt.Sprintf("%s/%d", workflowID, attempt)}
	taken, cancel := context.WithTimeout(ctx, maxLogFlushWait)
	defer cancel()
	select {
	case c.flushes <- flush:
	case <-taken.Done():
		return
	}
	wait := ctx
	if limit := c.flushWait(); limit > 0 {
		var cancel context.CancelFunc
		wait, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	select {
	case <-flush.over:
	case <-wait.Done():
	}
}

// flushWait is how long a flush waits for the lines queued before it to be
// sent: as long as their sending tries, for while the server is away, the
// server takes the end of a step only once it has its log (lines coming
// after it may be refused); at least maxLogFlushWait. Zero for no limit.
func (c *client) flushWait() time.Duration {
	if c.connectionRetryTimeout == 0 {
		return 0
	}
	return max(maxLogFlushWait, c.connectionRetryTimeout)
}

// processLogs batches the log entries queued and hands the batches to the
// spool, which sendSpooled sends from: it never waits for the server, so
// the steps' output is read on while the server is away.
func (c *client) processLogs(ctx context.Context) {
	if c.spool == nil {
		c.spool = newLogSpool(c.spoolDir, c.spoolMaxBytes)
	}
	go c.sendSpooled(ctx, c.spool)

	var entries []*proto.LogEntry
	var bytes int

	send := func() {
		if len(entries) == 0 {
			return
		}

		log.Trace().
			Int("entries", len(entries)).
			Int("bytes", bytes).
			Msg("log drain: queueing logs to send")

		c.spool.push(entries, bytes)
		entries = nil
		bytes = 0
	}

	// Ensure periodic flush even during continuous log output
	ticker := time.NewTicker(maxLogFlushPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case entry, ok := <-c.logs:
			if !ok {
				log.Info().Msg("log drain: channel closed")
				send()
				return
			}

			entries = append(entries, entry)
			bytes += grpc_proto.Size(entry)

			if bytes >= maxLogBatchSize {
				send()
			}

		case <-ticker.C:
			send()

		case flush := <-c.flushes:
			for queued := true; queued; {
				select {
				case entry, ok := <-c.logs:
					if !ok {
						queued = false
						break
					}
					entries = append(entries, entry)
					bytes += grpc_proto.Size(entry)
					if bytes >= maxLogBatchSize {
						send()
					}
				default:
					queued = false
				}
			}
			send()
			c.spool.pushFlush(flush)
		}
	}
}

// sendSpooled sends the batches of spool in order, until ctx is done. A
// batch the server does not take is lost: lines in its steps' logs say so, as
// soon as it takes them.
func (c *client) sendSpooled(ctx context.Context, spool *logSpool) {
	defer spool.close()
	for {
		item := spool.next(ctx)
		if item == nil {
			return
		}
		if item.flush != nil {
			close(item.flush.over)
			continue
		}
		err := c.sendLogs(ctx, spool, item.entries)
		if err == nil || ctx.Err() != nil || proto.IsAgentVersion(err) {
			continue
		}
		log.Error().Err(err).Int("entries", len(item.entries)).Msg("log drain: could not send logs to server")
		switch notStored, full := proto.IsLogNotStored(err); {
		case full:
			spool.lose(item.ranges, lostServerFull)
		case notStored:
			spool.lose(item.ranges, lostNotStored)
		case item.marks && errors.Is(err, backoff.ErrPermanent):
			// the logs are not to be written any more
		default:
			spool.lose(item.ranges, lostNotTaken)
		}
	}
}

// sendLogs sends the entries, and again until the server has them, for at most
// connectionRetryTimeout. It does not gate on IsConnected: a call finds out.
func (c *client) sendLogs(ctx context.Context, spool *logSpool, entries []*proto.LogEntry) error {
	req := &proto.LogRequest{LogEntries: entries}
	waits := backoff.NewExponentialBackOff()
	waits.InitialInterval, waits.MaxInterval = minLogRetryWait, maxLogRetryWait
	start := time.Now()
	var internal internalTries
	for {
		// the server times the lines from it, on the agent's clock
		req.Sent = time.Now().UnixMilli()
		_, err := c.client.Log(ctx, req)
		err = internal.limit(classifyRPCErr(ctx, err))
		notStored, _ := proto.IsLogNotStored(err)
		failed := status.Code(err) == codes.Internal
		tired := spool.answered(time.Now(), err == nil, notStored || failed, failed)
		if err == nil || ctx.Err() != nil || errors.Is(err, backoff.ErrPermanent) {
			return err
		}
		wait := waits.NextBackOff()
		if limit := c.connectionRetryTimeout; limit > 0 && time.Since(start)+wait > limit {
			return err
		}
		logRetry("log", err, wait)
		if tired > 0 {
			wait = min(wait, tired)
		}
		spool.pause(ctx, wait)
	}
}

func (c *client) RegisterAgent(ctx context.Context, info rpc.AgentInfo) (int64, error) {
	req := &proto.RegisterAgentRequest{
		Info: &proto.AgentInfo{
			Platform:     info.Platform,
			Backend:      info.Backend,
			Version:      info.Version,
			Capacity:     int32(info.Capacity),
			CustomLabels: info.CustomLabels,
			Lacks:        info.Lacks,
		},
	}

	res, err := c.client.RegisterAgent(ctx, req)
	return res.GetAgentId(), err
}

func (c *client) UnregisterAgent(ctx context.Context) error {
	_, err := c.client.UnregisterAgent(ctx, &proto.Empty{})
	return err
}

func (c *client) ReportHealth(ctx context.Context, sending bool) error {
	req := &proto.ReportHealthRequest{Status: "I am alive!", Sending: sending}

	_, err := retryRPC(ctx, c, "report_health", func() (*proto.Empty, error) {
		if !c.IsConnected() {
			return nil, errNotConnected
		}
		r, err := c.client.ReportHealth(ctx, req)
		return r, classifyRPCErr(ctx, err)
	})
	return err
}
