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
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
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

	found, err := s.StepTestsFind(step.ID)
	require.NoError(t, err)
	got := found[step.ID]
	require.NotNil(t, got)
	assert.Equal(t, "mtr", got.Framework)
	assert.Equal(t, []int{3, 1, 1, 0, 1}, []int{got.Total, got.Passed, got.Failed, got.Flaky, got.Skipped})
	assert.JSONEq(t, `{"main.a":10}`, string(got.Durations))
	assert.Equal(t, int64(1000), got.Created)

	results, err := s.TestResultsFind([]int64{step.ID}, nil, 10)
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
	results, err = s.TestResultsFind([]int64{step.ID}, nil, 10)
	require.NoError(t, err)
	assert.Len(t, results, 2)
}

// A log without tests keeps nothing.
func TestReadNoTests(t *testing.T) {
	s, step := setup(t, model.StatusSuccess, "go build ./...\nok\n")
	h := &reader{store: s, logs: s, now: time.Now}
	require.NoError(t, h.handle(t.Context(), job(t, step)))
	found, err := s.StepTestsFind(step.ID)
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
	found, err := s.StepTestsFind(step.ID)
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
