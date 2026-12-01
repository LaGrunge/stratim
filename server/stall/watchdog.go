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

// Package stall watches the steps that run for silence: a step that wrote
// nothing to its log for longer than its stall_after is told stalled with a
// step.stalled event, and resumed with a step.resumed one once it writes
// again. A step that hangs, a deadlocked test or a command waiting for input,
// is seen long before its timeout ends it.
package stall

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// DefaultAfter is how long a step may be silent by default.
	DefaultAfter = 30 * time.Minute
	// DefaultTick is how often the steps are looked at: a step is told
	// stalled at most that late.
	DefaultTick = 5 * time.Second
	// Every recheckStalled a stalled step is read from the store again, to
	// forget one that ended without a snapshot telling it.
	recheckStalled = 5 * time.Minute
)

// eventsTotal counts the events of the watchdog, by type.
var eventsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: "woodpecker",
	Name:      "step_stall_events_total",
	Help:      "Steps told stalled or resumed, by the type of the event: step.stalled or step.resumed.",
}, []string{"type"})

// Appender takes the events of the watchdog: the hub of the events.
type Appender interface {
	Append(events ...events.Event)
}

// Steps loads a step, to tell whether it still runs before it is told
// stalled.
type Steps interface {
	StepLoad(pipelineID, stepID int64) (*model.Step, error)
}

// Options configure a watchdog; zero fields take the defaults.
type Options struct {
	// After is how long a step whose stall_after is not set may be silent;
	// negative is forever: only steps with their own are watched.
	After time.Duration
	// Tick is how often the steps are looked at.
	Tick time.Duration
	// Now is the clock, time.Now by default.
	Now func() time.Time
}

// watched is a step that runs.
type watched struct {
	// step is the event of the step, as step.started has it.
	step  events.Event
	after time.Duration
	// last is when it last wrote to its log, or was first seen running.
	last time.Time
	// stalled is set once it was told stalled, and checked is when it was
	// last read from the store since.
	stalled bool
	checked time.Time
}

// Watchdog watches the steps that run for silence. It takes the pipeline
// snapshots the scheduler publishes, to know the steps that run, and the
// output of the steps, and appends its events to the hub.
type Watchdog struct {
	hub   Appender
	steps Steps
	after time.Duration
	tick  time.Duration
	now   func() time.Time

	mu sync.Mutex
	// byStep are the steps watched, by id; byPipeline the same by pipeline.
	byStep     map[int64]*watched
	byPipeline map[int64]map[int64]*watched
}

// New makes a watchdog; Start starts looking at the steps.
func New(hub Appender, steps Steps, o Options) *Watchdog {
	if o.After == 0 {
		o.After = DefaultAfter
	}
	if o.Tick <= 0 {
		o.Tick = DefaultTick
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Watchdog{
		hub: hub, steps: steps, after: o.After, tick: o.Tick, now: o.Now,
		byStep: make(map[int64]*watched), byPipeline: make(map[int64]map[int64]*watched),
	}
}

// Start looks at the steps every tick until the context ends.
func (w *Watchdog) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(w.tick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.Check()
			}
		}
	}()
}

// afterOf is how long the step may be silent; 0 is forever.
func (w *Watchdog) afterOf(s *model.Step) time.Duration {
	switch {
	case s.StallAfter == model.StallNever || s.Type == model.StepTypeService:
		return 0
	case s.StallAfter > 0:
		return time.Duration(s.StallAfter) * time.Second
	case w.after > 0:
		return w.after
	default:
		return 0
	}
}

// Observe takes a snapshot of a pipeline: the steps that run are watched
// from now, the ones that ended no longer. It never blocks.
func (w *Watchdog) Observe(repo *model.Repo, p *model.Pipeline) {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()

	if p.Status.IsDone() {
		for id := range w.byPipeline[p.ID] {
			delete(w.byStep, id)
		}
		delete(w.byPipeline, p.ID)
		return
	}
	for _, wf := range p.Workflows {
		for _, s := range wf.Children {
			if s.State != model.StatusRunning || wf.State.IsDone() {
				w.forget(p.ID, s.ID)
				continue
			}
			if _, ok := w.byStep[s.ID]; ok {
				continue
			}
			after := w.afterOf(s)
			if after <= 0 {
				continue
			}
			x := &watched{step: events.StepOf(repo, p, wf, s, now), after: after, last: now}
			w.byStep[s.ID] = x
			if w.byPipeline[p.ID] == nil {
				w.byPipeline[p.ID] = make(map[int64]*watched)
			}
			w.byPipeline[p.ID][s.ID] = x
		}
	}
}

// forget stops watching a step. The caller holds mu.
func (w *Watchdog) forget(pipelineID, stepID int64) {
	if _, ok := w.byStep[stepID]; !ok {
		return
	}
	delete(w.byStep, stepID)
	delete(w.byPipeline[pipelineID], stepID)
	if len(w.byPipeline[pipelineID]) == 0 {
		delete(w.byPipeline, pipelineID)
	}
}

// Output tells that the step wrote to its log at the time given. A step
// that was stalled is told resumed.
func (w *Watchdog) Output(stepID int64, at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	x, ok := w.byStep[stepID]
	if !ok || at.Before(x.last) {
		return
	}
	if x.stalled {
		x.stalled = false
		w.append(events.Resumed(&x.step, at.Sub(x.last), at))
	}
	x.last = at
}

// Stalled tells whether a step of the pipeline is stalled now.
func (w *Watchdog) Stalled(pipelineID int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, x := range w.byPipeline[pipelineID] {
		if x.stalled {
			return true
		}
	}
	return false
}

// Watching is how many steps are watched.
func (w *Watchdog) Watching() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.byStep)
}

// candidate is a step to read from the store before it is told stalled, or
// forgotten.
type candidate struct {
	x                  *watched
	pipelineID, stepID int64
	last               time.Time
}

// Check looks at the steps once: the ones silent for longer than they may be
// are told stalled, once the store tells they still run. Start calls it
// every tick.
func (w *Watchdog) Check() {
	now := w.now()
	var due []candidate
	w.mu.Lock()
	for id, x := range w.byStep {
		switch {
		case !x.stalled && now.Sub(x.last) >= x.after,
			x.stalled && now.Sub(x.checked) >= recheckStalled:
			due = append(due, candidate{x: x, pipelineID: x.step.PipelineID, stepID: id, last: x.last})
		}
	}
	w.mu.Unlock()

	for _, c := range due {
		// read without the lock: output may come meanwhile
		step, err := w.steps.StepLoad(c.pipelineID, c.stepID)
		if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			// tried again on the next tick
			log.Debug().Err(err).Int64("step", c.stepID).Msg("stall: cannot load a silent step")
			continue
		}
		running := err == nil && step.State == model.StatusRunning

		w.mu.Lock()
		switch {
		case w.byStep[c.stepID] != c.x:
			// forgotten meanwhile
		case !running:
			w.forget(c.pipelineID, c.stepID)
		case c.x.stalled:
			c.x.checked = now
		case c.x.last.Equal(c.last):
			// no output meanwhile
			c.x.stalled, c.x.checked = true, now
			w.append(events.Stalled(&c.x.step, now.Sub(c.x.last), now))
		}
		w.mu.Unlock()
	}
}

// append appends an event. The caller holds mu, so the events of a step
// keep their order.
func (w *Watchdog) append(e events.Event) {
	eventsTotal.WithLabelValues(string(e.Type)).Inc()
	w.hub.Append(e)
}
