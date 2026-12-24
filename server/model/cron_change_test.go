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

package model

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var cronNow = time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)

func TestCronChange(t *testing.T) {
	c := &Cron{Enabled: true}
	require.Empty(t, c.Change(&CronPatch{Name: new(" nightly "), Schedule: new("0 3 * * *"), Workflow: new("mtr"), Branch: new("11.4")}, cronNow))
	assert.Equal(t, &Cron{
		Name: "nightly", Schedule: "0 3 * * *", Timezone: "UTC", Branch: "11.4", Workflow: "mtr", Enabled: true, Rescheduled: true,
		NextExec: time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC).Unix(),
	}, c)

	is := func(patch CronPatch) *Cron {
		t.Helper()
		changed := *c
		changed.ID, changed.Rescheduled, changed.NextExec = 1, false, 7
		require.Empty(t, changed.Change(&patch, cronNow))
		return &changed
	}
	got := is(CronPatch{Branch: new(""), Workflow: new("")})
	assert.Empty(t, got.Branch, "the default branch again")
	assert.Empty(t, got.Workflow, "all workflows again")
	assert.EqualValues(t, 7, got.NextExec)
	assert.False(t, got.Rescheduled)
	assert.Equal(t, "11.4", is(CronPatch{Schedule: new("0 3 * * *")}).Branch, "what is left out stays")
	assert.False(t, is(CronPatch{Schedule: new("0 3 * * *")}).Rescheduled, "the same schedule")
	assert.True(t, is(CronPatch{Schedule: new("0 4 * * *")}).Rescheduled)
	assert.True(t, is(CronPatch{Timezone: new("Europe/Berlin")}).Rescheduled)
	assert.True(t, is(CronPatch{Name: new("other")}).Renamed)
	assert.False(t, is(CronPatch{Name: new("nightly")}).Renamed)
	off := is(CronPatch{Enabled: new(false)})
	assert.False(t, off.Rescheduled)
	require.Empty(t, off.Change(&CronPatch{Enabled: new(true)}, cronNow))
	assert.True(t, off.Rescheduled)

	for _, tt := range []struct {
		field string
		patch CronPatch
	}{
		{"name", CronPatch{Name: new(" ")}},
		{"name", CronPatch{Name: new("a/b")}},
		{"name", CronPatch{Name: new(strings.Repeat("a", 251))}},
		{"schedule", CronPatch{Schedule: new("")}},
		{"schedule", CronPatch{Schedule: new("often")}},
		{"schedule", CronPatch{Schedule: new("0 0 30 2 *")}},
		{"schedule", CronPatch{Schedule: new("@every 59s")}},
		{"timezone", CronPatch{Timezone: new("Mars")}},
		{"timezone", CronPatch{Timezone: new("Local")}},
	} {
		changed := *c
		changed.ID = 1
		problems := changed.Change(&tt.patch, cronNow)
		if assert.Len(t, problems, 1, "%s", tt.field) {
			assert.Equal(t, tt.field, problems[0].Field)
		}
	}
	assert.Len(t, (&Cron{}).Change(&CronPatch{}, cronNow), 2, "a new one needs a name and a schedule")

	for _, schedule := range []string{"@every 1m", "* * * * *"} {
		assert.Empty(t, (&Cron{}).Change(&CronPatch{Name: new("a"), Schedule: new(schedule)}, cronNow), schedule)
	}
	often := &Cron{ID: 1, Name: "often", Schedule: "@every 5s", Timezone: "UTC", Enabled: true}
	assert.Empty(t, often.Change(&CronPatch{Enabled: new(false)}, cronNow), "it can be turned off")
	assert.Len(t, often.Change(&CronPatch{Enabled: new(true)}, cronNow), 1)

	named := &Cron{ID: 1, Name: "old/name", Schedule: "@daily", Timezone: "UTC"}
	assert.Empty(t, named.Change(&CronPatch{Name: new("old/name")}, cronNow), "it keeps the name it has")
}

func TestNextRuns(t *testing.T) {
	runs, err := NextRuns("0 10 * * 1-5", "Europe/Berlin", cronNow, 3)
	require.NoError(t, err)
	var told []string
	for _, r := range runs {
		told = append(told, r.UTC().Format(time.RFC3339))
	}
	assert.Equal(t, []string{"2026-12-24T09:00:00Z", "2026-12-25T09:00:00Z", "2026-12-28T09:00:00Z"}, told)
	_, err = NextRuns("0 0 30 2 *", "UTC", cronNow, 3)
	assert.Error(t, err)
}

func TestClockChanges(t *testing.T) {
	for _, tt := range []struct {
		schedule, zone    string
		skipped, repeated []string
	}{
		{"30 2 * * *", "Europe/Berlin", []string{"2027-03-28 02:30"}, []string{"2027-10-31 02:30"}},
		{"0 2 * * *", "Europe/Berlin", []string{"2027-03-28 02:00"}, []string{"2027-10-31 02:00"}},
		{"0,30 2 * * *", "Europe/Berlin", []string{"2027-03-28 02:00", "2027-03-28 02:30"}, []string{"2027-10-31 02:00", "2027-10-31 02:30"}},
		{"30 2 * * 1", "Europe/Berlin", nil, nil},
		{"0 3 * * *", "Europe/Berlin", nil, nil},
		{"59 1 * * *", "Europe/Berlin", nil, nil},
		{"0 2,3 * * *", "Europe/Berlin", []string{"2027-03-28 02:00"}, []string{"2027-10-31 02:00"}},
		{"0 * * * *", "Europe/Berlin", nil, nil},
		{"*/15 * * * *", "Europe/Berlin", nil, nil},
		{"@every 7m", "Europe/Berlin", nil, nil},
		{"30 2 * * *", "UTC", nil, nil},
		{"30 2 * * *", "America/New_York", []string{"2027-03-14 02:30"}, nil},
		{"30 1 * * *", "America/New_York", nil, []string{"2027-11-07 01:30"}},
		{"15 2 * * *", "Australia/Lord_Howe", []string{"2027-10-03 02:15"}, nil},
		{"45 1 * * *", "Australia/Lord_Howe", nil, []string{"2027-04-04 01:45"}},
		{"45 2 * * *", "Australia/Lord_Howe", nil, nil},
		{"50 2 * * *", "Pacific/Chatham", []string{"2027-09-26 02:50"}, []string{"2027-04-04 02:50"}},
		{"0 0 * * *", "Asia/Beirut", []string{"2027-03-28 00:00"}, nil},
		{"30 0 * * *", "Africa/Cairo", []string{"2027-04-30 00:30"}, nil},
	} {
		skipped, repeated, err := ClockChanges(tt.schedule, tt.zone, cronNow)
		require.NoError(t, err)
		assert.Equal(t, tt.skipped, skipped, "%s in %s", tt.schedule, tt.zone)
		assert.Equal(t, tt.repeated, repeated, "%s in %s", tt.schedule, tt.zone)
	}
	// told are the runs still to come: here the clocks are set back at 01:00 UTC
	for at, want := range map[string][]string{"00:15": {"2026-10-25 02:30"}, "00:45": nil} {
		now, err := time.Parse(time.RFC3339, "2026-10-25T"+at+":00Z")
		require.NoError(t, err)
		_, repeated, err := ClockChanges("30 2 * * *", "Europe/Berlin", now)
		require.NoError(t, err)
		assert.Equal(t, want, repeated, at)
	}

	// as the scheduler has it
	runs, err := NextRuns("30 2 * * *", "Europe/Berlin", time.Date(2027, 10, 31, 0, 0, 0, 0, time.UTC), 2)
	require.NoError(t, err)
	assert.Equal(t, time.Hour, runs[1].Sub(runs[0]))
}

// Zones of each way the clocks change in the year after cronNow, one of each.
var clockZones = []string{
	"America/New_York", "Asia/Jerusalem", "Asia/Gaza", "America/Nuuk", "Asia/Beirut", "Atlantic/Azores", "Antarctica/Troll",
	"Atlantic/Canary", "Europe/Berlin", "Europe/Athens", "Pacific/Easter", "America/Santiago", "Australia/Lord_Howe",
	"Pacific/Auckland", "Australia/Sydney", "Pacific/Chatham", "Africa/Cairo", "America/Havana",
}

// A cron runs in each minute its clocks show a time of the schedule, and in no other:
// about every change of the clocks, read minute by minute.
func TestNextRunsByTheMinute(t *testing.T) {
	var daily []string
	for _, hour := range []int{0, 1, 2, 3, 4, 22, 23} {
		for minute := 0; minute < 60; minute += 10 {
			daily = append(daily, fmt.Sprintf("%d %d * * *", minute, hour))
		}
	}
	others := []string{"0 * * * *", "*/20 * * * *", "5,50 0-4 * * *", "0 0 28 * *", "30 0 * * 0", "45 2 4 4 *", "@daily", "@hourly"}
	for _, name := range clockZones {
		zone, err := time.LoadLocation(name)
		require.NoError(t, err)
		skipped, repeated := make(map[string][]string), make(map[string][]string)
		for at := cronNow.In(zone); ; {
			_, change := at.ZoneBounds()
			if change.IsZero() || change.After(cronNow.AddDate(1, 0, 0)) {
				break
			}
			at = change
			from, until := change.Add(-26*time.Hour).Truncate(time.Hour), change.Add(26*time.Hour)
			shown := make(map[string][]time.Time)
			for minute := from; minute.Before(until); minute = minute.Add(time.Minute) {
				clock := minute.In(zone).Format(clockTime)
				shown[clock] = append(shown[clock], minute.UTC())
			}
			for i, schedule := range append(daily, others...) {
				var want []time.Time
				// UTC has every time once
				first, last := from.In(zone).Format(clockTime), until.Add(-time.Minute).In(zone).Format(clockTime)
				clock, err := time.Parse(clockTime, first)
				require.NoError(t, err)
				for clock = clock.Add(-time.Second); ; {
					clock, err = nextIn(schedule, time.UTC, clock)
					require.NoError(t, err)
					told := clock.Format(clockTime)
					if told > last {
						break
					}
					want = append(want, shown[told]...)
					if i < len(daily) && len(shown[told]) == 0 {
						skipped[schedule] = append(skipped[schedule], told)
					}
					if i < len(daily) && len(shown[told]) > 1 {
						repeated[schedule] = append(repeated[schedule], told)
					}
				}
				slices.SortFunc(want, time.Time.Compare)
				var got []time.Time
				for next := from.Add(-time.Second); ; got = append(got, next.UTC()) {
					if next, err = NextAfter(schedule, name, next); err != nil || !next.Before(until) {
						require.NoError(t, err)
						break
					}
				}
				assert.Equal(t, want, got, "%s in %s about %s", schedule, name, change)
			}
		}
		for _, schedule := range daily {
			skips, repeats, err := ClockChanges(schedule, name, cronNow)
			require.NoError(t, err)
			assert.Equal(t, skipped[schedule], skips, "%s in %s", schedule, name)
			assert.Equal(t, repeated[schedule], repeats, "%s in %s", schedule, name)
		}
	}
}

// The runs that were lost, or came at a wrong time.
func TestNextRunsOfOddClocks(t *testing.T) {
	for _, tt := range []struct{ schedule, zone, after, want string }{
		{"30 1 * * *", "Asia/Beirut", "2027-03-27T12:00:00Z", "2027-03-28T01:30:00+03:00"},
		{"30 1 * * *", "Africa/Cairo", "2027-04-29T12:00:00Z", "2027-04-30T01:30:00+03:00"},
		{"0 3 * * *", "Australia/Lord_Howe", "2027-10-02T12:00:00Z", "2027-10-03T03:00:00+11:00"},
		{"45 3 * * *", "Pacific/Chatham", "2027-04-03T13:00:00Z", "2027-04-04T03:45:00+12:45"},
	} {
		after, err := time.Parse(time.RFC3339, tt.after)
		require.NoError(t, err)
		next, err := NextAfter(tt.schedule, tt.zone, after)
		require.NoError(t, err)
		assert.Equal(t, tt.want, next.Format(time.RFC3339), "%s in %s", tt.schedule, tt.zone)
	}
	// only ever at a time the clocks skip
	_, err := NextAfter("30 2 * 3 0L", "Europe/Berlin", cronNow)
	assert.ErrorContains(t, err, "it never comes")
	next, err := NextAfter("0 0 29 2 *", "Europe/Berlin", cronNow)
	require.NoError(t, err)
	assert.Equal(t, "2028-02-29T00:00:00+01:00", next.Format(time.RFC3339))
	next, err = NextAfter("@every 25h", "Europe/Berlin", time.Date(2027, 3, 27, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, "2027-03-28T13:00:00Z", next.UTC().Format(time.RFC3339))
}

// Variables are changed by name, and the map of the cron as it was stays.
func TestCronChangeVariables(t *testing.T) {
	was := map[string]string{"A": "1", "B": "2", "C": "3"}
	for _, tt := range []struct {
		patch map[string]*string
		want  map[string]string
	}{
		{nil, was},
		{make(map[string]*string), was},
		{map[string]*string{"A": nil, "B": new(""), "D": new("4"), "E": nil}, map[string]string{"B": "", "C": "3", "D": "4"}},
	} {
		c := &Cron{ID: 1, Name: "a", Schedule: "@daily", Timezone: "UTC", Variables: was}
		assert.Empty(t, c.Change(&CronPatch{Variables: tt.patch}, cronNow))
		assert.Equal(t, tt.want, c.Variables)
		assert.Len(t, was, 3)
	}
	// what one adds to those there are counts for the limit
	c := &Cron{ID: 1, Name: "a", Schedule: "@daily", Variables: map[string]string{"A": strings.Repeat("a", cronMaxVariables-20)}}
	assert.Len(t, c.Change(&CronPatch{Variables: map[string]*string{"B": new(strings.Repeat("b", 20))}}, cronNow), 1)
}

func TestCronChangeLimits(t *testing.T) {
	change := func(patch CronPatch) []CronProblem {
		c := &Cron{ID: 1, Name: "a", Schedule: "@daily", Timezone: "UTC", Enabled: true}
		return c.Change(&patch, cronNow)
	}
	assert.Empty(t, change(CronPatch{Name: new(strings.Repeat("a", 250)), Branch: new(strings.Repeat("b", 250))}))
	assert.Len(t, change(CronPatch{Branch: new(strings.Repeat("b", 251))}), 1)

	room := cronMaxVariables - len(`{"A":""}`)
	assert.Empty(t, change(CronPatch{Variables: map[string]*string{"A": new(strings.Repeat("a", room))}}))
	problems := change(CronPatch{Variables: map[string]*string{"A": new(strings.Repeat("a", room+1))}})
	require.Len(t, problems, 1)
	assert.Equal(t, "variables", problems[0].Field)
	assert.ErrorContains(t, (&Cron{Name: "a", Schedule: "@daily", Variables: map[string]string{"A": strings.Repeat("a", room+1)}}).Validate(), "variables")
}

func TestScheduleError(t *testing.T) {
	for _, tt := range []struct{ schedule, part, want string }{
		{"60 * * * *", "minute", "60 is not a minute: 0 to 59"},
		{"30 25 * * *", "hour", "25 is not an hour: 0 to 23"},
		{"TZ=Europe/Berlin 30 2 * * *", "", "give the timezone in `timezone`"},
		{"CRON_TZ=Local @daily", "", "give the timezone in `timezone`"},
		{"0 1-30 * * *", "hour", "30 is not an hour: 0 to 23"},
		{"0 5-1 * * *", "hour", "5-1 goes backwards: write it as two, with a comma"},
		{"0 */0 * * *", "hour", `"*/0" cannot be read as an hour`},
		{"0 0 0 * *", "day_of_month", "0 is not a day of the month: 1 to 31"},
		{"0 0 * FOO *", "month", `"FOO" cannot be read as a month`},
		{"0 0 * * 7", "day_of_week", "7 is not a day of the week: 0 to 6, 0 is Sunday"},
		{"0 0 * * 5#6", "day_of_week", `"5#6" cannot be read as a day of the week`},
		{"61 25 * * *", "minute", "61 is not a minute: 0 to 59"},
		{"30 2 * *", "", "want five parts, minute, hour, day of the month, month and day of the week, or a word as @daily: there are 4"},
		{"@dayly", "", "there is no @dayly: use @hourly, @daily, @weekly, @monthly, @yearly or @every 2h"},
		{"@every day", "", `"day" is no time between runs: write it as 30m or 2h`},
		{"0 0 31 2 *", "", "it never comes: no date is as it says"},
		{"@every 5s", "", "a cron runs once a minute at most"},
	} {
		problems := (&Cron{}).Change(&CronPatch{Name: new("a"), Schedule: new(tt.schedule)}, cronNow)
		assert.Equal(t, []CronProblem{{Field: "schedule", Part: tt.part, Message: tt.want}}, problems, tt.schedule)
	}
}
