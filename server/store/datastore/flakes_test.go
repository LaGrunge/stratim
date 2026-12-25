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
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/backfill"
	"go.woodpecker-ci.org/woodpecker/v3/server/flakes"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

// flakeRunOf is a run of a workflow of the pipeline with the id and the number:
// its steps are told as "name+ name-", the code "" is not known.
func flakeRunOf(repoID, id int64, workflow, code, steps string) *model.FlakeRun {
	run := &model.FlakeRun{Workflow: &model.FlakeWorkflow{
		WorkflowID: id, RepoID: repoID, Day: statsTestDay, NameHash: model.FlakeNameHash(workflow), KeyHash: model.FlakeKeyHash(workflow, nil),
		Known: code != "", Code: code, PipelineID: id, Number: id, Event: model.EventPush, Branch: "main", Started: statsTestDay + id, Finished: statsTestDay + id + 5,
	}}
	for i, s := range strings.Fields(steps) {
		name := s[:len(s)-1]
		run.Steps = append(run.Steps, &model.FlakeStep{
			StepID: id*100 + int64(i), Day: statsTestDay, Known: code != "", Failed: s[len(s)-1] == '-', WorkflowID: id, RepoID: repoID,
			Finished: run.Workflow.Finished,
			Series:   &model.FlakeSeries{RepoID: repoID, KeyHash: model.FlakeKeyHash(workflow, nil, name), Workflow: workflow, Step: name},
		})
	}
	run.Workflow.Verdicts = len(run.Steps)
	return run
}

// setFlakeDay moves the run to a day, by hand or not.
func setFlakeDay(run *model.FlakeRun, day int64, manual bool) {
	run.Workflow.Day, run.Workflow.Manual = day, manual
	for _, s := range run.Steps {
		s.Day, s.Manual = day, manual
	}
}

// flakesRows are all rows but the ids of the series, in their order.
type flakesRows struct {
	Failures  []string
	Days      []string
	RepoDays  []model.FlakeRepoDay
	Codes     []model.FlakeCode
	Workflows int64
}

func flakesKept(t *testing.T, s *storage) flakesRows {
	t.Helper()
	var r flakesRows
	names := make(map[int64]string)
	var series []*model.FlakeSeries
	require.NoError(t, s.engine.Find(&series))
	for _, x := range series {
		names[x.ID] = fmt.Sprintf("%d %s %v %s", x.RepoID, x.Workflow, x.Matrix, x.Step)
	}
	var failures []*model.FlakeFailure
	require.NoError(t, s.engine.Find(&failures))
	for _, f := range failures {
		r.Failures = append(r.Failures, fmt.Sprintf("%s step %d day %d manual %v: %+v", names[f.SeriesID], f.StepID, f.Day, f.Manual, f.FlakeVerdict))
	}
	var days []*model.FlakeDay
	require.NoError(t, s.engine.Find(&days))
	for _, d := range days {
		r.Days = append(r.Days, fmt.Sprintf("%s day %d manual %v repo %d: %d %d %d %d %d", names[d.SeriesID], d.Day, d.Manual, d.RepoID,
			d.Runs, d.Flakes, d.Real, d.UnknownRuns, d.UnknownFailures))
	}
	require.NoError(t, s.engine.Find(&r.RepoDays))
	require.NoError(t, s.engine.Find(&r.Codes))
	slices.Sort(r.Failures)
	slices.Sort(r.Days)
	slices.SortFunc(r.RepoDays, func(a, b model.FlakeRepoDay) int {
		return cmp.Or(cmp.Compare(a.RepoID, b.RepoID), cmp.Compare(a.Day, b.Day), cmp.Compare(a.NameHash, b.NameHash), cmp.Compare(fmt.Sprint(a.Manual), fmt.Sprint(b.Manual)))
	})
	slices.SortFunc(r.Codes, func(a, b model.FlakeCode) int {
		return cmp.Or(cmp.Compare(a.RepoID, b.RepoID), cmp.Compare(a.NameHash, b.NameHash), cmp.Compare(a.Code, b.Code))
	})
	var err error
	r.Workflows, err = s.engine.Count(new(model.FlakeWorkflow))
	require.NoError(t, err)
	return r
}

// flakesTold tells what the runs should be kept as, one by one, in a way of
// its own.
func flakesTold(runs []*model.FlakeRun) flakesRows {
	r := flakesRows{Workflows: int64(len(runs))}
	groups := make(map[string][]*model.FlakeRun)
	days := make(map[string]*[5]int64)
	type seen map[string]bool
	repoDays := make(map[model.FlakeRepoDay][4]seen)
	codes := make(map[[3]string]*model.FlakeCode)
	builds := make(map[string]int)
	name := func(s *model.FlakeStep) string {
		return fmt.Sprintf("%d %s %v %s", s.RepoID, s.Series.Workflow, s.Series.Matrix, s.Series.Step)
	}
	ids := make(map[string]int64)
	for i, run := range runs {
		w := run.Workflow
		for _, step := range run.Steps { // any id, as the series have none yet
			if ids[name(step)] == 0 {
				ids[name(step)] = int64(len(ids) + 1)
			}
			step.SeriesID = ids[name(step)]
		}
		key := fmt.Sprint("alone ", i)
		if w.Known {
			key = fmt.Sprint(w.RepoID, w.Code, w.KeyHash)
		}
		groups[key] = append(groups[key], run)
		if len(run.Steps) == 0 {
			continue
		}
		for _, hash := range []string{"", w.NameHash} {
			day := model.FlakeRepoDay{RepoID: w.RepoID, NameHash: hash, Day: w.Day, Manual: w.Manual}
			sums, ok := repoDays[day]
			if !ok {
				sums = [4]seen{{}, {}, {}, {}}
				repoDays[day] = sums
			}
			sums[0][fmt.Sprint(w.PipelineID)], sums[2][fmt.Sprint(w.WorkflowID)] = true, true
			if !w.Known {
				continue
			}
			sums[1][fmt.Sprint(w.PipelineID)], sums[3][fmt.Sprint(w.WorkflowID)] = true, true
			id := [3]string{fmt.Sprint(w.RepoID), hash, w.Code}
			if codes[id] == nil {
				codes[id] = &model.FlakeCode{RepoID: w.RepoID, NameHash: hash, Code: w.Code}
			}
			c := codes[id]
			c.LastDay = max(c.LastDay, w.Day)
			if !w.Manual {
				c.AutoDay = max(c.AutoDay, w.Day)
			}
			builds[fmt.Sprint(key, hash)]++
			c.Rerun = c.Rerun || builds[fmt.Sprint(key, hash)] > 1
		}
	}
	for _, group := range groups {
		verdicts := make(map[int64]*model.FlakeVerdict)
		if group[0].Workflow.Known {
			verdicts = flakesJudged(group)
		}
		for _, run := range group {
			for _, s := range run.Steps {
				key := fmt.Sprintf("%s day %d manual %v repo %d", name(s), s.Day, s.Manual, s.RepoID)
				if days[key] == nil {
					days[key] = new([5]int64)
				}
				d := days[key]
				verdict := model.FlakeVerdict{Outcome: model.FlakeOutcomeUnknown}
				if v := verdicts[s.StepID]; v != nil {
					verdict = *v
				}
				if s.Known {
					d[0]++
				} else {
					d[3]++
				}
				if !s.Failed {
					continue
				}
				d[map[model.FlakeOutcome]int{model.FlakeOutcomeFlake: 1, model.FlakeOutcomeReal: 2, model.FlakeOutcomeUnknown: 4}[verdict.Outcome]]++
				r.Failures = append(r.Failures, fmt.Sprintf("%s step %d day %d manual %v: %+v", name(s), s.StepID, s.Day, s.Manual, verdict))
			}
		}
	}
	for key, d := range days {
		r.Days = append(r.Days, fmt.Sprintf("%s: %d %d %d %d %d", key, d[0], d[1], d[2], d[3], d[4]))
	}
	for day, sums := range repoDays {
		day.Pipelines, day.PipelinesKnown, day.Workflows, day.WorkflowsKnown = int64(len(sums[0])), int64(len(sums[1])), int64(len(sums[2])), int64(len(sums[3]))
		r.RepoDays = append(r.RepoDays, day)
	}
	for _, c := range codes {
		r.Codes = append(r.Codes, *c)
	}
	slices.Sort(r.Failures)
	slices.Sort(r.Days)
	slices.SortFunc(r.RepoDays, func(a, b model.FlakeRepoDay) int {
		return cmp.Or(cmp.Compare(a.RepoID, b.RepoID), cmp.Compare(a.Day, b.Day), cmp.Compare(a.NameHash, b.NameHash), cmp.Compare(fmt.Sprint(a.Manual), fmt.Sprint(b.Manual)))
	})
	slices.SortFunc(r.Codes, func(a, b model.FlakeCode) int {
		return cmp.Or(cmp.Compare(a.RepoID, b.RepoID), cmp.Compare(a.NameHash, b.NameHash), cmp.Compare(a.Code, b.Code))
	})
	return r
}

// flakesJudged are the verdicts of the runs of one code, which TestJudgeFlakes
// tells to be right.
func flakesJudged(group []*model.FlakeRun) map[int64]*model.FlakeVerdict {
	var runs []model.JudgedRun[string]
	byID, finished := make(map[int64]*model.FlakeWorkflow), make(map[int64]int64)
	for _, r := range group {
		w := r.Workflow
		run := model.JudgedRun[string]{ID: w.WorkflowID, Number: w.Number, Parent: w.Parent, Started: w.Started, TookS: w.Finished - w.Started}
		for _, s := range r.Steps {
			run.Results = append(run.Results, model.JudgedResult[string]{Of: s.Series.Step, ID: s.StepID, Failed: s.Failed})
			finished[s.StepID] = s.Finished
		}
		runs, byID[w.WorkflowID] = append(runs, run), w
	}
	verdicts := make(map[int64]*model.FlakeVerdict)
	for id, j := range model.JudgeFlakes(runs) {
		v := &model.FlakeVerdict{Outcome: j.Outcome, LostS: j.LostS}
		if in := byID[j.PassedRun]; in != nil {
			v.PassedStepID, v.PassedFinished, v.PassedPipelineID, v.PassedNumber = j.Passed, finished[j.Passed], in.PipelineID, in.Number
		}
		verdicts[id] = v
	}
	return verdicts
}

// A run older than those kept, as the history has them, moves their place among
// the runs on the code: that is told as it is read, and no failure is written
// again for it.
func TestFlakesAddOlder(t *testing.T) {
	s := statsServers(t, flakesOnly...)[0]
	repo := newStatsRepo(t, s, "r")
	queries := CountQueries(t, s)
	for _, run := range []*model.FlakeRun{
		flakeRunOf(repo.ID, 9, "build", "c", "test+ lint- docs+"), flakeRunOf(repo.ID, 8, "build", "c", "test- lint- docs+"),
		flakeRunOf(repo.ID, 7, "build", "c", "test- lint-"), flakeRunOf(repo.ID, 6, "build", "c", "test- lint- docs+"),
		flakeRunOf(repo.ID, 5, "Build", "c", "test-"), flakeRunOf(repo.ID, 4, "build", "d", "test-"), flakeRunOf(repo.ID, 3, "build", "", "test-"),
	} {
		queries.Take()
		_, err := s.FlakesAdd(t.Context(), run)
		require.NoError(t, err)
		var updated []int64
		for _, sql := range queries.Take() {
			if strings.HasPrefix(sql, "UPDATE") && strings.Contains(sql, "flake_failures") {
				updated = append(updated, run.Workflow.WorkflowID)
			}
		}
		of := 0
		for _, step := range run.Steps {
			if step.Failed && run.Workflow.Known {
				of++
			}
		}
		assert.Len(t, updated, of, "its own failures alone: run %d", run.Workflow.WorkflowID)
	}
	failures, err := s.FlakeFailuresOf(900, 901, 801, 800, 701, 700, 600, 500, 400, 300)
	require.NoError(t, err)
	at, err := s.FlakeRunsOf(failures)
	require.NoError(t, err)
	assert.Equal(t, map[int64]model.FlakeRunAt{
		901: {Run: 4, Runs: 4}, 801: {Run: 3, Runs: 4}, 701: {Run: 2, Runs: 4},
		800: {Run: 3, Runs: 4}, 700: {Run: 2, Runs: 4}, 600: {Run: 1, Runs: 4},
		500: {Run: 1, Runs: 1}, 400: {Run: 1, Runs: 1},
	}, at)
}

// A pass after days makes the failure before a flake, on its own day.
func TestFlakesAddLatePass(t *testing.T) {
	s := statsServers(t)[0]
	repo := newStatsRepo(t, s, "r")
	add := func(run *model.FlakeRun) bool {
		added, err := s.FlakesAdd(t.Context(), run)
		require.NoError(t, err)
		return added
	}
	assert.True(t, add(flakeRunOf(repo.ID, 1, "build", "c1", "test- lint+")))
	assert.False(t, add(flakeRunOf(repo.ID, 1, "build", "c1", "test- lint+")), "kept already")
	day := func() model.FlakeDay {
		var d model.FlakeDay
		_, err := s.engine.Where("day = ? AND real_failures + flakes > 0", statsTestDay).Get(&d)
		require.NoError(t, err)
		return d
	}
	assert.Equal(t, [3]int64{1, 0, 1}, [3]int64{day().Runs, day().Flakes, day().Real})

	other := flakeRunOf(repo.ID, 2, "Build", "c1", "test+")
	assert.True(t, add(other), "a workflow a collation may take for the same")
	assert.True(t, add(flakeRunOf(repo.ID, 3, "build", "c2", "test+")))
	assert.Equal(t, int64(1), day().Real, "of other code, or of another workflow")

	pass := flakeRunOf(repo.ID, 4, "build", "c1", "test+")
	setFlakeDay(pass, statsTestDay+5*model.DaySeconds, true)
	pass.Workflow.Parent = 1
	assert.True(t, add(pass))
	assert.Equal(t, [3]int64{2, 1, 0}, [3]int64{day().Runs, day().Flakes, day().Real})
	found, err := s.FlakeFailuresOf(100)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, model.FlakeVerdict{Outcome: model.FlakeOutcomeFlake, PassedStepID: 400, PassedPipelineID: 4, PassedNumber: 4, PassedFinished: found[0].PassedFinished, LostS: 5}, found[0].FlakeVerdict)

	// its repo gone, nothing is left, nor kept
	require.NoError(t, s.DeleteRepo(repo))
	assert.Equal(t, flakesRows{}, flakesKept(t, s))
	assert.False(t, add(flakeRunOf(repo.ID, 9, "build", "c1", "test+")))
	n, err := s.engine.Count(new(model.FlakeSeries))
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = s.engine.Count(new(model.FlakeStep))
	require.NoError(t, err)
	assert.Zero(t, n)
}

// Two servers keep the same runs at once, each in an order of its own: what
// is kept is that of each run once.
func TestFlakesAddConcurrent(t *testing.T) {
	servers := statsServers(t, flakesOnly...)
	repos := []*model.Repo{newStatsRepo(t, servers[0], "one"), newStatsRepo(t, servers[0], "two")}
	random := rand.New(rand.NewPCG(5, 5))
	var runs []*model.FlakeRun
	for id := int64(1); id <= 120; id++ {
		var steps []string
		for _, name := range []string{"clone", "test", "lint"}[:random.IntN(4)] {
			steps = append(steps, name+[]string{"+", "-"}[random.IntN(2)])
		}
		code := []string{"", "c1", "c2", "c3", "c4", "c5"}[random.IntN(6)]
		run := flakeRunOf(repos[random.IntN(2)].ID, id, []string{"build", "Build"}[random.IntN(2)], code, strings.Join(steps, " "))
		run.Workflow.PipelineID, run.Workflow.Number = 1+id/3, 1+id/3
		if random.IntN(2) == 0 {
			run.Workflow.Parent = max(run.Workflow.Number-1, 0)
		}
		setFlakeDay(run, statsTestDay+random.Int64N(3)*model.DaySeconds, random.IntN(3) == 0)
		runs = append(runs, run)
	}
	want := flakesTold(runs)
	require.Greater(t, len(want.Failures), 50)

	var wg sync.WaitGroup
	var mu sync.Mutex
	added := 0
	for i, s := range servers {
		for worker := range 2 {
			order := rand.New(rand.NewPCG(uint64(i), uint64(worker))).Perm(len(runs))
			wg.Go(func() {
				for _, n := range order {
					run := &model.FlakeRun{Workflow: new(*runs[n].Workflow)}
					for _, step := range runs[n].Steps {
						run.Steps = append(run.Steps, new(*step))
					}
					ok, err := s.FlakesAdd(t.Context(), run)
					assert.NoError(t, err)
					if ok {
						mu.Lock()
						added++
						mu.Unlock()
					}
				}
			})
		}
	}
	wg.Wait()
	assert.Equal(t, len(runs), added)
	assert.Equal(t, want, flakesKept(t, servers[0]))
}

// flakesSeeded are the runs statsSeed made, of the pipelines with the column
// since, as they should be kept: their code is that told.
func flakesSeeded(t *testing.T, s *storage, column string, since int64) []*model.FlakeRun {
	t.Helper()
	var pipelines []*model.Pipeline
	require.NoError(t, s.engine.Where(column+" >= ?", since).Find(&pipelines))
	var runs []*model.FlakeRun
	for _, p := range pipelines {
		var workflows []*model.Workflow
		require.NoError(t, s.engine.Where("pipeline_id = ? AND started > 0 AND state <> ?", p.ID, model.StatusRunning).Find(&workflows))
		var steps []*model.Step
		require.NoError(t, s.engine.Where("pipeline_id = ?", p.ID).Find(&steps))
		for _, w := range workflows {
			code, known := model.BuiltCode(p, w)
			run := &model.FlakeRun{Workflow: &model.FlakeWorkflow{
				WorkflowID: w.ID, RepoID: p.RepoID, Day: p.Created / model.DaySeconds * model.DaySeconds, NameHash: model.FlakeNameHash(w.Name),
				KeyHash: model.FlakeKeyHash(w.Name, nil), Known: known, Code: code, PipelineID: p.ID, Number: p.Number, Parent: p.Parent,
				Started: w.Started, Finished: w.Finished,
			}}
			for _, st := range steps {
				if st.PPID != w.PID || st.Type == model.StepTypeService || st.State != model.StatusSuccess && !summary.Failed(st.State) {
					continue
				}
				if st.State == model.StatusSuccess && w.State == model.StatusKilled && st.Finished == w.Finished {
					continue // it may have been killed
				}
				run.Steps = append(run.Steps, &model.FlakeStep{
					StepID: st.ID, Day: run.Workflow.Day, Known: known, Failed: st.State != model.StatusSuccess, WorkflowID: w.ID, RepoID: p.RepoID,
					Finished: cmp.Or(st.Finished, w.Finished),
					Series:   &model.FlakeSeries{RepoID: p.RepoID, Workflow: w.Name, Step: st.Name},
				})
			}
			runs = append(runs, run)
		}
	}
	return runs
}

// flakesSeed is statsSeed with the commit each workflow built, but for some, and
// the config of each pipeline, which no restart changed.
func flakesSeed(t *testing.T, s *storage, days int64) {
	t.Helper()
	statsSeed(t, s, days)
	var workflows []*model.Workflow
	require.NoError(t, s.engine.Where("started > 0").OrderBy("id").Find(&workflows))
	random := rand.New(rand.NewPCG(9, 9))
	var pipelines []*model.Pipeline
	require.NoError(t, s.engine.Cols("id", "repo_id").Find(&pipelines))
	links, configs := make([]*model.PipelineConfig, 0, len(pipelines)), make(map[int64]*model.Config)
	for _, p := range pipelines {
		if configs[p.RepoID] == nil {
			config, err := s.ConfigPersist(&model.Config{RepoID: p.RepoID, Name: "build", Data: []byte("steps: []")})
			require.NoError(t, err)
			configs[p.RepoID] = config
		}
		links = append(links, &model.PipelineConfig{PipelineID: p.ID, ConfigID: configs[p.RepoID].ID})
	}
	for batch := range slices.Chunk(links, 200) {
		_, err := s.engine.Insert(batch)
		require.NoError(t, err)
	}
	for _, w := range workflows {
		w.BuiltCommit = []string{strings.Repeat("a", 40), strings.Repeat("b", 40), model.BuiltCommitUnknown}[random.IntN(3)]
		_, err := s.engine.ID(w.ID).Cols("built_commit").Update(w)
		require.NoError(t, err)
	}
}

// flakesRunners run the jobs of the flakes on the servers, until the test ends;
// none is queued.
func flakesRunners(t *testing.T, servers ...*storage) []*jobs.Runner {
	t.Helper()
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	t.Cleanup(func() {
		stop(nil)
		wg.Wait()
	})
	runners := make([]*jobs.Runner, 0, len(servers))
	for _, server := range servers {
		r, err := jobs.New(server, jobs.Options{Poll: 20 * time.Millisecond})
		require.NoError(t, err)
		require.NoError(t, flakes.Register(r, server, func() string { return "" }))
		runners = append(runners, r)
		wg.Go(func() { r.Run(ctx) })
	}
	return runners
}

func flakesSettled(t *testing.T, s *storage) {
	t.Helper()
	require.Eventually(t, func() bool {
		n, err := s.engine.Count(new(model.Job))
		return err == nil && n == 0
	}, 90*time.Second, 20*time.Millisecond)
	failed, err := s.engine.Where("state = ? OR failures > 0", model.JobFailed).Count(new(model.Job))
	require.NoError(t, err)
	assert.Zero(t, failed, "no job failed")
}

// endedWholeOf are the runs of the pipelines that ended whole: those the
// history and the missed take, as the end of a workflow does the others.
func endedWholeOf(t *testing.T, s *storage, runs []*model.FlakeRun) []*model.FlakeRun {
	t.Helper()
	return slices.DeleteFunc(runs, func(r *model.FlakeRun) bool {
		p, err := s.GetPipeline(r.Workflow.PipelineID)
		require.NoError(t, err)
		running, err := s.engine.Where("pipeline_id = ? AND state = ?", p.ID, model.StatusRunning).Exist(new(model.Workflow))
		require.NoError(t, err)
		return running || !p.Status.IsDone()
	})
}

// The history alone keeps what ran in its days; begun anew, it keeps none
// twice.
func TestFlakesHistoryAlone(t *testing.T) {
	s := statsServers(t)[0]
	flakesSeed(t, s, 31)
	since := model.StatsDayOf(time.Now().Unix()) - model.FlakesHistoryDays*model.DaySeconds
	want := flakesTold(endedWholeOf(t, s, flakesSeeded(t, s, "created", since)))
	require.Greater(t, want.Workflows, int64(200))
	var pipelines int64
	_, err := s.engine.SQL("SELECT COUNT(*) FROM pipelines WHERE created >= ?", since).Get(&pipelines)
	require.NoError(t, err)
	require.Greater(t, pipelines, int64(backfill.Batch), "by more than one run")
	flaked := 0
	for _, f := range want.Failures {
		if strings.Contains(f, "Outcome:flake") {
			flaked++
		}
	}
	// 10 to 16 by the hour: what is seeded of today is what ran by now
	require.Greater(t, flaked, 5, "the restarts nobody changed are compared")
	runner := flakesRunners(t, s)[0]
	for range 2 {
		_, err := runner.Enqueue(flakes.KindHistory, "history", struct{}{}, 0)
		require.NoError(t, err)
		flakesSettled(t, s)
		history, err := s.BackfillGet(model.FlakesHistory)
		require.NoError(t, err)
		assert.True(t, history.Done)
		assert.Equal(t, since, history.Whole)
		assert.Equal(t, want, flakesKept(t, s))
		left, err := s.FlakesUnkept(t.Context(), since, 1<<40, time.Now().Unix(), 10)
		require.NoError(t, err)
		assert.Empty(t, left, "one of which nothing ran is not looked for for ever")
		require.NoError(t, s.ServerConfigDelete(model.FlakesHistory))
	}
}

// The missed alone are those of the last days.
func TestFlakesMissedAlone(t *testing.T) {
	s := statsServers(t)[0]
	flakesSeed(t, s, 6)
	want := flakesTold(endedWholeOf(t, s, flakesSeeded(t, s, "finished", time.Now().Unix()-3*model.DaySeconds)))
	require.Positive(t, want.Workflows)
	runner := flakesRunners(t, s)[0]
	_, err := runner.Enqueue(flakes.KindMissed, "missed", struct{}{}, 0)
	require.NoError(t, err)
	flakesSettled(t, s)
	assert.Equal(t, want, flakesKept(t, s))
}

// The ends of the workflows alone, each told twice, to two servers: a pipeline
// that runs, or is deleted since, tells of those that ended too.
func TestFlakesWorkflowsAlone(t *testing.T) {
	servers := statsServers(t)
	flakesSeed(t, servers[0], 5)
	runs := flakesSeeded(t, servers[0], "created", 0)
	want := flakesTold(runs)
	require.Less(t, len(endedWholeOf(t, servers[0], slices.Clone(runs))), len(runs), "of pipelines that run too")
	for _, r := range flakesRunners(t, servers[:]...) {
		for _, run := range runs {
			require.NoError(t, flakes.Enqueue(r, run.Workflow.PipelineID, run.Workflow.WorkflowID))
		}
	}
	flakesSettled(t, servers[0])
	assert.Equal(t, want, flakesKept(t, servers[0]))

	// the rows outlive the pipelines, which are told to be gone
	var id int64 = 1
	require.NoError(t, servers[0].DeletePipeline(&model.Pipeline{ID: id}))
	assert.Equal(t, want, flakesKept(t, servers[0]))
	kept, err := servers[0].PipelinesKept(id, id+1)
	require.NoError(t, err)
	assert.Equal(t, map[int64]bool{id + 1: true}, kept)
}

// The reads: of the repos and the days asked for, by hand or not.
func TestFlakesReads(t *testing.T) {
	s := statsServers(t, flakesOnly...)[0]
	repo, other := newStatsRepo(t, s, "r"), newStatsRepo(t, s, "x")
	days := func(n int64) int64 { return statsTestDay + n*model.DaySeconds }
	add := func(repoID, id, day int64, manual bool, code, steps string) {
		run := flakeRunOf(repoID, id, "build", code, steps)
		setFlakeDay(run, days(day), manual)
		_, err := s.FlakesAdd(t.Context(), run)
		require.NoError(t, err)
	}
	add(repo.ID, 1, 0, false, "c1", "test-")
	add(repo.ID, 2, 1, false, "c1", "test-")
	add(repo.ID, 3, 1, true, "c1", "test-")
	add(repo.ID, 4, 1, true, "c1", "test+")
	add(repo.ID, 5, 1, false, "c2", "test- lint-")
	add(repo.ID, 6, 2, true, "", "test-")
	add(other.ID, 7, 1, false, "c1", "test-")
	add(other.ID, 8, 2, false, "c1", "test+")

	ids := func(failures []*model.FlakeFailure, err error) []int64 {
		require.NoError(t, err)
		var ids []int64
		for _, f := range failures {
			ids = append(ids, f.StepID)
		}
		return ids
	}
	both := []int64{repo.ID, other.ID}
	assert.ElementsMatch(t, []int64{100, 200, 700}, ids(s.Flakes(both, days(0), days(3), false)))
	assert.ElementsMatch(t, []int64{200, 300}, ids(s.Flakes(both[:1], days(1), days(3), true)))
	assert.Empty(t, ids(s.Flakes(both, days(2), days(3), true)))
	assert.Empty(t, ids(s.Flakes(nil, days(0), days(3), true)))

	var test model.FlakeSeries
	_, err := s.engine.Where("repo_id = ? AND step = ?", repo.ID, "test").Get(&test)
	require.NoError(t, err)
	counts := func(manual bool) map[string]int64 {
		found, err := s.FlakesOther(both, days(0), days(3), manual)
		require.NoError(t, err)
		n := make(map[string]int64)
		for _, o := range found {
			n[fmt.Sprintf("%v %s", o.SeriesID == test.ID, o.Outcome)] += o.Failures
		}
		return n
	}
	assert.Equal(t, map[string]int64{"true real": 1, "false real": 1}, counts(false))
	assert.Equal(t, map[string]int64{"true real": 1, "true unknown": 1, "false real": 1}, counts(true))

	query := model.FlakeFailuresQuery{SeriesID: test.ID, From: days(0), To: days(3), Manual: true}
	assert.Equal(t, []int64{600, 500, 300, 200, 100}, ids(s.FlakeFailures(query)))
	query.Limit = 2
	assert.Equal(t, []int64{600, 500}, ids(s.FlakeFailures(query)))
	query.BeforeFinished, query.BeforeStepID = statsTestDay+5+5, 500
	assert.Equal(t, []int64{300, 200}, ids(s.FlakeFailures(query)))
	query = model.FlakeFailuresQuery{SeriesID: test.ID, From: days(1), To: days(2), Outcome: model.FlakeOutcomeFlake}
	assert.Equal(t, []int64{200}, ids(s.FlakeFailures(query)))

	last, err := s.FlakeStepsLast(test.ID, true, 3)
	require.NoError(t, err)
	require.Len(t, last, 3)
	assert.Equal(t, []model.FlakeStepRun{
		{StepID: 600, Finished: statsTestDay + 11, PipelineID: 6, Number: 6, Outcome: model.FlakeOutcomeUnknown},
		{StepID: 500, Finished: statsTestDay + 10, Known: true, PipelineID: 5, Number: 5, Outcome: model.FlakeOutcomeReal},
		{StepID: 400, Finished: statsTestDay + 9, Known: true, PipelineID: 4, Number: 4},
	}, []model.FlakeStepRun{*last[0], *last[1], *last[2]})
	last, err = s.FlakeStepsLast(test.ID, false, 60)
	require.NoError(t, err)
	assert.Len(t, last, 3)

	for _, tt := range []struct {
		workflow     string
		from         int64
		manual       bool
		built, rerun int64
	}{{"", 0, false, 3, 2}, {"", 2, false, 1, 1}, {"build", 1, true, 3, 2}, {"Build", 0, true, 0, 0}} {
		built, rerun, err := s.FlakeCodes(both, tt.workflow, days(tt.from), tt.manual)
		require.NoError(t, err)
		assert.Equal(t, [2]int64{tt.built, tt.rerun}, [2]int64{built, rerun}, "%+v", tt)
	}
	rows, err := s.FlakeRepoDays(both[:1], "build", days(1), days(2), true)
	require.NoError(t, err)
	assert.Len(t, rows, 2)
	byDay, err := s.FlakeDays([]int64{test.ID}, days(1), days(3), false)
	require.NoError(t, err)
	require.Len(t, byDay, 1)
	assert.Equal(t, model.FlakeDay{SeriesID: test.ID, Day: days(1), RepoID: repo.ID, Runs: 2, Flakes: 1, Real: 1}, *byDay[0])
}

// The excerpts are read only where asked for.
func TestStepCausesOf(t *testing.T) {
	s := statsServers(t, new(model.Step), new(model.StepCause), new(model.StepGroups))[0]
	for id := int64(1); id <= 2; id++ {
		_, err := s.engine.Insert(&model.Step{ID: id, PipelineID: 1, PPID: 1, PID: int(id), UUID: fmt.Sprint(id)})
		require.NoError(t, err)
	}
	lines := []model.CauseLine{{N: 7, Text: "é ✓ boom"}}
	require.NoError(t, errOf(s.StepCauseSave(t.Context(), 1, &model.StepCause{StepID: 1, PipelineID: 1, Kind: "k", Title: "t", Excerpt: lines})))
	require.NoError(t, errOf(s.StepCauseSave(t.Context(), 1, &model.StepCause{StepID: 2, PipelineID: 1, Kind: "k", Title: "t"})))
	for excerpts, want := range map[bool][]model.CauseLine{true: lines, false: nil} {
		causes, err := s.StepCausesOf([]int64{1, 2, 3}, excerpts)
		require.NoError(t, err)
		require.Len(t, causes, 2)
		assert.Equal(t, want, causes[1].Excerpt)
		assert.Empty(t, causes[2].Excerpt)
	}
	causes, err := s.StepCausesFind(1)
	require.NoError(t, err)
	assert.Nil(t, causes[1].Excerpt)
}

// A page of failures goes on amid those that ended at once.
func TestFlakeFailuresPage(t *testing.T) {
	s := statsServers(t, flakesOnly...)[0]
	repo := newStatsRepo(t, s, "a")
	var series int64
	want := make([]int64, 0, 5)
	for id := int64(1); id <= 5; id++ {
		run := flakeRunOf(repo.ID, id, "build", "c", "test-")
		run.Steps[0].Finished = 100
		_, err := s.FlakesAdd(t.Context(), run)
		require.NoError(t, err)
		series, want = run.Steps[0].SeriesID, append(want, run.Steps[0].StepID)
	}
	slices.Reverse(want)
	q := model.FlakeFailuresQuery{SeriesID: series, To: 1 << 40, Limit: 2}
	got := make([]int64, 0, 5)
	for range 4 {
		page, err := s.FlakeFailures(q)
		require.NoError(t, err)
		for _, f := range page {
			got = append(got, f.StepID)
			q.BeforeFinished, q.BeforeStepID = f.Finished, f.StepID
		}
	}
	assert.Equal(t, want, got)
}

// The steps are deleted by their series: an index of the repo alone would only
// take room.
func TestFlakeStepsIndexes(t *testing.T) {
	info, err := statsServers(t, new(model.FlakeStep))[0].engine.TableInfo(new(model.FlakeStep))
	require.NoError(t, err)
	for name, index := range info.Indexes {
		assert.NotEqual(t, []string{"repo_id"}, index.Cols, name)
	}
}

// While a run is judged, however long, the pipelines of its repo start and end.
func TestFlakesAddLocksNoPipelines(t *testing.T) {
	servers := statsServers(t, append(slices.Clone(flakesOnly), new(model.Pipeline), new(model.Workflow), new(model.Step))...)
	if driver, _ := testDriverConfig(); driver == "sqlite3" {
		t.Skip("sqlite has one writer")
	}
	s, other := servers[0], servers[1]
	repo := newStatsRepo(t, s, "a")
	p := &model.Pipeline{RepoID: repo.ID, Status: model.StatusRunning}
	require.NoError(t, s.CreatePipeline(p))
	step := &model.Step{UUID: "u", PID: 2, PPID: 1, PipelineID: p.ID, State: model.StatusRunning, Started: 1}
	w := &model.Workflow{PipelineID: p.ID, PID: 1, State: model.StatusRunning, Started: 1, Children: []*model.Step{step}}
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{w}))

	sess := s.engine.NewSession()
	defer sess.Close()
	require.NoError(t, sess.BeginTx(s.claimTxOptions()))
	_, err := sess.Exec("UPDATE repos SET active = active WHERE id = ?", repo.ID)
	require.NoError(t, err)
	require.NoError(t, addFlakeRun(sess, flakeRunOf(repo.ID, 900, "build", "c", "test-"))) // held until the rollback

	done := make(chan error, 1)
	go func() {
		step.State, w.State, p.Status = model.StatusSuccess, model.StatusSuccess, model.StatusSuccess
		step.Finished, w.Finished, p.Finished = 5, 5, 5
		_, err1 := other.WorkflowFinish(w)
		_, err2 := other.StepFinish(step, model.StatusRunning)
		_, err3 := other.PipelineFinish(p)
		done <- errors.Join(err1, err2, err3, other.CreatePipeline(&model.Pipeline{RepoID: repo.ID}))
	}()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Error("the pipelines wait for a run to be judged")
	}
	require.NoError(t, sess.Rollback())
	if t.Failed() {
		t.Log(<-done)
	}
}
