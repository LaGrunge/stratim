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
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
)

// GoTest is the framework of the tests of go test.
const GoTest = "gotest"

const (
	// How many lines after a failure its message is looked for, and how many a message goes on for.
	goMessageWithin = 40
	// The most lines of the log a message is made of.
	goMessageLines = 4
	// The lines after a panic its trace is read in.
	goCrashLines = 2000
	// The most packages a report keeps the state of at once,
	// the most of them it keeps compiler errors of, and the most tests one
	// timeout names.
	goMaxNames = 1000
	// Of the MaxResults of a report, those only failed tests take: a failure is told after any number of tests that passed.
	goFailedKept = 1000
	// The most bytes read of a line for a message.
	goLineBytes = 1024
)

// gotest reads the output of go test, of its short form, of -v and of
// -json:
//
//	--- FAIL: TestStore (0.16s)
//	    --- FAIL: TestStore/empty (0.00s)
//	        store_test.go:43: want 1, got 2
//	FAIL
//	FAIL	example.com/ci/store	54.039s
//	ok  	example.com/ci/queue	(cached)
//	FAIL	example.com/ci/api [build failed]
//
// A test is named by its package, which the log tells after its tests: they
// are held until the line of their package. A test with subtests is their
// group: it is a result only if it failed, or was skipped, and none of them
// did. The short form lists only the tests that failed. A package that
// failed with no test failed, as one that did not build, is a result itself.
type gotest struct {
	results map[string]*Result
	order   []*Result
	// pending counts the tests held for their package's line
	pending int
	// truncated tells a test not kept, unlisted a package whose tests that
	// passed the log does not list
	truncated, unlisted bool
	// verbose tells that a run listed its tests, whole that a package
	// failed with none listed: without -v more may have run
	verbose, whole bool

	// text is the run of a package the plain lines tell of, events those
	// of -json, by package
	text   goRun
	events map[string]*goRun

	// builds are the first errors of the packages that did not build, told
	// the lines of those a package's line was told with; building are the
	// names of the one whose first error is next
	builds   map[string]goNote
	told     map[int]bool
	building []string
}

func newGoTest() *gotest {
	return &gotest{results: make(map[string]*Result), events: make(map[string]*goRun), builds: make(map[string]goNote), told: make(map[int]bool)}
}

// goNote is a text of a log and its line.
type goNote struct {
	line int
	text string
}

// How sure a line is of being why a test failed: t.Log and t.Error print
// the same, but -json tells them apart.
const (
	rankLogged = iota + 1
	rankLikely
	rankError
)

// goTest is a test of a package being run.
type goTest struct {
	name string
	// status is empty until the test ends
	status Status
	// running tells one started and not ended or paused, live one not ended
	running, live bool
	runs          int
	ms            int64
	line          int
	// message is the best line for why it failed, as rank tells, said the
	// last one: the reason of a skip
	message, said goNote
	rank          int
	// group tells one that has subtests, failedBelow and skippedBelow that
	// one of them ended so
	group, failedBelow, skippedBelow bool
	// ofRace tells that the message is of the data race it ran into
	ofRace bool
}

// goRun is what the log told of a run of a package, before its line.
type goRun struct {
	tests map[string]*goTest
	order []*goTest
	// listed tells that the log lists the tests that pass, setup that
	// -json told the package's setup failed, not its build
	listed, setup bool
	// open is the test the lines now are of, those of its messages
	// indented 4 more than indent; until the line until, if set
	open   *goTest
	indent int
	until  int
	// failed is the last test that failed, if none started since, failedAt
	// the line of the last one
	failed   *goTest
	failedAt int
	// live counts the tests, not subtests, that started and did not end
	live int
	// finished tells that the tests ran to their end: FAIL or PASS alone
	// on its line, and no test after it; unended is the line before that
	// ends so, a last output without its end before it
	finished bool
	unended  int
	block    goBlock
	crash    goCrash
	// race is the first data race not told by a test yet, raceFunc the
	// function it is in
	race     goNote
	raceFunc string
	raceTold bool
	// last is the last line that may tell why a package failed, lastOf the
	// test whose output it is
	last     []byte
	lastLine int
	lastOf   *goTest
	exit     goNote
}

// goBlock is a message of more than one line, as testify prints them.
type goBlock struct {
	test  *goTest
	line  int
	rank  int
	until int
	// example is the output of an example: not indented
	example bool
	// testify is a block of testify, of parts with a label
	testify bool
	// taking tells that the lines now are of the message
	taking bool
	lines  int
	text   []byte
}

// goCrash is a panic, or a fatal error of the runtime.
type goCrash struct {
	goNote
	// trace tells that the stack followed: it was not just printed
	trace bool
	// after is the test that failed last before it, in the test whose
	// output it is, stack the one its stack names
	after, in *goTest
	stack     string
	// timeout tells of go test's, which lists the tests it stopped
	timeout bool
	listing bool
	stopped []string
}

var (
	goDashes    = []byte("--- ")
	goAction    = []byte(`"Action":"`)
	goFile      = []byte(".go:")
	goGoroutine = []byte("goroutine ")
	goPanicked  = []byte("panic: ")
	goFatal     = []byte("fatal error: ")
	goRunning   = []byte("\trunning tests:")
	goDataRace  = []byte("WARNING: DATA RACE")
)

func (p *gotest) Line(n int, text []byte) {
	if len(text) == 0 {
		return
	}
	switch text[0] {
	case '{':
		if i := bytes.Index(text, goAction); i > 0 && p.event(n, text, text[i+len(goAction):]) {
			return
		}
	case '=':
		if p.frame(text) {
			return
		}
	case '#':
		p.building = buildNames(text)
		if p.building != nil {
			return
		}
	}
	if p.building != nil {
		p.buildError(p.building, n, text)
		p.building = nil
	}
	if text[len(text)-1] == ')' {
		// Index is many times faster than LastIndex, and most lines have none
		if bytes.Contains(text, goDashes) && p.result(n, text, bytes.LastIndex(text, goDashes)) {
			return
		}
	}
	if i := bytes.IndexByte(text, '\t'); i >= 4 && p.packageLine(n, text, i) {
		return
	}
	p.text.output(n, text, false)
}

// isGoTest tells the name of a test, as go test asks of them.
func isGoTest[T string | []byte](name T) bool {
	s := string(name[:min(len(name), len("Benchmark"))])
	return strings.HasPrefix(s, "Test") || strings.HasPrefix(s, "Example") || strings.HasPrefix(s, "Fuzz") || s == "Benchmark"
}

// frame reads a line of -v: "=== RUN   TestA", NAME, CONT and PAUSE.
func (p *gotest) frame(text []byte) bool {
	rest, ok := bytes.CutPrefix(text, []byte("=== "))
	if !ok {
		return false
	}
	word, name, _ := bytes.Cut(rest, []byte(" "))
	name = bytes.TrimSpace(name)
	switch string(word) {
	case "RUN", "NAME", "CONT", "PAUSE":
	default:
		return false
	}
	if !isGoTest(name) && len(name) > 0 {
		return false
	}
	r := &p.text
	r.next()
	r.open = nil
	if len(name) == 0 {
		return true
	}
	r.listed = true
	if t := p.test(r, string(name), false); t != nil {
		r.started(t, string(word) != "PAUSE")
		if t.running {
			r.open, r.indent, r.until = t, 0, math.MaxInt
		}
	}
	return true
}

// test is the test of the name in the run, held until its package's line;
// nil if too many are: one that failed is held after more than another.
func (p *gotest) test(r *goRun, name string, failed bool) *goTest {
	name = goName(name)
	if t := r.tests[name]; t != nil {
		return t
	}
	if p.pending >= room(failed) {
		p.truncated = true
		return nil
	}
	if r.tests == nil {
		r.tests = make(map[string]*goTest)
	}
	t := &goTest{name: name}
	r.tests[name] = t
	r.order = append(r.order, t)
	p.pending++
	return t
}

// room is how many tests are kept, or held, until one of the kind is not.
func room(failed bool) int {
	if failed {
		return MaxResults
	}
	return MaxResults - goFailedKept
}

// goName is a name as a report keeps it, one too long cut with a hash of
// the whole after it: the subtests of a long name stay different.
func goName(s string) string {
	if len(s) <= MaxName {
		return clip(s)
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	sum := fmt.Sprintf("~%08x", h.Sum32())
	cut := clip(s)
	return strings.ToValidUTF8(cut[:min(len(cut), MaxName-len(sum))], "") + sum
}

// result reads the line of a test that ended, "--- " at i of it. A line the
// test printed without its end is before it, the output of the short form
// or of -v; the lines of subtests are only indented.
func (p *gotest) result(n int, text []byte, i int) bool {
	rest := text[i+len(goDashes):]
	var status Status
	switch {
	case bytes.HasPrefix(rest, []byte("FAIL: ")):
		status = Failed
	case bytes.HasPrefix(rest, []byte("PASS: ")):
		status = Passed
	case bytes.HasPrefix(rest, []byte("SKIP: ")):
		status = Skipped
	default:
		return false
	}
	rest = rest[len("FAIL: "):]
	name, took, ok := bytes.Cut(rest, []byte(" ("))
	if !ok || !isGoTest(name) || bytes.IndexByte(name, ' ') >= 0 {
		return false
	}
	took, ok = bytes.CutSuffix(took, []byte("s)"))
	secs, err := strconv.ParseFloat(string(took), 64)
	if !ok || err != nil {
		return false
	}
	indent := 0
	if spaces(text[:i]) == i {
		indent = i
		if indent%4 != 0 || (indent > 0 && bytes.IndexByte(name, '/') < 0) {
			return false
		}
	} else if text[0] == ' ' || text[0] == '\t' || bytes.IndexByte(name, '/') >= 0 {
		// quoted by the message of a test
		return false
	}
	r := &p.text
	r.next()
	r.open = nil
	if status != Failed {
		r.listed = true
	}
	if t := p.test(r, string(name), status == Failed); t != nil {
		r.end(t, status, secs, n)
		if status == Failed {
			r.open, r.indent, r.until = t, indent, n+goMessageWithin
		}
	}
	return true
}

// spaces are the spaces s starts with.
func spaces(s []byte) int {
	i := 0
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i
}

// next is told of a line about another test: what was read of the one
// before ends, and a panic, or FAIL alone, before it did not end the tests.
func (r *goRun) next() {
	r.endBlock()
	r.finished, r.unended = false, 0
	if r.crash.line > 0 {
		r.crash = goCrash{}
	}
}

// started is told of a test that runs, or ran on, or paused: a panic after it
// is not of the one that failed before.
func (r *goRun) started(t *goTest, running bool) {
	if r.failed != t {
		r.failed = nil
	}
	t.running = running
	if !t.live && strings.IndexByte(t.name, '/') < 0 {
		t.live = true
		r.live++
	}
}

// end is the end of a run of a test, the line n told it.
func (r *goRun) end(t *goTest, status Status, secs float64, n int) {
	t.running = false
	if t.live {
		t.live = false
		r.live--
	}
	if status != Skipped {
		t.runs++
	}
	if status == Failed {
		r.failed, r.failedAt = t, n
	}
	if t.status == Failed {
		return // run again, -count, in a package that failed for it
	}
	if t.status == "" || status != Skipped {
		t.status = status
		t.line = n
	}
	if status == Passed && secs >= 0 && secs < math.MaxInt32 {
		t.ms = int64(math.Round(secs * 1000)) //nolint:mnd
	}
}

// packageLine reads the line of a package, its first tab at i.
func (p *gotest) packageLine(n int, text []byte, i int) bool {
	word := string(text[i-4 : i])
	if word != "ok  " && word != "FAIL" && word != "?   " {
		return false
	}
	rest := text[i+1:]
	end := bytes.IndexAny(rest, " \t")
	if end <= 0 || bytes.IndexByte(rest[:end], '"') >= 0 {
		return false
	}
	name, rest := string(rest[:end]), rest[end:]
	if word == "?   " {
		return true
	}
	if word == "FAIL" && (bytes.HasPrefix(rest, []byte(" [build failed]")) || bytes.HasPrefix(rest, []byte(" [setup failed]"))) {
		p.notBuilt(name, name, string(bytes.Trim(rest, " []")), n)
		return true
	}
	took, _, _ := bytes.Cut(rest[1:], []byte("\t"))
	took, _, _ = bytes.Cut(took, []byte(" "))
	if string(took) != "(cached)" {
		secs, ok := bytes.CutSuffix(took, []byte("s"))
		if _, err := strconv.ParseFloat(string(secs), 64); !ok || err != nil {
			return false
		}
	}
	p.endRun(&p.text, name, word == "FAIL", n)
	if word == "ok  " && !p.text.listed && !bytes.Contains(rest, []byte("[no tests to run]")) {
		p.unlisted = true
	}
	p.text = goRun{last: p.text.last[:0]}
	return true
}

// buildNames are the names of the package a header of the go command tells
// the errors of, nil if the line is none: "# pkg", "# pkg [pkg.test]" and
// "# [pkg]".
func buildNames(text []byte) []string {
	fields := strings.Fields(string(text[:min(len(text), goLineBytes)]))
	if len(fields) < 2 || len(fields) > 3 || fields[0] != "#" {
		return nil
	}
	var names []string
	for i, f := range fields[1:] {
		in, bracketed := strings.CutPrefix(f, "[")
		if bracketed != strings.HasSuffix(f, "]") || (i == 1 && !bracketed) {
			return nil
		}
		names = append(names, strings.TrimSuffix(strings.TrimSuffix(in, "]"), ".test"))
	}
	return names
}

// buildError keeps the first error of a package that did not build.
func (p *gotest) buildError(names []string, n int, text []byte) {
	note := goNote{line: n, text: message(bytes.TrimPrefix(text, []byte("vet: ")))}
	if note.text == "" {
		return
	}
	for _, name := range names {
		if len(p.builds) < goMaxNames {
			p.builds[strings.Clone(name)] = note
		}
	}
}

// notBuilt is the result of a package whose tests were not built; build
// names what failed to: the package, or one it needs. The line of a package
// does not name the one it needs: its error is told if it can be no other,
// the only one of a package without a line of its own.
func (p *gotest) notBuilt(name, build, what string, n int) {
	note, ok := p.builds[build]
	if ok {
		p.told[note.line] = true
	} else {
		note = p.onlyError()
	}
	text := what
	if note.line == 0 {
		note.line = n
	} else {
		text += ": " + note.text
	}
	p.keep(Result{Name: goName(name), Status: Failed, Runs: 1, Line: note.line, Message: clip(text)}, false)
}

// onlyError is the error of the only package that did not build and has no
// line of its own, none if there are more.
func (p *gotest) onlyError() goNote {
	var only goNote
	for _, note := range p.builds {
		switch {
		case p.told[note.line] || note.line == only.line:
		case only.line > 0:
			return goNote{}
		default:
			only = note
		}
	}
	return only
}

// message is a line as a message keeps it.
func message(text []byte) string {
	return strings.Clone(clip(string(text[:min(len(text), goLineBytes)])))
}

// output reads a line the tests of the package printed; isError tells one
// known to be of t.Error or t.Fatal.
func (r *goRun) output(n int, text []byte, isError bool) {
	if c := text[len(text)-1]; (c == 'L' || c == 'S' || r.unended > 0) && r.ending(n, text) {
		return
	}
	if r.crash.line > 0 {
		if n <= r.crash.line+goCrashLines {
			r.crash.read(text)
		}
		return
	}
	switch text[0] {
	case 'p', 'f':
		if bytes.HasPrefix(text, goPanicked) || bytes.HasPrefix(text, goFatal) {
			r.crashes(n, text)
			return
		}
	case 'g', '\t':
		// a panic after output without its end: "working...panic: boom"
		if r.lastLine > 0 && n <= r.lastLine+2 && (bytes.HasPrefix(text, goGoroutine) || bytes.Equal(text, goRunning)) {
			i := max(bytes.Index(r.last, goPanicked), bytes.Index(r.last, goFatal))
			if i > 0 {
				r.crashes(r.lastLine, r.last[i:])
				r.crash.read(text)
				return
			}
		}
	case 'W':
		if bytes.Equal(text, goDataRace) && (r.race.line == 0 || r.raceTold) {
			r.race, r.raceFunc, r.raceTold = goNote{n, "DATA RACE"}, "", false
			return
		}
	case ' ':
		if r.race.line > 0 && n <= r.race.line+goMessageWithin && r.race.text == "DATA RACE" {
			r.raceFrame(text)
		}
	}
	if r.open != nil && n <= r.until && r.testLine(n, text, isError) {
		return
	}
	r.lastText(n, text)
}

// crashes keeps the first line of a panic, or of a fatal error.
func (r *goRun) crashes(n int, text []byte) {
	r.endBlock()
	r.crash = goCrash{goNote: goNote{n, message(text)}, in: r.open}
	if r.failed != nil && r.failed.message.line == 0 {
		r.crash.after = r.failed
	}
	r.crash.timeout = strings.HasPrefix(r.crash.text, "panic: test timed out")
}

// ending reads a line that may be the end of the tests: true if it is PASS or
// FAIL alone.
func (r *goRun) ending(n int, text []byte) bool {
	switch word := lastWord(text); {
	case word == "":
		if !ofGoTest(text) {
			r.unended = 0
		}
	case endsTests(text):
		// a panic before it was printed, not one that ended the tests
		r.endBlock()
		r.crash, r.unended = goCrash{}, 0
		r.finished = r.mayFinish(word)
		return true
	case r.mayFinish(word):
		r.unended = n
	}
	return false
}

// lastWord is PASS or FAIL if the line ends on it.
func lastWord(text []byte) string {
	for _, word := range []string{"FAIL", "PASS"} {
		if bytes.HasSuffix(text, []byte(word)) {
			return word
		}
	}
	return ""
}

// mayFinish tells whether PASS or FAIL can be the end of the tests of the
// run: not while one of them runs, and not PASS once one failed. A process a
// test started, as the test binary again, prints them too.
func (r *goRun) mayFinish(word string) bool {
	return r.live == 0 && (word == "FAIL" || r.failedAt == 0)
}

// ofGoTest tells a line go test prints between the end of the tests and the
// line of the package.
func ofGoTest(text []byte) bool {
	return bytes.HasPrefix(text, []byte("exit status ")) || bytes.HasPrefix(text, []byte("coverage: "))
}

// endsTests tells the line the tests of a package end on, PASS or FAIL
// alone, after the log of a server without its end too.
func endsTests(text []byte) bool {
	if text[0] == '{' {
		text = text[bytes.LastIndexByte(text, '}')+1:]
	}
	return string(text) == "FAIL" || string(text) == "PASS"
}

// lastText keeps the line if it may tell why the package failed: not one of
// the log of a server the tests run, nor one of go test itself.
func (r *goRun) lastText(n int, text []byte) {
	switch text[0] {
	case '{', '=', '+', ' ', '\t':
		return
	case 'c', 'g', 'e':
		s := string(text[:min(len(text), len("exit status 255"))])
		switch {
		case strings.HasPrefix(s, "coverage: ") || strings.HasPrefix(s, "go: "):
			return
		case strings.HasPrefix(s, "exit status "):
			r.exit = goNote{n, s}
			return
		}
	}
	r.last = append(r.last[:0], text[:min(len(text), MaxMessage)]...)
	r.lastLine, r.lastOf = n, r.open
}

// raceFrame reads the first frame of the report of a data race: the
// function, then its place.
func (r *goRun) raceFrame(text []byte) {
	s := strings.TrimSpace(string(text[:min(len(text), goLineBytes)]))
	if r.raceFunc == "" {
		if f, ok := strings.CutSuffix(s, "()"); ok {
			r.raceFunc = f
		}
		return
	}
	place, _, _ := strings.Cut(s, " +0x")
	r.race.text = clip("DATA RACE: " + r.raceFunc + " (" + path.Base(place) + ")")
}

// testLine reads a line of the output of the test open: false if it tells
// nothing of it.
func (r *goRun) testLine(n int, text []byte, isError bool) bool {
	t := r.open
	if at, ok := place(text, r.indent); ok {
		r.endBlock()
		r.until = max(r.until, n+goMessageWithin) // its output goes on
		rest := bytes.TrimSpace(text[at:])
		_, said, _ := bytes.Cut(rest, goFile)
		_, said, _ = bytes.Cut(said, []byte(":"))
		said = bytes.TrimSpace(said)
		rank := rankLogged
		switch {
		case bytes.Equal(said, []byte("race detected during execution of test")):
			if r.race.line > 0 && !r.raceTold {
				r.raceTold = true
				t.ofRace = true
				t.take(r.race, rankError)
				return true
			}
			rank = rankError
		case isError:
			rank = rankError
		case len(said) > 0 && looksLikeAssertion(said):
			rank = rankLikely
		}
		if len(said) == 0 {
			r.block = goBlock{test: t, line: n, rank: rank, until: n + goMessageWithin, text: append([]byte(nil), rest[:min(len(rest), MaxMessage)]...)}
			return true
		}
		t.take(goNote{n, message(rest)}, rank)
		return true
	}
	if r.block.test != nil {
		if n > r.block.until {
			r.endBlock()
			return false
		}
		return r.blockLine(text)
	}
	if t.line > 0 && r.indent == 0 && string(text) == "got:" && strings.HasPrefix(t.name, "Example") {
		r.block = goBlock{test: t, line: n, rank: rankError, until: n + goMessageWithin, example: true, taking: true, lines: 1, text: []byte("got:")}
		return true
	}
	return false
}

// take takes a line as why the test failed if it is surer than the one
// before.
func (t *goTest) take(note goNote, rank int) {
	if rank > t.rank {
		t.message, t.rank = note, rank
	}
	t.said = note
}

// place finds where the place a line of a test tells starts, "a_test.go:12:"
// after the indent of the test and 4 spaces; after a line the test printed
// without its end too.
func place(text []byte, indent int) (int, bool) {
	i := bytes.Index(text, goFile)
	if i <= 0 {
		return 0, false
	}
	start := i
	for start > 0 && isFileByte(text[start-1]) {
		start--
	}
	lead := start
	for lead > 0 && text[lead-1] == ' ' {
		lead--
	}
	if start == i || start-lead < 4 || (lead == 0 && start != indent+4) || (lead > 0 && (indent > 0 || text[0] == ' ' || text[0] == '\t')) {
		return 0, false
	}
	end := i + len(goFile)
	digits := end
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	return start, end > digits && end < len(text) && text[end] == ':'
}

func isFileByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.'
}

// goAssertions are words of the messages of assertions, not of the lines a
// test logs before it fails.
var goAssertions = [][]byte{
	[]byte("want"), []byte("got"), []byte("expect"), []byte("error"), []byte("fail"), []byte("mismatch"),
	[]byte("not equal"), []byte("should"), []byte("must"), []byte("cannot"), []byte("panic"), []byte("timed out"),
}

func looksLikeAssertion(s []byte) bool {
	lower := bytes.ToLower(s[:min(len(s), MaxMessage)])
	for _, w := range goAssertions {
		if bytes.Contains(lower, w) {
			return true
		}
	}
	return false
}

// blockLine reads a line of a message of more than one: of testify, the
// parts Error and Messages; else the first lines.
func (r *goRun) blockLine(text []byte) bool {
	b := &r.block
	if !b.example && text[0] != ' ' && text[0] != '\t' {
		return false // of the log of a server the test runs, in between
	}
	s := bytes.TrimSpace(text)
	label, rest, labeled := bytes.Cut(s, []byte(":"))
	if labeled && !b.example {
		switch string(label) {
		case "Error Trace":
			b.testify, b.taking, b.lines = true, false, 1
			return true
		case "Error":
			b.taking, b.lines = true, 1
			b.rank = rankError // surer than a line logged that has a word of an assertion
			b.add(bytes.TrimSpace(rest))
			return true
		case "Messages":
			b.taking, b.lines = true, 1
			b.text = append(b.text, ':')
			b.add(bytes.TrimSpace(rest))
			return true
		case "Test", "Diff":
			b.taking, b.lines = false, 1
			return true
		}
	}
	if b.lines > 0 && !b.taking {
		return true // the rest of the trace
	}
	b.taking = true
	b.lines++
	b.add(s)
	switch {
	case b.lines < goMessageLines:
	case b.testify:
		b.taking = false // the part Messages may follow
	default:
		r.endBlock()
	}
	return true
}

func (b *goBlock) add(s []byte) {
	if len(s) > 0 && len(b.text) < MaxMessage {
		b.text = append(append(b.text, ' '), s[:min(len(s), goLineBytes)]...)
	}
}

func (r *goRun) endBlock() {
	if b := &r.block; b.test != nil {
		b.test.take(goNote{b.line, message(b.text)}, b.rank)
		r.block = goBlock{}
	}
}

// read reads a line after a panic.
func (c *goCrash) read(text []byte) {
	switch {
	case bytes.HasPrefix(text, goGoroutine):
		c.trace, c.listing = true, false
	case c.timeout && bytes.Equal(text, goRunning):
		c.listing = true
	case c.listing && bytes.HasPrefix(text, []byte("\t\t")):
		if name, _, ok := bytes.Cut(text[2:], []byte(" (")); ok && isGoTest(name) && len(c.stopped) < goMaxNames {
			c.stopped = append(c.stopped, goName(string(name)))
		}
	case c.trace && c.stack == "" && text[0] != '\t':
		// "example.com/ci/store.TestA.func1(0x1)", "created by example.com/ci/store.TestA in goroutine 7"
		from := bytes.LastIndexByte(text[:cmp.Or(max(bytes.IndexByte(text, '('), 0), len(text))], '/') + 1
		_, name, ok := bytes.Cut(text[from:], []byte("."))
		if !ok || !isGoTest(name) {
			return
		}
		end := 0
		for end < len(name) && name[end] != '.' && name[end] != '(' && name[end] != ' ' {
			end++
		}
		if string(name[:end]) != "TestMain" { // it runs the tests
			c.stack = goName(string(name[:end]))
		}
	}
}

// crashed marks the tests a crash ended as failed: those a timeout stopped,
// the one that failed as it came, the one its stack names, or the one that
// ran.
func (p *gotest) crashed(r *goRun) {
	c := &r.crash
	if c.line == 0 || !c.trace {
		return
	}
	mark := func(t *goTest) {
		if t == nil {
			return
		}
		t.running = false
		if t.status != Failed {
			t.status, t.line = Failed, c.line
			t.runs++
		}
		if t.rank < rankLikely {
			t.message, t.rank = c.goNote, rankError
		}
	}
	switch {
	case c.timeout && len(c.stopped) > 0:
		c.text = strings.TrimPrefix(c.text, "panic: ")
		for _, name := range c.stopped {
			mark(p.test(r, name, true))
		}
	case c.after != nil:
		mark(c.after)
	case c.stack != "":
		mark(p.test(r, c.stack, true))
	default:
		mark(c.in)
	}
}

// group tells of each test of the run that has subtests how those ended.
func (r *goRun) group() {
	for _, t := range r.order {
		for i := range len(t.name) {
			if t.name[i] != '/' {
				continue
			}
			if up := r.tests[t.name[:i]]; up != nil {
				up.group = true
				up.failedBelow = up.failedBelow || t.status == Failed
				up.skippedBelow = up.skippedBelow || t.status == Skipped
			}
		}
	}
}

// exited marks the tests that ran as the process ended, by os.Exit or
// log.Fatal, as failed: the last line printed tells why, of the test that
// printed it. It is false if the log names none.
func (r *goRun) exited(n int) bool {
	found := false
	for _, t := range r.order {
		if !t.running {
			continue
		}
		if top := r.tests[t.name[:max(strings.IndexByte(t.name, '/'), 0)]]; top != nil && !top.live {
			continue // it ended with the test it is a subtest of
		}
		found = true
		note := goNote{n, "the tests ended before it did"}
		switch {
		case r.lastOf == t:
			note = goNote{r.lastLine, clip(note.text + ": " + message(r.last))}
		case r.exit.line > 0:
			note.text += ": " + r.exit.text
		}
		t.running = false
		t.status, t.line = Failed, note.line
		t.runs++
		if t.rank < rankLikely {
			t.message, t.rank = note, rankError
		}
	}
	return found
}

// endRun keeps the tests of a run of the package that ended at the line n.
func (p *gotest) endRun(r *goRun, pkg string, failed bool, n int) {
	r.endBlock()
	if r.unended > 0 {
		// "output without its end" + "FAIL": the end of the tests, no reason
		r.finished, r.crash = true, goCrash{}
		if r.lastLine == r.unended {
			r.last, r.lastLine = r.last[:0], 0
		}
	}
	// unnamed tells that a test the log does not name ended the process
	// after another failed
	unnamed := false
	if failed {
		p.crashed(r)
		if !r.finished && !r.crash.trace {
			unnamed = !r.exited(n) && !r.listed && r.lastLine > r.failedAt
		}
	}
	anyFailed := p.keepRun(r, pkg, failed)
	p.verbose = p.verbose || r.listed
	if !failed {
		// built now, and its TestMain ran
		if old := p.results[goName(pkg)]; old != nil && old.Status == Failed {
			old.Status = Flaky
			old.Runs++
		}
		return
	}
	if !r.listed {
		p.unlisted = p.unlisted || anyFailed
		p.whole = true
	}
	res := Result{Name: goName(pkg), Status: Failed, Runs: 1, Line: n}
	switch {
	case anyFailed && !unnamed:
		return
	case anyFailed:
		res.Line, res.Message = r.lastLine, clip("the tests ended early: "+message(r.last))
	default:
		for _, note := range []goNote{{r.crash.line, r.crash.text}, r.race, {r.lastLine, message(r.last)}, r.exit} {
			if note.line > 0 && note.text != "" {
				res.Line, res.Message = note.line, note.text
				break
			}
		}
	}
	p.keep(res, false)
}

// keepRun keeps the tests of a run, and tells whether one failed. Of a
// package that did not fail none did: a line that tells it is quoted.
func (p *gotest) keepRun(r *goRun, pkg string, failed bool) bool {
	r.group()
	prefix := ""
	if pkg != "" {
		prefix = pkg + "."
	}
	anyFailed := false
	for _, t := range r.order {
		if t.status == "" || (t.status == Failed && !failed) {
			continue
		}
		anyFailed = anyFailed || t.status == Failed
		res := Result{Name: goName(prefix + t.name), Status: t.status, Runs: t.runs, DurationMS: t.ms, Line: t.line}
		group := t.group
		switch t.status {
		case Failed:
			group = t.failedBelow
			if t.message.line > 0 {
				res.Message = t.message.text
				switch {
				case t.message.line < t.line || t.ofRace:
					res.Line = t.message.line // -v tells it before the result
				case t.message.line > t.line:
					res.MessageLine = t.message.line
				}
			}
		case Skipped:
			group = t.skippedBelow
			res.Message = t.said.text
		}
		p.keep(res, group)
	}
	p.pending -= len(r.order)
	return anyFailed
}

// keep adds a result to the report, to that of the same test in a run
// before if there is one; that of a group of subtests only then.
func (p *gotest) keep(res Result, group bool) {
	if res.Name == "" {
		return // of bytes no name is kept with
	}
	old := p.results[res.Name]
	if old == nil {
		if group {
			return
		}
		if len(p.order) >= room(res.Status == Failed) {
			p.truncated = true
			return
		}
		p.results[res.Name] = &res
		p.order = append(p.order, &res)
		return
	}
	old.Runs += res.Runs
	switch res.Status {
	case Failed:
		if old.Status != Failed && old.Status != Flaky {
			old.Line, old.Message, old.MessageLine = res.Line, res.Message, res.MessageLine
		}
		old.Status = Failed
	case Passed:
		old.DurationMS = res.DurationMS
		switch old.Status {
		case Failed:
			old.Status = Flaky
		case Skipped:
			old.Status, old.Line, old.Message = Passed, res.Line, ""
		}
	}
}

// NewGoTest is a parser of the output of go test alone.
func NewGoTest() Parser {
	return newGoTest()
}

// CutGoTest cuts the name of a result of go test into its package and its
// test, none of a package that failed itself.
func CutGoTest(name string) (pkg, test string, found bool) {
	if isGoTest(name) && !strings.Contains(name, ".") {
		return "", name, true // of a test binary run by itself
	}
	for i := range len(name) {
		if name[i] == '.' && isGoTest(name[i+1:]) {
			return name[:i], name[i+1:], true
		}
	}
	return name, "", false
}

// goEvent is a line of go test -json.
type goEvent struct {
	Action, Package, Test, Output, OutputType string
	ImportPath, FailedBuild                   string
	Elapsed                                   float64
}

// event reads a line of -json, its action from action on; false if it is
// another line of JSON.
func (p *gotest) event(n int, text, action []byte) bool {
	if bytes.HasPrefix(action, []byte(`start"`)) {
		return true
	}
	var e goEvent
	if json.Unmarshal(text, &e) != nil || (e.Package == "" && e.ImportPath == "") {
		return false
	}
	switch e.Action {
	case "build-output":
		out := strings.TrimSpace(e.Output)
		if _, ok := p.builds[e.ImportPath]; !ok && out != "" && !strings.HasPrefix(out, "# ") {
			p.buildError([]string{e.ImportPath}, n, []byte(out))
		}
		return true
	case "build-fail":
		return true
	}
	if e.Package == "" {
		return false
	}
	r := p.events[e.Package]
	if r == nil {
		if len(p.events) >= goMaxNames {
			p.truncated = true
			return true
		}
		r = &goRun{listed: true}
		p.events[e.Package] = r
	}
	if e.Test == "" {
		p.packageEvent(r, &e, n)
		return true
	}
	t := p.test(r, e.Test, e.Action == "fail")
	if t == nil {
		return true
	}
	switch e.Action {
	case "run", "cont", "pause":
		r.next()
		r.started(t, e.Action != "pause")
	case "output":
		p.testOutput(r, t, &e, n)
	case "pass":
		r.end(t, Passed, e.Elapsed, n)
	case "skip":
		r.end(t, Skipped, e.Elapsed, n)
	case "fail":
		line := cmp.Or(t.line, n)
		r.end(t, Failed, e.Elapsed, line)
	}
	return true
}

func (p *gotest) testOutput(r *goRun, t *goTest, e *goEvent, n int) {
	if strings.HasPrefix(e.Output, "=== ") || strings.HasPrefix(e.Output, "--- ") {
		r.next()
		if t.line == 0 && strings.HasPrefix(e.Output, "--- FAIL") {
			t.line = n
		}
		return
	}
	if r.block.test != nil && r.block.test != t {
		r.endBlock()
	}
	r.open, r.indent, r.until = t, 0, math.MaxInt
	if out := strings.TrimRight(e.Output, "\r\n"); out != "" {
		r.output(n, []byte(out), e.OutputType == "error")
	}
}

// packageEvent reads an event of the package itself.
func (p *gotest) packageEvent(r *goRun, e *goEvent, n int) {
	switch e.Action {
	case "output":
		r.open = nil
		r.setup = r.setup || strings.HasSuffix(e.Output, "[setup failed]\n")
		for _, own := range []string{"FAIL\t", "ok  \t", "?   \t", "testing: warning: "} {
			if strings.HasPrefix(e.Output, own) {
				return
			}
		}
		if out := strings.TrimRight(e.Output, "\r\n"); out != "" {
			r.output(n, []byte(out), false)
		}
		return
	case "pass":
		p.endRun(r, e.Package, false, n)
	case "fail":
		if e.FailedBuild != "" {
			what := "build failed"
			if r.setup {
				what = "setup failed"
			}
			p.notBuilt(e.Package, e.FailedBuild, what, n)
			break
		}
		p.endRun(r, e.Package, true, n)
	case "skip":
		p.pending -= len(r.order)
	default:
		return
	}
	delete(p.events, e.Package)
}

// Report is what the log told; the tests of a package it ends before the
// line of too, those of a test binary run by itself without its name.
func (p *gotest) Report() *Report {
	rest := []string{""}
	for pkg := range p.events {
		rest = append(rest, pkg)
	}
	slices.Sort(rest)
	for _, pkg := range rest {
		r := p.events[pkg]
		if pkg == "" {
			r = &p.text
		}
		r.endBlock()
		if len(r.order) > 0 || len(r.crash.stopped) > 0 {
			p.crashed(r)
		}
		if p.keepRun(r, pkg, true) {
			p.unlisted = p.unlisted || !r.listed
		}
		*r = goRun{}
	}
	p.unlisted = p.unlisted || (p.whole && !p.verbose)
	if len(p.order) == 0 && !p.unlisted {
		return nil
	}
	rep := &Report{Framework: GoTest, Results: make([]Result, len(p.order)), Truncated: p.truncated, PassedUnlisted: p.unlisted}
	for i, res := range p.order {
		rep.Results[i] = *res
	}
	slices.SortStableFunc(rep.Results, func(a, b Result) int { return cmp.Compare(a.Line, b.Line) })
	return rep
}
