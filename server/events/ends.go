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
	"sync"
	"time"
)

const (
	// The ends of at most MaxEnds pipelines are kept, each for EndTTL.
	MaxEnds = 16384
	EndTTL  = time.Hour
)

// Recorder is told of each event a hub appends, in their order, with the
// record the hub keeps of it. It must not block: the hub waits for it.
type Recorder interface {
	Record(rec *Record)
}

// EndIndex records when each pipeline that ended lately ended, on the
// server's clock: when its end was written, as the writer of the end told
// it in the event, else when the hub took the event, the first moment the
// server told of the end. Of this server process only.
type EndIndex struct {
	now func() time.Time

	mu sync.Mutex
	at map[int64]time.Time
	// order are the ends kept, oldest first; one whose pipeline started
	// again since, or that was dropped, is told by at no longer having it
	order []endStamp
}

type endStamp struct {
	id int64
	at time.Time
}

// NewEndIndex returns an empty index on the clock now, time.Now if nil.
func NewEndIndex(now func() time.Time) *EndIndex {
	if now == nil {
		now = time.Now
	}
	return &EndIndex{now: now, at: make(map[int64]time.Time)}
}

// Record keeps what an event tells of the end of its pipeline: its end, the
// first one told, or that it runs again.
func (e *EndIndex) Record(rec *Record) {
	ev := &rec.Event
	switch ev.Type {
	case PipelineFinished:
	case PipelineCreated, PipelineBlocked, PipelineApproved, PipelineStarted:
		e.mu.Lock()
		delete(e.at, ev.PipelineID)
		e.mu.Unlock()
		return
	default:
		return
	}
	at := rec.At
	if !ev.EndedAt.IsZero() && ev.EndedAt.Before(at) {
		at = ev.EndedAt
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.drop(rec.At)
	if _, ok := e.at[ev.PipelineID]; ok {
		// told again, as a second cancel does: the first end stands
		return
	}
	e.at[ev.PipelineID] = at
	e.order = append(e.order, endStamp{ev.PipelineID, at})
	e.drop(rec.At)
}

// drop drops the oldest ends: those older than EndTTL at now, and those
// beyond MaxEnds.
func (e *EndIndex) drop(now time.Time) {
	n := 0
	for n < len(e.order) && (len(e.order)-n > MaxEnds || now.Sub(e.order[n].at) >= EndTTL) {
		if s := e.order[n]; e.at[s.id].Equal(s.at) {
			delete(e.at, s.id)
		}
		n++
	}
	// an append past the capacity copies the ones kept only
	e.order = e.order[n:]
}

// Ended is when the pipeline ended, if its end is kept: it ended less than
// EndTTL ago, after this process started, and did not run again since.
func (e *EndIndex) Ended(pipelineID int64) (time.Time, bool) {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	at, ok := e.at[pipelineID]
	if !ok || now.Sub(at) >= EndTTL {
		return time.Time{}, false
	}
	return at, true
}
