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

package jobs

import (
	"github.com/prometheus/client_golang/prometheus"
)

// metrics are those of a Runner.
type metrics struct {
	// The runs of jobs, by kind and outcome: done, waiting, retry, failed,
	// stopped or unhandled.
	runsTotal *prometheus.CounterVec
	// How long the runs of jobs took, by kind.
	runSeconds *prometheus.HistogramVec
	// The claims of jobs that failed.
	claimErrors prometheus.Counter
}

// newMetrics makes the metrics of a Runner, registered with reg unless it
// is nil.
func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		runsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "job_runs_total",
			Help:      "Runs of background jobs, by kind and outcome: done, waiting, retry, failed, stopped or unhandled.",
		}, []string{"kind", "outcome"}),
		runSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "woodpecker",
			Name:      "job_run_duration_seconds",
			Help:      "How long runs of background jobs took, by kind.",
			Buckets:   []float64{.01, .05, .1, .5, 1, 5, 10, 30, 60, 120},
		}, []string{"kind"}),
		claimErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "job_claim_errors_total",
			Help:      "Claims of background jobs that failed.",
		}),
	}
	if reg != nil {
		var done []prometheus.Collector
		for _, c := range []prometheus.Collector{m.runsTotal, m.runSeconds, m.claimErrors} {
			if err := reg.Register(c); err != nil {
				// none left behind: a registry tried again takes them all
				for _, d := range done {
					reg.Unregister(d)
				}
				return nil, err
			}
			done = append(done, c)
		}
	}
	return m, nil
}
