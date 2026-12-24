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
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// createTestRepo creates the repository of ID 1 the pipelines belong to.
func createTestRepo(t *testing.T, store *storage) {
	t.Helper()
	require.NoError(t, store.CreateRepo(&model.Repo{UserID: 1, FullName: "octocat/finish", Owner: "octocat", Name: "finish"}))
}

// Of two ends of a workflow written at once only the first is written.
func TestWorkflowFinish(t *testing.T) {
	store, closer := newTestStore(t, new(model.Workflow), new(model.Step))
	defer closer()

	workflow := &model.Workflow{PipelineID: 1, PID: 1, Name: "a", State: model.StatusRunning, Started: 1}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{workflow}))

	first := *workflow
	first.State, first.Finished = model.StatusKilled, 10
	won, err := store.WorkflowFinish(&first)
	require.NoError(t, err)
	assert.True(t, won)

	second := *workflow
	second.State, second.Finished = model.StatusSuccess, 20
	won, err = store.WorkflowFinish(&second)
	require.NoError(t, err)
	assert.False(t, won, "it ended already")

	got, err := store.WorkflowLoad(workflow.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusKilled, got.State)
	assert.Equal(t, int64(10), got.Finished)
	assert.Equal(t, int64(1), got.Started, "the other columns stay")
}

// A pipeline killed is not ended again; only status and finished are written.
func TestPipelineFinish(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Step))
	defer closer()

	createTestRepo(t, store)
	running := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusRunning, Branch: "main"}
	killed := &model.Pipeline{RepoID: 1, Number: 2, Status: model.StatusKilled, Finished: 5}
	require.NoError(t, store.CreatePipeline(running))
	require.NoError(t, store.CreatePipeline(killed))

	stale := *running
	stale.Status, stale.Finished, stale.Branch = model.StatusSuccess, 30, "stale"
	won, err := store.PipelineFinish(&stale)
	require.NoError(t, err)
	assert.True(t, won)
	got, err := store.GetPipeline(running.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSuccess, got.Status)
	assert.Equal(t, "main", got.Branch, "only status and finished are written")

	again := *killed
	again.Status, again.Finished = model.StatusSuccess, 40
	won, err = store.PipelineFinish(&again)
	require.NoError(t, err)
	assert.False(t, won)
	got, err = store.GetPipeline(killed.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusKilled, got.Status)
	assert.Equal(t, int64(5), got.Finished)
}

// The sweep finds the workflows left pending or running in pipelines killed
// or canceled long enough ago, by ID, a batch at most.
func TestWorkflowsLeftInCanceledPipelines(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step))
	defer closer()

	createTestRepo(t, store)
	killed := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusKilled, Finished: 100}
	canceled := &model.Pipeline{RepoID: 1, Number: 4, Status: model.StatusCanceled, Finished: 100}
	fresh := &model.Pipeline{RepoID: 1, Number: 3, Status: model.StatusKilled, Finished: 500}
	running := &model.Pipeline{RepoID: 1, Number: 2, Status: model.StatusRunning}
	for _, p := range []*model.Pipeline{killed, canceled, fresh, running} {
		require.NoError(t, store.CreatePipeline(p))
	}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{
		{PipelineID: killed.ID, PID: 1, Name: "finalizing", State: model.StatusRunning, Children: []*model.Step{
			{PipelineID: killed.ID, PID: 2, PPID: 1, Name: "logs", UUID: "logs", State: model.StatusRunning},
		}},
		{PipelineID: killed.ID, PID: 3, Name: "done", State: model.StatusKilled},
		{PipelineID: killed.ID, PID: 4, Name: "polled", State: model.StatusPending},
		{PipelineID: canceled.ID, PID: 1, Name: "polled-of-canceled", State: model.StatusPending},
		{PipelineID: fresh.ID, PID: 1, Name: "fresh", State: model.StatusRunning},
		{PipelineID: running.ID, PID: 1, Name: "active", State: model.StatusRunning},
	}))

	workflows, err := store.WorkflowsLeftInCanceledPipelines(200, 10)
	require.NoError(t, err)
	names := make([]string, 0, len(workflows))
	for _, w := range workflows {
		names = append(names, w.Name)
	}
	assert.Equal(t, []string{"finalizing", "polled", "polled-of-canceled"}, names, "the pipeline canceled after 200 is not old enough")
	require.Len(t, workflows[0].Children, 1)
	assert.Equal(t, "logs", workflows[0].Children[0].Name)

	workflows, err = store.WorkflowsLeftInCanceledPipelines(600, 10)
	require.NoError(t, err)
	assert.Len(t, workflows, 4)

	workflows, err = store.WorkflowsLeftInCanceledPipelines(600, 2)
	require.NoError(t, err)
	require.Len(t, workflows, 2, "a batch at most")
	assert.Equal(t, "finalizing", workflows[0].Name, "by ID")
}

// Init's writes: a pipeline is started only if still pending (a cancel
// claimed meanwhile stays), a workflow only if still pending (an Init
// retried, or a cancel's skip, stays); only status/state and started.
func TestStartWrites(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step))
	defer closer()

	createTestRepo(t, store)
	pending := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusPending, Branch: "main"}
	require.NoError(t, store.CreatePipeline(pending))
	stale := *pending
	stale.Status, stale.Started, stale.Branch = model.StatusRunning, 7, "stale"
	won, err := store.PipelineStart(&stale)
	require.NoError(t, err)
	assert.True(t, won)
	got, err := store.GetPipeline(pending.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusRunning, got.Status)
	assert.Equal(t, int64(7), got.Started)
	assert.Equal(t, "main", got.Branch, "only status and started")

	claimed := &model.Pipeline{RepoID: 1, Number: 2, Status: model.StatusKilled, Finished: 5, CancelInfo: &model.CancelInfo{CanceledByUser: "octocat"}}
	require.NoError(t, store.CreatePipeline(claimed))
	start := *claimed
	start.Status, start.Started, start.CancelInfo = model.StatusRunning, 7, nil
	won, err = store.PipelineStart(&start)
	require.NoError(t, err)
	assert.False(t, won)
	got, err = store.GetPipeline(claimed.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusKilled, got.Status, "the cancel stays")
	assert.Equal(t, "octocat", got.CancelInfo.CanceledByUser)

	workflow := &model.Workflow{PipelineID: pending.ID, PID: 1, Name: "a", State: model.StatusPending, AgentID: 3}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{workflow}))
	started := *workflow
	started.State, started.Started, started.AgentID = model.StatusRunning, 8, 0
	won, err = store.WorkflowStart(&started)
	require.NoError(t, err)
	assert.True(t, won)
	again := started
	again.Started = 9
	won, err = store.WorkflowStart(&again)
	require.NoError(t, err)
	assert.False(t, won, "running already")
	gotW, err := store.WorkflowLoad(workflow.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusRunning, gotW.State)
	assert.Equal(t, int64(8), gotW.Started)
	assert.Equal(t, int64(3), gotW.AgentID, "only state and started")
}

// The cancel's writes from the tree it read before the agents were told:
// a workflow skipped and a step ended only if still as read.
func TestCancelWrites(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step))
	defer closer()

	createTestRepo(t, store)
	pipeline := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusCanceled, Finished: 5}
	require.NoError(t, store.CreatePipeline(pipeline))
	pending := &model.Workflow{PipelineID: pipeline.ID, PID: 1, Name: "pending", State: model.StatusPending, Children: []*model.Step{
		{PipelineID: pipeline.ID, PID: 3, PPID: 1, Name: "a", UUID: "a", State: model.StatusPending},
		{PipelineID: pipeline.ID, PID: 4, PPID: 1, Name: "b", UUID: "b", State: model.StatusPending},
	}}
	started := &model.Workflow{PipelineID: pipeline.ID, PID: 2, Name: "started", State: model.StatusPending}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{pending, started}))

	// its agent started it meanwhile
	require.NoError(t, store.WorkflowUpdate(&model.Workflow{ID: started.ID, PipelineID: pipeline.ID, PID: 2, Name: "started", State: model.StatusRunning, Started: 3}))
	skip := *started
	skip.State, skip.Finished = model.StatusSkipped, 6
	won, err := store.WorkflowSkip(&skip)
	require.NoError(t, err)
	assert.False(t, won)
	got, err := store.WorkflowLoad(started.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusRunning, got.State, "its agent's start stays")

	skip = *pending
	skip.State, skip.Finished = model.StatusSkipped, 6
	won, err = store.WorkflowSkip(&skip)
	require.NoError(t, err)
	assert.True(t, won)

	steps, err := store.StepListFromWorkflowFind(pending)
	require.NoError(t, err)
	require.Len(t, steps, 2)
	// step b: its agent ran it meanwhile
	ran := *steps[1]
	ran.State, ran.Started, ran.Finished = model.StatusSuccess, 3, 4
	require.NoError(t, store.StepUpdate(&ran))
	for _, step := range steps {
		canceled := *step
		canceled.State = model.StatusCanceled
		won, err := store.StepFinish(&canceled, model.StatusPending)
		require.NoError(t, err)
		assert.Equal(t, step.Name == "a", won, "step %s", step.Name)
	}
	steps, err = store.StepListFromWorkflowFind(pending)
	require.NoError(t, err)
	assert.Equal(t, model.StatusCanceled, steps[0].State)
	assert.Equal(t, model.StatusSuccess, steps[1].State, "its agent's end stays")
	assert.Equal(t, int64(3), steps[1].Started)

	// a pipeline canceled whose polled workflow runs: killed, once
	killed := *pipeline
	killed.Status, killed.Finished = model.StatusKilled, 99
	won, err = store.PipelineCanceledKilled(&killed)
	require.NoError(t, err)
	assert.True(t, won)
	won, err = store.PipelineCanceledKilled(&killed)
	require.NoError(t, err)
	assert.False(t, won)
	gotP, err := store.GetPipeline(pipeline.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusKilled, gotP.Status)
	assert.Equal(t, int64(5), gotP.Finished, "only the status")
}

// Of a cancel and an end, or two cancels, only the first is written: only
// status, finished and cancel_info, and only from pending, running or
// blocked.
func TestPipelineCancel(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Step))
	defer closer()

	createTestRepo(t, store)
	running := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusRunning, Branch: "main"}
	require.NoError(t, store.CreatePipeline(running))

	first := *running
	first.Status, first.Finished, first.CancelInfo, first.Branch = model.StatusKilled, 10, &model.CancelInfo{CanceledByUser: "first"}, "stale"
	won, err := store.PipelineCancel(&first)
	require.NoError(t, err)
	assert.True(t, won)

	second := *running
	second.Status, second.Finished, second.CancelInfo = model.StatusKilled, 20, &model.CancelInfo{SupersededBy: 2}
	won, err = store.PipelineCancel(&second)
	require.NoError(t, err)
	assert.False(t, won, "canceled already")

	got, err := store.GetPipeline(running.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusKilled, got.Status)
	assert.Equal(t, int64(10), got.Finished)
	assert.Equal(t, "first", got.CancelInfo.CanceledByUser)
	assert.Equal(t, "main", got.Branch, "only the cancel's columns are written")

	ended := &model.Pipeline{RepoID: 1, Number: 2, Status: model.StatusSuccess, Finished: 5}
	require.NoError(t, store.CreatePipeline(ended))
	late := *ended
	late.Status, late.Finished = model.StatusKilled, 30
	won, err = store.PipelineCancel(&late)
	require.NoError(t, err)
	assert.False(t, won, "a pipeline that ended stays as it ended")
	got, err = store.GetPipeline(ended.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSuccess, got.Status)
}

// An agent's report of a step is written only if the step is still as
// read: a late one does not overwrite the end its workflow's kill wrote,
// nor write a killed step back to running. The kill ends a step not ended
// whatever its agent reported meanwhile.
func TestStepReport(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step))
	defer closer()

	step := &model.Step{PipelineID: 1, PID: 1, PPID: 1, Name: "a", UUID: "a", State: model.StatusPending}
	sess := store.engine.NewSession()
	defer sess.Close()
	require.NoError(t, store.stepCreate(sess, []*model.Step{step}))

	running := *step
	running.State, running.Started = model.StatusRunning, 3
	won, err := store.StepReport(&running, model.StatusPending)
	require.NoError(t, err)
	assert.True(t, won)

	// its workflow killed: the kill reads it pending, finds it running
	killed := *step
	killed.State, killed.Finished = model.StatusCanceled, 9
	won, err = store.StepFinish(&killed, model.StatusPending, model.StatusRunning)
	require.NoError(t, err)
	assert.True(t, won, "the kill ends a step its agent started meanwhile")

	late := running
	late.State, late.Finished, late.ExitCode = model.StatusSuccess, 10, 0
	won, err = store.StepReport(&late, model.StatusRunning)
	require.NoError(t, err)
	assert.False(t, won, "the late report loses")

	got, err := store.StepLoad(1, step.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusCanceled, got.State)
	assert.Equal(t, int64(3), got.Started, "the report's start stays")
	assert.Equal(t, int64(9), got.Finished)
}

// WorkflowsRunning lists the workflows running, by ID, a limit at most, a
// page after an ID.
func TestWorkflowsRunning(t *testing.T) {
	store, closer := newTestStore(t, new(model.Workflow))
	defer closer()

	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{
		{PipelineID: 1, PID: 1, Name: "first", State: model.StatusRunning},
		{PipelineID: 1, PID: 2, Name: "pending", State: model.StatusPending},
		{PipelineID: 1, PID: 3, Name: "done", State: model.StatusSuccess},
		{PipelineID: 2, PID: 1, Name: "second", State: model.StatusRunning},
	}))

	names := func(workflows []*model.Workflow) []string {
		got := make([]string, 0, len(workflows))
		for _, w := range workflows {
			got = append(got, w.Name)
		}
		return got
	}
	workflows, err := store.WorkflowsRunning(0, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"first", "second"}, names(workflows))

	workflows, err = store.WorkflowsRunning(0, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"first"}, names(workflows), "the limit at most, by ID")

	workflows, err = store.WorkflowsRunning(workflows[0].ID, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"second"}, names(workflows), "the next page")

	workflows, err = store.WorkflowsRunning(workflows[0].ID, 1)
	require.NoError(t, err)
	assert.Empty(t, workflows, "past the last")
}

func TestPipelinesLeftUnended(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step))
	defer closer()

	createTestRepo(t, store)
	unended := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusRunning}
	recent := &model.Pipeline{RepoID: 1, Number: 2, Status: model.StatusRunning}
	active := &model.Pipeline{RepoID: 1, Number: 3, Status: model.StatusRunning}
	ended := &model.Pipeline{RepoID: 1, Number: 4, Status: model.StatusSuccess}
	empty := &model.Pipeline{RepoID: 1, Number: 5, Status: model.StatusPending}
	blocked := &model.Pipeline{RepoID: 1, Number: 6, Status: model.StatusPending}
	for _, p := range []*model.Pipeline{unended, recent, active, ended, empty, blocked} {
		require.NoError(t, store.CreatePipeline(p))
	}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{
		{PipelineID: unended.ID, PID: 1, Name: "a", State: model.StatusSuccess, Finished: 100},
		{PipelineID: unended.ID, PID: 2, Name: "b", State: model.StatusFailure, Finished: 150},
		{PipelineID: recent.ID, PID: 1, Name: "c", State: model.StatusSuccess, Finished: 300},
		{PipelineID: active.ID, PID: 1, Name: "d", State: model.StatusSuccess, Finished: 100},
		{PipelineID: active.ID, PID: 2, Name: "e", State: model.StatusRunning},
		{PipelineID: ended.ID, PID: 1, Name: "f", State: model.StatusSuccess, Finished: 100},
		{PipelineID: blocked.ID, PID: 1, Name: "g", State: model.StatusBlocked},
	}))

	pipelines, err := store.PipelinesLeftUnended(200, 10)
	require.NoError(t, err)
	require.Len(t, pipelines, 1, "a workflow ended late, running or blocked, or none: not yet")
	assert.Equal(t, unended.ID, pipelines[0].ID)

	pipelines, err = store.PipelinesLeftUnended(400, 10)
	require.NoError(t, err)
	assert.Len(t, pipelines, 2)
	pipelines, err = store.PipelinesLeftUnended(400, 1)
	require.NoError(t, err)
	require.Len(t, pipelines, 1, "a batch at most")
	assert.Equal(t, unended.ID, pipelines[0].ID, "by ID")
}

func TestPipelinesLeftUnstarted(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.Task))
	defer closer()
	createTestRepo(t, store)
	const pending, running = model.StatusPending, model.StatusRunning
	add := func(status model.StatusValue, queued int, states ...model.StatusValue) int64 {
		t.Helper()
		p := &model.Pipeline{RepoID: 1, Status: status}
		require.NoError(t, store.CreatePipeline(p))
		for i, state := range states {
			w := &model.Workflow{PipelineID: p.ID, PID: i + 1, Name: "w", State: state}
			require.NoError(t, store.WorkflowsCreate([]*model.Workflow{w}))
			if i < queued {
				require.NoError(t, store.TaskInsert(&model.Task{ID: strconv.FormatInt(w.ID, 10), PipelineID: p.ID}))
			}
		}
		return p.ID
	}
	ids, err := store.PipelinesLeftUnstarted()
	require.NoError(t, err)
	assert.Empty(t, ids)

	left := []int64{
		add(pending, 1, pending, pending, pending), // told once
		add(model.StatusCreated, 0),
		add(pending, 0),
		add(running, 1, running, pending),
		add(model.StatusCreated, 0, pending),
	}
	add(pending, 2, pending, pending)
	add(running, 0, running) // its task is another's to see to
	add(model.StatusBlocked, 0)
	add(model.StatusBlocked, 0, model.StatusBlocked)
	add(model.StatusKilled, 0, pending)
	add(model.StatusSuccess, 0)
	ids, err = store.PipelinesLeftUnstarted()
	require.NoError(t, err)
	assert.Equal(t, left, ids)
}

func TestPipelineErrorsUpdate(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()
	createTestRepo(t, store)
	for status, writes := range map[model.StatusValue]bool{model.StatusRunning: true, model.StatusPending: true, model.StatusKilled: false} {
		p := &model.Pipeline{RepoID: 1, Status: status, Message: "is"}
		require.NoError(t, store.CreatePipeline(p))
		won, err := store.PipelineErrorsUpdate(&model.Pipeline{ID: p.ID, Message: "was", Errors: []*pipeline_errors.PipelineError{{Message: "broken"}}})
		require.NoError(t, err)
		assert.Equal(t, writes, won, status)
		now, err := store.GetPipeline(p.ID)
		require.NoError(t, err)
		assert.Equal(t, writes, len(now.Errors) == 1, status)
		assert.Equal(t, status, now.Status)
		assert.Equal(t, "is", now.Message)
	}
}

// The end of what never ran is written alone, and only while it did not start or end.
func TestEndUnstarted(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step))
	defer closer()
	createTestRepo(t, store)
	for status, writes := range map[model.StatusValue]bool{
		model.StatusCreated: true, model.StatusPending: true,
		model.StatusRunning: false, model.StatusBlocked: false, model.StatusKilled: false,
	} {
		p := &model.Pipeline{RepoID: 1, Status: status, Message: "is", CancelInfo: &model.CancelInfo{CanceledByUser: "octocat"}}
		require.NoError(t, store.CreatePipeline(p))
		won, err := store.PipelineEndUnstarted(&model.Pipeline{
			ID: p.ID, Status: model.StatusError, Started: 5, Finished: 6,
			Message: "was", Errors: []*pipeline_errors.PipelineError{{Message: "broken"}},
		})
		require.NoError(t, err)
		assert.Equal(t, writes, won, status)
		now, err := store.GetPipeline(p.ID)
		require.NoError(t, err)
		assert.Equal(t, "is", now.Message)
		assert.Equal(t, p.CancelInfo, now.CancelInfo)
		if writes {
			assert.Equal(t, model.StatusError, now.Status)
			assert.Equal(t, []int64{5, 6}, []int64{now.Started, now.Finished})
			assert.Len(t, now.Errors, 1)
		} else {
			assert.Equal(t, status, now.Status)
			assert.Empty(t, now.Errors)
		}

		w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "is", State: status}
		require.NoError(t, store.WorkflowsCreate([]*model.Workflow{w}))
		end := *w
		end.Name, end.State, end.Error, end.Finished = "was", model.StatusError, "broken", 6
		won, err = store.WorkflowEndUnstarted(&end)
		require.NoError(t, err)
		assert.Equal(t, status == model.StatusPending, won, status)
		got, err := store.WorkflowLoad(w.ID)
		require.NoError(t, err)
		assert.Equal(t, "is", got.Name)
		if won {
			assert.Equal(t, model.StatusError, got.State)
			assert.Equal(t, "broken", got.Error)
			assert.Equal(t, int64(6), got.Finished)
		} else {
			assert.Equal(t, status, got.State)
			assert.Empty(t, got.Error)
		}
	}
}

// What a pipeline took over is written with its end, or before it while it
// runs, and never after.
func TestPipelineReused(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Step))
	defer closer()
	createTestRepo(t, store)
	p := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusRunning, Branch: "main"}
	require.NoError(t, store.CreatePipeline(p))
	state := func() model.StatusValue {
		got, err := store.GetPipeline(p.ID)
		require.NoError(t, err)
		assert.Equal(t, "main", got.Branch)
		return got.ReusedWorkflows[0].State
	}
	write := func(state model.StatusValue, update func(*model.Pipeline) (bool, error)) bool {
		c := *p
		c.Branch, c.Status = "stale", model.StatusSuccess
		c.ReusedWorkflows = []*model.ReusedWorkflow{{Name: "slow", State: state}}
		won, err := update(&c)
		require.NoError(t, err)
		return won
	}
	assert.True(t, write(model.StatusRunning, store.PipelineReusedUpdate))
	assert.Equal(t, model.StatusRunning, state())
	// of two ends at once, the one that read less does not take the other back
	both := func(x, y model.StatusValue) *model.Pipeline {
		return &model.Pipeline{ID: p.ID, ReusedWorkflows: []*model.ReusedWorkflow{{WorkflowID: 1, State: x}, {WorkflowID: 2, State: y}}}
	}
	for _, c := range []*model.Pipeline{both(model.StatusSuccess, model.StatusFailure), both(model.StatusSuccess, model.StatusRunning)} {
		won, err := store.PipelineReusedUpdate(c)
		require.NoError(t, err)
		assert.True(t, won)
	}
	got, err := store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusFailure, got.ReusedWorkflows[1].State)

	assert.True(t, write(model.StatusSuccess, store.PipelineFinish))
	assert.Equal(t, model.StatusSuccess, state())
	assert.False(t, write(model.StatusFailure, store.PipelineReusedUpdate))
	assert.Equal(t, model.StatusSuccess, state())
}

// superseded_by is written by its own writer only, and takes a workflow out
// of the statuses to send again.
func TestWorkflowsSupersede(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.ForgeStatus))
	defer closer()
	createTestRepo(t, store)
	p := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusRunning}
	require.NoError(t, store.CreatePipeline(p))
	workflows := []*model.Workflow{
		{PipelineID: p.ID, PID: 1, Name: "a", State: model.StatusFailure}, {PipelineID: p.ID, PID: 2, Name: "b", State: model.StatusRunning},
	}
	require.NoError(t, store.WorkflowsCreate(workflows))
	a, b := workflows[0], workflows[1]
	supersede := func(was map[int64]int64, by int64, want bool) error {
		won, err := store.WorkflowsSupersede(was, by)
		assert.Equal(t, want, won)
		return err
	}

	require.NoError(t, supersede(map[int64]int64{a.ID: 0}, 7, true))
	require.NoError(t, supersede(nil, 9, true))
	require.NoError(t, supersede(map[int64]int64{b.ID: 0, a.ID: 0}, 8, false), "a was restarted since: neither is written")
	a.Error = "written by a copy read before"
	require.NoError(t, store.WorkflowUpdate(a))
	byID, err := store.WorkflowsByID(a.ID, b.ID, 999)
	require.NoError(t, err)
	require.Len(t, byID, 2)
	assert.Equal(t, int64(7), byID[a.ID].SupersededBy)
	assert.Equal(t, a.Error, byID[a.ID].Error)
	assert.Zero(t, byID[b.ID].SupersededBy)
	assert.Equal(t, []int64{b.ID}, candidateIDs(t, store, 0, 0, 10))

	require.NoError(t, store.WorkflowsSupersedeUndo(map[int64]int64{a.ID: 5}, 6), "not its own")
	assert.Equal(t, []int64{b.ID}, candidateIDs(t, store, 0, 0, 10))
	require.NoError(t, store.WorkflowsSupersedeUndo(map[int64]int64{a.ID: 0}, 7))
	assert.Equal(t, []int64{b.ID, a.ID}, candidateIDs(t, store, 0, 0, 10))
}

// Only the restarts of failed workflows newer than the pipeline that may still
// wait for a workflow are read.
func TestRestartsTakingOver(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Step))
	defer closer()
	createTestRepo(t, store)
	create := func(repo int64, status model.StatusValue, partial bool) *model.Pipeline {
		p := &model.Pipeline{RepoID: repo, Status: status, PartialRestart: partial, ReusedWorkflows: []*model.ReusedWorkflow{{Name: "slow"}}}
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	create(1, model.StatusRunning, true) // older
	from := create(1, model.StatusRunning, false)
	want := []int64{create(1, model.StatusPending, true).ID, create(1, model.StatusRunning, true).ID, create(1, model.StatusKilled, true).ID}
	create(1, model.StatusRunning, false)
	create(1, model.StatusFailure, true)
	other := &model.Repo{UserID: 1, FullName: "o/other", Owner: "o", Name: "other", ForgeRemoteID: "other"}
	require.NoError(t, store.CreateRepo(other))
	create(other.ID, model.StatusRunning, true)
	got, err := store.RestartsTakingOver(1, from.ID)
	require.NoError(t, err)
	ids := make([]int64, 0, len(got))
	for _, p := range got {
		ids = append(ids, p.ID)
		assert.Equal(t, "slow", p.ReusedWorkflows[0].Name)
	}
	assert.ElementsMatch(t, want, ids)
}

// The longest digest there is, of sha512, fits.
func TestStepReportImageDigest(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step))
	defer closer()
	step := &model.Step{PipelineID: 1, PID: 1, PPID: 1, Name: "a", UUID: "a", State: model.StatusRunning}
	sess := store.engine.NewSession()
	defer sess.Close()
	require.NoError(t, store.stepCreate(sess, []*model.Step{step}))

	ended := *step
	ended.State, ended.ImageDigest = model.StatusSuccess, "sha512:"+strings.Repeat("a", 128)
	won, err := store.StepReport(&ended, model.StatusRunning)
	require.NoError(t, err)
	assert.True(t, won)
	got, err := store.StepLoad(1, step.ID)
	require.NoError(t, err)
	assert.Equal(t, ended.ImageDigest, got.ImageDigest)
}
