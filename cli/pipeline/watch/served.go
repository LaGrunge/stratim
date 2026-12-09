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

package watch

import (
	"errors"
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// servedRetryBudget bounds the failures in a row of a watch the server has
// served: a deploy closes the listener, then the proxy answers 502 and a
// bare 404 while the server is recreated, then 502 while it starts, about
// two minutes in all.
const servedRetryBudget = 4 * time.Minute

// servedTracker tells whether API v2 served a watch, and since when the
// stream and the checks fail in a row. Before an answer of API v2, a bare
// 404 is a server without the API and failures are counted in attempts;
// after one, a bare 404 is a proxy whose server is recreated and failures
// are bounded by their time. It is safe for concurrent use.
type servedTracker struct {
	// budget bounds the failures in a row once served.
	budget time.Duration

	mu     sync.Mutex
	served bool
	// failingSince is the first of the failures in a row; zero when the
	// last answer was a success.
	failingSince time.Time
}

// newServedTracker tracks a watch the server has not served yet, with the
// budget of failures in a row once served; 0 is servedRetryBudget.
func newServedTracker(budget time.Duration) *servedTracker {
	if budget <= 0 {
		budget = servedRetryBudget
	}
	return &servedTracker{budget: budget}
}

// mark takes a success of an endpoint of API v2: a frame of the stream, a
// check, or a lookup of the pipelines. It ends the failures in a row.
func (s *servedTracker) mark() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.served = true
	s.failingSince = time.Time{}
}

// isServed tells whether an endpoint of API v2 answered.
func (s *servedTracker) isServed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.served
}

// retryable tells whether an error of the stream, a check or a lookup may
// go away on its own, as woodpecker.RetryableStatus tells for the status
// of an answer without an error of API v2.
func (s *servedTracker) retryable(err error) bool {
	if _, ok := errors.AsType[*woodpecker.EventsGaveUpError](err); ok {
		return false
	}
	if clientErr, ok := errors.AsType[*woodpecker.ClientError](err); ok && clientErr.Code == "" {
		return woodpecker.RetryableStatus(clientErr.StatusCode, false, s.isServed())
	}
	return woodpecker.IsRetryableEventsError(err)
}

// giveUp takes a failure, the failures-th in a row of the stream or of the
// checks, and tells whether to give up: before the server served the watch
// after maxAttempts, after it once the failures in a row last the budget.
func (s *servedTracker) giveUp(failures, maxAttempts int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.failingSince.IsZero() {
		s.failingSince = now
	}
	if !s.served {
		return failures >= maxAttempts
	}
	return now.Sub(s.failingSince) >= s.budget
}
