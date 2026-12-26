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
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/stats"
)

var statsTables = []any{
	new(model.Repo), new(model.Agent), new(model.Pipeline), new(model.RequestKey), new(model.PipelineConfig), new(model.Config), new(model.Workflow),
	new(model.Step), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput), new(model.LogEntry), new(model.ForgeStatus),
	new(model.Perm), new(model.Registry), new(model.Secret), new(model.Redirection), new(model.UnrunPush), new(model.SecretAsks), new(model.Cron),
	new(model.Job), new(model.ServerConfig), new(model.Pull), new(model.PullSync), new(model.PullAsk), new(model.PullLimit), new(model.PullThread), new(model.PullReviewSync), new(model.MainBreak), new(model.PullPerson), new(model.PullHistorySync),
	new(model.StatsPipeline), new(model.StatsDay),
	new(model.FlakeWorkflow), new(model.FlakeSeries), new(model.FlakeStep), new(model.FlakeFailure), new(model.FlakeDay),
	new(model.FlakeRepoDay), new(model.FlakeCode), new(model.FlakeLeft),
}

// The tables of a test that adds and reads alone.
var (
	statsOnly  = []any{new(model.Repo), new(model.StatsPipeline), new(model.StatsDay)}
	flakesOnly = []any{
		new(model.Repo), new(model.FlakeWorkflow), new(model.FlakeSeries), new(model.FlakeStep), new(model.FlakeFailure),
		new(model.FlakeDay), new(model.FlakeRepoDay), new(model.FlakeCode),
	}
)

// statsServers are two servers on one database: that of the environment, or a
// sqlite file. It has the tables given, or all of statsTables: fewer are made
// sooner.
func statsServers(t *testing.T, tables ...any) [2]*storage {
	t.Helper()
	if len(tables) == 0 {
		tables = statsTables
	}
	tables = append(slices.Clone(tables), new(model.PipelineNumber)) // with every pipeline
	tables = append(slices.Clone(tables), new(model.SettingsEntry))  // it goes with a repo
	driver, config := testDriverConfig()
	conns := 4
	if driver == "sqlite3" {
		config = filepath.Join(t.TempDir(), "stats.sqlite") + "?_busy_timeout=10000&_journal_mode=WAL"
		conns = 1
	}
	var servers [2]*storage
	for i := range servers {
		engine, err := xorm.NewEngine(driver, config)
		require.NoError(t, err)
		engine.SetMaxOpenConns(conns)
		servers[i] = &storage{engine: engine}
		t.Cleanup(func() { _ = engine.Close() })
	}
	for _, table := range tables {
		require.NoError(t, servers[0].engine.Sync(table))
	}
	t.Cleanup(func() { assert.NoError(t, servers[0].engine.DropTables(tables...)) })
	return servers
}

func newStatsRepo(t *testing.T, s *storage, name string) *model.Repo {
	t.Helper()
	repo := &model.Repo{UserID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name, Branch: "main", IsActive: true}
	require.NoError(t, s.CreateRepo(repo))
	return repo
}

// statsTestDay is a day of the past.
const statsTestDay = 20000 * model.DaySeconds

func statsDay(repoID int64, workflow string, seconds int64) *model.StatsDay {
	h := model.Histogram{}
	h.Observe(seconds)
	d := &model.StatsDay{
		RepoID: repoID, Scope: model.StatsWorkflows, Day: statsTestDay, Workflow: workflow, Arch: "amd64",
		Runs: 1, AgentS: seconds, Durations: h.Encode(),
	}
	d.SetKey()
	return d
}

func TestStatsAddOnce(t *testing.T) {
	s := statsServers(t)[0]
	repo := newStatsRepo(t, s, "r")
	add := func(id int64, days ...*model.StatsDay) bool {
		added, err := s.StatsAdd(t.Context(), &model.StatsPipeline{RepoID: repo.ID, Day: statsTestDay, PipelineID: id, Number: id, Title: "é ✓"}, days)
		require.NoError(t, err)
		return added
	}
	assert.True(t, add(1, statsDay(repo.ID, "build", 100)))
	assert.False(t, add(1, statsDay(repo.ID, "build", 100)), "counted already")
	// names a collation may take for the same
	assert.True(t, add(2, statsDay(repo.ID, "build", 50), statsDay(repo.ID, "Build", 7), statsDay(repo.ID, "build ", 8)))

	rows, err := s.StatsDays([]int64{repo.ID}, model.StatsWorkflows, statsTestDay, statsTestDay+1)
	require.NoError(t, err)
	took := make(map[string]int64)
	for _, d := range rows {
		took[d.Workflow] = d.AgentS
		if d.Workflow == "build" {
			assert.Equal(t, int64(2), d.Runs)
			h := model.Histogram{}
			h.AddEncoded(d.Durations)
			assert.Equal(t, int64(2), h.Count())
		}
	}
	assert.Equal(t, map[string]int64{"build": 150, "Build": 7, "build ": 8}, took) //nolint:gocritic // the space is the point
	rows, err = s.StatsDays([]int64{repo.ID}, model.StatsWorkflows, statsTestDay+1, statsTestDay+2)
	require.NoError(t, err)
	assert.Empty(t, rows, "of another day")

	// a repo gone keeps none, and none is counted of it
	require.NoError(t, s.DeleteRepo(repo))
	left, err := s.engine.Count(new(model.StatsPipeline))
	require.NoError(t, err)
	assert.Zero(t, left)
	assert.False(t, add(3, statsDay(repo.ID, "build", 1)))
	rows, err = s.StatsDays([]int64{repo.ID}, model.StatsWorkflows, 0, math.MaxInt64)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

// Two servers count the same pipelines of one day at once: each once.
func TestStatsAddConcurrent(t *testing.T) {
	servers := statsServers(t, statsOnly...)
	repo := newStatsRepo(t, servers[0], "r")
	const (
		pipelines = 40
	)
	var wg sync.WaitGroup
	var mu sync.Mutex
	added := 0
	for _, s := range servers {
		for worker := range 2 {
			wg.Go(func() {
				for i := range int64(pipelines) {
					id := i + 1
					if worker == 1 {
						id = pipelines - i
					}
					ok, err := s.StatsAdd(t.Context(), &model.StatsPipeline{RepoID: repo.ID, Day: statsTestDay, PipelineID: id},
						[]*model.StatsDay{statsDay(repo.ID, "a", id), statsDay(repo.ID, fmt.Sprint("w", id%3), id)})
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
	assert.Equal(t, pipelines, added)
	rows, err := servers[0].StatsDays([]int64{repo.ID}, model.StatsWorkflows, statsTestDay, statsTestDay+1)
	require.NoError(t, err)
	var runs, took int64
	for _, d := range rows {
		runs += d.Runs
		took += d.AgentS
	}
	assert.Equal(t, int64(2*pipelines), runs)
	assert.Equal(t, int64(pipelines*(pipelines+1)), took)
}

// seedEnds are the days statsSeed fills at either end of those it is given.
const seedEnds = 8

// statsSeed makes pipelines of every kind over the last days, today's among
// them, all created hours ago and ended since, but for those that run.
func statsSeed(t *testing.T, s *storage, days int64) {
	t.Helper()
	random := rand.New(rand.NewPCG(7, 7))
	agents := []*model.Agent{{Name: "amd", Platform: "linux/amd64"}, {Name: "arm", Platform: "linux/arm64/v8"}, {Name: "gone", Platform: "linux/arm64"}}
	for _, a := range agents {
		require.NoError(t, s.AgentCreate(a))
	}
	today, hoursAgo := model.StatsDayOf(time.Now().Unix()), time.Now().Add(-3*time.Hour).Unix()
	var steps int64

	// put stores a pipeline and its workflows as they are, created then
	put := func(p *model.Pipeline, created int64, workflows ...*model.Workflow) {
		require.NoError(t, s.CreatePipeline(p))
		p.Created = created
		_, err := s.engine.NoAutoTime().ID(p.ID).Cols("created").Update(p)
		require.NoError(t, err)
		pid := 0
		for _, w := range workflows {
			pid++
			w.PipelineID, w.PID = p.ID, pid
			ppid := pid
			for _, st := range w.Children {
				pid++
				steps++
				st.PipelineID, st.PID, st.PPID, st.UUID = p.ID, pid, ppid, fmt.Sprint("u", steps)
			}
		}
		if len(workflows) > 0 {
			require.NoError(t, s.WorkflowsCreate(workflows))
		}
	}
	workflow := func(name string, state model.StatusValue, started int64) *model.Workflow {
		seconds := 1 + random.Int64N(4000)
		if state == model.StatusSkipped || state == model.StatusPending {
			return &model.Workflow{Name: name, State: state}
		}
		w := &model.Workflow{Name: name, State: state, Started: started, Finished: started + seconds}
		agent := agents[random.IntN(len(agents))]
		w.AgentID = agent.ID
		if random.IntN(2) == 0 {
			w.Platform = agent.Platform
		}
		w.Children = []*model.Step{
			{Name: "clone", State: model.StatusSuccess, Type: model.StepTypeClone, Started: started, Finished: started + seconds/3},
			{Name: "test " + name, State: state, Type: model.StepTypeCommands, Started: started + seconds/3, Finished: started + seconds},
			{Name: "db", State: model.StatusSuccess, Type: model.StepTypeService, Started: started, Finished: started + seconds},
			{Name: "after", State: model.StatusSkipped, Type: model.StepTypeCommands},
		}
		if state == model.StatusRunning {
			w.Finished = 0
		}
		return w
	}
	last := func(created int64, workflows []*model.Workflow) int64 {
		for _, w := range workflows {
			created = max(created, w.Finished)
		}
		return created
	}

	for _, name := range []string{"one", "two"} {
		repo := newStatsRepo(t, s, name)
		for d := -days; d <= 0; d++ {
			if d >= seedEnds-days && d <= -seedEnds {
				continue // the days around the first and the last tell all there is
			}
			day := today + d*model.DaySeconds
			for i, created := range []int64{day, day + 1, day + model.DaySeconds/2, day + model.DaySeconds - 1} {
				if created > hoursAgo {
					continue
				}
				p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, Ref: fmt.Sprintf("refs/pull/%d/head", 1+random.IntN(9)), Author: "me", Title: "a title"}
				p.PullRequest = model.PullRequestOf(p.Event, p.Ref)
				if random.IntN(2) == 0 {
					p = &model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: []string{"main", "main", "dev"}[random.IntN(3)], Message: "a commit\n\nof more"}
				}
				outcome := []model.StatusValue{model.StatusSuccess, model.StatusSuccess, model.StatusFailure}[random.IntN(3)]
				ws := []*model.Workflow{
					workflow("build", model.StatusSuccess, created+5), workflow("Build", outcome, created+5),
					workflow("matrix", model.StatusSuccess, created+9), workflow("matrix", model.StatusSuccess, created+9),
				}
				p.Status = outcome
				switch kind := (int(d+days)*4 + i) % 11; kind {
				case 0: // superseded: part of it stopped, part never ran
					ws[2].State, ws[3] = model.StatusKilled, workflow("matrix", model.StatusSkipped, 0)
					p.Status, p.CancelInfo = model.StatusKilled, &model.CancelInfo{SupersededBy: 99}
				case 1: // killed by a user
					ws[1].State = model.StatusKilled
					p.Status, p.CancelInfo = model.StatusKilled, &model.CancelInfo{CanceledByUser: "me"}
				case 2: // a cancel before any ran
					ws = []*model.Workflow{workflow("build", model.StatusSkipped, 0)}
					p.Status, p.CancelInfo = model.StatusCanceled, &model.CancelInfo{SupersededBy: 99}
				case 3: // a config that does not parse
					ws, p.Status = nil, model.StatusError
				case 4: // declined
					ws, p.Status = nil, model.StatusDeclined
				case 5: // runs
					ws[1], p.Status = workflow("Build", model.StatusRunning, created+5), model.StatusRunning
				case 6: // canceled, an agent still stopping one
					ws[1] = workflow("Build", model.StatusRunning, created+5)
					p.Status, p.CancelInfo = model.StatusKilled, &model.CancelInfo{SupersededBy: 99}
				case 7: // approved a while after
					p.Reviewed = created + 3
				}
				if p.Finished = last(created+1, ws); p.Status == model.StatusRunning || p.Status == model.StatusDeclined {
					p.Finished = 0
				}
				put(p, created, ws...)
				if p.Status != model.StatusFailure {
					continue
				}
				// its failed workflow restarted, the others taken over: read
				// as they ended, or as they ran then
				restart := &model.Pipeline{RepoID: repo.ID, Event: p.Event, Branch: p.Branch, Ref: p.Ref, PullRequest: p.PullRequest, Parent: p.Number, PartialRestart: true, Status: model.StatusSuccess}
				for j, w := range ws {
					if j != 1 {
						restart.ReusedWorkflows = append(restart.ReusedWorkflows, &model.ReusedWorkflow{Name: w.Name, WorkflowID: w.ID, PipelineNumber: p.Number, State: w.State, AwaitsRerun: j == 2})
					}
				}
				again := []*model.Workflow{workflow("Build", model.StatusSuccess, created+600)}
				restart.Finished = max(p.Finished, last(created, again))
				put(restart, created, again...)
			}
		}
	}
	require.NoError(t, s.AgentDelete(agents[2]))
	// approved after days, its config does not parse
	for _, name := range []string{"one", "two"} {
		repo, err := s.GetRepoName("o/" + name)
		require.NoError(t, err)
		put(&model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", Status: model.StatusError, Started: hoursAgo, Finished: hoursAgo, Reviewed: hoursAgo},
			today-min(days, 10)*model.DaySeconds)
	}
}

// statsOf are the sums of the statistics by what they are of.
type statsOf map[string]*statsSum

type statsSum struct {
	runs, superseded, agentS, supersededS int64
	durations                             model.Histogram
}

func (s statsOf) at(format string, args ...any) *statsSum {
	key := fmt.Sprintf(format, args...)
	if s[key] == nil {
		s[key] = &statsSum{durations: model.Histogram{}}
	}
	return s[key]
}

// statsRaw sums the raw rows of the pipelines with the column since, in a way
// of its own, to be compared with what was counted.
func statsRaw(t *testing.T, s *storage, column string, since int64) statsOf {
	t.Helper()
	raw := make(statsOf)
	var pipelines []*model.Pipeline
	require.NoError(t, s.engine.Where(column+" >= ?", since).Find(&pipelines))
	var repos []*model.Repo
	require.NoError(t, s.engine.Find(&repos))
	branch := make(map[int64]string)
	for _, r := range repos {
		branch[r.ID] = r.Branch
	}
	var agents []*model.Agent
	require.NoError(t, s.engine.Find(&agents))
	platforms := make(map[int64]string)
	for _, a := range agents {
		platforms[a.ID] = a.Platform
	}
	for _, p := range pipelines {
		var workflows []*model.Workflow
		require.NoError(t, s.engine.Where("pipeline_id = ?", p.ID).Find(&workflows))
		var steps []*model.Step
		require.NoError(t, s.engine.Where("pipeline_id = ?", p.ID).Find(&steps))
		if !p.Status.IsDone() || p.Status == model.StatusDeclined ||
			slices.ContainsFunc(workflows, func(w *model.Workflow) bool { return w.State == model.StatusRunning }) {
			continue
		}
		superseded := p.CancelInfo != nil && p.CancelInfo.SupersededBy > 0
		day := time.Unix(p.Created, 0).UTC().Format(time.DateOnly)
		add := func(sum *statsSum, state model.StatusValue, seconds int64) {
			sum.runs++
			sum.agentS += seconds
			if superseded {
				sum.superseded++
				sum.supersededS += seconds
			}
			if state == model.StatusSuccess || state == model.StatusFailure {
				sum.durations.Observe(seconds)
			}
		}
		var total int64
		for _, w := range workflows {
			if w.Started == 0 {
				continue
			}
			platform := w.Platform
			if platform == "" {
				platform = platforms[w.AgentID]
			}
			arch := "unknown"
			if platform != "" {
				arch = strings.Split(platform, "/")[1]
			}
			total += w.Finished - w.Started
			add(raw.at("workflow %d %s %s %s", p.RepoID, day, w.Name, arch), w.State, w.Finished-w.Started)
			for _, st := range steps {
				if st.PPID == w.PID && st.Name != "db" && st.Started > 0 {
					add(raw.at("step %d %s %s %s %s", p.RepoID, day, w.Name, st.Name, arch), st.State, st.Finished-st.Started)
				}
			}
		}
		verdict, trunk := int64(-1), "no"
		if p.Parent == 0 && p.CancelInfo == nil {
			if len(workflows) > 0 {
				verdict = p.Finished - max(p.Created, p.Reviewed)
			}
			if p.Event == model.EventPush && p.Branch == branch[p.RepoID] {
				trunk = "green"
				if p.Status != model.StatusSuccess {
					trunk = "red"
				}
			}
		}
		sum := raw.at("pipeline %d %d %s %s pr=%s verdict=%d trunk=%s", p.RepoID, p.Number, day, p.Event, p.PullRequest, verdict, trunk)
		sum.runs, sum.agentS = 1, total
		event := raw.at("event %d %s %s", p.RepoID, day, p.Event)
		event.runs++
		event.agentS += total
		if verdict >= 0 {
			event.durations.Observe(verdict)
		}
		if superseded {
			sum.superseded, sum.supersededS = 1, total
			event.superseded++
			event.supersededS += total
		}
	}
	return raw
}

// statsCounted reads what was counted, as statsRaw sums it.
func statsCounted(t *testing.T, s *storage) statsOf {
	t.Helper()
	counted := make(statsOf)
	date := func(day int64) string { return time.Unix(day, 0).UTC().Format(time.DateOnly) }
	var days []*model.StatsDay
	require.NoError(t, s.engine.Find(&days))
	for _, d := range days {
		key := fmt.Sprintf("workflow %d %s %s %s", d.RepoID, date(d.Day), d.Workflow, d.Arch)
		switch d.Scope {
		case model.StatsWorkflows:
		case model.StatsEvents:
			key = fmt.Sprintf("event %d %s %s", d.RepoID, date(d.Day), d.Event)
		default:
			key = fmt.Sprintf("step %d %s %s %s %s", d.RepoID, date(d.Day), d.Workflow, d.Step, d.Arch)
		}
		sum := counted.at("%s", key)
		assert.Zero(t, sum.runs, "one row of a key")
		*sum = statsSum{d.Runs, d.SupersededRuns, d.AgentS, d.SupersededS, sum.durations}
		sum.durations.AddEncoded(d.Durations)
	}
	var pipelines []*model.StatsPipeline
	require.NoError(t, s.engine.Find(&pipelines))
	for _, p := range pipelines {
		trunk := "no"
		if p.Trunk {
			trunk = map[bool]string{true: "red", false: "green"}[p.Red]
		}
		sum := counted.at("pipeline %d %d %s %s pr=%s verdict=%d trunk=%s", p.RepoID, p.Number, date(p.Day), p.Event, p.PullRequest, p.VerdictS, trunk)
		sum.runs, sum.agentS = 1, p.AgentS
		if p.Superseded {
			sum.superseded, sum.supersededS = 1, p.AgentS
		}
	}
	return counted
}

// statsRunners run the jobs of the statistics on the servers, until the test
// ends; none is queued.
func statsRunners(t *testing.T, servers ...*storage) []*jobs.Runner {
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
		require.NoError(t, stats.Register(r, server))
		runners = append(runners, r)
		wg.Go(func() { r.Run(ctx) })
	}
	return runners
}

// statsSettled waits until no job is left but those of pipelines that did not
// end whole, each run once at least; none failed.
func statsSettled(t *testing.T, s *storage) {
	t.Helper()
	require.Eventually(t, func() bool {
		n, err := s.engine.Where("kind <> ? OR attempts = 0", stats.KindPipeline).Count(new(model.Job))
		return err == nil && n == 0
	}, 60*time.Second, 20*time.Millisecond)
	failed, err := s.engine.Where("state = ? OR failures > 0", model.JobFailed).Count(new(model.Job))
	require.NoError(t, err)
	assert.Zero(t, failed, "no job failed")
}

// The history alone, with no job of a pipeline, sums as the raw rows of its
// days do; begun anew, it counts none again, though the pipelines deleted
// since took their time.
func TestStatsHistoryAlone(t *testing.T) {
	s := statsServers(t)[0]
	statsSeed(t, s, 30)
	since := model.StatsDayOf(time.Now().Unix()) - model.StatsHistoryDays*model.DaySeconds
	raw := statsRaw(t, s, "created", since)
	require.Greater(t, len(raw), 300)
	runner := statsRunners(t, s)[0]
	for range 2 {
		_, err := runner.Enqueue(stats.KindHistory, "history", struct{}{}, 0)
		require.NoError(t, err)
		statsSettled(t, s)
		history, err := s.BackfillGet(model.StatsHistory)
		require.NoError(t, err)
		assert.True(t, history.Done)
		assert.Equal(t, since, history.Whole)
		assert.Equal(t, raw, statsCounted(t, s))

		require.NoError(t, s.ServerConfigDelete(model.StatsHistory))
		var ids []int64
		require.NoError(t, s.engine.Table("pipelines").Cols("id").Desc("id").Limit(20).Find(&ids))
		for _, id := range ids {
			require.NoError(t, s.DeletePipeline(&model.Pipeline{ID: id}))
		}
	}
}

// A disk that is full answers what is read: the history waits for room, and
// passes over no pipeline meanwhile.
func TestStatsHistoryDiskFull(t *testing.T) {
	s := statsServers(t)[0]
	if s.engine.Dialect().URI().DBType != schemas.SQLITE {
		t.Skip("the size of the database is bound on sqlite alone")
	}
	statsSeed(t, s, 6)
	raw := statsRaw(t, s, "created", 0)
	// written before: the progress alone would find no room otherwise
	require.NoError(t, s.BackfillSet(model.StatsHistory, model.Backfill{}))
	var pages, bound int64
	_, err := s.engine.SQL("PRAGMA page_count").Get(&pages)
	require.NoError(t, err)
	runner := statsRunners(t, s)[0]
	_, err = runner.Enqueue(stats.KindHistory, "history", struct{}{}, time.Second)
	require.NoError(t, err)
	_, err = s.engine.SQL(fmt.Sprintf("PRAGMA max_page_count = %d", pages+3)).Get(&bound)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		n, err := s.engine.Where("failures > 0").Count(new(model.Job))
		return err == nil && n == 1
	}, 20*time.Second, 20*time.Millisecond, "the run fails")
	history, err := s.BackfillGet(model.StatsHistory)
	require.NoError(t, err)
	assert.Zero(t, history, "nothing is told done")

	_, err = s.engine.SQL("PRAGMA max_page_count = 1000000").Get(&bound)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		history, err := s.BackfillGet(model.StatsHistory)
		return err == nil && history.Done
	}, 20*time.Second, 20*time.Millisecond)
	assert.Equal(t, raw, statsCounted(t, s))
}

// A pipeline whose row the database refuses keeps none of the others.
func TestStatsHistoryRowRefused(t *testing.T) {
	s := statsServers(t)[0]
	repo := newStatsRepo(t, s, "r")
	for range 3 {
		p := &model.Pipeline{RepoID: repo.ID, Status: model.StatusSuccess, Event: model.EventPush, Finished: 1}
		require.NoError(t, s.CreatePipeline(p))
	}
	trigger := "CREATE TRIGGER refuses BEFORE INSERT ON stats_pipelines "
	switch s.engine.Dialect().URI().DBType {
	case schemas.SQLITE:
		trigger += "WHEN NEW.pipeline_id = 2 BEGIN SELECT RAISE(ABORT, 'refused'); END"
	case schemas.MYSQL:
		trigger += "FOR EACH ROW IF NEW.pipeline_id = 2 THEN SIGNAL SQLSTATE '22001'; END IF"
	default:
		t.Skip("no trigger for this database")
	}
	_, err := s.engine.Exec(trigger)
	require.NoError(t, err)
	_, err = statsRunners(t, s)[0].Enqueue(stats.KindHistory, "history", struct{}{}, 0)
	require.NoError(t, err)
	statsSettled(t, s)
	history, err := s.BackfillGet(model.StatsHistory)
	require.NoError(t, err)
	assert.True(t, history.Done)
	var ids []int64
	require.NoError(t, s.engine.Table("stats_pipelines").Cols("pipeline_id").Asc("pipeline_id").Find(&ids))
	assert.Equal(t, []int64{1, 3}, ids)
}

// The hourly job alone counts those that ended in the last days, whenever they
// were created.
func TestStatsMissedAlone(t *testing.T) {
	s := statsServers(t)[0]
	statsSeed(t, s, 6)
	raw := statsRaw(t, s, "finished", time.Now().Add(-3*24*time.Hour).Unix())
	day := time.Now().UTC().AddDate(0, 0, -6).Format(time.DateOnly)
	require.Contains(t, raw, fmt.Sprintf("event 1 %s push", day), "one created before those days")
	_, err := statsRunners(t, s)[0].Enqueue(stats.KindMissed, "missed", struct{}{}, 0)
	require.NoError(t, err)
	statsSettled(t, s)
	assert.Equal(t, raw, statsCounted(t, s))
}

// The history counted by two servers, while each pipeline is queued as if it
// ended just now, counts each once.
func TestStatsHistoryAmongLive(t *testing.T) {
	servers := statsServers(t)
	s := servers[0]
	statsSeed(t, s, 14)
	runners := statsRunners(t, servers[:]...)
	var ids []int64
	require.NoError(t, s.engine.Table("pipelines").Cols("id").Find(&ids))
	var live sync.WaitGroup
	for i, r := range runners {
		live.Go(func() {
			// due as the first of the others are
			_, err := r.Enqueue(stats.KindHistory, "history", struct{}{}, 2*time.Second)
			assert.NoError(t, err)
			for n := range ids {
				id := ids[n]
				if i == 1 { // the other way round
					id = ids[len(ids)-1-n]
				}
				assert.NoError(t, stats.Enqueue(r, id))
			}
		})
	}
	live.Wait()
	statsSettled(t, s)
	assert.Equal(t, statsRaw(t, s, "created", 0), statsCounted(t, s))
}

// A repo is there until its statistics are deleted, to be deleted again.
func TestStatsDeletedWithRepo(t *testing.T) {
	s := statsServers(t)[0]
	repo := newStatsRepo(t, s, "r")
	_, err := s.StatsAdd(t.Context(), &model.StatsPipeline{RepoID: repo.ID, Day: statsTestDay, PipelineID: 1}, []*model.StatsDay{statsDay(repo.ID, "w", 1)})
	require.NoError(t, err)
	rename := func(from, to string) {
		_, err := s.engine.Exec("ALTER TABLE " + from + " RENAME TO " + to)
		require.NoError(t, err)
	}
	rename("stats_days", "stats_days_away")
	require.Error(t, s.DeleteRepo(repo))
	rename("stats_days_away", "stats_days")
	_, err = s.GetRepo(repo.ID)
	require.NoError(t, err)

	require.NoError(t, s.DeleteRepo(repo))
	for _, table := range []any{new(model.Repo), new(model.StatsPipeline), new(model.StatsDay)} {
		n, err := s.engine.Count(table)
		require.NoError(t, err)
		assert.Zero(t, n, "%T", table)
	}
}

// More rows than one statement takes, of many scopes, are added to those
// stored each.
func TestStatsAddMany(t *testing.T) {
	s := statsServers(t, statsOnly...)[0]
	repo := newStatsRepo(t, s, "r")
	const scopes, steps = 7, 40
	for id := range int64(2) {
		var days []*model.StatsDay
		for w := range scopes {
			for step := range steps + int(id) { // one more the second time
				d := statsDay(repo.ID, fmt.Sprint("w", w), 5)
				d.Scope, d.Step = model.StatsSteps(d.Workflow), fmt.Sprint("s", step)
				d.SetKey()
				days = append(days, d)
			}
		}
		added, err := s.StatsAdd(t.Context(), &model.StatsPipeline{RepoID: repo.ID, Day: statsTestDay, PipelineID: id + 1}, days)
		require.NoError(t, err)
		require.True(t, added)
	}
	for w := range scopes {
		rows, err := s.StatsDays([]int64{repo.ID}, model.StatsSteps(fmt.Sprint("w", w)), statsTestDay, statsTestDay+1)
		require.NoError(t, err)
		require.Len(t, rows, steps+1)
		for _, d := range rows {
			want := int64(2)
			if d.Step == fmt.Sprint("s", steps) {
				want = 1
			}
			assert.Equal(t, want, d.Runs, d.Step)
			assert.Equal(t, 5*want, d.AgentS, d.Step)
		}
	}
}

// What is read of the pipelines counted: only of the repos and days asked.
func TestStatsPipelinesRead(t *testing.T) {
	s := statsServers(t, statsOnly...)[0]
	one, two, other := newStatsRepo(t, s, "one"), newStatsRepo(t, s, "two"), newStatsRepo(t, s, "other")
	id := int64(0)
	add := func(repo *model.Repo, on int64, p model.StatsPipeline) {
		id++
		p.RepoID, p.Day, p.PipelineID, p.Number = repo.ID, on, id, id*10
		added, err := s.StatsAdd(t.Context(), &p, nil)
		require.NoError(t, err)
		require.True(t, added)
	}
	pull := func(number, title string, took int64, superseded bool) model.StatsPipeline {
		return model.StatsPipeline{Event: model.EventPull, PullRequest: number, Title: title, Author: "a", AgentS: took, Superseded: superseded, VerdictS: took}
	}
	add(one, statsTestDay-model.DaySeconds, pull("7", "before", 9000, false))
	add(one, statsTestDay, pull("7", "é old", 10, true))
	add(one, statsTestDay+model.DaySeconds, pull("7", "é ✓", 20, false))
	add(two, statsTestDay, pull("7", "of two", 25, false))
	add(two, statsTestDay, pull("8", "small", 1, false))
	add(two, statsTestDay, pull("9", "as long", 25, false))
	add(other, statsTestDay, pull("7", "not asked", 9000, false))
	add(two, statsTestDay+2*model.DaySeconds, pull("7", "after", 9000, false))
	add(one, statsTestDay, model.StatsPipeline{Event: model.EventPush, AgentS: 9000, VerdictS: model.StatsNoVerdict, Trunk: true, Red: true})
	add(one, statsTestDay, model.StatsPipeline{Event: model.EventPush, VerdictS: 3})
	add(other, statsTestDay, model.StatsPipeline{Event: model.EventPush, Trunk: true})

	repos, from, to := []int64{one.ID, two.ID}, int64(statsTestDay), int64(statsTestDay+2*model.DaySeconds)
	pulls, err := s.StatsPulls(repos, from, to, 2)
	require.NoError(t, err)
	assert.Equal(t, []*model.StatsPull{
		{RepoID: one.ID, PullRequest: "7", Runs: 2, AgentS: 30, SupersededS: 10, Day: statsTestDay + model.DaySeconds, PipelineID: 3, Title: "é ✓", Author: "a"},
		{RepoID: two.ID, PullRequest: "9", Runs: 1, AgentS: 25, Day: statsTestDay, PipelineID: 6, Title: "as long", Author: "a"},
	}, pulls)

	trunk, err := s.StatsTrunk(repos, from, to)
	require.NoError(t, err)
	require.Len(t, trunk, 1)
	assert.True(t, trunk[0].Red)
	assert.Equal(t, int64(90), trunk[0].Number)

	slowest, err := s.StatsSlowest(repos, from, to)
	require.NoError(t, err)
	require.Len(t, slowest, 3, "two took as long")
	assert.Equal(t, []int64{30, 40, 60}, []int64{slowest[0].Number, slowest[1].Number, slowest[2].Number})
	assert.Equal(t, int64(20), slowest[0].VerdictS)
}

func TestStatsUncounted(t *testing.T) {
	s := statsServers(t)[0]
	repo := newStatsRepo(t, s, "r")
	put := func(status model.StatusValue, finished int64, workflow model.StatusValue) int64 {
		p := &model.Pipeline{RepoID: repo.ID, Status: status, Finished: finished}
		require.NoError(t, s.CreatePipeline(p))
		require.NoError(t, s.WorkflowsCreate([]*model.Workflow{{PipelineID: p.ID, PID: 1, Name: "w", State: workflow}}))
		return p.ID
	}
	first := put(model.StatusSuccess, 100, model.StatusSuccess)
	put(model.StatusRunning, 0, model.StatusRunning)
	put(model.StatusKilled, 100, model.StatusRunning)
	put(model.StatusDeclined, 100, model.StatusSuccess)
	second := put(model.StatusSuccess, 200, model.StatusSuccess)
	last := put(model.StatusKilled, 100, model.StatusKilled)

	uncounted := func(since, beforeID, endedBefore int64, limit int) []int64 {
		t.Helper()
		pipelines, err := s.StatsUncounted(t.Context(), since, beforeID, endedBefore, limit)
		require.NoError(t, err)
		return idsOf(pipelines)
	}
	assert.Equal(t, []int64{last, first}, uncounted(1, math.MaxInt64, 200, 10), "ended whole, before; the newest first")
	assert.Equal(t, []int64{last}, uncounted(1, math.MaxInt64, 200, 1))
	assert.Equal(t, []int64{first}, uncounted(1, last, 200, 10))
	assert.Empty(t, uncounted(time.Now().Unix()+100, math.MaxInt64, 200, 10), "created since")

	missed := func(from, before int64) []int64 {
		t.Helper()
		pipelines, err := s.StatsMissed(t.Context(), from, before, 0, 10)
		require.NoError(t, err)
		return idsOf(pipelines)
	}
	assert.Equal(t, []int64{second, last, first}, missed(100, 201), "the last to end first")
	assert.Equal(t, []int64{second}, missed(101, 201))
	assert.Equal(t, []int64{last, first}, missed(0, 200))
	at, err := s.StatsMissed(t.Context(), 0, 200, second, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{last, first}, idsOf(at), "the one below which it goes on is not told again")
	at, err = s.StatsMissed(t.Context(), 0, 200, second+1, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{second, last, first}, idsOf(at), "ended at the same time")
	left, err := s.StatsLeft(t.Context(), 1, 200)
	require.NoError(t, err)
	assert.Equal(t, int64(2), left)

	p, err := s.GetPipeline(first)
	require.NoError(t, err)
	_, err = s.StatsAdd(t.Context(), &model.StatsPipeline{RepoID: repo.ID, Day: model.StatsDayOf(p.Created), PipelineID: first}, nil)
	require.NoError(t, err)
	assert.Equal(t, []int64{last}, uncounted(1, math.MaxInt64, 200, 10), "one counted is not told again")
	assert.Equal(t, []int64{last}, missed(0, 200))

	ctx, stop := context.WithCancelCause(t.Context())
	stop(nil)
	_, err = s.StatsUncounted(ctx, 1, math.MaxInt64, 200, 10)
	require.ErrorIs(t, err, context.Canceled)
	_, err = s.StatsMissed(ctx, 1, 200, 0, 10)
	require.ErrorIs(t, err, context.Canceled)
}

func idsOf(pipelines []*model.Pipeline) []int64 {
	ids := make([]int64, 0, len(pipelines))
	for _, p := range pipelines {
		ids = append(ids, p.ID)
	}
	return ids
}
