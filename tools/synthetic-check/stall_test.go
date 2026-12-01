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

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// The quiet step of testdata/pass.json started at this time.
const quietStarted = 1793900200

func stallEvent(typ woodpecker.PipelineEventType, stepID, afterStart, silent int64) *woodpecker.PipelineEvent {
	return &woodpecker.PipelineEvent{
		Type: typ, StepID: stepID, SilentS: &silent,
		TS: time.Unix(quietStarted+afterStart, 0).UTC().Format(time.RFC3339),
	}
}

func checkStallsOf(t *testing.T, got ...*woodpecker.PipelineEvent) map[string]string {
	t.Helper()
	results, err := CheckStalls(saved(t, "pass"), budgets(t).Stalls, func(id int64) ([]*woodpecker.PipelineEvent, error) {
		assert.Equal(t, int64(44), id)
		return got, nil
	})
	require.NoError(t, err)
	require.Len(t, results, 2)
	return failedChecks(results)
}

func TestCheckStalls(t *testing.T) {
	const quiet = 2009
	stalled := stallEvent(woodpecker.StepStalled, quiet, 50, 35)
	resumed := stallEvent(woodpecker.StepResumed, quiet, 101, 100)

	assert.Empty(t, checkStallsOf(t, stalled, resumed), "in time, then resumed")
	assert.Empty(t, checkStallsOf(t, stallEvent(woodpecker.StepStalled, 1, 1, 1), stalled, resumed),
		"the events of other steps are left alone")
	assert.Empty(t, checkStallsOf(t, stallEvent(woodpecker.StepStalled, quiet, 95, 90), resumed), "at the end of the budget")

	assert.Equal(t, map[string]string{"synthetic-stall/quiet step.stalled": "91s silent"},
		checkStallsOf(t, stallEvent(woodpecker.StepStalled, quiet, 96, 91), resumed), "late")
	assert.Equal(t, map[string]string{"synthetic-stall/quiet step.stalled": "10s silent"},
		checkStallsOf(t, stallEvent(woodpecker.StepStalled, quiet, 10, 10), resumed), "too early")
	assert.Equal(t, map[string]string{"synthetic-stall/quiet step.stalled": "none", "synthetic-stall/quiet step.resumed": "none"},
		checkStallsOf(t), "not told")
	assert.Equal(t, map[string]string{"synthetic-stall/quiet step.resumed": "none"},
		checkStallsOf(t, resumed, stalled), "a resumed before the stall does not count")
	assert.Equal(t, map[string]string{"synthetic-stall/quiet step.resumed": "after 20s silent, shorter than stall_after"},
		checkStallsOf(t, stalled, stallEvent(woodpecker.StepResumed, quiet, 101, 20)))
	bad := *stalled
	bad.SilentS = nil
	assert.Equal(t, map[string]string{"synthetic-stall/quiet step.stalled": "no silent_s"}, checkStallsOf(t, &bad, resumed))
}

func TestCheckStallsWithoutTheStep(t *testing.T) {
	results, err := CheckStalls(saved(t, "stuck"), budgets(t).Stalls, func(int64) ([]*woodpecker.PipelineEvent, error) { return nil, nil })
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"synthetic-stall/quiet step.stalled": "missing", "synthetic-stall/quiet step.resumed": "missing"},
		failedChecks(results))

	_, err = CheckStalls(saved(t, "pass"), budgets(t).Stalls, func(int64) ([]*woodpecker.PipelineEvent, error) { return nil, errors.New("boom") })
	assert.ErrorContains(t, err, "boom")

	results, err = CheckStalls(saved(t, "pass"), nil, nil)
	require.NoError(t, err)
	assert.Empty(t, results, "no budgets, nothing read")
}

func TestStallBudgetValidate(t *testing.T) {
	workflows := map[string]WorkflowBudget{"w": {State: "success", MaxSeconds: 1}}
	assert.Empty(t, StallBudget{Workflow: "w", Step: "s", StallAfterSeconds: 30, MaxLateSeconds: 60}.validate(workflows))
	assert.Len(t, StallBudget{Workflow: "x", Step: "s", StallAfterSeconds: 30, MaxLateSeconds: 60}.validate(workflows), 1)
	assert.Len(t, StallBudget{Workflow: "w", StallAfterSeconds: 0, MaxLateSeconds: 60}.validate(workflows), 2)
}

// The API source replays the events kept from the start and reads them
// until its time is up.
func TestReadStalls(t *testing.T) {
	var query, lastEventID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, lastEventID = r.URL.RawQuery, r.Header.Get("Last-Event-ID")
		w.Header().Set("Content-Type", "text/event-stream")
		var b bytes.Buffer
		b.WriteString("id: 1\nevent: hello\ndata: {\"v\":1}\n\n")
		b.WriteString("id: 1\nevent: pipeline.started\ndata: {\"v\":1,\"id\":1,\"type\":\"pipeline.started\",\"pipeline_id\":44}\n\n")
		fmt.Fprintf(&b, "id: 2\nevent: step.stalled\ndata: {\"v\":1,\"id\":2,\"type\":\"step.stalled\",\"step_id\":2009,\"silent_s\":30,\"ts\":\"x\"}\n\n")
		fmt.Fprintf(&b, "id: 3\nevent: step.resumed\ndata: {\"v\":1,\"id\":3,\"type\":\"step.resumed\",\"step_id\":2009,\"silent_s\":70,\"ts\":\"x\"}\n\n")
		_, _ = w.Write(b.Bytes())
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	start := time.Now()
	got, err := readStallsFor(t, server.URL, 200*time.Millisecond)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
	require.Len(t, got, 2)
	assert.Equal(t, woodpecker.StepStalled, got[0].Type)
	assert.Equal(t, woodpecker.StepResumed, got[1].Type)
	assert.Equal(t, woodpecker.EventsCursorOldest, lastEventID, "all the events kept")
	assert.Contains(t, query, "pipeline_id=44")
	assert.Contains(t, query, "type=pipeline.started%2Cstep.stalled%2Cstep.resumed")
}

// Without the pipeline.started of the pipeline, the server no longer keeps
// its events, after a restart or many events since: the stalls cannot be
// checked, which is no stall missed.
func TestReadStallsNotKept(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("id: 1\nevent: hello\ndata: {\"v\":1}\n\n"))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	_, err := readStallsFor(t, server.URL, 200*time.Millisecond)
	assert.ErrorIs(t, err, errEventsNotKept)
}

func readStallsFor(t *testing.T, url string, d time.Duration) ([]*woodpecker.PipelineEvent, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	defer cancel()
	return readStalls(ctx, woodpecker.NewClient(strings.TrimRight(url, "/"), http.DefaultClient), 44)
}
