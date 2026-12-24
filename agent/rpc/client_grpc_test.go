// Copyright 2026 Woodpecker Authors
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
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

func TestSetConnectionRetryTimeout(t *testing.T) {
	tc := []struct {
		name    string
		timeout time.Duration
	}{
		{"finite", 5 * time.Minute},
		{"zero means infinite", 0},
	}

	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			cl := &client{}
			SetConnectionRetryTimeout(c.timeout)(cl)
			assert.Equal(t, c.timeout, cl.connectionRetryTimeout)
		})
	}
}

func TestIsConnected(t *testing.T) {
	cl := &client{conn: newTestConn(t)}
	defer cl.conn.Close()

	t.Run("idle connection reports connected", func(t *testing.T) {
		assert.True(t, cl.IsConnected())
	})

	t.Run("closed connection reports not connected", func(t *testing.T) {
		assert.NoError(t, cl.conn.Close())
		assert.False(t, cl.IsConnected())
	})
}

func TestClassifyRPCErrUnauthenticatedIsRetryable(t *testing.T) {
	t.Parallel()

	err := status.Error(codes.Unauthenticated, "expired token")
	classified := classifyRPCErr(t.Context(), err)

	assert.Equal(t, codes.Unauthenticated, status.Code(classified))
	assert.False(t, errors.Is(classified, backoff.ErrPermanent))
}

// Lines that the server cannot store are not sent again.
func TestClassifyRPCErrInternal(t *testing.T) {
	t.Parallel()

	assert.NotErrorIs(t, classifyRPCErr(t.Context(), status.Error(codes.Internal, "internal error")), backoff.ErrPermanent)
	assert.ErrorIs(t, classifyRPCErr(t.Context(), proto.LogNotStoredStatus(codes.Internal, "no", false)), backoff.ErrPermanent)
}

// An attempt that is over is told apart, and the call not tried again.
func TestClassifyRPCErrAttemptOver(t *testing.T) {
	t.Parallel()

	classified := classifyRPCErr(t.Context(), proto.AttemptOverStatus("over"))
	assert.ErrorIs(t, classified, rpc.ErrAttemptOver)
	assert.ErrorIs(t, classified, backoff.ErrPermanent)
	assert.NotErrorIs(t, classifyRPCErr(t.Context(), status.Error(codes.NotFound, "else")), rpc.ErrAttemptOver)
}

func TestRetryRPCUnauthenticatedHonorsFiniteTimeout(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	c := &client{connectionRetryTimeout: time.Nanosecond}
	var attempts int

	_, err := retryRPC(ctx, c, "test", func() (struct{}, error) {
		attempts++
		return struct{}{}, classifyRPCErr(ctx, status.Error(codes.Unauthenticated, "expired token"))
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, backoff.ErrMaxElapsedTime)
	assert.Equal(t, 1, attempts)
}

func TestRetryRPCUnauthenticatedRetriesUntilContextCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	c := &client{connectionRetryTimeout: 0}
	var attempts int

	_, err := retryRPC(ctx, c, "test", func() (struct{}, error) {
		attempts++
		if attempts == 3 {
			cancel(nil)
		}
		return struct{}{}, classifyRPCErr(ctx, status.Error(codes.Unauthenticated, "expired token"))
	})

	require.NoError(t, err)
	assert.Equal(t, 3, attempts)
}

// waitClient answers Wait as wait does.
type waitClient struct {
	proto.WoodpeckerClient

	wait func(ctx context.Context, attempt int) (*proto.WaitResponse, error)

	attempts int
}

func (w *waitClient) Wait(ctx context.Context, _ *proto.WaitRequest, _ ...grpc.CallOption) (*proto.WaitResponse, error) {
	w.attempts++
	return w.wait(ctx, w.attempts)
}

// The server goes away, as on a deploy, while the agent waits on a workflow
// running longer than the agent waits for a server it lost: the time the
// server held the call is no time without it, so the agent asks again, and
// the workflow goes on.
func TestWaitHeldLongerThanTheRetryTimeoutIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &waitClient{wait: func(_ context.Context, attempt int) (*proto.WaitResponse, error) {
			switch attempt {
			case 1, 5: // held, then the server restarts; twice
				time.Sleep(69 * time.Minute)
				return nil, status.Error(codes.Unavailable, "server is shutting down")
			case 2, 3, 4, 6:
				return nil, status.Error(codes.Unavailable, "connection refused")
			default:
				return &proto.WaitResponse{}, nil
			}
		}}
		c := &client{client: server, conn: newTestConn(t), connectionRetryTimeout: DefaultConnectionRetryTimeout}
		defer c.conn.Close()

		canceled, err := c.Wait(t.Context(), "1", 1)

		require.NoError(t, err)
		assert.False(t, canceled)
		assert.Equal(t, 7, server.attempts)
	})
}

// The agent still gives up on a server away for longer than the timeout,
// counted from when it lost it.
func TestWaitGivesUpOnAServerAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const held = 69 * time.Minute
		server := &waitClient{wait: func(_ context.Context, attempt int) (*proto.WaitResponse, error) {
			if attempt == 1 {
				time.Sleep(held)
			}
			return nil, status.Error(codes.Unavailable, "connection refused")
		}}
		c := &client{client: server, conn: newTestConn(t), connectionRetryTimeout: DefaultConnectionRetryTimeout}
		defer c.conn.Close()
		started := time.Now()

		_, err := c.Wait(t.Context(), "1", 1)

		require.ErrorIs(t, err, backoff.ErrMaxElapsedTime)
		away := time.Since(started) - held
		assert.LessOrEqual(t, away, DefaultConnectionRetryTimeout)
		assert.Greater(t, away, DefaultConnectionRetryTimeout-time.Minute)
	})
}

// A timeout shorter than the call was held leaves its whole time to find the
// server again.
func TestWaitHeldLongerThanAShortRetryTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &waitClient{wait: func(_ context.Context, attempt int) (*proto.WaitResponse, error) {
			if attempt == 1 {
				time.Sleep(12 * time.Second)
			}
			if attempt < 5 {
				return nil, status.Error(codes.Unavailable, "server is shutting down")
			}
			return &proto.WaitResponse{Canceled: true}, nil
		}}
		c := &client{client: server, conn: newTestConn(t), connectionRetryTimeout: 10 * time.Second}
		defer c.conn.Close()

		canceled, err := c.Wait(t.Context(), "1", 1)

		require.NoError(t, err)
		assert.True(t, canceled)
	})
}

// A call that is no long poll has one timeout for all its attempts, however
// long each hangs.
func TestRetryRPCSlowAttemptsShareTheTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &client{connectionRetryTimeout: DefaultConnectionRetryTimeout}
		started := time.Now()

		_, err := retryRPC(t.Context(), c, "done", func() (struct{}, error) {
			time.Sleep(time.Minute)
			return struct{}{}, status.Error(codes.Unavailable, "the store is unavailable")
		})

		require.ErrorIs(t, err, backoff.ErrMaxElapsedTime)
		assert.Less(t, time.Since(started), DefaultConnectionRetryTimeout+2*time.Minute)
	})
}

// internalClient answers that something in the server failed, the first times.
type internalClient struct {
	proto.WoodpeckerClient
	failures, calls int
}

func (c *internalClient) answer() (*proto.Empty, error) {
	if c.calls++; c.calls <= c.failures {
		return nil, status.Error(codes.Internal, "internal error")
	}
	return new(proto.Empty), nil
}

func (c *internalClient) Done(context.Context, *proto.DoneRequest, ...grpc.CallOption) (*proto.Empty, error) {
	return c.answer()
}

func (c *internalClient) Update(context.Context, *proto.UpdateRequest, ...grpc.CallOption) (*proto.Empty, error) {
	return c.answer()
}

func (c *internalClient) Log(context.Context, *proto.LogRequest, ...grpc.CallOption) (*proto.Empty, error) {
	return c.answer()
}

func (c *internalClient) Wait(context.Context, *proto.WaitRequest, ...grpc.CallOption) (*proto.WaitResponse, error) {
	_, err := c.answer()
	return new(proto.WaitResponse), err
}

// A call that something in the server failed is made again after a pause, so that
// what it reports is not lost, but not for ever.
func TestInternalErrorsAreTriedAgain(t *testing.T) {
	for name, call := range map[string]func(ctx context.Context, c *client) error{
		"done":   func(ctx context.Context, c *client) error { return c.Done(ctx, "1", 1, rpc.WorkflowState{}) },
		"update": func(ctx context.Context, c *client) error { return c.Update(ctx, "1", 1, rpc.StepState{}) },
		"log": func(ctx context.Context, c *client) error {
			return c.sendLogs(ctx, newLogSpool(t.TempDir(), 0), []*proto.LogEntry{{Line: 1}})
		},
		"wait": func(ctx context.Context, c *client) error {
			_, err := c.Wait(ctx, "1", 1)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := &internalClient{failures: 3}
				// no limit for a server that is away
				c := &client{client: server, conn: newTestConn(t)}
				defer c.conn.Close()
				require.NoError(t, call(t.Context(), c))
				assert.Equal(t, 4, server.calls)

				*server = internalClient{failures: 1 << 30}
				started := time.Now()
				err := call(t.Context(), c)
				assert.Equal(t, codes.Internal, status.Code(err), "%v", err)
				assert.Equal(t, maxInternalTries, server.calls)
				assert.Greater(t, time.Since(started), 15*time.Second)
				assert.Less(t, time.Since(started), 3*time.Minute)
			})
		})
	}
}

// heldClient holds each Wait for a while, and then something in the server fails, the
// first times.
type heldClient struct {
	internalClient
}

func (c *heldClient) Wait(ctx context.Context, in *proto.WaitRequest, opts ...grpc.CallOption) (*proto.WaitResponse, error) {
	time.Sleep(heldCall)
	return c.internalClient.Wait(ctx, in, opts...)
}

// A Wait lasts as long as its workflow: failures of the server that are far between
// do not add up to an end of it.
func TestInternalErrorsOfALongPollDoNotAddUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &heldClient{internalClient{failures: 3 * maxInternalTries}}
		c := &client{client: server, conn: newTestConn(t), connectionRetryTimeout: DefaultConnectionRetryTimeout}
		defer c.conn.Close()
		_, err := c.Wait(t.Context(), "1", 1)
		require.NoError(t, err)
		assert.Equal(t, 3*maxInternalTries+1, server.calls)
	})
}

type logRecorderClient struct {
	proto.WoodpeckerClient

	mu      sync.Mutex
	batches [][]*proto.LogEntry
}

func (l *logRecorderClient) Log(_ context.Context, in *proto.LogRequest, _ ...grpc.CallOption) (*proto.Empty, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.batches = append(l.batches, in.GetLogEntries())
	return &proto.Empty{}, nil
}

// sent returns the number of Log calls and the total number of entries sent.
func (l *logRecorderClient) sent() (batches, entries int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range l.batches {
		entries += len(b)
	}
	return len(l.batches), entries
}

func TestProcessLogsFlushesContinuousStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)

		recorder := &logRecorderClient{}
		c := &client{
			client: recorder,
			logs:   make(chan *proto.LogEntry, 10),
		}
		go c.processLogs(ctx)

		// Emit a small log line more often than maxLogFlushPeriod, so the stream
		// never goes quiet long enough for an idle timeout to fire.
		const interval = maxLogFlushPeriod / 4
		const total = 20 // 5 * maxLogFlushPeriod of continuous output
		for i := range total {
			c.EnqueueLog(&rpc.LogEntry{StepUUID: "step", Line: i, Data: []byte("line")})
			time.Sleep(interval)
			synctest.Wait()
		}

		// While output is still streaming, logs must have been flushed
		// periodically instead of being held back until the stream goes quiet.
		batches, entries := recorder.sent()
		assert.GreaterOrEqual(t, batches, 4)
		assert.Greater(t, entries, total-4)

		// Once the stream is idle everything must be delivered.
		time.Sleep(maxLogFlushPeriod)
		synctest.Wait()
		_, entries = recorder.sent()
		assert.Equal(t, total, entries)

		cancel(nil)
		synctest.Wait()
	})
}

// The finalizers' end goes as how long it still lasts, by the agent's own
// clock: however far it is from the server's, the server gets the same.
func TestFinalizeLeft(t *testing.T) {
	serverNow := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	for _, skew := range []time.Duration{0, 3 * time.Hour, -3 * time.Hour} {
		agentNow := serverNow.Add(skew)
		assert.Equal(t, int64(90_000), finalizeLeft(agentNow.Add(90*time.Second), agentNow), "skew %s", skew)
	}
	now := time.Now()
	assert.Equal(t, int64(-5_000), finalizeLeft(now.Add(-5*time.Second), now), "ended: negative")
}

// The end of a step sends the log lines queued before it, so the server has
// the whole log of a step once it learns the step exited.
func TestFlushLogsSendsWhatIsQueued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)

		recorder := &logRecorderClient{}
		c := &client{
			client:  recorder,
			logs:    make(chan *proto.LogEntry, 10),
			flushes: make(chan *logFlush),
		}
		go c.processLogs(ctx)

		for i := range 5 {
			c.EnqueueLog(&rpc.LogEntry{StepUUID: "step", Line: i, Data: []byte("line")})
		}
		start := time.Now()
		c.flushLogs(t.Context(), "w", 1)
		_, entries := recorder.sent()
		assert.Equal(t, 5, entries, "sent before the flush returns")
		assert.Less(t, time.Since(start), maxLogFlushPeriod, "without waiting for the next periodic flush")

		cancel(nil)
		synctest.Wait()
	})
}

// A flush gives up after maxLogFlushWait when nothing sends the logs.
func TestFlushLogsIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &client{logs: make(chan *proto.LogEntry, 10), flushes: make(chan *logFlush)}
		start := time.Now()
		c.flushLogs(t.Context(), "w", 1)
		assert.Equal(t, maxLogFlushWait, time.Since(start))
	})
}

type updateRecorderClient struct {
	proto.WoodpeckerClient
	state *proto.StepState
}

func (u *updateRecorderClient) Update(_ context.Context, in *proto.UpdateRequest, _ ...grpc.CallOption) (*proto.Empty, error) {
	u.state = in.GetState()
	return &proto.Empty{}, nil
}

func TestUpdateSendsWhatABackendTells(t *testing.T) {
	server := &updateRecorderClient{}
	c := &client{client: server, conn: newTestConn(t), connectionRetryTimeout: DefaultConnectionRetryTimeout}
	require.NoError(t, c.Update(t.Context(), "1", 2, rpc.StepState{StepUUID: "clone", Exited: true, BuiltCommit: "abc", ImageDigest: "sha256:abc"}))
	assert.Equal(t, "abc", server.state.GetBuiltCommit())
	assert.Equal(t, "sha256:abc", server.state.GetImageDigest())
}
