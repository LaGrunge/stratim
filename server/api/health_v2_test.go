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

//go:build test

package api_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

var updateGolden = flag.Bool("update", false, "write the golden files")

func getSLO(t *testing.T, tracker *sli.Tracker) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v2/health/slo", nil)
	api.SLOReportV2(tracker)(c)
	return w
}

func TestSLOReportV2(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	tracker := sli.NewTracker(slices.Concat(sli.DefaultObjectives(), mcp.Objectives()), mcp.Counters(), func() time.Time { return at })

	for range 19 {
		sli.WebhookAck.Observe(.05)
	}
	sli.WebhookAck.Observe(.3)
	sli.WebhookToPipeline.Observe(.8)
	sli.WebhookToPipeline.Observe(2)
	sli.PipelineStart.WithLabelValues(sli.AgentWarm).Observe(3)
	sli.PipelineStart.WithLabelValues(sli.AgentCold).Observe(70)
	sli.StateToEvent.Observe(.02)
	sli.EventToForgeStatus.Observe(1.2)
	for range 99 {
		sli.LogLag.Observe(.3)
	}
	sli.LogLag.Observe(4)
	sli.HTTP.WithLabelValues(http.MethodGet, "/api/v2/steps/:step_id/log", "2xx").Observe(.02)
	sli.HTTP.WithLabelValues(http.MethodPost, "/api/v2/pipelines/:pipeline_id/restart", "2xx").Observe(3)
	lag, ok := mcp.Objectives()[0].Source.(prometheus.Histogram)
	require.True(t, ok)
	lag.Observe(1.5)
	// the calls of agents, as the server measures them
	friction := mcp.NewFriction(nil, mcp.DefaultFrictionMetrics())
	for _, result := range []string{mcp.ResultOK, mcp.ResultOK, mcp.ResultCanceled, "not_found"} {
		friction.Answered(mcp.Answer{Tool: "ci_log", Result: result, Bytes: 100})
	}
	friction.Answered(mcp.Answer{Tool: mcp.ToolUnknown, Result: "invalid_request"})
	at = at.Add(10 * time.Minute)

	w := getSLO(t, tracker)
	require.Equal(t, http.StatusOK, w.Code)
	var pretty bytes.Buffer
	require.NoError(t, json.Indent(&pretty, w.Body.Bytes(), "", "  "))
	pretty.WriteByte('\n')

	golden := filepath.Join("testdata", "health_slo.golden.json")
	if *updateGolden {
		require.NoError(t, os.WriteFile(golden, pretty.Bytes(), 0o644))
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	assert.Equal(t, string(want), pretty.String())
}

func TestSLOReportV2Untracked(t *testing.T) {
	assert.Equal(t, http.StatusServiceUnavailable, getSLO(t, nil).Code)
}
