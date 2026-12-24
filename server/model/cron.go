// Copyright 2022 Woodpecker Authors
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
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

type Cron struct {
	ID        int64             `json:"id"         xorm:"pk autoincr 'id'"`
	Name      string            `json:"name"       xorm:"name UNIQUE(s) INDEX"`
	RepoID    int64             `json:"repo_id"    xorm:"repo_id UNIQUE(s) INDEX"`
	CreatorID int64             `json:"creator_id" xorm:"creator_id INDEX"` // TODO: drop with next major version
	NextExec  int64             `json:"next_exec"  xorm:"next_exec"`
	Schedule  string            `json:"schedule"   xorm:"schedule NOT NULL"` //	@weekly,	3min, ...
	Timezone  string            `json:"timezone"   xorm:"timezone NOT NULL DEFAULT 'UTC'"`
	Created   int64             `json:"created"    xorm:"created NOT NULL DEFAULT 0"`
	Branch    string            `json:"branch"     xorm:"branch"`
	Enabled   bool              `json:"enabled"    xorm:"enabled NOT NULL DEFAULT TRUE"`
	Variables map[string]string `json:"variables"  xorm:"json 'variables'"`
	// Workflow, if set, is the workflow the cron runs, with its
	// dependencies, whatever their when says.
	Workflow string `json:"workflow,omitempty" xorm:"workflow"`
	// Managed: the cron comes from the config of the default branch, which
	// the server keeps it in line with; only its being enabled is changed
	// otherwise.
	Managed bool `json:"managed" xorm:"managed NOT NULL DEFAULT FALSE"`
	// File is the one of the config a managed cron is written in.
	File string `json:"-" xorm:"TEXT 'file'"`

	// DueAt is when the run the cron still owes was due, 0 when it owes none. It
	// is tried again at RetryAt, or by who finds that passed when a try never
	// told how it ended; not after RetryUntil. Tries are those that failed.
	DueAt      int64 `json:"-" xorm:"due_at NOT NULL DEFAULT 0"`
	RetryAt    int64 `json:"-" xorm:"retry_at NOT NULL DEFAULT 0"`
	RetryUntil int64 `json:"-" xorm:"retry_until NOT NULL DEFAULT 0"`
	Tries      int   `json:"-" xorm:"tries NOT NULL DEFAULT 0"`
	// MissedAt is when the last run was due that could not start, and why, until
	// one starts.
	MissedAt     int64      `json:"-" xorm:"missed_at NOT NULL DEFAULT 0"`
	MissedReason CronMissed `json:"-" xorm:"VARCHAR(32) missed_reason NOT NULL DEFAULT ''"`

	// Rescheduled has CronUpdate save NextExec, and the cron
	// owe no run any more. It is not stored.
	Rescheduled bool `json:"-" xorm:"-"`
	// Given are the variables a change gave a value, by name, the same or another. It is
	// not stored.
	Given []string `json:"-" xorm:"-"`
	// Renamed has CronUpdate save that the cron owes no run any more: its
	// pipeline would be looked for by the new name. It is not stored.
	Renamed bool `json:"-" xorm:"-"`
} //	@name	Cron

// TableName returns the database table name for xorm.
func (Cron) TableName() string {
	return "crons"
}

// ErrCronNameSlash: <workflow>/<name> is how crons of the config are named.
var ErrCronNameSlash = errors.New("a name with / is kept for crons of the config")

// CheckSettingsName reports whether a cron made or renamed in the settings
// may take name. Crons named so before the rule keep their names, and can
// still be changed otherwise.
func CheckSettingsName(name string) error {
	if strings.Contains(name, "/") {
		return ErrCronNameSlash
	}
	return nil
}

// Validate ensures cron has a valid name and schedule.
func (c *Cron) Validate() error {
	if c.Name == "" {
		return fmt.Errorf("name is required")
	}

	if c.Schedule == "" {
		return fmt.Errorf("schedule is required")
	}

	if err := checkVariables(c.Variables); err != nil {
		return fmt.Errorf("variables: %w", err)
	}

	if _, err := parseSchedule(c.Schedule); err != nil {
		return fmt.Errorf("can't parse schedule: %w", err)
	}

	_, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return fmt.Errorf("can't parse timezone: %w", err)
	}

	return nil
}

// NextAfter is when a schedule runs next after now, read in timezone: the
// one place schedules are worked out.
func NextAfter(schedule, timezone string, now time.Time) (time.Time, error) {
	zone, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, err
	}
	return nextIn(schedule, zone, now)
}

// neverAfter is how many years a schedule may give no run before it is taken to
// give none ever: February 29 comes within them.
const neverAfter = 5

// nextIn is when a schedule runs next after now by the clocks of the zone. The
// library is asked in the offset that holds alone, as it loses runs where the clocks
// change at midnight or by less than an hour: a run it gives from the next change of
// them on is looked for again in the offset that holds then. So a time the clocks
// skip has no run, and one they show twice has two.
func nextIn(schedule string, zone *time.Location, now time.Time) (time.Time, error) {
	parsed, err := parseSchedule(schedule)
	if err != nil {
		return time.Time{}, err
	}
	if strings.HasPrefix(schedule, everyPrefix) { // it looks at no clock
		return parsed.Next(now.In(zone)), nil
	}
	after, holds := now, now.In(zone)
	for limit := now.AddDate(neverAfter, 0, 0); !holds.After(limit); {
		_, offset := holds.Zone()
		_, change := holds.ZoneBounds()
		next := parsed.Next(after.In(time.FixedZone("", offset)))
		if next.IsZero() {
			break
		}
		if change.IsZero() || next.Before(change) {
			return next.In(zone), nil
		}
		// one at the change itself counts
		after, holds = change.Add(-time.Second), change
	}
	return time.Time{}, &ScheduleError{Message: "it never comes: no date is as it says"}
}

// ErrManagedCron: a cron of the config changes there, not here.
var ErrManagedCron = errors.New("the cron comes from the config of the default branch: change or remove it there; here it can only be enabled or disabled")

// CheckPatch reports whether patch may change the cron: a managed cron
// takes only enabled.
func (c *Cron) CheckPatch(patch *CronPatch) error {
	if !c.Managed {
		return nil
	}
	only := CronPatch{Enabled: patch.Enabled}
	if !reflect.DeepEqual(*patch, only) {
		return ErrManagedCron
	}
	return nil
}

// CronPlan is what making a repository's managed crons those of a config
// takes: crons to create, update and delete.
type CronPlan struct {
	Create []*Cron
	// Update: the config's columns of these crons (schedule, timezone,
	// workflow, file, branch, variables), and next_exec of those Rescheduled.
	Update      []*Cron
	Rescheduled map[int64]bool
	Delete      []int64
}

// CronPatch is what is changed of a cron, or given of a new one: what is left
// out stays. An empty branch is the default one, an empty workflow all, an
// empty timezone UTC. Variables are changed by name: a value is set, null removes the
// variable, and one that is not named stays.
type CronPatch struct {
	Name      *string            `json:"name"`
	Schedule  *string            `json:"schedule"`
	Timezone  *string            `json:"timezone"`
	Branch    *string            `json:"branch"`
	Enabled   *bool              `json:"enabled"`
	Variables map[string]*string `json:"variables"`
	Workflow  *string            `json:"workflow"`
} //	@name	CronPatch
