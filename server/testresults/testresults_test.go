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

package testresults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/loggroup"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/testparse"
)

const mtrLog = "Logging: ./mtr --force\n" +
	"main.a                                   w1 [ pass ]     10\n" +
	"\x1b[31mmain.b 'innodb'                          w2 [ fail ]\x1b[0m\n" +
	"mysqltest: At line 3: query 'x' failed\n" +
	"main.b 'innodb'                          w2 [ retry-fail ]\n" +
	"main.c                                   w1 [ skipped ]  Need --big-test\n" +
	"Failing test(s): main.b\n"

// setup stores a step of a pipeline with the log.
func setup(t *testing.T, state model.StatusValue, text string) (store.Store, *model.Step) {
	t.Helper()
	s := datastore.NewTestStore(t)
	repo := &model.Repo{ForgeRemoteID: "1", Owner: "o", Name: "r", FullName: "o/r"}
	require.NoError(t, s.CreateRepo(repo))
	pipeline := &model.Pipeline{RepoID: repo.ID, Status: model.StatusFailure}
	step := &model.Step{UUID: "u1", Name: "mtr", State: state}
	require.NoError(t, s.CreatePipeline(pipeline, step))
	var entries []*model.LogEntry
	for i, line := range splitLines(text) {
		entries = append(entries, &model.LogEntry{StepID: step.ID, Line: i, Data: []byte(line), Type: model.LogEntryStdout})
	}
	require.NoError(t, s.LogAppend(t.Context(), step, entries))
	return s, step
}

func splitLines(text string) []string {
	var lines []string
	start := 0
	for i := range len(text) {
		if text[i] == '\n' {
			lines = append(lines, text[start:i])
			start = i + 1
		}
	}
	return lines
}

func job(t *testing.T, step *model.Step) jobs.Job {
	t.Helper()
	p, err := json.Marshal(payload{Pipeline: step.PipelineID, Step: step.ID})
	require.NoError(t, err)
	return jobs.Job{Kind: Kind, Key: "k", Payload: p, Attempt: 1}
}

func TestRead(t *testing.T) {
	s, step := setup(t, model.StatusFailure, mtrLog)
	h := &reader{store: s, logs: s, now: func() time.Time { return time.Unix(1000, 0) }}
	require.NoError(t, h.handle(t.Context(), job(t, step)))

	found, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, found, 1)
	got := found[0]
	assert.Equal(t, "mtr", got.Framework)
	assert.Equal(t, []int{3, 1, 1, 0, 1}, []int{got.Total, got.Passed, got.Failed, got.Flaky, got.Skipped})
	assert.Equal(t, int64(1000), got.Created)

	results, err := s.TestResultsFind([]int64{step.ID}, nil, true, 10)
	require.NoError(t, err)
	require.Len(t, results, 2, "the tests that did not pass, a row each")
	assert.Equal(t, "main.b 'innodb'", results[0].Name, "colors stripped")
	assert.Equal(t, model.TestFailed, results[0].Status)
	assert.Equal(t, 3, results[0].Line, "numbered from 1, as the log is shown")
	assert.Equal(t, "At line 3: query 'x' failed", results[0].Message)
	assert.Equal(t, 2, results[0].Runs)
	assert.Equal(t, model.TestSkipped, results[1].Status)

	// read again: the same, not twice
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	results, err = s.TestResultsFind([]int64{step.ID}, nil, true, 10)
	require.NoError(t, err)
	assert.Len(t, results, 2)
}

func TestGroupsAreKept(t *testing.T) {
	s, step := setup(t, model.StatusFailure, "\x1b[32m▶  make\x1b[0m\n::group::a\nb\n▶  tail\nc\n")
	step.Started, step.Finished = 100, 200
	step.After = &model.StepAfter{CommandsState: model.StatusFailure, Started: 161, Finished: 200, LogFrom: 3}
	require.NoError(t, s.StepUpdate(step))
	groups := explain.NewGroups(t.Context(), s, s)
	running := *step
	running.State = model.StatusRunning
	of := func(step *model.Step) loggroup.Table {
		table, pending, err := groups.Of(t.Context(), step, 5)
		require.NoError(t, err)
		assert.False(t, pending && step.State.IsDone(), "of all its lines")
		return table.Of(step, 5)
	}
	of(&running)
	groups.Wait()
	want := of(&running)
	require.Len(t, want.Groups, 4)

	h := &reader{store: s, logs: s, now: time.Now}
	for range 2 { // once more, for lines that came late
		require.NoError(t, h.handle(t.Context(), job(t, step)))
		groups.Forget(step.ID)
		assert.Equal(t, want, of(step), "those told while it ran")
	}
}

// What the after of a step prints is not of its tests.
func TestReadNotOfTheAfter(t *testing.T) {
	s, step := setup(t, model.StatusFailure, mtrLog+mtrLog)
	step.After = &model.StepAfter{CommandsState: model.StatusSuccess, State: model.StatusFailure, Started: 5, LogFrom: 0}
	require.NoError(t, s.StepUpdate(step))
	h := &reader{store: s, logs: s, now: time.Now}
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	found, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	assert.Empty(t, found, "the commands wrote no line")

	step.After.LogFrom = len(splitLines(mtrLog))
	require.NoError(t, s.StepUpdate(step))
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	results, err := s.TestResultsFind([]int64{step.ID}, []model.TestStatus{model.TestFailed}, true, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, 2, results[0].Runs, "those of the after are no more runs")
}

// The tests of go test: what is not listed is told, also of a step that
// succeeded, its failure lost in a pipe.
func TestReadGoTest(t *testing.T) {
	s, step := setup(t, model.StatusSuccess, "go test ./... | tee log\n"+
		"--- FAIL: TestOpen (0.16s)\n"+
		"    --- FAIL: TestOpen/empty (0.00s)\n"+
		"        store_test.go:43: want 1, got 2\n"+
		"FAIL\nFAIL\texample.com/ci/store\t54.039s\nok  \texample.com/ci/queue\t(cached)\nFAIL\n")
	h := &reader{store: s, logs: s, now: time.Now}
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	found, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, "gotest", found[0].Framework)
	assert.Equal(t, 1, found[0].Total)
	assert.True(t, found[0].PassedUnlisted)
	results, err := s.TestResultsFind([]int64{step.ID}, nil, true, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "example.com/ci/store.TestOpen/empty", results[0].Name)
	assert.Equal(t, "store_test.go:43: want 1, got 2", results[0].Message)
	assert.Equal(t, 3, results[0].Line)
}

// A program of GoogleTest that ctest runs: its tests and those of ctest are
// counted apart.
func TestReadCTest(t *testing.T) {
	s, step := setup(t, model.StatusFailure, "Test project /build\n"+
		"    Start 1: rows\n"+
		"1/1 Test #1: rows .............***Failed    0.05 sec\n"+
		"\x1b[0;32m[ RUN      ] \x1b[mRows.Nulls\n"+
		"/src/rows.cpp:12: Failure\nwant 1\n\n"+
		"\x1b[0;31m[  FAILED  ] \x1b[mRows.Nulls (2 ms)\n"+
		"[ RUN      ] Rows.Append\n"+
		"[       OK ] Rows.Append (3 ms)\n")
	h := &reader{store: s, logs: s, now: time.Now}
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	found, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Equal(t, testparse.GTest, found[1].Framework)
	assert.Equal(t, []int{2, 1, 1}, []int{found[1].Total, found[1].Passed, found[1].Failed})
	assert.Equal(t, testparse.CTest, found[0].Framework)
	assert.Equal(t, []int{1, 0, 1}, []int{found[0].Total, found[0].Passed, found[0].Failed})
	results, err := s.TestResultsFind([]int64{step.ID}, nil, true, 10)
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, "rows.cpp:12: want 1", results[0].Message)
	assert.Equal(t, 8, results[0].Line)
	assert.Equal(t, "Failed: Rows.Nulls", results[1].Message)
}

// The durations of a step are kept up to what a row holds; all are counted.
func TestKeptDurationsBounded(t *testing.T) {
	rep := &testparse.Report{Framework: "gotest"}
	name := strings.Repeat("n", 240)
	for i := range 30_000 {
		rep.Results = append(rep.Results, testparse.Result{Name: fmt.Sprintf("%s%d", name, i), Status: testparse.Passed, Runs: 1, DurationMS: 1})
	}
	tests, _, err := kept([]*testparse.Report{rep}, &model.Pipeline{}, &model.Step{}, 0)
	require.NoError(t, err)
	assert.Equal(t, 30_000, tests[0].Passed)
	assert.LessOrEqual(t, len(tests[0].Durations), maxDurationsBytes)
	assert.Greater(t, len(tests[0].Durations), maxDurationsBytes/2)
}

// A log without tests keeps nothing.
func TestReadNoTests(t *testing.T) {
	s, step := setup(t, model.StatusSuccess, "go build ./...\nok\n")
	h := &reader{store: s, logs: s, now: time.Now}
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	found, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	assert.Empty(t, found)
}

// The step's end not written yet: run again later, no failure counted.
func TestReadNotYet(t *testing.T) {
	s, step := setup(t, model.StatusRunning, mtrLog)
	h := &reader{store: s, logs: s, now: time.Now}
	err := h.handle(t.Context(), job(t, step))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is running")
	assert.True(t, jobs.IsNotYet(err), "waiting counts no failure")
	found, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	assert.Empty(t, found)
}

// A step deleted meanwhile is done with.
func TestReadGone(t *testing.T) {
	s, step := setup(t, model.StatusSuccess, mtrLog)
	h := &reader{store: s, logs: s, now: time.Now}
	gone := *step
	gone.ID = 9
	assert.NoError(t, h.handle(t.Context(), job(t, &gone)))
}

// What was read of a log stays once it is deleted: read again, and by a reading that the
// deletion overtook.
func TestReadDeleted(t *testing.T) {
	s, step := setup(t, model.StatusFailure, mtrLog)
	h := &reader{store: s, logs: s, now: time.Now}
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	delete := func() {
		t.Helper()
		require.NoError(t, s.StepLogDeleted(t.Context(), step, 1, model.ChangedBy{Login: "ann"}, model.DeletedLogEntry(1, "build", step, 7)))
		require.NoError(t, s.LogDelete(t.Context(), step))
	}
	for name, logs := range map[string]log.Service{"during": deletedWhileRead{s, delete}, "before": s} {
		h.logs = logs
		require.NoError(t, h.handle(t.Context(), job(t, step)), name)
		found, err := s.StepTestsOfStep(step.ID)
		require.NoError(t, err)
		require.Len(t, found, 1, name)
		assert.Equal(t, 3, found[0].Total, name)
		results, err := s.TestResultsFind([]int64{step.ID}, nil, true, 10)
		require.NoError(t, err)
		assert.Len(t, results, 2, name)
	}
}

// deletedWhileRead is a log deleted before its first line is read.
type deletedWhileRead struct {
	log.Service
	delete func()
}

func (l deletedWhileRead) LogStream(ctx context.Context, step *model.Step, fn func(*model.LogEntry) error) error {
	l.delete()
	return l.Service.LogStream(ctx, step, fn)
}

// failingLogs are logs that cannot be read.
type failingLogs struct{ log.Service }

func (failingLogs) LogStream(context.Context, *model.Step, func(*model.LogEntry) error) error {
	return errors.New("away")
}

func TestReadNow(t *testing.T) {
	for name, tt := range map[string]struct {
		queued, broken, givenUp bool
		want                    error
		read                    int
	}{
		"queued: read at once":          {queued: true, read: 1},
		"read before: not again":        {},
		"cannot be read yet":            {queued: true, broken: true, want: ErrNotRead},
		"given up: nothing to wait for": {queued: true, broken: true, givenUp: true},
		"no job, and it cannot be read": {broken: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, step := setup(t, model.StatusFailure, mtrLog)
			if tt.queued {
				r, err := jobs.New(s, jobs.Options{})
				require.NoError(t, err)
				require.NoError(t, Register(r, s, s))
				require.NoError(t, Enqueue(r, step))
			}
			if tt.givenUp {
				now := time.Now().Add(time.Hour).UnixMilli()
				claimed, err := s.JobsClaim([]string{Kind}, now, now+1000, 1, false)
				require.NoError(t, err)
				require.Len(t, claimed, 1)
				ok, err := s.JobFail(claimed[0], now, 3, "away")
				require.NoError(t, err)
				require.True(t, ok)
			}
			var logs log.Service = s
			if tt.broken {
				logs = failingLogs{s}
			}
			require.ErrorIs(t, ReadNow(t.Context(), s, logs, step), tt.want)
			found, err := s.StepTestsOfStep(step.ID)
			require.NoError(t, err)
			assert.Len(t, found, tt.read)
		})
	}
}

// The job is queued for a step, once.
func TestEnqueue(t *testing.T) {
	s := datastore.NewTestStore(t)
	r, err := jobs.New(s, jobs.Options{})
	require.NoError(t, err)
	require.NoError(t, Register(r, s, s))
	step := &model.Step{ID: 5, PipelineID: 2}
	require.NoError(t, Enqueue(r, step))
	require.NoError(t, Enqueue(r, step))
	counts, err := s.JobsCount()
	require.NoError(t, err)
	assert.Equal(t, int64(1), counts[model.JobPending])
}

// What is kept of a report: the durations of the tests that passed, a row
// of each other.
func TestKept(t *testing.T) {
	reports := []*testparse.Report{{Framework: "mtr", Results: []testparse.Result{
		{Name: "main.a", Status: testparse.Passed, Runs: 1, DurationMS: 10},
		{Name: "main.b", Status: testparse.Flaky, Runs: 2},
	}}}
	tests, results, err := kept(reports, &model.Pipeline{RepoID: 7}, &model.Step{ID: 3, PipelineID: 2}, 100)
	require.NoError(t, err)
	require.Len(t, tests, 1)
	assert.JSONEq(t, `{"main.a":10}`, string(tests[0].Durations))
	assert.Equal(t, model.TestNameHash("main.a"), tests[0].PassedNames)
	require.Len(t, results, 1)
	assert.Equal(t, model.TestFlaky, results[0].Status)

	_, _, err = kept([]*testparse.Report{{Framework: "x", Results: []testparse.Result{{Name: "a", Status: "timeout"}}}},
		&model.Pipeline{}, &model.Step{}, 0)
	assert.True(t, jobs.IsPermanent(err), "a status not kept is a bug of a parser: %v", err)
}

// The names that passed have the tests the subtests are of, once.
func TestKeptPassedNames(t *testing.T) {
	passed := func(name string) testparse.Result { return testparse.Result{Name: name, Status: testparse.Passed} }
	tests, _, err := kept([]*testparse.Report{{Framework: "gotest", Results: []testparse.Result{
		passed("ci/a.TestA/x/1"), passed("ci/a.TestA/x/2"), {Name: "ci/a.TestA/y", Status: testparse.Failed},
	}}, {Framework: "gotest"}}, &model.Pipeline{}, &model.Step{}, 0)
	require.NoError(t, err)
	var want []byte
	for _, name := range []string{"ci/a.TestA/x/1", "ci/a.TestA", "ci/a.TestA/x", "ci/a.TestA/x/2"} {
		want = append(want, model.TestNameHash(name)...)
	}
	assert.Equal(t, want, tests[0].PassedNames)
	assert.NotNil(t, tests[1].PassedNames, "none passed: known, not null")
}

// The names kept are bounded, whatever the names are, and tell that they
// were cut; the history of a test they do not have is unknown.
func TestPassedNamesBounded(t *testing.T) {
	p := newPassedNames(testparse.GoTest)
	p.add("ci/a.TestA" + strings.Repeat("/", 100_000))
	assert.Len(t, p.hashes, 2*8, "the test and its one group: empty names are none")
	assert.False(t, p.cut)

	p = newPassedNames(testparse.GoTest)
	p.add("ci/a.TestA" + strings.Repeat("/x", 100_000))
	assert.Len(t, p.hashes, (1+maxGroups)*8)
	assert.True(t, p.cut)

	p = newPassedNames(testparse.GoTest)
	for i := range 1_000_000 {
		p.add(fmt.Sprintf("ci/a.TestA/%d/x", i))
	}
	assert.Len(t, p.hashes, maxPassedNamesBytes)
	assert.LessOrEqual(t, cap(p.hashes), 2*maxPassedNamesBytes)
	assert.Len(t, p.seen, maxPassedNamesBytes/8)
	assert.True(t, p.cut)

	s, step := setup(t, model.StatusSuccess, "")
	require.NoError(t, errOf(s.StepTestsSave(t.Context(), step.ID, 1, []*model.StepTests{{
		PipelineID: step.PipelineID, RepoID: 1, Framework: testparse.GoTest, PassedNames: p.hashes, PassedNamesCut: p.cut,
	}}, nil)))
	saved, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.True(t, saved[0].PassedNamesCut)
	for name, status := range map[string]model.TestStatus{"ci/a.TestA/0/x": model.TestPassed, "ci/a.TestA/999999/x": model.TestUnknown} {
		runs, err := s.TestHistory(model.TestHistoryKey{
			RepoID: 1, StepID: step.ID, StepName: saved[0].StepName, Workflow: saved[0].Workflow, Framework: testparse.GoTest, Name: name,
		}, 10)
		require.NoError(t, err)
		require.Len(t, runs, 1)
		assert.Equal(t, status, runs[0].Status, name)
	}
}

// overStore has the step start over between the log read and its tests kept.
type overStore struct{ store.Store }

func (s overStore) StepTestsSave(ctx context.Context, stepID int64, attempt int, tests []*model.StepTests, results []*model.TestResult) (bool, error) {
	return s.Store.StepTestsSave(ctx, stepID, attempt-1, tests, results)
}

// The tests of an attempt that is over are not kept, and those of the next
// one are read once it ended.
func TestReadAttemptOver(t *testing.T) {
	s, step := setup(t, model.StatusFailure, mtrLog)
	h := &reader{store: overStore{s}, logs: s, now: time.Now}
	assert.True(t, jobs.IsNotYet(h.handle(t.Context(), job(t, step))))
	found, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	assert.Empty(t, found)
}

// errOf is the error of a call that also tells whether it wrote.
func errOf(_ bool, err error) error { return err }
