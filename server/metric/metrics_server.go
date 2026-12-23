// Copyright 2024 Woodpecker Authors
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

package metric

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	queueInfoRefreshInterval = 500 * time.Millisecond
	storeInfoRefreshInterval = 10 * time.Second
)

var (
	FailurePipelineStepInfoCount *prometheus.CounterVec   = nil
	StepDurationRecord           *prometheus.HistogramVec = nil
)

func StartMetricsCollector(ctx context.Context, c *cli.Command, _store store.Store) (wait func()) {
	var wg sync.WaitGroup
	detailedMetricsEnabled := c.Bool("step-level-metrics")
	pendingSteps := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "pending_steps",
		Help:      "Total number of pending pipeline steps.",
	})
	waitingSteps := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "waiting_steps",
		Help:      "Total number of pipeline waiting on deps.",
	})
	runningSteps := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "running_steps",
		Help:      "Total number of running pipeline steps.",
	})
	workers := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "worker_count",
		Help:      "Total number of workers.",
	})
	pipelines := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "pipeline_total_count",
		Help:      "Total number of pipelines.",
	})
	users := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "user_count",
		Help:      "Total number of users.",
	})
	repos := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "repo_count",
		Help:      "Total number of repos.",
	})
	jobs := promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "jobs",
		Help:      "Background jobs stored, by state: pending, running or failed.",
	}, []string{"state"})

	pullsBehind := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "pull_repos_behind",
		Help:      "Active repos whose pull requests were never read from the forge, or not lately.",
	})
	pullHistoriesBehind := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "pull_histories_behind",
		Help:      "Active repos whose pull requests that ended lately are not all known, with who took part in them.",
	})
	pullHistoryOverdue := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "pull_history_overdue_seconds",
		Help:      "How long the read of the pull requests that ended is overdue, of the repo that waits the longest for its turn.",
	})
	pullOrphans := promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "woodpecker",
		Name:      "pull_orphans",
		Help:      "Open pull requests of active repos nobody will ever move, by why: no_author, bot_author, no_main_owner, no_reviewer or parked.",
	}, []string{"reason"})

	if detailedMetricsEnabled {
		FailurePipelineStepInfoCount = promauto.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "woodpecker",
				Name:      "step_failures_total",
				Help:      "Total number of pipeline step failures.",
			},
			[]string{"workflow", "repo", "step", "type"},
		)

		StepDurationRecord = promauto.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "woodpecker",
				Name:      "step_duration_seconds",
				Help:      "Step duration in seconds.",
				Buckets:   []float64{1, 5, 10, 30, 60, 300, 600, 1800, 3600},
			},
			[]string{"workflow", "repo", "step", "type"},
		)
	}
	// the scheduler is taken once: the collector must not read the global
	// configuration while it runs, as that changes when the server stops
	scheduler := server.Config.Services.Scheduler
	wg.Go(func() {
		log.Info().Msg("queue metric collector started")

		for {
			stats := scheduler.Info(ctx)
			pendingSteps.Set(float64(stats.Stats.Pending))
			waitingSteps.Set(float64(stats.Stats.WaitingOnDeps))
			runningSteps.Set(float64(stats.Stats.Running))
			workers.Set(float64(stats.Stats.Workers))

			select {
			case <-ctx.Done():
				log.Info().Msg("queue metric collector stopped")
				return
			case <-time.After(queueInfoRefreshInterval):
			}
		}
	})
	wg.Go(func() {
		log.Info().Msg("store metric collector started")

		for {
			repoCount, repoErr := _store.GetRepoCount()
			userCount, userErr := _store.GetUserCount()
			pipelineCount, pipelineErr := _store.GetPipelineCount()
			pipelines.Set(float64(pipelineCount))
			users.Set(float64(userCount))
			repos.Set(float64(repoCount))

			jobCounts, jobsErr := _store.JobsCount()
			if jobsErr == nil {
				for _, state := range []model.JobState{model.JobPending, model.JobRunning, model.JobFailed} {
					jobs.WithLabelValues(string(state)).Set(float64(jobCounts[state]))
				}
			}

			behind, behindErr := _store.PullSyncsBehind(time.Now().Add(-pulls.StaleAfter).Unix())
			if behindErr == nil {
				pullsBehind.Set(float64(behind))
			}

			orphans, orphansErr := _store.PullOrphans()
			if orphansErr == nil {
				for _, reason := range model.PullOrphans() {
					pullOrphans.WithLabelValues(string(reason)).Set(float64(orphans[reason]))
				}
			}

			now := time.Now().Unix()
			histories, since, historiesErr := _store.PullHistoriesBehind(now, now-int64(pulls.HistoryLate/time.Second))
			if historiesErr == nil {
				pullHistoriesBehind.Set(float64(histories))
				overdue := int64(0)
				if since != 0 {
					overdue = now - since
				}
				pullHistoryOverdue.Set(float64(overdue))
			}

			if err := errors.Join(repoErr, userErr, pipelineErr, jobsErr, behindErr, orphansErr, historiesErr); err != nil {
				log.Error().Err(err).Msg("could not update store information for metrics")
			}

			select {
			case <-ctx.Done():
				log.Info().Msg("store metric collector stopped")
				return
			case <-time.After(storeInfoRefreshInterval):
			}
		}
	})
	return wg.Wait
}
