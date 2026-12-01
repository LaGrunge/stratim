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

package view

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

// ErrNoEvents refuses a wait on a server without events.
var ErrNoEvents = errors.New("events are not available")

var (
	// WaitWatching, when set, is called by a wait that read the pipeline,
	// its condition not met, before it waits for the events; for tests,
	// which then know a change made from now on comes to it as an event.
	WaitWatching atomic.Pointer[func()]
	// WaitResubscribed is called by a wait that subscribes again, after it
	// fell behind the events; for tests.
	WaitResubscribed = func() {}
)

// WaitResult is the answer of a wait that ended: the condition is met, or
// can no longer be.
type WaitResult struct {
	V      int    `json:"v"`
	Met    bool   `json:"met"`
	Reason string `json:"reason"`
	// Until is the condition waited for.
	Until string `json:"until"`
	// StepStatus is, of until=step:<name>, the status the steps of the name
	// ended with; of several that ended differently, the one that matters
	// most (error, failure, timeout, killed, canceled, declined, success,
	// skipped).
	StepStatus string       `json:"step_status,omitempty"`
	Pipeline   PipelineView `json:"pipeline"`
	Summary    string       `json:"summary"`
	// Event is the event after which the wait ended, as the event stream
	// has it; none when the condition was so already.
	Event json.RawMessage `json:"event,omitempty" swaggertype:"object"`
}

// WaitOptions are what a wait waits for, and how long.
type WaitOptions struct {
	Until   events.Until
	Timeout time.Duration
	// Stopping is closed when the server stops: the wait answers from what
	// it read last, without reading the store again.
	Stopping <-chan struct{}
}

// WaitOutcome is how a wait ended.
type WaitOutcome struct {
	// Result is set when the condition is met, or can no longer be.
	Result *WaitResult
	// Summary is the line of the pipeline of a wait that timed out, or that
	// the server stopped; "" for one the server stopped whose access to the
	// repo is not known any more.
	Summary string
	// Trigger is the event after which the pipeline was read last, if any:
	// delivered once the result is.
	Trigger *events.Record
	// ClientGone is set when the context ended first: nothing is answered.
	ClientGone bool
}

// waiter is one wait for a condition of a pipeline.
type waiter struct {
	s      *Service
	access *Access
	repo   *model.Repo
	id     int64
	until  events.Until
}

// Wait waits until a condition of a pipeline the user may read is met, or
// can no longer be, at most the timeout, and no longer than the bot token
// of the access is active.
func (s *Service) Wait(ctx context.Context, a *Access, id int64, o WaitOptions) (*WaitOutcome, error) {
	if s.Hub == nil {
		return nil, ErrNoEvents
	}
	w := &waiter{s: s, access: a, id: id, until: o.Until}
	pipeline, err := a.Store().GetPipeline(id)
	if err != nil {
		return nil, notFoundOr(err)
	}
	if w.repo, err = a.FindRepo(strconv.FormatInt(pipeline.RepoID, 10)); err != nil {
		return nil, err
	}
	timeout := o.Timeout
	if a.bot != nil {
		// a wait ends by the time its bot token expires
		timeout = max(min(timeout, time.Until(time.Unix(a.bot.Expires, 0))), 0)
	}

	// subscribed before the pipeline is read, no change after it is missed
	filter := events.Filter{PipelineID: id, MinSeverity: events.Debug, Types: o.Until.Types()}
	sub, start := s.Hub.Subscribe(filter, events.Cursor{})
	defer func() { sub.Close() }()
	// seen is the newest event id the wait has seen: the reads it shares
	// are of waits that had seen the same, see load
	seen := start.Head

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	// trigger is the event of the batch after which the pipeline was read
	var trigger *events.Record
	for {
		snapshot, err := w.load(seen)
		if err != nil {
			return nil, err
		}
		outcome := w.check(snapshot, trigger)
		if outcome.Done {
			return w.outcome(snapshot, outcome, trigger)
		}

		relevant := o.Until.Watch(snapshot)
		if watching := WaitWatching.Load(); watching != nil {
			(*watching)()
		}
		for changed := false; !changed; {
			select {
			case <-ctx.Done():
				return &WaitOutcome{ClientGone: true}, nil
			case <-o.Stopping:
				// no more reads of the store: it is closed after the requests
				return w.stopping(snapshot), nil
			case <-deadline.C:
				if snapshot, err = w.load(seen); err != nil {
					return nil, err
				}
				return w.outcome(snapshot, w.check(snapshot, nil), nil)
			case <-sub.Wake():
			}
			var batch *events.Record
			for {
				rec, ok, err := sub.TryNext()
				if errors.Is(err, events.ErrTooSlow) {
					// subscribed again before the pipeline is read again
					sub.Close()
					sub, start = s.Hub.Subscribe(filter, events.Cursor{})
					seen = max(seen, start.Head)
					WaitResubscribed()
					batch, changed = nil, true
					break
				}
				if !ok {
					break
				}
				seen = max(seen, rec.Event.ID)
				if relevant(&rec.Event) {
					batch, changed = &rec, true
				}
			}
			if changed {
				trigger = batch
			}
		}
	}
}

// check tells the condition in the pipeline read after the event given, if
// any. A wait for a stalled step is met by the step.stalled it was woken by,
// though the step may have resumed since, or by a step that stalled before.
func (w *waiter) check(p *model.Pipeline, trigger *events.Record) events.Outcome {
	outcome := w.until.Check(p)
	if outcome.Done || w.until.Kind != events.UntilStalled {
		return outcome
	}
	if trigger != nil && trigger.Event.Type == events.StepStalled ||
		w.s.Stalls != nil && w.s.Stalls.Stalled(w.id) {
		return events.Outcome{Done: true, Met: true, Reason: events.ReasonStepStalled}
	}
	return outcome
}

// load reads the pipeline with its workflows and their steps, once for the
// waits for it that read it at the same time and had seen the same events,
// up to the id seen. A wait never takes a read that started before the
// event it was woken by: the store had the change of an event before the
// hub got it, and a read keyed by an older id is one the wait has not seen
// the event of yet, so the event still wakes it. The pipeline is shared: it
// is not changed.
func (w *waiter) load(seen int64) (*model.Pipeline, error) {
	key := strconv.FormatInt(w.id, 10) + "@" + strconv.FormatInt(seen, 10)
	store := w.access.Store()
	v, err, _ := w.s.loads.Do(key, func() (any, error) {
		pipeline, err := store.GetPipeline(w.id)
		if err != nil {
			return nil, notFoundOr(err)
		}
		trees, err := store.WorkflowTrees(pipeline.ID)
		if err != nil {
			return nil, err
		}
		pipeline.Workflows = trees[pipeline.ID]
		return pipeline, nil
	})
	if err != nil {
		return nil, err
	}
	pipeline, ok := v.(*model.Pipeline)
	if !ok {
		return nil, fmt.Errorf("a load of pipeline %d gave %T", w.id, v)
	}
	return pipeline, nil
}

// outcome is the result of the wait if it is done, else the summary of the
// pipeline; ErrNotFound if the user may not read the repo any more.
func (w *waiter) outcome(p *model.Pipeline, outcome events.Outcome, trigger *events.Record) (*WaitOutcome, error) {
	allowed, err := w.access.Allowed(w.repo.ID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrNotFound
	}

	typical, now := w.s.Durations.Typical(w.access.Store(), w.repo, p), time.Now()
	line := summary.Line(p, typical, now)
	if !outcome.Done {
		return &WaitOutcome{Summary: line}, nil
	}
	result := &WaitResult{
		V:          events.SchemaVersion,
		Met:        outcome.Met,
		Reason:     outcome.Reason,
		Until:      w.until.String(),
		StepStatus: string(outcome.StepStatus),
		Pipeline:   newPipelineView(w.repo, p, w.s.links(w.repo), typical, now),
		Summary:    line,
	}
	if trigger != nil {
		result.Event = json.RawMessage(trigger.Data)
	}
	return &WaitOutcome{Result: result, Trigger: trigger}, nil
}

// stopping is the outcome of a wait the server stops, from the pipeline as
// it was last read, without reading the store: with its summary if the
// user may still read the repo as last looked up.
func (w *waiter) stopping(p *model.Pipeline) *WaitOutcome {
	if !w.access.CachedAllowed(w.repo.ID) {
		return &WaitOutcome{}
	}
	typical, _ := w.s.Durations.Cached(w.repo, p)
	return &WaitOutcome{Summary: summary.Line(p, typical, time.Now())}
}
