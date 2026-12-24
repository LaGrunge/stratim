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

// mixedProgram are the writes of a program of GoogleTest, of some lines each
// that no other program breaks, and the tests that failed in it. Each message
// names its test.
func mixedProgram(r *rand.Rand, name string, brief, crashes bool) (writes [][]string, failed []string) {
	const tests = 6
	write := func(lines ...string) { writes = append(writes, lines) }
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
		failures := max(r.IntN(5)-2, 0) // two of five fail, one of them twice
		for f := range failures {
			write(fmt.Sprintf("/src/%s.cpp:%d: Failure", name, i*10+f+1), "in "+test)
		}
		if crashes && i == tests-2 {
			if !brief {
				failed = append(failed, test)
			}
			return writes, failed
		}
		switch {
		case failures > 0:
			failed = append(failed, test)
			write(gtestFailed + test + " (1 ms)")
		default:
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

func readMix(brief, full int, crashes bool, seed uint64) (c mixCount) {
	const logs = 240
	r := rand.New(rand.NewPCG(seed, 2)) //nolint:gosec // a fixed seed
	for range logs {
		var programs [][][]string
		var failed []string
		for i := range brief + full {
			writes, of := mixedProgram(r, fmt.Sprintf("P%d", i), i < brief, crashes && i == brief+full-1)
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

// Of programs that write at once no failed test is lost, and a message whose
// test the log does not tell is of none. Only two programs that print no start
// of their tests can hide that they are two.
func TestGTestMessagesOfMixed(t *testing.T) {
	const seeds, hidden = 4, 100
	for _, crashes := range []bool{false, true} {
		for _, m := range []struct{ brief, full int }{{0, 1}, {1, 0}, {0, 2}, {2, 0}, {1, 1}, {2, 2}, {0, 4}} {
			t.Run(fmt.Sprintf("brief %d full %d crashes %v", m.brief, m.full, crashes), func(t *testing.T) {
				var all mixCount
				for seed := range uint64(seeds) {
					c := readMix(m.brief, m.full, crashes, seed)
					all.lost += c.lost
					all.wrong += c.wrong
					all.silent += c.silent
					all.failed += c.failed
					all.more += c.more
				}
				t.Logf("%+v", all)
				assert.Positive(t, all.failed)
				assert.Zero(t, all.lost)
				if m.brief < 2 {
					assert.Zero(t, all.wrong)
				}
				assert.LessOrEqual(t, all.wrong, all.failed/hidden)
				if m.brief+m.full == 1 && !crashes {
					assert.Zero(t, all.silent)
				}
				if m.brief == 0 {
					assert.LessOrEqual(t, all.more, all.failed/500)
				} else if !crashes {
					assert.LessOrEqual(t, all.more, all.failed/10)
				}
			})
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
		"after programs at once": {
			[][]string{
				{running, running, gtestRun + "A.One", gtestRun + "B.One"},
				failed("A.One"),
				{gtestOK + "B.One (1 ms)"},
				totals(1, 0), totals(1, 1),
				{running, gtestRun + "C.One", crash},
				bad("set up"), totals(1, 1),
			},
			map[string]string{"A.One": "", "C.One": "did not end: " + crash, gtestOutside: "a.cpp:1: set up"},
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

// A log that is cut before the totals does not tell whose a message is either.
func TestGTestMixedCut(t *testing.T) {
	results := byName(cppReports(
		"[==========] Running 2 tests from 1 test suite.", gtestRun+"A.One",
		"/src/b.cpp:1: Failure", "in B.One", "/src/a.cpp:1: Failure", "in A.One",
		gtestFailed+"B.One (1 ms)", gtestFailed+"A.One (1 ms)",
	)[GTest])
	for _, name := range []string{"A.One", "B.One"} {
		assert.Equal(t, Failed, results[name].Status)
		assert.Empty(t, results[name].Message)
	}
}
