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
)

// The hub keeps when it took the end of each pipeline, until it runs
// again, for an hour, of the newest maxEnds.
func TestHubEnded(t *testing.T) {
	clock := hubStart
	h := NewHub(Options{Now: func() time.Time { return clock }})
	_, ok := h.Ended(1)
	assert.False(t, ok, "unknown")

	h.Append(Event{Type: PipelineStarted, PipelineID: 1})
	_, ok = h.Ended(1)
	assert.False(t, ok, "it runs")

	clock = clock.Add(1500 * time.Millisecond)
	h.Append(Event{Type: StepFinished, PipelineID: 1}, Event{Type: PipelineFinished, PipelineID: 1})
	at, ok := h.Ended(1)
	require.True(t, ok)
	assert.Equal(t, clock, at, "when the hub took it, to the nanosecond")

	// started again: not ended
	h.Append(Event{Type: PipelineStarted, PipelineID: 1})
	_, ok = h.Ended(1)
	assert.False(t, ok)
	clock = clock.Add(time.Second)
	h.Append(Event{Type: PipelineFinished, PipelineID: 1})
	at, _ = h.Ended(1)
	assert.Equal(t, clock, at, "the newest end")

	clock = clock.Add(endTTL + time.Second)
	_, ok = h.Ended(1)
	assert.False(t, ok, "over an hour ago")
}

func TestEndsBounded(t *testing.T) {
	var e ends
	now := hubStart
	for id := range int64(maxEnds + 10) {
		e.take(&Event{Type: PipelineFinished, PipelineID: id}, now)
	}
	assert.Len(t, e.at, maxEnds)
	assert.Len(t, e.order, maxEnds)
	_, ok := e.get(9, now)
	assert.False(t, ok, "the oldest dropped")
	_, ok = e.get(10, now)
	assert.True(t, ok)

	// the old ones dropped with the next end
	later := now.Add(endTTL + time.Second)
	e.take(&Event{Type: PipelineFinished, PipelineID: -1}, later)
	assert.Len(t, e.at, 1)
	assert.Len(t, e.order, 1)
}
