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

package setup

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// SLIMetrics are the histograms of package sli, as /metrics lists them.
var SLIMetrics = []string{
	"stratim_webhook_ack_seconds",
	"stratim_webhook_to_pipeline_seconds",
	"stratim_pipeline_start_seconds",
	"stratim_queue_wait_seconds",
	"stratim_agent_boot_seconds",
	"stratim_state_to_event_seconds",
	"stratim_event_to_forge_status_seconds",
	"stratim_log_lag_seconds",
	"stratim_http_request_duration_seconds",
	"stratim_rpc_duration_seconds",
	"stratim_db_query_duration_seconds",
}

var countLine = regexp.MustCompile(`^(stratim_\w+)_count(?:\{[^}]*\})? (\S+)$`)

// SLICounts reads /metrics, as the server serves it, and tells how many
// observations each histogram of package sli has, all its series summed.
// The histograms are of the process: other servers of the tests observe
// them too.
func SLICounts(t *testing.T) map[string]float64 {
	t.Helper()
	registry := prometheus.NewRegistry()
	require.NoError(t, sli.Register(registry))
	srv := httptest.NewServer(promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/metrics") //nolint:noctx
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	counts := make(map[string]float64)
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		m := countLine.FindStringSubmatch(lines.Text())
		if m == nil {
			continue
		}
		n, err := strconv.ParseFloat(m[2], 64)
		require.NoError(t, err, lines.Text())
		counts[m[1]] += n
	}
	require.NoError(t, lines.Err())
	return counts
}
