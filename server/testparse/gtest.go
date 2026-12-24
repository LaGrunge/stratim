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

package testparse

import (
	"bytes"
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// GTest is the framework of GoogleTest.
const GTest = "gtest"

const (
	// The lines of the log a message of GoogleTest is made of.
	gtestMessageLines = 8
	// The most bytes kept of a line that may become a message.
	cppLineBytes = 512
	// The most suites of a program whose failures out of a test are kept, the
	// most tests of it that run, and the most programs ctest runs, at once.
	cppMaxNames = 256
	// The most results held of all programs, and the bytes of their names.
	cppMaxHeld      = 10_000
	cppMaxHeldBytes = 1 << 20
	// The most failures kept of an output until a result takes them.
	cppMaxTold = 64
)

// cppNote is a text of a log and its line.
type cppNote struct {
	text string
	line int
	// skip tells it is why a test was skipped, not why it failed
	skip bool
	// only is the test that ran if no other did, suite the one it is noted of
	only  *testRunning
	suite string
}

// gtestCase is a test of GoogleTest in a program: a ctest test, or none.
type gtestCase struct{ program, name string }

// testRuns are the runs of a test, as one result.
type testRuns struct {
	Result
	program string
	// failedAt is the line of its last failure
	failedAt int
}

// add merges a run into those before: a test that failed, then passed, is
// flaky.
func (t *testRuns) add(res *Result) {
	if res.Status == Failed {
		t.failedAt = res.Line
	}
	old := t.Status
	if res.Status == Passed && old == Failed && strings.HasSuffix(t.program, mixedPart) {
		t.Runs += res.Runs // of either program
		return
	}
	t.Runs += res.Runs
	switch res.Status {
	case Failed:
		if old != Failed && old != Flaky {
			t.Line, t.Message, t.MessageLine = res.Line, res.Message, res.MessageLine
		}
		t.Status = Failed
	case Passed:
		t.DurationMS = res.DurationMS
		switch old {
		case Failed:
			t.Status = Flaky
		case Skipped, Disabled:
			t.Status, t.Line, t.Message, t.MessageLine = Passed, res.Line, "", 0
		}
	case Skipped:
		if old == Disabled {
			t.Status, t.Line, t.Message, t.MessageLine = Skipped, res.Line, res.Message, res.MessageLine
		}
	}
}

// testRunning is a test of GoogleTest that started.
type testRunning struct {
	// name is its name, that of a long one as goName makes it; length is that
	// of the whole
	name   string
	length int
	line   int
	// skip is why it was skipped, crash the first line of a crash
	skip  *cppNote
	crash cppNote
	// left is the line that tells its program may have ended without its result:
	// of a crash, or of the next command of the step
	left int
	// shared tells that a test of another program ran in its time
	shared bool
	// held are the results told while it ran: it printed them if it ends
	held []heldResult
}

func newRunning(name string, line int) *testRunning {
	r := &testRunning{name: strings.Clone(name), length: len(name), line: line}
	if len(name) > MaxName {
		r.name = goName(name)
	}
	return r
}

// starts tells whether the text starts with the whole name.
func (r *testRunning) starts(text string) bool {
	if len(text) < r.length || (len(text) > r.length && text[r.length] != ' ' && text[r.length] != ',') {
		return false
	}
	if r.length > MaxName {
		return goName(text[:r.length]) == r.name
	}
	return strings.HasPrefix(text, r.name)
}

// heldResult is a result that may be text a test printed.
type heldResult struct {
	*Result
	part string
}

// doubtedResult is a result with the line of the message it got.
type doubtedResult struct {
	gtestCase
	line int
}

// cppOutput is the output of a program, or of what a log has of no program
// it names.
type cppOutput struct {
	// program is the ctest test it is of, reason how that one ended if the
	// log told it before the output
	program, reason string
	// stray stands for the program if the log did not tell its start
	stray string
	// part is the program of GoogleTest its tests are of: one of several of
	// the output, counted by index, unless it repeats its own. over tells it
	// ended, repeats that it runs its tests again.
	part          string
	index         int
	over, repeats bool
	// held are results of tests the log did not tell the start of, nor what
	// failed in them, until the end of a program tells they are no text a test
	// prints; isGTest tells the program is one of GoogleTest before that
	held    []heldResult
	isGTest bool
	// notHeld tells that there was no room for one more
	notHeld bool
	// used tells the lines are looked at for more than results
	used    bool
	running []*testRunning
	// suite is the one whose tests run, notes what failed out of a test, by
	// suite
	suite string
	notes map[string]*cppNote
	// message is the note whose lines follow, messageLines how many had
	message      *cppNote
	messageLines int
	// told are the failures no result took yet, spent those one took as more of
	// its own; mixed tells that programs write at once
	told, spent []*cppNote
	mixed       bool
	// doubted are the results whose message is of another test if programs turn
	// out to write at once
	doubted []doubtedResult
	// outside are the failures no result took until their program seemed to
	// end: the result of a test may follow
	outside int
	// ran are the tests of the program that ended last, at the line ranAt,
	// failures the results that failed since the totals before
	ran, failures int64
	ranAt         int
	// outlived is the test that ran when the only program that ran ended: it is
	// of one that crashed before, unless its result comes
	outlived *testRunning
	// markAt is the line of the last mark: what fails after it and before the
	// next one is of one test, as programs write
	markAt int
	// open are the programs that run their tests, more than one if they write
	// at once, the last since the line openAt
	open, openAt int
	// totalsDue are the programs whose tests ended and whose totals did not come
	totalsDue int
	// last is the last line with text, lastLine its number; ended tells no
	// more lines are of the tests
	last     []byte
	lastLine int
	ended    bool
	// failing is the first test that failed, failed how many did, skipped why
	// the first skipped one was, listed whether any test told its result
	failing, skipped cppNote
	failed           int
	listed           bool
}

const (
	gtestRun      = "[ RUN      ] "
	gtestOK       = "[       OK ] "
	gtestFailed   = "[  FAILED  ] "
	gtestSkipped  = "[  SKIPPED ] "
	gtestDisabled = "[ DISABLED ] "
	gtestPassed   = "[  PASSED  ] "
	gtestSuite    = "[----------] "
	gtestAll      = "[==========] "
)

// gtestMark finds the mark GoogleTest starts a line with, after what the
// test printed without its end too: its index, -1 if there is none.
func gtestMark(text []byte) int {
	for from := 0; ; {
		i := bytes.IndexByte(text[from:], '[')
		if i < 0 {
			return -1
		}
		from += i
		if len(text)-from < len(gtestRun) {
			return -1
		}
		if text[from+len(gtestRun)-2] == ']' {
			switch string(text[from : from+len(gtestRun)]) {
			case gtestRun, gtestOK, gtestFailed, gtestSkipped, gtestDisabled, gtestPassed, gtestSuite, gtestAll:
				return from
			}
		}
		from++
	}
}

// gtestLine reads a line of the output o.
func (p *cppTests) gtestLine(o *cppOutput, n int, text []byte) {
	if i := gtestMark(text); i >= 0 {
		start := len(bytes.TrimLeft(text[:i], " \t")) == 0
		if p.gtestMarked(o, n, string(text[i:i+len(gtestRun)]), string(text[i+len(gtestRun):]), start) {
			o.markAt = n
			return
		}
	}
	switch {
	case bytes.HasPrefix(text, []byte("Repeating all tests (iteration ")):
		o.repeats = !bytes.HasPrefix(text, []byte("Repeating all tests (iteration 1)"))
	case bytes.HasPrefix(text, []byte("Running main() from ")), bytes.HasPrefix(text, []byte("Note: Google Test ")):
		o.isGTest = true
	}
	if where, skip, ok := gtestPlace(text); ok {
		o.note(cppNote{text: where, line: n, skip: skip})
		return
	}
	if o.message != nil {
		if o.messageLines++; !o.message.add(text) || o.messageLines == gtestMessageLines {
			o.message = nil
		}
	}
	if !o.used || o.ended {
		return
	}
	trimmed := bytes.TrimSpace(text)
	if len(trimmed) == 0 {
		return
	}
	if o.program == "" && o.stray == "" && bytes.HasPrefix(trimmed, []byte("+ ")) {
		o.left(n)
		o.ended = true // the next command of the step
		return
	}
	if len(o.running) > 0 {
		if r := o.running[len(o.running)-1]; r.crash.line == 0 && isCrash(trimmed) {
			o.left(n)
			r.crash = cppNote{text: string(trimmed[:min(len(trimmed), cppLineBytes)]), line: n}
		}
	}
	o.last, o.lastLine = append(o.last[:0], trimmed[:min(len(trimmed), cppLineBytes)]...), n
}

// gtestPlace reads the first line of a failure, or of a skip,
// "/src/rows.cpp:12: Failure": the file and its line, none if unknown.
func gtestPlace(text []byte) (where string, skip, ok bool) {
	at, ok := bytes.CutSuffix(text, []byte(": Failure"))
	if !ok {
		if at, ok = bytes.CutSuffix(text, []byte(": Skipped")); !ok {
			return "", false, false
		}
		skip = true
	}
	if bytes.HasSuffix(at, []byte("unknown file")) {
		return "", skip, true
	}
	colon := bytes.LastIndexByte(at, ':')
	if colon <= 0 || colon == len(at)-1 {
		return "", false, false
	}
	for _, c := range at[colon+1:] {
		if c < '0' || c > '9' {
			return "", false, false
		}
	}
	at = at[bytes.LastIndexAny(at[:colon], `/\`)+1:]
	return string(at[max(0, len(at)-cppLineBytes):]) + ":", skip, true
}

// add adds a line to the message, false if it is over.
func (c *cppNote) add(text []byte) bool {
	text = bytes.TrimSpace(text)
	if len(text) == 0 || len(c.text) > MaxMessage {
		return false
	}
	switch {
	case c.text == "":
	case strings.HasSuffix(c.text, ":"):
		c.text += " "
	default:
		c.text += ", "
	}
	c.text += string(text[:min(len(text), cppLineBytes)])
	return true
}

// message is what a result keeps of the note.
func (c *cppNote) message() string {
	return clip(strings.TrimSuffix(c.text, ":"))
}

// left tells that the program of the test that runs may have ended at the line
// n: the failures after it are not of that test.
func (o *cppOutput) left(n int) {
	o.spent, o.doubted, o.failures = nil, nil, 0
	if len(o.running) > 0 {
		o.running[len(o.running)-1].left = n
	}
}

// note keeps a failure for the result it is of. One told out of the tests is of
// the suite: the first one, before any skip. A test that a program left when it
// crashed does not run for the next one. While one runs the failure may be text
// it prints, and only its result tells.
func (o *cppOutput) note(note cppNote) {
	o.message, o.messageLines = nil, 0
	var r *testRunning
	if len(o.running) > 0 {
		r = o.running[len(o.running)-1]
	}
	switch {
	case !note.skip:
		if len(o.told) == cppMaxTold {
			o.told = o.told[:cppMaxTold-1] // the first ones are what tests are told by
		}
		note.only = o.alone()
		o.told, o.message = append(o.told, &note), &note
	case r != nil:
		if r.skip == nil {
			r.skip, o.message = &note, &note
		}
		return
	}
	if r != nil && (r.line > o.openAt || o.leftAt() == 0) {
		return
	}
	if old := o.notes[o.suite]; (old == nil && len(o.notes) == cppMaxNames) || (old != nil && (!old.skip || note.skip)) {
		return
	}
	if o.notes == nil {
		o.notes = make(map[string]*cppNote)
	}
	note.suite = o.suite
	o.notes[o.suite], o.message = &note, &note
}

// claim gives the failure of a result that failed, of the test r if the log
// told its start: the first of those told after the line from. If others may be
// of tests that shared its time, it gives one only if no other was running, if
// there is just one, or if no mark came between them and the result. The second
// result tells whether there was any.
func (o *cppOutput) claim(r *testRunning, from int, shared bool) (note *cppNote, told bool) {
	var of, own []*cppNote
	for _, n := range o.told {
		switch {
		case n.line <= from:
		case o.mixed || r == nil || n.only == nil:
			of = append(of, n)
		case n.only == r:
			of, own = append(of, n), append(own, n)
		}
	}
	switch {
	case len(of) == 0:
		return nil, false
	case !shared || len(of) == 1 || of[0].line > o.markAt:
	case len(own) > 0:
		of = own
	default:
		o.forget(of[0])
		return nil, true
	}
	o.take(of)
	o.spent = append(o.spent, of[1:]...)
	o.spent = o.spent[max(0, len(o.spent)-cppMaxTold):]
	return of[0], true
}

// claimCrashed gives the failure of a test that ended without its result: the
// first one told before it was left, of which it is sure.
func (o *cppOutput) claimCrashed(r *testRunning) *cppNote {
	var of []*cppNote
	for _, n := range o.told {
		if n.line > r.line && (r.left == 0 || n.line < r.left) && (!r.shared || (n.only == r && !o.mixed)) {
			of = append(of, n)
		}
	}
	if len(of) == 0 {
		return nil
	}
	o.take(of)
	return of[0]
}

// alone is the test that runs if it is the only one, nil if not.
func (o *cppOutput) alone() *testRunning {
	var only *testRunning
	for _, r := range o.running {
		switch {
		case r.left != 0:
		case only != nil:
			return nil
		default:
			only = r
		}
	}
	return only
}

// take takes the failures off those told.
func (o *cppOutput) take(of []*cppNote) {
	o.told = slices.DeleteFunc(o.told, func(n *cppNote) bool { return slices.Contains(of, n) })
	for _, n := range of {
		o.forget(n)
	}
}

// forget takes the failure off that of its suite.
func (o *cppOutput) forget(n *cppNote) {
	if o.notes[n.suite] == n {
		delete(o.notes, n.suite)
	}
}

// leftAt is the line all tests that run were left at, 0 if one may run still.
func (o *cppOutput) leftAt() int {
	at := 0
	for _, r := range o.running {
		if r.left == 0 {
			return 0
		}
		at = max(at, r.left)
	}
	return at
}

// overlap tells that r ends, or a test the log told no start of if r is nil,
// while others run.
func (o *cppOutput) overlap(r *testRunning) {
	for _, other := range o.running {
		if other == r || other.left != 0 {
			continue
		}
		if r == nil {
			o.mixed = true
		} else if o.mixed || other.line > o.openAt || other.line > r.line {
			r.shared = true
		}
		other.shared = true
	}
}

// cppCrashMarks are what runtimes, sanitizers and shells print of a crash.
var cppCrashMarks = [][]byte{
	[]byte("Sanitizer: "),
	[]byte(": runtime error: "),
	[]byte("Segmentation fault"),
	[]byte("terminate called "),
	[]byte("stack smashing detected"),
	[]byte("Assertion `"),
	[]byte("Aborted"),
}

func isCrash(text []byte) bool {
	return slices.ContainsFunc(cppCrashMarks, func(m []byte) bool { return bytes.Contains(text, m) })
}

// gtestMarked reads a line of GoogleTest, rest what follows its mark; start
// tells the mark starts the line. It is false if the line only quotes one.
func (p *cppTests) gtestMarked(o *cppOutput, n int, mark, rest string, start bool) bool {
	switch mark {
	case gtestRun:
		if !strings.Contains(rest, ".") || rest[0] == ' ' || (!start && !isGTestName(rest)) {
			return false
		}
		if o.over {
			o.nextProgram()
		}
		o.used, o.ended, o.listed, o.message = true, false, true, nil
		if i := o.find(rest); i >= 0 && o.running[i].length == len(rest) {
			p.crashed(o, i) // it runs again: that run told no result
		}
		if len(o.running) == cppMaxNames {
			p.crashed(o, 0)
		}
		o.running = append(o.running, newRunning(rest, n))
		return true
	case gtestOK:
		return p.gtestResult(o, n, Passed, rest, start)
	case gtestFailed:
		if suite, _, ok := strings.Cut(rest, ": SetUpTest"); ok && start && strings.Contains(rest, " or TearDownTest") {
			p.suiteFailed(o, n, suite)
			return true
		}
		return p.gtestResult(o, n, Failed, rest, start)
	case gtestSkipped:
		return p.gtestResult(o, n, Skipped, rest, start)
	}
	// a set up or tear down may have printed before it without an end
	if !start && !gtestFrame.MatchString(mark+rest) {
		return false
	}
	o.used, o.message = true, nil
	switch mark {
	case gtestDisabled:
		if isGTestName(rest) {
			p.keepGTest(o, &Result{Name: rest, Status: Disabled, Line: n})
		}
	case gtestPassed:
		p.keepHeld(o)
		// it follows the end of the tests, which a line may have lost
		count, _, _ := strings.Cut(rest, " ")
		passed := count64(count)
		if o.totalsDue > 1 || (o.totalsDue == 1 && o.failures > o.ran-passed) {
			p.writeAtOnce(o)
		}
		o.failures = 0
		if o.open == 0 && len(o.running) == 0 {
			told := len(o.told)
			o.told = slices.DeleteFunc(o.told, func(n *cppNote) bool { return n.line < o.ranAt })
			o.outside += told - len(o.told)
		}
		if o.totalsDue > 0 {
			o.totalsDue--
		} else {
			o.open = max(o.open-1, 0)
			o.over = o.open == 0
		}
		p.inner.claimed += passed
	case gtestSuite:
		_, suite, ok := strings.Cut(rest, " from ")
		switch {
		case ok && strings.HasSuffix(rest, " total)"):
			p.outsidePassed(o, n, SuiteName(o.suite), o.suite)
		case ok:
			suite, _, _ = strings.Cut(suite, ",")
			o.suite = goName(suite)
		case strings.HasPrefix(rest, gtestEnvironment):
			o.suite = strings.TrimSuffix(rest, ".")
		}
	case gtestAll:
		if strings.HasPrefix(rest, "Running ") {
			o.nextProgram()
			o.open++
			o.suite, o.openAt = "", n
			break
		}
		if o.over {
			o.nextProgram()
		}
		p.keepHeld(o)
		alone := o.open <= 1
		count, _, _ := strings.Cut(rest, " ")
		o.ran, o.ranAt = count64(count), n
		o.totalsDue++
		o.open = max(o.open-1, 0)
		o.over = o.open == 0
		p.outsideFailed(o)
		for _, part := range gtestEnvironments {
			p.outsidePassed(o, n, part, part)
		}
		if p.unclaimed(o, nil); alone && len(o.running) > 0 {
			o.outlived = o.running[len(o.running)-1]
		}
		p.outsidePassed(o, n, gtestOutside, "")
	}
	return true
}

// mixedPart ends the part of programs that write at once.
const mixedPart = "\tmixed"

// nextProgram begins the tests of a program of GoogleTest: of another than
// before, unless that one repeats its own. A shell does not tell whether it
// runs one again, and a test that failed is not to be made good by another of
// its name.
func (o *cppOutput) nextProgram() {
	if !o.repeats {
		o.index++
		o.part = o.program + o.stray + "\t" + strconv.Itoa(o.index)
		if o.open > 0 {
			o.part += mixedPart
		}
	}
	o.over, o.repeats = false, false
}

// hold holds the result, if there is room.
func (p *cppTests) hold(o *cppOutput, res *Result) {
	if p.held == cppMaxHeld || p.heldBytes+len(res.Name) > cppMaxHeldBytes {
		o.notHeld = true
		return
	}
	held := &o.held
	if len(o.running) > 0 {
		held = &o.running[len(o.running)-1].held
	}
	*held = append(*held, heldResult{Result: res, part: o.part})
	p.held++
	p.heldBytes += len(res.Name)
}

// keepHeld keeps the results held: they are GoogleTest's.
func (p *cppTests) keepHeld(o *cppOutput) {
	p.inner.truncated = p.inner.truncated || o.notHeld
	p.keepAll(o, p.dropHeld(o))
}

func (p *cppTests) keepAll(o *cppOutput, held []heldResult) {
	part := o.part
	for _, h := range held {
		o.part = h.part
		p.keepGTest(o, h.Result)
	}
	o.part = part
}

// dropHeld makes room of the results held of the output, and gives them.
func (p *cppTests) dropHeld(o *cppOutput) []heldResult {
	held := p.release(&o.held)
	for _, r := range o.running {
		held = append(held, p.release(&r.held)...)
	}
	o.notHeld = false
	return held
}

// release takes the results of held, and makes room of them.
func (p *cppTests) release(held *[]heldResult) []heldResult {
	was := *held
	for _, h := range was {
		p.held--
		p.heldBytes -= len(h.Name)
	}
	*held = nil
	return was
}

// isGTestName tells a name of a test as GoogleTest makes them, "Suite.Test",
// "Prefix/Suite.Test/0": of a type or a parameter named by the tests it may
// have other bytes.
func isGTestName(s string) bool {
	return strings.Contains(s, ".") && !strings.ContainsFunc(s, func(r rune) bool {
		return r != '_' && r != '/' && r != '.' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
	})
}

// find is the index of the test that runs the text starts with the name of,
// -1 if none does.
func (o *cppOutput) find(text string) int {
	for i, r := range slices.Backward(o.running) {
		if r.starts(text) {
			return i
		}
	}
	return -1
}

// gtestResult reads the result of a test: of one that runs, or, as
// --gtest_brief prints them, of one the log did not tell the start of. The
// tests that failed or were skipped are listed again at the end.
func (p *cppTests) gtestResult(o *cppOutput, n int, status Status, rest string, start bool) bool {
	res := &Result{Name: rest, Status: status, Runs: 1, Line: n}
	held := false
	name, ms, timed := cutDuration(rest)
	if timed {
		res.Name, res.DurationMS = name, count64(ms)
	}
	note := o.notes[o.suite]
	i := o.find(rest)
	switch {
	case i >= 0:
		r := o.running[i]
		res.Name = r.name
		o.overlap(r)
		o.running = slices.Delete(o.running, i, i+1)
		p.release(&r.held) // it printed them
		if note = r.skip; status == Failed {
			note, _ = o.claim(r, r.line, r.shared)
		}
	default:
		if !start {
			return false
		}
		res.Name = cutParam(res.Name)
		if !strings.Contains(res.Name, ".") || res.Name[0] == ' ' {
			return !timed && o.used // the head of a list
		}
		res.Name = goName(res.Name)
		if !timed && (!isGTestName(res.Name) || p.inner.runs[gtestCase{o.part, res.Name}] != nil) {
			return true // listed again
		}
		if len(o.running) > 0 && (!timed || status != Failed) {
			return true // a test that runs printed it
		}
		if timed && o.over {
			o.nextProgram()
		}
		if status == Failed {
			var told bool
			if note, told = o.claim(nil, o.leftAt(), o.mixed || (len(o.running) > 0 && o.leftAt() == 0)); !told && len(o.spent)+o.outside > 0 {
				told = true // another took its failure
				if len(o.spent) > 0 {
					o.spent = o.spent[1:]
				} else {
					o.outside--
				}
				p.writeAtOnce(o)
			}
			if o.overlap(nil); len(o.running) > 0 {
				held = !told
				break
			}
			held = !told && !o.over && !o.isGTest
			break
		}
		delete(o.notes, o.suite)
		held = !o.over && !o.isGTest && note == nil
	}
	o.message = nil
	if status != Passed {
		res.DurationMS = 0
		if note != nil && note.skip == (status == Skipped) {
			res.Message, res.MessageLine = note.message(), note.line
		}
	}
	if status == Skipped {
		res.Runs = 0
	}
	if held {
		p.hold(o, res)
		return true
	}
	o.used = true
	p.keepGTest(o, res)
	if status == Failed {
		o.failures++
		if res.MessageLine != 0 && res.MessageLine < o.markAt && len(o.spent) > 0 && len(o.doubted) < cppMaxNames {
			o.doubted = append(o.doubted, doubtedResult{gtestCase{o.part, res.Name}, res.MessageLine})
		}
	}
	return true
}

// writeAtOnce takes the messages back that may be of another test, as the log
// told that programs write at once.
func (p *cppTests) writeAtOnce(o *cppOutput) {
	o.mixed = true
	for _, d := range o.doubted {
		if t := p.inner.runs[d.gtestCase]; t != nil && t.MessageLine == d.line {
			t.Message, t.MessageLine = "", 0
		}
	}
	o.doubted = nil
}

// cutDuration cuts the time off a result: "A.One (12 ms)".
func cutDuration(rest string) (name, ms string, ok bool) {
	if name, took, ok := strings.CutLast(rest, " ("); ok {
		if ms, ok := strings.CutSuffix(took, " ms)"); ok && isShortNumber(ms) {
			return name, ms, true
		}
	}
	return rest, "", false
}

// cutParam cuts what a result tells of the parameter of the test.
func cutParam(name string) string {
	for _, param := range []string{", where TypeParam = ", ", where GetParam() = "} {
		name, _, _ = strings.Cut(name, param)
	}
	return name
}

// GTestName is the name a report has of the test of a line of GoogleTest,
// rest after its mark.
func GTestName(rest string) string {
	name, _, _ := cutDuration(rest)
	return goName(cutParam(name))
}

// SuiteName is the name a report has of a suite that failed out of its tests.
func SuiteName(suite string) string { return goName(goName(suite) + ".*") }

// maxDurationDigits are the most digits of a duration: of 31 years, in ms.
const maxDurationDigits = 12

func isShortNumber(s string) bool {
	return s != "" && len(s) <= maxDurationDigits && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

// gtestFrame is a line of GoogleTest between tests.
var gtestFrame = regexp.MustCompile(`^\[[-=]{10}\] (?:(?:Running )?\d+ tests? from |Global test environment )`)

// gtestOutside names what failed out of the tests when the log does not tell
// where, as with --gtest_brief.
const gtestOutside = "outside of tests"

// What GoogleTest calls the parts of a run before all suites and after them.
const gtestEnvironment = "Global test environment "

var gtestEnvironments = []string{gtestEnvironment + "set-up", gtestEnvironment + "tear-down"}

// outsideFailed keeps the global environments that failed: GoogleTest fails
// the run then, and lists no test for it.
func (p *cppTests) outsideFailed(o *cppOutput) {
	for _, part := range append([]string{""}, gtestEnvironments...) {
		note := o.notes[part]
		if note == nil || note.skip {
			continue
		}
		o.take([]*cppNote{note})
		o.outside++
		p.keepGTest(o, &Result{Name: cmp.Or(part, gtestOutside), Status: Failed, Runs: 1, Line: note.line, Message: note.message()})
	}
}

// unclaimed keeps the first failure no result took as one out of the tests,
// unless it may be of a test that runs: crashed is one that does not any more.
func (p *cppTests) unclaimed(o *cppOutput, crashed *testRunning) {
	from := o.leftAt()
	if from == 0 && crashed != nil {
		from = crashed.line
	}
	if from == 0 || len(o.running) == 0 {
		return
	}
	var of []*cppNote
	for _, n := range o.told {
		if n.line > from && o.notes[n.suite] != n {
			of = append(of, n)
		}
	}
	if len(of) == 0 {
		return
	}
	o.take(of)
	o.outside++
	for _, r := range o.running {
		r.shared = r.shared || r.left == 0
	}
	p.keepGTest(o, &Result{Name: gtestOutside, Status: Failed, Runs: 1, Line: of[0].line, Message: of[0].message()})
}

// outsidePassed keeps that what failed out of a test before, a suite or an
// environment, did not in the run of the line n.
func (p *cppTests) outsidePassed(o *cppOutput, n int, name, part string) {
	t := p.inner.runs[gtestCase{o.part, name}]
	if t != nil && t.failedAt < o.openAt && o.notes[part] == nil {
		t.add(&Result{Name: name, Status: Passed, Runs: 1, Line: n})
	}
}

// crashedOutside keeps where a program was when it ended out of its tests, as
// in the set up of a suite.
func (p *cppTests) crashedOutside(o *cppOutput) {
	name := o.suite
	switch {
	case name == "":
		return // before it said anything
	case !strings.HasPrefix(name, gtestEnvironment):
		name = SuiteName(name)
	}
	res := &Result{Name: name, Status: Failed, Runs: 1, Line: o.openAt, Message: cmp.Or(o.reason, "did not end")}
	if o.lastLine > o.openAt {
		res.Message, res.MessageLine = clip(res.Message+": "+string(o.last)), o.lastLine
	}
	p.keepGTest(o, res)
}

// suiteFailed keeps a suite that failed out of its tests, which may all have
// passed, as its filter: "Suite.*".
func (p *cppTests) suiteFailed(o *cppOutput, n int, suite string) {
	o.used, o.message = true, nil
	suite = goName(suite)
	res := &Result{Name: SuiteName(suite), Status: Failed, Runs: 1, Line: n, Message: "set up or tear down of the suite failed"}
	note := o.notes[suite]
	if note == nil {
		note = o.notes[""]
	}
	if note != nil && !note.skip {
		res.Message, res.MessageLine = note.message(), note.line
	}
	if note != nil {
		o.take([]*cppNote{note})
		o.outside++
	}
	delete(o.notes, suite)
	p.keepGTest(o, res)
}

// crashed keeps the test that runs, at i, as failed: its program ended, or
// ran it again, without its result.
func (p *cppTests) crashed(o *cppOutput, i int) {
	r := o.running[i]
	o.running = slices.Delete(o.running, i, i+1)
	res := &Result{Name: r.name, Status: Failed, Runs: 1, Line: r.line}
	o.overlap(r)
	note := r.crash
	if of := o.claimCrashed(r); of != nil {
		note = *of
	}
	if note.line == 0 && !r.shared && o.lastLine > r.line {
		note = cppNote{text: string(o.last), line: o.lastLine}
	}
	how := cmp.Or(o.reason, "did not end")
	res.Message, res.MessageLine = clip(how), note.line
	if note.line != 0 {
		res.Message = clip(how + ": " + note.message())
	}
	p.keepGTest(o, res)
	p.inner.truncated = p.inner.truncated || o.notHeld
	p.keepAll(o, p.release(&r.held))
}

func (p *cppTests) keepGTest(o *cppOutput, res *Result) {
	if res.Status == Failed {
		if o.failed++; o.failed == 1 {
			o.failing = cppNote{text: res.Name, line: res.Line}
		}
	}
	res.Name = goName(res.Name)
	o.listed = true
	if res.Status == Skipped && o.skipped.line == 0 && res.Message != "" {
		o.skipped = cppNote{text: res.Message, line: res.MessageLine}
	}
	if res.Status == Passed {
		p.inner.passed++
	}
	p.inner.add(gtestCase{o.part, res.Name}, res)
}

// gtestReport is the parser of GoogleTest: the lines are read by that of
// ctest, which runs its programs.
type gtestReport struct{ *cppTests }

func (gtestReport) Line(int, []byte) {}

func (r gtestReport) Report() *Report {
	r.end()
	p := &r.inner
	merged := p.merged()
	return merged.report(GTest, p.claimed > p.passed || (r.outputOfFailed && r.silent))
}
