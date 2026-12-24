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
// message of another, with none, and how many there were.
type mixCount struct{ lost, wrong, silent, failed int }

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
			switch {
			case res.Status != Failed:
				c.lost++
			case !strings.Contains(res.Message, "in "):
				c.silent++
			case !strings.Contains(res.Message, "in "+name):
				c.wrong++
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
