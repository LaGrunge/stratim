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
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/testparse"
)

// earlyFailureLog is a ninja build that kept going after a compiler error
// near its start, for more lines than the tail has.
func earlyFailureLog() string {
	var log strings.Builder
	log.WriteString("[1/9000] Building CXX object a.o\n")
	log.WriteString("FAILED: obj/a.o\n")
	log.WriteString("c++ -c a.cc -o obj/a.o\n")
	log.WriteString("a.cc:12:3: error: 'foo' was not declared in this scope\n")
	for i := range TailLines + 2000 {
		fmt.Fprintf(&log, "[%d/9000] Building CXX object obj%d.o\n", i+3, i)
	}
	log.WriteString("ninja: build stopped: subcommand failed.\n")
	return log.String()
}

// The first cause is found before the end of the log the rules look at
// all of, of a store that reads only the lines asked for and of one that
// reads a log only whole.
func TestExplainFindsACauseBeforeTheTail(t *testing.T) {
	log := earlyFailureLog()
	total := strings.Count(log, "\n")
	for name, logs := range map[string]Logs{
		"lines": newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log)}),
		"whole": &wholeLogs{fakeLogs: newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log)})},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := New(logs, Options{}).Explain(t.Context(), failedStep(1))
			require.NoError(t, err)
			require.NotEmpty(t, r.Causes)
			first := r.Causes[0]
			assert.Equal(t, "ninja", first.Kind)
			assert.Equal(t, "ninja: a.o failed: a.cc:12: 'foo' was not declared in this scope", first.Title)
			assert.Equal(t, 4, first.Line, "a line before the last %d", TailLines)
			assert.Equal(t, total-TailLines+1, r.From)
			assert.True(t, r.Whole)
			assert.Equal(t, total, r.LineCount)
		})
	}
}

// What tells the rules a failure is none is kept as well: an MTR test that
// failed early and passed when it was run again much later did not fail.
func TestExplainHeadKeepsWhatClearsAFailure(t *testing.T) {
	var log strings.Builder
	log.WriteString("main.flaky                               w1 [ fail ]\n")
	log.WriteString("        Test ended at 2026-12-01 10:00:00\n")
	for i := range TailLines + 100 {
		fmt.Fprintf(&log, "main.t%d                                  w1 [ pass ]     12\n", i)
		if i == 50 {
			log.WriteString("main.flaky                               w1 [ retry-pass ]\n")
		}
	}
	log.WriteString("make: *** [Makefile:12: test] Error 1\n")
	r, err := New(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log.String())}), Options{}).
		Explain(t.Context(), failedStep(1))
	require.NoError(t, err)
	for _, c := range r.Causes {
		assert.NotEqual(t, "mtr", c.Kind, "the test passed on a retry: %s", c.Title)
	}
}

// The start of a log is not read for a step that did not fail.
func TestExplainReadsNoHeadOfAStepThatDidNotFail(t *testing.T) {
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, earlyFailureLog())})
	r, err := New(logs, Options{}).Explain(t.Context(), &model.Step{ID: 1, State: model.StatusSuccess})
	require.NoError(t, err)
	assert.Empty(t, r.Causes)
	assert.True(t, r.Whole)
	assert.EqualValues(t, 1, logs.streams.Load(), "only the tail")
	assert.EqualValues(t, TailLines, logs.read.Load())
}

// slowHead serves the end of a log at once and its start never.
type slowHead struct{ *fakeLogs }

func (s slowHead) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	if from == 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.fakeLogs.LogStreamFrom(ctx, step, from, fn)
}

// A log whose start cannot be read in time is explained from its end, and
// the result is kept PartialTTL: then it is found again.
func TestExplainOfAHeadTooSlow(t *testing.T) {
	logs := slowHead{newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, earlyFailureLog())})}
	now := time.Unix(1000, 0)
	x := New(logs, Options{Now: func() time.Time { return now }})
	explain := func() *Result {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		r, err := x.Explain(ctx, failedStep(1))
		require.NoError(t, err)
		return r
	}
	r := explain()
	assert.False(t, r.Whole)
	require.NotEmpty(t, r.Causes)
	assert.Equal(t, GenericKind, r.Causes[0].Kind, "the end says only that ninja stopped")
	assert.EqualValues(t, 1, logs.streams.Load())

	now = now.Add(PartialTTL - time.Second)
	assert.Same(t, r, explain(), "kept a while")
	assert.EqualValues(t, 1, logs.streams.Load())

	now = now.Add(time.Second)
	assert.NotSame(t, r, explain(), "then found again")
	assert.EqualValues(t, 2, logs.streams.Load())
}

// headThenSlow serves the lines of a log before line stall at once, then
// waits for its context.
type headThenSlow struct {
	*fakeLogs
	stall int
}

func (s headThenSlow) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	if from > 0 {
		return s.fakeLogs.LogStreamFrom(ctx, step, from, fn)
	}
	for _, e := range s.entriesOf(step.ID) {
		if e.Line == s.stall {
			<-ctx.Done()
			return ctx.Err()
		}
		if err := fn(e); err != nil {
			return err
		}
	}
	return nil
}

// Of a start read in part by the time, what was read is looked at.
func TestExplainOfAHeadReadInPart(t *testing.T) {
	logs := headThenSlow{newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, earlyFailureLog())}), 100}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	r, err := New(logs, Options{}).Explain(ctx, failedStep(1))
	require.NoError(t, err)
	assert.False(t, r.Whole)
	require.NotEmpty(t, r.Causes)
	assert.Equal(t, "ninja", r.Causes[0].Kind)
	assert.Equal(t, 4, r.Causes[0].Line)
}

// A log one line longer than its tail has its first line read before it.
func TestExplainOfAHeadOfOneLine(t *testing.T) {
	var log strings.Builder
	log.WriteString("a.cc:1:2: error: boom\n")
	for i := range TailLines {
		fmt.Fprintf(&log, "line %d\n", i)
	}
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log.String())})
	r, err := New(logs, Options{}).Explain(t.Context(), failedStep(1))
	require.NoError(t, err)
	assert.Equal(t, 2, r.From)
	assert.True(t, r.Whole)
	assert.Equal(t, "compile", r.Causes[0].Kind)
	assert.Equal(t, 1, r.Causes[0].Line)
	assert.EqualValues(t, TailLines+TailLines+1, logs.read.Load(), "the tail, then the log for its tests")
}

// Asked at once, a step is explained once.
func TestExplainAtOnceReadsOnce(t *testing.T) {
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, "a.cc:1:2: error: boom\n")})
	logs.delay = 50 * time.Millisecond
	x := New(logs, Options{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			r, err := x.Explain(t.Context(), &model.Step{ID: 1, State: model.StatusRunning, ExitCode: 1})
			assert.NoError(t, err)
			assert.Equal(t, "compile", r.Causes[0].Kind)
		})
	}
	wg.Wait()
	assert.Less(t, logs.streams.Load(), int32(4), "running: not kept, but shared")
}

// Of the start of a log, the first lines that look like causes are kept,
// with the lines around them, up to HeadLines lines.
func TestHeadKeepsTheFirstMarks(t *testing.T) {
	h := &head{}
	n := 0
	add := func(text string) {
		n++
		h.add(n, []byte(text))
	}
	for range 10 {
		add("noise")
	}
	add("a.cc:1:2: error: first")
	for range headAfter + 10 {
		add("noise")
	}
	require.Len(t, h.lines, headBefore+1+headAfter)
	assert.Equal(t, 6, h.lines[0].N, "%d lines before the mark", headBefore)
	assert.Equal(t, 11, h.lines[headBefore].N)

	for !h.full {
		add("b.cc:1:2: error: more")
	}
	assert.Len(t, h.lines, HeadLines)
	assert.Equal(t, 6, h.lines[0].N, "the first ones kept")
	add("c.cc:1:2: error: last")
	assert.Len(t, h.lines, HeadLines)

	big := &head{}
	for i := 1; !big.full; i++ {
		big.add(i, []byte("x.cc:1:2: error: "+strings.Repeat("y", 1000)))
	}
	assert.Less(t, len(big.lines), HeadLines, "full by its bytes first")
	assert.LessOrEqual(t, big.size, HeadBytes)

	for _, s := range []string{"panic: boom", "3: [  FAILED  ] A.B (1 ms)", "Segmentation fault", "CMake Error at x:1"} {
		assert.True(t, headMark(s), s)
	}
	for _, s := range []string{"[12/345] Building", "-- Looking for foo", "all fine"} {
		assert.False(t, headMark(s), s)
	}
}

// The rules find the first cause of the fixtures as well when it is before
// the end of the log they look at all of: each fixture followed by more
// lines than the tail has.
func TestFixturesBeforeTheTail(t *testing.T) {
	var filler strings.Builder
	for i := range TailLines + 1000 {
		fmt.Fprintf(&filler, "cleaning up %d\n", i)
	}
	paths := fixturePaths(t)
	right := 0
	for _, path := range paths {
		f := readFixture(t, path)
		x := New(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, f.log+"\n"+filler.String())}), Options{})
		r, err := x.Explain(t.Context(), f.step)
		require.NoError(t, err)
		require.NotEmpty(t, r.Causes)
		assert.True(t, r.Whole)
		if r.Causes[0].Kind == f.want {
			right++
		} else {
			t.Logf("%s: %s, want %s", f.name, r.Causes[0].Kind, f.want)
		}
	}
	t.Logf("the right first cause for %d of %d fixtures before the tail", right, len(paths))
	assert.GreaterOrEqual(t, float64(right)/float64(len(paths)), 0.95)
}

// filler are lines of no failure, more than the tail has.
func filler() string {
	var b strings.Builder
	for i := range TailLines + 1000 {
		fmt.Fprintf(&b, "ok step %d\n", i)
	}
	return b.String()
}

// What tells that a test of go test did not fail may be far from what looks
// like a cause: the cause is of the tests of the whole log, as the tests of
// the step are, of a store of either kind.
func TestExplainGoTestOfTheWholeLog(t *testing.T) {
	far := strings.Repeat("noise\n", 100)
	failed := "=== RUN   TestA\n    a_test.go:1: want 1, got 2\n--- FAIL: TestA (0.00s)\nFAIL\nFAIL\texample.com/ci/a\t0.1s\n"
	for _, tc := range []struct{ name, log, title string }{
		{
			"passed when run again",
			failed + far + "=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\nok  \texample.com/ci/a\t0.1s\n" + far +
				"=== RUN   TestB\n    b_test.go:7: want 3\n--- FAIL: TestB (0.00s)\nFAIL\nFAIL\texample.com/ci/b\t0.1s\n",
			"go test: b.TestB failed: b_test.go:7: want 3",
		},
		{
			"quoted by a package that passed",
			"--- FAIL: TestInner (0.00s)\n" + far + "ok  \texample.com/ci/a\t0.1s\n" + far +
				"--- FAIL: TestB (0.00s)\n    b_test.go:7: want 3\nFAIL\nFAIL\texample.com/ci/b\t0.1s\n",
			"go test: b.TestB failed: b_test.go:7: want 3",
		},
		{
			"its end far from the exit of another package",
			"a.cc:1:2: error: quoted\n=== RUN   TestA\n" + far + "--- PASS: TestA (0.00s)\nPASS\nok  \texample.com/ci/a\t0.1s\n" + far +
				"=== RUN   TestB\ndisk is full\nFAIL\texample.com/ci/b\t0.1s\n",
			"go test: b.TestB failed: the tests ended before it did: disk is full",
		},
		{
			"more marks than are kept before it",
			strings.Repeat("a.cc:1:2: error: quoted\n", HeadLines+10) + failed,
			"go test: a.TestA failed: a_test.go:1: want 1, got 2",
		},
	} {
		for kind, logs := range map[string]Logs{
			"lines": newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, tc.log+filler())}),
			"whole": &wholeLogs{fakeLogs: newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, tc.log+filler())})},
		} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				r, err := New(logs, Options{}).Explain(t.Context(), failedStep(1))
				require.NoError(t, err)
				require.NotEmpty(t, r.Causes)
				assert.Equal(t, "gotest", r.Causes[0].Kind)
				assert.Equal(t, tc.title, r.Causes[0].Title)
				assert.Equal(t, High, r.Causes[0].Confidence)
				assert.NotEmpty(t, r.Causes[0].Excerpt)
			})
		}
	}
}

// An MTR test that passed on a retry the lines looked at lack: more marks
// than are kept are before it.
func TestExplainMTRRetryOfTheWholeLog(t *testing.T) {
	log := "main.flaky                               w1 [ fail ]\n" +
		strings.Repeat("a.cc:1:2: error: quoted\n", HeadLines+10) +
		"main.flaky                               w1 [ retry-pass ]     12\nmain.flaky                               w1 [ pass ]     12\n"
	r, err := New(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log+filler())}), Options{}).Explain(t.Context(), failedStep(1))
	require.NoError(t, err)
	for _, c := range r.Causes {
		assert.NotEqual(t, "mtr", c.Kind, c.Title)
	}
}

// A test a run of MTR lists as failing is the cause, though a later run with
// other flags passed it, on a retry too.
func TestExplainMTRFailedThenPassedInALaterRun(t *testing.T) {
	for name, later := range map[string]string{
		"passed":   "main.a                                   w1 [ pass ]     12\n",
		"on retry": "main.a                                   w1 [ fail ]\nmain.a                                   w1 [ retry-pass ]     12\n",
	} {
		t.Run(name, func(t *testing.T) {
			log := "./mtr --suite=main\nmain.a                                   w1 [ fail ]\nmysqltest: At line 3: query failed\n" +
				"main.a                                   w1 [ retry-fail ]\nCompleted: Failed 2/2 tests, 0.00% were successful.\n\n" +
				"Failing test(s): main.a\n./mtr --suite=main --ps-protocol\n" + later + "Completed: All 1 tests were successful.\n"
			r, err := New(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log)}), Options{}).Explain(t.Context(), failedStep(1))
			require.NoError(t, err)
			assert.Equal(t, "mtr", r.Causes[0].Kind)
			assert.Equal(t, 2, r.Causes[0].Line)
			assert.Equal(t, High, r.Causes[0].Confidence)
		})
	}
}

// The excerpt has the assertion, whatever a helper logged before it from
// the same place, and far from the result too.
func TestExplainGoTestExcerpt(t *testing.T) {
	for _, helpers := range []int{20, 100} {
		log := "--- FAIL: TestA (0.00s)\n" + strings.Repeat("    a_test.go:5: logged\n", helpers) +
			"    a_test.go:5: \n        \tError Trace:\ta_test.go:5\n        \tError:      \tShould be true\nFAIL\nFAIL\texample.com/ci/a\t0.1s\n"
		r, err := New(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log+filler())}), Options{}).Explain(t.Context(), failedStep(1))
		require.NoError(t, err)
		excerpt := r.Causes[0].Excerpt
		require.Greater(t, len(excerpt), 1)
		assert.Equal(t, 1, excerpt[0].N)
		assert.Equal(t, helpers+2, excerpt[1].N, "the message, after the result")
		var text strings.Builder
		for _, l := range excerpt {
			text.WriteString(l.Text)
		}
		assert.Contains(t, text.String(), "Should be true")
	}
}

// Of a log not read through in time the lines looked at tell the test, less
// surely.
func TestExplainGoTestOfALogReadInPart(t *testing.T) {
	log := "--- FAIL: TestA (0.00s)\n    a_test.go:5: want 1\nFAIL\nFAIL\texample.com/ci/a\t0.1s\n" + filler()
	synctest.Test(t, func(t *testing.T) {
		logs := headThenSlow{newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log)}), 100}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		r, err := New(logs, Options{}).Explain(ctx, failedStep(1))
		require.NoError(t, err)
		assert.False(t, r.Whole)
		assert.Equal(t, "gotest", r.Causes[0].Kind)
		assert.Equal(t, Medium, r.Causes[0].Confidence)
	})
}

// keptTests is a store of the tests of steps.
type keptTests struct {
	tests   []*model.StepTests
	results []*model.TestResult
	err     error
}

func (k keptTests) StepTestsOfStep(int64) ([]*model.StepTests, error) { return k.tests, k.err }

func (k keptTests) TestResultsFind([]int64, []model.TestStatus, bool, int) ([]*model.TestResult, error) {
	return k.results, nil
}

// Of a log not read through in time, the tests the store has of the step
// tell the cause, of a line that was not reached too.
func TestExplainKeptTestsOfALogReadInPart(t *testing.T) {
	log := "--- FAIL: TestA (0.00s)\n    a_test.go:5: want 1\nFAIL\nFAIL\texample.com/ci/a\t0.1s\n" + filler()
	explained := func(kept keptTests) (c Cause) {
		synctest.Test(t, func(t *testing.T) {
			logs := headThenSlow{newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log)}), 100}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			r, err := New(logs, Options{Tests: kept}).Explain(ctx, failedStep(1))
			require.NoError(t, err)
			assert.False(t, r.Whole)
			c = r.Causes[0]
		})
		return c
	}
	read := []*model.StepTests{{StepID: 1, Framework: testparse.GoTest}}

	c := explained(keptTests{tests: read, results: []*model.TestResult{
		{Name: "example.com/ci/a.TestA", Status: model.TestFlaky, Line: 1, Runs: 2, Framework: testparse.GoTest},
		{Name: "main.a", Status: model.TestFailed, Line: 90, Framework: "mtr"},
		{Name: "example.com/ci/b.TestB", Status: model.TestFailed, Line: 150, Message: "b_test.go:7: want 2", Framework: testparse.GoTest},
	}})
	assert.Equal(t, testparse.GoTest, c.Kind)
	assert.Equal(t, High, c.Confidence)
	assert.Contains(t, c.Title, "TestB failed: b_test.go:7: want 2")
	assert.Equal(t, 150, c.Line)
	assert.Empty(t, c.Excerpt, "the line was not read")

	assert.NotEqual(t, testparse.GoTest, explained(keptTests{tests: read}).Kind, "read, and none failed")
	for _, kept := range []keptTests{{}, {err: errors.New("away")}} {
		c = explained(kept)
		assert.Contains(t, c.Title, "TestA")
		assert.Equal(t, Medium, c.Confidence)
	}
}

// A test a line tells failed that the report does not have is no cause, unless
// the report may lack some.
func TestGTestNotInReport(t *testing.T) {
	in := func(rep *testparse.Report, read bool) *Input {
		return &Input{
			Lines: []Line{{N: 5, Text: "[  FAILED  ] Other.Test (3 ms)"}}, ExitCode: 1, TestsRead: read, Tests: []*testparse.Report{rep},
		}
	}
	kind := func(in *Input) string {
		causes, err := Analyze(t.Context(), in)
		require.NoError(t, err)
		return causes[0].Kind
	}
	assert.NotEqual(t, testparse.GTest, kind(in(&testparse.Report{Framework: testparse.GTest}, true)))
	assert.Equal(t, testparse.GTest, kind(in(&testparse.Report{Framework: testparse.GTest, Truncated: true}, true)))
	assert.Equal(t, testparse.GTest, kind(in(&testparse.Report{Framework: testparse.GTest}, false)))
}

func TestKeptTestsTruncated(t *testing.T) {
	truncated := func(st *model.StepTests, results int) bool {
		kept := keptTests{tests: []*model.StepTests{st}, results: make([]*model.TestResult, results)}
		for i := range kept.results {
			kept.results[i] = &model.TestResult{Framework: st.Framework, Status: model.TestFailed}
		}
		in := &Input{}
		New(newFakeLogs(nil), Options{Tests: kept}).keptTests(failedStep(1), in)
		return in.Tests[0].Truncated
	}
	assert.False(t, truncated(&model.StepTests{Framework: testparse.GTest}, 3))
	assert.True(t, truncated(&model.StepTests{Framework: testparse.GTest, Truncated: true}, 3))
	assert.True(t, truncated(&model.StepTests{Framework: testparse.GTest}, maxKeptResults))
}
