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

package events

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// endsHub is a hub whose EndIndex records its events, on a clock the test
// moves.
func endsHub() (*Hub, *EndIndex, *time.Time) {
	clock := hubStart
	now := func() time.Time { return clock }
	ends := NewEndIndex(now)
	return NewHub(Options{Now: now, Recorders: []Recorder{ends}}), ends, &clock
}

// The index keeps when each pipeline ended, the first end told, until it
// runs again, for an hour.
func TestEndIndex(t *testing.T) {
	h, ends, clock := endsHub()
	_, ok := ends.Ended(1)
	assert.False(t, ok, "unknown")

	h.Append(Event{Type: PipelineStarted, PipelineID: 1})
	_, ok = ends.Ended(1)
	assert.False(t, ok, "it runs")

	*clock = clock.Add(1500 * time.Millisecond)
	h.Append(Event{Type: StepFinished, PipelineID: 1}, Event{Type: PipelineFinished, PipelineID: 1})
	at, ok := ends.Ended(1)
	require.True(t, ok)
	assert.Equal(t, *clock, at, "when the hub took it, to the nanosecond")
	end := at

	// told again, as a second cancel does: the first end stands
	*clock = clock.Add(time.Minute)
	h.Append(Event{Type: PipelineFinished, PipelineID: 1})
	at, _ = ends.Ended(1)
	assert.Equal(t, end, at)

	// started again, ended again
	h.Append(Event{Type: PipelineStarted, PipelineID: 1})
	_, ok = ends.Ended(1)
	assert.False(t, ok)
	*clock = clock.Add(time.Second)
	h.Append(Event{Type: PipelineFinished, PipelineID: 1})
	at, _ = ends.Ended(1)
	assert.Equal(t, *clock, at, "the end of its new run")
}

// The end the writer of the end told is the end, if it is earlier than the
// event.
func TestEndIndexWriterTime(t *testing.T) {
	h, ends, clock := endsHub()
	written := clock.Add(-3 * time.Second)
	h.Append(Event{Type: PipelineFinished, PipelineID: 1, EndedAt: written})
	at, _ := ends.Ended(1)
	assert.Equal(t, written, at)

	h.Append(Event{Type: PipelineFinished, PipelineID: 2, EndedAt: clock.Add(time.Second)})
	at, _ = ends.Ended(2)
	assert.Equal(t, *clock, at, "not later than the event")
}

// A pipeline that ended, ran again and ended again keeps its newest end
// when the first one is dropped as too old; an end is dropped EndTTL after.
func TestEndIndexTTL(t *testing.T) {
	h, ends, clock := endsHub()
	t0 := *clock
	h.Append(Event{Type: PipelineFinished, PipelineID: 1})
	h.Append(Event{Type: PipelineStarted, PipelineID: 1})
	*clock = t0.Add(50 * time.Minute)
	h.Append(Event{Type: PipelineFinished, PipelineID: 1})
	*clock = t0.Add(61 * time.Minute)
	h.Append(Event{Type: PipelineFinished, PipelineID: 2})
	at, ok := ends.Ended(1)
	require.True(t, ok)
	assert.Equal(t, t0.Add(50*time.Minute), at)
	assert.Len(t, ends.order, 2, "the old end dropped")

	*clock = t0.Add(50*time.Minute + EndTTL - time.Nanosecond)
	_, ok = ends.Ended(1)
	assert.True(t, ok, "just within the hour")
	*clock = t0.Add(50*time.Minute + EndTTL)
	_, ok = ends.Ended(1)
	assert.False(t, ok, "an hour after: dropped")
}

func TestEndIndexBounded(t *testing.T) {
	ends := NewEndIndex(func() time.Time { return hubStart })
	for id := range int64(MaxEnds + 10) {
		ends.Record(&Record{Event: Event{Type: PipelineFinished, PipelineID: id}, At: hubStart})
	}
	assert.Len(t, ends.at, MaxEnds)
	assert.Len(t, ends.order, MaxEnds)
	_, ok := ends.Ended(9)
	assert.False(t, ok, "the oldest dropped")
	_, ok = ends.Ended(10)
	assert.True(t, ok)
}

// The end its writer stamped on the pipeline goes with its event, not sent,
// to the index.
func TestEndIndexOfObservedPipeline(t *testing.T) {
	h, ends, clock := endsHub()
	h.Observe(testRepo, pl(model.StatusRunning, 5, -1, wf(1, "build", model.StatusRunning, 5, -1, st(11, "test", model.StatusRunning, times(6, -1)))))
	done := pl(model.StatusFailure, 5, 9, wf(1, "build", model.StatusFailure, 5, 9, st(11, "test", model.StatusFailure, times(6, 8), exit(1))))
	done.EndedAt = clock.Add(-2 * time.Second)
	*clock = clock.Add(time.Second)
	h.Observe(testRepo, done)
	at, ok := ends.Ended(done.ID)
	require.True(t, ok)
	assert.Equal(t, done.EndedAt, at)

	sub, start := h.Subscribe(Filter{}, Cursor{Set: true, Oldest: true})
	sub.Close()
	for _, r := range start.Replay {
		assert.NotContains(t, string(r.Data), "ended_at", "not sent")
	}
}
