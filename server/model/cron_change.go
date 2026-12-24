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
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// CronProblem is why a cron cannot be as asked for.
type CronProblem struct {
	// Field is the one it is about, by its name in CronPatch.
	Field string
	// Part is the one of a schedule, see ScheduleError.
	Part    string
	Message string
}

func (p CronProblem) Error() string { return p.Field + ": " + p.Message }

const (
	// The longest text of a cron has cronMaxLen bytes.
	cronMaxLen = 250
	// Its variables have at most cronMaxVariables bytes, as JSON.
	cronMaxVariables = 1<<16 - 1
)

func checkVariables(variables map[string]string) error {
	data, err := json.Marshal(variables)
	if err != nil {
		return err
	}
	if len(data) > cronMaxVariables {
		return fmt.Errorf("want at most %d bytes of them all, as JSON", cronMaxVariables)
	}
	return nil
}

// Change changes the cron as the patch says, at now, and tells what is wrong
// with it then. A new one is &Cron{Enabled: true}. The next run is worked out
// anew when the cron runs at other times, or runs again.
func (c *Cron) Change(patch *CronPatch, now time.Time) []CronProblem {
	var problems []CronProblem
	problem := func(field, format string, args ...any) {
		problems = append(problems, CronProblem{Field: field, Message: fmt.Sprintf(format, args...)})
	}
	isNew := c.ID == 0
	was := *c
	text := func(field string, to, value *string) {
		if value == nil {
			return
		}
		*to = strings.TrimSpace(*value)
		if len(*to) > cronMaxLen {
			problem(field, "want at most %d bytes", cronMaxLen)
		}
	}
	text("name", &c.Name, patch.Name)
	text("schedule", &c.Schedule, patch.Schedule)
	text("timezone", &c.Timezone, patch.Timezone)
	text("branch", &c.Branch, patch.Branch)
	text("workflow", &c.Workflow, patch.Workflow)
	if c.Timezone == "" {
		c.Timezone = "UTC"
	}
	if patch.Variables != nil {
		// another cron, or what this one was, may have the map
		variables := make(map[string]string, len(c.Variables)+len(patch.Variables))
		maps.Copy(variables, c.Variables)
		for name, value := range patch.Variables {
			if value == nil {
				delete(variables, name)
			} else {
				variables[name] = *value
				c.Given = append(c.Given, name)
			}
		}
		c.Variables = variables
		if err := checkVariables(c.Variables); err != nil {
			problem("variables", "%s", err)
		}
	}
	if patch.Enabled != nil {
		c.Enabled = *patch.Enabled
	}

	switch {
	case c.Name == "":
		problem("name", "a cron needs one")
	case isNew || c.Name != was.Name:
		c.Renamed = !isNew
		if err := CheckSettingsName(c.Name); err != nil {
			problem("name", "%s", err)
		}
	}

	_, zoneErr := time.LoadLocation(c.Timezone)
	switch {
	case zoneErr != nil:
		problem("timezone", "there is no %q", c.Timezone)
	case c.Timezone == "Local":
		problem("timezone", "Local is the server's: name the timezone")
	}
	switch {
	case c.Schedule == "":
		problem("schedule", "a cron needs one")
	case zoneErr != nil:
	default:
		anew := isNew || c.Schedule != was.Schedule || c.Timezone != was.Timezone || c.Enabled && !was.Enabled
		runs := NextAfter
		if anew {
			runs = FirstRun
		}
		next, err := runs(c.Schedule, c.Timezone, now)
		if err != nil {
			problem("schedule", "%s", err)
			if wrong, ok := errors.AsType[*ScheduleError](err); ok {
				problems[len(problems)-1].Part = wrong.Part
			}
			break
		}
		if anew {
			c.NextExec, c.Rescheduled = next.Unix(), true
		}
	}
	return problems
}

// FirstRun is NextAfter of a cron set up at now: an error too if it would run more
// often than once a minute.
func FirstRun(schedule, timezone string, now time.Time) (time.Time, error) {
	const pair = 2
	runs, err := NextRuns(schedule, timezone, now, pair)
	if err != nil {
		return time.Time{}, err
	}
	if len(runs) == pair && runs[1].Sub(runs[0]) < time.Minute {
		return time.Time{}, &ScheduleError{Message: "a cron runs once a minute at most"}
	}
	return runs[0], nil
}

// NextRuns are the next n runs of a schedule after now, fewer if it ends.
func NextRuns(schedule, timezone string, now time.Time, n int) ([]time.Time, error) {
	runs := make([]time.Time, 0, n)
	for len(runs) < n {
		next, err := NextAfter(schedule, timezone, now)
		if err != nil {
			if len(runs) > 0 {
				break
			}
			return nil, err
		}
		runs = append(runs, next)
		now = next
	}
	return runs, nil
}

// ClockChanges are the runs of a schedule in the year after now that do not
// come, as the clocks of its timezone skip their time, and those that come
// twice, as the clocks are set back over them: by those clocks, as in
// "2027-03-28 02:30". A run with one as long before it and after it as the clocks
// change is not told, as of an hourly schedule: it runs an hour after the run
// before all the same. Nor is any of @every, which looks at no clock.
func ClockChanges(schedule, timezone string, now time.Time) (skipped, repeated []string, err error) {
	zone, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, nil, err
	}
	if strings.HasPrefix(schedule, everyPrefix) {
		return nil, nil, nil
	}
	end := now.AddDate(1, 0, 0)
	for at := now.In(zone); ; {
		_, change := at.ZoneBounds()
		if change.IsZero() || change.After(end) {
			return skipped, repeated, nil
		}
		_, old := change.Add(-time.Second).Zone()
		_, is := change.Zone()
		at = change
		// as if the clocks went on as before
		stays := time.FixedZone("", old)
		if by := time.Duration(is-old) * time.Second; by > 0 {
			runs, err := runsBetween(schedule, stays, change, change.Add(by))
			if err != nil {
				return nil, nil, err
			}
			for _, would := range runs {
				steady, err := runsAround(schedule, stays, would, by)
				if err != nil {
					return nil, nil, err
				}
				if !steady {
					skipped = append(skipped, would.In(stays).Format(clockTime))
				}
			}
		} else if by < 0 {
			// one after the other, as they come: a time the clocks show twice may have one run
			runs, err := runsBetween(schedule, zone, change.Add(by), change.Add(-by))
			if err != nil {
				return nil, nil, err
			}
			for _, first := range runs {
				if !first.Before(change) {
					break
				}
				again := slices.ContainsFunc(runs, first.Add(-by).Equal)
				steady, err := runsAround(schedule, stays, first, -by)
				if err != nil {
					return nil, nil, err
				}
				if again && !steady && first.After(now) {
					repeated = append(repeated, first.In(stays).Format(clockTime))
				}
			}
		}
	}
}

const clockTime = "2006-01-02 15:04"

// runsBetween are the runs of a schedule from one time until before another, by
// the clocks of the zone.
func runsBetween(schedule string, zone *time.Location, from, until time.Time) ([]time.Time, error) {
	var runs []time.Time
	for before := from.Add(-time.Second); ; {
		next, err := nextIn(schedule, zone, before)
		if err != nil || !next.Before(until) {
			return runs, err
		}
		runs = append(runs, next)
		before = next
	}
}

func runsAt(schedule string, zone *time.Location, at time.Time) (bool, error) {
	next, err := nextIn(schedule, zone, at.Add(-time.Second))
	return next.Equal(at), err
}

// runsAround tells whether a schedule runs both by before a time and by after it.
func runsAround(schedule string, zone *time.Location, at time.Time, by time.Duration) (bool, error) {
	before, err := runsAt(schedule, zone, at.Add(-by))
	if err != nil || !before {
		return false, err
	}
	return runsAt(schedule, zone, at.Add(by))
}
