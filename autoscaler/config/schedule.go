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

package config

import (
	"fmt"
	"strings"
	"time"
)

// Schedule is when something holds: on some days of the week, from one
// time of day to a later one, in a time zone. A nil Schedule always holds.
type Schedule struct {
	days       [7]bool // by time.Weekday
	from, till time.Duration
	loc        *time.Location
	text       string
}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// ParseSchedule reads a schedule such as "Mon-Fri 08:00-20:00": days, a
// range or a comma list of them, then the hours, the end not included, in
// loc; 24:00 ends with the day. The hours are of the wall clock: on the
// day a clock is put forward or back, the window is the same hours.
func ParseSchedule(text string, loc *time.Location) (*Schedule, error) {
	s := &Schedule{loc: loc, text: text}
	daysText, hoursText, ok := strings.Cut(strings.TrimSpace(text), " ")
	if !ok {
		return nil, fmt.Errorf("schedule %q: want days and hours, as in \"Mon-Fri 08:00-20:00\"", text)
	}
	for part := range strings.SplitSeq(daysText, ",") {
		first, last, isRange := strings.Cut(part, "-")
		from, ok := weekdays[strings.ToLower(first)]
		if !ok {
			return nil, fmt.Errorf("schedule %q: %q is no day of the week", text, first)
		}
		till := from
		if isRange {
			if till, ok = weekdays[strings.ToLower(last)]; !ok {
				return nil, fmt.Errorf("schedule %q: %q is no day of the week", text, last)
			}
		}
		for d := from; ; d = (d + 1) % 7 { //nolint:mnd
			s.days[d] = true
			if d == till {
				break
			}
		}
	}
	fromText, tillText, ok := strings.Cut(strings.TrimSpace(hoursText), "-")
	if !ok {
		return nil, fmt.Errorf("schedule %q: want hours as in 08:00-20:00", text)
	}
	var err error
	if s.from, err = timeOfDay(fromText); err != nil {
		return nil, fmt.Errorf("schedule %q: %w", text, err)
	}
	if tillText == "24:00" {
		s.till = 24 * time.Hour //nolint:mnd
	} else if s.till, err = timeOfDay(tillText); err != nil {
		return nil, fmt.Errorf("schedule %q: %w", text, err)
	}
	if s.till <= s.from {
		return nil, fmt.Errorf("schedule %q: the hours end before they start", text)
	}
	return s, nil
}

func timeOfDay(text string) (time.Duration, error) {
	t, err := time.Parse("15:04", text)
	if err != nil {
		return 0, fmt.Errorf("%q is no time of day as in 08:00", text)
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, nil
}

// Holds tells whether the schedule holds at t.
func (s *Schedule) Holds(t time.Time) bool {
	if s == nil {
		return true
	}
	t = t.In(s.loc)
	if !s.days[t.Weekday()] {
		return false
	}
	of := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
	return of >= s.from && of < s.till
}

func (s *Schedule) String() string {
	if s == nil {
		return "always"
	}
	return s.text + " " + s.loc.String()
}
