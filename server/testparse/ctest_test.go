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
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

// readLog reads a log as the server does: without its colors.
func readLog(log string) []*Report {
	r := NewReader()
	for i, line := range strings.Split(strings.TrimSuffix(log, "\n"), "\n") {
		r.Line(i+1, ansi.StripLine(nil, []byte(line)))
	}
	return r.Reports()
}

// The logs of testdata/cpp are of real runs of ctest and of a program of
// GoogleTest; the reports of each are in the file of its name that ends on
// .want.
func TestCppLogs(t *testing.T) {
	logs, err := filepath.Glob(filepath.Join("testdata", "cpp", "*.log"))
	require.NoError(t, err)
	require.NotEmpty(t, logs)
	for _, log := range logs {
		t.Run(filepath.Base(log), func(t *testing.T) {
			data, err := os.ReadFile(log)
			require.NoError(t, err)
			var got strings.Builder
			for _, rep := range readLog(string(data)) {
				got.WriteString("== " + rep.Framework + ", " + told(rep))
			}
			want := strings.TrimSuffix(log, ".log") + ".want"
			if *update {
				require.NoError(t, os.WriteFile(want, []byte(got.String()), 0o600))
			}
			expected, err := os.ReadFile(want)
			require.NoError(t, err)
			assert.Equal(t, string(expected), got.String())
		})
	}
}

// cppReports are the reports of ctest and GoogleTest of the lines.
func cppReports(lines ...string) map[string]*Report {
	reports := make(map[string]*Report)
	for _, rep := range readLog(strings.Join(lines, "\n")) {
		reports[rep.Framework] = rep
	}
	return reports
}

// onlyResult is the only result of the report.
func onlyResult(t *testing.T, rep *Report) Result {
	t.Helper()
	require.NotNil(t, rep)
	require.Len(t, rep.Results, 1)
	return rep.Results[0]
}

// Two programs write at once: a result is of the test it names, and the
// failure before it is its.
func TestGTestMixed(t *testing.T) {
	rep := cppReports(
		"[ RUN      ] A.One",
		"[ RUN      ] B.One",
		"/src/a.cpp:3: Failure",
		"why a",
		"",
		"[  FAILED  ] A.One (2 ms)",
		"[ RUN      ] A.Two",
		"[       OK ] B.One (5 ms)",
		"[       OK ] A.Two (1 ms)",
		"[  FAILED  ] 1 test, listed below:",
		"[  FAILED  ] A.One",
	)[GTest]
	require.NotNil(t, rep)
	assert.Equal(t, []Result{
		{Name: "A.One", Status: Failed, Runs: 1, Line: 6, Message: "a.cpp:3: why a", MessageLine: 3},
		{Name: "B.One", Status: Passed, Runs: 1, Line: 8, DurationMS: 5},
		{Name: "A.Two", Status: Passed, Runs: 1, Line: 9, DurationMS: 1},
	}, rep.Results)
}

// Colors, the times a tool puts before the lines, and the name of a service.
func TestCppPrefixes(t *testing.T) {
	for name, prefix := range map[string]string{
		"ts -Iseconds": "2026-12-24T10:00:00+00:00 ",
		"docker logs":  "2026-12-24T10:00:00.123456789Z ",
		"date":         "2026-12-24 10:00:00,123 ",
		"brackets":     "[10:00:00] ",
		"ts":           "Dec 24 10:00:00 ",
		"color":        "\x1b[90m10:00:00\x1b[0m ",
	} {
		t.Run(name, func(t *testing.T) {
			reports := cppReports(
				prefix+"Test project /build",
				prefix+"    Start 12: all",
				prefix+"12: \x1b[0;32m[ RUN      ] \x1b[mA.One",
				prefix+"12: /src/a.cpp:3: Failure",
				prefix+"12: why",
				prefix+"12: \x1b[0;31m[  FAILED  ] \x1b[mA.One (2 ms)",
				prefix+"1/1 Test #12: all ....\x1b[31m***Failed\x1b[0m    1.25 sec",
			)
			res := onlyResult(t, reports[GTest])
			assert.Equal(t, Result{Name: "A.One", Status: Failed, Runs: 1, Line: 6, Message: "a.cpp:3: why", MessageLine: 4}, res)
			res = onlyResult(t, reports[CTest])
			assert.Equal(t, Result{Name: "all", Status: Failed, Runs: 1, Line: 7, Message: "Failed: A.One", MessageLine: 6, Repeats: true}, res)
		})
	}
	rep := cppReports(
		"tests-1  | [ RUN      ] A.One",
		"tests-1  | [       OK ] A.One (2 ms)",
	)[GTest]
	assert.Equal(t, Passed, onlyResult(t, rep).Status)
}

// ctest prints no output of a program that passed: the tests of it that
// failed before passed in that run.
func TestCTestRerunFailed(t *testing.T) {
	failed := []string{
		"Test project /build",
		"    Start 1: rows",
		"1/1 Test #1: rows .............***Failed    0.05 sec",
		"[ RUN      ] A.One",
		"[  FAILED  ] A.One (2 ms)",
		"",
		"0% tests passed, 1 tests failed out of 1",
	}
	again := []string{
		"Test project /build",
		"    Start 1: rows",
		"1/1 Test #1: rows .............   Passed    0.05 sec",
		"",
		"100% tests passed, 0 tests failed out of 1",
	}
	reports := cppReports(failed...)
	assert.Equal(t, Failed, onlyResult(t, reports[GTest]).Status)
	assert.Equal(t, Failed, onlyResult(t, reports[CTest]).Status)

	reports = cppReports(append(failed, again...)...)
	res := onlyResult(t, reports[GTest])
	assert.Equal(t, Flaky, res.Status)
	assert.Equal(t, 2, res.Runs)
	assert.Equal(t, 5, res.Line)
	assert.Equal(t, Flaky, onlyResult(t, reports[CTest]).Status)

	reports = cppReports(append(again, failed...)...)
	assert.Equal(t, Failed, onlyResult(t, reports[GTest]).Status)
	assert.Equal(t, Failed, onlyResult(t, reports[CTest]).Status)
}

// A test of one program that failed is not made good by one of its name in
// another.
func TestGTestOfTwoPrograms(t *testing.T) {
	rep := cppReports(
		"Test project /build",
		"      Start  1: small",
		"      Start  2: large",
		"1: [ RUN      ] A.One",
		"2: [ RUN      ] A.One",
		"1: [  FAILED  ] A.One (2 ms)",
		"2: [       OK ] A.One (2 ms)",
		"1/2 Test  #1: small ............***Failed    0.05 sec",
		"2/2 Test  #2: large ............   Passed    0.05 sec",
	)[GTest]
	res := onlyResult(t, rep)
	assert.Equal(t, Failed, res.Status)
	assert.Equal(t, 2, res.Runs)
	assert.Equal(t, 6, res.Line)
}

// The log ends while tests run: those are the ones that failed.
func TestCppCut(t *testing.T) {
	reports := cppReports(
		"Test project /build",
		"      Start  1: one",
		"      Start  2: two",
		"2: [ RUN      ] A.One",
		"2: waits for the server",
		"1/2 Test  #1: one ............   Passed    0.05 sec",
	)
	res := onlyResult(t, reports[GTest])
	assert.Equal(t, Result{Name: "A.One", Status: Failed, Runs: 1, Line: 4, Message: "did not end: waits for the server", MessageLine: 5}, res)
	require.Len(t, reports[CTest].Results, 2)
	assert.Equal(t, Result{Name: "two", Status: Failed, Runs: 1, Line: 3, Message: "did not end: A.One", MessageLine: 4, Repeats: true}, reports[CTest].Results[0])
}

// A crash is told by the line of the runtime, or else the last one of the test,
// not by what the step ran next.
func TestGTestCrash(t *testing.T) {
	rep := cppReports(
		"[ RUN      ] A.One",
		"opened",
		"==12==ERROR: AddressSanitizer: heap-use-after-free on address 0x1",
		"    #0 0x1 in main",
		"+ cp core /artifacts",
		"copied",
	)[GTest]
	assert.Equal(t, "did not end: ==12==ERROR: AddressSanitizer: heap-use-after-free on address 0x1", onlyResult(t, rep).Message)

	rep = cppReports("[ RUN      ] A.One", "opened", "+ cp core /artifacts", "copied")[GTest]
	assert.Equal(t, "did not end: opened", onlyResult(t, rep).Message)
}

// The end of ctest lists the tests that failed, the only word of those whose
// lines the log lacks.
func TestCTestOnlyListed(t *testing.T) {
	rep := cppReports(
		"0% tests passed, 2 tests failed out of 9",
		"The following tests FAILED:",
		"\t  3 - rows \"a (1 ms)\" (SEGFAULT)                  unit slow",
		"\t 12 - brm (Not Run)",
		"Errors while running CTest",
	)[CTest]
	require.NotNil(t, rep)
	assert.True(t, rep.PassedUnlisted)
	require.Len(t, rep.Results, 2)
	assert.Equal(t, Result{Name: `rows "a (1 ms)"`, Status: Failed, Runs: 1, Line: 3, Message: "SEGFAULT"}, rep.Results[0])
	assert.Equal(t, "brm", rep.Results[1].Name)
}

func TestCTestMemCheck(t *testing.T) {
	rep := cppReports("1/1 MemCheck #1: rows .........   Passed    3.50 sec")[CTest]
	assert.Equal(t, Result{Name: "rows", Status: Passed, Runs: 1, Line: 1, DurationMS: 3500}, onlyResult(t, rep))
}

// Lines that only look like those of the tools.
func TestCppNearMisses(t *testing.T) {
	for _, line := range []string{
		"    Start 5: the server",
		"Test #5: of the plan",
		"  Test  #1: rows", // ctest -N
		"3: a list",
		"expected \"[       OK ] A.One (1 ms)\"",
		"grep '[  FAILED  ] A.One' log",
		"expected \"[ RUN      ] A.One\"",
		"[  FAILED  ] 2 tests, listed below:",
		"[  PASSED  ] 0 tests.",
		"[12, 13, [14, 15]]",
		"make: *** [Makefile:3: test] Error 1: Failure",
		"0% tests passed, by hand",
		"[ RUN      ] ",
		"[  FAILED  ] ",
		"The following tests FAILED:",
	} {
		assert.Empty(t, cppReports(line), line)
	}
}

// Every test that failed is kept after more that passed than a report has.
func TestGTestLimits(t *testing.T) {
	r := NewReader()
	n := 0
	line := func(s string) {
		n++
		r.Line(n, []byte(s))
	}
	for i := range MaxResults + 10 {
		line(fmt.Sprintf("[ RUN      ] A.T%d", i))
		line(fmt.Sprintf("[       OK ] A.T%d (0 ms)", i))
	}
	line("[ RUN      ] A.Last")
	line("[  FAILED  ] A.Last (1 ms)")
	rep := r.Reports()[0]
	assert.True(t, rep.Truncated)
	assert.Equal(t, "A.Last", rep.Results[len(rep.Results)-1].Name)

	long := strings.Repeat("x", 300)
	rep = cppReports("Running main() from gtest_main.cc", "[  FAILED  ] A."+long+"1 (1 ms)", "[  FAILED  ] A."+long+"2 (1 ms)")[GTest]
	require.Len(t, rep.Results, 2)
	assert.NotEqual(t, rep.Results[0].Name, rep.Results[1].Name)
	assert.LessOrEqual(t, len(rep.Results[0].Name), MaxName)
}

func BenchmarkNoiseCpp(b *testing.B) { benchmarkNoise(b, newCppTests()) }

func BenchmarkResultCpp(b *testing.B) {
	for name, lines := range map[string][]string{
		"gtest": {"[ RUN      ] Rowgroup.Nulls", "[       OK ] Rowgroup.Nulls (12 ms)"},
		"ctest": {"      Start 12: rowgroup", " 3/12 Test #12: rowgroup ............   Passed    0.05 sec"},
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			p := newCppTests()
			p.Line(0, []byte("Test project /build"))
			i := 0
			for b.Loop() {
				p.Line(i, []byte(lines[i%len(lines)]))
				i++
			}
		})
	}
}

// Two build directories have a test of one name: the one that failed is not
// made good by the other, nor are its tests of GoogleTest.
func TestCTestOfTwoDirectories(t *testing.T) {
	failed := []string{
		"Test project /build/a",
		"    Start 1: unit",
		"1/1 Test #1: unit .............***Failed    0.05 sec",
		"[ RUN      ] A.One",
		"[  FAILED  ] A.One (2 ms)",
		"0% tests passed, 1 tests failed out of 1",
	}
	passed := []string{
		"    Start 1: unit",
		"1/1 Test #1: unit .............   Passed    0.05 sec",
		"100% tests passed, 0 tests failed out of 1",
	}
	other := append(append(append([]string{}, failed...), "Test project /build/b"), passed...)
	reports := cppReports(other...)
	assert.Equal(t, Failed, onlyResult(t, reports[GTest]).Status)
	res := onlyResult(t, reports[CTest])
	assert.Equal(t, Failed, res.Status)
	assert.Equal(t, 2, res.Runs)

	same := append(append(append([]string{}, failed...), "Test project /build/a"), passed...)
	reports = cppReports(same...)
	assert.Equal(t, Flaky, onlyResult(t, reports[GTest]).Status)
	assert.Equal(t, Flaky, onlyResult(t, reports[CTest]).Status)
}

// What fails out of a test is told, and passed once a later run has no word
// of it.
func TestGTestOutsideOfTests(t *testing.T) {
	failed := []string{
		"[==========] Running 1 test from 1 test suite.",
		"[----------] Global test environment set-up.",
		"/src/env.cpp:2: Failure",
		"no cluster",
		"",
		"[----------] 1 test from A",
		"/src/a.cpp:5: Failure",
		"no table",
		"",
		"[ RUN      ] A.One",
		"[  SKIPPED ] A.One (0 ms)",
		"[----------] 1 test from A (0 ms total)",
		"[==========] 1 test from 1 test suite ran. (0 ms total)",
		"[  FAILED  ] 0 tests, listed below:",
		"[  FAILED  ] A: SetUpTestSuite or TearDownTestSuite",
	}
	passed := []string{
		"[==========] Running 1 test from 1 test suite.",
		"[----------] Global test environment set-up.",
		"[----------] 1 test from A",
		"[ RUN      ] A.One",
		"[       OK ] A.One (0 ms)",
		"[----------] 1 test from A (0 ms total)",
		"[==========] 1 test from 1 test suite ran. (0 ms total)",
		"[  PASSED  ] 1 test.",
	}
	results := byName(cppReports(failed...)[GTest])
	assert.Equal(t, "env.cpp:2: no cluster", results["Global test environment set-up"].Message)
	assert.Equal(t, Failed, results["Global test environment set-up"].Status)
	assert.Equal(t, "a.cpp:5: no table", results["A.*"].Message)
	assert.Equal(t, Failed, results["A.*"].Status)

	results = byName(cppReports(append(append(failed, "Repeating all tests (iteration 2) . . ."), passed...)...)[GTest])
	assert.Equal(t, Flaky, results["Global test environment set-up"].Status)
	assert.Equal(t, Flaky, results["A.*"].Status)
	assert.Equal(t, Passed, results["A.One"].Status)

	assert.Len(t, byName(cppReports(passed...)[GTest]), 1)
}

// A program that crashes before the first test of a suite.
func TestGTestCrashInSetUp(t *testing.T) {
	reports := cppReports(
		"Test project /build",
		"    Start 1: rows",
		"1/1 Test #1: rows .............***Exception: SegFault  0.05 sec",
		"[==========] Running 1 test from 1 test suite.",
		"[----------] Global test environment set-up.",
		"[----------] 1 test from A",
		"opens the table",
		"",
		"0% tests passed, 1 tests failed out of 1",
	)
	assert.Equal(t, Result{Name: "A.*", Status: Failed, Runs: 1, Line: 4, Message: "Exception: SegFault: opens the table", MessageLine: 7}, onlyResult(t, reports[GTest]))
	assert.Equal(t, "Exception: SegFault: A.*", onlyResult(t, reports[CTest]).Message)
}

// gtestProgram are the lines of a program of one test.
func gtestProgram(status string) []string {
	return []string{
		"[==========] Running 1 test from 1 test suite.",
		"[ RUN      ] A.One",
		status + "A.One (1 ms)",
		"[==========] 1 test from 1 test suite ran. (1 ms total)",
	}
}

// A test that failed is not made good by one of another program, only by its
// own program that repeats it.
func TestGTestFlaky(t *testing.T) {
	const (
		first = "Repeating all tests (iteration 1) . . ."
		again = "Repeating all tests (iteration 2) . . ."
	)
	failed, passed := gtestProgram(gtestFailed), gtestProgram(gtestOK)
	brief := func(status string) []string { return gtestProgram(status)[2:] }
	for name, tt := range map[string]struct {
		log  [][]string
		want Status
	}{
		"other program":            {[][]string{failed, passed}, Failed},
		"other program that fails": {[][]string{passed, failed}, Failed},
		"iteration":                {[][]string{{first}, failed, {again}, passed}, Flaky},
		"the last one fails":       {[][]string{{first}, failed, {again}, passed, {again}, failed}, Failed},
		"first iteration of other": {[][]string{failed, {first}, passed}, Failed},
		"brief":                    {[][]string{brief(gtestFailed), brief(gtestOK)}, Failed},
		"at once":                  {[][]string{failed[:1], passed[:1], failed[1:3], passed[1:3], failed[3:], passed[3:]}, Failed},
	} {
		t.Run(name, func(t *testing.T) {
			var log []string
			for _, lines := range tt.log {
				log = append(log, lines...)
			}
			assert.Equal(t, tt.want, onlyResult(t, cppReports(log...)[GTest]).Status)
		})
	}
}

// A test of ctest that passed though a test of GoogleTest failed in that run,
// by WILL_FAIL or as a script lost the exit code: that one failed.
func TestCTestWillFail(t *testing.T) {
	reports := cppReports(
		"Test project /build",
		"    Start 1: fails",
		"1: [ RUN      ] A.One",
		"1: [  FAILED  ] A.One (1 ms)",
		"1/1 Test #1: fails ............   Passed    0.05 sec",
	)
	res := onlyResult(t, reports[GTest])
	assert.Equal(t, Failed, res.Status)
	assert.True(t, res.PassedByCTest())
	assert.Equal(t, Passed, onlyResult(t, reports[CTest]).Status)
}

// A test of ctest that starts again without a result of its run before.
func TestCTestStartsAgain(t *testing.T) {
	res := onlyResult(t, cppReports(
		"Test project /build",
		"    Start 1: rows",
		"Test project /build",
		"    Start 1: rows",
		"1/1 Test #1: rows .............   Passed    0.05 sec",
	)[CTest])
	assert.Equal(t, Flaky, res.Status)
	assert.Equal(t, 2, res.Runs)
}

// The totals of ctest tell of tests that passed which the log does not list.
func TestCTestTotals(t *testing.T) {
	const passed = "1/9 Test #1: rows .............   Passed    0.05 sec"
	rep := cppReports(passed, "100% tests passed, 0 tests failed out of 9")[CTest]
	assert.True(t, rep.PassedUnlisted)
	rep = cppReports(passed, "100% tests passed, 0 tests failed out of 1")[CTest]
	assert.False(t, rep.PassedUnlisted)
}

// Of two tests that run whose names start the same, the result is of the
// longer one it names.
func TestGTestNamesWithSpaces(t *testing.T) {
	results := byName(cppReports(
		"[ RUN      ] T/a.B",
		"[ RUN      ] T/a.B c.D",
		"[       OK ] T/a.B c.D (1 ms)",
		"[  FAILED  ] T/a.B (1 ms)",
	)[GTest])
	assert.Equal(t, Passed, results["T/a.B c.D"].Status)
	assert.Equal(t, Failed, results["T/a.B"].Status)
}

// What a test prints is no result: of a program of GoogleTest while it runs,
// or of another framework.
func TestGTestPrinted(t *testing.T) {
	const foreign = "[  FAILED  ] Other.Test (3 ms)"
	rep := cppReports("[ RUN      ] A.One", foreign, "[  FAILED  ] Other.Test", "[       OK ] A.One (1 ms)")[GTest]
	assert.Equal(t, "A.One", onlyResult(t, rep).Name)

	reports := cppReports("=== RUN   TestA", foreign, "--- PASS: TestA (0.00s)", "PASS", "ok  \texample.com/a\t0.1s")
	assert.NotContains(t, reports, GTest)

	rep = cppReports("/src/a.cpp:2: Failure", "bad", foreign, "Segmentation fault (core dumped)")[GTest]
	assert.Equal(t, "Other.Test", onlyResult(t, rep).Name, "with --gtest_brief, of a program that crashed later")

	rep = cppReports(foreign, "[==========] 3 tests from 1 test suite ran. (3 ms total)")[GTest]
	assert.Equal(t, "Other.Test", onlyResult(t, rep).Name)
}

// A test of ctest repeats those of its program only if they tell the same.
func TestCTestRepeats(t *testing.T) {
	reports := cppReports(
		"Test project /build",
		"    Start 1: rows",
		"1: [ RUN      ] A.One",
		"1: [       OK ] A.One (1 ms)",
		"1/4 Test #1: rows .............   Passed    0.05 sec",
		"    Start 2: leaks",
		"2: [ RUN      ] A.Two",
		"2: [       OK ] A.Two (1 ms)",
		"2/4 Test #2: leaks ............***Failed    0.05 sec",
		"    Start 3: script",
		"3/4 Test #3: script ...........***Failed    0.05 sec",
		"    Start 4: fails",
		"4: [ RUN      ] A.Three",
		"4: [  FAILED  ] A.Three (1 ms)",
		"4/4 Test #4: fails ............***Failed    0.05 sec",
	)
	repeats := make(map[string]bool)
	for _, res := range reports[CTest].Results {
		repeats[res.Name] = res.Repeats
	}
	assert.Equal(t, map[string]bool{"rows": true, "leaks": false, "script": false, "fails": true}, repeats)
	c := reports[CTest].CountRepeats()
	assert.Equal(t, []int{2, 1, 1}, []int{c.Total, c.Passed, c.Failed})
}

// Of all programs together only so many results are held, and it is told if
// one of them was GoogleTest's.
func TestGTestHeld(t *testing.T) {
	fill := func(p *cppTests, name func(i int) string, count int) {
		for i := range count {
			p.Line(i, fmt.Appendf(nil, "%d: [  FAILED  ] %s (1 ms)", i%200, name(i)))
		}
	}
	short := func(i int) string { return fmt.Sprintf("A.T%d", i) }
	long := func(i int) string { return fmt.Sprintf("A.%s%d", strings.Repeat("x", 1<<12), i) }

	p := newCppTests()
	fill(p, short, cppMaxHeld+500)
	assert.Equal(t, cppMaxHeld, p.held)
	p.Line(1, []byte("7: [==========] 60 tests from 1 test suite ran. (3 ms total)"))
	rep := gtestReport{p}.Report()
	assert.True(t, rep.Truncated)
	assert.Len(t, rep.Results, cppMaxHeld/200)
	assert.Zero(t, p.held, "room again as the outputs end")
	assert.Zero(t, p.heldBytes)

	p = newCppTests()
	fill(p, long, cppMaxHeld)
	assert.Less(t, p.held, cppMaxHeld)
	assert.LessOrEqual(t, p.heldBytes, cppMaxHeldBytes)
}

// The set up of a program prints without a newline before the suite starts:
// what fails in the suite is of it.
func TestGTestSuiteAfterText(t *testing.T) {
	results := byName(cppReports(
		"[==========] Running 1 test from 1 test suite.",
		"[----------] Global test environment set-up.",
		"opened [----------] 1 test from A",
		"/src/a.cpp:2: Failure",
		"no table",
	)[GTest])
	assert.Contains(t, results, "A.*")
}

// The totals of a program that ended are not the end of another one.
func TestGTestTotalsOfOther(t *testing.T) {
	const running, ran = "[==========] Running 1 test from 1 test suite.", "[==========] 1 test from 1 test suite ran. (1 ms total)"
	rep := cppReports(running, running, ran, "[  PASSED  ] 1 test.", "[----------] 1 test from A", "Segmentation fault (core dumped)")[GTest]
	assert.Equal(t, Failed, onlyResult(t, rep).Status)
}

// What is kept of a line is a copy: the rest of a long one is not kept with
// it.
func TestCppNamesAreCopies(t *testing.T) {
	const lines, size = 100, 1 << 17
	tail := strings.Repeat("x", size)
	for name, line := range map[string]string{
		"held":    "%d: [  FAILED  ] A.T%d, where GetParam() = " + tail + " (1 ms)",
		"kept":    "[ DISABLED ] A.T%d%d" + tail,
		"running": "%d: [ RUN      ] A.T%d" + tail,
		"started": "    Start %d: rows%d" + tail,
		"ended":   "1/1 Test #%d: rows%d ............***Failed  Error regular expression found in output. Regex=[" + tail + "]  0.05 sec",
	} {
		t.Run(name, func(t *testing.T) {
			p := newCppTests()
			p.Line(0, []byte("Test project /build"))
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			for i := range lines {
				p.Line(i, fmt.Appendf(nil, line, i, i))
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			assert.Less(t, int64(after.HeapAlloc)-int64(before.HeapAlloc), int64(10*size))
			runtime.KeepAlive(p)
		})
	}
}

// A duration is a short number, else it is of the name.
func TestGTestDuration(t *testing.T) {
	for _, took := range []string{"", "x", "-1", "+1", strings.Repeat("1", 13)} {
		reports := cppReports("Running main() from gtest_main.cc", "[  FAILED  ] A.One ("+took+" ms)")
		assert.NotContains(t, reports, GTest, took)
	}
}

// A program that crashed leaves its test as one that runs: the tests the next
// one fails, which tells no starts, are not lost, each with its own message.
func TestGTestBriefAfterCrash(t *testing.T) {
	crashed := []string{
		"[==========] Running 1 test from 1 test suite.",
		"[----------] 1 test from Sig",
		"[ RUN      ] Sig.K",
		"/src/sig.cpp:3: Failure",
		"own",
		"Segmentation fault (core dumped)",
	}
	end := []string{"[==========] 2 tests from 1 test suite ran. (3 ms total)", "[  PASSED  ] 0 tests."}
	brief := []string{
		"/src/dup.cpp:7: Failure", "one", "[  FAILED  ] Dup.One (1 ms)",
		"/src/dup.cpp:9: Failure", "two", "[  FAILED  ] Dup.Two (1 ms)",
	}
	for name, first := range map[string][]string{"message": crashed, "no message": append(slices.Clone(crashed[:3]), crashed[5])} {
		t.Run(name, func(t *testing.T) {
			results := byName(cppReports(slices.Concat(first, brief, end)...)[GTest])
			require.Len(t, results, 3)
			assert.Equal(t, "dup.cpp:7: one", results["Dup.One"].Message)
			assert.Equal(t, "dup.cpp:9: two", results["Dup.Two"].Message)
			assert.Equal(t, Failed, results["Dup.Two"].Status)
			assert.NotContains(t, results["Sig.K"].Message, "dup.cpp")
			assert.Equal(t, Failed, results["Sig.K"].Status)
		})
	}

	// without a message it is kept too, once the test that ran did not end
	const bare = "[  FAILED  ] Dup.One (1 ms)"
	for name, log := range map[string][]string{
		"ran": append([]string{"[ RUN      ] Sig.K", bare}, end...),
		"cut": {"[ RUN      ] Sig.K", bare},
	} {
		t.Run(name, func(t *testing.T) {
			p := newCppTests()
			for i, l := range log {
				p.Line(i+1, []byte(l))
			}
			results := byName(gtestReport{p}.Report())
			require.Len(t, results, 2)
			assert.Equal(t, Failed, results["Dup.One"].Status)
			assert.Zero(t, p.held)
			assert.Zero(t, p.heldBytes)
		})
	}

	// what a test that ends printed is none, though its program ends after
	rep := cppReports(append([]string{"[ RUN      ] A.One", bare, "[       OK ] A.One (1 ms)"}, end...)...)[GTest]
	assert.Equal(t, "A.One", onlyResult(t, rep).Name)
	p := newCppTests()
	for i, l := range []string{"[ RUN      ] A.One", bare, "[       OK ] A.One (1 ms)"} {
		p.Line(i+1, []byte(l))
	}
	assert.Zero(t, p.held, "room again")
}

// Why ctest passed a program with a test that failed is not known: the test
// failed, if it did not end too.
func TestCTestPassedAllTheSame(t *testing.T) {
	for name, tt := range map[string]struct {
		log  []string
		want string
	}{
		"exit code lost": {
			[]string{"    Start 1: a", "1: [ RUN      ] A.One", "1: /src/a.cpp:2: Failure", "1: bad", "1: [  FAILED  ] A.One (1 ms)"},
			passedByCTest + ": a.cpp:2: bad",
		},
		"exit in a test": {
			[]string{"    Start 1: a", "1: [ RUN      ] A.One", "1: leaving"},
			passedByCTest + ": did not end: leaving",
		},
		"start not told": {
			[]string{"1: [ RUN      ] A.One", "1: [  FAILED  ] A.One (1 ms)"},
			"",
		},
	} {
		t.Run(name, func(t *testing.T) {
			log := append([]string{"Test project /build"}, tt.log...)
			reports := cppReports(append(log, "1/1 Test #1: a ................   Passed    0.05 sec")...)
			res := onlyResult(t, reports[GTest])
			assert.Equal(t, Failed, res.Status)
			assert.Equal(t, tt.want, res.Message)
			assert.False(t, onlyResult(t, reports[CTest]).Repeats)
		})
	}

	r := NewReader()
	for i, l := range []string{"Test project /build", "    Start 1: a", "1: [ RUN      ] A.One", "1/1 Test #1: a ................   Passed    0.05 sec"} {
		r.Line(i+1, []byte(l))
	}
	assert.Equal(t, r.Reports(), r.Reports(), "told once")
}

// Long names that differ at their end only are of two tests, of ctest too.
func TestCppLongNames(t *testing.T) {
	long := "I/L.V/" + strings.Repeat("n", 600)
	rep := cppReports(
		"[ RUN      ] "+long+"1",
		"[  FAILED  ] "+long+"1, where GetParam() = 1 (1 ms)",
		"[ RUN      ] "+long+"2",
		"[       OK ] "+long+"2 (1 ms)",
	)[GTest]
	require.Len(t, rep.Results, 2)
	assert.Equal(t, []Status{Failed, Passed}, []Status{rep.Results[0].Status, rep.Results[1].Status})
	assert.Equal(t, GTestName(long+"1, where GetParam() = 1 (1 ms)"), rep.Results[0].Name)

	rep = cppReports("[ RUN      ] "+long+"1", "[ RUN      ] "+long+"2", "[  FAILED  ] "+long+"1 (1 ms)", "[       OK ] "+long+"2 (1 ms)")[GTest]
	require.Len(t, rep.Results, 2)
	assert.Equal(t, []Status{Failed, Passed}, []Status{rep.Results[0].Status, rep.Results[1].Status})

	rep = cppReports("Test project /build", "    Start 1: "+long+"1", "    Start 2: "+long+"2")[CTest]
	require.Len(t, rep.Results, 2, "that did not end")
}

// Of more programs at once than are read the rest is left out and told, not
// taken for one program.
func TestCTestManyAtOnce(t *testing.T) {
	const programs, failed = cppMaxNames + 44, cppMaxNames + 20
	for _, starts := range []bool{true, false} {
		log := []string{"Test project /build"}
		each := func(line func(i int) string) {
			for i := range programs {
				log = append(log, line(i))
			}
		}
		if starts {
			each(func(i int) string { return fmt.Sprintf("    Start %d: p%d", i, i) })
		}
		each(func(i int) string { return fmt.Sprintf("%d: [ RUN      ] Dup.One", i) })
		each(func(i int) string {
			if i == failed || i == 1 {
				return fmt.Sprintf("%d: [  FAILED  ] Dup.One (1 ms)", i)
			}
			return fmt.Sprintf("%d: [       OK ] Dup.One (1 ms)", i)
		})
		each(func(i int) string {
			if i == failed || i == 1 {
				return fmt.Sprintf("1/300 Test #%d: p%d ............***Failed    0.05 sec", i, i)
			}
			return fmt.Sprintf("1/300 Test #%d: p%d ............   Passed    0.05 sec", i, i)
		})
		reports := cppReports(log...)
		res := onlyResult(t, reports[GTest])
		assert.Equal(t, Failed, res.Status)
		assert.Equal(t, cppMaxNames, res.Runs, "of the programs read")
		assert.True(t, reports[GTest].Truncated)
		assert.True(t, reports[CTest].Truncated)
		assert.Equal(t, 2, reports[CTest].Count().Failed)
	}

	// the room is free again: another program, of which the log told no start
	p := newCppTests()
	p.Line(1, []byte("7: [  FAILED  ] Dup.One (1 ms)"))
	p.Line(2, []byte("7: [==========] 1 test from 1 test suite ran. (3 ms total)"))
	p.Line(3, []byte("8: [ RUN      ] Dup.One"))
	p.Line(4, []byte("8: [       OK ] Dup.One (1 ms)"))
	assert.Equal(t, Failed, onlyResult(t, gtestReport{p}.Report()).Status)
}

func TestCTestManyStarted(t *testing.T) {
	log := []string{"Test project /build"}
	for i := range cppMaxNames + 1 {
		log = append(log, fmt.Sprintf("    Start %d: p%d", i, i))
	}
	assert.False(t, cppReports(log[:len(log)-1]...)[CTest].Truncated)
	assert.True(t, cppReports(log...)[CTest].Truncated, "one is not told that did not end")
}

// A run of ctest whose output does not tell the starts: the test failed in a
// run before.
func TestCTestRepeatWithoutStarts(t *testing.T) {
	res := onlyResult(t, cppReports(
		"Test project /build",
		"1/1 Test #1: a ................***Failed    0.05 sec",
		"[ RUN      ] A.One",
		"[  FAILED  ] A.One (1 ms)",
		"    Test #1: a ................   Passed    0.05 sec",
	)[GTest])
	assert.Equal(t, Flaky, res.Status)
}

// Of two programs with a test of one name that failed the one ctest did not
// pass is told.
func TestCTestPassedAndFailedOther(t *testing.T) {
	passed := []string{"    Start 1: a", "1: [ RUN      ] A.One", "1: [  FAILED  ] A.One (1 ms)", "1/2 Test #1: a ................   Passed    0.05 sec"}
	other := []string{"    Start 2: b", "2: [ RUN      ] A.One", "2: [  FAILED  ] A.One (1 ms)", "2/2 Test #2: b ................***Failed    0.05 sec"}
	for _, log := range [][]string{slices.Concat(passed, other), slices.Concat(other, passed)} {
		res := onlyResult(t, cppReports(append([]string{"Test project /build"}, log...)...)[GTest])
		assert.False(t, res.PassedByCTest())
		assert.Equal(t, 2, res.Runs)
	}
}

// What fails out of the tests of a program is not of the test that one before
// it left when it crashed.
func TestGTestOutsideAfterCrash(t *testing.T) {
	const (
		place = "/src/env.cpp:9: Failure"
		ran   = "[==========] 1 test from 1 test suite ran. (3 ms total)"
		total = "[----------] 1 test from Late (0 ms total)"
	)
	crashed := []string{"[==========] Running 1 test from 1 test suite.", "[----------] 1 test from Sig", "[ RUN      ] Sig.K"}
	full := []string{
		"[==========] Running 1 test from 1 test suite.", "[----------] Global test environment set-up.",
		"[----------] 1 test from Late", "[ RUN      ] Late.One", "[       OK ] Late.One (0 ms)",
	}
	for name, tt := range map[string]struct {
		log  []string
		want string
	}{
		"environment": {slices.Concat(full, []string{total, "[----------] Global test environment tear-down", place, "down", ran}), gtestEnvironments[1]},
		"suite": {slices.Concat(full, []string{
			place, "down", total, "[----------] Global test environment tear-down", ran, "[  PASSED  ] 1 test.",
			"[  FAILED  ] Late: SetUpTestSuite or TearDownTestSuite",
		}), "Late.*"},
		"brief":     {[]string{place, "down", ran, "[  PASSED  ] 1 test."}, gtestOutside},
		"brief cut": {[]string{place, "down"}, gtestOutside},
	} {
		for _, left := range []string{"Segmentation fault (core dumped)", "+ ./late"} {
			t.Run(name+" "+left[:1], func(t *testing.T) {
				own := []string{"/src/sig.cpp:3: Failure", "own"}
				for _, first := range [][]string{crashed, slices.Concat(crashed, own)} {
					rep := cppReports(slices.Concat(first, []string{left}, tt.log)...)[GTest]
					results := byName(rep)
					assert.Equal(t, 2, rep.Count().Failed)
					assert.Equal(t, Failed, results[tt.want].Status)
					assert.Equal(t, "env.cpp:9: down", results[tt.want].Message)
					assert.NotContains(t, results["Sig.K"].Message, "env.cpp")
					if len(first) > len(crashed) {
						assert.Contains(t, results["Sig.K"].Message, "did not end: sig.cpp:3: own")
					}
				}
			})
		}
	}

	// not told that it was left: the failure may be of either
	results := byName(cppReports(slices.Concat(crashed, []string{place, "down", ran})...)[GTest])
	assert.Equal(t, "env.cpp:9: down", results[gtestOutside].Message)
	assert.Equal(t, "did not end: env.cpp:9: down", results["Sig.K"].Message)

	// the program after it is good
	rep := cppReports(slices.Concat(crashed, []string{place, "own", "Segmentation fault", ran})...)[GTest]
	assert.Equal(t, "Sig.K", onlyResult(t, rep).Name)
}

// Of programs that write at once a failure stays with the test that ends as
// failed.
func TestGTestOutsideAtOnce(t *testing.T) {
	const running, ran = "[==========] Running 1 test from 1 test suite.", "[==========] 1 test from 1 test suite ran. (3 ms total)"
	rep := cppReports(
		running, "[ RUN      ] A.One",
		running, "[----------] Global test environment set-up.",
		"/src/a.cpp:3: Failure", "bad",
		"[  FAILED  ] A.One (1 ms)",
		ran, ran,
	)[GTest]
	res := onlyResult(t, rep)
	assert.Equal(t, "A.One", res.Name)
	assert.Equal(t, "a.cpp:3: bad", res.Message)

	rep = cppReports(running, "[ RUN      ] A.One", running, "[ RUN      ] B.One", "[       OK ] B.One (1 ms)", "[ RUN      ] B.Two",
		"/src/b.cpp:3: Failure", "bad", ran, "[       OK ] B.Two (1 ms)", "[       OK ] A.One (1 ms)", ran)[GTest]
	assert.NotContains(t, byName(rep), gtestOutside)
}

// The failure of a test is not taken by another that ends while it runs, or
// after it crashed.
func TestGTestFailureStays(t *testing.T) {
	const running, a, bad = "[==========] Running 1 test from 1 test suite.", "[ RUN      ] A.One", "/src/a.cpp:3: Failure"
	for name, log := range map[string][]string{
		"passed":  {running, a, bad, "bad", "[ RUN      ] B.One", "[       OK ] B.One (1 ms)", "[  FAILED  ] A.One (1 ms)"},
		"crashed": {running, a, bad, "bad", "Segmentation fault", running, "[ RUN      ] B.One", "[  FAILED  ] B.One (1 ms)"},
		"between": {running, "[ RUN      ] B.One", a, "[       OK ] B.One (1 ms)", bad, "bad", "Segmentation fault"},
	} {
		t.Run(name, func(t *testing.T) {
			results := byName(cppReports(log...)[GTest])
			assert.Contains(t, results["A.One"].Message, "a.cpp:3: bad")
			assert.Empty(t, results["B.One"].Message)
		})
	}
}
