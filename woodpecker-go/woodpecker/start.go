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

package woodpecker

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

// againAfter are the waits before a request whose answer was lost is sent again.
var againAfter = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// startLimit is how long the answer to a start is waited for, before it counts as
// lost. With the defaults of the server the longest start takes about 2 min 45 s:
// three reads of the config of 30 s and the waits between them, 60 s of evaluating
// jsonnet and 10 s for the other repos of a checkout. One that takes longer is safe
// too: sent again, the request waits for the first one.
var startLimit = 3 * time.Minute

// readLimit is that of a read, see ReadsAgain.
var readLimit = 30 * time.Second

var errNothingStarted = errors.New("nothing was started: no workflow would run")

// StartUnknownError is a start whose answer was lost each time it was sent: the
// pipeline may be there, or not.
type StartUnknownError struct {
	// IdempotencyKey is the key it was sent with: sent again with it, it makes no
	// second pipeline.
	IdempotencyKey string
	// Err is the last failure.
	Err error
}

func (e *StartUnknownError) Error() string {
	return fmt.Sprintf("it is not known whether the pipeline started: %s", e.Err)
}

func (e *StartUnknownError) Unwrap() error { return e.Err }

// start makes the request that starts a pipeline: it is sent with an idempotency key,
// one of its own if key is empty, and again with the same one while the answer is lost.
func (c *client) start(rawURL, key string, in, out any) error {
	if key == "" {
		key = rand.Text()
	}
	unknown, err := c.again(startLimit, func(ctx context.Context) (lostAnswer, error) {
		return c.once(ctx, rawURL, http.MethodPost, key, in, out)
	})
	if unknown {
		return &StartUnknownError{IdempotencyKey: key, Err: err}
	}
	return err
}

// again sends a request until its answer is not lost, at most as often as againAfter has
// waits, each for limit. Of an error it tells whether one of them may have been done.
func (c *client) again(limit time.Duration, once func(context.Context) (lostAnswer, error)) (mayBeDone bool, err error) {
	for try := 0; ; try++ {
		ctx, cancel := context.WithTimeoutCause(c.ctx, limit, fmt.Errorf("no answer within %s", limit))
		lost, err := once(ctx)
		if err != nil && ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		cancel()
		if err == nil {
			return false, nil
		}
		mayBeDone = mayBeDone || lost.mayBeDone
		if lost.again && try < len(againAfter) && lost.notBefore <= againAfter[try] {
			select {
			case <-time.After(againAfter[try]):
				continue
			case <-c.ctx.Done():
				err = context.Cause(c.ctx)
			}
		}
		return mayBeDone, err
	}
}

// lostAnswer is what a failure tells of the request.
type lostAnswer struct {
	// again is whether it is worth sending again, notBefore how long the server asks to
	// wait with that.
	again     bool
	notBefore time.Duration
	// mayBeDone is whether the server may have done what it asks.
	mayBeDone bool
}

// once sends the request, with the idempotency key unless that is empty, and reads its
// answer into out.
func (c *client) once(ctx context.Context, rawURL, method, key string, in, out any) (lostAnswer, error) {
	var sent atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { sent.Store(true) }})
	req, err := newRequest(ctx, rawURL, method, in)
	if err != nil {
		return lostAnswer{}, err
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := c.client.Do(req)
	switch {
	case err != nil && resp != nil: // a redirect that is not followed
		return lostAnswer{}, err
	case err != nil:
		_, untrusted := errors.AsType[*tls.CertificateVerificationError](err)
		known := req.URL.Scheme == "http" || req.URL.Scheme == "https"
		return lostAnswer{again: known && !untrusted, mayBeDone: sent.Load()}, err
	}
	defer resp.Body.Close()
	if err := answerError(resp); err != nil {
		lost := lostAnswer{notBefore: err.RetryAfter}
		switch err.StatusCode {
		case http.StatusRequestTimeout, http.StatusBadGateway, http.StatusGatewayTimeout:
			lost.again, lost.mayBeDone = true, true
		case http.StatusServiceUnavailable:
			// of a proxy; the server itself tells so of a request that made nothing
			lost.again = true
		}
		return lost, err
	}
	if resp.StatusCode == http.StatusNoContent {
		return lostAnswer{}, errNothingStarted
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return lostAnswer{again: true, mayBeDone: true}, err
	}
	return lostAnswer{}, nil
}
