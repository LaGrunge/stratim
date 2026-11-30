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

package scenarios

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

const sliYAML = `
skip_clone: true

steps:
  - name: build
    image: dummy
    commands:
      - echo one
      - echo two
`

// A pipeline from a webhook to the forge's status, on an agent booted for
// it and watched by a subscriber, observes every SLI: each is in /metrics,
// and /api/v2/health/slo tells of them.
func TestSLIsAfterAPipeline(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte(sliYAML)},
	})
	before := setup.SLICounts(t)

	// a subscriber of the events from now on
	stream := env.StreamEventsV2(t, "min_severity=debug", "")
	defer stream.Close()
	// an agent made for it, as the autoscaler makes one: it registers
	agent := setup.StartAgent(t, env.GRPCAddr, setup.WithOrgID(env.Store, env.Fixtures.Repo.OrgID))
	setup.WaitForAgentRegistered(t, env.Store, agent)

	status, _ := env.Deliver(t, "sli-delivery", pushPayload("5e1"))
	require.Equal(t, http.StatusAccepted, status)
	p := setup.WaitForPipelines(t, env.Store, env.Fixtures.Repo, 1, 10*time.Second)[0]
	setup.WaitForPipelineStatus(t, env.Store, p.ID, model.StatusSuccess, time.Minute)
	for _, w := range setup.WaitForWorkflowsDone(t, env.Store, p) {
		env.Statuses.WaitForLast(t, w.ID, model.StatusSuccess, 10*time.Second)
	}
	stream.Until(t, 10*time.Second, setup.PipelineFinishedEvent(p.ID))

	// read through the API, as a client would
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.APIURL(t)+"/api/v2/health/slo", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Regexp(t, `^total;dur=\d+\.\d$`, resp.Header.Get("Server-Timing"))
	var report sli.Report
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&report))
	counts := make(map[string]uint64)
	for _, o := range report.Objectives {
		counts[o.Name] = o.Count
	}
	for _, name := range []string{"webhook_ack", "webhook_to_pipeline", "state_to_event", "event_to_forge_status", "log_lag"} {
		assert.Positive(t, counts[name], "objective %s observed", name)
	}
	assert.Positive(t, counts["pipeline_start_warm"]+counts["pipeline_start_cold"], "pipeline start observed")

	after := setup.SLICounts(t)
	for _, metric := range setup.SLIMetrics {
		assert.Greater(t, after[metric], before[metric], "%s observed in the pipeline's run", metric)
	}
}
