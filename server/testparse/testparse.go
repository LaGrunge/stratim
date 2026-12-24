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

// Package testparse reads the results of tests from the log of a step, a
// line at a time, as the frameworks print them: no report file is needed.
// Each framework a parser of its own, all fed every line; a framework that
// printed nothing gives no report.
package testparse

import (
	"strings"
	"unicode/utf8"
)

// Status is how a test ended.
type Status string

const (
	// Passed ran and passed.
	Passed Status = "passed"
	// Failed failed, its retries too if it had any.
	Failed Status = "failed"
	// Flaky failed, then passed when run again.
	Flaky Status = "flaky"
	// Skipped did not run: the test said it does not apply.
	Skipped Status = "skipped"
	// Disabled did not run: it is listed as disabled.
	Disabled Status = "disabled"
)

// Limits of what a report keeps.
const (
	// MaxName is the most bytes of a test's name.
	MaxName = 255
	// MaxMessage is the most bytes of the message of a result.
	MaxMessage = 255
	// MaxResults is the most tests of a report: a log printing more is cut
	// there, Truncated telling it.
	MaxResults = 100_000
)

// Result is a test's.
type Result struct {
	// Name is the test as its framework names it, with its combination:
	// "main.xa 'innodb'".
	Name   string
	Status Status
	// Runs are the times it ran, its retries among them; 0 if it did not.
	Runs int
	// DurationMS is how long its last run that passed took, in
	// milliseconds, 0 if not told.
	DurationMS int64
	// Line is the line of the log of its first failure, or of its result
	// if it did not fail.
	Line int
	// Message tells why it failed or did not run, one line, if the log
	// says it.
	Message string
	// MessageLine is the line Message starts at, 0 if it is Line or not
	// told.
	MessageLine int
	// Repeats tells that the result is one of ctest that only tells again what
	// those of gtest tell of its program: a sum of both leaves it out.
	Repeats bool
}

// Report is what a framework printed of its tests.
type Report struct {
	// Framework names it: "mtr", "gotest", "gtest", "ctest".
	Framework string
	// Results are the tests in the order their first result came.
	Results []Result
	// Truncated tells that the log had more than MaxResults tests.
	Truncated bool
	// PassedUnlisted tells that the log does not list all the tests that
	// passed, nor those skipped, as go test without -v: the counts are of
	// those it lists.
	PassedUnlisted bool
}

// Parser reads one framework's results.
type Parser interface {
	// Line takes the next line of the log, its number and text without
	// colors and line end. text is not retained.
	Line(n int, text []byte)
	// Report is what was read, nil if the framework printed nothing.
	Report() *Report
}

// Reader feeds the lines of one log to every parser.
type Reader struct {
	parsers []Parser
}

// NewReader is a Reader of a log, with a parser of each framework.
func NewReader() *Reader {
	cpp := newCppTests()
	return &Reader{parsers: []Parser{newMTR(), newGoTest(), gtestReport{cpp}, cpp}}
}

// Line takes the next line of the log.
func (r *Reader) Line(n int, text []byte) {
	for _, p := range r.parsers {
		p.Line(n, text)
	}
}

// Reports are those of the frameworks that printed results.
func (r *Reader) Reports() []*Report {
	var reports []*Report
	for _, p := range r.parsers {
		if rep := p.Report(); rep != nil {
			reports = append(reports, rep)
		}
	}
	return reports
}

// Counts are the tests of a report by status.
type Counts struct {
	Total, Passed, Failed, Flaky, Skipped, Disabled int
	// DurationMS sums the durations told.
	DurationMS int64
}

// Count counts the results of the report.
func (rep *Report) Count() Counts {
	return rep.count(func(*Result) bool { return true })
}

// CountRepeats counts those of the results that repeat others.
func (rep *Report) CountRepeats() Counts {
	return rep.count(func(res *Result) bool { return res.Repeats })
}

func (rep *Report) count(of func(*Result) bool) Counts {
	var c Counts
	for i := range rep.Results {
		res := &rep.Results[i]
		if !of(res) {
			continue
		}
		c.Total++
		c.DurationMS += res.DurationMS
		switch res.Status {
		case Passed:
			c.Passed++
		case Failed:
			c.Failed++
		case Flaky:
			c.Flaky++
		case Skipped:
			c.Skipped++
		case Disabled:
			c.Disabled++
		}
	}
	return c
}

// clip is s as a report keeps it: valid UTF-8, spaces trimmed, at most
// MaxName (or MaxMessage, the same) bytes cut between runes. It is a copy: a
// part of a line would keep all of it.
func clip(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, string(utf8.RuneError)), "\x00", ""))
	if len(s) <= MaxMessage {
		return strings.Clone(s)
	}
	cut := MaxMessage
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.Clone(s[:cut])
}
