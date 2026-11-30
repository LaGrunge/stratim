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

package engine

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"
)

// minKickGap is the least time between two reconciliations the queue
// started: a burst of pipelines is one reconciliation, and the provider's
// API is not asked more than once a second.
const minKickGap = time.Second

// kickSettle is how long a reconciliation the queue started waits at
// least: the server tells of a pipeline before its workflows are queued.
const kickSettle = 300 * time.Millisecond

// Kicks wake the autoscaler up: Kick asks for a reconciliation now. Kicks
// that come while one is due are one.
type Kicks struct {
	c chan struct{}
}

// NewKicks returns kicks no one has asked for yet.
func NewKicks() *Kicks {
	return &Kicks{c: make(chan struct{}, 1)}
}

// Kick asks for a reconciliation; it never waits.
func (k *Kicks) Kick() {
	select {
	case k.c <- struct{}{}:
	default: // one is due already
	}
}

// Run reconciles the pool every interval, and kickSettle after kicks ask
// for it, until ctx is done. A reconciliation the queue started follows the
// one before by minKickGap at least.
func (a *Autoscaler) Run(ctx context.Context, every time.Duration, kicks *Kicks) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var last time.Time
	for {
		trigger := TriggerTimer
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-kicks.c:
			trigger = TriggerQueue
			if wait := max(minKickGap-time.Since(last), kickSettle); wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
		}
		last = time.Now()
		a.reconcileFor(ctx, trigger)
	}
}

// reconcileFor reconciles once, for the trigger given, and counts it.
func (a *Autoscaler) reconcileFor(ctx context.Context, trigger string) {
	start := time.Now()
	err := a.Reconcile(ctx)
	reconcileSeconds.WithLabelValues(a.poolID()).Observe(time.Since(start).Seconds())
	result := "ok"
	if err != nil {
		result = "error"
		log.Error().Err(err).Str("trigger", trigger).Msg("reconciliation failed")
	}
	reconciles.WithLabelValues(a.poolID(), trigger, result).Inc()
}
