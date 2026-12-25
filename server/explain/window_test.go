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
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

func numbers(w *Window) []int {
	out := []int{}
	for _, l := range w.Lines {
		out = append(out, l.N)
	}
	return out
}

// A window reads only its lines: from where it starts to one past its end.
func TestWindowReadsOnlyItsLines(t *testing.T) {
	var log strings.Builder
	for i := range 10000 {
		fmt.Fprintf(&log, "line %d\n", i+1)
	}
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log.String())})
	w := NewWindows(logs, nil)

	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 5000, Lines: 10})
	require.NoError(t, err)
	assert.Equal(t, []int{5000, 5001, 5002, 5003, 5004, 5005, 5006, 5007, 5008, 5009}, numbers(got))
	assert.Equal(t, 5010, got.NextFrom)
	assert.EqualValues(t, 11, logs.read.Load(), "the window and the line after it")

	logs.read.Store(0)
	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: -3, Lines: 10})
	require.NoError(t, err)
	assert.Equal(t, []int{9998, 9999, 10000}, numbers(got))
	assert.Zero(t, got.NextFrom)
	assert.EqualValues(t, 3, logs.read.Load(), "from the end, only the end")
}

func TestWindowGrepIgnoringTheCase(t *testing.T) {
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, "ÄRGER: one\nfine\närger: two\nERROR\n\xff Ärger")})
	w := NewWindows(logs, nil)
	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Grep: "äRGER", IgnoreCase: true})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 3, 5}, numbers(got), "case folded beyond ASCII, an invalid byte kept")
	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Grep: "ÄRGER"})
	require.NoError(t, err)
	assert.Equal(t, []int{1}, numbers(got))
}

// Grepping ignoring the case reuses its buffers: it allocates per line kept,
// not per line read.
func TestWindowGrepAllocatesPerLineKept(t *testing.T) {
	var log strings.Builder
	for range 2000 {
		log.WriteString("Some line Of A Log\n")
	}
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log.String())})
	w := NewWindows(logs, nil)
	allocs := testing.AllocsPerRun(5, func() {
		_, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Grep: "nothing", IgnoreCase: true})
		require.NoError(t, err)
	})
	assert.Less(t, allocs, 100.0)
}

// deletingLogs is a log store that only deletes.
type deletingLogs struct {
	service_log.Service
	deleted []int64
}

func (d *deletingLogs) LogDelete(_ context.Context, step *model.Step) error {
	d.deleted = append(d.deleted, step.ID)
	return nil
}

func TestForgetDeleted(t *testing.T) {
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, "a.cc:1:2: error: boom\n")})
	x := New(logs, Options{})
	_, err := x.Explain(t.Context(), failedStep(1))
	require.NoError(t, err)

	store, kept, told := &deletingLogs{}, &keptLines{}, &toldLines{}
	require.NoError(t, ForgetDeleted(store, x, kept, told).LogDelete(t.Context(), &model.Step{ID: 1}))
	assert.Equal(t, []int64{1}, store.deleted)
	_, cached := x.cache.byID[1]
	assert.False(t, cached, "the result of a deleted log is dropped")
	assert.Equal(t, []int64{1}, kept.forgotten)
	assert.Equal(t, []int64{1}, told.dropped)

	// its lines not cleared, the log stays, to be deleted again
	kept.err = errors.New("away")
	require.ErrorIs(t, ForgetDeleted(store, x, kept, told).LogDelete(t.Context(), &model.Step{ID: 2}), kept.err)
	assert.Equal(t, []int64{1}, store.deleted)
	assert.Equal(t, []int64{1, 2}, told.dropped, "nobody is told of its lines all the same")
}

// toldLines are the lines of the events told.
type toldLines struct{ dropped []int64 }

func (d *toldLines) DropExcerpts(stepID int64, _ int) { d.dropped = append(d.dropped, stepID) }

// keptLines are the lines kept beside the logs.
type keptLines struct {
	forgotten []int64
	err       error
}

func (k *keptLines) StepLogForget(_ context.Context, step *model.Step) error {
	k.forgotten = append(k.forgotten, step.ID)
	return k.err
}

// numbered is a log of n lines "line i", each at second i.
func numbered(n int) []*model.LogEntry {
	out := make([]*model.LogEntry, n)
	for i := range n {
		out[i] = &model.LogEntry{StepID: 1, Line: i, Time: int64(i + 1), Data: fmt.Appendf(nil, "line %d", i+1)}
	}
	return out
}

func TestWindowMaxBytes(t *testing.T) {
	long := strings.Repeat("x", 100)
	var log strings.Builder
	for range 20 {
		log.WriteString(long + "\n")
	}
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log.String())}), nil)
	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, MaxBytes: 1000})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 2, 3, 4, 5, 6, 7}, numbers(got), "7 × (100 + %d) bytes fit 1000", WindowLineBytes)
	assert.Equal(t, 8, got.NextFrom)
	assert.Equal(t, StoppedByBytes, got.StoppedBy)

	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1})
	require.NoError(t, err)
	assert.Len(t, got.Lines, 20, "the default of %d bytes", DefaultWindowBytes)
	assert.Zero(t, got.NextFrom)
	assert.Empty(t, got.StoppedBy, "the end of the log")

	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, MaxBytes: 1})
	require.NoError(t, err)
	require.Equal(t, []int{1}, numbers(got), "at least %d bytes: the first line, cut", MinWindowBytes)
	assert.LessOrEqual(t, len(got.Lines[0].Text), MinWindowBytes-WindowLineBytes)
	assert.Equal(t, 2, got.NextFrom)
}

func TestWindowLinesHaveTheirTime(t *testing.T) {
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: numbered(5)}), nil)
	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 2, Lines: 2})
	require.NoError(t, err)
	assert.Equal(t, []WindowLine{{N: 2, TS: 2, Text: "line 2"}, {N: 3, TS: 3, Text: "line 3"}}, got.Lines)
	assert.Equal(t, StoppedByLines, got.StoppedBy)
}

func TestWindowRegexWithContext(t *testing.T) {
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: numbered(20)}), nil)
	re, err := CompileRegex(`^line (5|7|15)$`, false)
	require.NoError(t, err)
	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Regex: re, Context: 2})
	require.NoError(t, err)
	assert.Equal(t, []int{3, 4, 5, 6, 7, 8, 9, 13, 14, 15, 16, 17}, numbers(got), "context once, around each")
	var matched []int
	for _, l := range got.Lines {
		if l.Match {
			matched = append(matched, l.N)
		}
	}
	assert.Equal(t, []int{5, 7, 15}, matched)

	// a window full in the context before a match goes on from that line:
	// the next one has the match with its context
	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Regex: re, Context: 2, Lines: 8})
	require.NoError(t, err)
	assert.Equal(t, []int{3, 4, 5, 6, 7, 8, 9}, numbers(got))
	assert.Equal(t, 13, got.NextFrom)
	assert.Equal(t, StoppedByLines, got.StoppedBy)
	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: got.NextFrom, Regex: re, Context: 2})
	require.NoError(t, err)
	assert.Equal(t, []int{13, 14, 15, 16, 17}, numbers(got))

	re, err = CompileRegex(`LINE 2$`, true)
	require.NoError(t, err)
	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Regex: re})
	require.NoError(t, err)
	assert.Equal(t, []int{2}, numbers(got), "ignoring the case")

	_, err = CompileRegex(strings.Repeat("a", MaxGrepBytes+1), false)
	require.Error(t, err)
}

func TestWindowAroundALine(t *testing.T) {
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: numbered(100)}), nil)
	step := &model.Step{ID: 1}

	got, err := w.Window(t.Context(), step, WindowQuery{AroundLine: 50, Lines: 11})
	require.NoError(t, err)
	assert.Equal(t, []int{45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 55}, numbers(got))
	assert.Equal(t, 50, got.Around)
	assert.Equal(t, 56, got.NextFrom)
	assert.Equal(t, StoppedByLines, got.StoppedBy)

	got, err = w.Window(t.Context(), step, WindowQuery{AroundLine: 50, Lines: 11, MaxBytes: MinWindowBytes})
	require.NoError(t, err)
	assert.Contains(t, numbers(got), 50, "the line itself always")
	assert.Less(t, len(got.Lines), 11)
	first, last := got.Lines[0].N, got.Lines[len(got.Lines)-1].N
	assert.LessOrEqual(t, (last-50)-(50-first), 1, "about as many lines after it as before")
	assert.Equal(t, last+1, got.NextFrom)
	assert.Equal(t, StoppedByBytes, got.StoppedBy)

	got, err = w.Window(t.Context(), step, WindowQuery{AroundLine: 2, Lines: 11})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, numbers(got), "from the start")
	got, err = w.Window(t.Context(), step, WindowQuery{AroundLine: 99, Lines: 11})
	require.NoError(t, err)
	assert.Equal(t, []int{94, 95, 96, 97, 98, 99, 100}, numbers(got), "to the end")
	assert.Zero(t, got.NextFrom)
	got, err = w.Window(t.Context(), step, WindowQuery{AroundLine: 500, Lines: 11})
	require.NoError(t, err)
	assert.Empty(t, got.Lines, "past the end of the log")
}

func TestWindowAroundTheCause(t *testing.T) {
	log := numbered(100)
	log[29].Data = []byte("a.cc:1:2: error: boom")
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: log})
	w := NewWindows(logs, New(logs, Options{}))

	got, err := w.Window(t.Context(), failedStep(1), WindowQuery{AroundCause: true, Lines: 5})
	require.NoError(t, err)
	assert.Equal(t, []int{28, 29, 30, 31, 32}, numbers(got))
	assert.Equal(t, 30, got.Around)

	got, err = w.Window(t.Context(), &model.Step{ID: 1, State: model.StatusSuccess}, WindowQuery{AroundCause: true, Lines: 5})
	require.NoError(t, err)
	assert.Equal(t, []int{96, 97, 98, 99, 100}, numbers(got), "no cause: the end of the log")
	assert.Zero(t, got.Around)
}

func TestWindowMeta(t *testing.T) {
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: numbered(12)}), nil)
	m, err := w.Meta(t.Context(), &model.Step{ID: 1, State: model.StatusRunning})
	require.NoError(t, err)
	assert.Equal(t, &LogMeta{StepID: 1, StepStatus: "running", LineCount: 12, Bytes: 9*6 + 3*7, LastLineTS: 12}, m)

	m, err = w.Meta(t.Context(), &model.Step{ID: 2, State: model.StatusPending})
	require.NoError(t, err)
	assert.Equal(t, &LogMeta{StepID: 2, StepStatus: "pending"}, m, "no log")
}

// metaLogs is a log store that tells the meta of a log.
type metaLogs struct{ deletingLogs }

func (*metaLogs) LogMeta(context.Context, *model.Step) (service_log.Meta, error) {
	return service_log.Meta{Lines: 3, Bytes: 42, Time: 5}, nil
}

func TestForgetDeletedTellsTheMetaOfItsStore(t *testing.T) {
	m, err := service_log.ReadMeta(t.Context(), ForgetDeleted(&metaLogs{}, New(newFakeLogs(nil), Options{}), &keptLines{}, &toldLines{}), &model.Step{ID: 1})
	require.NoError(t, err)
	assert.Equal(t, service_log.Meta{Lines: 3, Bytes: 42, Time: 5}, m)
}

// A match whose context does not fit the bytes left starts the next window
// with that context; the first match is cut to fit.
func TestWindowRegexContextByBytes(t *testing.T) {
	log := numbered(20)
	for _, e := range log {
		e.Data = append(e.Data, strings.Repeat(" ", 60)...)
	}
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: log}), nil)
	re, err := CompileRegex(`^line (5|15) `, false)
	require.NoError(t, err)
	// each line costs about 100 bytes: a match with 2 lines around it is 500
	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Regex: re, Context: 2, MaxBytes: 700, Lines: 100})
	require.NoError(t, err)
	assert.Equal(t, []int{3, 4, 5, 6, 7}, numbers(got))
	assert.Equal(t, 13, got.NextFrom, "the context of the next match")
	assert.Equal(t, StoppedByBytes, got.StoppedBy)

	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, Regex: re, Context: 2, MaxBytes: MinWindowBytes, Lines: 100})
	require.NoError(t, err)
	assert.Equal(t, []int{3, 4}, numbers(got), "the context of the first match, as much as fits")
	assert.Equal(t, 5, got.NextFrom)
}

func TestWindowAroundALongLine(t *testing.T) {
	log := numbered(10)
	log[4].Data = []byte(strings.Repeat("y", 5000))
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: log}), nil)
	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{AroundLine: 5, Lines: 5, MaxBytes: MinWindowBytes})
	require.NoError(t, err)
	require.Equal(t, []int{5}, numbers(got))
	assert.Len(t, got.Lines[0].Text, MinWindowBytes-WindowLineBytes)
	assert.Equal(t, 6, got.NextFrom)
	assert.Equal(t, StoppedByBytes, got.StoppedBy)

	got, err = w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{AroundLine: 500, Lines: 5})
	require.NoError(t, err)
	assert.Empty(t, got.Lines)
	assert.Equal(t, 500, got.Around)
	assert.Zero(t, got.NextFrom)
	assert.Empty(t, got.StoppedBy)
}

// A window around a line whose log cannot be read in time gives what was
// read, and where to go on from.
func TestWindowAroundInTime(t *testing.T) {
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: numbered(100)})
	logs.delay = 20 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	got, err := NewWindows(logs, nil).Window(ctx, &model.Step{ID: 1}, WindowQuery{AroundLine: 50, Lines: 41})
	require.NoError(t, err)
	require.NotEmpty(t, got.Lines)
	assert.Less(t, len(got.Lines), 41)
	assert.Equal(t, StoppedByTime, got.StoppedBy)
	assert.Equal(t, got.Lines[len(got.Lines)-1].N+1, got.NextFrom)
}

// errLogs fails to read a log after its first line.
type errLogs struct{ *fakeLogs }

func (errLogs) LogStreamFrom(_ context.Context, _ *model.Step, _ int, fn func(*model.LogEntry) error) error {
	if err := fn(&model.LogEntry{Line: 0, Data: []byte("a")}); err != nil {
		return err
	}
	return errors.New("broken")
}

// The meta read from a log's lines is its last line's: lines, and time,
// whatever the times before; an error is no meta.
func TestWindowMetaReadFromTheLines(t *testing.T) {
	log := []*model.LogEntry{
		{StepID: 1, Line: 0, Time: 9, Data: []byte("a")},
		{StepID: 1, Line: 3, Time: 4, Data: nil},
	}
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: log}), nil)
	m, err := w.Meta(t.Context(), &model.Step{ID: 1})
	require.NoError(t, err)
	assert.Equal(t, &LogMeta{StepID: 1, LineCount: 4, Bytes: 1, LastLineTS: 4}, m)

	_, err = NewWindows(errLogs{}, nil).Meta(t.Context(), &model.Step{ID: 1})
	require.Error(t, err)
}

// A log that the server deleted by its age says so, one that somebody deleted
// says that, and one of a step that wrote nothing has neither.
func TestGoneLogSaysWhy(t *testing.T) {
	const day = 24 * 3600
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: numbered(3)}), nil)
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC).Unix()
	for name, tc := range map[string]struct {
		step *model.Step
		want Gone
	}{
		"expired":              {&model.Step{ID: 2, LogExpired: at, LogKeptDays: 90, LogDeleted: true}, Gone{Deleted: true, ExpiredAt: "2026-12-24T10:00:00Z", KeptDays: 90}},
		"not for a day":        {&model.Step{ID: 2, LogExpired: at, LogDeleted: true}, Gone{Deleted: true, ExpiredAt: "2026-12-24T10:00:00Z"}},
		"deleted by hand":      {&model.Step{ID: 2, Finished: at - 90*day, LogDeleted: true}, Gone{Deleted: true}},
		"it is told by whom":   {&model.Step{ID: 2, LogDeleted: true, LogDeletedBy: "ann", LogDeletedAt: at, LogDeletedThrough: 1}, Gone{Deleted: true, DeletedBy: "ann", DeletedAt: "2026-12-24T10:00:00Z"}},
		"an attempt before":    {&model.Step{ID: 2, Attempt: 1, LogDeletedBy: "ann", LogDeletedAt: at, LogDeletedThrough: 1}, Gone{Deleted: true, DeletedBy: "ann", DeletedAt: "2026-12-24T10:00:00Z"}},
		"the next attempt":     {&model.Step{ID: 2, Attempt: 2, LogDeletedBy: "ann", LogDeletedAt: at, LogDeletedThrough: 1}, Gone{}},
		"the next one expired": {&model.Step{ID: 2, Attempt: 2, LogDeleted: true, LogExpired: at, LogDeletedBy: "ann", LogDeletedAt: at, LogDeletedThrough: 1}, Gone{Deleted: true, ExpiredAt: "2026-12-24T10:00:00Z"}},
		"expired, not deleted": {&model.Step{ID: 2, Finished: at, LogExpired: at}, Gone{}},
		"not deleted yet":      {&model.Step{ID: 1, Finished: at - 90*day, LogExpired: at, LogDeleted: true}, Gone{}},
		"wrote nothing":        {&model.Step{ID: 2, Finished: at}, Gone{}},
	} {
		t.Run(name, func(t *testing.T) {
			meta, err := w.Meta(t.Context(), tc.step)
			require.NoError(t, err)
			assert.Equal(t, tc.want, meta.Gone)
			window, err := w.Window(t.Context(), tc.step, WindowQuery{From: 1, Grep: "nowhere"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, window.Gone)
		})
	}
}

type keptCauses map[int64]*model.StepCause

func (k keptCauses) StepCausesOf([]int64, bool) (map[int64]*model.StepCause, error) {
	if k == nil {
		return nil, errors.New("away")
	}
	return k, nil
}

// Of a step whose log was deleted the cause found before is told, and that it was
// deleted; never that the log is empty.
func TestExplainAGoneLog(t *testing.T) {
	step := func() *model.Step {
		s := failedStep(1)
		s.LogDeleted, s.LogExpired, s.LogKeptDays = true, 1000+90*24*3600, 90
		return s
	}
	kept := keptCauses{1: {StepID: 1, Kind: "compile", Title: "main.cc:3: boom", Line: 812, Confidence: string(High)}}
	r, err := New(newFakeLogs(nil), Options{Causes: kept}).Explain(t.Context(), step())
	require.NoError(t, err)
	assert.Equal(t, []Cause{{Kind: "compile", Title: "main.cc:3: boom", Confidence: High, Excerpt: []Line{}}}, r.Causes)
	assert.Equal(t, 90, r.KeptDays)
	assert.Equal(t, "the log was removed after 90 days, on 1970-04-01: logs are kept for a time only", r.String())

	r, err = New(newFakeLogs(nil), Options{Causes: make(keptCauses)}).Explain(t.Context(), step())
	require.NoError(t, err)
	require.Len(t, r.Causes, 1)
	assert.Equal(t, "exit code 1", r.Causes[0].Title, "none was found before")

	_, err = New(newFakeLogs(nil), Options{Causes: keptCauses(nil)}).Explain(t.Context(), step())
	require.Error(t, err)

	r, err = New(newFakeLogs(nil), Options{Causes: kept}).Explain(t.Context(), failedStep(1))
	require.NoError(t, err)
	assert.Equal(t, "exit code 1, the log is empty", r.Causes[0].Title)
	assert.False(t, r.Deleted)

	assert.Equal(t, "the log was removed after 1 day, on 2026-12-24: logs are kept for a time only", Gone{Deleted: true, ExpiredAt: "2026-12-24T10:00:00Z", KeptDays: 1}.String())
	assert.Equal(t, "the log was removed, on 2026-12-24: logs are kept for a time only", Gone{Deleted: true, ExpiredAt: "2026-12-24T10:00:00Z"}.String())
	assert.Empty(t, Gone{}.String())
}

// One whose deletion failed is there still.
func TestExplainALogNotDeletedYet(t *testing.T) {
	s := failedStep(1)
	s.LogDeleted = true
	r, err := New(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, "a.cc:1:2: error: boom\n")}), Options{Causes: make(keptCauses)}).Explain(t.Context(), s)
	require.NoError(t, err)
	assert.Equal(t, 1, r.Causes[0].Line)
	assert.False(t, r.Deleted)
}

// Of an end too long for the bytes the last lines are given.
func TestWindowKeepsTheEnd(t *testing.T) {
	var lines []*model.LogEntry
	for i := range 100 {
		lines = append(lines, &model.LogEntry{Line: i, Data: []byte(fmt.Sprintf("%-100d", i+1))})
	}
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: lines}), nil)
	read := func(q WindowQuery) *Window {
		got, err := w.Window(t.Context(), &model.Step{ID: 1}, q)
		require.NoError(t, err)
		return got
	}
	got := read(WindowQuery{From: -50, Lines: 50, MaxBytes: 10 * (100 + WindowLineBytes), KeepEnd: true})
	assert.Equal(t, []int{91, 92, 93, 94, 95, 96, 97, 98, 99, 100}, numbers(got))
	assert.Empty(t, got.StoppedBy)
	assert.Zero(t, got.NextFrom)
	got = read(WindowQuery{To: 90, Lines: 50, MaxBytes: 10 * (100 + WindowLineBytes)})
	assert.Equal(t, []int{81, 82, 83, 84, 85, 86, 87, 88, 89, 90}, numbers(got))
	assert.Equal(t, 91, got.NextFrom)
	assert.Equal(t, []int{1, 2, 3}, numbers(read(WindowQuery{To: 3, Lines: 50, MaxBytes: MaxWindowBytes})))
	assert.Len(t, read(WindowQuery{From: -50, Lines: 50, MaxBytes: MaxWindowBytes, KeepEnd: true}).Lines, 50)
	assert.Equal(t, 51, read(WindowQuery{From: -50, Lines: 50, MaxBytes: 300}).Lines[0].N)

	lines[99].Data = bytes.Repeat([]byte("x"), 9000)
	got = read(WindowQuery{From: -50, Lines: 50, MaxBytes: 1000, KeepEnd: true})
	assert.Equal(t, []int{100}, numbers(got))
	assert.True(t, got.Lines[0].Cut)
	assert.LessOrEqual(t, len(got.Lines[0].Text), 1000-WindowLineBytes)
}
