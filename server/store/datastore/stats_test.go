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

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/stats"
)

var statsTables = []any{
	new(model.Repo), new(model.Agent), new(model.Pipeline), new(model.PipelineConfig), new(model.Config), new(model.Workflow),
	new(model.Step), new(model.StepCause), new(model.StepTests), new(model.TestResult), new(model.LogEntry), new(model.ForgeStatus),
	new(model.Perm), new(model.Registry), new(model.Secret), new(model.Redirection),
	new(model.Job), new(model.ServerConfig), new(model.StatsPipeline), new(model.StatsDay),
}

// statsServers are two servers on one database: that of the environment, or a
// sqlite file.
func statsServers(t *testing.T) [2]*storage {
	t.Helper()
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
	for _, table := range statsTables {
		require.NoError(t, servers[0].engine.Sync(table))
	}
	t.Cleanup(func() { assert.NoError(t, servers[0].engine.DropTables(statsTables...)) })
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
	servers := statsServers(t)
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

// statsSeed makes pipelines of every kind over the last 30 days, today's
// among them.
func statsSeed(t *testing.T, s *storage) {
	t.Helper()
	random := rand.New(rand.NewPCG(7, 7))
	agents := []*model.Agent{{Name: "amd", Platform: "linux/amd64"}, {Name: "arm", Platform: "linux/arm64/v8"}, {Name: "gone", Platform: "linux/arm64"}}
	for _, a := range agents {
		require.NoError(t, s.AgentCreate(a))
	}
	today := model.StatsDayOf(time.Now().Unix())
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
		for d := int64(-30); d <= 0; d++ {
			day := today + d*model.DaySeconds
			for i, created := range []int64{day, day + 1, day + model.DaySeconds/2, day + model.DaySeconds - 1} {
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
				switch kind := (int(d+30)*4 + i) % 11; kind {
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

// statsRaw sums the raw rows of the pipelines created since, in a way of its
// own, to be compared with what was counted.
func statsRaw(t *testing.T, s *storage, since int64) statsOf {
	t.Helper()
	raw := make(statsOf)
	var pipelines []*model.Pipeline
	require.NoError(t, s.engine.Where("created >= ?", since).Find(&pipelines))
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
					add(raw.at("step %d %s %s %s", p.RepoID, day, w.Name, st.Name), st.State, st.Finished-st.Started)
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
			key = fmt.Sprintf("step %d %s %s %s", d.RepoID, date(d.Day), d.Workflow, d.Step)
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

// The history counted by two servers, while each pipeline is queued as if it
// ended just now, sums as the raw rows do; so it does counted again, and with
// pipelines deleted since.
func TestStatsHistoryAsRaw(t *testing.T) {
	servers := statsServers(t)
	s := servers[0]
	statsSeed(t, s)
	since := model.StatsDayOf(time.Now().Unix()) - stats.HistoryDays*model.DaySeconds
	raw := statsRaw(t, s, since)
	require.Greater(t, len(raw), 300)

	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop(nil)
	var runners [2]*jobs.Runner
	for i, server := range servers {
		r, err := jobs.New(server, jobs.Options{Poll: 20 * time.Millisecond})
		require.NoError(t, err)
		require.NoError(t, stats.Register(r, server))
		runners[i] = r
		wg.Go(func() { r.Run(ctx) })
		wg.Go(func() { stats.Run(ctx, r, server) })
	}
	var ids []int64
	require.NoError(t, s.engine.Table("pipelines").Cols("id").Where("created >= ?", since).Find(&ids))
	queue := func() {
		var live sync.WaitGroup
		for i, r := range runners {
			live.Go(func() {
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
	}
	// settled: only the pipelines that did not end whole wait
	settled := func() {
		t.Helper()
		require.Eventually(t, func() bool {
			since, err := stats.CountedSince(s)
			if err != nil || since == 0 {
				return false
			}
			n, err := s.engine.Where("kind <> ? OR attempts = 0", stats.KindPipeline).Count(new(model.Job))
			return err == nil && n == 0
		}, 60*time.Second, 50*time.Millisecond)
		failed, err := s.engine.Where("state = ? OR failures > 0", model.JobFailed).Count(new(model.Job))
		require.NoError(t, err)
		assert.Zero(t, failed, "no job failed")
	}
	queue()
	settled()
	counted, err := stats.CountedSince(s)
	require.NoError(t, err)
	assert.Equal(t, since, counted)
	assert.Equal(t, raw, statsCounted(t, s))

	// queued again, the history started anew: nothing is counted twice
	require.NoError(t, s.ServerConfigDelete("stats-history"))
	_, err = runners[0].Enqueue(stats.KindHistory, "history", struct{}{}, 0)
	require.NoError(t, err)
	queue()
	settled()
	assert.Equal(t, raw, statsCounted(t, s))

	// the time of a pipeline deleted was spent
	for _, id := range ids[:20] {
		require.NoError(t, s.DeletePipeline(&model.Pipeline{ID: id}))
	}
	queue()
	settled()
	assert.Equal(t, raw, statsCounted(t, s))
}

// What is read of the pipelines counted: only of the repos and days asked.
func TestStatsPipelinesRead(t *testing.T) {
	s := statsServers(t)[0]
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
	put(model.StatusSuccess, 200, model.StatusSuccess)
	last := put(model.StatusKilled, 100, model.StatusKilled)

	ids, err := s.StatsUncounted(1, math.MaxInt64, 200, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{last, first}, ids, "ended whole, before; the newest first")
	ids, err = s.StatsUncounted(1, last, 200, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{first}, ids)
	ids, err = s.StatsUncounted(time.Now().Unix()+100, math.MaxInt64, 200, 10)
	require.NoError(t, err)
	assert.Empty(t, ids, "created since")

	p, err := s.GetPipeline(first)
	require.NoError(t, err)
	_, err = s.StatsAdd(t.Context(), &model.StatsPipeline{RepoID: repo.ID, Day: model.StatsDayOf(p.Created), PipelineID: first}, nil)
	require.NoError(t, err)
	ids, err = s.StatsUncounted(1, math.MaxInt64, 200, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{last}, ids, "one counted is not told again")
}
