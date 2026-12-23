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
	"go.woodpecker-ci.org/woodpecker/v3/server/restarts"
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

// The reasons of a wait that is not done.
const (
	// WaitTimeout is a wait whose timeout passed first.
	WaitTimeout = "timeout"
	// WaitStopping is a wait the server stopped: ask again, of another
	// server or of this one once it is back.
	WaitStopping = "server_stopping"
)

// WaitResult is the answer of a wait: done when the condition is met, or
// can no longer be; else the timeout passed first or the server stops.
type WaitResult struct {
	V int `json:"v"`
	// Done tells the wait is over: the condition is met, or can no longer
	// be. A wait not done may be asked again.
	Done bool `json:"done"`
	// Met tells the condition is met.
	Met bool `json:"met"`
	// Reason is why the wait ended: of one done, what met the condition or
	// made it impossible, such as pipeline_finished or step_failed; of one not
	// done, timeout or server_stopping. See /api/v2/meta.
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
	Event *events.Event `json:"event,omitempty"`
	// ReadAt is when the read of the pipeline the result tells started, on
	// the clock of the events: what the store had then, it has.
	ReadAt time.Time `json:"-"`
} //	@name	WaitResult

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
	// Result is the answer, unless the client is gone.
	Result *WaitResult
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
	// readAt is when the read of the pipeline loaded last started, and
	// restarted how its workflows that did not pass stood then
	readAt    time.Time
	restarted map[int64]restarts.State
}

// read is a read of a pipeline, and when it started.
type read struct {
	pipeline  *model.Pipeline
	restarted map[int64]restarts.State
	at        time.Time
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
	timeout := a.waitTimeout(o.Timeout)

	// subscribed before the pipeline is read, no change after it is missed
	filter := events.Filter{PipelineID: id, MinSeverity: events.Debug, Types: o.Until.Types()}
	if o.Until.Kind == events.UntilFailed && len(pipeline.ReusedWorkflows) > 0 {
		// a workflow it took over fails in its own pipeline
		filter.PipelineID, filter.RepoIDs = 0, []int64{pipeline.RepoID}
	}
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
				return w.stopping(snapshot)
			case <-deadline.C:
				if snapshot, err = w.load(seen); err != nil {
					return nil, err
				}
				outcome := w.check(snapshot, nil)
				if !outcome.Done {
					outcome.Reason = WaitTimeout
				}
				return w.outcome(snapshot, outcome, nil)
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

// waitTimeout is the timeout of a wait, at most until the bot token of the
// access expires.
func (a *Access) waitTimeout(timeout time.Duration) time.Duration {
	if a.bot == nil {
		return timeout
	}
	return max(min(timeout, time.Until(time.Unix(a.bot.Expires, 0))), 0)
}

// check tells the condition in the pipeline read after the event given, if
// any, with what the pipeline does not show of itself.
func (w *waiter) check(p *model.Pipeline, trigger *events.Record) events.Outcome {
	signals := events.Signals{Restarted: w.restarted[p.ID].In}
	if w.until.Kind == events.UntilStalled {
		signals.Stalled = trigger != nil && trigger.Event.Type == events.StepStalled ||
			w.s.Stalls != nil && w.s.Stalls.Stalled(w.id)
	}
	return w.until.Check(p, signals)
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
		// on the clock of the events, that of the ends of pipelines
		at := w.s.Hub.Now()
		pipeline, err := store.GetPipeline(w.id)
		if err != nil {
			return nil, notFoundOr(err)
		}
		trees, err := store.WorkflowTrees(pipeline.ID)
		if err != nil {
			return nil, err
		}
		pipeline.Workflows = trees[pipeline.ID]
		restarted := restartsOf(store, pipeline)
		if st, ok := restarted[pipeline.ID]; ok {
			pipeline.ReusedWorkflows = st.Reused
		}
		return read{pipeline: pipeline, restarted: restarted, at: at}, nil
	})
	if err != nil {
		return nil, err
	}
	r, ok := v.(read)
	if !ok {
		return nil, fmt.Errorf("a load of pipeline %d gave %T", w.id, v)
	}
	w.readAt, w.restarted = r.at, r.restarted
	return r.pipeline, nil
}

// outcome is the result of the wait, done or not; ErrNotFound if the user
// may not read the repo any more.
func (w *waiter) outcome(p *model.Pipeline, outcome events.Outcome, trigger *events.Record) (*WaitOutcome, error) {
	allowed, err := w.access.Allowed(w.repo.ID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrNotFound
	}

	typical := w.s.Durations.Typical(w.access.Store(), w.repo, p)
	result := w.result(p, outcome, typical, w.s.links(w.repo))
	if trigger != nil && outcome.Done {
		var e events.Event
		if err := json.Unmarshal(trigger.Data, &e); err != nil {
			return nil, fmt.Errorf("decode the event of a wait: %w", err)
		}
		result.Event = &e
	}
	if !outcome.Done {
		trigger = nil
	}
	return &WaitOutcome{Result: result, Trigger: trigger}, nil
}

// result is the answer of the wait of the pipeline, with the links given.
func (w *waiter) result(p *model.Pipeline, outcome events.Outcome, typical time.Duration, l repoLinks) *WaitResult {
	now := time.Now()
	return &WaitResult{
		V:          events.SchemaVersion,
		Done:       outcome.Done,
		Met:        outcome.Met,
		Reason:     outcome.Reason,
		Until:      w.until.String(),
		StepStatus: string(outcome.StepStatus),
		Pipeline:   newPipelineView(w.repo, p, pipelineInputs{links: l, typical: typical, now: now, causes: noCauses, restarts: w.restarted}),
		Summary:    summary.Line(p, typical, now),
		ReadAt:     w.readAt,
	}
}

// stopping is the outcome of a wait the server stops, from the pipeline as
// it was last read, without reading the store, if the user may still read
// the repo as last looked up; else a Stopping error.
func (w *waiter) stopping(p *model.Pipeline) (*WaitOutcome, error) {
	if !w.access.CachedAllowed(w.repo.ID) {
		return nil, Errorf(Stopping, "the server stops")
	}
	typical, _ := w.s.Durations.Cached(w.repo, p)
	// without the links of the forge: finding the forge may read the store
	l := repoLinks{host: w.s.Host, old: w.s.OldUI != nil && w.s.OldUI()}
	return &WaitOutcome{Result: w.result(p, events.Outcome{Reason: WaitStopping}, typical, l)}, nil
}
