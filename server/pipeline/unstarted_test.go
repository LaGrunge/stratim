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

//go:build test

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// unstarted are pipelines and a server that sweeps them.
type unstarted struct {
	*testing.T
	store store.Store
	repo  *model.Repo
	end   WorkflowEnd
	sweep unstartedSweep
	// told are the events and statuses of what ended.
	told     *recordedEvents
	statuses *recordedStatuses
	jobs     *recordedJobs
}

func newUnstarted(t *testing.T) *unstarted {
	t.Helper()
	u := &unstarted{T: t, store: newMigratedStore(t), repo: &model.Repo{UserID: 1, FullName: "o/r", Owner: "o", Name: "r", Branch: "main"}}
	require.NoError(t, u.store.CreateRepo(u.repo))
	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil).Maybe()
	sched.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	withScheduler(t, sched)
	u.told, u.statuses, u.jobs = &recordedEvents{}, &recordedStatuses{}, &recordedJobs{}
	u.end = WorkflowEnd{Store: u.store, Publisher: u.told, Statuses: u.statuses, Jobs: u.jobs}
	return u
}

// toldOf gives what the events told last of the pipeline, "" if nothing.
func (u *unstarted) toldOf(id int64) model.StatusValue {
	var last model.StatusValue
	for _, p := range u.told.pipelines {
		if p.ID == id {
			last = p.Status
		}
	}
	return last
}

// add stores a pipeline with workflows of these states, and a task of each whose
// state is in queued.
func (u *unstarted) add(status model.StatusValue, queued []int, states ...model.StatusValue) *model.Pipeline {
	u.Helper()
	p := &model.Pipeline{RepoID: u.repo.ID, Status: status, Branch: "main", Event: model.EventPush}
	require.NoError(u, u.store.CreatePipeline(p))
	for i, state := range states {
		p.Workflows = append(p.Workflows, &model.Workflow{
			PipelineID: p.ID, PID: 10 * (i + 1), Name: fmt.Sprint("w", i), State: state,
			Children: []*model.Step{{UUID: fmt.Sprintf("%d-%d", p.ID, i), PipelineID: p.ID, PPID: 10 * (i + 1), PID: 10*(i+1) + 1, State: state}},
		})
	}
	if len(p.Workflows) > 0 {
		require.NoError(u, u.store.WorkflowsCreate(p.Workflows))
	}
	for _, i := range queued {
		require.NoError(u, u.store.TaskInsert(&model.Task{ID: fmt.Sprint(p.Workflows[i].ID), PipelineID: p.ID}))
	}
	return p
}

func (u *unstarted) run(times int) {
	u.Helper()
	for range times {
		require.NoError(u, u.sweep.run(u.Context(), u.end))
	}
}

func (u *unstarted) load(id int64) *model.Pipeline {
	u.Helper()
	p, err := u.store.GetPipeline(id)
	require.NoError(u, err)
	p.Workflows, err = u.store.WorkflowGetTree(p)
	require.NoError(u, err)
	return p
}

// A pipeline that was stored and did not reach the queue ends with an error that says
// so; one that did, or that waits for an approval, stays as it is.
func TestSweepUnstarted(t *testing.T) {
	const pending, running, success = model.StatusPending, model.StatusRunning, model.StatusSuccess
	u := newUnstarted(t)
	left := map[string]*model.Pipeline{
		"created":                       u.add(model.StatusCreated, nil),
		"created with workflows":        u.add(model.StatusCreated, nil, pending),
		"pending without workflows":     u.add(pending, nil),
		"pending, none queued":          u.add(pending, nil, pending, pending),
		"pending, one of two is queued": u.add(pending, []int{0}, pending, pending),
	}
	stay := map[string]*model.Pipeline{
		"queued":                     u.add(pending, []int{0, 1}, pending, pending),
		"runs":                       u.add(running, []int{0, 1}, running, pending),
		"blocked":                    u.add(model.StatusBlocked, nil, model.StatusBlocked),
		"blocked, without workflows": u.add(model.StatusBlocked, nil),
		"ended":                      u.add(model.StatusKilled, nil, pending),
	}
	started := u.add(running, []int{0}, running, pending, success)

	u.run(1)
	for name, p := range left {
		assert.Equal(t, p.Status, u.load(p.ID).Status, "%s: it may be on its way", name)
	}
	u.run(1)
	for name, p := range left {
		t.Run(name, func(t *testing.T) {
			now := u.load(p.ID)
			assert.Equal(t, model.StatusError, now.Status)
			assert.NotZero(t, now.Finished)
			require.Len(t, now.Errors, 1)
			assert.Equal(t, ErrNotStarted.Error(), now.Errors[0].Message)
			assert.Equal(t, model.StatusError, u.toldOf(p.ID))
			assert.Contains(t, u.statuses.pipelines, p.ID)
			assert.Contains(t, u.jobs.pipelines, p.ID)
			for _, w := range now.Workflows {
				assert.Equal(t, model.StatusError, w.State)
				assert.Equal(t, ErrNotStarted.Error(), w.Error)
				assert.True(t, w.Children[0].State.IsDone())
			}
		})
	}
	for name, p := range stay {
		now := u.load(p.ID)
		assert.Equal(t, p.Status, now.Status, name)
		assert.Empty(t, u.toldOf(p.ID), name)
		assert.NotContains(t, u.statuses.pipelines, p.ID, name)
		for i, w := range now.Workflows {
			assert.Equal(t, p.Workflows[i].State, w.State, name)
		}
	}
	tasks, err := u.store.TaskList()
	require.NoError(t, err)
	assert.Len(t, tasks, 5, "that of a pipeline that ended is gone")

	now := u.load(started.ID)
	assert.Equal(t, running, now.Status, "what did reach the queue goes on")
	assert.Equal(t, running, now.Workflows[0].State)
	assert.Equal(t, model.StatusError, now.Workflows[1].State)
	assert.Equal(t, ErrNotStarted.Error(), now.Workflows[1].Error)
	require.Len(t, now.Errors, 1, "the pipeline tells why")
	assert.Equal(t, ErrNotStarted.Error(), now.Errors[0].Message)
	assert.Equal(t, running, u.toldOf(started.ID))
	assert.Equal(t, [][2]int64{{started.ID, now.Workflows[1].ID}}, u.statuses.workflows)

	ids, err := u.store.PipelinesLeftUnstarted()
	require.NoError(t, err)
	assert.Empty(t, ids)
}

// What a pipeline ends with, some of whose workflows never reached the queue, is an
// error whatever became of the others: neither a success nor canceled.
func TestSweepUnstartedOfEnded(t *testing.T) {
	for _, state := range []model.StatusValue{model.StatusFailure, model.StatusSuccess} {
		t.Run(string(state), func(t *testing.T) {
			u := newUnstarted(t)
			p := u.add(model.StatusRunning, nil, state, model.StatusPending, model.StatusPending)
			u.run(2)
			now := u.load(p.ID)
			assert.Equal(t, model.StatusError, now.Status)
			assert.Equal(t, state, now.Workflows[0].State)
			require.Len(t, now.Errors, 1, "once")
			assert.Equal(t, ErrNotStarted.Error(), now.Errors[0].Message)
			assert.Equal(t, model.StatusError, u.toldOf(p.ID))
			assert.Len(t, u.statuses.workflows, 2)
		})
	}

	// one started and ended with an error of its own, the pipeline not told to run yet
	u := newUnstarted(t)
	p := u.add(model.StatusPending, nil, model.StatusError, model.StatusPending)
	ran := *p.Workflows[0]
	ran.Started, ran.Finished = 1, 2
	require.NoError(t, u.store.WorkflowUpdate(&ran))
	u.run(2)
	assert.Equal(t, model.StatusError, u.load(p.ID).Status)
	assert.Equal(t, [][2]int64{{p.ID, p.Workflows[1].ID}}, u.statuses.workflows, "only that one is told")
	assert.Empty(t, u.statuses.pipelines)
}

// A workflow that depends on one that never reached the queue waits until the sweep
// ended that, and does not run then.
func TestSweepUnstartedTellsDependents(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusRunning, nil, model.StatusSuccess, model.StatusPending, model.StatusPending)
	test, deploy := fmt.Sprint(p.Workflows[1].ID), fmt.Sprint(p.Workflows[2].ID)
	require.NoError(t, u.store.TaskInsert(&model.Task{ID: deploy, PipelineID: p.ID, Dependencies: []string{test}, DepStatus: make(map[string]model.StatusValue)}))
	q, err := queue.New(t.Context(), queue.Config{Backend: queue.TypeMemory, Store: u.store})
	require.NoError(t, err)
	server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), u.store, q, memory.New())
	poll := func(wait time.Duration) *model.Task {
		ctx, cancel := context.WithTimeout(t.Context(), wait)
		defer cancel()
		task, _ := q.Poll(ctx, 1, false, func(*model.Task) (bool, int) { return true, 1 })
		return task
	}
	require.Nil(t, poll(500*time.Millisecond))
	u.run(2)
	task := poll(5 * time.Second)
	require.NotNil(t, task)
	assert.Equal(t, deploy, task.ID)
	assert.False(t, task.ShouldRun())
}

// failingStore calls before with each workflow whose end is written, which fails if
// that does.
type failingStore struct {
	store.Store
	before func(*model.Workflow) error
}

func (s *failingStore) WorkflowEndUnstarted(w *model.Workflow) (bool, error) {
	if err := s.before(w); err != nil {
		return false, err
	}
	return s.Store.WorkflowEndUnstarted(w)
}

// What cannot be ended does not keep the others from it, and is tried again.
func TestSweepUnstartedGoesOn(t *testing.T) {
	u := newUnstarted(t)
	first, second := u.add(model.StatusPending, nil, model.StatusPending), u.add(model.StatusPending, nil, model.StatusPending)
	part := u.add(model.StatusRunning, nil, model.StatusSuccess, model.StatusPending, model.StatusPending)
	away := errors.New("away")
	broken := map[int64]bool{first.Workflows[0].ID: true, part.Workflows[1].ID: true}
	u.end.Store = &failingStore{u.store, func(w *model.Workflow) error {
		if broken[w.ID] {
			return away
		}
		return nil
	}}
	u.run(2)
	assert.Equal(t, model.StatusPending, u.load(first.ID).Status)
	assert.Equal(t, model.StatusError, u.load(second.ID).Status)
	now := u.load(part.ID)
	assert.Equal(t, model.StatusRunning, now.Status)
	assert.Equal(t, model.StatusPending, now.Workflows[1].State)
	assert.Equal(t, model.StatusError, now.Workflows[2].State)
	require.ErrorIs(t, EndUnstarted(t.Context(), u.end, part.ID, false, ErrNotStarted), away)

	clear(broken)
	u.run(1)
	assert.Equal(t, model.StatusError, u.load(first.ID).Status)
	now = u.load(part.ID)
	assert.Equal(t, model.StatusError, now.Status)
	assert.Len(t, now.Errors, 1, "told once")
}

// canceled are the workflows the queue was told are killed.
func (u *unstarted) canceled() (ids []string) {
	sched, ok := server.Config.Services.Scheduler.(*scheduler_mocks.MockScheduler)
	require.True(u, ok)
	for _, call := range sched.Calls {
		if call.Method == "CancelWorkflows" {
			told, ok := call.Arguments.Get(1).([]string)
			require.True(u, ok)
			ids = append(ids, told...)
		}
	}
	return ids
}

// One that an agent starts just as it is to be ended goes on, and so does its
// pipeline; the queue is told of the others only.
func TestEndUnstartedThatStarts(t *testing.T) {
	for name, queued := range map[string][]int{"no task": nil, "queued": {0}} {
		t.Run(name, func(t *testing.T) {
			u := newUnstarted(t)
			p := u.add(model.StatusPending, queued, model.StatusPending, model.StatusPending)
			starts, lost := p.Workflows[0], p.Workflows[1]
			u.end.Store = &failingStore{u.store, func(w *model.Workflow) error {
				assert.Empty(t, u.canceled(), "told once written")
				if w.ID != starts.ID {
					return nil
				}
				run := *starts
				run.State, run.Started = model.StatusRunning, 1
				won, err := u.store.WorkflowStart(&run)
				assert.True(t, won)
				return err
			}}
			require.NoError(t, EndUnstarted(t.Context(), u.end, p.ID, false, ErrNotStarted))
			assert.Equal(t, []string{fmt.Sprint(lost.ID)}, u.canceled())
			now := u.load(p.ID)
			assert.False(t, now.Status.IsDone())
			assert.Equal(t, model.StatusRunning, now.Workflows[0].State)
			assert.Empty(t, now.Workflows[0].Error)
			assert.Equal(t, model.StatusError, now.Workflows[1].State)
			require.Len(t, now.Errors, 1)
			assert.Equal(t, ErrNotStarted.Error(), now.Errors[0].Message)
			assert.Equal(t, [][2]int64{{p.ID, lost.ID}}, u.statuses.workflows)
		})
	}
}

// One that ran before, its only workflow given out again and never queued, ends.
func TestEndUnstartedAgain(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusRunning, nil, model.StatusPending)
	require.NoError(t, EndUnstarted(t.Context(), u.end, p.ID, false, ErrNotStarted))
	now := u.load(p.ID)
	assert.Equal(t, model.StatusError, now.Status)
	require.Len(t, now.Errors, 1)
	assert.Equal(t, model.StatusError, u.toldOf(p.ID))
}

// A pipeline canceled just as it is to be ended stays canceled, and nothing else is
// told of it.
func TestEndUnstartedThatIsCanceled(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusPending, nil, model.StatusPending)
	u.end.Store = &failingStore{u.store, func(*model.Workflow) error {
		now, err := u.store.GetPipeline(p.ID)
		require.NoError(t, err)
		now.Status, now.CancelInfo = model.StatusKilled, &model.CancelInfo{CanceledByUser: "octocat"}
		return u.store.UpdatePipeline(now)
	}}
	require.NoError(t, EndUnstarted(t.Context(), u.end, p.ID, false, ErrNotStarted))
	now := u.load(p.ID)
	assert.Equal(t, model.StatusKilled, now.Status)
	require.NotNil(t, now.CancelInfo)
	assert.Equal(t, "octocat", now.CancelInfo.CanceledByUser)
	assert.Empty(t, now.Errors)
	assert.Empty(t, u.told.pipelines)
	assert.Empty(t, u.statuses.pipelines)
}

// A pipeline that an agent tells to run just as it is to be ended, though its workflow
// ended before, ends by that, which is told.
func TestEndUnstartedThatIsToldToRun(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusPending, nil, model.StatusPending)
	u.end.Store = &failingStore{u.store, func(*model.Workflow) error {
		won, err := u.store.PipelineStart(&model.Pipeline{ID: p.ID, Status: model.StatusRunning, Started: 1})
		assert.True(t, won)
		return err
	}}
	require.NoError(t, EndUnstarted(t.Context(), u.end, p.ID, false, ErrNotStarted))
	now := u.load(p.ID)
	assert.Equal(t, model.StatusError, now.Status)
	require.Len(t, now.Errors, 1)
	assert.Equal(t, ErrNotStarted.Error(), now.Errors[0].Message)
	assert.Equal(t, [][2]int64{{p.ID, p.Workflows[0].ID}}, u.statuses.workflows)
	assert.Equal(t, model.StatusError, u.toldOf(p.ID))
}

// The pipeline tells why before the queue is told: what depends on the lost workflow
// may end the pipeline at once.
func TestEndUnstartedTellsWhyFirst(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusRunning, []int{2}, model.StatusSuccess, model.StatusPending, model.StatusPending)
	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().CancelWorkflows(mock.Anything, []string{fmt.Sprint(p.Workflows[1].ID)}, false).RunAndReturn(
		func(ctx context.Context, _ []string, _ bool) ([]string, error) {
			dependent := *p.Workflows[2]
			dependent.State, dependent.Finished = model.StatusSkipped, 1
			won, err := u.store.WorkflowSkip(&dependent)
			require.NoError(t, err)
			require.True(t, won)
			require.NoError(t, u.end.EndPipeline(ctx, log.Logger, u.repo, u.load(p.ID)))
			require.True(t, u.load(p.ID).Status.IsDone())
			return nil, nil
		},
	).Once()
	withScheduler(t, sched)
	require.NoError(t, EndUnstarted(t.Context(), u.end, p.ID, false, ErrNotStarted))
	now := u.load(p.ID)
	assert.Equal(t, model.StatusError, now.Status)
	require.Len(t, now.Errors, 1)
	assert.Equal(t, ErrNotStarted.Error(), now.Errors[0].Message)
}

// endingStore calls end as the task of a workflow is looked for.
type endingStore struct {
	store.Store
	end func(id string)
}

func (s *endingStore) TaskGet(id string) (*model.Task, error) {
	s.end(id)
	return s.Store.TaskGet(id)
}

// A workflow that ends well, or is given out again, just as its task is looked for is
// not taken for lost: the queue is not told that it was killed.
func TestEndUnstartedThatEndsMeanwhile(t *testing.T) {
	for name, change := range map[string]func(store.Store, *model.Workflow) error{
		"ended": func(s store.Store, w *model.Workflow) error {
			w.State, w.Started, w.Finished = model.StatusSuccess, 1, 2
			return s.WorkflowUpdate(w)
		},
		"another attempt": func(s store.Store, w *model.Workflow) error {
			_, err := s.WorkflowAttemptEnd(w.ID, w.Attempt, model.AttemptAgentLost)
			return err
		},
	} {
		for _, first := range []model.StatusValue{model.StatusSuccess, model.StatusPending} {
			t.Run(name+", the other "+string(first), func(t *testing.T) {
				u := newUnstarted(t)
				p := u.add(model.StatusRunning, []int{0, 1}, first, model.StatusPending)
				last := p.Workflows[1]
				u.end.Store = &endingStore{u.store, func(id string) {
					if id != fmt.Sprint(last.ID) {
						return
					}
					now, err := u.store.WorkflowLoad(last.ID)
					require.NoError(t, err)
					require.NoError(t, change(u.store, now))
					require.NoError(t, u.store.TaskDelete(id))
				}}
				require.NoError(t, EndUnstarted(t.Context(), u.end, p.ID, false, ErrNotStarted))
				assert.Empty(t, u.canceled())
				now := u.load(p.ID)
				assert.Equal(t, model.StatusRunning, now.Status)
				assert.Empty(t, now.Errors)
				assert.NotEqual(t, model.StatusError, now.Workflows[1].State)
			})
		}
	}
}

// One that waits for an approval is not ended, whoever asks.
func TestEndUnstartedBlocked(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusBlocked, nil)
	require.NoError(t, EndUnstarted(t.Context(), u.end, p.ID, false, ErrNotStarted))
	assert.Equal(t, model.StatusBlocked, u.load(p.ID).Status)
}

// A run ends so many at most, and the next those left.
func TestSweepUnstartedBatch(t *testing.T) {
	u := newUnstarted(t)
	for range SweepBatch + 1 {
		u.add(model.StatusCreated, nil)
	}
	left := func() int {
		ids, err := u.store.PipelinesLeftUnstarted()
		require.NoError(t, err)
		return len(ids)
	}
	u.run(1)
	assert.Equal(t, SweepBatch+1, left())
	u.run(1)
	assert.Equal(t, 1, left())
	u.run(1)
	assert.Zero(t, left(), "it was seen before")
}

// One that got there between two sweeps is not ended by the second.
func TestSweepUnstartedMeanwhile(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusPending, nil, model.StatusPending)
	u.run(1)
	require.NoError(t, u.store.TaskInsert(&model.Task{ID: fmt.Sprint(p.Workflows[0].ID), PipelineID: p.ID}))
	u.run(2)
	assert.Equal(t, model.StatusPending, u.load(p.ID).Status)
}

// The failed workflows of a pipeline can be restarted again if their restart did not
// reach the queue.
func TestSweepUnstartedRestart(t *testing.T) {
	for _, stored := range []bool{true, false} { // its workflows are
		t.Run(fmt.Sprintf("workflows stored: %t", stored), func(t *testing.T) { testUnstartedRestart(t, stored) })
	}
}

func testUnstartedRestart(t *testing.T, stored bool) {
	t.Helper()
	u := newUnstarted(t)
	shared := &sharedPipelines{store: u.store, repo: u.repo}
	shared.create(t)
	shared.rerun.State = model.StatusPending
	if !stored {
		shared.rerun.PipelineID = u.add(model.StatusKilled, nil).ID
	}
	require.NoError(t, u.store.WorkflowUpdate(shared.rerun))
	shared.restarted.Status = model.StatusPending
	require.NoError(t, u.store.UpdatePipeline(shared.restarted))
	require.NoError(t, u.store.TaskInsert(&model.Task{ID: fmt.Sprint(shared.slow.ID)}))
	u.run(2)
	require.Equal(t, model.StatusError, u.load(shared.restarted.ID).Status)
	source, err := findRestartSource(u.store, u.repo, u.load(shared.original.ID))
	require.NoError(t, err)
	assert.NoError(t, source.refusal(shared.original))
}

// What passed in a restart that lost another of its workflows is not run again: the
// next restart goes on from it.
func TestSweepUnstartedPartOfRestart(t *testing.T) {
	u := newUnstarted(t)
	original := u.add(model.StatusFailure, nil, model.StatusFailure, model.StatusFailure)
	restarted := &model.Pipeline{RepoID: u.repo.ID, Status: model.StatusRunning, Branch: "main", Event: model.EventPush, PartialRestart: true, Parent: original.Number}
	require.NoError(t, u.store.CreatePipeline(restarted))
	require.NoError(t, u.store.WorkflowsCreate([]*model.Workflow{
		{PipelineID: restarted.ID, PID: 1, Name: "w0", State: model.StatusSuccess, Started: 1, Finished: 2},
		{PipelineID: restarted.ID, PID: 2, Name: "w1", State: model.StatusPending},
	}))
	won, err := u.store.WorkflowsSupersede(map[int64]int64{original.Workflows[0].ID: 0, original.Workflows[1].ID: 0}, restarted.Number)
	require.NoError(t, err)
	require.True(t, won)
	u.run(2)
	require.Equal(t, model.StatusError, u.load(restarted.ID).Status)

	for _, asked := range []*model.Pipeline{original, restarted} {
		source, err := findRestartSource(u.store, u.repo, u.load(asked.ID))
		require.NoError(t, err)
		require.NoError(t, source.refusal(asked))
		assert.Equal(t, restarted.ID, source.pipeline.ID)
		items := []*builder.Item{item("w0", nil), item("w1", nil, "w0")}
		plan, err := planRestart(source.workflows, items)
		require.NoError(t, err)
		assert.Equal(t, []string{workflowKey("w1", nil)}, itemNames(plan.filter(items)))
		assert.Equal(t, []string{workflowKey("w0", nil)}, reusedNames(plan))
	}
}

// hookedConfigs calls hook as the config of a pipeline is stored.
type hookedConfigs struct {
	store.Store
	hook func()
}

func (s *hookedConfigs) ConfigPersist(*model.Config) (*model.Config, error) {
	s.hook()
	return nil, errors.New("no room")
}

// A pipeline that is only being created, restarted or approved is left alone, however
// long that takes.
func TestSweepLeavesWhatIsBeingCreated(t *testing.T) {
	u := newUnstarted(t)
	require.NoError(t, u.store.CreateUser(&model.User{ID: 1, Login: "octocat"}))
	old := u.add(model.StatusFailure, nil)
	blocked := u.add(model.StatusBlocked, nil)
	manager := manager_mocks.NewMockManager(t)
	previous := server.Config.Services.Manager
	server.Config.Services.Manager = manager
	t.Cleanup(func() { server.Config.Services.Manager = previous })
	swept := 0
	sweep := func() {
		ids, err := u.store.PipelinesLeftUnstarted()
		require.NoError(t, err)
		require.Len(t, ids, 1)
		u.run(3)
		assert.Empty(t, u.sweep.seen)
		assert.False(t, u.load(ids[0]).Status.IsDone())
		swept++
	}
	configs := config_service_mocks.NewMockService(t)
	files := []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte("steps: []")}}
	configs.EXPECT().Fetch(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(files, nil)
	manager.EXPECT().ConfigServiceOf(mock.Anything).Return(configs)
	approving := false
	manager.EXPECT().ForgeFromRepo(mock.Anything).RunAndReturn(func(*model.Repo) (forge.Forge, error) {
		if approving {
			assert.True(t, creating.has(blocked.ID))
			return nil, errors.New("away")
		}
		return forge_mocks.NewMockForge(t), nil
	})
	hooked := &hookedConfigs{Store: u.store, hook: sweep}
	user := &model.User{ID: 1}

	for name, create := range map[string]func(context.Context) error{
		"create": func(ctx context.Context) error {
			_, err := Create(ctx, hooked, u.repo, &model.Pipeline{Event: model.EventPush, Ref: "refs/heads/main", Branch: "main"})
			return err
		},
		"restart": func(ctx context.Context) error {
			p, err := Restart(ctx, hooked, old, user, u.repo, nil)
			require.NoError(t, err, "it is made, and ended")
			assert.Equal(t, model.StatusError, p.Status)
			require.Len(t, p.Errors, 1)
			return p.Errors[0]
		},
	} {
		swept = 0
		require.Error(t, create(t.Context()), name)
		assert.Equal(t, 1, swept, name)
		// what it left ends, if it left something
		u.run(2)
		ids, err := u.store.PipelinesLeftUnstarted()
		require.NoError(t, err)
		assert.Empty(t, ids, name)
	}

	approving = true
	_, err := Approve(t.Context(), hooked, blocked, user, u.repo)
	require.Error(t, err)
	assert.Empty(t, creating.ids)
}

// One that waits for an approval, or is being approved, is left alone, however long the
// forge takes; once approved and not queued it ends as any other.
func TestSweepBesideAnApproval(t *testing.T) {
	u := newUnstarted(t)
	p := u.add(model.StatusBlocked, nil, model.StatusBlocked)
	u.run(3)
	release := hold(p.ID)
	p.Status, p.Reviewer, p.Reviewed = model.StatusPending, "anna", 1
	won, err := u.store.PipelineApprove(p, []*model.Workflow{{PID: 1, Name: "w", State: model.StatusPending}})
	require.NoError(t, err)
	require.True(t, won)
	u.run(3)
	assert.Equal(t, model.StatusPending, u.load(p.ID).Status)
	release()
	u.run(2)
	now := u.load(p.ID)
	assert.Equal(t, model.StatusError, now.Status)
	assert.Equal(t, "anna", now.Reviewer)
}

// An approved pipeline that could not start ends as one the sweep finds does, but for
// the reason, and the sweep has nothing to add.
func TestFailedStartEndsAsTheSweepDoes(t *testing.T) {
	u := newUnstarted(t)
	const pending = model.StatusPending
	failed, swept := u.add(pending, []int{0}, pending, pending), u.add(pending, nil, pending, pending)
	require.NoError(t, failUnstartedPipeline(InjectWorkflowEnd(t.Context(), u.end), u.store, failed, u.repo, errors.New("no queue")))
	was := u.load(failed.ID)
	u.run(2)
	now, other := u.load(failed.ID), u.load(swept.ID)
	assert.Equal(t, was, now)
	assert.Equal(t, other.Status, now.Status)
	assert.NotZero(t, now.Started)
	assert.NotZero(t, now.Finished)
	require.Len(t, now.Errors, 1)
	assert.Equal(t, "no queue", now.Errors[0].Message)
	for i, w := range now.Workflows {
		assert.Equal(t, other.Workflows[i].State, w.State)
		assert.Equal(t, other.Workflows[i].Children[0].State, w.Children[0].State)
	}
	_, err := u.store.TaskGet(fmt.Sprint(failed.Workflows[0].ID))
	assert.Error(t, err, "its task is gone")
}
