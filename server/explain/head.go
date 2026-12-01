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

package explain

import (
	"strings"
)

const (
	// HeadLines are the most lines of the log before its end the rules
	// look at: the lines that look like causes, with lines around them.
	HeadLines = 2000
	// HeadBytes are the most bytes of those lines.
	HeadBytes = 1 << 20
	// A line that looks like a cause is kept with headBefore lines before
	// it and headAfter after it: the start of a test's output, the
	// goroutine trace after a Go panic, the output of a command ninja ran.
	headBefore = 5
	headAfter  = 30
)

// headMarks are what the rules look for, and what tells them a failure is
// none: of the lines before the end of a log, those with one of them are
// kept.
var headMarks = containsAny(append(append(append([]string{
	// MTR
	"[ fail ]", "[ retry-pass ]", "[ retry-fail ]", "Failing test(s):", "Completed: All ", "mysql-test-run",
	"mariadb-test-run", "mysqltest: ",
	// gtest and ctest
	gtestFailed, ": Failure", "% tests passed, ", "The following tests FAILED:", "Errors while running CTest",
	"No tests were found!!!", "***Failed", "***Exception", "***Timeout",
	// cmake, ninja, compilers and linkers
	"CMake Error", "FAILED: ", "ninja: error: ", "ninja: build stopped", "error: ", "Assertion `",
	// debhelper
	"missing files, aborting", dhCannotFind,
}, crashMarks...), linkerMarks...), oomMarks...)...)

// headMark tells a line the rules may look for.
func headMark(s string) bool {
	s = stripTestPrefix(s)
	t := strings.TrimLeft(s, " ")
	return strings.HasPrefix(t, "panic: ") || strings.HasPrefix(t, "fatal error: ") || isOOM(s) || headMarks(s)
}

// head keeps, of the lines before the end of a log, those that look like
// causes and the lines around them, the first ones first, up to HeadLines
// lines and HeadBytes bytes.
type head struct {
	lines []Line
	size  int
	// before holds the last lines not kept, after counts the lines still
	// kept after the last mark.
	before []Line
	after  int
	full   bool
}

// add looks at the next line of the log.
func (h *head) add(l Line) {
	if h.full {
		return
	}
	switch {
	case headMark(l.Text):
		for _, b := range h.before {
			h.keep(b)
		}
		h.before = h.before[:0]
		h.keep(l)
		h.after = headAfter
	case h.after > 0:
		h.after--
		h.keep(l)
	default:
		if len(h.before) == headBefore {
			h.before = append(h.before[:0], h.before[1:]...)
		}
		h.before = append(h.before, l)
	}
}

func (h *head) keep(l Line) {
	if h.full || len(h.lines) == HeadLines || h.size+len(l.Text) > HeadBytes {
		h.full = true
		return
	}
	h.lines = append(h.lines, l)
	h.size += len(l.Text)
}
