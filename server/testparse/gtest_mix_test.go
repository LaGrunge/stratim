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
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// mixMode is how programs of a mix behave: crashes has the last one crash,
// together has a test that fails write that and its result at once, as most do,
// green has no test fail, only print what one that failed would.
type mixMode struct{ crashes, together, green bool }

// mixedProgram are the writes of a program of GoogleTest, of some lines each
// that no other program breaks, and the tests that failed in it. Each message
// names its test.
func mixedProgram(r *rand.Rand, name string, brief bool, mode mixMode) (writes [][]string, failed []string) {
	const tests = 6
	write := func(lines ...string) {
		if len(lines) > 0 {
			writes = append(writes, lines)
		}
	}
	full := func(lines ...string) {
		if !brief {
			write(lines...)
		}
	}
	full(fmt.Sprintf("[==========] Running %d tests from 1 test suite.", tests))
	full("[----------] Global test environment set-up.")
	full(fmt.Sprintf("[----------] %d tests from %s", tests, name))
	for i := range tests {
		test := fmt.Sprintf("%s.T%d", name, i)
		full(gtestRun + test)
		var end []string
		failures := max(r.IntN(5)-2, 0) // two of five fail, one of them twice
		if mode.green && brief {
			failures = 0
		}
		for f := range failures {
			end = append(end, fmt.Sprintf("/src/%s.cpp:%d: Failure", name, i*10+f+1), "in "+test)
			if !mode.together {
				write(end...)
				end = nil
			}
		}
		if mode.crashes && i == tests-2 {
			if !brief {
				failed = append(failed, test)
			}
			write(end...)
			return writes, failed
		}
		switch {
		case failures > 0 && !mode.green:
			failed = append(failed, test)
			write(append(end, gtestFailed+test+" (1 ms)")...)
		default:
			write(end...)
			full(gtestOK + test + " (1 ms)")
		}
	}
	full(fmt.Sprintf("[----------] %d tests from %s (6 ms total)", tests, name))
	full("[----------] Global test environment tear-down")
	write(fmt.Sprintf("[==========] %d tests from 1 test suite ran. (6 ms total)", tests))
	write(fmt.Sprintf("[  PASSED  ] %d tests.", tests-len(failed)))
	return writes, failed
}

// mixed has the programs write at once.
func mixed(r *rand.Rand, programs [][][]string) []string {
	var log []string
	for len(programs) > 0 {
		i := r.IntN(len(programs))
		log = append(log, programs[i][0]...)
		if programs[i] = programs[i][1:]; len(programs[i]) == 0 {
			programs = append(programs[:i], programs[i+1:]...)
		}
	}
	return log
}

// mixCount is what became of the tests that failed: lost, told with the
// message of another, with none, and how many there were; more are the
// results that failed of no such test.
type mixCount struct{ lost, wrong, silent, failed, more int }

func readMix(brief, full int, mode mixMode, seed uint64) (c mixCount) {
	const logs = 240
	r := rand.New(rand.NewPCG(seed, 2)) //nolint:gosec // a fixed seed
	for range logs {
		var programs [][][]string
		var failed []string
		for i := range brief + full {
			own := mode
			own.crashes = mode.crashes && i == brief+full-1
			writes, of := mixedProgram(r, fmt.Sprintf("P%d", i), i < brief, own)
			if len(writes) > 0 {
				programs = append(programs, writes)
			}
			failed = append(failed, of...)
		}
		results := make(map[string]Result)
		if rep := cppReports(mixed(r, programs)...)[GTest]; rep != nil {
			results = byName(rep)
		}
		for _, name := range failed {
			c.failed++
			res := results[name]
			delete(results, name)
			switch {
			case res.Status != Failed:
				c.lost++
			case !strings.Contains(res.Message, "in "):
				c.silent++
			case !strings.Contains(res.Message, "in "+name):
				c.wrong++
			}
		}
		for _, res := range results {
			if res.Status == Failed {
				c.more++
			}
		}
	}
	return c
}

// Of programs that write at once no failed test is lost. A test that writes its
// failure and its result together has its message; of the others some have that
// of another, wrong percent of them at most, or none.
func TestGTestMessagesOfMixed(t *testing.T) {
	const seeds, percent = 4, 100
	for _, mode := range []mixMode{{together: true}, {together: true, crashes: true}, {}, {crashes: true}} {
		for _, m := range []struct{ brief, full, wrong int }{
			{0, 1, 0}, {1, 0, 0}, {0, 2, 5}, {2, 0, 20}, {1, 1, 4}, {2, 2, 6}, {0, 4, 4}, {4, 0, 30},
		} {
			t.Run(fmt.Sprintf("brief %d full %d %+v", m.brief, m.full, mode), func(t *testing.T) {
				var all mixCount
				for seed := range uint64(seeds) {
					c := readMix(m.brief, m.full, mode, seed)
					all.lost += c.lost
					all.wrong += c.wrong
					all.silent += c.silent
					all.failed += c.failed
					all.more += c.more
				}
				t.Logf("%+v", all)
				assert.Positive(t, all.failed)
				assert.Zero(t, all.lost)
				if !mode.crashes && (mode.together || m.brief+m.full == 1) {
					assert.Equal(t, mixCount{failed: all.failed}, all)
				}
				assert.LessOrEqual(t, all.wrong*percent, all.failed*m.wrong)
				switch {
				case m.brief == 0:
					assert.Zero(t, all.more)
				case !mode.crashes:
					assert.LessOrEqual(t, all.more, all.failed/10)
				}
			})
		}
	}
}

// A test that passed is not failed by what it printed, whatever else runs.
func TestGTestPrintedAtOnce(t *testing.T) {
	const running, ran, passed = "[==========] Running 1 test from 1 test suite.",
		"[==========] 1 test from 1 test suite ran. (3 ms total)", "[  PASSED  ] 1 test."
	for name, log := range map[string][]string{
		"another starts": {
			running, gtestRun + "A.One", running, "/x/q.cpp:1: Failure", "printed", gtestOK + "A.One (1 ms)",
			gtestRun + "B.One", gtestOK + "B.One (1 ms)", ran, passed, ran, passed,
		},
		"another ends": {
			running, gtestRun + "A.One", "/x/q.cpp:1: Failure", "printed", ran, passed, gtestOK + "A.One (1 ms)", ran, passed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Zero(t, cppReports(log...)[GTest].Count().Failed)
		})
	}
	for _, m := range [][2]int{{0, 1}, {0, 2}, {1, 1}, {2, 2}, {0, 4}} {
		for _, together := range []bool{false, true} {
			assert.Equal(t, mixCount{}, readMix(m[0], m[1], mixMode{green: true, together: together}, 1), "%v %v", m, together)
		}
	}
}

// However often a test fails, it is told by its first failure.
func TestGTestFirstOfMany(t *testing.T) {
	log := []string{"[==========] Running 1 test from 1 test suite.", gtestRun + "A.One"}
	for i := range 5 * cppMaxTold {
		log = append(log, fmt.Sprintf("/src/a.cpp:%d: Failure", i+1), "bad")
	}
	for _, tt := range []struct {
		log  []string
		want string
	}{
		{append(slices.Clone(log), gtestFailed+"A.One (1 ms)"), "a.cpp:1: bad"},
		{append(slices.Clone(log[2:]), gtestFailed+"A.One (1 ms)"), "a.cpp:1: bad"},
		{log, "did not end: a.cpp:1: bad"},
	} {
		assert.Equal(t, tt.want, byName(cppReports(tt.log...)[GTest])["A.One"].Message)
	}
}

// Programs one after another are not of those that write at once.
func TestGTestOneByOne(t *testing.T) {
	bad := func(what string) []string { return []string{"/src/a.cpp:1: Failure", what} }
	failed := func(name string) []string {
		return slices.Concat(bad("in "+name), bad("more of "+name), []string{gtestFailed + name + " (1 ms)"})
	}
	totals := func(ran, passed int) []string {
		return []string{
			fmt.Sprintf("[==========] %d tests from 1 test suite ran. (3 ms total)", ran),
			fmt.Sprintf("[  PASSED  ] %d tests.", passed),
		}
	}
	const running, crash = "[==========] Running 2 tests from 1 test suite.", "Segmentation fault"
	for name, tt := range map[string]struct {
		log  [][]string
		want map[string]string
	}{
		"both failed": {
			[][]string{failed("A.One"), totals(2, 1), failed("B.One"), totals(2, 1)},
			map[string]string{"A.One": "a.cpp:1: in A.One", "B.One": "a.cpp:1: in B.One"},
		},
		"the first one left": {
			[][]string{failed("A.One"), {"+ ./b --gtest_brief=1"}, failed("B.One"), totals(2, 1)},
			map[string]string{"A.One": "a.cpp:1: in A.One", "B.One": "a.cpp:1: in B.One"},
		},
		"out of the tests": {
			[][]string{bad("set up"), bad("tear down"), totals(1, 1), failed("B.One"), totals(1, 0)},
			map[string]string{gtestOutside: "a.cpp:1: set up", "B.One": "a.cpp:1: in B.One"},
		},
		"runs again": {
			[][]string{{running, gtestRun + "A.One", crash}, bad("set up"), {gtestRun + "A.One", gtestOK + "A.One (1 ms)"}},
			map[string]string{"A.One": "did not end: " + crash},
		},
		"after a crash": {
			[][]string{
				{running, gtestRun + "A.One", crash, running, gtestRun + "B.One", running, gtestRun + "C.One", gtestOK + "C.One (1 ms)"},
				failed("B.One"),
			},
			map[string]string{"A.One": "did not end: " + crash, "B.One": "a.cpp:1: in B.One"},
		},
		"after one that prints": {
			[][]string{
				{running, gtestRun + "A.One"},
				bad("printed"),
				{gtestOK + "A.One (1 ms)", gtestRun + "B.One"},
				bad("set up"), totals(1, 1),
			},
			map[string]string{"B.One": "did not end", gtestOutside: "a.cpp:1: set up"},
		},
		"cut after another ended": {
			[][]string{{running, gtestRun + "A.One"}, totals(1, 1), {gtestOK + "A.One (1 ms)", gtestRun + "B.One"}, bad("in B.One")},
			map[string]string{"B.One": "did not end: a.cpp:1: in B.One"},
		},
		"after programs at once": {
			[][]string{
				{running, running, gtestRun + "A.One", gtestRun + "B.One"},
				failed("A.One"),
				{gtestOK + "B.One (1 ms)"},
				totals(1, 0), totals(1, 1),
				{running, gtestRun + "C.One", crash},
				bad("set up"), totals(1, 1),
			},
			map[string]string{"A.One": "a.cpp:1: in A.One", "C.One": "did not end: " + crash, gtestOutside: "a.cpp:1: set up"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := make(map[string]string)
			for name, res := range byName(cppReports(slices.Concat(tt.log...)...)[GTest]) {
				if res.Status == Failed || res.Status == Flaky {
					got[name] = res.Message
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// Two failures before two results: the result right after them has the
// first one. With a mark between them the log does not tell whose they are, nor
// do totals if it is cut before them.
func TestGTestMixedCut(t *testing.T) {
	log := []string{
		"[==========] Running 2 tests from 1 test suite.", gtestRun + "A.One",
		"/src/b.cpp:1: Failure", "in B.One", "/src/a.cpp:1: Failure", "in A.One",
		gtestFailed + "B.One (1 ms)", gtestFailed + "A.One (1 ms)",
	}
	for between, want := range map[string]map[string]string{
		"":                              {"A.One": "", "B.One": "b.cpp:1: in B.One"},
		"[----------] 2 tests from Two": {"A.One": "", "B.One": ""},
	} {
		results := byName(cppReports(slices.Insert(slices.Clone(log), 6, between)...)[GTest])
		for name, message := range want {
			assert.Equal(t, Failed, results[name].Status)
			assert.Equal(t, message, results[name].Message)
		}
	}
}
