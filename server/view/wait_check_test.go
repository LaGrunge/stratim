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
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// stalls tell the pipelines given stalled.
type stalls map[int64]bool

func (s stalls) Stalled(pipelineID int64) bool { return s[pipelineID] }

// TestWaitCheckStalled: a wait for a stalled step is met by the step.stalled
// it was woken by, or by a step the watchdog tells stalled; the end of the
// pipeline comes first.
func TestWaitCheckStalled(t *testing.T) {
	running := &model.Pipeline{ID: 7, Status: model.StatusRunning}
	finished := &model.Pipeline{ID: 7, Status: model.StatusSuccess}
	stalledEvent := &events.Record{Event: events.Event{Type: events.StepStalled}}
	resumedEvent := &events.Record{Event: events.Event{Type: events.StepResumed}}
	met := events.Outcome{Done: true, Met: true, Reason: events.ReasonStepStalled}
	ended := events.Outcome{Done: true, Reason: events.ReasonPipelineFinished}

	for _, tt := range []struct {
		name    string
		stalls  Stalls
		p       *model.Pipeline
		trigger *events.Record
		want    events.Outcome
	}{
		{"nothing stalled", make(stalls), running, nil, events.Outcome{}},
		{"stalled now", stalls{7: true}, running, nil, met},
		{"another pipeline stalled", stalls{8: true}, running, nil, events.Outcome{}},
		{"woken by step.stalled, resumed since", make(stalls), running, stalledEvent, met},
		{"another event", make(stalls), running, resumedEvent, events.Outcome{}},
		{"no watchdog", nil, running, nil, events.Outcome{}},
		{"no watchdog, woken by step.stalled", nil, running, stalledEvent, met},
		{"the pipeline ended", stalls{7: true}, finished, stalledEvent, ended},
	} {
		w := &waiter{s: &Service{Stalls: tt.stalls}, id: 7, until: events.Until{Kind: events.UntilStalled}}
		assert.Equal(t, tt.want, w.check(tt.p, tt.trigger), tt.name)
	}

	// other conditions are not told by the watchdog
	w := &waiter{s: &Service{Stalls: stalls{7: true}}, id: 7, until: events.Until{Kind: events.UntilFinished}}
	assert.Equal(t, events.Outcome{}, w.check(running, stalledEvent))
}
