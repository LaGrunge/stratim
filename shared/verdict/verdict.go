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

// Package verdict words how a wait for a pipeline ended, the same for the MCP
// tool ci_wait (its first line) and woodpecker-cli pipeline watch (its last
// line), so that an agent decides by the first word alone:
//
//	END <status>      the pipeline ended, whatever was waited for
//	MET <condition>   the condition waited for is met before the end
//	NEVER <condition> the condition can no longer be met (ci_wait only)
//	WAIT <why>        not decided yet: wait again
//	ERROR <why>       the wait could not run (pipeline watch only)
//
// END, MET and NEVER are final; WAIT asks for another wait; ERROR for a look
// at the error.
package verdict

import (
	"strings"
	"unicode"
)

// The first words of a verdict.
const (
	End   = "END"
	Met   = "MET"
	Never = "NEVER"
	Wait  = "WAIT"
	Error = "ERROR"
)

// unknown stands for an empty text; maxText bounds the bytes of one.
const (
	unknown = "unknown"
	maxText = 200
)

// Blocked is the status of a pipeline that waits for the approval of a
// person before it runs.
const Blocked = "blocked"

// Words are the first words of a verdict, the final ones first.
var Words = []string{End, Met, Never, Wait, Error}

// Final tells whether a verdict ends the wait for good.
func Final(line string) bool {
	word, _, _ := strings.Cut(line, " ")
	return word == End || word == Met || word == Never
}

// IsWait tells whether a verdict is WAIT: not yet, ask again.
func IsWait(line string) bool {
	word, _, _ := strings.Cut(line, " ")
	return word == Wait
}

// Ended tells whether a pipeline of the status ended: the statuses no
// pipeline leaves, as model.StatusValue.IsDone has them.
func Ended(status string) bool {
	switch status {
	case "success", "failure", "timeout", "killed", "canceled", "skipped", "error", "declined":
		return true
	default:
		return false
	}
}

// Line is a verdict: its word and what follows, cleaned to one line of
// printable text; an empty status or condition reads unknown.
func Line(word, what string, more ...string) string {
	parts := []string{word + " " + clean(what)}
	for _, m := range more {
		if m = clean(m); m != unknown {
			parts = append(parts, m)
		}
	}
	return strings.Join(parts, " · ")
}

// EndLine is the verdict of a pipeline that ended with the status, waited
// for until (finished, failed, stalled or step:<name>): END and the status,
// and of a wait for more than the end, whether that came.
func EndLine(status, until string, met bool, more ...string) string {
	var cond string
	switch {
	case until == "" || until == "finished":
	case met:
		cond = "met " + until
	default:
		cond = until + " never came"
	}
	return Line(End, status, append([]string{cond}, more...)...)
}

// WaitLine is the verdict of a wait not decided yet: why, and what to do
// next. Of a pipeline that was blocked when last seen it says that the
// pipeline waits for the approval of a person, which no wait brings about.
func WaitLine(status, why, next string) string {
	if status == Blocked {
		why += ": the pipeline was blocked when last seen, it waits for the approval of a person"
	}
	return Line(Wait, why+" — "+next)
}

// clean makes text one line of printable characters, unknown when empty.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxText {
		s = strings.ToValidUTF8(s[:maxText], "")
	}
	if s == "" {
		return unknown
	}
	return s
}
