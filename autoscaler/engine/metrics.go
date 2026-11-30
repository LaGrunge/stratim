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

package engine

import (
	"github.com/prometheus/client_golang/prometheus"
)

// The reasons a reconciliation runs.
const (
	// TriggerTimer: the reconciliation interval passed.
	TriggerTimer = "timer"
	// TriggerQueue: the server told of work in its queue.
	TriggerQueue = "queue"
)

// Metrics are the autoscaler's metrics, by pool.
var (
	reconciles = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "stratim",
		Name:      "autoscaler_reconciliations_total",
		Help:      "Reconciliations of the pool, by what started them and whether they failed.",
	}, []string{"pool", "trigger", "result"})

	reconcileSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "stratim",
		Name:      "autoscaler_reconciliation_seconds",
		Help:      "Time of a reconciliation of the pool.",
		Buckets:   []float64{.1, .25, .5, 1, 2, 5, 10, 30, 60},
	}, []string{"pool"})

	poolAgents = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "stratim",
		Name:      "autoscaler_pool_agents",
		Help:      "Agents of the pool the server knows, at the last reconciliation.",
	}, []string{"pool"})

	poolFloor = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "stratim",
		Name:      "autoscaler_pool_floor",
		Help:      "Agents the pool keeps up without work: the minimum, or the warm ones in their hours.",
	}, []string{"pool"})

	poolDrift = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "stratim",
		Name:      "autoscaler_pool_drift",
		Help:      "Agents of the pool only the provider (provider) or only the server (server) knows, found at the last reconciliation.",
	}, []string{"pool", "side"})
)

// Register registers the autoscaler's metrics with r.
func Register(r prometheus.Registerer) error {
	for _, c := range []prometheus.Collector{reconciles, reconcileSeconds, poolAgents, poolFloor, poolDrift} {
		if err := r.Register(c); err != nil {
			return err
		}
	}
	return nil
}
