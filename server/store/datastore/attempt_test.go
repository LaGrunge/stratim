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

package datastore

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// attemptServers are two servers on one database with what an attempt writes.
func attemptServers(t *testing.T) [2]*storage {
	t.Helper()
	return statsServers(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.Task), new(model.Agent),
		new(model.WorkflowAttempt), new(model.LogEntry), new(model.LogEntryRetried),
		new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult), new(model.ForgeStatus),
		new(model.Blob), new(model.FileSet), new(model.FileEntry), new(model.StepOutput), new(model.LogObject), new(model.StepInput),
		new(model.PipelineConfig), new(model.Config), new(model.RequestKey))
}

// attemptGiven creates a workflow with steps, given to agent 7 and running,
// its first step too.
func attemptGiven(t *testing.T, s *storage, steps int) *model.Workflow {
	t.Helper()
	n, err := s.engine.Count(new(model.Pipeline))
	require.NoError(t, err)
	pipeline := &model.Pipeline{RepoID: 1, Number: n + 1, Status: model.StatusRunning}
	_, err = s.engine.Insert(pipeline)
	require.NoError(t, err)
	workflow := &model.Workflow{PipelineID: pipeline.ID, PID: 1, Name: "build", State: model.StatusPending}
	for i := range steps {
		workflow.Children = append(workflow.Children, &model.Step{
			UUID: fmt.Sprintf("p%d-s%d", pipeline.ID, i), PipelineID: pipeline.ID, PID: 2 + i, PPID: 1, State: model.StatusPending,
		})
	}
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{workflow}))
	require.NoError(t, s.TaskInsert(&model.Task{ID: fmt.Sprint(workflow.ID), PipelineID: pipeline.ID}))
	won, err := s.WorkflowHandOut(workflow.ID, 1, 7, false)
	require.NoError(t, err)
	require.True(t, won)
	workflow = attemptStored(t, s, workflow.ID)
	workflow.State, workflow.Started = model.StatusRunning, 100
	won, err = s.WorkflowStart(workflow)
	require.NoError(t, err)
	require.True(t, won)
	step := *workflow.Children[0]
	step.State, step.Started = model.StatusRunning, 101
	won, err = s.StepReport(&step, model.StatusPending)
	require.NoError(t, err)
	require.True(t, won)
	return attemptStored(t, s, workflow.ID)
}

func attemptStored(t *testing.T, s *storage, id int64) *model.Workflow {
	t.Helper()
	workflow, err := s.WorkflowLoad(id)
	require.NoError(t, err)
	workflow.Children, err = s.StepListFromWorkflowFind(workflow)
	require.NoError(t, err)
	return workflow
}

func attemptTask(t *testing.T, s *storage, id int64) *model.Task {
	t.Helper()
	tasks, err := s.TaskList()
	require.NoError(t, err)
	for _, task := range tasks {
		if task.ID == fmt.Sprint(id) {
			return task
		}
	}
	return nil
}

// atOnce runs the calls at the same time.
func atOnce(calls ...func()) {
	var start, ended sync.WaitGroup
	start.Add(1)
	for _, call := range calls {
		ended.Go(func() {
			start.Wait()
			call()
		})
	}
	start.Done()
	ended.Wait()
}

// The end of an attempt keeps it as it was and puts the workflow, its steps
// and its task as before they ran, at the next attempt.
func TestWorkflowAttemptEnd(t *testing.T) {
	s := attemptServers(t)[0]
	workflow := attemptGiven(t, s, 3)
	assert.Equal(t, 1, workflow.Attempt, "one created without a number is at its first")
	first := *workflow.Children[0]
	first.State, first.Finished, first.ExitCode, first.Error = model.StatusFailure, 150, 3, "boom"
	first.ImageDigest = "sha256:abc"
	first.After = &model.StepAfter{CommandsState: model.StatusFailure, CommandsExitCode: 3, State: model.StatusSuccess, LogFrom: 7}
	won, err := s.StepReport(&first, model.StatusRunning)
	require.NoError(t, err)
	require.True(t, won)
	second := *workflow.Children[1]
	second.State, second.Started = model.StatusRunning, 151
	_, err = s.StepReport(&second, model.StatusPending)
	require.NoError(t, err)
	require.NoError(t, s.WorkflowBuiltCommit(workflow.ID, 1, "abc", true))
	require.NoError(t, errOf(s.StepCauseSave(t.Context(), 1, &model.StepCause{StepID: first.ID, PipelineID: workflow.PipelineID, Kind: "k"})))
	require.NoError(t, errOf(s.StepTestsSave(t.Context(), first.ID, 1, []*model.StepTests{{Framework: "go", Failed: 1}},
		[]*model.TestResult{{Name: "x", Status: model.TestFailed}})))

	ended, err := s.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	stored := attemptStored(t, s, workflow.ID)
	assert.Equal(t, stored, ended, "what is told is what is stored")
	assert.Equal(t, 2, stored.Attempt)
	assert.Equal(t, model.AttemptAgentLost, stored.RequeueReason)
	assert.Equal(t, model.StatusPending, stored.State)
	assert.Zero(t, stored.AgentID)
	assert.Zero(t, stored.Started)
	assert.Empty(t, stored.BuiltCommit)
	for _, step := range stored.Children {
		assert.Equal(t, 2, step.Attempt)
		assert.Equal(t, model.StatusPending, step.State)
		assert.Zero(t, step.Started+step.Finished+int64(step.ExitCode))
		assert.Empty(t, step.Error)
		assert.Empty(t, step.ImageDigest)
		assert.Nil(t, step.After)
	}
	task := attemptTask(t, s, workflow.ID)
	assert.Equal(t, 2, task.Attempt)
	assert.Zero(t, task.AgentID)
	assert.Equal(t, []int64{7}, task.Holders)
	for _, bean := range []any{new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult)} {
		n, err := s.engine.Count(bean)
		require.NoError(t, err)
		assert.Zero(t, n, "%T of logs that are not whole", bean)
	}

	attempts, err := s.WorkflowAttempts(workflow.PipelineID)
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	past := attempts[0]
	assert.Equal(t, int64(7), past.AgentID)
	assert.Equal(t, int64(100), past.Started)
	assert.NotZero(t, past.Finished)
	assert.Equal(t, []*model.StepAttempt{
		{StepID: first.ID, Attempt: 1, State: model.StatusFailure, ExitCode: 3, Error: "boom", Started: 101, Finished: 150, ImageDigest: "sha256:abc", After: first.After},
		{StepID: second.ID, Attempt: 1, State: model.StatusKilled, Started: 151, Finished: past.Finished},
	}, past.Steps, "the third never started")

	// tried again, the answer to the first lost: told what is stored
	again, err := s.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	assert.Equal(t, stored, again)
	attempts, err = s.WorkflowAttempts(workflow.PipelineID)
	require.NoError(t, err)
	assert.Len(t, attempts, 1)

	_, err = s.WorkflowAttemptEnd(999, 1, model.AttemptAgentLost)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// A workflow that ended is not run again.
func TestWorkflowAttemptEndOfEnded(t *testing.T) {
	s := attemptServers(t)[0]
	workflow := attemptGiven(t, s, 1)
	workflow.State, workflow.Finished = model.StatusSuccess, 200
	won, err := s.WorkflowFinish(workflow)
	require.NoError(t, err)
	require.True(t, won)
	ended, err := s.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSuccess, ended.State)
	assert.Equal(t, 1, attemptStored(t, s, workflow.ID).Attempt)
}

// Nothing read of an attempt that is over is written to the one after.
func TestAttemptOverWritesNothing(t *testing.T) {
	s := attemptServers(t)[0]
	old := attemptGiven(t, s, 2)
	_, err := s.WorkflowAttemptEnd(old.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	won, err := s.WorkflowHandOut(old.ID, 2, 8, false)
	require.NoError(t, err)
	require.True(t, won)
	want := attemptStored(t, s, old.ID)

	workflow := func(state model.StatusValue) *model.Workflow {
		w := *old
		w.State, w.Started, w.Finished = state, 100, 200
		return &w
	}
	step := func(state model.StatusValue) *model.Step {
		st := *old.Children[1]
		st.State, st.Started, st.Finished = state, 100, 200
		return &st
	}
	for name, write := range map[string]func() (bool, error){
		"WorkflowStart":  func() (bool, error) { return s.WorkflowStart(workflow(model.StatusRunning)) },
		"WorkflowFinish": func() (bool, error) { return s.WorkflowFinish(workflow(model.StatusSuccess)) },
		"WorkflowSkip":   func() (bool, error) { return s.WorkflowSkip(workflow(model.StatusSkipped)) },
		"WorkflowEndUnstarted": func() (bool, error) {
			return s.WorkflowEndUnstarted(workflow(model.StatusError))
		},
		"StepReport": func() (bool, error) { return s.StepReport(step(model.StatusRunning), model.StatusPending) },
		"StepFinish": func() (bool, error) { return s.StepFinish(step(model.StatusKilled), model.StatusPending) },
		"WorkflowBuiltCommit": func() (bool, error) {
			return false, s.WorkflowBuiltCommit(old.ID, 1, "abc", true)
		},
		"StepCauseSave": func() (bool, error) {
			return s.StepCauseSave(t.Context(), 1, &model.StepCause{StepID: old.Children[1].ID, PipelineID: old.PipelineID, Kind: "k"})
		},
		"StepTestsSave": func() (bool, error) {
			return s.StepTestsSave(t.Context(), old.Children[1].ID, 1, []*model.StepTests{{Framework: "go", Failed: 1}}, nil)
		},
		"WorkflowHandOut": func() (bool, error) { return s.WorkflowHandOut(old.ID, 1, 9, false) },
	} {
		won, err := write()
		assert.NoError(t, err, name)
		assert.False(t, won, name)
		assert.Equal(t, want, attemptStored(t, s, old.ID), name)
	}

	// the ones that write a row whole leave whose it is
	require.NoError(t, s.WorkflowUpdate(workflow(model.StatusPending)))
	require.NoError(t, s.StepUpdate(step(model.StatusPending)))
	got := attemptStored(t, s, old.ID)
	assert.Equal(t, 2, got.Attempt)
	assert.Equal(t, int64(8), got.AgentID)
	assert.Equal(t, model.AttemptAgentLost, got.RequeueReason)
	assert.Equal(t, 2, got.Children[1].Attempt)
}

// An attempt is given to one agent, once.
func TestWorkflowHandOut(t *testing.T) {
	servers := attemptServers(t)
	s := servers[0]
	require.NoError(t, s.AgentCreate(&model.Agent{Name: "a", Token: "a", Platform: "linux/arm64", Backend: "docker"}))
	workflow := &model.Workflow{PipelineID: 1, PID: 1, State: model.StatusPending}
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{workflow}))
	_, err := s.WorkflowHandOut(workflow.ID, 1, 1, false)
	require.ErrorIs(t, err, types.ErrRecordNotExist, "its task is gone")
	assert.Zero(t, attemptStored(t, s, workflow.ID).AgentID, "both or none")

	require.NoError(t, s.TaskInsert(&model.Task{ID: fmt.Sprint(workflow.ID)}))
	var won [2]bool
	atOnce(func() { won[0], _ = servers[0].WorkflowHandOut(workflow.ID, 1, 1, false) },
		func() { won[1], _ = servers[1].WorkflowHandOut(workflow.ID, 1, 2, false) })
	assert.NotEqual(t, won[0], won[1], "to one of them")
	stored, task := attemptStored(t, s, workflow.ID), attemptTask(t, s, workflow.ID)
	assert.Equal(t, stored.AgentID, task.AgentID)
	if won[0] {
		assert.Equal(t, int64(1), stored.AgentID)
		assert.Equal(t, "linux/arm64", stored.Platform)
		stored.Platform = ""
		require.NoError(t, s.WorkflowUpdate(stored))
		assert.Equal(t, "linux/arm64", attemptStored(t, s, workflow.ID).Platform, "a write of the row leaves whose it is")
		_, err = s.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
		require.NoError(t, err)
		assert.Empty(t, attemptStored(t, s, workflow.ID).Platform)
	} else {
		assert.Equal(t, int64(2), stored.AgentID)
		assert.Empty(t, stored.Platform)
	}
}

// The end of an attempt against what its agent reports at the same time: a
// report taken is in the attempt kept, one refused is nowhere, and the next
// attempt has nothing of it.
func TestWorkflowAttemptEndRaces(t *testing.T) {
	const rounds = 30
	servers := attemptServers(t)
	s := servers[0]
	for i := range rounds {
		workflow := attemptGiven(t, s, 3)
		report := *workflow.Children[0]
		report.State, report.Finished, report.ExitCode = model.StatusFailure, 150, 3
		var taken bool
		var reportErr, endErr error
		atOnce(func() { taken, reportErr = servers[i%2].StepReport(&report, model.StatusRunning) },
			func() { _, endErr = servers[1-i%2].WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost) })
		require.NoError(t, reportErr)
		require.NoError(t, endErr)
		got := attemptStored(t, s, workflow.ID)
		require.Equal(t, model.StatusPending, got.Children[0].State)
		require.Zero(t, got.Children[0].ExitCode)
		attempts, err := s.WorkflowAttempts(workflow.PipelineID)
		require.NoError(t, err)
		require.Len(t, attempts, 1)
		want := model.StatusKilled
		if taken {
			want = model.StatusFailure
		}
		require.Equal(t, want, attempts[0].Steps[0].State, "taken: %t", taken)
	}
	for i := range rounds {
		workflow := attemptGiven(t, s, 1)
		done := *workflow
		done.State, done.Finished = model.StatusSuccess, 200
		var won bool
		var doneErr, endErr error
		var ended *model.Workflow
		atOnce(func() { won, doneErr = servers[i%2].WorkflowFinish(&done) },
			func() { ended, endErr = servers[1-i%2].WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost) })
		require.NoError(t, doneErr)
		require.NoError(t, endErr)
		require.Equal(t, won, ended.State == model.StatusSuccess, "its end or another attempt, not both")
		require.Equal(t, won, ended.Attempt == 1)
		require.Equal(t, ended, attemptStored(t, s, workflow.ID))
	}
	for i := range rounds {
		// two servers of a deploy that overlap: one attempt ends once
		workflow := attemptGiven(t, s, 2)
		var errs [2]error
		atOnce(func() { _, errs[0] = servers[0].WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost) },
			func() { _, errs[1] = servers[1].WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost) })
		require.NoError(t, errs[0], i)
		require.NoError(t, errs[1], i)
		require.Equal(t, 2, attemptStored(t, s, workflow.ID).Attempt)
		require.Equal(t, 2, attemptTask(t, s, workflow.ID).Attempt)
	}
}

// A report being written as the attempt ends is waited for, and kept with it.
func TestWorkflowAttemptEndWaitsForReport(t *testing.T) {
	servers := attemptServers(t)
	workflow := attemptGiven(t, servers[0], 2)
	report := servers[0].engine.NewSession()
	defer report.Close()
	require.NoError(t, report.Begin())
	_, err := report.Exec("UPDATE steps SET state = ?, finished = 150 WHERE id = ?", model.StatusSuccess, workflow.Children[0].ID)
	require.NoError(t, err)

	ended := make(chan error, 1)
	go func() {
		_, err := servers[1].WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
		ended <- err
	}()
	select {
	case err := <-ended:
		t.Fatalf("ended with the report half written: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	require.NoError(t, report.Commit())
	require.NoError(t, <-ended)
	attempts, err := servers[0].WorkflowAttempts(workflow.PipelineID)
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	assert.Equal(t, model.StatusSuccess, attempts[0].Steps[0].State)
	assert.Equal(t, model.StatusPending, attemptStored(t, servers[0], workflow.ID).Children[0].State)
}

// Deleted while its attempt ends, a workflow leaves nothing of the attempt.
func TestDeleteLeavesNoAttempt(t *testing.T) {
	servers := attemptServers(t)
	workflow := attemptGiven(t, servers[0], 1)
	// without steps, which both would wait for
	_, err := servers[0].engine.ID(workflow.Children[0].ID).Delete(new(model.Step))
	require.NoError(t, err)
	end := servers[0].engine.NewSession()
	defer end.Close()
	require.NoError(t, end.Begin())
	require.NoError(t, servers[0].attemptEnd(end, workflow, model.AttemptAgentLost, 200))

	deleted := make(chan error, 1)
	go func() {
		sess := servers[1].engine.NewSession()
		defer sess.Close()
		deleted <- retryWrite(func() error { return lockErr(servers[1].workflowsDelete(sess, workflow.PipelineID)) })
	}()
	time.Sleep(300 * time.Millisecond)
	require.NoError(t, end.Commit())
	require.NoError(t, <-deleted)
	left, err := servers[0].WorkflowAttempts(workflow.PipelineID)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// Each attempt of a step has its log: none adds to, or hides, that of another.
func TestLogOfAttempts(t *testing.T) {
	s := attemptServers(t)[0]
	step := attemptGiven(t, s, 1).Children[0]
	again := *step
	again.Attempt = 2
	lines := func(data string) []*model.LogEntry {
		return []*model.LogEntry{{StepID: step.ID, Line: 0, Data: []byte(data)}, {StepID: step.ID, Line: 1, Data: []byte(data)}}
	}
	read := func(step *model.Step) (data []string) {
		entries, err := s.LogFind(t.Context(), step)
		require.NoError(t, err)
		for _, e := range entries {
			data = append(data, string(e.Data))
		}
		return data
	}
	require.NoError(t, s.LogAppend(t.Context(), step, lines("first")))
	require.NoError(t, s.LogAppend(t.Context(), &again, lines("second")))
	require.NoError(t, s.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Line: 2, Data: []byte("late")}}))
	assert.Equal(t, []string{"first", "first", "late"}, read(step))
	assert.Equal(t, []string{"second", "second"}, read(&again))
	require.NoError(t, s.LogDelete(t.Context(), &again))
	assert.Empty(t, read(&again))
	assert.Len(t, read(step), 3)
}

// What the end of an attempt of a large workflow costs.
func BenchmarkWorkflowAttemptEnd(b *testing.B) {
	s, closer := newTestStore(b, new(model.Workflow), new(model.Step), new(model.Task), new(model.WorkflowAttempt),
		new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult))
	defer closer()
	workflow := &model.Workflow{PipelineID: 1, PID: 1, State: model.StatusRunning}
	for i := range 100 {
		workflow.Children = append(workflow.Children, &model.Step{
			UUID: fmt.Sprint(i), PipelineID: 1, PID: 2 + i, PPID: 1, State: model.StatusRunning, Started: 1,
		})
	}
	require.NoError(b, s.WorkflowsCreate([]*model.Workflow{workflow}))
	require.NoError(b, s.TaskInsert(&model.Task{ID: fmt.Sprint(workflow.ID)}))
	attempt := 1
	for b.Loop() {
		ended, err := s.WorkflowAttemptEnd(workflow.ID, attempt, model.AttemptAgentLost)
		require.NoError(b, err)
		attempt = ended.Attempt
	}
}

// What is read of the log of an attempt that is over is not kept.
func TestAttemptOverKeepsNoTests(t *testing.T) {
	s := attemptServers(t)[0]
	workflow := attemptGiven(t, s, 1)
	step := workflow.Children[0]
	_, err := s.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	for attempt, want := range map[int]bool{1: false, 2: true} {
		saved, err := s.StepTestsSave(t.Context(), step.ID, attempt, []*model.StepTests{{Framework: "mtr", Failed: attempt}}, nil)
		require.NoError(t, err)
		assert.Equal(t, want, saved)
		saved, err = s.StepCauseSave(t.Context(), attempt, &model.StepCause{StepID: step.ID, PipelineID: workflow.PipelineID, Kind: "k"})
		require.NoError(t, err)
		assert.Equal(t, want, saved)
	}
	tests, err := s.StepTestsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, tests, 1)
	assert.Equal(t, 2, tests[0].Failed)
}
