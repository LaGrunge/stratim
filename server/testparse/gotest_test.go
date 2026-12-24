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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "write the reports of the logs of testdata")

// told is a report as the files of testdata have it.
func told(rep *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "unlisted: %v\n", rep.PassedUnlisted)
	for _, r := range rep.Results {
		fmt.Fprintf(&b, "%d %s runs %d, %d ms: %s\n", r.Line, r.Status, r.Runs, r.DurationMS, r.Name)
		if r.Message != "" {
			fmt.Fprintf(&b, "\t%s\n", r.Message)
		}
		if r.MessageLine > 0 {
			fmt.Fprintf(&b, "\tat %d\n", r.MessageLine)
		}
	}
	return b.String()
}

// The logs of testdata are of real runs of go test, short, -v, -json, with
// -race and -cover, and through make; each report is in the file of its name
// that ends on .want.
func TestGoLogs(t *testing.T) {
	logs, err := filepath.Glob(filepath.Join("testdata", "gotest", "*.log"))
	require.NoError(t, err)
	require.NotEmpty(t, logs)
	for _, log := range logs {
		t.Run(filepath.Base(log), func(t *testing.T) {
			data, err := os.ReadFile(log)
			require.NoError(t, err)
			reports := read(strings.TrimSuffix(string(data), "\n"))
			require.Len(t, reports, 1)
			rep := reports[0]
			assert.Equal(t, GoTest, rep.Framework)
			got := told(rep)
			want := strings.TrimSuffix(log, ".log") + ".want"
			if *update {
				require.NoError(t, os.WriteFile(want, []byte(got), 0o600))
			}
			expected, err := os.ReadFile(want)
			require.NoError(t, err)
			assert.Equal(t, string(expected), got)
		})
	}
}

// goReport is the only report of the lines.
func goReport(t *testing.T, lines ...string) *Report {
	t.Helper()
	reports := read(strings.Join(lines, "\n"))
	require.Len(t, reports, 1)
	return reports[0]
}

// The short form lists no test that passed: told, whatever the counts are.
func TestGoPassedUnlisted(t *testing.T) {
	for _, line := range []string{
		"ok  \texample.com/ci/a\t0.412s",
		"ok  \texample.com/ci/a\t(cached)",
		"ok  \texample.com/ci/a\t0.004s\tcoverage: 61.2% of statements in ./...",
	} {
		rep := goReport(t, line)
		assert.True(t, rep.PassedUnlisted, line)
		assert.Empty(t, rep.Results, line)
	}
	assert.Empty(t, read("?   \texample.com/ci/a\t[no test files]\nok  \texample.com/ci/b\t0.004s [no tests to run]\n"+
		"\texample.com/ci/c\t\tcoverage: 0.0% of statements"), "no test ran")

	rep := goReport(t, "=== RUN   TestA", "--- PASS: TestA (0.10s)", "PASS", "ok  \texample.com/ci/a\t0.412s", "ok  \texample.com/ci/b\t0.1s")
	assert.True(t, rep.PassedUnlisted, "of one run of two")
	assert.Equal(t, 1, rep.Count().Passed)
}

// A failed subtest is counted once, by its path; a test that failed by
// itself, its subtests passed or not listed, is a result.
func TestGoGroups(t *testing.T) {
	rep := goReport(t,
		"--- FAIL: TestA (0.00s)",
		"    --- FAIL: TestA/x (0.00s)",
		"        --- FAIL: TestA/x/y/z (0.00s)",
		"            a_test.go:9: want 1, got 2",
		"    a_test.go:12: and by itself",
		"--- FAIL: TestB (0.00s)",
		"    a_test.go:20: want 3",
		"FAIL", "FAIL\texample.com/ci/a\t0.1s")
	require.Len(t, rep.Results, 2)
	assert.Equal(t, Result{Name: "example.com/ci/a.TestA/x/y/z", Status: Failed, Runs: 1, Line: 3, Message: "a_test.go:9: want 1, got 2", MessageLine: 4}, rep.Results[0])
	assert.Equal(t, "example.com/ci/a.TestB", rep.Results[1].Name)

	rep = goReport(t,
		"=== RUN   TestA", "=== RUN   TestA/x", "=== NAME  TestA", "    a_test.go:12: no rows",
		"--- FAIL: TestA (0.01s)", "    --- PASS: TestA/x (0.01s)", "FAIL", "FAIL\texample.com/ci/a\t0.1s")
	got := byName(rep)
	require.Len(t, got, 2)
	assert.Equal(t, Failed, got["example.com/ci/a.TestA"].Status)
	assert.Equal(t, "a_test.go:12: no rows", got["example.com/ci/a.TestA"].Message)
	assert.Equal(t, 4, got["example.com/ci/a.TestA"].Line, "-v tells why before the result")
	assert.Equal(t, Passed, got["example.com/ci/a.TestA/x"].Status)
}

// The log of a server the tests run comes between the lines of go test and
// before them on their line; it is no message.
func TestGoServerLogBetween(t *testing.T) {
	server := `{"level":"error","error":"deadline","message":"a_test.go:1: could not --- FAIL: TestNo (0.00s)"}`
	rep := goReport(t,
		server+"--- FAIL: TestA (0.16s)",
		server,
		"    a_test.go:438: ",
		server,
		"        \tError Trace:\t/src/a_test.go:438",
		"        \t            \t/src/b_test.go:12",
		server,
		"        \tError:      \tNot equal: ",
		server,
		"        \t            \texpected: 1",
		"        \t            \tactual  : 2",
		"        \tTest:       \tTestA",
		server+"FAIL\texample.com/ci/a\t0.1s")
	require.Len(t, rep.Results, 1)
	assert.Equal(t, Result{
		Name: "example.com/ci/a.TestA", Status: Failed, Runs: 1, Line: 1,
		Message: "a_test.go:438: Not equal: expected: 1 actual  : 2", MessageLine: 3,
	}, rep.Results[0])

	// a package that failed for what was printed last, not by the server
	rep = goReport(t, "+ go test ./...", "cannot reach the database", server, "exit status 1", "FAIL\texample.com/ci/a\t0.1s")
	assert.Equal(t, Result{Name: "example.com/ci/a", Status: Failed, Runs: 1, Line: 2, Message: "cannot reach the database"}, rep.Results[0])
}

// The assertion that failed is told rather than what the test logged before.
func TestGoFirstAssertion(t *testing.T) {
	for _, tc := range []struct{ want, lines string }{
		{"a_test.go:3: want 1, got 2", "    a_test.go:1: starts\n    a_test.go:3: want 1, got 2\n    a_test.go:4: want 3, got 4"},
		{"a_test.go:1: starts", "    a_test.go:1: starts\n    a_test.go:3: bad"},
		{"a_test.go:2: Should be true", "    a_test.go:1: the error is logged\n    a_test.go:2: \n        \tError Trace:\ta_test.go:2\n        \tError:      \tShould be true\n        \tTest:       \tTestA"},
		{"a_test.go:3: want 1", strings.Repeat("    a_test.go:1: starts\n", 3*goMessageWithin) + "    a_test.go:3: want 1"},
		{"a_test.go:2: line one line two", "    a_test.go:2: \n        line one\n        line two"},
		{"", "no place: a_test.go:1: x\n  a_test.go:2: x\n    a_test.go: x\n    a_test.go:x: y"},
	} {
		if strings.HasPrefix(tc.want, "a_test.go:2: Should") {
			tc.lines = strings.Replace(tc.lines, "the error is logged", "begins", 1)
		}
		rep := goReport(t, "--- FAIL: TestA (0.16s)", tc.lines, "FAIL\texample.com/ci/a\t0.1s")
		assert.Equal(t, tc.want, rep.Results[0].Message, tc.lines)
	}
}

// go test -json tells the lines of t.Error from those of t.Log.
func TestGoJSONErrorLines(t *testing.T) {
	event := func(s string) string { return `{"Package":"example.com/ci/a","Test":"TestA",` + s + `}` }
	rep := goReport(t,
		event(`"Action":"run"`),
		event(`"Action":"output","Output":"    a_test.go:5: got an error, as expected\n"`),
		event(`"Action":"output","Output":"    a_test.go:6: seven\n","OutputType":"error"`),
		event(`"Action":"output","Output":"--- FAIL: TestA (0.00s)\n","OutputType":"frame"`),
		`{"Action":"not of go test"}`,
		`{"Action":"output","Package":`,
		event(`"Action":"fail","Elapsed":0.5`),
		`{"Action":"fail","Package":"example.com/ci/a","Elapsed":1}`)
	assert.Equal(t, []Result{{Name: "example.com/ci/a.TestA", Status: Failed, Runs: 1, Line: 3, Message: "a_test.go:6: seven"}}, rep.Results)
	assert.False(t, rep.PassedUnlisted)
}

// A test run again: in a later run that passed it is flaky, in the same
// package's (-count) failed.
func TestGoRunAgain(t *testing.T) {
	failing := []string{"=== RUN   TestA", "    a_test.go:1: want x", "--- FAIL: TestA (0.00s)", "FAIL", "FAIL\texample.com/ci/a\t0.1s"}
	passing := []string{"=== RUN   TestA", "--- PASS: TestA (0.03s)", "PASS", "ok  \texample.com/ci/a\t0.1s"}
	rep := goReport(t, append(failing, passing...)...)
	assert.Equal(t, []Result{{Name: "example.com/ci/a.TestA", Status: Flaky, Runs: 2, DurationMS: 30, Line: 2, Message: "a_test.go:1: want x"}}, rep.Results)
	rep = goReport(t, append(passing, failing...)...)
	assert.Equal(t, Failed, rep.Results[0].Status)
	assert.Equal(t, 6, rep.Results[0].Line)

	rep = goReport(t, append(failing[:3:3], passing[0], passing[1], failing[4])...)
	assert.Equal(t, Failed, rep.Results[0].Status)
	assert.Equal(t, 2, rep.Results[0].Runs)

	// the short form does not tell whether the second run ran it
	rep = goReport(t, append(failing, "ok  \texample.com/ci/a\t0.1s")...)
	assert.Equal(t, Failed, rep.Results[0].Status)
}

// A package that failed whole, not built or by its TestMain, passed in a run
// after: flaky, as a test is, whatever form the run has.
func TestGoPackageRunAgain(t *testing.T) {
	built := []string{"# example.com/ci/a", "a.go:1:2: undefined: x", "FAIL\texample.com/ci/a [build failed]"}
	setUp := []string{"no server", "FAIL\texample.com/ci/a\t0.1s"}
	event := func(s string) string { return `{"Package":"example.com/ci/a",` + s + `}` }
	for _, failed := range [][]string{built, setUp} {
		for name, again := range map[string][]string{
			"short": {"ok  \texample.com/ci/a\t0.1s"},
			"-v":    {"=== RUN   TestA", "--- PASS: TestA (0.03s)", "PASS", "ok  \texample.com/ci/a\t0.1s"},
			"-json": {event(`"Action":"run","Test":"TestA"`), event(`"Action":"pass","Test":"TestA"`), event(`"Action":"pass"`)},
		} {
			got := byName(goReport(t, slices.Concat(failed, again)...))["example.com/ci/a"]
			assert.Equal(t, Flaky, got.Status, name)
			assert.Equal(t, 2, got.Runs, name)
			assert.NotEmpty(t, got.Message, name)
		}
		got := byName(goReport(t, slices.Concat(failed, []string{"ok  \texample.com/ci/a\t0.1s"}, failed)...))["example.com/ci/a"]
		assert.Equal(t, Failed, got.Status, "failed at last")
	}
}

// A package not built for one it needs is told with that one's error only
// if it can be no other's.
func TestGoBuildOfADependency(t *testing.T) {
	own := []string{"# example.com/ci/b", "b.go:1:2: undefined: y"}
	dep := []string{"# example.com/ci/dep", "dep.go:1:2: undefined: x"}
	other := []string{"# example.com/ci/dep2", "dep2.go:1:2: undefined: z"}
	a, b := "FAIL\texample.com/ci/a [build failed]", "FAIL\texample.com/ci/b [build failed]"
	message := func(lines ...[]string) Result {
		return byName(goReport(t, slices.Concat(lines...)...))["example.com/ci/a"]
	}

	assert.Equal(t, "build failed: dep.go:1:2: undefined: x", message(dep, []string{a}).Message)
	assert.Equal(t, "build failed: dep.go:1:2: undefined: x", message(own, dep, []string{b, a}).Message, "b's is its own")
	got := message(own, dep, []string{a, b})
	assert.Equal(t, "build failed", got.Message, "of b or of dep: not known yet")
	assert.Equal(t, 5, got.Line, "at the package's line")
	assert.Equal(t, "build failed", message(dep, other, []string{a}).Message)
	assert.Equal(t, "build failed", message(own, []string{b, a}).Message, "b's alone")
}

// A panic is of the test that ran, not of the one that failed before it.
func TestGoPanicAfterAnotherFailed(t *testing.T) {
	trace := []string{"panic: boom", "", "goroutine 7 [running]:", "example.com/ci/a.helper(0x1)", "\t/src/a.go:9 +0x1", "exit status 2", "FAIL\texample.com/ci/a\t0.1s"}
	for name, second := range map[string][]string{
		"run":  {"=== RUN   TestB"},
		"cont": {"=== CONT  TestB"},
		"name": {"=== NAME  TestB"},
	} {
		got := byName(goReport(t, slices.Concat([]string{"=== RUN   TestA", "--- FAIL: TestA (0.00s)"}, second, trace)...))
		assert.Equal(t, "panic: boom", got["example.com/ci/a.TestB"].Message, name)
		assert.Empty(t, got["example.com/ci/a.TestA"].Message, name)
	}
	// as go test prints it: the test that failed by the panic, then the panic
	got := byName(goReport(t, slices.Concat([]string{"=== RUN   TestB", "--- FAIL: TestB (0.00s)"}, trace)...))
	assert.Equal(t, "panic: boom", got["example.com/ci/a.TestB"].Message)

	// one outside of the tests is of the package, not of a test TestMain
	got = byName(goReport(t, "panic: no server", "", "goroutine 1 [running]:", "example.com/ci/a.TestMain(0x1)", "FAIL\texample.com/ci/a\t0.1s"))
	assert.Equal(t, "panic: no server", got["example.com/ci/a"].Message)
	assert.Len(t, got, 1)
}

// A package that failed whole ran no test the log lists: with no list in
// the log, more may have run.
func TestGoPackageFailedWhole(t *testing.T) {
	whole := []string{"no server", "FAIL\texample.com/ci/a\t0.1s"}
	assert.True(t, goReport(t, whole...).PassedUnlisted)
	listed := []string{"=== RUN   TestB", "--- PASS: TestB (0.00s)", "PASS", "ok  \texample.com/ci/b\t0.1s"}
	assert.False(t, goReport(t, slices.Concat(whole, listed)...).PassedUnlisted, "-v lists the others")
	assert.False(t, goReport(t, "FAIL\texample.com/ci/a [build failed]").PassedUnlisted, "no test ran")
}

// Lines that tell of a failure and are none: quoted by a message, by a
// command, or of a package that passed.
func TestGoQuoted(t *testing.T) {
	rep := goReport(t,
		"--- FAIL: TestParser (0.00s)",
		"    p_test.go:3: ",
		"        \tError:      \tNot equal: ",
		"        \t            \t--- FAIL: TestIn (0.00s)",
		"        \t            \t    --- FAIL: TestIn/x (0.00s)",
		"FAIL\texample.com/ci/a\t0.1s")
	require.Len(t, rep.Results, 1)
	assert.Equal(t, "example.com/ci/a.TestParser", rep.Results[0].Name)

	rep = goReport(t, "--- FAIL: TestPrinted (0.00s)", "ok  \texample.com/ci/a\t0.1s")
	assert.Empty(t, rep.Results)

	assert.Empty(t, read(strings.Join([]string{
		`echo "--- FAIL: TestA (0.00s)"`,
		"--- FAIL: the build (0.00s)",
		"--- FAIL: TestA",
		"   --- FAIL: TestA (0.00s)",
		"--- a/server/a.go (1)",
		"FAIL\tsome text",
		"FAIL\t",
		"# a comment of a script",
		"=== RUN",
		"=== FAIL: TestA (0.00s)",
		"panic: at the disco",
		"goroutine 1 [running]:",
		"main.TestRun(0x1)",
		"PASS",
	}, "\n")))
}

// A panic that was only printed, or recovered, is not why a test after it
// failed.
func TestGoPanicPrinted(t *testing.T) {
	rep := goReport(t,
		"panic: recovered", "goroutine 7 [running]:", "example.com/ci/a.TestOther(0x1)",
		"--- FAIL: TestA (0.00s)", "    a_test.go:1: want x", "FAIL\texample.com/ci/a\t0.1s")
	require.Len(t, rep.Results, 1)
	assert.Equal(t, "a_test.go:1: want x", rep.Results[0].Message)
}

// A deadlock stops the tests with no result of the one that ran.
func TestGoDeadlock(t *testing.T) {
	rep := goReport(t,
		"fatal error: all goroutines are asleep - deadlock!", "",
		"goroutine 1 [chan receive]:", "testing.(*T).Run(0x1, {0x2, 0x3}, 0x4)", "\t/usr/local/go/src/testing/testing.go:2109 +0x4e5", "",
		"goroutine 7 [chan receive]:", "example.com/ci/a.TestWait.func2.1(0x1)", "\t/src/a_test.go:9 +0x1",
		"FAIL\texample.com/ci/a\t0.1s")
	assert.Equal(t, []Result{{
		Name: "example.com/ci/a.TestWait", Status: Failed, Runs: 1, Line: 1,
		Message: "fatal error: all goroutines are asleep - deadlock!",
	}}, rep.Results)
}

// A log that ends before the line of the package, as of a step killed, and
// a test binary run by itself.
func TestGoNoPackage(t *testing.T) {
	r := NewReader()
	for i, l := range []string{"=== RUN   TestA", "--- PASS: TestA (0.00s)", "=== RUN   TestB", "--- FAIL: TestB (0.00s)", "=== RUN   TestC"} {
		r.Line(i+1, []byte(l))
	}
	for range 2 { // the same, asked again
		reports := r.Reports()
		require.Len(t, reports, 1)
		assert.Equal(t, []Result{
			{Name: "TestA", Status: Passed, Runs: 1, Line: 2},
			{Name: "TestB", Status: Failed, Runs: 1, Line: 4},
		}, reports[0].Results)
	}
}

// Long names are cut, subtests still told apart; odd bytes kept valid.
func TestGoNames(t *testing.T) {
	long := strings.Repeat("ж", 200)
	rep := goReport(t,
		"--- FAIL: TestA (0.00s)",
		"    --- FAIL: TestA/"+long+"1 (0.00s)",
		"    --- FAIL: TestA/"+long+"2 (0.00s)",
		"        a_test.go:1: want "+long+"\xff\x00",
		"FAIL\texample.com/ci/a\t0.1s")
	require.Len(t, rep.Results, 2)
	assert.NotEqual(t, rep.Results[0].Name, rep.Results[1].Name)
	for _, r := range rep.Results {
		assert.LessOrEqual(t, len(r.Name), MaxName)
		assert.LessOrEqual(t, len(r.Message), MaxMessage)
		assert.True(t, strings.HasPrefix(r.Name, "example.com/ci/a.TestA/жж"), r.Name)
	}
}

// A failure after more tests than are kept is kept.
func TestGoMaxResults(t *testing.T) {
	r := NewReader()
	n := 0
	line := func(format string, args ...any) {
		n++
		r.Line(n, fmt.Appendf(nil, format, args...))
	}
	for i := range MaxResults + 2 {
		line("--- PASS: Test%d (0.00s)", i)
	}
	line("--- FAIL: TestLast (0.00s)")
	line("FAIL\texample.com/ci/a\t0.1s")
	rep := r.Reports()[0]
	assert.True(t, rep.Truncated)
	assert.LessOrEqual(t, len(rep.Results), MaxResults)
	assert.Equal(t, 1, rep.Count().Failed)
}

// A log of a million lines holds no more than its tests.
func TestGoMemory(t *testing.T) {
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	r := NewReader()
	before := heap()
	r.Line(1, []byte("=== RUN   TestA"))
	log := []byte("    a_test.go:12: " + strings.Repeat("got ", 500))
	for i := range 1_000_000 {
		switch i % 4 {
		case 0:
			r.Line(i, log)
		case 1:
			r.Line(i, []byte("# example.com/ci/a"))
		case 2:
			r.Line(i, fmt.Appendf(nil, "panic: %d", i))
		case 3:
			r.Line(i, []byte("=== CONT  TestA"))
		}
	}
	after := heap()
	assert.Less(t, int64(after)-int64(before), int64(4<<20))
	runtime.KeepAlive(r)
}

// benchNoise are lines of a log without tests, one of them of JSON.
var benchNoise = [][]byte{
	[]byte("[ 42%] Building CXX object storage/innobase/CMakeFiles/innobase.dir/btr/btr0btr.cc.o"),
	[]byte(`{"level":"info","time":"2026-12-22T17:24:44Z","message":"backfill: a day is done"}`),
	[]byte("\tat com.example.Server.run(Server.java:12)"),
	[]byte("added 120 packages in 3s (24 of them new)"),
}

func benchmarkNoise(b *testing.B, p Parser) {
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		p.Line(i, benchNoise[i%len(benchNoise)])
		i++
	}
}

// A line of a log without tests, by each parser.
func BenchmarkNoiseMTR(b *testing.B)    { benchmarkNoise(b, newMTR()) }
func BenchmarkNoiseGoTest(b *testing.B) { benchmarkNoise(b, newGoTest()) }

// A line of a log of results, by each parser.
func BenchmarkResultMTR(b *testing.B) {
	b.ReportAllocs()
	p := newMTR()
	line := []byte("columnstore/basic.mcol-5005              w3 [ pass ]   6411")
	for b.Loop() {
		p.Line(1, line)
	}
}

func BenchmarkResultGoTest(b *testing.B) {
	for name, line := range map[string]string{
		"text": "--- PASS: TestPipelineCheckoutBaseline (0.16s)",
		"json": `{"Time":"2026-12-22T17:24:44Z","Action":"output","Package":"example.com/ci/plain","Test":"TestFail","Output":"    a_test.go:5: want 3, got 4\n","OutputType":"error"}`,
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			p := newGoTest()
			for b.Loop() {
				p.Line(1, []byte(line))
			}
		})
	}
}
