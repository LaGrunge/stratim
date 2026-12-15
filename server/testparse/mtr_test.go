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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// read feeds the lines, numbered from 1, to a Reader.
func read(log string) []*Report {
	r := NewReader()
	for i, line := range strings.Split(log, "\n") {
		r.Line(i+1, []byte(line))
	}
	return r.Reports()
}

func byName(rep *Report) map[string]Result {
	m := make(map[string]Result, len(rep.Results))
	for _, res := range rep.Results {
		m[res.Name] = res
	}
	return m
}

// A synthetic run of the MariaDB test runner, with several workers.
const mtrRun = `Logging: ./mariadb-test-run.pl --parallel=4 --force
==============================================================================
TEST                                  WORKER RESULT   TIME (ms) or COMMENT
--------------------------------------------------------------------------
main.alter_table                         w1 [ pass ]   1203
main.xa 'innodb'                         w3 [ fail ]
        Test ended at 2026-12-01 10:00:00

CURRENT_TEST: main.xa
mysqltest: At line 12: query 'XA COMMIT 'x'' failed: ER_XAER_NOTA (1397): XAER_NOTA: Unknown XID

 - saving '/dev/shm/var/3/log/main.xa-innodb/' to '/dev/shm/var/log/main.xa-innodb/'
main.flush_logs                          w2 [ fail ]  timeout after 900 seconds
main.flush_logs                          w2 [ retry-pass ]    215
main.xa 'innodb'                         w3 [ retry-fail ]
main.xa 'myisam'                         w1 [ pass ]    412
main.sp-big                              w4 [ skipped ]  Need --big-test
main.innodb_bug1                         w4 [ disabled ]  BUG#1 2026-01-01 someone
--------------------------------------------------------------------------
The servers were restarted 3 times
Spent 1.830 of 5 seconds executing testcases

Failed 1/5 tests, 80.00% were successful.

Failing test(s): main.xa
`

func TestMTRRun(t *testing.T) {
	reports := read(mtrRun)
	require.Len(t, reports, 1)
	rep := reports[0]
	assert.Equal(t, "mtr", rep.Framework)
	assert.False(t, rep.Truncated)
	names := make([]string, 0, len(rep.Results))
	for _, res := range rep.Results {
		names = append(names, res.Name)
	}
	assert.Equal(t, []string{
		"main.alter_table", "main.xa 'innodb'", "main.flush_logs", "main.xa 'myisam'", "main.sp-big", "main.innodb_bug1",
	}, names, "in the order of their first result")

	got := byName(rep)
	assert.Equal(t, Result{Name: "main.alter_table", Status: Passed, Runs: 1, DurationMS: 1203, Line: 5}, got["main.alter_table"])
	assert.Equal(t, Result{
		Name: "main.xa 'innodb'", Status: Failed, Runs: 2, Line: 6,
		Message: "At line 12: query 'XA COMMIT 'x'' failed: ER_XAER_NOTA (1397): XAER_NOTA: Unknown XID",
	}, got["main.xa 'innodb'"])
	assert.Equal(t, Result{
		Name: "main.flush_logs", Status: Flaky, Runs: 2, DurationMS: 215, Line: 13, Message: "timeout after 900 seconds",
	}, got["main.flush_logs"])
	assert.Equal(t, Passed, got["main.xa 'myisam'"].Status, "a combination is a test of its own")
	assert.Equal(t, Result{Name: "main.sp-big", Status: Skipped, Line: 17, Message: "Need --big-test"}, got["main.sp-big"])
	assert.Equal(t, Result{Name: "main.innodb_bug1", Status: Disabled, Line: 18, Message: "BUG#1 2026-01-01 someone"},
		got["main.innodb_bug1"])

	assert.Equal(t, Counts{Total: 6, Passed: 2, Failed: 1, Flaky: 1, Skipped: 1, Disabled: 1, DurationMS: 1203 + 215 + 412},
		rep.Count())
}

// One worker prints no worker column; suites may have a directory.
func TestMTROneWorker(t *testing.T) {
	reports := read(strings.Join([]string{
		"engine/basic.t-1                         [ pass ]   1365",
		"engine/bugfixes.EN-5776-GROUP-BY-HAVING [ pass ]  11562",
		"engine/basic.t-3       [ skipped ]  Compatible only with server < 11.2",
		"Completed: All 3 tests were successful.",
	}, "\n"))
	require.Len(t, reports, 1)
	got := byName(reports[0])
	assert.Equal(t, int64(11562), got["engine/bugfixes.EN-5776-GROUP-BY-HAVING"].DurationMS)
	assert.Equal(t, Skipped, got["engine/basic.t-3"].Status)
	assert.Equal(t, "Compatible only with server < 11.2", got["engine/basic.t-3"].Message)
}

// The message of a failure is looked for only until the next result, and
// within a few lines.
func TestMTRMessageNotTakenFromAnother(t *testing.T) {
	reports := read(strings.Join([]string{
		"main.a                                   w1 [ fail ]",
		"main.b                                   w2 [ pass ]     10",
		"mysqltest: At line 1: of another test",
	}, "\n"))
	assert.Empty(t, byName(reports[0])["main.a"].Message)

	lines := []string{"main.c                                   w1 [ fail ]"}
	for range mtrMessageWithin + 1 {
		lines = append(lines, "noise")
	}
	lines = append(lines, "mysqltest: too far")
	assert.Empty(t, byName(read(strings.Join(lines, "\n"))[0])["main.c"].Message)
}

// A test run again by a later run of the runner, in the same log, ends as
// its last run tells, a failure before made flaky.
func TestMTRTwoRuns(t *testing.T) {
	reports := read(strings.Join([]string{
		"main.a                                   w1 [ fail ]  crashed",
		"Failing test(s): main.a",
		"Logging: ./mtr main.a",
		"main.a                                   w1 [ pass ]     30",
		"main.b                                   w1 [ pass ]     40",
		"main.b                                   w1 [ skipped ]  later",
	}, "\n"))
	got := byName(reports[0])
	assert.Equal(t, Flaky, got["main.a"].Status)
	assert.Equal(t, 1, got["main.a"].Line, "the line of its first failure")
	assert.Equal(t, Passed, got["main.b"].Status, "a test that ran is not skipped")
}

// Lines like results that are not: no report.
func TestMTRNotResults(t *testing.T) {
	assert.Empty(t, read(strings.Join([]string{
		"[ pass ]",
		"echo '[ fail ]'",
		"some text [ pass ] in a sentence",
		"Completed: All 0 tests were successful.",
		"go: downloading example.com/x v1.0.0 [ skipped ]",
	}, "\n")))
}

// Odd bytes are kept valid and short.
func TestMTRClipped(t *testing.T) {
	long := strings.Repeat("ж", 200)
	reports := read("main.a                                   w1 [ skipped ]  " + long + "\xff")
	res := reports[0].Results[0]
	assert.LessOrEqual(t, len(res.Message), MaxMessage)
	assert.True(t, strings.HasPrefix(long, res.Message))
}

func TestMTRMaxResults(t *testing.T) {
	r := NewReader()
	for i := range MaxResults + 2 {
		r.Line(i+1, fmt.Appendf(nil, "main.t%d w1 [ pass ] 1", i))
	}
	rep := r.Reports()[0]
	assert.Len(t, rep.Results, MaxResults)
	assert.True(t, rep.Truncated)
}

func BenchmarkMTRLines(b *testing.B) {
	lines := strings.Split(mtrRun, "\n")
	noise := []byte("[ 42%] Building CXX object storage/innobase/CMakeFiles/innobase.dir/btr/btr0btr.cc.o")
	b.ReportAllocs()
	for b.Loop() {
		r := NewReader()
		for i := range 1000 {
			r.Line(i, noise)
		}
		for i, l := range lines {
			r.Line(1000+i, []byte(l))
		}
		_ = r.Reports()
	}
}

// Lines of --timestamp, of --repeat and of experimental tests.
func TestMTRForms(t *testing.T) {
	reps := read(`261215 10:00:00 main.a 'innodb'     w1 [ pass ]   10
261215 10:00:01 +3.25 main.b             w2 [ fail ]  timeout after 900 seconds
main.c                                   w1 [ 1 pass ]   5
main.c                                   w1 [ 2 fail ]
main.d                                   w2 [ exp-fail ]  bug 123
main.e                                   w2 [ retry-exp-fail ]
main.f                                   w3 [ 1 pass ]   7
main.f                                   w3 [ 2 pass ]   8`)
	require.Len(t, reps, 1)
	got := byName(reps[0])
	assert.Equal(t, Passed, got["main.a 'innodb'"].Status)
	assert.Equal(t, Failed, got["main.b"].Status)
	assert.Equal(t, "timeout after 900 seconds", got["main.b"].Message)
	assert.Equal(t, Failed, got["main.c"].Status, "failed in a run of --repeat")
	assert.Equal(t, 2, got["main.c"].Runs)
	assert.Equal(t, Skipped, got["main.d"].Status)
	assert.Equal(t, "failed, experimental bug 123", got["main.d"].Message)
	assert.Equal(t, Skipped, got["main.e"].Status)
	assert.Equal(t, Passed, got["main.f"].Status)
	assert.Equal(t, 2, got["main.f"].Runs)
	assert.Equal(t, 6, reps[0].Count().Total)
}

// Postgres refuses NUL in text: none is kept.
func TestMTRNoNUL(t *testing.T) {
	reps := read("main.a   [ fail ]  bad\x00byte")
	require.Len(t, reps, 1)
	assert.Equal(t, "badbyte", reps[0].Results[0].Message)
}
