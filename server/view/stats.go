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

package view

// What the pipelines of repos took, by days, as counted when each ended
// (package stats): the pipelines themselves are not read.

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// DefaultStatsDays are the days the statistics are of unless asked for
	// another number, MaxStatsDays at most: whole weeks, two at least, as the
	// last week is compared with the one before.
	DefaultStatsDays = 28
	MaxStatsDays     = 84
	minStatsDays     = 2 * weekDays
	weekDays         = 7

	// MaxStatsPulls are the pull requests told, those that took most.
	MaxStatsPulls = 20

	// The workflow told slowed most took slowedMinS at least in all, had
	// slowedMinRuns runs in either week, and its median grew by slowedPart
	// and slowedMinGrowth seconds at least.
	slowedMinS      = 10 * 60 * 60
	slowedMinRuns   = 5
	slowedPart      = 0.05
	slowedMinGrowth = 10
)

const (
	median       = 0.5
	percentile90 = 0.9
)

// StatsSums are what runs took on agents by day, the oldest day first, in
// seconds, and how many they were in all.
type StatsSums struct {
	AgentS []int64 `json:"agent_s"`
	// SupersededS is the part of the pipelines a newer one canceled.
	SupersededS    []int64 `json:"superseded_s"`
	Runs           int64   `json:"runs"`
	SupersededRuns int64   `json:"superseded_runs"`
} //	@name	StatsSums

// StatsMedians are how long a run takes, in seconds, by the median: of the
// last 7 days, of the 7 before, and of each day; null without a run, and for
// the week before if not all of it was counted. Those of the last 7 days and
// of each day are of what is counted so far: all of it from counted_since on.
type StatsMedians struct {
	// P50S is of what is counted of the last 7 days, null without a run.
	P50S *int64 `extensions:"x-nullable" json:"p50_s"`
	// P50PrevS is of the 7 days before, null without a run, and until all of
	// them are counted.
	P50PrevS *int64 `extensions:"x-nullable" json:"p50_prev_s"`
	// P50DayS is of what is counted of each day, the oldest first, null
	// without a run.
	P50DayS []*int64 `extensions:"x-nullable-items" json:"p50_day_s"`
} //	@name	StatsMedians

// StatsWorkflow is a workflow of a repo: its runs are those of all its
// variants. The medians are of the runs that passed or failed.
type StatsWorkflow struct {
	RepoID int64  `json:"repo_id"`
	Name   string `json:"name"`
	StatsSums
	StatsMedians
} //	@name	StatsWorkflow

// StatsEvent is an event: its runs are pipelines.
type StatsEvent struct {
	Event string `json:"event"`
	StatsSums
} //	@name	StatsEvent

// StatsArch is an architecture, unknown for the agents that told none: its
// runs are workflows.
type StatsArch struct {
	Arch string `json:"arch"`
	StatsSums
} //	@name	StatsArch

// StatsTotal are all pipelines, by day.
type StatsTotal struct {
	AgentS      []int64 `json:"agent_s"`
	SupersededS []int64 `json:"superseded_s"`
	Pipelines   []int64 `json:"pipelines"`
} //	@name	StatsTotal

// StatsSlowed is the workflow whose median grew by the largest part from the
// week before to the last one, and the step of it whose median grew most.
type StatsSlowed struct {
	RepoID   int64  `json:"repo_id"`
	Workflow string `json:"workflow"`
	P50S     int64  `json:"p50_s"`
	P50PrevS int64  `json:"p50_prev_s"`
	// Step and its medians are left out when no one step slowed.
	Step         string `json:"step,omitempty"`
	StepP50S     int64  `json:"step_p50_s,omitempty"`
	StepP50PrevS *int64 `json:"step_p50_prev_s,omitempty"` // 0 of a step that took no time
} //	@name	StatsSlowed

// StatsVerdict is how long the pushes and pull requests of a repo waited for
// their outcome, from the pipeline created or approved to its end: not of
// those canceled, nor of restarts.
type StatsVerdict struct {
	StatsMedians
	// P90S is what nine in ten of those counted of the last 7 days did not
	// exceed, null without one.
	P90S *int64 `extensions:"x-nullable" json:"p90_s"`
	// MaxS is the longest of those counted of the last 7 days, null without
	// one.
	MaxS *int64 `extensions:"x-nullable" json:"max_s"`
	// MaxPipeline is the number of the pipeline that took MaxS.
	MaxPipeline int64 `json:"max_pipeline,omitempty"`
	// WeekRuns is how many are counted of the last 7 days.
	WeekRuns int64 `json:"week_runs"`
} //	@name	StatsVerdict

// StatsTrunkRun is a push to the default branch that had its outcome. It
// stays red after a restart that passed.
type StatsTrunkRun struct {
	Number int64 `json:"number"`
	Red    bool  `json:"red"`
	// DurationS is how long it took to its outcome; left out when none of it
	// ran, as with a config that does not parse.
	DurationS *int64 `json:"duration_s,omitempty"`
	EndedAt   string `json:"ended_at"`
} //	@name	StatsTrunkRun

// StatsRed counts the red pushes to the default branch, of all of them that
// had an outcome, in the last 7 days and in the 7 before.
type StatsRed struct {
	// Count is how many of those counted of the last 7 days were red.
	Count int64 `json:"count"`
	// Of is how many of those counted of the last 7 days had an outcome.
	Of int64 `json:"of"`
	// PrevCount is how many were red in the 7 days before, null until all of
	// them are counted.
	PrevCount *int64 `extensions:"x-nullable" json:"prev_count"`
	// PrevOf is how many had an outcome in the 7 days before, null until all
	// of them are counted.
	PrevOf *int64 `extensions:"x-nullable" json:"prev_of"`
} //	@name	StatsRed

// StatsWeek is what the pipelines of 7 days took, and the part of it of those
// a newer one canceled. Its numbers are null until all of the days are
// counted.
type StatsWeek struct {
	// From is the first of the days.
	From string `json:"from"`
	// AgentS is what all pipelines took on agents, in seconds.
	AgentS *int64 `extensions:"x-nullable" json:"agent_s"`
	// SupersededS is the part of AgentS of the superseded ones.
	SupersededS *int64 `extensions:"x-nullable" json:"superseded_s"`
	// Runs is how many pipelines there were.
	Runs *int64 `extensions:"x-nullable" json:"runs"`
	// SupersededRuns is how many of Runs were superseded.
	SupersededRuns *int64 `extensions:"x-nullable" json:"superseded_runs"`
} //	@name	StatsWeek

// StatsRepo is a repo.
type StatsRepo struct {
	RepoID        int64        `json:"repo_id"`
	Repo          string       `json:"repo"`
	DefaultBranch string       `json:"default_branch"`
	Verdict       StatsVerdict `json:"verdict"`
	// DefaultBranchRuns are those of the last 14 days, the oldest first.
	DefaultBranchRuns []StatsTrunkRun `json:"default_branch_runs"`
	Red               StatsRed        `json:"red"`
	// Weeks are those of the range, of 7 days each up to its last day, the
	// oldest first.
	Weeks []StatsWeek `json:"weeks"`
} //	@name	StatsRepo

// StatsPull is a pull request: what its pipelines took, restarts too.
type StatsPull struct {
	RepoID int64 `json:"repo_id"`
	Number int64 `json:"number"`
	// Title and Author are those of its newest pipeline: text of others.
	Title       string `json:"title"`
	Author      string `json:"author"`
	AgentS      int64  `json:"agent_s"`
	SupersededS int64  `json:"superseded_s"`
	Runs        int64  `json:"runs"`
} //	@name	StatsPull

// StatsRange are the days the statistics are of: whole UTC days, up to
// yesterday. A pipeline is of the day it was created, once it ended.
type StatsRange struct {
	From string `json:"from"`
	To   string `json:"to"`
	// CountedSince is the first day since which all pipelines are counted;
	// it moves back while those from before the server counted them are. Left
	// out when no day of the range is yet: the last one is yesterday.
	CountedSince string `json:"counted_since,omitempty"`
	// Counting tells that those from before the server counted them still are
	// counted, or are to be: down to HistoryFrom.
	Counting bool `json:"counting"`
	// HistoryFrom is the first day that is counted at all.
	HistoryFrom string `json:"history_from"`
} //	@name	StatsRange

// StatsReport is what the pipelines of repos took.
type StatsReport struct {
	StatsRange
	Total StatsTotal `json:"total"`
	// SlowedMost is left out when no workflow slowed.
	SlowedMost *StatsSlowed `json:"slowed_most,omitempty"`
	// Workflows, Events and Archs are those that took most first.
	Workflows []StatsWorkflow `json:"workflows"`
	Events    []StatsEvent    `json:"events"`
	Archs     []StatsArch     `json:"archs"`
	// Repos are those that took most first, one without a pipeline too.
	Repos []StatsRepo `json:"repos"`
	// Pulls are the MaxStatsPulls that took most.
	Pulls []StatsPull `json:"pulls"`
} //	@name	StatsReport

// ETag tells whether the report changed.
func (r *StatsReport) ETag() string { return ETagOf(r) }

// StatsStep is a step of a workflow: its runs are those that ran, and the
// medians of those that passed or failed. A service is none.
type StatsStep struct {
	Name string `json:"name"`
	StatsSums
	StatsMedians
} //	@name	StatsStep

// StatsSteps are the steps of a workflow, those that took most first.
type StatsSteps struct {
	StatsRange
	RepoID   int64       `json:"repo_id"`
	Workflow string      `json:"workflow"`
	Steps    []StatsStep `json:"steps"`
} //	@name	StatsSteps

// ETag tells whether the steps changed.
func (s *StatsSteps) ETag() string { return ETagOf(s) }

// statsDays is the window of days of a report.
type statsDays struct {
	from, to int64 // unix seconds, up to but not to
	n        int
	since    int64 // the first day counted, 0 if none

	counting    bool
	historyFrom int64
}

// statsWindow is the window of the days before today, UTC.
func statsWindow(a *Access, days int, now time.Time) (statsDays, error) {
	today := model.StatsDayOf(now.Unix())
	return daysWindow(a, days, today, today, model.StatsHistory, model.StatsHistoryDays)
}

// daysWindow is the window of the days before to, by what is kept since the
// history named, of so many days before today, is done.
func daysWindow(a *Access, days int, today, to int64, historyKey string, historyDays int64) (statsDays, error) {
	switch {
	case days == 0:
		days = DefaultStatsDays
	case days < minStatsDays || days > MaxStatsDays || days%weekDays != 0:
		return statsDays{}, InvalidError("days: want %d to %d, whole weeks", minStatsDays, MaxStatsDays)
	}
	history, err := a.Store().BackfillGet(historyKey)
	if err != nil {
		return statsDays{}, err
	}
	w := statsDays{
		from: to - int64(days)*model.DaySeconds, to: to, n: days,
		since: history.Whole, counting: !history.Done, historyFrom: history.Since,
	}
	if history.Since == 0 { // not begun: as it would today
		w.historyFrom = today - historyDays*model.DaySeconds
	}
	return w, nil
}

func (w statsDays) index(day int64) int { return int((day - w.from) / model.DaySeconds) }

// week is the week of a day by its index: 0 the last 7 days, 1 those before.
func (w statsDays) week(i int) int { return (w.n - 1 - i) / weekDays }

// weekFrom is the first day of a week.
func (w statsDays) weekFrom(week int) int64 {
	return w.to - int64(week+1)*weekDays*model.DaySeconds
}

// counted tells whether all of a week is counted.
func (w statsDays) counted(week int) bool { return w.since != 0 && w.since <= w.weekFrom(week) }

func dateOf(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.DateOnly) }

func (w statsDays) told() StatsRange {
	r := StatsRange{From: dateOf(w.from), To: dateOf(w.to - model.DaySeconds), Counting: w.counting, HistoryFrom: dateOf(w.historyFrom)}
	if w.since != 0 && w.since < w.to {
		r.CountedSince = dateOf(w.since)
	}
	return r
}

// Stats are what the pipelines of the repos the user may read took in the
// days before today, 28 when 0. Of the repos named, one the user may not read
// is not found; with none named they are the user's, MaxRepos at most. It
// reads what was counted as the pipelines ended, and as often however much
// that is: how far back, the days of the workflows and of the events, the
// pushes to the default branches, the slowest pipelines, the pull requests,
// their titles, and the steps of the workflow that slowed most.
func (s *Service) Stats(a *Access, repoRefs []string, days int) (*StatsReport, error) {
	window, err := statsWindow(a, days, s.clock())
	if err != nil {
		return nil, err
	}
	repos, err := scopeRepos(a, repoRefs)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(repos))
	for _, repo := range repos {
		ids = append(ids, repo.ID)
	}
	read, err := readStats(a.Store(), ids, window)
	if err != nil {
		return nil, err
	}

	r := &StatsReport{
		StatsRange: window.told(),
		Total: StatsTotal{
			AgentS: make([]int64, window.n), SupersededS: make([]int64, window.n), Pipelines: make([]int64, window.n),
		},
	}
	type workflowKey struct {
		repoID int64
		name   string
	}
	workflows, archs := make(map[workflowKey]*statsSeries), make(map[string]*statsSeries)
	for _, d := range read.workflows {
		i := window.index(d.Day)
		r.Total.AgentS[i] += d.AgentS
		r.Total.SupersededS[i] += d.SupersededS
		seriesOf(workflows, workflowKey{d.RepoID, d.Workflow}, window).add(i, d)
		seriesOf(archs, d.Arch, window).add(i, d)
	}
	events := make(map[string]*statsSeries)
	for _, d := range read.events {
		i := window.index(d.Day)
		r.Total.Pipelines[i] += d.Runs
		seriesOf(events, string(d.Event), window).add(i, d)
	}

	r.Workflows = make([]StatsWorkflow, 0, len(workflows))
	for key, series := range workflows {
		r.Workflows = append(r.Workflows, StatsWorkflow{
			RepoID: key.repoID, Name: key.name, StatsSums: series.StatsSums, StatsMedians: series.medians(),
		})
	}
	slices.SortFunc(r.Workflows, func(x, y StatsWorkflow) int {
		return cmp.Or(byMost(x.StatsSums, y.StatsSums), cmp.Compare(x.RepoID, y.RepoID), cmp.Compare(x.Name, y.Name))
	})
	most := 0.0
	for _, w := range r.Workflows {
		grown := workflows[workflowKey{w.RepoID, w.Name}].grown()
		if grown == 0 || *w.P50PrevS == 0 || sum(w.AgentS) < slowedMinS {
			continue
		}
		if growth := float64(grown) / float64(*w.P50PrevS); growth > most {
			most = growth
			r.SlowedMost = &StatsSlowed{RepoID: w.RepoID, Workflow: w.Name, P50S: *w.P50S, P50PrevS: *w.P50PrevS}
		}
	}
	r.Events = make([]StatsEvent, 0, len(events))
	for event, series := range events {
		r.Events = append(r.Events, StatsEvent{Event: event, StatsSums: series.StatsSums})
	}
	slices.SortFunc(r.Events, func(x, y StatsEvent) int {
		return cmp.Or(byMost(x.StatsSums, y.StatsSums), cmp.Compare(x.Event, y.Event))
	})
	r.Archs = make([]StatsArch, 0, len(archs))
	for arch, series := range archs {
		r.Archs = append(r.Archs, StatsArch{Arch: arch, StatsSums: series.StatsSums})
	}
	slices.SortFunc(r.Archs, func(x, y StatsArch) int {
		return cmp.Or(byMost(x.StatsSums, y.StatsSums), cmp.Compare(x.Arch, y.Arch))
	})

	r.Repos, r.Pulls = statsRepos(repos, read, window), statsPulls(read.pulls)
	if r.SlowedMost != nil {
		if err := slowedStep(a, r.SlowedMost, window); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// statsRead is what a report is made of.
type statsRead struct {
	workflows, events []*model.StatsDay
	trunk             []*model.StatsPipeline // of the last two weeks
	slowest           []*model.StatsPipeline // of the last week
	pulls             []*model.StatsPull
}

// readStats reads them at once: none waits for another.
func readStats(s store.Store, ids []int64, window statsDays) (*statsRead, error) {
	var (
		r statsRead
		g errgroup.Group
	)
	g.Go(func() (err error) {
		r.workflows, err = s.StatsDays(ids, model.StatsWorkflows, window.from, window.to)
		return err
	})
	g.Go(func() (err error) {
		r.events, err = s.StatsDays(ids, model.StatsEvents, window.from, window.to)
		return err
	})
	g.Go(func() (err error) {
		r.trunk, err = s.StatsTrunk(ids, window.weekFrom(1), window.to)
		return err
	})
	g.Go(func() (err error) {
		r.slowest, err = s.StatsSlowest(ids, window.weekFrom(0), window.to)
		return err
	})
	g.Go(func() (err error) {
		r.pulls, err = s.StatsPulls(ids, window.from, window.to, MaxStatsPulls)
		return err
	})
	return &r, g.Wait()
}

// clock is the time of the service: now, unless a test sets another.
func (s *Service) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// statsSeries sums the rows of one name.
type statsSeries struct {
	StatsSums
	window statsDays
	days   []model.Histogram // of each day; nil without a duration
	weeks  [2]model.Histogram
}

func seriesOf[K comparable](all map[K]*statsSeries, key K, window statsDays) *statsSeries {
	s := all[key]
	if s == nil {
		s = &statsSeries{window: window, days: make([]model.Histogram, window.n)}
		s.AgentS, s.SupersededS = make([]int64, window.n), make([]int64, window.n)
		all[key] = s
	}
	return s
}

func (s *statsSeries) add(i int, d *model.StatsDay) {
	s.AgentS[i] += d.AgentS
	s.SupersededS[i] += d.SupersededS
	s.Runs += d.Runs
	s.SupersededRuns += d.SupersededRuns
	s.days[i].AddEncoded(d.Durations)
	if week := s.window.week(i); week < len(s.weeks) {
		s.weeks[week].AddEncoded(d.Durations)
	}
}

func (s *statsSeries) medians() StatsMedians {
	m := StatsMedians{P50S: quantile(s.weeks[0], median), P50DayS: make([]*int64, len(s.days))}
	if s.window.counted(1) {
		m.P50PrevS = quantile(s.weeks[1], median)
	}
	for i, day := range s.days {
		m.P50DayS[i] = quantile(day, median)
	}
	return m
}

// grown is by how many seconds the median grew from the week before to the
// last one; 0 when it did not by enough, or too few runs tell.
func (s *statsSeries) grown() int64 {
	if !s.window.counted(1) || s.weeks[0].Count() < slowedMinRuns || s.weeks[1].Count() < slowedMinRuns {
		return 0
	}
	now, _ := s.weeks[0].Quantile(median)
	before, _ := s.weeks[1].Quantile(median)
	grown := now - before
	if grown < slowedMinGrowth || float64(grown) < slowedPart*float64(before) {
		return 0
	}
	return grown
}

func quantile(h model.Histogram, q float64) *int64 {
	if v, ok := h.Quantile(q); ok {
		return &v
	}
	return nil
}

func sum(values []int64) int64 {
	var total int64
	for _, v := range values {
		total += v
	}
	return total
}

// byMost orders the sums that took most first.
func byMost(x, y StatsSums) int { return cmp.Compare(sum(y.AgentS), sum(x.AgentS)) }

// statsRepos are the repos of a report.
func statsRepos(repos []*model.Repo, read *statsRead, window statsDays) []StatsRepo {
	views := make(map[int64]*StatsRepo, len(repos))
	for _, repo := range repos {
		v := &StatsRepo{
			RepoID: repo.ID, Repo: repo.FullName, DefaultBranch: repo.Branch,
			DefaultBranchRuns: []StatsTrunkRun{}, Weeks: make([]StatsWeek, window.n/weekDays),
		}
		if window.counted(1) {
			v.Red.PrevCount, v.Red.PrevOf = new(int64), new(int64)
		}
		for i := range v.Weeks {
			week := len(v.Weeks) - 1 - i
			v.Weeks[i].From = dateOf(window.weekFrom(week))
			if window.counted(week) {
				v.Weeks[i].AgentS, v.Weeks[i].SupersededS = new(int64), new(int64)
				v.Weeks[i].Runs, v.Weeks[i].SupersededRuns = new(int64), new(int64)
			}
		}
		views[repo.ID] = v
	}
	series := make(map[int64]*statsSeries, len(repos))
	for _, d := range read.events {
		i := window.index(d.Day)
		seriesOf(series, d.RepoID, window).add(i, d)
		weeks := views[d.RepoID].Weeks
		if week := &weeks[len(weeks)-1-window.week(i)]; week.Runs != nil {
			*week.AgentS += d.AgentS
			*week.SupersededS += d.SupersededS
			*week.Runs += d.Runs
			*week.SupersededRuns += d.SupersededRuns
		}
	}
	for _, p := range read.trunk {
		v := views[p.RepoID]
		run := StatsTrunkRun{Number: p.Number, Red: p.Red, EndedAt: TimeAt(p.Finished)}
		if p.VerdictS != model.StatsNoVerdict {
			run.DurationS = &p.VerdictS
		}
		v.DefaultBranchRuns = append(v.DefaultBranchRuns, run)
		count, of := &v.Red.Count, &v.Red.Of
		if p.Day < window.weekFrom(0) {
			if !window.counted(1) {
				continue
			}
			count, of = v.Red.PrevCount, v.Red.PrevOf
		}
		*of++
		if p.Red {
			*count++
		}
	}
	for _, p := range read.slowest {
		if v := &views[p.RepoID].Verdict; v.MaxS == nil {
			v.MaxS, v.MaxPipeline = &p.VerdictS, p.Number
		}
	}

	list := make([]StatsRepo, 0, len(repos))
	for id, v := range views {
		of := seriesOf(series, id, window)
		v.Verdict.StatsMedians = of.medians()
		v.Verdict.P90S = quantile(of.weeks[0], percentile90)
		v.Verdict.WeekRuns = of.weeks[0].Count()
		if longest := v.Verdict.MaxS; longest != nil && v.Verdict.WeekRuns > 0 {
			// that is exact, these are of buckets; read apart, one may have
			// a pipeline the other has not
			*v.Verdict.P50S, *v.Verdict.P90S = min(*v.Verdict.P50S, *longest), min(*v.Verdict.P90S, *longest)
		}
		list = append(list, *v)
	}
	slices.SortFunc(list, func(x, y StatsRepo) int {
		return cmp.Or(byMost(series[x.RepoID].StatsSums, series[y.RepoID].StatsSums), cmp.Compare(x.Repo, y.Repo))
	})
	return list
}

// statsPulls are the pull requests whose pipelines took most.
func statsPulls(most []*model.StatsPull) []StatsPull {
	pulls := make([]StatsPull, 0, len(most))
	for _, p := range most {
		number, err := strconv.ParseInt(p.PullRequest, 10, 64)
		if err != nil {
			continue // no number of a pull request
		}
		pulls = append(pulls, StatsPull{
			RepoID: p.RepoID, Number: number, Title: cut(p.Title), Author: p.Author,
			AgentS: p.AgentS, SupersededS: p.SupersededS, Runs: p.Runs,
		})
	}
	return pulls
}

// stepSeries are the series of the steps of a workflow, by name.
func stepSeries(a *Access, repoID int64, workflow string, window statsDays) (map[string]*statsSeries, error) {
	rows, err := a.Store().StatsDays([]int64{repoID}, model.StatsSteps(workflow), window.from, window.to)
	if err != nil {
		return nil, err
	}
	steps := make(map[string]*statsSeries)
	for _, d := range rows {
		seriesOf(steps, d.Step, window).add(window.index(d.Day), d)
	}
	return steps, nil
}

// slowedStep finds the step of the workflow whose median grew by the most
// seconds.
func slowedStep(a *Access, slowed *StatsSlowed, window statsDays) error {
	window.from, window.n = window.to-minStatsDays*model.DaySeconds, minStatsDays // only the weeks compared
	steps, err := stepSeries(a, slowed.RepoID, slowed.Workflow, window)
	if err != nil {
		return err
	}
	most := int64(0)
	for name, series := range steps {
		grown := series.grown()
		if grown > most || grown > 0 && grown == most && name < slowed.Step {
			most = grown
			m := series.medians()
			slowed.Step, slowed.StepP50S, slowed.StepP50PrevS = name, *m.P50S, m.P50PrevS
		}
	}
	return nil
}

// StatsSteps are the steps of a workflow of a repo the user may read, in the
// days before today, 28 when 0; none for a workflow that did not run.
func (s *Service) StatsSteps(a *Access, repoRef, workflow string, days int) (*StatsSteps, error) {
	switch {
	case repoRef == "":
		return nil, InvalidError("repo: give the id or the full name of a repo")
	case workflow == "":
		return nil, InvalidError("workflow: give the name of a workflow")
	}
	window, err := statsWindow(a, days, s.clock())
	if err != nil {
		return nil, err
	}
	repo, err := a.FindRepo(repoRef)
	if err != nil {
		return nil, err
	}
	steps, err := stepSeries(a, repo.ID, workflow, window)
	if err != nil {
		return nil, err
	}
	r := &StatsSteps{StatsRange: window.told(), RepoID: repo.ID, Workflow: workflow, Steps: make([]StatsStep, 0, len(steps))}
	for name, series := range steps {
		r.Steps = append(r.Steps, StatsStep{Name: name, StatsSums: series.StatsSums, StatsMedians: series.medians()})
	}
	slices.SortFunc(r.Steps, func(x, y StatsStep) int {
		return cmp.Or(byMost(x.StatsSums, y.StatsSums), cmp.Compare(x.Name, y.Name))
	})
	return r, nil
}
