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
	"fmt"
	"regexp"
	"strings"
)

// errorWords make a line look like an error to the generic cause.
var errorWords = []string{
	"error", "err!", "fatal", "failed", "failure", "exception", "cannot ", "not found", "denied", "abort",
	"exceeded", "unknown word",
}

// noErrors is a count of none: "0 errors", "0 tests failed".
var noErrors = regexp.MustCompile(`\b0 (?:[a-z]+ )?(?:errors?|failed|failures?)\b`)

// buildkitPrefix is the step and time docker build's plain progress puts
// before the output of a RUN: "#12 3.405 ".
var buildkitPrefix = regexp.MustCompile(`^#\d+ \d+(?:\.\d+)? `)

// warnings are the lines tools tell a warning on, whatever words they have.
var warnings = []*regexp.Regexp{
	regexp.MustCompile(`^npm warn\b`),             // npm warn exec ... not found
	regexp.MustCompile(`^warn(?:ing)?(?::|!|\s)`), // WARNING: ..., warn something
	regexp.MustCompile(`^\[warn(?:ing)?\]`),       // [warn] ...
	regexp.MustCompile(`^w: `),                    // apt, the Kotlin compiler
	regexp.MustCompile(`: warning(?::| c\d+)`),    // gcc a.c:3:1: warning:, Visual C++ a.c(3): warning C4101
}

// failingWarnings are the lines a tool fails on that it tells as warnings:
// prettier --check ends on "[warn] Code style issues found ...", and on
// nothing else but the files it would change.
var failingWarnings = []*regexp.Regexp{
	regexp.MustCompile(`^\[warn\] code style issues (?:were )?found\b`),
}

// lineText is a line as the generic cause reads it: lower-cased, trimmed,
// without docker build's prefix.
func lineText(s string) string {
	return buildkitPrefix.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "")
}

func looksLikeError(s string) bool {
	lower := lineText(s)
	if strings.Contains(lower, "-werror") || (strings.Contains(lower, "0 ") && noErrors.MatchString(lower)) {
		return false
	}
	for _, f := range failingWarnings {
		if f.MatchString(lower) {
			return true
		}
	}
	// a command the shell traces (set -x) is not its output:
	// + ctest --output-on-failure
	if strings.HasPrefix(lower, "+ ") || !containsAny(errorWords...)(lower) {
		return false
	}
	for _, w := range warnings {
		if w.MatchString(lower) {
			return false
		}
	}
	return true
}

// exitLines are the lines that only tell that a command failed, or where
// its log is, as a runner of commands ends on: the lines before say why.
var exitLines = []*regexp.Regexp{
	regexp.MustCompile(`^\[elifecycle\]`),                                 // pnpm
	regexp.MustCompile(`^(?:\S+ )?command failed with exit code \d+\.?$`), // pnpm, yarn
	regexp.MustCompile(`^make(?:\[\d+\])?: \*\*\* \[.*\] error \d+$`),     // make
	regexp.MustCompile(`^make(?:\[\d+\])?: target .* not remade because of errors\.$`),
	regexp.MustCompile(`exited with (?:exit )?code \d+\.?$`),
	regexp.MustCompile(`^error: process completed with exit code \d+\.?$`),
	regexp.MustCompile(`^error: script returned exit code \d+$`),
	regexp.MustCompile(`^npm (?:err!|error) (?:a complete log of this run|errno |path |syscall |signal |command )`),
	regexp.MustCompile(`did not complete successfully: exit code: \d+$`), // docker build
}

func isExitLine(s string) bool {
	lower := lineText(s)
	for _, e := range exitLines {
		if e.MatchString(lower) {
			return true
		}
	}
	return false
}

const (
	// GenericWindow are the last lines the generic cause looks at.
	genericWindow = 200
	// GenericGap is the most lines apart two error lines of one error are.
	genericGap = 10
)

// generic is the cause when no rule matches: the exit code and the last error
// a log tells. The lines that look like errors, other than those a runner of
// commands ends on, come in groups; the last group is the error, and its
// first line, which the rest follow from, the title: the first of a cascade
// of compiler errors, the failed test before the summary of the tests, not a
// warning or the setup line far before it. The excerpt is that group, and
// the lines the runner ended on; else the last lines.
func generic(in *Input) *Cause {
	var errs []Line
	for _, l := range in.Lines[max(len(in.Lines)-genericWindow, 0):] {
		if looksLikeError(l.Text) {
			errs = append(errs, l)
		}
	}
	end := len(errs)
	for end > 0 && isExitLine(errs[end-1].Text) {
		end--
	}
	if end == 0 {
		end = len(errs) // only the lines a runner ends on: they are all there is
	}
	start := end - 1
	for start > 0 && errs[start].N-errs[start-1].N <= genericGap {
		start--
	}

	title := fmt.Sprintf("exit code %d", in.ExitCode)
	if in.ExitCode == 0 {
		title = "the step ended with status " + string(in.State)
		if in.After && in.Error != "" {
			title = in.Error // it tells what became of it
		}
	}
	if len(errs) == 0 {
		excerpt := in.lastLines()
		if len(excerpt) == 0 && !in.Gone {
			title += ", the log is empty"
		}
		return &Cause{Kind: GenericKind, Title: title, Line: lineOf(excerpt), Confidence: Low, Excerpt: excerpt}
	}
	at := errs[max(start, 0)]
	excerpt := errs[max(start, 0):]
	if len(excerpt) > tailLines {
		// the first lines of the error, and the line the runner ended on
		excerpt = append(excerpt[:tailLines-1:tailLines-1], excerpt[len(excerpt)-1])
	}
	return &Cause{Kind: GenericKind, Title: title + ": " + strings.TrimSpace(at.Text), Line: at.N, Confidence: Low, Excerpt: excerpt}
}
