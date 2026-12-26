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
	"bytes"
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

// headMarkList are what the rules look for, and what tells them a failure
// is none: of the lines before the end of a log, those with one of them are
// kept.
var headMarkList = append(append(append([]string{
	// MTR
	"[ fail ]", "[ retry-pass ]", "[ retry-fail ]", "Failing test(s):", "Completed: All ", "mysql-test-run",
	"mariadb-test-run", "mysqltest: ",
	// go test: results, packages, the header of compiler errors, -json
	"--- FAIL: ", "FAIL\t", ".test]", "WARNING: DATA RACE", `"Action":"fail"`, `"Action":"build-`,
	// gtest and ctest
	gtestFailed, ": Failure", "% tests passed, ", "The following tests FAILED:", "Errors while running CTest",
	"No tests were found!!!", "***Failed", "***Exception", "***Timeout",
	// cmake, ninja, compilers and linkers
	"CMake Error", "FAILED: ", "ninja: error: ", "ninja: build stopped", "error: ", "Assertion `",
	// debhelper
	"missing files, aborting", dhCannotFind,
}, crashMarks...), linkerMarks...), oomMarks...)

var headMarks = containsAny(headMarkList...)

// headHints are bytes one of which a line has if it may be a mark: what
// headMark looks for, checked before the line is made a string.
var headHints = func() [][]byte {
	hints := [][]byte{[]byte("panic: "), []byte("fatal error: "), []byte(" Killed "), []byte(" › "), []byte(" failed"), []byte("Running "), []byte(" flaky"), []byte(" passed (")}
	for _, m := range headMarkList {
		hints = append(hints, []byte(m))
	}
	return hints
}()

// mayBeHeadMark tells, without allocating, a line headMark may tell.
func mayBeHeadMark(text []byte) bool {
	for _, h := range headHints {
		if bytes.Contains(text, h) {
			return true
		}
	}
	return false
}

// headMark tells a line the rules may look for.
func headMark(s string) bool {
	s = stripTestPrefix(s)
	t := strings.TrimLeft(s, " ")
	return strings.HasPrefix(t, "panic: ") || strings.HasPrefix(t, "fatal error: ") || isOOM(s) || headMarks(s) || playwrightMark(s)
}

// head keeps, of the lines before the end of a log, those that look like
// causes and the lines around them, the first ones first, up to HeadLines
// lines and HeadBytes bytes. A line is made a string only when it is kept.
type head struct {
	lines []Line
	size  int
	// before holds the last lines not kept, as a ring from start, and after
	// counts the lines still kept after the last mark.
	before      [headBefore]headLine
	start, held int
	after       int
	full        bool
}

// headLine is a line of the ring of a head, its text reused.
type headLine struct {
	n    int
	text []byte
}

// add looks at the next line of the log, n, without its escape sequences;
// text is not kept.
func (h *head) add(n int, text []byte) {
	if h.full {
		return
	}
	switch {
	case mayBeHeadMark(text) && headMark(string(text)):
		for i := range h.held {
			b := &h.before[(h.start+i)%headBefore]
			h.keep(b.n, b.text)
		}
		h.start, h.held = 0, 0
		h.keep(n, text)
		h.after = headAfter
	case h.after > 0:
		h.after--
		h.keep(n, text)
	default:
		i := (h.start + h.held) % headBefore
		if h.held == headBefore {
			h.start = (h.start + 1) % headBefore
		} else {
			h.held++
		}
		h.before[i].n = n
		// enough to be cut as keep cuts it
		h.before[i].text = append(h.before[i].text[:0], text[:min(len(text), MaxLineBytes+1)]...)
	}
}

func (h *head) keep(n int, text []byte) {
	if h.full {
		return
	}
	l := Line{N: n, Text: truncateBytes(string(text), MaxLineBytes)}
	if len(h.lines) == HeadLines || h.size+len(l.Text) > HeadBytes {
		h.full = true
		return
	}
	h.lines = append(h.lines, l)
	h.size += len(l.Text)
}
