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

import "time"

const (
	// The ends of at most maxEnds pipelines are kept, each for endTTL.
	maxEnds = 16384
	endTTL  = time.Hour
)

// ends are when the hub took the pipeline.finished event of each pipeline
// that ended lately, on the server's clock: the first moment the server
// told of the end. Of this server process only.
type ends struct {
	at map[int64]time.Time
	// order are the ends kept, oldest first; one whose pipeline ended again,
	// or started again, since is told by at no longer having it
	order []endStamp
}

type endStamp struct {
	id int64
	at time.Time
}

// take keeps what an event tells of the end of its pipeline: its end, or
// that it runs again; the hub took it at now, later than any before.
func (e *ends) take(ev *Event, now time.Time) {
	switch ev.Type {
	case PipelineFinished:
	case PipelineCreated, PipelineBlocked, PipelineStarted:
		delete(e.at, ev.PipelineID)
		return
	default:
		return
	}
	if e.at == nil {
		e.at = make(map[int64]time.Time)
	}
	e.at[ev.PipelineID] = now
	e.order = append(e.order, endStamp{ev.PipelineID, now})
	// the oldest dropped: those too old, and beyond the bound
	drop := 0
	for drop < len(e.order) && (len(e.order)-drop > maxEnds || now.Sub(e.order[drop].at) > endTTL) {
		if s := e.order[drop]; e.at[s.id].Equal(s.at) {
			delete(e.at, s.id)
		}
		drop++
	}
	// an append past the capacity copies the ones kept only
	e.order = e.order[drop:]
}

// get is when the end of the pipeline was taken, if it is kept and not
// older than endTTL at now.
func (e *ends) get(id int64, now time.Time) (time.Time, bool) {
	at, ok := e.at[id]
	if !ok || now.Sub(at) > endTTL {
		return time.Time{}, false
	}
	return at, true
}
