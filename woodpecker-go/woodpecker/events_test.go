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

package woodpecker

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventSeverityRank(t *testing.T) {
	for i, s := range EventSeverities {
		assert.Equal(t, i, s.Rank(), s)
		parsed, err := ParseEventSeverity(strings.ToUpper(string(s)))
		require.NoError(t, err)
		assert.Equal(t, s, parsed)
	}
	assert.Greater(t, EventSeverity("critical").Rank(), SeverityError.Rank(), "one it does not know ranks above all")
	_, err := ParseEventSeverity("fatal")
	assert.Error(t, err)
}

// TestUnknownValuesDecode: the enums are open, a newer server may send
// values the client does not know; they decode, and nothing fails.
func TestUnknownValuesDecode(t *testing.T) {
	var e PipelineEvent
	require.NoError(t, json.Unmarshal([]byte(`{"v":1,"id":7,"type":"step.retried","severity":"critical",`+
		`"status":"quarantined","cause":{"kind":"new","confidence":"certain","excerpt":[{"n":1,"text":"x"}]},"new_field":1}`), &e))
	assert.Equal(t, PipelineEventType("step.retried"), e.Type)
	assert.Equal(t, EventSeverity("critical"), e.Severity)
	assert.Equal(t, "quarantined", e.Status)
	assert.Equal(t, "certain", e.Cause.Confidence)

	var r PipelineWaitResult
	require.NoError(t, json.Unmarshal([]byte(`{"v":1,"done":false,"reason":"paused","until":"finished",`+
		`"pipeline":{"id":1,"trigger":"merge_queue","status":"quarantined"},"event":{"severity":"critical"}}`), &r))
	assert.Equal(t, "paused", r.Reason)
	assert.Equal(t, "merge_queue", r.Pipeline.Trigger)

	var reset EventsReset
	require.NoError(t, json.Unmarshal([]byte(`{"v":1,"reason":"migrated"}`), &reset))
	assert.Equal(t, EventsResetReason("migrated"), reset.Reason)

	var token BotToken
	require.NoError(t, json.Unmarshal([]byte(`{"id":1,"scopes":["read","annotate"],"status":"suspended"}`), &token))
	assert.Equal(t, "suspended", token.Status)

	err := newClientError(&http.Response{StatusCode: http.StatusTeapot}, []byte(`{"error":{"code":"brewing","message":"later","retryable":true,"retry_after_s":3}}`))
	assert.Equal(t, "brewing", err.Code)
	assert.True(t, err.Retryable)
	assert.Equal(t, 3*time.Second, err.RetryAfter)
	assert.True(t, IsRetryableEventsError(err), "a code it does not know is retried as the server tells")

	for after, want := range map[string]time.Duration{
		"60": time.Minute, time.Now().Add(time.Hour).UTC().Format(http.TimeFormat): time.Hour,
		time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat): 0, "soon": 0, "": 0,
	} {
		away := &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": {after}}}
		for _, body := range []string{"away", `{"error":{"code":"unavailable","message":"away"}}`} {
			assert.InDelta(t, want.Seconds(), newClientError(away, []byte(body)).RetryAfter.Seconds(), 10, after)
		}
	}
}

func TestPipelineEventJSON(t *testing.T) {
	var e PipelineEvent
	require.NoError(t, json.Unmarshal([]byte(`{"v":1,"id":7,"type":"step.failed","severity":"error","status":"failure","exit_code":1,"new_field":true}`), &e))
	assert.Equal(t, StepFailed, e.Type)
	assert.Equal(t, SeverityError, e.Severity)
	require.NotNil(t, e.ExitCode)
	assert.Equal(t, 1, *e.ExitCode)

	_, err := ParsePipelineEventType("step.exploded")
	assert.Error(t, err)
}
