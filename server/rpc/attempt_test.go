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

package rpc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore/testdb"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

var errStoreDown = errors.New("the database is down")

// downStore is a store that is away when told: what a lease asks of it fails.
type downStore struct {
	store.Store
	down atomic.Bool
	// endsFailed counts the ends of attempts it did not write.
	endsFailed atomic.Int32
}

func (d *downStore) AgentFind(id int64) (*model.Agent, error) {
	if d.down.Load() {
		return nil, errStoreDown
	}
	return d.Store.AgentFind(id)
}

func (d *downStore) WorkflowLoad(id int64) (*model.Workflow, error) {
	if d.down.Load() {
		return nil, errStoreDown
	}
	return d.Store.WorkflowLoad(id)
}

func (d *downStore) WorkflowAttemptEnd(id int64, attempt int, reason model.AttemptEnd) (*model.Workflow, error) {
	if d.down.Load() {
		d.endsFailed.Add(1)
		return nil, errStoreDown
	}
	return d.Store.WorkflowAttemptEnd(id, attempt, reason)
}

// attemptRig is a server on a real store, with a workflow of two steps queued.
type attemptRig struct {
	*RPC
	store    *downStore
	queue    queue.Queue
	workflow string
	id       int64
	pipeline *model.Pipeline
	agents   [2]context.Context
}

const rigLease = 800 * time.Millisecond

// attemptStore opens the store on the database the environment names, or on
// SQLite.
func attemptStore(t *testing.T) store.Store {
	t.Helper()
	opts := &store.Opts{Driver: "sqlite3", Config: ":memory:", XORM: store.XORM{MaxOpenConns: 1, MaxIdleConns: 1}}
	if driver := os.Getenv("WOODPECKER_DATABASE_DRIVER"); driver != "" {
		opts = &store.Opts{
			Driver: driver, Config: os.Getenv("WOODPECKER_DATABASE_DATASOURCE"),
			XORM: store.XORM{MaxOpenConns: 10, MaxIdleConns: 10},
		}
		if driver == "mysql" {
			testdb.RecreateMySQL(t, opts.Config)
		} else {
			db, err := sql.Open(driver, opts.Config)
			require.NoError(t, err)
			_, err = db.ExecContext(t.Context(), "DROP SCHEMA public CASCADE; CREATE SCHEMA public")
			require.NoError(t, err)
			require.NoError(t, db.Close())
		}
	}
	s, err := datastore.NewEngine(opts)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.Migrate(t.Context(), true))
	return s
}

func newAttemptRig(t *testing.T) *attemptRig {
	t.Helper()
	s := &downStore{Store: attemptStore(t)}
	ctx, stop := context.WithCancelCause(t.Context())
	saved := constant.TaskTimeout
	constant.TaskTimeout = rigLease
	memoryQueue := queue.NewMemoryQueue(ctx)
	constant.TaskTimeout = saved
	q := queue.WithTaskStore(ctx, memoryQueue, s)
	t.Cleanup(func() {
		stop(nil)
		if waiter, ok := q.(queue.BackgroundWaiter); ok {
			waiter.WaitBackground()
		}
	})
	logStore := server.Config.Services.LogStore
	server.Config.Services.LogStore = s
	t.Cleanup(func() { server.Config.Services.LogStore = logStore })

	repo := &model.Repo{ForgeRemoteID: "1", Owner: "o", Name: "r", FullName: "o/r", IsActive: true}
	require.NoError(t, s.CreateRepo(repo))
	p := &model.Pipeline{RepoID: repo.ID, Number: 1, Status: model.StatusPending}
	require.NoError(t, s.CreatePipeline(p))
	workflow := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "build", State: model.StatusPending, Children: []*model.Step{
		{UUID: "compile", PipelineID: p.ID, PID: 2, PPID: 1, Name: "compile", State: model.StatusPending, Type: model.StepTypeCommands},
		{UUID: "test", PipelineID: p.ID, PID: 3, PPID: 1, Name: "test", State: model.StatusPending, Type: model.StepTypeCommands},
	}}
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{workflow}))

	sched := scheduler.NewScheduler(ctx, s, q, memory.New())
	logs := logging.New()
	srv, ok := NewWoodpeckerServer(sched, logs, s, testWorkflowEnd(s, sched, logs), nil, nil).(*WoodpeckerServer)
	require.True(t, ok)
	srv.peer.killedCheckInterval = 50 * time.Millisecond
	rig := &attemptRig{RPC: &srv.peer, store: s, queue: q, workflow: fmt.Sprint(workflow.ID), id: workflow.ID, pipeline: p}
	for i := range rig.agents {
		agent := &model.Agent{Name: fmt.Sprint("agent", i), Token: fmt.Sprint("token", i), OrgID: model.IDNotSet}
		require.NoError(t, s.AgentCreate(agent))
		rig.agents[i] = context.WithValue(ctx, agentIDKey, agent.ID)
	}
	return rig
}

// push queues the workflow.
func (r *attemptRig) push(t *testing.T) {
	t.Helper()
	data := []byte(`{"id":"` + r.workflow + `","config":{}}`)
	require.NoError(t, r.queue.PushAtOnce(t.Context(), []*model.Task{{ID: r.workflow, PipelineID: r.pipeline.ID, Data: data, Labels: map[string]string{"repo": "o/r"}, RunOn: []string{string(model.StatusSuccess)}}}))
}

// next polls for the agent for at most wait; nil if it got nothing.
func (r *attemptRig) next(agent int, namesAttempt bool, wait time.Duration) *rpc.Workflow {
	ctx, stop := context.WithTimeout(r.agents[agent], wait)
	defer stop()
	got, _ := r.Next(ctx, rpc.Filter{Labels: map[string]string{"repo": "*"}, Attempts: namesAttempt})
	return got
}

func (r *attemptRig) stored(t *testing.T) *model.Workflow {
	t.Helper()
	workflow, err := r.store.Store.WorkflowLoad(r.id)
	require.NoError(t, err)
	workflow.Children, err = r.store.StepListFromWorkflowFind(workflow)
	require.NoError(t, err)
	return workflow
}

// start is what an agent reports of a workflow as it starts.
func (r *attemptRig) start(t *testing.T, agent, attempt int) {
	t.Helper()
	ctx := r.agents[agent]
	require.NoError(t, r.Init(ctx, r.workflow, attempt, rpc.WorkflowState{Started: 100}))
	require.NoError(t, r.Update(ctx, r.workflow, attempt, rpc.StepState{StepUUID: "compile", Started: 101}))
	require.NoError(t, r.Log(ctx, "compile", attempt, []*rpc.LogEntry{{StepUUID: "compile", Data: fmt.Append(nil, "agent ", agent)}}))
}

// finish is what an agent reports of a workflow as it ends well.
func (r *attemptRig) finish(t *testing.T, agent, attempt int) {
	t.Helper()
	ctx := r.agents[agent]
	for _, uuid := range []string{"compile", "test"} {
		require.NoError(t, r.Update(ctx, r.workflow, attempt, rpc.StepState{StepUUID: uuid, Started: 102, Finished: 103, Exited: true}))
	}
	require.NoError(t, r.Done(ctx, r.workflow, attempt, rpc.WorkflowState{Started: 100, Finished: 200}))
}

func (r *attemptRig) waitForAttempt(t *testing.T, attempt int) {
	t.Helper()
	require.Eventually(t, func() bool {
		info := r.queue.Info(t.Context())
		return len(info.Pending) == 1 && info.Pending[0].Attempt == attempt
	}, 10*time.Second, 10*time.Millisecond, "queued again as attempt %d", attempt)
}

// The store is away for longer than a lease lasts: the agents that extend
// theirs keep their workflows.
func TestStoreAwayKeepsAttempts(t *testing.T) {
	r := newAttemptRig(t)
	r.push(t)
	require.NotNil(t, r.next(0, true, 5*time.Second))
	r.start(t, 0, 1)

	r.store.down.Store(true)
	for end := time.Now().Add(4 * rigLease); time.Now().Before(end); time.Sleep(rigLease / 5) {
		require.NoError(t, r.Extend(r.agents[0], r.workflow, 1))
	}
	r.store.down.Store(false)
	time.Sleep(rigLease / 2)
	r.finish(t, 0, 1)
	got := r.stored(t)
	assert.Equal(t, model.StatusSuccess, got.State)
	assert.Equal(t, 1, got.Attempt)
}

// The same with the agent kept from its lease too: the store back, it has a
// whole lease again to extend, as after a restart of the server.
func TestStoreAwayGivesLeasesAgain(t *testing.T) {
	r := newAttemptRig(t)
	r.push(t)
	require.NotNil(t, r.next(0, true, 5*time.Second))
	r.start(t, 0, 1)

	r.store.down.Store(true)
	require.Eventually(t, func() bool { return r.store.endsFailed.Load() > 0 }, 5*time.Second, 5*time.Millisecond)
	time.Sleep(rigLease / 4)
	assert.EqualValues(t, 1, r.store.endsFailed.Load(), "tried once a lease")
	r.store.down.Store(false)
	time.Sleep(rigLease / 4)
	require.NoError(t, r.Extend(r.agents[0], r.workflow, 1))
	time.Sleep(rigLease / 2)
	r.finish(t, 0, 1)
	assert.Equal(t, 1, r.stored(t).Attempt)
}

// An agent whose lease ended is refused whatever it reports, before another
// has the workflow and after, and changes nothing; also one of the version
// before, that names no attempt. The other agent runs it to its end.
func TestAttemptOverIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		named bool
	}{{"named", true}, {"an agent that names none", false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAttemptRig(t)
			r.push(t)
			named := func(attempt int) int {
				if tc.named {
					return attempt
				}
				return 0
			}
			got := r.next(0, tc.named, 5*time.Second)
			require.NotNil(t, got)
			assert.Equal(t, 1, got.Attempt)
			r.start(t, 0, named(1))
			r.waitForAttempt(t, 2)

			refused := func() {
				before := r.stored(t)
				ctx := r.agents[0]
				step := rpc.StepState{StepUUID: "compile", Started: 101, Finished: 110, Exited: true, ExitCode: 1}
				line := []*rpc.LogEntry{{StepUUID: "compile", Line: 1, Data: []byte("late")}}
				_, waitErr := r.Wait(ctx, r.workflow, named(1))
				_, killedErr := r.WaitKilled(ctx, r.workflow, named(1))
				for call, err := range map[string]error{
					"Init":             r.Init(ctx, r.workflow, named(1), rpc.WorkflowState{Started: 100}),
					"Update":           r.Update(ctx, r.workflow, named(1), step),
					"Log":              r.Log(ctx, "compile", named(1), line),
					"Extend":           r.Extend(ctx, r.workflow, named(1)),
					"ExtendFinalizing": r.ExtendFinalizing(ctx, r.workflow, named(1), time.Now().Add(time.Minute)),
					"Done":             r.Done(ctx, r.workflow, named(1), rpc.WorkflowState{Started: 100, Finished: 200}),
					"Wait":             waitErr,
					"WaitKilled":       killedErr,
				} {
					assert.ErrorIs(t, err, rpc.ErrAttemptOver, call)
				}
				assert.Equal(t, before, r.stored(t), "nothing changed")
			}
			refused()
			assert.Len(t, r.queue.Info(t.Context()).Pending, 1, "its Done takes nothing out of the queue")
			if !tc.named {
				assert.Nil(t, r.next(0, false, 300*time.Millisecond), "could not be told from its first attempt")
			}

			got = r.next(1, tc.named, 5*time.Second)
			require.NotNil(t, got, "another agent of that version gets it")
			assert.Equal(t, 2, got.Attempt)
			refused()
			r.start(t, 1, named(2))
			refused()
			r.finish(t, 1, named(2))
			refused()

			done := r.stored(t)
			assert.Equal(t, model.StatusSuccess, done.State)
			p, err := r.store.GetPipeline(r.pipeline.ID)
			require.NoError(t, err)
			assert.Equal(t, model.StatusSuccess, p.Status)
			for attempt, want := range map[int]string{1: "agent 0", 2: "agent 1"} {
				step := *done.Children[0]
				step.Attempt = attempt
				lines, err := r.store.LogFind(t.Context(), &step)
				require.NoError(t, err)
				if assert.Len(t, lines, 1) {
					assert.Equal(t, want, string(lines[0].Data))
				}
			}
		})
	}
}

// The same agent gets its workflow again: what it still reports of the
// attempt before is told apart.
func TestAttemptsOfOneAgent(t *testing.T) {
	r := newAttemptRig(t)
	r.push(t)
	require.NotNil(t, r.next(0, true, 5*time.Second))
	r.start(t, 0, 1)
	r.waitForAttempt(t, 2)
	got := r.next(0, true, 5*time.Second)
	require.NotNil(t, got)
	assert.Equal(t, 2, got.Attempt)
	assert.ErrorIs(t, r.Extend(r.agents[0], r.workflow, 1), rpc.ErrAttemptOver)
	assert.ErrorIs(t, r.Done(r.agents[0], r.workflow, 1, rpc.WorkflowState{Finished: 200}), rpc.ErrAttemptOver)
	refused := func() {
		// named by nobody: of the attempt it held before it named them
		ctx := r.agents[0]
		assert.ErrorIs(t, r.Extend(ctx, r.workflow, 0), rpc.ErrAttemptOver)
		assert.ErrorIs(t, r.Update(ctx, r.workflow, 0, rpc.StepState{StepUUID: "compile", Started: 101}), rpc.ErrAttemptOver)
		assert.ErrorIs(t, r.Done(ctx, r.workflow, 0, rpc.WorkflowState{Finished: 200}), rpc.ErrAttemptOver)
	}
	refused()
	require.NoError(t, r.Extend(r.agents[0], r.workflow, 2))
	r.start(t, 0, 2)
	refused()
	r.finish(t, 0, 2)
	assert.Equal(t, model.StatusSuccess, r.stored(t).State)
}

// An agent that waits for a workflow the queue does not hold is told once its
// attempt is over, not once another agent has it.
func TestWaitTellsAttemptOver(t *testing.T) {
	for name, wait := range map[string]func(*attemptRig, int) (bool, error){
		"Wait":       func(r *attemptRig, attempt int) (bool, error) { return r.Wait(r.agents[0], r.workflow, attempt) },
		"WaitKilled": func(r *attemptRig, attempt int) (bool, error) { return r.WaitKilled(r.agents[0], r.workflow, attempt) },
	} {
		for _, attempt := range []int{0, 1} {
			t.Run(fmt.Sprint(name, attempt), func(t *testing.T) {
				r := newAttemptRig(t)
				// given out by a server that is gone, not held by this one
				require.NoError(t, r.store.TaskInsert(&model.Task{ID: r.workflow}))
				won, err := r.store.WorkflowHandOut(r.id, 1, 1, false)
				require.NoError(t, err)
				require.True(t, won)
				told := make(chan error, 1)
				go func() {
					_, err := wait(r, attempt)
					told <- err
				}()
				select {
				case err := <-told:
					t.Fatalf("told while it holds the workflow: %v", err)
				case <-time.After(200 * time.Millisecond):
				}
				_, err = r.store.WorkflowAttemptEnd(r.id, 1, model.AttemptAgentLost)
				require.NoError(t, err)
				select {
				case err := <-told:
					assert.ErrorIs(t, err, rpc.ErrAttemptOver)
				case <-time.After(3 * time.Second):
					t.Fatal("not told that its attempt is over")
				}
			})
		}
	}
}

// A workflow that loses its agent at each attempt does not run for ever: it
// fails, and says why.
func TestAttemptsLostEndTheWorkflow(t *testing.T) {
	r := newAttemptRig(t)
	r.push(t)
	for attempt := 1; attempt <= 3; attempt++ {
		got := r.next(attempt%2, true, 10*time.Second)
		require.NotNil(t, got, attempt)
		require.Equal(t, attempt, got.Attempt)
		r.start(t, attempt%2, attempt)
	}
	stopped := make(chan bool, 1)
	go func() {
		canceled, err := r.Wait(r.agents[1], r.workflow, 3)
		assert.NoError(t, err)
		stopped <- canceled
	}()
	// the workflow ends first, then its steps, and the pipeline last
	require.Eventually(t, func() bool {
		p, err := r.store.GetPipeline(r.pipeline.ID)
		return err == nil && p.Status == model.StatusFailure
	}, 10*time.Second, 20*time.Millisecond)
	got := r.stored(t)
	assert.Equal(t, model.StatusFailure, got.State)
	assert.Equal(t, "the agent was lost 3 times", got.Error)
	assert.Equal(t, model.StatusKilled, got.Children[0].State)
	assert.Equal(t, model.StatusCanceled, got.Children[1].State)
	assert.Nil(t, r.next(0, true, 300*time.Millisecond), "not run again")
	select {
	case canceled := <-stopped:
		assert.True(t, canceled, "its last agent, there after all, stops")
	case <-time.After(5 * time.Second):
		t.Fatal("its last agent is not told")
	}
}

// A workflow that is not to run is ended by the server, for no agent: that
// the store is away meanwhile is no agent lost.
func TestSkippedWorkflowLosesNoAttempt(t *testing.T) {
	r := newAttemptRig(t)
	require.NoError(t, r.queue.PushAtOnce(t.Context(), []*model.Task{{
		ID: r.workflow, PipelineID: r.pipeline.ID, Labels: map[string]string{"repo": "o/r"}, Dependencies: []string{"999"},
		RunOn: []string{string(model.StatusSuccess)}, DepStatus: map[string]model.StatusValue{"999": model.StatusFailure},
	}}))
	r.queue.Pause()
	polled := make(chan *rpc.Workflow, 1)
	go func() { // polls again as its poll ends, as an agent does
		var got *rpc.Workflow
		for end := time.Now().Add(8 * rigLease); got == nil && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			got = r.next(0, true, time.Until(end))
		}
		polled <- got
	}()
	require.Eventually(t, func() bool { return r.queue.Info(t.Context()).Stats.Workers == 1 }, 5*time.Second, 5*time.Millisecond)
	r.store.down.Store(true)
	r.queue.Resume()
	time.Sleep(3 * rigLease)
	assert.Zero(t, r.store.endsFailed.Load(), "no attempt ends")
	r.store.down.Store(false)
	require.Eventually(t, func() bool { return r.stored(t).State == model.StatusSkipped }, 5*rigLease, 10*time.Millisecond)
	got := r.stored(t)
	assert.Equal(t, 1, got.Attempt)
	assert.Zero(t, got.AgentID)
	assert.Nil(t, <-polled)
	assert.Empty(t, r.queue.Info(t.Context()).Running)
}

// A canceled workflow stops at its cancel, however often it was lost: it is
// killed, it did not fail.
func TestCanceledWorkflowThatLostItsAgentsIsKilled(t *testing.T) {
	r := newAttemptRig(t)
	r.push(t)
	for attempt := 1; attempt <= 3; attempt++ {
		require.NotNil(t, r.next(attempt%2, true, 10*time.Second), attempt)
	}
	r.pipeline.Status, r.pipeline.Finished = model.StatusKilled, time.Now().Unix()
	require.NoError(t, r.store.UpdatePipeline(r.pipeline))
	_, err := r.queue.CancelAtOnce(t.Context(), []string{r.workflow}, false)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return r.stored(t).State == model.StatusKilled }, 10*time.Second, 20*time.Millisecond)
	assert.Empty(t, r.stored(t).Error)
}

// cancelLost is a store that was away for the first cancel of a pipeline.
type cancelLost struct {
	store.Store
	cancels int
}

func (s *cancelLost) PipelineCancel(p *model.Pipeline) (bool, error) {
	if s.cancels++; s.cancels == 1 {
		return false, mysql.ErrInvalidConn
	}
	return s.Store.PipelineCancel(p)
}

// The commands of a step failed, which cancels its pipeline, but the store was away for
// that: the same report made again cancels it, though it has nothing to write.
func TestCancelBeforeAfterToldAgain(t *testing.T) {
	r := newAttemptRig(t)
	saved := server.Config.Services.Scheduler
	server.Config.Services.Scheduler = r.scheduler
	t.Cleanup(func() { server.Config.Services.Scheduler = saved })
	lost := &cancelLost{Store: r.store.Store}
	r.store.Store = lost
	r.push(t)
	require.NotNil(t, r.next(0, true, 5*time.Second))
	r.start(t, 0, 1)
	step := r.stored(t).Children[0]
	step.Failure = model.FailureCancel
	require.NoError(t, r.store.StepUpdate(step))

	report := rpc.StepState{StepUUID: "compile", Started: 101, After: &rpc.AfterState{
		CommandsStatus: "failure", CommandsExitCode: 3, CommandsFinished: 102, CommandsError: "exit code 3", Status: "running", Started: 102, LogFrom: 1,
	}}
	require.ErrorIs(t, r.Update(r.agents[0], r.workflow, 1, report), mysql.ErrInvalidConn, "the agent tells it again")
	for range 2 {
		require.NoError(t, r.Update(r.agents[0], r.workflow, 1, report))
		p, err := r.store.GetPipeline(r.pipeline.ID)
		require.NoError(t, err)
		assert.Equal(t, model.StatusKilled, p.Status)
		assert.Equal(t, "compile", p.CancelInfo.CanceledByStep)
	}
	assert.Equal(t, 2, lost.cancels, "once it was canceled no more")
	assert.Equal(t, model.StatusRunning, r.stored(t).Children[0].State, "its after goes on")
}
