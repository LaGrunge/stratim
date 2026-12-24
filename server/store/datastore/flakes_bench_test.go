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

// Package stats counts what the pipelines took, by UTC days: each once, by a
// background job when it ended whole. What was missed is looked for now and
// then, and the last weeks before the first start are counted once, by the
// same count.
package datastore

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// flakesBenchStore has the flakes of 10 repos with 100 pipelines a day over 28
// days, each of 7 workflows of 35 steps: one step in 300 failed, a third of
// those on code it passed on too.
func flakesBenchStore(b *testing.B) (*storage, *model.User, []int64) {
	const (
		repoCount, daily, workflows, stepCount = 10, 100, 7, 35
		batch                                  = 500
	)
	s, closer := newTestStore(b, statsTables...)
	b.Cleanup(closer)
	user := &model.User{ID: 1, Login: "me"}
	random := rand.New(rand.NewPCG(3, 3))
	today := model.StatsDayOf(time.Now().Unix())
	require.NoError(b, s.ServerConfigSet(model.FlakesHistory, fmt.Sprintf(`{"whole":%d,"done":true}`, today-40*model.DaySeconds)))
	var (
		pipelines []*model.Pipeline
		ran       []*model.FlakeWorkflow
		steps     []*model.FlakeStep
		failures  []*model.FlakeFailure
		causes    []*model.StepCause
		repoIDs   []int64
		step      int64
	)
	flush := func() {
		insertAll(b, s, ran, batch)
		insertAll(b, s, steps, batch)
		insertAll(b, s, failures, batch)
		ran, steps, failures = nil, nil, nil
	}
	for r := range repoCount {
		repo := &model.Repo{UserID: 1, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint(r)), Owner: "o", Name: fmt.Sprint(r), FullName: fmt.Sprint("o/", r), Branch: "main", IsActive: true, ForgeVisibility: model.VisibilityPrivate}
		require.NoError(b, s.CreateRepo(repo))
		require.NoError(b, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true}))
		repoIDs = append(repoIDs, repo.ID)
		var series []*model.FlakeSeries
		for w := range workflows {
			for st := range stepCount {
				name, stepName := fmt.Sprintf("ubuntu26.04-%d", w), fmt.Sprint("mtr: suite/", st)
				series = append(series, &model.FlakeSeries{ID: int64(r*workflows*stepCount + len(series) + 1), RepoID: repo.ID, KeyHash: model.FlakeKeyHash(name, nil, stepName), Workflow: name, Step: stepName})
			}
		}
		insertAll(b, s, series, batch)
		var days []*model.FlakeDay
		var repoDays []*model.FlakeRepoDay
		var codes []*model.FlakeCode
		for d := range int64(28) {
			day := today - d*model.DaySeconds
			sums := make([]*model.FlakeDay, len(series))
			for i := range sums {
				sums[i] = &model.FlakeDay{SeriesID: series[i].ID, Day: day, RepoID: repo.ID, Runs: daily}
			}
			for range daily {
				id := int64(len(pipelines) + 1)
				pipelines = append(pipelines, &model.Pipeline{ID: id, RepoID: repo.ID, Number: id, Status: model.StatusFailure, Event: model.EventPull})
				code := fmt.Sprintf("%064d", id/2)
				for w := range workflows {
					name := fmt.Sprintf("ubuntu26.04-%d", w)
					run := &model.FlakeWorkflow{
						WorkflowID: id*10 + int64(w), RepoID: repo.ID, Day: day, NameHash: model.FlakeNameHash(name), KeyHash: model.FlakeKeyHash(name, nil), Verdicts: stepCount,
						Known: true, Code: code, PipelineID: id, Number: id, Event: model.EventPull, PullRequest: fmt.Sprint(random.IntN(60)), Branch: "main", Started: day, Finished: day + 900,
					}
					ran = append(ran, run)
					for st := range stepCount {
						step++
						of := w*stepCount + st
						kept := &model.FlakeStep{StepID: step, SeriesID: series[of].ID, Day: day, Known: true, WorkflowID: run.WorkflowID, RepoID: repo.ID, Finished: day + step%80000, DurationS: 60}
						if kept.Failed = random.IntN(300) == 0; kept.Failed {
							f := &model.FlakeFailure{
								StepID: step, RepoID: repo.ID, Day: day, SeriesID: kept.SeriesID, WorkflowID: run.WorkflowID, PipelineID: id, Number: id, Event: run.Event,
								PullRequest: run.PullRequest, Branch: "main", Commit: code[:40], Finished: kept.Finished,
							}
							f.Outcome = model.FlakeOutcomeReal
							sums[of].Real++
							if random.IntN(3) == 0 {
								f.Outcome, f.PassedStepID, f.PassedPipelineID, f.PassedNumber = model.FlakeOutcomeFlake, step+1, id, id
								sums[of].Real--
								sums[of].Flakes++
							}
							failures = append(failures, f)
							causes = append(causes, &model.StepCause{StepID: step, PipelineID: id, Kind: "mtr", Title: fmt.Sprint("mtr: a test failed at line ", step), Line: 3, Confidence: "high"})
						}
						steps = append(steps, kept)
					}
				}
			}
			days = append(days, sums...)
			for w := -1; w < workflows; w++ {
				row := &model.FlakeRepoDay{RepoID: repo.ID, Day: day, Pipelines: daily, PipelinesKnown: daily, Workflows: daily * workflows, WorkflowsKnown: daily * workflows}
				if w >= 0 {
					row.NameHash = model.FlakeNameHash(fmt.Sprintf("ubuntu26.04-%d", w))
				}
				repoDays = append(repoDays, row)
				for c := range daily / 2 {
					codes = append(codes, &model.FlakeCode{RepoID: repo.ID, NameHash: row.NameHash, Code: fmt.Sprintf("%d %d", d, c), LastDay: day, AutoDay: day, Rerun: true})
				}
			}
			flush()
		}
		insertAll(b, s, days, batch)
		insertAll(b, s, repoDays, batch)
		insertAll(b, s, codes, batch)
	}
	insertAll(b, s, pipelines, batch)
	insertAll(b, s, causes, batch)
	if driver, _ := testDriverConfig(); driver != "sqlite3" {
		analyze := "ANALYZE TABLE "
		if driver == "postgres" {
			analyze = "ANALYZE "
		}
		_, err := s.engine.Exec(analyze + "flake_steps, flake_failures, flake_workflows, flake_days")
		require.NoError(b, err)
		s.engine.SetMaxOpenConns(8) // the one in memory has one connection
		s.engine.SetMaxIdleConns(8)
	}
	return s, user, repoIDs
}

func insertAll[T any](b testing.TB, s *storage, rows []T, batch int) {
	b.Helper()
	for chunk := range slices.Chunk(rows, batch) {
		_, err := s.engine.NoAutoTime().Insert(chunk)
		require.NoError(b, err)
	}
}

// BenchmarkFlakes answers what the page of the flakes asks, and keeps a run of
// a workflow, on the database of the environment; p95-ms is the answer nineteen
// in twenty are not slower than.
func BenchmarkFlakes(b *testing.B) {
	s, user, repoIDs := flakesBenchStore(b)
	views := &view.Service{}
	access := func() *view.Access { return view.NewAccess(s, view.Principal{User: user}) }
	var most struct {
		SeriesID int64 `xorm:"'series_id'"`
		N        int64 `xorm:"'n'"`
	}
	_, err := s.engine.Table("flake_failures").Where("outcome = ?", model.FlakeOutcomeFlake).Select("series_id, COUNT(*) AS n").GroupBy("series_id").Desc("n").Get(&most)
	require.NoError(b, err)
	run := int64(10_000_000)
	for _, bench := range []struct {
		name string
		ask  func() (any, error)
	}{
		{"report", func() (any, error) { return views.Flakes(access(), view.FlakesQuery{}) }},
		{"workflow", func() (any, error) { return views.Flakes(access(), view.FlakesQuery{Workflow: "ubuntu26.04-3"}) }},
		{"step", func() (any, error) { return views.FlakyStep(access(), most.SeriesID, 0, false) }},
		{"failures", func() (any, error) {
			return views.FlakeFailures(access(), view.FlakeFailuresQuery{ID: most.SeriesID})
		}},
		{"brief", func() (any, error) { return views.FlakyStepBrief(access(), most.SeriesID, 0, false) }},
		{"keep", func() (any, error) {
			run++
			kept := flakeRunOf(repoIDs[0], run, "ubuntu26.04-1", fmt.Sprint("new", run/3), "clone+")
			for i := range int64(35) {
				name := fmt.Sprint("mtr: suite/", i)
				kept.Steps = append(kept.Steps, &model.FlakeStep{
					StepID: run*100 + 1 + i, Known: true, Failed: i%9 == 0, WorkflowID: run, RepoID: repoIDs[0], Finished: 5,
					Series: &model.FlakeSeries{KeyHash: model.FlakeKeyHash("ubuntu26.04-1", nil, name), Workflow: "ubuntu26.04-1", Step: name},
				})
			}
			setFlakeDay(kept, model.StatsDayOf(time.Now().Unix()), false)
			return s.FlakesAdd(b.Context(), kept)
		}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			var took []time.Duration
			size := 0
			for b.Loop() {
				start := time.Now()
				answer, err := bench.ask()
				if err != nil {
					b.Fatal(err)
				}
				data, err := json.Marshal(answer)
				if err != nil {
					b.Fatal(err)
				}
				took, size = append(took, time.Since(start)), len(data)
			}
			slices.Sort(took)
			b.ReportMetric(float64(took[len(took)*95/100].Microseconds())/1000, "p95-ms")
			b.ReportMetric(float64(took[len(took)/2].Microseconds())/1000, "p50-ms")
			b.ReportMetric(float64(size), "bytes")
		})
	}
}

// BenchmarkFlakesOneCode keeps run after run of a workflow of 35 steps, four of
// which flake, on one code, as a branch nobody pushes to makes them each night: last-ms is how long
// the last hundred took, each, read-ms how long it takes to tell which of the
// runs a hundred failures were.
func BenchmarkFlakesOneCode(b *testing.B) {
	for _, bench := range []struct {
		name string
		runs int64
		old  bool // the last to run is kept first, as the history has them
	}{{"1000", 1000, false}, {"5000", 5000, false}, {"history-1000", 1000, true}, {"history-5000", 5000, true}} {
		runs := bench.runs
		b.Run(bench.name, func(b *testing.B) {
			s, closer := newTestStore(b, statsTables...)
			defer closer()
			repo := &model.Repo{UserID: 1, ForgeRemoteID: "1", Owner: "o", Name: "r", FullName: "o/r", IsActive: true}
			require.NoError(b, s.CreateRepo(repo))
			random := rand.New(rand.NewPCG(3, 3))
			var last time.Duration
			b.ResetTimer()
			for n := int64(1); n <= runs; n++ {
				id := n
				if bench.old {
					id = runs + 1 - n
				}
				var steps strings.Builder
				for i := range 35 {
					end := "+"
					if i%10 == 0 && random.IntN(20) == 0 {
						end = "-"
					}
					fmt.Fprintf(&steps, "s%d%s ", i, end)
				}
				run := flakeRunOf(repo.ID, id, "build", "c", steps.String())
				setFlakeDay(run, statsTestDay+id/10*model.DaySeconds, false)
				start := time.Now()
				_, err := s.FlakesAdd(b.Context(), run)
				require.NoError(b, err)
				if n > runs-100 {
					last += time.Since(start)
				}
			}
			b.ReportMetric(float64(last.Microseconds())/100/1000, "last-ms")
			failures := make([]*model.FlakeFailure, 0)
			require.NoError(b, s.engine.Desc("step_id").Limit(100).Find(&failures))
			start := time.Now()
			_, err := s.FlakeRunsOf(failures)
			require.NoError(b, err)
			b.ReportMetric(float64(time.Since(start).Microseconds())/1000, "read-ms")
		})
	}
}
