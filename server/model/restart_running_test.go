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

package model

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCanRestartFailedWhileRunning(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status StatusValue
		states []StatusValue
		want   bool
	}{
		{"one failed, one runs", StatusRunning, []StatusValue{StatusFailure, StatusRunning}, true},
		{"one failed, one pending", StatusRunning, []StatusValue{StatusFailure, StatusPending}, true},
		{"none failed", StatusRunning, []StatusValue{StatusSuccess, StatusRunning}, false},
		{"only skipped", StatusRunning, []StatusValue{StatusSkipped, StatusRunning}, false},
		{"canceled, one still stops", StatusKilled, []StatusValue{StatusFailure, StatusRunning}, false},
		{"canceled, one skipped", StatusKilled, []StatusValue{StatusSuccess, StatusSkipped}, true},
		{"not started, one taken over failed", StatusPending, []StatusValue{StatusFailure, StatusPending}, true},
		{"not started", StatusPending, []StatusValue{StatusPending}, false},
		{"blocked", StatusBlocked, []StatusValue{StatusFailure}, false},
	} {
		assert.Equal(t, tt.want, CanRestartFailed(tt.status, tt.states), tt.name)
	}
}

func TestAPIModelCanRestartFailedOfRestart(t *testing.T) {
	can := func(p *Pipeline) bool { return *p.ToAPIModel().CanRestartFailed }
	passed := []*Workflow{{State: StatusSuccess}}
	assert.True(t, can(&Pipeline{Status: StatusFailure, Workflows: passed, ReusedWorkflows: []*ReusedWorkflow{{State: StatusFailure}}}))
	assert.True(t, can(&Pipeline{Status: StatusFailure, Workflows: passed, ReusedWorkflows: []*ReusedWorkflow{{State: StatusSkipped, AwaitsRerun: true}}}))
	assert.False(t, can(&Pipeline{Status: StatusRunning, Workflows: passed, ReusedWorkflows: []*ReusedWorkflow{{State: StatusRunning}}}))
	running := []*Workflow{{State: StatusFailure}, {State: StatusRunning}}
	assert.True(t, can(&Pipeline{Status: StatusRunning, Event: EventPush, Workflows: running}))
	assert.False(t, can(&Pipeline{Status: StatusRunning, Event: EventDeploy, Workflows: running}), "a deployment has one status")
	restarted := []*Workflow{{State: StatusFailure, SupersededBy: 13}, {State: StatusFailure}, {State: StatusRunning}}
	assert.True(t, can(&Pipeline{Status: StatusRunning, Workflows: restarted}), "one failed since the restart")
	assert.False(t, can(&Pipeline{Status: StatusRunning, Workflows: slices.Delete(restarted, 1, 2)}), "restarted already")
	// the restart was canceled: what it was to run again waits for another
	restarted = []*Workflow{{ID: 1, State: StatusFailure, SupersededBy: 13}, {ID: 2, State: StatusRunning}}
	assert.False(t, can(&Pipeline{Status: StatusRunning, Workflows: restarted}))
	assert.False(t, can(&Pipeline{Status: StatusRunning, Workflows: restarted, Restarted: map[int64]int64{1: 13}}))
	assert.True(t, can(&Pipeline{Status: StatusRunning, Workflows: restarted, Restarted: make(map[int64]int64)}))
	own := []*Workflow{{State: StatusRunning}}
	taken := []*ReusedWorkflow{{WorkflowID: 5, State: StatusFailure}}
	assert.False(t, can(&Pipeline{Status: StatusRunning, Workflows: own, ReusedWorkflows: taken, Restarted: map[int64]int64{5: 14}}), "taken over, restarted elsewhere")
	assert.True(t, can(&Pipeline{Status: StatusRunning, Workflows: own, ReusedWorkflows: []*ReusedWorkflow{{State: StatusFailure}}}))
	for _, status := range []StatusValue{StatusPending, StatusRunning} {
		assert.False(t, can(&Pipeline{Status: status, Workflows: own, ReusedWorkflows: []*ReusedWorkflow{{State: StatusSkipped, AwaitsRerun: true}}}))
	}
}
