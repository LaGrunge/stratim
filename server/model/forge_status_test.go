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
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestForgeStatusValue(t *testing.T) {
	// sha256("3 tests failed"), its first 8 bytes
	const digest = "note:0c8f23fa3a444358"
	tests := []struct {
		name  string
		event WebhookEvent
		note  string
		want  string
	}{
		{name: "push", event: EventPush, want: "failure"},
		{name: "deployment", event: EventDeploy, want: "failure success"},
		{name: "push with a note", event: EventPush, note: "3 tests failed", want: "failure " + digest},
		{name: "deployment with a note", event: EventDeploy, note: "3 tests failed", want: "failure success " + digest},
		{name: "a note as shown", event: EventPush, note: " 3 tests\n failed ", want: "failure " + digest},
		{name: "a blank note", event: EventPush, note: " \n", want: "failure"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ForgeStatusValue(tt.event, StatusFailure, StatusSuccess, tt.note))
		})
	}
	assert.NotEqual(t, ForgeStatusValue(EventPush, StatusFailure, StatusSuccess, "3 tests failed"),
		ForgeStatusValue(EventPush, StatusFailure, StatusSuccess, "4 tests failed"), "another note, another value")
}

func TestForgeStatusCandidateUnsent(t *testing.T) {
	c := &ForgeStatusCandidate{State: StatusFailure, PipelineEvent: EventDeploy, PipelineStatus: StatusFailure, StatusNote: "3 tests failed"}
	assert.True(t, c.Unsent(), "none recorded")
	c.Value = ForgeStatusValue(EventDeploy, StatusFailure, StatusFailure, "3 tests failed")
	assert.False(t, c.Unsent(), "taken with its note")
	c.StatusNote = "4 tests failed"
	assert.True(t, c.Unsent(), "the note changed")
	c.StatusNote = ""
	assert.True(t, c.Unsent(), "the note dropped")
}

func TestToldState(t *testing.T) {
	for _, tt := range []struct{ workflow, pipeline, want StatusValue }{
		{StatusSkipped, StatusPending, StatusPending},
		{StatusSkipped, StatusRunning, StatusPending},
		{StatusSkipped, StatusSuccess, StatusSuccess},
		{StatusSkipped, StatusFailure, StatusError},
		{StatusSkipped, StatusTimeout, StatusError},
		{StatusSkipped, StatusError, StatusError},
		{StatusSkipped, StatusSkipped, StatusError},
		{StatusSkipped, StatusKilled, StatusCanceled},
		{StatusSkipped, StatusCanceled, StatusCanceled},
		{StatusBlocked, StatusBlocked, StatusBlocked},
		{StatusBlocked, StatusCanceled, StatusCanceled},
		{StatusBlocked, StatusDeclined, StatusDeclined},
		{StatusBlocked, StatusSuccess, StatusError},
		{StatusCanceled, StatusKilled, StatusCanceled},
		{StatusDeclined, StatusDeclined, StatusDeclined},
		{StatusSuccess, StatusFailure, StatusSuccess},
		{StatusRunning, StatusKilled, StatusRunning},
	} {
		assert.Equal(t, tt.want, ToldState(tt.workflow, tt.pipeline), "%s in a pipeline %s", tt.workflow, tt.pipeline)
	}
	for _, status := range []StatusValue{
		StatusCreated, StatusBlocked, StatusPending, StatusRunning, StatusFailure, StatusTimeout, StatusError,
		StatusKilled, StatusCanceled, StatusDeclined, StatusSkipped,
	} {
		assert.NotEqual(t, StatusSuccess, ToldState(StatusSkipped, status), "a pipeline %s did not pass", status)
	}
}

// The value of a skipped workflow changes when what is told of it does.
func TestForgeStatusValueOfSkipped(t *testing.T) {
	value := func(state, pipeline StatusValue) string { return ForgeStatusValue(EventPush, state, pipeline, "") }
	assert.Equal(t, value(StatusPending, StatusRunning), value(StatusSkipped, StatusRunning))
	assert.Equal(t, "skipped success", value(StatusSkipped, StatusSuccess))
	assert.Equal(t, "skipped failure", value(StatusSkipped, StatusFailure))
	assert.Equal(t, value(StatusSkipped, StatusCanceled), value(StatusSkipped, StatusKilled))
	assert.Equal(t, "canceled", value(StatusBlocked, StatusKilled))
}
