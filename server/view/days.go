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

import (
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// DefaultDays are the days a report by days is of unless asked for another
	// number, MaxDays at most: whole weeks, two at least, as the last is told
	// with the one before.
	DefaultDays = 28
	MaxDays     = model.MaxReportDays
	minDays     = 2 * weekDays
	weekDays    = 7
)

// DaysRange are the UTC days a report is of. A pipeline is of the day it was
// created, once it ended.
type DaysRange struct {
	From string `json:"from"`
	To   string `json:"to"`
	// CountedSince is the first day since which all pipelines are counted; it
	// moves back while those from before the server counted them are. Left out
	// when no day of the range is yet.
	CountedSince string `json:"counted_since,omitempty"`
	// Counting tells that those from before the server counted them still are
	// counted, or are to be: down to HistoryFrom.
	Counting bool `json:"counting"`
	// HistoryFrom is the first day that is counted at all.
	HistoryFrom string `json:"history_from"`
} //	@name	DaysRange

// dayWindow is the window of days of a report.
type dayWindow struct {
	from, to int64 // unix seconds, up to but not to
	n        int
	since    int64 // the first day counted, 0 if none

	counting    bool
	historyFrom int64
}

// newDayWindow is the window of the days before to, by what is kept since the
// history named, of so many days before today, is done.
func newDayWindow(a *Access, days int, today, to int64, historyKey string, historyDays int64) (dayWindow, error) {
	switch {
	case days == 0:
		days = DefaultDays
	case days < minDays || days > MaxDays || days%weekDays != 0:
		return dayWindow{}, InvalidError("days: want %d to %d, whole weeks", minDays, MaxDays)
	}
	history, err := a.Store().BackfillGet(historyKey)
	if err != nil {
		return dayWindow{}, err
	}
	w := dayWindow{
		from: to - int64(days)*model.DaySeconds, to: to, n: days,
		since: history.Whole, counting: !history.Done, historyFrom: history.Since,
	}
	if history.Since == 0 { // not begun: as it would today
		w.historyFrom = today - historyDays*model.DaySeconds
	}
	return w, nil
}

func (w dayWindow) index(day int64) int { return int((day - w.from) / model.DaySeconds) }

// week is the week of a day by its index: 0 the last 7 days, 1 those before.
func (w dayWindow) week(i int) int { return (w.n - 1 - i) / weekDays }

// weekFrom is the first day of a week.
func (w dayWindow) weekFrom(week int) int64 {
	return w.to - int64(week+1)*weekDays*model.DaySeconds
}

// counted tells whether all of a week is counted.
func (w dayWindow) counted(week int) bool { return w.since != 0 && w.since <= w.weekFrom(week) }

// byDay is a number of each day: 0 of those counted, null of those before.
func (w dayWindow) byDay() []*int64 {
	days := make([]*int64, w.n)
	for i := range days {
		if w.since != 0 && w.from+int64(i)*model.DaySeconds >= w.since {
			days[i] = new(int64)
		}
	}
	return days
}

// addDay adds n to the number of a day, unless that is not told.
func addDay(days []*int64, i int, n int64) {
	if days[i] != nil {
		*days[i] += n
	}
}

func (w dayWindow) told() DaysRange {
	r := DaysRange{From: dateOf(w.from), To: dateOf(w.to - model.DaySeconds), Counting: w.counting, HistoryFrom: dateOf(w.historyFrom)}
	if w.since != 0 && w.since < w.to {
		r.CountedSince = dateOf(w.since)
	}
	return r
}

func dateOf(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.DateOnly) }
