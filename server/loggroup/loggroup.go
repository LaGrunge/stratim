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

// Package loggroup finds the groups of the lines of a log: the commands of a step, by the
// line that echoes each, and within them what is between ::group::name and ::endgroup::.
package loggroup

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

const (
	// MaxGroups is how many groups of a log are told, but for the after.
	MaxGroups = 2000

	maxTitle = 200
	// What of a line is looked at: a title is at its start.
	maxHead = 4 << 10
)

// Kind is what makes a group.
type Kind string //	@name	LogGroupKind

const (
	// KindCommand is a command, with what it wrote.
	KindCommand Kind = "command"
	// KindGroup is what is between ::group::name and ::endgroup::, within a command.
	KindGroup Kind = "group"
	// KindAfter is the `after` of the step, with its commands within.
	KindAfter Kind = "after"
)

// Group is lines of a log that belong together.
type Group struct {
	// From and To are its first line, that with its title, and its last, from 1. An after
	// that wrote nothing yet has a To before its From.
	From int `json:"from"`
	To   int `json:"to"`
	// Title is the first line of the command, or the name, cut at 200 bytes.
	Title string `json:"title"`
	Kind  Kind   `enums:"command,group,after" json:"kind"`
	// TS is when it began, in seconds since the step started, and DurationS how long
	// it took: until what follows it began, or its part ended. Not there while it is open.
	TS        int64  `json:"t_s"`
	DurationS *int64 `json:"duration_s,omitempty"`
	// Open tells that it goes on: the step writes into it.
	Open bool `json:"open,omitempty"`
} //	@name	LogGroup

// Table has the groups of a log by their first line, one before those within it.
type Table struct {
	Groups []Group `json:"groups,omitempty"`
	// TooMany tells that there are more than 2000: those within the commands are left out,
	// and the commands too if they alone are more.
	TooMany bool `json:"too_many_groups,omitempty"`
}

// Encode gives the table as Decode reads it.
func (t Table) Encode() ([]byte, error) { return json.Marshal(t) }

// Decode reads a table, an empty one of nothing.
func Decode(data []byte) (t Table, err error) {
	if len(data) > 0 {
		err = json.Unmarshal(data, &t)
	}
	return t, err
}

var (
	// The mark with which the backends echo a command, common.CommandMarker.
	command      = []byte("▶  ")
	begin        = []byte("::group::")
	end          = []byte("::endgroup::")
	esc     byte = 0x1b
)

// Scanner finds the groups in the lines of a log, given in their order.
type Scanner struct {
	after   int // the first line of the after, from 0
	groups  []Group
	tooMany bool // the commands only are kept, if they are not too many too
	none    bool
	// the open command and the open group in it, -1 of none
	command, group int
	untitled       bool // the title of the command is in the next line that is not empty
	last           int  // from 1
	buf            []byte
}

// NewScanner makes a scanner of the log of the step.
func NewScanner(step *model.Step) *Scanner {
	return &Scanner{after: afterOf(step), command: -1, group: -1}
}

// afterOf is where the after of the step begins, from 0, math.MaxInt if it did not.
func afterOf(step *model.Step) int {
	_, to := step.LogPart(model.PartCommands)
	return to
}

// Goes tells whether the scanner can go on with the log of the step as it is now: not if
// lines of its after were taken for some of its commands.
func (s *Scanner) Goes(step *model.Step) bool {
	after := afterOf(step)
	if after != s.after && min(after, s.after) < s.last {
		return false
	}
	s.after = after
	return true
}

// Next is the number of the line to go on from, from 0.
func (s *Scanner) Next() int { return s.last }

// Add takes the next line.
func (s *Scanner) Add(entry *model.LogEntry) {
	if s.none {
		s.last = entry.Line + 1
		return
	}
	if entry.Line >= s.after && s.last <= s.after {
		s.close(&s.group, s.last, entry.Time)
		s.close(&s.command, s.last, entry.Time)
		s.untitled = false
	}
	n := entry.Line + 1
	switch head := s.head(entry.Data); {
	case bytes.HasPrefix(head, command):
		s.close(&s.group, s.last, entry.Time)
		s.close(&s.command, s.last, entry.Time)
		s.command = s.open(KindCommand, n, head[len(command):], entry.Time)
		s.untitled = s.groups[s.command].Title == ""
	case s.untitled && len(head) > 0:
		s.groups[s.command].Title, s.untitled = titleOf(head), false
	case s.tooMany:
	case bytes.HasPrefix(head, begin):
		// as where the convention is from: a group ends the one before
		s.close(&s.group, s.last, entry.Time)
		s.group = s.open(KindGroup, n, head[len(begin):], entry.Time)
	case bytes.HasPrefix(head, end):
		s.close(&s.group, n, entry.Time)
	}
	if len(s.groups) > MaxGroups {
		s.drop()
	}
	s.last = n
}

// drop leaves out the groups within the commands, or all if there are none of those.
func (s *Scanner) drop() {
	if s.tooMany {
		s.groups, s.command, s.none, s.untitled = nil, -1, true, false
		return
	}
	s.tooMany = true
	open := s.command >= 0
	s.groups = slices.DeleteFunc(s.groups, func(g Group) bool { return g.Kind != KindCommand })
	s.command, s.group = -1, -1
	if open {
		s.command = len(s.groups) - 1 // the last one
	}
	if len(s.groups) > MaxGroups {
		s.drop()
	}
}

// head is the start of the line without its escape sequences, if a group may begin or end
// with it, or it may be a title, else nothing: most lines cost a look at one byte.
func (s *Scanner) head(line []byte) []byte {
	line = bytes.TrimLeft(line, " \t")
	if len(line) == 0 || line[0] != command[0] && line[0] != begin[0] && line[0] != esc && !s.untitled {
		return nil
	}
	line = line[:min(len(line), maxHead)]
	if line[0] == esc && !s.untitled && !bytes.Contains(line, command) && !bytes.Contains(line, begin[:2]) {
		return nil
	}
	s.buf = ansi.StripLine(s.buf[:0], line)
	return bytes.TrimLeft(s.buf, " \t")
}

func (s *Scanner) open(kind Kind, line int, title []byte, at int64) int {
	s.groups = append(s.groups, Group{From: line, To: line, Title: titleOf(title), Kind: kind, TS: at, Open: true})
	return len(s.groups) - 1
}

func titleOf(text []byte) string {
	text = bytes.TrimSpace(text)
	return strings.TrimSpace(strings.ToValidUTF8(string(text[:min(len(text), maxTitle)]), ""))
}

func (s *Scanner) close(open *int, to int, at int64) {
	if *open < 0 {
		return
	}
	g := &s.groups[*open]
	g.To = to
	g.end(at)
	*open = -1
}

func (g *Group) end(at int64) {
	took := max(at-g.TS, 0)
	g.DurationS, g.Open = &took, false
}

// Table gives the groups of the lines so far.
func (s *Scanner) Table() Table {
	groups := slices.Clone(s.groups)
	for _, i := range []int{s.command, s.group} {
		if i >= 0 {
			groups[i].To = s.last
		}
	}
	return Table{Groups: groups, TooMany: s.tooMany}
}

// Of gives the table as it is of the step now, whose log has so many lines: with its after
// as a group, and the groups that go on ended with their part, if that ended.
func (t Table) Of(step *model.Step, lines int) Table {
	groups := slices.DeleteFunc(slices.Clone(t.Groups), func(g Group) bool { return g.From > lines }) // found since
	var commandsEnd, end int64
	if step.State.IsDone() {
		commandsEnd, end = step.Finished, step.Finished
	}
	after := afterOf(step)
	if after < math.MaxInt {
		after = min(after, lines) // the lines before it may be on their way
		commandsEnd = step.After.Started
		if step.After.Finished > 0 {
			end = step.After.Finished
		}
	}
	finish := func(g *Group, end int64) {
		if g.Open && end > 0 {
			g.end(end - step.Started)
		}
	}
	for i := range groups {
		g := &groups[i]
		g.To = min(g.To, lines)
		if g.From > after {
			finish(g, end)
		} else {
			g.To = min(g.To, after)
			finish(g, commandsEnd)
		}
	}
	if after < math.MaxInt {
		g := Group{From: after + 1, To: lines, Title: "after:", Kind: KindAfter, TS: max(step.After.Started-step.Started, 0), Open: true}
		finish(&g, end)
		at := slices.IndexFunc(groups, func(o Group) bool { return o.From >= g.From })
		if at < 0 {
			at = len(groups)
		}
		groups = slices.Insert(groups, at, g)
	}
	return Table{Groups: groups, TooMany: t.TooMany}
}
