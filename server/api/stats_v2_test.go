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

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// maxStatsQueries are the most statements a request for the statistics of the
// user's repos runs, however much was counted: the user; how far back was
// counted; the user's repos, their newest pipelines and the permissions; the
// days of the workflows and of the events, the pushes to the default branches,
// the slowest pipelines, the pull requests and their titles, and the steps of
// the workflow that slowed.
const maxStatsQueries = 12

// statsNow is an hour into Wednesday, 2 December 2026, UTC.
var statsNow = time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)

// statsRun is a pipeline counted, with one workflow of one step, test, that
// took as long, or of the steps.
type statsRun struct {
	repo     *model.Repo
	ago      int64 // days before today
	workflow string
	seconds  int64
	p        model.StatsPipeline
	steps    map[string]int64 // seconds
}

// counted counts the runs, numbered from 1.
func (env *eventsV2Env) counted(t *testing.T, runs ...statsRun) {
	t.Helper()
	for i, r := range runs {
		id := int64(i + 1)
		p := r.p
		p.RepoID, p.PipelineID, p.Number, p.AgentS = r.repo.ID, id, id, r.seconds
		p.Day = model.StatsDayOf(statsNow.Unix()) - r.ago*model.DaySeconds
		p.Finished = p.Day + r.seconds
		h := model.Histogram{}
		h.Observe(r.seconds)
		row := model.StatsDay{RepoID: p.RepoID, Day: p.Day, Runs: 1, AgentS: r.seconds, Durations: h.Encode()}
		if p.Superseded {
			row.SupersededRuns, row.SupersededS, row.Durations = 1, r.seconds, nil
		}
		workflow, event := row, row
		workflow.Scope, workflow.Workflow, workflow.Arch = model.StatsWorkflows, r.workflow, "arm64"
		event.Scope, event.Event, event.Durations = model.StatsEvents, p.Event, nil
		if p.VerdictS != model.StatsNoVerdict {
			h = model.Histogram{}
			h.Observe(p.VerdictS)
			event.Durations = h.Encode()
		}
		days := []*model.StatsDay{&workflow, &event}
		if r.steps == nil {
			r.steps = map[string]int64{"test": r.seconds}
		}
		for name, seconds := range r.steps {
			step := row
			step.Scope, step.Workflow, step.Step = model.StatsSteps(r.workflow), r.workflow, name
			if !p.Superseded {
				h = model.Histogram{}
				h.Observe(seconds)
				step.AgentS, step.Durations = seconds, h.Encode()
			}
			days = append(days, &step)
		}
		for _, d := range days {
			d.SetKey()
		}
		added, err := env.store.StatsAdd(t.Context(), &p, days)
		require.NoError(t, err)
		require.True(t, added)
	}
}

func newStatsEnv(t *testing.T) *eventsV2Env {
	t.Helper()
	env := newEventsV2Env(t)
	env.views.Now = func() time.Time { return statsNow }
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	return env
}

func (env *eventsV2Env) countedSince(t *testing.T, day time.Time) {
	t.Helper()
	require.NoError(t, env.store.ServerConfigSet(model.StatsHistory, fmt.Sprintf(`{"since":%d,"whole":%d,"done":true}`, day.Unix(), day.Unix())))
}

func weekOf(from string, agentS, supersededS, runs, supersededRuns int64) view.StatsWeek {
	return view.StatsWeek{From: from, AgentS: &agentS, SupersededS: &supersededS, Runs: &runs, SupersededRuns: &supersededRuns}
}

// newCountedEnv has runs of today, of each of the last weeks, and of just before
// the four of them, all counted since 2 November.
func newCountedEnv(t *testing.T) *eventsV2Env {
	t.Helper()
	env := newStatsEnv(t)
	env.countedSince(t, statsNow.AddDate(0, 0, -30).Truncate(24*time.Hour))
	pull := func(number, title string, verdict int64) model.StatsPipeline {
		return model.StatsPipeline{Event: model.EventPull, PullRequest: number, Title: title, Author: "me", VerdictS: verdict}
	}
	superseded := pull("7", "seven", model.StatsNoVerdict)
	superseded.Superseded = true
	push := func(red bool) model.StatsPipeline {
		return model.StatsPipeline{Event: model.EventPush, VerdictS: 40, Trunk: true, Red: red}
	}
	runs := []statsRun{
		{env.mine, 0, "build", 1000000, pull("7", "today's", 5), nil},
		{env.mine, 1, "build", 50, pull("7", "seven, renamed", 100), nil},
		{env.mine, 2, "build", 30, superseded, nil},
		{env.mine, 7, "build", 50, pull("8", "eight", 300), nil},
		{env.mine, 8, "build", 40, push(true), nil},
		{env.mine, 3, "build", 40, push(true), nil},
		{env.mine, 2, "build", 40, push(false), nil},
		{env.mine, 28, "docs", 10, pull("7", "seven", 60), nil},
		{env.mine, 29, "docs", 1000000, pull("7", "too old", 60), nil},
		{env.theirs, 1, "secret", 7777, pull("1", "of others", 60), nil},
	}
	slices.Reverse(runs) // the oldest is counted first
	env.counted(t, runs...)
	return env
}

func TestStatsV2(t *testing.T) {
	env := newCountedEnv(t)
	r := fetchJSON[view.StatsReport](t, env, "/api/v2/stats")
	assert.Equal(t, view.StatsRange{From: "2026-11-04", To: "2026-12-01", CountedSince: "2026-11-02", HistoryFrom: "2026-11-02"}, r.StatsRange)
	require.Len(t, r.Total.AgentS, 28)
	assert.Equal(t, int64(10), r.Total.AgentS[0], "the first day")
	assert.Equal(t, []int64{40, 50, 0, 0, 0, 40, 70, 50}, r.Total.AgentS[20:], "the last eight, up to yesterday")
	assert.Equal(t, []int64{0, 0, 0, 0, 0, 0, 30, 0}, r.Total.SupersededS[20:])
	assert.Equal(t, []int64{1, 1, 0, 0, 0, 1, 2, 1}, r.Total.Pipelines[20:])

	require.Len(t, r.Workflows, 2, "none of a repo the user may not read")
	build := r.Workflows[0]
	assert.Equal(t, "build", build.Name)
	assert.Equal(t, int64(6), build.Runs)
	assert.Equal(t, int64(1), build.SupersededRuns)
	assert.Equal(t, int64(40), *build.P50S, "of 40, 40, 50, 50: the one superseded is none")
	assert.Equal(t, int64(40), *build.P50PrevS)
	assert.Nil(t, build.P50DayS[0], "no run that day")
	assert.Equal(t, int64(50), *build.P50DayS[27])

	require.Len(t, r.Events, 2)
	assert.Equal(t, "pull_request", r.Events[0].Event)
	assert.Equal(t, int64(4), r.Events[0].Runs)
	require.Len(t, r.Archs, 1)
	assert.Equal(t, "arm64", r.Archs[0].Arch)

	require.Len(t, r.Repos, 1)
	mine := r.Repos[0]
	assert.Equal(t, "me/mine", mine.Repo)
	assert.Equal(t, "main", mine.DefaultBranch)
	assert.Equal(t, int64(4), mine.Verdict.WeekRuns)
	assert.Equal(t, int64(40), *mine.Verdict.P50S, "of 40, 40, 100, 300")
	assert.Equal(t, int64(300), *mine.Verdict.P90S)
	assert.Equal(t, int64(300), *mine.Verdict.MaxS)
	assert.Equal(t, int64(7), mine.Verdict.MaxPipeline)
	assert.Equal(t, view.StatsRed{Count: 1, Of: 2, PrevCount: new(int64(1)), PrevOf: new(int64(1))}, mine.Red)
	require.Len(t, mine.DefaultBranchRuns, 3)
	assert.Equal(t, int64(6), mine.DefaultBranchRuns[0].Number, "the oldest first")
	assert.Equal(t, []view.StatsWeek{
		weekOf("2026-11-04", 10, 0, 1, 0), weekOf("2026-11-11", 0, 0, 0, 0),
		weekOf("2026-11-18", 40, 0, 1, 0), weekOf("2026-11-25", 210, 30, 5, 1),
	}, mine.Weeks)

	// counted from the second day of the second week on
	env.countedSince(t, time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC))
	mine = fetchJSON[view.StatsReport](t, env, "/api/v2/stats").Repos[0]
	assert.Equal(t, []view.StatsWeek{
		{From: "2026-11-04"}, {From: "2026-11-11"}, weekOf("2026-11-18", 40, 0, 1, 0), weekOf("2026-11-25", 210, 30, 5, 1),
	}, mine.Weeks, "no number of a week not all counted")
	assert.Equal(t, int64(1), *mine.Red.PrevOf)
	env.countedSince(t, time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC))
	mine = fetchJSON[view.StatsReport](t, env, "/api/v2/stats").Repos[0]
	assert.Equal(t, view.StatsRed{Count: 1, Of: 2}, mine.Red)
	assert.Nil(t, mine.Weeks[2].Runs)
	assert.Equal(t, int64(5), *mine.Weeks[3].Runs)
	env.countedSince(t, statsNow.AddDate(0, 0, -30).Truncate(24*time.Hour))

	require.Len(t, r.Pulls, 2)
	assert.Equal(t, view.StatsPull{
		RepoID: env.mine.ID, Number: 7, Title: "seven, renamed", Author: "me", AgentS: 90, SupersededS: 30, Runs: 3,
	}, r.Pulls[0], "with the title of its newest pipeline")

	steps := fetchJSON[view.StatsSteps](t, env, "/api/v2/stats/steps?workflow=build&repo=me/mine")
	require.Len(t, steps.Steps, 1)
	assert.Equal(t, "test", steps.Steps[0].Name)
	assert.Equal(t, build.StatsSums, steps.Steps[0].StatsSums)
	assert.Equal(t, build.StatsMedians, steps.Steps[0].StatsMedians)
	assert.Empty(t, fetchJSON[view.StatsSteps](t, env, "/api/v2/stats/steps?workflow=none&repo=me/mine").Steps)

	resp := env.fetch(t, "/api/v2/stats")
	etag := resp.Header.Get("ETag")
	resp.Body.Close()
	resp = env.fetch(t, "/api/v2/stats", "If-None-Match", etag)
	resp.Body.Close()
	assert.Equal(t, http.StatusNotModified, resp.StatusCode)
}

// How far the count of the pipelines from before the server counted them is.
func TestStatsV2Counting(t *testing.T) {
	env := newStatsEnv(t)
	day := func(d int) int64 { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC).Unix() }
	for name, tt := range map[string]struct {
		progress string
		want     view.StatsRange
	}{
		"not begun": {"", view.StatsRange{Counting: true, HistoryFrom: "2026-11-04"}},
		"going": {
			fmt.Sprintf(`{"since":%d,"before":7,"whole":%d}`, day(3), day(20)),
			view.StatsRange{CountedSince: "2026-11-20", Counting: true, HistoryFrom: "2026-11-03"},
		},
		"yesterday": {
			fmt.Sprintf(`{"since":%d,"before":7,"whole":%d}`, day(3), day(31)),
			view.StatsRange{CountedSince: "2026-12-01", Counting: true, HistoryFrom: "2026-11-03"},
		},
		"only today": {
			fmt.Sprintf(`{"since":%d,"before":7,"whole":%d}`, day(3), day(32)),
			view.StatsRange{Counting: true, HistoryFrom: "2026-11-03"},
		},
		"none, amid today": {
			fmt.Sprintf(`{"since":%d,"before":7,"whole":%d}`, day(3), day(33)),
			view.StatsRange{Counting: true, HistoryFrom: "2026-11-03"},
		},
		"done": {
			fmt.Sprintf(`{"since":%d,"before":1,"whole":%d,"done":true}`, day(3), day(3)),
			view.StatsRange{CountedSince: "2026-11-03", HistoryFrom: "2026-11-03"},
		},
	} {
		if tt.progress == "" {
			_ = env.store.ServerConfigDelete(model.StatsHistory)
		} else {
			require.NoError(t, env.store.ServerConfigSet(model.StatsHistory, tt.progress))
		}
		tt.want.From, tt.want.To = "2026-11-04", "2026-12-01"
		assert.Equal(t, tt.want, fetchJSON[view.StatsReport](t, env, "/api/v2/stats").StatsRange, name)
		assert.Equal(t, tt.want, fetchJSON[view.StatsSteps](t, env, "/api/v2/stats/steps?repo=me/mine&workflow=w").StatsRange, name)
	}
	resp := env.fetch(t, "/api/v2/stats")
	defer resp.Body.Close()
	var told map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&told))
	assert.Contains(t, told, "counting", "told when false too")
}

// Other numbers of weeks: each ends yesterday, and tells the same of the days
// they share.
func TestStatsV2Days(t *testing.T) {
	env := newCountedEnv(t)
	r := fetchJSON[view.StatsReport](t, env, "/api/v2/stats?days=14")
	assert.Equal(t, view.StatsRange{From: "2026-11-18", To: "2026-12-01", CountedSince: "2026-11-02", HistoryFrom: "2026-11-02"}, r.StatsRange)
	assert.Equal(t, []int64{0, 0, 0, 0, 0, 0, 40, 50, 0, 0, 0, 40, 70, 50}, r.Total.AgentS)
	require.Len(t, r.Workflows, 1, "docs ran before")
	require.Len(t, r.Workflows[0].P50DayS, 14)
	assert.Equal(t, int64(40), *r.Workflows[0].P50DayS[6])
	assert.Equal(t, int64(40), *r.Workflows[0].P50PrevS)
	assert.Equal(t, []view.StatsWeek{weekOf("2026-11-18", 40, 0, 1, 0), weekOf("2026-11-25", 210, 30, 5, 1)}, r.Repos[0].Weeks)
	assert.Equal(t, view.StatsRed{Count: 1, Of: 2, PrevCount: new(int64(1)), PrevOf: new(int64(1))}, r.Repos[0].Red)

	r = fetchJSON[view.StatsReport](t, env, "/api/v2/stats?days=84")
	assert.Equal(t, "2026-09-09", r.From)
	require.Len(t, r.Total.AgentS, 84)
	assert.Equal(t, int64(50), r.Total.AgentS[83], "yesterday")
	assert.Equal(t, int64(1000000), r.Total.AgentS[84-29])
	require.Len(t, r.Repos[0].Weeks, 12)
	for i, w := range r.Repos[0].Weeks {
		assert.Equal(t, time.Date(2026, 9, 9+7*i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), w.From)
		assert.Equal(t, i >= 8, w.Runs != nil, "counted since the 2nd of November: %s", w.From)
	}
	assert.Equal(t, weekOf("2026-11-25", 210, 30, 5, 1), r.Repos[0].Weeks[11])
	for _, w := range r.Workflows {
		if w.Name == "build" {
			assert.Equal(t, int64(40), *w.P50PrevS)
		}
	}

	// the first day of the range is of it, the one before is not
	env = newStatsEnv(t)
	env.counted(t, statsRun{env.mine, 15, "w", 7, model.StatsPipeline{Event: model.EventCron}, nil}, statsRun{env.mine, 14, "w", 5, model.StatsPipeline{Event: model.EventCron}, nil},
		statsRun{env.mine, 85, "w", 11, model.StatsPipeline{Event: model.EventCron}, nil}, statsRun{env.mine, 84, "w", 3, model.StatsPipeline{Event: model.EventCron}, nil})
	assert.Equal(t, int64(5), fetchJSON[view.StatsReport](t, env, "/api/v2/stats?days=14").Total.AgentS[0])
	assert.Equal(t, int64(3), fetchJSON[view.StatsReport](t, env, "/api/v2/stats?days=84").Total.AgentS[0])
}

// The time of a repo the user may not read is told neither by its name nor in
// a sum, whoever asks.
func TestStatsV2Access(t *testing.T) {
	env := newStatsEnv(t)
	of := model.StatsPipeline{Event: model.EventPush, VerdictS: 5, Trunk: true}
	env.counted(t, statsRun{env.mine, 1, "mine", 3, of, nil}, statsRun{env.theirs, 1, "secret", 7777, of, nil}, statsRun{env.open, 1, "open", 20, of, nil})

	for _, path := range []string{
		"/api/v2/stats?repo=other/theirs", fmt.Sprintf("/api/v2/stats?repo=%d", env.theirs.ID),
		"/api/v2/stats?repo=me/mine,other/theirs", "/api/v2/stats/steps?workflow=secret&repo=other/theirs",
	} {
		resp := env.fetch(t, path)
		resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
	both := fetchJSON[view.StatsReport](t, env, "/api/v2/stats?repo=me/mine&repo=other/open")
	assert.Equal(t, int64(23), both.Total.AgentS[27], "a public repo named")

	bot := env.createBot(t, BotTokenRequest{Name: "watcher", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.open.ID}})
	status, body := env.call(t, http.MethodGet, "/api/v2/stats?repo=other/open", botAuth(bot.Token), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	var r view.StatsReport
	require.NoError(t, json.Unmarshal(body, &r))
	assert.Equal(t, int64(20), r.Total.AgentS[27])
	status, _ = env.call(t, http.MethodGet, "/api/v2/stats?repo=me/mine", botAuth(bot.Token), nil)
	assert.Equal(t, http.StatusNotFound, status, "a repo the token is not for")

	env.perm(t, env.mine, false)
	none := fetchJSON[view.StatsReport](t, env, "/api/v2/stats")
	assert.Empty(t, none.Repos, "a permission taken away")
	assert.Empty(t, none.Workflows)
	assert.Equal(t, int64(0), none.Total.AgentS[27])
}

func TestStatsV2Invalid(t *testing.T) {
	env := newStatsEnv(t)
	for path, param := range map[string]string{
		"/api/v2/stats?days=x": "days", "/api/v2/stats?days=0": "days", "/api/v2/stats?days=7": "days",
		"/api/v2/stats?days=30": "days", "/api/v2/stats?days=91": "days",
		"/api/v2/stats/steps?workflow=w": "repo", "/api/v2/stats/steps?repo=me/mine": "workflow",
	} {
		resp := env.fetch(t, path)
		e := decodeV2Error(t, resp)
		resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, path)
		assert.Equal(t, param, e.Param, path)
	}
}

// The weeks are compared only once both were counted whole.
func TestStatsV2Slowed(t *testing.T) {
	env := newStatsEnv(t)
	var runs []statsRun
	for i := range int64(14) {
		seconds := int64(3000)
		if i < 7 {
			seconds = 4000
		}
		runs = append(runs, statsRun{env.mine, i + 1, "slow", seconds, model.StatsPipeline{Event: model.EventCron, VerdictS: model.StatsNoVerdict}, nil},
			statsRun{env.mine, i + 1, "quick", seconds / 100, model.StatsPipeline{Event: model.EventCron, VerdictS: model.StatsNoVerdict}, nil})
	}
	env.counted(t, runs...)
	week := statsNow.Truncate(24*time.Hour).AddDate(0, 0, -14)

	env.countedSince(t, week.AddDate(0, 0, 1))
	r := fetchJSON[view.StatsReport](t, env, "/api/v2/stats")
	assert.Nil(t, r.SlowedMost)
	assert.Nil(t, r.Workflows[0].P50PrevS)
	assert.NotNil(t, r.Workflows[0].P50S)

	env.countedSince(t, week)
	r = fetchJSON[view.StatsReport](t, env, "/api/v2/stats")
	require.NotNil(t, r.SlowedMost, "quick took too little in all to be told")
	assert.Equal(t, "slow", r.SlowedMost.Workflow)
	assert.InDelta(t, 4000, r.SlowedMost.P50S, 40)
	assert.InDelta(t, 3000, r.SlowedMost.P50PrevS, 30)
	assert.Equal(t, "test", r.SlowedMost.Step)
	assert.Equal(t, r.SlowedMost.P50S, r.SlowedMost.StepP50S)
	assert.Equal(t, r.SlowedMost.P50PrevS, *r.SlowedMost.StepP50PrevS)
}

// A workflow is told to have slowed by enough only: at each bound it is, just
// below it another is, that grew by less.
func TestStatsV2SlowedBounds(t *testing.T) {
	type workflow struct {
		before, now         int64 // seconds of each run
		runsBefore, runsNow int64
		earlier             int64 // seconds, two weeks before
	}
	enough := workflow{before: 3000, now: 3300, runsBefore: 5, runsNow: 5, earlier: 5000} // in all 36500 seconds
	for name, tt := range map[string]struct {
		at, below workflow
	}{
		"the runs of the last week":   {workflow{1000, 9000, 5, 5, 0}, workflow{1000, 9000, 5, 4, 40000}},
		"the runs of the week before": {workflow{1000, 9000, 5, 5, 0}, workflow{1000, 9000, 4, 5, 40000}},
		"the time in all":             {workflow{100, 200, 5, 5, 34500}, workflow{100, 200, 5, 5, 34499}},
		"the seconds it grew by":      {workflow{10, 20, 5, 5, 40000}, workflow{10, 19, 5, 5, 40000}},
		"a workflow that took none":   {workflow{1, 12, 5, 5, 40000}, workflow{0, 12, 5, 5, 40000}},
	} {
		slowed := func(w workflow) string {
			env := newStatsEnv(t)
			env.countedSince(t, statsNow.AddDate(0, 0, -30).Truncate(24*time.Hour))
			cron := model.StatsPipeline{Event: model.EventCron, VerdictS: model.StatsNoVerdict}
			var runs []statsRun
			for name, w := range map[string]workflow{"other": enough, "it": w} {
				for range w.runsBefore {
					runs = append(runs, statsRun{env.mine, 14, name, w.before, cron, nil})
				}
				for range w.runsNow {
					runs = append(runs, statsRun{env.mine, 7, name, w.now, cron, nil})
				}
				runs = append(runs, statsRun{env.mine, 15, name, w.earlier, cron, nil})
			}
			env.counted(t, runs...)
			r := fetchJSON[view.StatsReport](t, env, "/api/v2/stats")
			require.NotNil(t, r.SlowedMost, name)
			return r.SlowedMost.Workflow
		}
		assert.Equal(t, "it", slowed(tt.at), name)
		assert.Equal(t, "other", slowed(tt.below), name)
	}

	// the part it grew by: buckets of 2 %, two of them below the bound
	for now, told := range map[int64]bool{10400: false, 10630: true} {
		env := newStatsEnv(t)
		env.countedSince(t, statsNow.AddDate(0, 0, -30).Truncate(24*time.Hour))
		var runs []statsRun
		for range 5 {
			cron := model.StatsPipeline{Event: model.EventCron, VerdictS: model.StatsNoVerdict}
			runs = append(runs, statsRun{env.mine, 14, "it", 10000, cron, nil}, statsRun{env.mine, 7, "it", now, cron, nil})
		}
		env.counted(t, runs...)
		assert.Equal(t, told, fetchJSON[view.StatsReport](t, env, "/api/v2/stats").SlowedMost != nil, "%d", now)
	}
}

// The step told is the one whose median grew by the most seconds, one that
// took none the week before too.
func TestStatsV2SlowedStep(t *testing.T) {
	env := newStatsEnv(t)
	env.countedSince(t, statsNow.AddDate(0, 0, -30).Truncate(24*time.Hour))
	cron := model.StatsPipeline{Event: model.EventCron, VerdictS: model.StatsNoVerdict}
	var runs []statsRun
	for i := range int64(7) {
		runs = append(runs,
			statsRun{env.mine, i + 8, "w", 3000, cron, map[string]int64{"cached": 0, "test": 3000, "lint": 10}},
			statsRun{env.mine, i + 1, "w", 4400, cron, map[string]int64{"cached": 900, "test": 3500, "lint": 40}})
	}
	env.counted(t, runs...)
	resp := env.fetch(t, "/api/v2/stats")
	defer resp.Body.Close()
	var told struct {
		SlowedMost map[string]any `json:"slowed_most"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&told))
	assert.Equal(t, "cached", told.SlowedMost["step"])
	assert.InDelta(t, 900, told.SlowedMost["step_p50_s"], 9)
	assert.InDelta(t, 0, told.SlowedMost["step_p50_prev_s"], 0, "told, not left out")
}

// The statements of a request are as many however much was counted, and read
// no pipeline, workflow or step.
func TestStatsV2Gate(t *testing.T) {
	env := newStatsEnv(t)
	env.countedSince(t, statsNow.AddDate(0, 0, -40).Truncate(24*time.Hour))
	runs := make([]statsRun, 0, 600)
	for i := range int64(600) {
		seconds := int64(3000)
		if i%28 < 7 {
			seconds = 4000
		}
		runs = append(runs, statsRun{env.mine, i%28 + 1, fmt.Sprint("w", i%5), seconds, model.StatsPipeline{
			Event: model.EventPull, PullRequest: fmt.Sprint(i%40 + 1), VerdictS: seconds,
		}, nil})
	}
	queries := datastore.CountQueries(t, env.store)
	ask := func(path string) []string {
		queries.Take()
		resp := env.fetch(t, path)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		statements := queries.Take()
		for _, sql := range statements {
			for _, table := range []string{"`workflows`", "`steps`", "`agents`"} {
				assert.NotContains(t, sql, table)
			}
		}
		return statements
	}
	empty := len(ask("/api/v2/stats"))
	env.counted(t, runs...)
	// the titles and the steps of the workflow slowed are read once there are
	all := ask("/api/v2/stats")
	assert.Len(t, all, maxStatsQueries, strings.Join(all, "\n"))
	assert.Equal(t, maxStatsQueries-2, empty)
	named := ask("/api/v2/stats?repo=me/mine")
	assert.Len(t, named, maxStatsQueries-1, "the repo and the permission: %s", strings.Join(named, "\n"))
	assert.Len(t, ask("/api/v2/stats/steps?repo=me/mine&workflow=w1"), 5)
}
