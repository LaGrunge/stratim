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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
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
			assert.Equal(t, total, r.Lines)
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
// the result is not kept: it is found again when asked again.
func TestExplainOfAHeadTooSlow(t *testing.T) {
	logs := slowHead{newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, earlyFailureLog())})}
	x := New(logs, Options{})
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		r, err := x.Explain(ctx, failedStep(1))
		cancel()
		require.NoError(t, err)
		assert.False(t, r.Whole)
		require.NotEmpty(t, r.Causes)
		assert.Equal(t, GenericKind, r.Causes[0].Kind, "the end says only that ninja stopped")
	}
	assert.EqualValues(t, 2, logs.streams.Load(), "the tail read twice: the result is not kept")
}

// Of the start of a log, the first lines that look like causes are kept,
// with the lines around them, up to HeadLines lines.
func TestHeadKeepsTheFirstMarks(t *testing.T) {
	h := &head{}
	n := 0
	add := func(text string) {
		n++
		h.add(Line{N: n, Text: text})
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
