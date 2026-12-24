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
	"regexp"
	"strings"

	"github.com/gdgvda/cron"
)

// ScheduleError is what is wrong with a schedule, told to people.
type ScheduleError struct {
	// Part is the one of the five parts that is wrong, as in scheduleParts; "" if
	// it is none of them.
	Part    string
	Message string
}

func (e *ScheduleError) Error() string { return e.Message }

// everyPrefix begins a schedule that tells the time between its runs.
const everyPrefix = "@every "

// scheduleParts are the parts of a schedule in their order, and how a value of
// each is called.
var scheduleParts = []struct{ part, value string }{
	{"minute", "a minute"},
	{"hour", "an hour"},
	{"day_of_month", "a day of the month"},
	{"month", "a month"},
	{"day_of_week", "a day of the week"},
}

var (
	outOfRange = regexp.MustCompile(`value (\d+) out of valid range \[(\d+), (\d+)\]$`)
	backwards  = regexp.MustCompile(`beginning of range \((\d+)\) beyond end of range \((\d+)\)$`)
)

// parseSchedule reads a schedule. Its times are those of the timezone of the cron: one
// within the schedule, which the parser would take, is refused.
func parseSchedule(schedule string) (*cron.DefaultSchedule, error) {
	if strings.HasPrefix(schedule, "TZ=") || strings.HasPrefix(schedule, "CRON_TZ=") {
		return nil, &ScheduleError{Message: "give the timezone in `timezone`"}
	}
	parser, err := cron.NewDefaultParser(cron.StandardOptions)
	if err != nil {
		return nil, fmt.Errorf("can't create parser: %w", err)
	}
	parsed, err := parser.Parse(schedule)
	if err != nil {
		return nil, scheduleError(parser, schedule, err)
	}
	return parsed, nil
}

// scheduleError tells what the parser refuses: the first part it does not take
// with all others left open.
func scheduleError(parser *cron.DefaultParser, schedule string, err error) error {
	if every, ok := strings.CutPrefix(schedule, everyPrefix); ok {
		return &ScheduleError{Message: fmt.Sprintf("%q is no time between runs: write it as 30m or 2h", every)}
	}
	if strings.HasPrefix(schedule, "@") {
		return &ScheduleError{Message: fmt.Sprintf("there is no %s: use @hourly, @daily, @weekly, @monthly, @yearly or @every 2h", schedule)}
	}
	given := strings.Fields(schedule)
	if len(given) != len(scheduleParts) {
		return &ScheduleError{Message: fmt.Sprintf("want five parts, minute, hour, day of the month, month and day of the week, or a word as @daily: there are %d", len(given))}
	}
	for i, p := range scheduleParts {
		alone := strings.Fields("* * * * *")
		alone[i] = given[i]
		if _, err := parser.Parse(strings.Join(alone, " ")); err != nil {
			return &ScheduleError{Part: p.part, Message: partError(p.part, p.value, given[i], err.Error())}
		}
	}
	return &ScheduleError{Message: err.Error()}
}

func partError(part, value, given, refused string) string {
	if m := outOfRange.FindStringSubmatch(refused); m != nil && !strings.Contains(given, "#") {
		told := fmt.Sprintf("%s is not %s: %s to %s", m[1], value, m[2], m[3])
		if part == "day_of_week" {
			told += ", 0 is Sunday"
		}
		return told
	}
	if m := backwards.FindStringSubmatch(refused); m != nil {
		return fmt.Sprintf("%s-%s goes backwards: write it as two, with a comma", m[1], m[2])
	}
	return fmt.Sprintf("%q cannot be read as %s", given, value)
}
