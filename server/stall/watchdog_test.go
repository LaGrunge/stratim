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

package stall

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// clock is a clock the test moves.
type clock struct{ now time.Time }

func newClock() *clock { return &clock{now: time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time      { return c.now }
func (c *clock) Add(d time.Duration) { c.now = c.now.Add(d) }

// hub keeps the events appended.
type hub struct{ events []events.Event }

func (h *hub) Append(e ...events.Event) { h.events = append(h.events, e...) }

func (h *hub) types() []events.Type {
	var out []events.Type
	for _, e := range h.events {
		out = append(out, e.Type)
	}
	return out
}

func (h *hub) last() events.Event { return h.events[len(h.events)-1] }

// steps are the states of the steps in the store; a step not in it is not
// found, and err fails every load.
type steps struct {
	mu     sync.Mutex
	states map[int64]model.StatusValue
	err    error
	loads  int
}

func (s *steps) set(id int64, st model.StatusValue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states[id] = st
}

func (s *steps) StepLoad(_, id int64) (*model.Step, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	if s.err != nil {
		return nil, s.err
	}
	st, ok := s.states[id]
	if !ok {
		return nil, types.ErrRecordNotExist
	}
	return &model.Step{ID: id, State: st}, nil
}

var repo = &model.Repo{ID: 1, FullName: "LaGrunge/stratim"}

// pipeline is pipeline 7 with one workflow of the steps given.
func pipeline(status model.StatusValue, ss ...*model.Step) *model.Pipeline {
	return &model.Pipeline{
		ID: 7, Number: 42, RepoID: 1, Branch: "main", Status: status,
		Workflows: []*model.Workflow{{ID: 70, Name: "test", State: status, Children: ss}},
	}
}

func step(id int64, state model.StatusValue, stallAfter int64) *model.Step {
	return &model.Step{ID: id, Attempt: 1, PipelineID: 7, Name: "mtr", State: state, StallAfter: stallAfter, Type: model.StepTypeCommands}
}

func setup(after time.Duration) (*Watchdog, *hub, *steps, *clock) {
	h, s, c := &hub{}, &steps{states: make(map[int64]model.StatusValue)}, newClock()
	return New(h, s, Options{After: after, Now: c.Now}), h, s, c
}

func TestStalledAfterSilence(t *testing.T) {
	w, h, s, c := setup(10 * time.Minute)
	s.set(1, model.StatusRunning)
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0)))

	c.Add(10*time.Minute - time.Second)
	w.Check()
	assert.Empty(t, h.events, "silent for less than stall_after")
	assert.False(t, w.Stalled(7))

	c.Add(time.Second)
	w.Check()
	require.Equal(t, []events.Type{events.StepStalled}, h.types())
	e := h.last()
	assert.Equal(t, events.Warning, e.Severity)
	assert.Equal(t, int64(1), e.StepID)
	assert.Equal(t, int64(70), e.WorkflowID)
	assert.Equal(t, "test", e.Workflow)
	assert.Equal(t, "mtr", e.Step)
	assert.Equal(t, int64(7), e.PipelineID)
	assert.Equal(t, "running", e.Status)
	require.NotNil(t, e.SilentS)
	assert.Equal(t, int64(600), *e.SilentS)
	assert.Equal(t, "#42 test/mtr no output for 10m0s", e.Summary)
	assert.Equal(t, "2026-12-01T03:10:00Z", e.TS)
	assert.True(t, w.Stalled(7))

	c.Add(time.Hour)
	w.Check()
	assert.Len(t, h.events, 1, "told once per silence")
}

func TestOutputPutsOffTheStall(t *testing.T) {
	w, h, s, c := setup(10 * time.Minute)
	s.set(1, model.StatusRunning)
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0)))

	c.Add(9 * time.Minute)
	w.Output(1, c.Now())
	c.Add(9 * time.Minute)
	w.Check()
	assert.Empty(t, h.events, "silent 9 minutes since the output")

	c.Add(time.Minute)
	w.Check()
	assert.Equal(t, []events.Type{events.StepStalled}, h.types())

	// an output older than the last one changes nothing
	w.Output(1, c.Now().Add(-time.Hour))
	assert.True(t, w.Stalled(7))
}

// A snapshot more of a step watched is no output; the step run again is
// watched from its start.
func TestRunsAgain(t *testing.T) {
	w, h, s, c := setup(10 * time.Minute)
	s.set(1, model.StatusRunning)
	first, second := step(1, model.StatusRunning, 0), step(1, model.StatusRunning, 0)
	second.Attempt = 2
	w.Observe(repo, pipeline(model.StatusRunning, first))
	c.Add(9 * time.Minute)
	w.Observe(repo, pipeline(model.StatusRunning, first))
	c.Add(time.Minute)
	w.Check()
	assert.Equal(t, []events.Type{events.StepStalled}, h.types())

	w.Observe(repo, pipeline(model.StatusRunning, second))
	assert.False(t, w.Stalled(7))
	w.Observe(repo, pipeline(model.StatusRunning, first)) // late
	c.Add(10 * time.Minute)
	w.Check()
	assert.Len(t, h.events, 2)
	assert.Equal(t, 2, h.last().Attempt)
}

func TestResumed(t *testing.T) {
	w, h, s, c := setup(time.Minute)
	s.set(1, model.StatusRunning)
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0)))
	c.Add(time.Minute)
	w.Check()
	c.Add(30 * time.Second)
	w.Output(1, c.Now())

	require.Equal(t, []events.Type{events.StepStalled, events.StepResumed}, h.types())
	e := h.last()
	assert.Equal(t, events.Notice, e.Severity)
	require.NotNil(t, e.SilentS)
	assert.Equal(t, int64(90), *e.SilentS, "silent in all")
	assert.Equal(t, "#42 test/mtr output again after 1m30s", e.Summary)
	assert.False(t, w.Stalled(7))

	w.Output(1, c.Now())
	assert.Len(t, h.events, 2, "resumed once")

	// a new silence is told again
	c.Add(time.Minute)
	w.Check()
	assert.Equal(t, []events.Type{events.StepStalled, events.StepResumed, events.StepStalled}, h.types())
}

func TestStallAfterOfTheStep(t *testing.T) {
	w, h, s, c := setup(30 * time.Minute)
	for id := range int64(4) {
		s.set(id+1, model.StatusRunning)
	}
	// a service is detached: the pipeline gives it StallNever
	service := step(3, model.StatusRunning, model.StallNever)
	service.Type = model.StepTypeService
	w.Observe(repo, pipeline(model.StatusRunning,
		step(1, model.StatusRunning, 60),               // its own
		step(2, model.StatusRunning, model.StallNever), // detached
		service,
		step(4, model.StatusRunning, 0), // the default
	))
	assert.Equal(t, 2, w.Watching())

	c.Add(time.Minute)
	w.Check()
	require.Len(t, h.events, 1)
	assert.Equal(t, int64(1), h.last().StepID)

	c.Add(29 * time.Minute)
	w.Check()
	require.Len(t, h.events, 2)
	assert.Equal(t, int64(4), h.last().StepID)
}

func TestNoDefault(t *testing.T) {
	w, h, s, c := setup(0)
	s.set(1, model.StatusRunning)
	s.set(2, model.StatusRunning)
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0), step(2, model.StatusRunning, 120)))
	assert.Equal(t, 1, w.Watching(), "only the step that sets stall_after")
	c.Add(24 * time.Hour)
	w.Check()
	assert.Equal(t, []events.Type{events.StepStalled}, h.types())
	assert.Equal(t, int64(2), h.last().StepID)
}

func TestDefaults(t *testing.T) {
	w := New(&hub{}, &steps{}, Options{})
	assert.Zero(t, w.after, "no default: only the steps with their own")
	assert.Equal(t, DefaultTick, w.tick)
}

func TestCheckAfter(t *testing.T) {
	require.NoError(t, CheckAfter(0))
	require.NoError(t, CheckAfter(90*time.Second))
	assert.EqualError(t, CheckAfter(-time.Second), "want 0 or more, not -1s")
}

func TestEndedStepsAreForgotten(t *testing.T) {
	w, h, s, c := setup(time.Minute)
	for id := range int64(3) {
		s.set(id+1, model.StatusRunning)
	}
	w.Observe(repo, pipeline(model.StatusRunning,
		step(1, model.StatusRunning, 0), step(2, model.StatusRunning, 0), step(3, model.StatusPending, 0)))
	assert.Equal(t, 2, w.Watching(), "a pending step is not watched")

	w.Observe(repo, pipeline(model.StatusRunning,
		step(1, model.StatusSuccess, 0), step(2, model.StatusRunning, 0), step(3, model.StatusRunning, 0)))
	assert.Equal(t, 2, w.Watching(), "the one that ended is forgotten, the one that started watched")

	p := pipeline(model.StatusFailure)
	p.Workflows = nil
	w.Observe(repo, p)
	assert.Zero(t, w.Watching(), "the end of the pipeline forgets all of it")
	c.Add(time.Hour)
	w.Check()
	assert.Empty(t, h.events)
	assert.Zero(t, s.loads)
}

func TestEndedWorkflowForgetsItsSteps(t *testing.T) {
	w := New(&hub{}, &steps{}, Options{After: time.Minute})
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0)))
	p := pipeline(model.StatusRunning, step(1, model.StatusRunning, 0))
	p.Workflows[0].State = model.StatusKilled
	w.Observe(repo, p)
	assert.Zero(t, w.Watching())
}

func TestStoreTellsTheStepEnded(t *testing.T) {
	w, h, s, c := setup(time.Minute)
	s.set(1, model.StatusSuccess) // a late snapshot showed it running
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0), step(2, model.StatusRunning, 0)))
	c.Add(time.Minute)
	w.Check()
	assert.Empty(t, h.events, "ended or gone: not told")
	assert.Zero(t, w.Watching(), "and forgotten")
}

func TestStoreAwayKeepsWatching(t *testing.T) {
	w, h, s, c := setup(time.Minute)
	s.set(1, model.StatusRunning)
	s.err = errors.New("store away")
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0)))
	c.Add(time.Minute)
	w.Check()
	assert.Empty(t, h.events)
	assert.Equal(t, 1, w.Watching())

	s.err = nil
	c.Add(5 * time.Second)
	w.Check()
	require.Equal(t, []events.Type{events.StepStalled}, h.types())
	assert.Equal(t, int64(65), *h.last().SilentS)
}

func TestStalledStepRechecked(t *testing.T) {
	w, h, s, c := setup(time.Minute)
	s.set(1, model.StatusRunning)
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0)))
	c.Add(time.Minute)
	w.Check()
	require.Len(t, h.events, 1)
	loads := s.loads

	c.Add(recheckStalled - time.Second)
	w.Check()
	assert.Equal(t, loads, s.loads, "not read again before recheckStalled")

	c.Add(time.Second)
	w.Check()
	assert.Equal(t, loads+1, s.loads)
	assert.True(t, w.Stalled(7), "still runs")

	// it ended without a snapshot telling it
	s.set(1, model.StatusKilled)
	c.Add(recheckStalled)
	w.Check()
	assert.Zero(t, w.Watching())
	assert.False(t, w.Stalled(7))
	assert.Len(t, h.events, 1)
}

// An output while the store is read puts the stall off.
func TestOutputWhileChecking(t *testing.T) {
	h, c := &hub{}, newClock()
	var w *Watchdog
	s := &outputOnLoad{states: map[int64]model.StatusValue{1: model.StatusRunning}, output: func() { w.Output(1, c.Now()) }}
	w = New(h, s, Options{After: time.Minute, Now: c.Now})
	w.Observe(repo, pipeline(model.StatusRunning, step(1, model.StatusRunning, 0)))
	c.Add(2 * time.Minute)
	w.Check()
	assert.Empty(t, h.events)
	assert.Equal(t, 1, w.Watching())
}

type outputOnLoad struct {
	states map[int64]model.StatusValue
	output func()
}

func (s *outputOnLoad) StepLoad(_, id int64) (*model.Step, error) {
	s.output()
	return &model.Step{ID: id, State: s.states[id]}, nil
}

func TestOutputOfAStepNotWatched(t *testing.T) {
	w, h, _, c := setup(time.Minute)
	w.Output(99, c.Now())
	assert.Empty(t, h.events)
	assert.Zero(t, w.Watching())
}

// The steps of a pipeline seen first while running, e.g. after a restart,
// are watched from then.
func TestAdoptedFromNow(t *testing.T) {
	w, h, s, c := setup(10 * time.Minute)
	s.set(1, model.StatusRunning)
	st := step(1, model.StatusRunning, 0)
	st.Started = c.Now().Add(-time.Hour).Unix()
	w.Observe(repo, pipeline(model.StatusRunning, st))
	w.Check()
	assert.Empty(t, h.events)
	c.Add(10 * time.Minute)
	w.Check()
	assert.Len(t, h.events, 1)
}

// The JSON of the events fits the budget of an event.
func TestEventsFit(t *testing.T) {
	long := string(make([]byte, 300))
	started := events.Event{Type: events.StepStarted, Repo: long, Workflow: long, Step: long, Branch: long, PipelineNumber: 1 << 40}
	for _, e := range []events.Event{
		events.Stalled(&started, 1000*time.Hour, time.Now()),
		events.Resumed(&started, 1000*time.Hour, time.Now()),
	} {
		data, err := events.Encode(e)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(data), events.MaxEventBytes)
		assert.Contains(t, string(data), `"silent_s":3600000`)
	}
}
