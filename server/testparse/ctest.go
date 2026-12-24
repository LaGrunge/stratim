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
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CTest is the framework of ctest.
const CTest = "ctest"

// ctestResult is a line of a test that ended:
// " 3/12 Test  #3: name ........***Failed    0.05 sec"; one of a test run
// again has no count.
var ctestResult = regexp.MustCompile(`^\s*(?:\d+/\d+\s+)?(?:Test|MemCheck)\s+#(\d+): (.+)$`)

// ctestTime ends the line, but after a regular expression that has a line
// break.
var ctestTime = regexp.MustCompile(`\s+(\d{1,12}\.\d{1,12}) sec.*$`)

// ctestDots ends a name the log did not tell before.
var ctestDots = regexp.MustCompile(` \.{3,}`)

// ctestListed is a line of the list of the tests that failed:
// "	  3 - unit_foo (SEGFAULT)", then its labels.
var ctestListed = regexp.MustCompile(`^\s*(\d+) - (.+) \(([\w /-]+)\)(?:\s{2,}.*)?$`)

// ctestTotals is the line a run of ctest ends with.
var ctestTotals = regexp.MustCompile(`^\s*\d+% tests passed, (\d+) tests? failed out of (\d+)`)

// ctestNext is what -V prints before a test starts.
var ctestNext = regexp.MustCompile(`^test \d+$`)

const (
	// The most digits of the number of a test.
	maxCTestDigits = 6
	decimal        = 10
)

// ctestStarted is a test of ctest that started.
type ctestStarted struct {
	// text is what its lines start with, at most cppLineBytes of the name
	text, name, program string
	line                int
}

// passedByCTest starts the message of a test that failed in a program that
// ctest passed.
const passedByCTest = "ctest passed its program all the same"

// PassedByCTest tells whether the result is of a program that ctest passed
// though the test failed.
func (res *Result) PassedByCTest() bool {
	return res.Status == Failed && strings.HasPrefix(res.Message, passedByCTest)
}

// crowded tells that more programs run at once than are read.
func (p *cppTests) crowded() { p.inner.truncated, p.outer.truncated = true, true }

// ctestPassed are the lines a run that passed started and ended at.
type ctestPassed struct{ from, to int }

// programOf names the program of a test of ctest: of its build directory.
func (p *cppTests) programOf(name string) string { return p.dir + "\n" + name }

// testSet are tests and their runs, by key.
type testSet struct {
	runs      map[gtestCase]*testRuns
	order     []*testRuns
	truncated bool
	// passed are the runs that passed, claimed those the totals tell
	passed, claimed int64
}

func (s *testSet) add(key gtestCase, res *Result) {
	t := s.runs[key]
	if t == nil {
		kept := *res
		kept.Name = goName(res.Name)
		if t = (&testRuns{Result: kept, program: key.program}); res.Status == Failed {
			t.failedAt = res.Line
		}
		s.put(key, t)
		return
	}
	t.add(res)
}

func (s *testSet) put(key gtestCase, t *testRuns) {
	if t.Name == "" {
		return // of bytes no name is kept with
	}
	if len(s.order) >= room(t.Status == Failed) {
		s.truncated = true
		return
	}
	if s.runs == nil {
		s.runs = make(map[gtestCase]*testRuns)
	}
	s.runs[key] = t
	s.order = append(s.order, t)
}

// merged has each test once: of one that several programs have, one that
// failed is not made good by another.
func (s *testSet) merged() testSet {
	rank := []Status{Disabled, Skipped, Passed, Flaky, Failed}
	all := testSet{truncated: s.truncated}
	for _, t := range s.order {
		old := all.runs[gtestCase{name: t.Name}]
		if old == nil {
			first := *t
			all.put(gtestCase{name: t.Name}, &first)
			continue
		}
		runs, repeats := old.Runs+t.Runs, old.Repeats && t.Repeats
		if slices.Index(rank, t.Status) > slices.Index(rank, old.Status) || (t.Status == Failed && old.PassedByCTest()) {
			*old = *t
		}
		old.Runs, old.Repeats = runs, repeats
	}
	return all
}

func (s *testSet) report(framework string, unlisted bool) *Report {
	if len(s.order) == 0 && !unlisted {
		return nil
	}
	rep := &Report{Framework: framework, Results: make([]Result, len(s.order)), Truncated: s.truncated, PassedUnlisted: unlisted}
	for i, t := range s.order {
		rep.Results[i] = t.Result
	}
	slices.SortStableFunc(rep.Results, func(a, b Result) int { return cmp.Compare(a.Line, b.Line) })
	return rep
}

// cppTests reads the output of ctest and of programs of GoogleTest, those
// ctest runs and others: with -V ctest puts the number of a test before each
// line of its output, else it prints the output of one, if at all, after its
// result. The programs of a log without numbers may write at once.
type cppTests struct {
	// inner are the tests of GoogleTest, outer those of ctest
	inner, outer testSet
	// output is that of no number, numbered by the number of the test
	output   *cppOutput
	numbered map[int]*cppOutput
	// held and heldBytes are the results the outputs hold
	held, heldBytes int
	// strays are the outputs whose start the log did not tell, counted
	strays int
	// ctest tells a run of ctest goes on, started its tests not ended, by
	// number
	ctest   bool
	started map[int]*ctestStarted
	// dir is the build directory of the run: another may have tests of the
	// same names
	dir string
	// ended is the result of ctest whose output may follow, endedListed tells
	// GoogleTest's came before it
	ended       *Result
	endedListed bool
	// passedAt is, by test of ctest, the line its last run that passed
	// started at and that of its result
	passedAt map[string]ctestPassed
	// failedList tells the lines are of the list of tests that failed,
	// listed that one of it had no result
	failedList, listed bool
	// silent tells a test of ctest passed without output, outputOfFailed that
	// GoogleTest's of one that failed came after its result
	silent, outputOfFailed bool
}

func newCppTests() *cppTests {
	return &cppTests{
		output: &cppOutput{}, numbered: make(map[int]*cppOutput), started: make(map[int]*ctestStarted),
		passedAt: make(map[string]ctestPassed),
	}
}

func (p *cppTests) Line(n int, text []byte) {
	text = text[stampLen(text):]
	if len(text) == 0 {
		p.output.message = nil
		return
	}
	if number, rest, ok := ctestNumber(text); ok {
		o := p.numbered[number]
		if o == nil && len(p.numbered) >= cppMaxNames {
			if gtestMark(rest) >= 0 {
				p.crowded()
			}
			return // of a program there was no room for, not of the shared output
		}
		if o == nil && gtestMark(rest) >= 0 {
			p.strays++
			stray := "\t#" + strconv.Itoa(p.strays)
			o = &cppOutput{stray: stray, part: stray, isGTest: p.outer.truncated}
			p.numbered[number] = o
		}
		if o != nil {
			p.gtestLine(o, n, rest)
			if bytes.HasPrefix(rest, []byte("Test timeout computed to be: ")) {
				o.last, o.lastLine = nil, 0 // what ctest tells before the output
			}
			return
		}
	}
	if !p.ctestLine(n, text) {
		p.gtestLine(p.output, n, text)
	}
}

// ctestNumber cuts the number -V puts before the output of a test: "3: ".
func ctestNumber(text []byte) (number int, rest []byte, ok bool) {
	i := 0
	for i < len(text) && i <= maxCTestDigits && text[i] >= '0' && text[i] <= '9' {
		number = number*decimal + int(text[i]-'0')
		i++
	}
	if i == 0 || i > maxCTestDigits || i == len(text) || text[i] != ':' {
		return 0, nil, false
	}
	if i++; i == len(text) {
		return number, nil, true
	}
	if text[i] != ' ' {
		return 0, nil, false
	}
	return number, text[i+1:], true
}

// ctestLine reads a line of ctest itself, false if it is none.
func (p *cppTests) ctestLine(n int, text []byte) bool {
	line := bytes.TrimLeft(text, " \t")
	if len(line) == 0 {
		return false
	}
	switch c := line[0]; {
	case c == 'S':
		rest, ok := bytes.CutPrefix(line, []byte("Start "))
		if !ok || !p.ctest {
			return false
		}
		number, name, ok := bytes.Cut(bytes.TrimLeft(rest, " "), []byte(": "))
		k, err := strconv.Atoi(string(number))
		if !ok || err != nil || len(name) == 0 {
			return false
		}
		p.endOutput()
		p.unended(k)
		if len(p.started) == cppMaxNames {
			p.crowded()
			return true
		}
		start := &ctestStarted{
			text: string(name[:min(len(name), cppLineBytes)]), name: goName(string(name)), line: n,
		}
		start.program = p.programOf(start.name)
		p.started[k] = start
		if o := p.numbered[k]; o != nil {
			p.crashedAll(o)
		}
		p.numbered[k] = &cppOutput{program: start.program, part: start.program, used: true}
		return true
	case c == 't' && p.ctest && ctestNext.Match(text):
		p.endOutput() // -V tells the test it starts next
		return true
	case c == 'T' && bytes.HasPrefix(line, []byte("Test project ")):
		p.endOutput()
		p.ctest, p.dir = true, goName(string(line[len("Test project "):]))
		return true
	case c == 'T' && bytes.HasPrefix(line, []byte("The following tests ")):
		p.endOutput()
		p.failedList = bytes.HasSuffix(line, []byte(" FAILED:"))
		return true
	case (c == 'T' || c == 'M' || isDigit(c)) && bytes.Contains(line, []byte(" #")):
		if m := ctestResult.FindSubmatch(text); m != nil {
			return p.ctestEnded(n, string(m[1]), string(m[2]))
		}
	}
	if !isDigit(line[0]) {
		return false
	}
	if p.failedList {
		if m := ctestListed.FindSubmatch(text); m != nil {
			name := goName(string(m[2]))
			if key := (gtestCase{p.programOf(name), name}); p.outer.runs[key] == nil {
				p.listed = true
				p.outer.add(key, &Result{Name: name, Status: Failed, Runs: 1, Line: n, Message: clip(string(m[3]))})
			}
			return true
		}
		p.failedList = false
	}
	if bytes.Contains(line, []byte("% tests passed, ")) {
		if m := ctestTotals.FindSubmatch(text); m != nil {
			p.endOutput()
			p.ctest = false
			p.outer.claimed += count64(string(m[2])) - count64(string(m[1]))
			return true
		}
	}
	return false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// ctestEnded reads the result of the test of the number, rest from its name
// on.
func (p *cppTests) ctestEnded(n int, number, rest string) bool {
	k, err := strconv.Atoi(number)
	if err != nil {
		return false
	}
	var name string
	start := p.started[k]
	if start != nil && strings.HasPrefix(rest, start.text+" ..") {
		name = start.text
	} else if at := ctestDots.FindStringIndex(rest); at != nil && at[0] > 0 {
		name, start = rest[:at[0]], nil
	} else {
		return false
	}
	end := strings.TrimLeft(rest[len(name)+1:], ".")
	var took string
	if m := ctestTime.FindStringSubmatchIndex(end); m != nil {
		end, took = end[:m[0]], end[m[2]:m[3]]
	}
	// "   Passed", "***Failed", "***Exception: SegFault", or
	// "Subprocess aborted***Exception:"
	what, how, failed := strings.Cut(end, "***")
	how = strings.Join(strings.Fields(how+" "+what), " ")
	name = goName(name)
	res := &Result{Name: name, Runs: 1, Line: n}
	switch {
	case !failed && how == "Passed":
		res.Status, res.DurationMS = Passed, seconds(took)
	case how == "Skipped":
		res.Status, res.Runs = Skipped, 0
		p.outer.passed++ // as the totals count it
	case how == "Not Run (Disabled)":
		res.Status, res.Runs = Disabled, 0
	case failed:
		res.Status, res.Message = Failed, clip(how)
	default:
		return false
	}

	program := p.programOf(name)
	if start != nil {
		program = start.program
	}
	from := n // with no start told, what its output told before is of a run before
	if s := p.started[k]; s != nil {
		from = s.line
	}
	before := p.output
	p.endOutput()
	p.ctest = true
	delete(p.started, k)
	o := p.numbered[k]
	delete(p.numbered, k)
	if o == nil {
		o = &cppOutput{program: program, part: program, used: true}
	}
	o.program = program
	o.reason = clip(how)
	if res.Status == Passed {
		o.reason = ""
		p.outer.passed++
		if len(p.passedAt) < MaxResults {
			p.passedAt[program] = ctestPassed{from: from, to: n}
		}
		p.silent = p.silent || !o.listed
	} else if how == "Not Run" && before.lastLine > o.lastLine && before.program == "" {
		// why is told before the result
		o.last, o.lastLine = before.last, before.lastLine
	}
	p.crashedAll(o)
	p.output, p.ended, p.endedListed = o, res, o.listed
	return true
}

// crashedAll keeps the tests of the output that run as failed.
func (p *cppTests) crashedAll(o *cppOutput) {
	between := o.open > 0 && len(o.running) == 0
	if !slices.Contains(o.running, o.outlived) {
		o.outlived = nil
	}
	p.unclaimed(o, o.outlived)
	for len(o.running) > 0 {
		p.crashed(o, 0)
	}
	p.outsideFailed(o)
	if between && o.failed == 0 {
		p.crashedOutside(o)
	}
	p.dropHeld(o)
	o.open = 0
}

// endOutput ends the output of no number: the result of ctest before it has
// all of its.
func (p *cppTests) endOutput() {
	o, res := p.output, p.ended
	p.outputOfFailed = p.outputOfFailed || (res != nil && o.listed && !p.endedListed)
	p.crashedAll(o)
	p.output, p.ended = &cppOutput{used: p.ctest}, nil
	if res == nil {
		return
	}
	p.keepCTest(o, res)
}

// keepCTest keeps a result of ctest, with what its output tells of it.
func (p *cppTests) keepCTest(o *cppOutput, res *Result) {
	note := cppNote{text: string(o.last), line: o.lastLine}
	what, why, _ := strings.Cut(res.Message, " ")
	switch {
	case res.Status == Passed || res.Status == Disabled:
		note.line = 0
	case res.Status == Skipped && o.listed:
		note = o.skipped
	case res.Status == Failed && o.failed > 0:
		note = o.failing
		note.text += more(o.failed - 1)
	case what == "Failed" && why != "":
		// of a regular expression of the output
		res.Message, note.line = "Failed: "+why, 0
	}
	if note.line > 0 {
		res.MessageLine = note.line
		if res.Message != "" {
			note.text = res.Message + ": " + note.text
		}
		res.Message = note.text
	}
	res.Message = clip(res.Message)
	p.outer.add(gtestCase{o.program, res.Name}, res)
}

func more(n int) string {
	if n == 0 {
		return ""
	}
	return " and " + strconv.Itoa(n) + " more"
}

// unended keeps the test of the number as failed if it started and did not
// end.
func (p *cppTests) unended(k int) {
	start := p.started[k]
	if start == nil {
		return
	}
	o := p.numbered[k]
	delete(p.started, k)
	delete(p.numbered, k)
	if o == nil {
		o = &cppOutput{program: start.program, part: start.program}
	}
	p.crashedAll(o)
	p.keepCTest(o, &Result{Name: start.name, Status: Failed, Runs: 1, Line: start.line, Message: "did not end"})
}

// end ends what goes on as the log ends.
func (p *cppTests) end() {
	p.endOutput()
	for _, k := range sortedKeys(p.started) {
		p.unended(k)
	}
	for _, k := range sortedKeys(p.numbered) {
		p.crashedAll(p.numbered[k])
	}
	for _, t := range p.inner.order {
		passed, ok := p.passedAt[t.ofCTest()]
		switch {
		case t.Status != Failed || !ok || t.failedAt > passed.to || t.PassedByCTest():
		case t.failedAt < passed.from:
			// ctest ran the program again, and prints no output of one that passed
			t.Status = Flaky
			t.Runs++
		default:
			// why the program passed is not known: WILL_FAIL, or a script lost
			// its exit code
			why := passedByCTest
			if t.Message != "" {
				why += ": " + t.Message
			}
			t.Message = clip(why)
		}
	}
}

// ofCTest is the test of ctest whose program the test is of, "" if none.
func (t *testRuns) ofCTest() string {
	program, _, _ := strings.Cut(t.program, "\t")
	return program
}

// repeated marks the tests of ctest that only tell again what the tests of
// GoogleTest of their programs do.
func (p *cppTests) repeated() {
	type told struct {
		program string
		status  Status
	}
	inner := make(map[told]bool)
	for _, t := range p.inner.order {
		if program := t.ofCTest(); program != "" {
			inner[told{program, t.Status}] = true
		}
	}
	for _, t := range p.outer.order {
		t.Repeats = inner[told{t.program, t.Status}]
	}
}

func (p *cppTests) Report() *Report {
	p.end()
	p.repeated()
	merged := p.outer.merged()
	return merged.report(CTest, p.listed || p.outer.claimed > p.outer.passed)
}

func sortedKeys[V any](m map[int]V) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// count64 is the number s tells, 0 if none.
func count64(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// seconds are the milliseconds of "0.05".
func seconds(s string) int64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return time.Duration(math.Round(f * float64(time.Second))).Milliseconds()
}

// stampLen is the length of the time a line starts with, 0 if it starts with
// none: "2026-12-24T10:00:00.123Z ", "[10:00:00] ", "Dec 24 10:00:00 ".
func stampLen(text []byte) int {
	if len(text) < len("10:00:00 ") || (text[0] != '[' && !isDigit(text[0]) && (text[0] < 'A' || text[0] > 'S')) {
		return 0
	}
	i := bytes.IndexByte(text[:min(len(text), len("[2026-12-24T10:0"))], ':') - len("10")
	if i < 0 || len(text) < i+len("10:00:00 ") {
		return 0
	}
	for j, c := range []byte("00:00:00") {
		if got := text[i+j]; (c == ':') != (got == ':') || (c == '0' && !isDigit(got)) {
			return 0
		}
	}
	date := text[:i]
	if len(date) > 0 && date[0] == '[' {
		date = date[1:]
	}
	if len(date) > 0 && !isDate(string(date[:len(date)-1])) {
		return 0
	}
	i += len("00:00:00")
	if text[i] == '.' || text[i] == ',' {
		for i++; i < len(text) && isDigit(text[i]); i++ {
		}
	}
	for i < len(text) && (text[i] == 'Z' || text[i] == '+' || text[i] == '-' || text[i] == ':' || isDigit(text[i])) {
		i++
	}
	if i < len(text) && text[i] == ']' {
		i++
	}
	if i == len(text) || text[i] != ' ' {
		return 0
	}
	return i + 1
}

// isDate tells "2026-12-24", "2026/12/24" and "Dec 24".
func isDate(s string) bool {
	digits, letters := 0, 0
	for i := range len(s) {
		switch c := s[i]; {
		case isDigit(c):
			digits++
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			letters++
		case c != '-' && c != '/' && c != ' ':
			return false
		}
	}
	return (len(s) == len("2026-12-24") && digits == 8) || (len(s) == len("Dec 24") && letters == 3 && digits > 0)
}
