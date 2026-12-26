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
	"path"
	"regexp"
	"slices"
	"strings"
)

const playwrightKind = "playwright"

// playwrightTest is a test as Playwright's reporters for the terminal name it,
// in a rule of dashes if there is room: "[webkit] › tests/menus.spec.ts:430:5
// › on a phone › the menus ────", without the project if the config has none. A
// line that starts with a mark tells a run of it as it ends.
var playwrightTest = regexp.MustCompile(`^ +(\d+\) )?(?:\[[^\]]*\] › )?([^\s✓✘›-][^›]*?):(\d+)(?::\d+)? › (.+?)[ ─]*$`)

// playwrightFailedList is the header of the list of the tests that failed,
// those that passed on a retry being in another.
var playwrightFailedList = regexp.MustCompile(`^ +\d+ failed$`)

// playwrightStart is the first line of a run, playwrightEnd one of its end
// when tests passed, at once or on a retry.
var (
	playwrightStart = regexp.MustCompile(`^Running \d+ tests? using \d+ workers?`)
	playwrightEnd   = regexp.MustCompile(`^ +\d+ (?:flaky$|passed \()`)
)

// playwrightError is the first line of an error: "Error: ...",
// "TimeoutError: ...", "AssertionError [ERR_ASSERTION]: ...".
var playwrightError = regexp.MustCompile(`^\s+(\w*Error)(?: \[[^\]]*\])?: ?(.*)$`)

// playwrightName is the name of a test in the summary, or of its failure: the
// latter may go on with the step it failed in. Empty if the line has none.
func playwrightName(s string, failure bool) string {
	if !strings.Contains(s, " › ") {
		return ""
	}
	m := playwrightTest.FindStringSubmatch(s)
	if m == nil || (m[1] != "") != failure {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(s, " ─"))[len(m[1]):]
}

// playwrightMark tells a line the rule looks for.
func playwrightMark(s string) bool {
	if strings.Contains(s, " › ") {
		// not the lines of the tests that passed, of which there are many
		return playwrightTest.MatchString(s)
	}
	return strings.HasSuffix(s, " failed") && playwrightFailedList.MatchString(s) ||
		strings.HasPrefix(s, "Running ") && playwrightStart.MatchString(s) ||
		strings.HasPrefix(s, " ") && playwrightEnd.MatchString(s)
}

func playwright(in *Input) *Cause { return playwrightFailed(in, false) }

// playwrightFailed is the first test of Playwright's list of those that failed,
// with its first error. The title leaves out the browser: a test that fails
// alike in several has one cause. Failures before a later run that had none
// say less of why the step did, as that may have run them again: they are
// given only with less.
func playwrightFailed(in *Input, less bool) *Cause {
	// of runs one after another the last with failures
	list := lastIndex(in, func(s string) bool {
		return strings.HasSuffix(s, " failed") && playwrightFailedList.MatchString(s)
	})
	if list < 0 {
		return nil
	}
	if next := in.find(list, playwrightStart.MatchString); !less && next >= 0 && in.find(next, playwrightEnd.MatchString) >= 0 {
		return nil
	}
	first := ""
	var tests []string
	for _, l := range in.Lines[list+1:] {
		name := playwrightName(l.Text, false)
		if name == "" {
			break
		}
		if first == "" {
			first = name
		}
		if title := playwrightTitle(l.Text); !slices.Contains(tests, title) {
			tests = append(tests, title)
		}
	}
	if first == "" {
		return nil // of another tool
	}
	cause := &Cause{Line: in.Lines[list+1].N, Confidence: High, Excerpt: []Line{in.Lines[list+1]}}
	message := ""
	for i, l := range slices.Backward(in.Lines[:list]) {
		if name := playwrightName(l.Text, true); name == first || strings.HasPrefix(name, first+" › ") {
			cause.Line, message, cause.Excerpt = playwrightFailure(in.Lines[i:list])
			break
		}
	}
	if message == "" {
		message = "failed"
	}
	// the count before the message, which may be cut
	cause.Title = tests[0] + more(len(tests)-1) + ": " + message
	return cause
}

// playwrightTitle is a test without its browser, by the name of its file.
func playwrightTitle(s string) string {
	m := playwrightTest.FindStringSubmatch(s)
	return path.Base(m[2]) + ":" + m[3] + " › " + m[4]
}

// playwrightFailure is the first error of a failure, whose lines start with
// its header: the line it is at, what it says, and the lines that show it.
func playwrightFailure(lines []Line) (at int, message string, excerpt []Line) {
	at = lines[0].N
	excerpt = lines[:1:1]
	timeout := ""
	for i, l := range lines[1:] {
		text := strings.TrimSpace(l.Text)
		// a retry, another failure, or the files of this one
		if strings.HasPrefix(text, "Retry #") || strings.HasPrefix(text, "Error Context: ") ||
			strings.HasPrefix(text, "attachment #") || playwrightName(l.Text, true) != "" {
			break
		}
		if text == "" {
			continue
		}
		if len(excerpt) < maxExcerptLines {
			excerpt = append(excerpt, l)
		}
		if message != "" {
			continue
		}
		if strings.HasPrefix(text, "Test timeout of ") {
			at, timeout = l.N, strings.TrimSuffix(text, ".")
			continue
		}
		if m := playwrightError.FindStringSubmatch(l.Text); m != nil {
			at = l.N
			message = playwrightMessage(m[1], m[2], lines[i+2:])
		}
	}
	switch {
	case timeout == "":
	case message == "":
		message = timeout
	case !strings.Contains(strings.ToLower(message), "timeout"):
		message = timeout + ": " + message
	}
	return at, message, excerpt
}

// playwrightMessage is what an error of the kind says: its first line, or the
// next with text, without the comment of a matcher ("// Object.is equality").
func playwrightMessage(kind, text string, next []Line) string {
	for i := 0; strings.TrimSpace(text) == "" && i < len(next); i++ {
		text = next[i].Text
	}
	text, _, _ = strings.Cut(strings.TrimSpace(text), " // ")
	if kind != "Error" {
		return kind + ": " + text
	}
	return text
}
