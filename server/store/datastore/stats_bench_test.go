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

package datastore

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// BenchmarkStatsReport answers /api/v2/stats of 10 repos with 100 pipelines a
// day over 28 days, each of 7 workflows of 35 steps, on the database of the
// environment; p95-ms is the answer nineteen in twenty are not slower than.
func BenchmarkStatsReport(b *testing.B) {
	const (
		repoCount, daily, workflows, stepCount = 10, 100, 7, 35
		batch                                  = 200
	)
	s, closer := newTestStore(b, statsTables...)
	defer closer()

	user := &model.User{ID: 1, Login: "me"}
	random := rand.New(rand.NewPCG(3, 3))
	today := model.StatsDayOf(time.Now().Unix())
	require.NoError(b, s.ServerConfigSet("stats-history", fmt.Sprintf(`{"whole":%d,"done":true}`, today-40*model.DaySeconds)))
	events := []model.WebhookEvent{model.EventPull, model.EventPush, model.EventCron}
	var pipelines []*model.Pipeline
	var counted []*model.StatsPipeline
	var days []*model.StatsDay
	for r := range repoCount {
		repo := &model.Repo{UserID: 1, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint(r)), Owner: "o", Name: fmt.Sprint(r), FullName: fmt.Sprint("o/", r), Branch: "main", IsActive: true, ForgeVisibility: model.VisibilityPrivate}
		require.NoError(b, s.CreateRepo(repo))
		require.NoError(b, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true}))
		for d := range int64(28) {
			day := today - (d+1)*model.DaySeconds
			for i := range daily {
				id := int64(len(counted) + 1)
				number := (27-d)*daily + int64(i) + 1
				pipelines = append(pipelines, &model.Pipeline{ID: id, RepoID: repo.ID, Number: number, Status: model.StatusSuccess, Event: model.EventPull})
				p := &model.StatsPipeline{
					RepoID: repo.ID, Day: day, PipelineID: id, Number: number, Event: events[i%3], Author: "someone",
					Title: "a title of a pull request as long as they are", AgentS: random.Int64N(20000), VerdictS: random.Int64N(4000),
					Trunk: i%9 == 1, Red: i%27 == 1, Superseded: i%5 == 0, Finished: day + 5000,
				}
				if p.Event == model.EventPull {
					p.PullRequest = fmt.Sprint(random.IntN(60) + 1)
				}
				counted = append(counted, p)
			}
			row := func(runs int) model.StatsDay {
				h := model.Histogram{}
				for range runs {
					h.Observe(1000 + random.Int64N(1500))
				}
				return model.StatsDay{RepoID: repo.ID, Day: day, Runs: int64(runs), AgentS: random.Int64N(90000), Durations: h.Encode()}
			}
			for _, event := range events {
				d := row(daily / len(events))
				d.Scope, d.Event = model.StatsEvents, event
				d.SetKey()
				days = append(days, &d)
			}
			for w := range workflows {
				name := fmt.Sprintf("ubuntu26.04-%d", w)
				d := row(daily)
				d.Scope, d.Workflow, d.Arch = model.StatsWorkflows, name, []string{"amd64", "arm64"}[w%2]
				d.SetKey()
				days = append(days, &d)
				for st := range stepCount {
					d := row(daily)
					d.Scope, d.Workflow, d.Step = model.StatsSteps(name), name, fmt.Sprint("mtr: suite/", st)
					d.SetKey()
					days = append(days, &d)
				}
			}
		}
	}
	for chunk := range slices.Chunk(pipelines, batch) {
		_, err := s.engine.Insert(chunk)
		require.NoError(b, err)
	}
	for chunk := range slices.Chunk(counted, batch) {
		_, err := s.engine.Insert(chunk)
		require.NoError(b, err)
	}
	for chunk := range slices.Chunk(days, batch) {
		_, err := s.engine.Insert(chunk)
		require.NoError(b, err)
	}

	if driver, _ := testDriverConfig(); driver != "sqlite3" {
		s.engine.SetMaxOpenConns(8) // the one in memory has one connection
		s.engine.SetMaxIdleConns(8)
	}
	views := &view.Service{}
	var took []time.Duration
	size := 0
	for b.Loop() {
		start := time.Now()
		report, err := views.Stats(view.NewAccess(s, view.Principal{User: user}), nil, 0)
		if err != nil {
			b.Fatal(err)
		}
		data, err := json.Marshal(report)
		if err != nil {
			b.Fatal(err)
		}
		report.ETag()
		took, size = append(took, time.Since(start)), len(data)
	}
	slices.Sort(took)
	b.ReportMetric(float64(took[len(took)*95/100].Microseconds())/1000, "p95-ms")
	b.ReportMetric(float64(took[len(took)/2].Microseconds())/1000, "p50-ms")
	b.ReportMetric(float64(size), "bytes")
}
