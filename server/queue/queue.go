// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package queue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

var (
	// ErrCancel indicates the task was canceled.
	ErrCancel = errors.New("queue: task canceled")

	// ErrNotFound indicates the task was not found in the queue.
	ErrNotFound = errors.New("queue: task not found")

	// ErrAgentMissMatch indicates a task is assigned to a different agent.
	ErrAgentMissMatch = errors.New("task assigned to different agent")

	// ErrTaskExpired indicates a running task exceeded its lease/deadline and was resubmitted.
	ErrTaskExpired = errors.New("queue: task expired")

	// ErrCanceledLeaseOver indicates a canceled task's lease is not
	// extended any more: its finalizers' time is up.
	ErrCanceledLeaseOver = errors.New("queue: canceled task's finalizers' time is up")

	// ErrWorkerKicked worker of an agent got kicked.
	ErrWorkerKicked = errors.New("worker was kicked")
)

// ErrExternal wraps an external error.
type ErrExternal struct {
	err error
}

func (e *ErrExternal) Error() string {
	return fmt.Sprintf("external error: %s", e.err)
}

// Unwrap allows errors.Is and errors.As to work with the wrapped error.
func (e *ErrExternal) Unwrap() error {
	return e.err
}

// Is allows errors.Is to match against ErrExternal types.
func (e *ErrExternal) Is(target error) bool {
	_, ok := target.(*ErrExternal)
	return ok
}

// NewErrExternal wraps an error as external one so queue can filter it out if needed.
func NewErrExternal(err error) error {
	if err == nil {
		return nil
	}
	return &ErrExternal{err: err}
}

// InfoT provides runtime information.
type InfoT struct {
	Pending       []*model.Task `json:"pending"`
	WaitingOnDeps []*model.Task `json:"waiting_on_deps"`
	Running       []*model.Task `json:"running"`
	Stats         struct {
		Workers       int `json:"worker_count"`
		Pending       int `json:"pending_count"`
		WaitingOnDeps int `json:"waiting_on_deps_count"`
		Running       int `json:"running_count"`
	} `json:"stats"`
	Paused bool `json:"paused"`
} //	@name	InfoT

func (t *InfoT) String() string {
	var sb strings.Builder

	for _, task := range t.Pending {
		sb.WriteString("\t" + task.String())
	}

	for _, task := range t.Running {
		sb.WriteString("\t" + task.String())
	}

	for _, task := range t.WaitingOnDeps {
		sb.WriteString("\t" + task.String())
	}

	return sb.String()
}

// Holder is who runs a task: its agent, and the attempt it runs, 0 for an
// agent that does not name one. An agent that names none holds a workflow
// once (see model.Task.MayRun), so who it is tells the attempt.
type Holder struct {
	AgentID int64
	Attempt int
}

// holds tells that the task was given to the holder, and is not given to
// another since.
// Named tells that it names the attempt, of an agent that names its attempts
// or not: 0 is only of one that does not, and holds a workflow once.
func (h Holder) Named(attempt int, namesAttempt bool) bool {
	return h.Attempt == attempt || h.Attempt == 0 && !namesAttempt
}

// holds tells that the task is given to it.
func (h Holder) holds(task *model.Task) bool {
	return task.AgentID == h.AgentID && h.Named(task.Attempt, task.NamesAttempt)
}

// Queue defines a task queue for scheduling tasks among
// a pool of workers.
type Queue interface {
	// PushAtOnce pushes multiple tasks to the tail of this queue.
	PushAtOnce(c context.Context, tasks []*model.Task) error

	// Poll retrieves and removes a task head of this queue. The filter is
	// applied to each candidate: returning false skips the task, the int is a
	// match score (higher is better). The named scheduler.FilterFn wraps this
	// signature for callers. namesAttempt tells that the agent names the
	// attempt in what it reports (see model.Workflow.NamesAttempt). A task not
	// to run (see model.Task.ShouldRun) is given to no agent: the caller ends
	// it, and if it does not, it is given again once its lease expired.
	//
	// stillTakes, if given, is asked once the agent waits, and once per task to run
	// that is picked for it, before the agent has it: false puts the task back for
	// the others and ends the poll with ErrWorkerKicked.
	Poll(c context.Context, agentID int64, namesAttempt bool, f func(*model.Task) (bool, int), stillTakes ...func() bool) (*model.Task, error)

	// Extend extends the deadline for a task its holder runs still:
	// ErrAgentMissMatch if it does not.
	Extend(c context.Context, holder Holder, workflowID string) error

	// ExtendFinalizing extends the deadline for a task, its agent telling
	// when its finalizers' time ends: a canceled task is held until then,
	// and a grace, within a bound.
	ExtendFinalizing(c context.Context, holder Holder, workflowID string, finalizeDeadline time.Time) error

	// Done signals the task is complete.
	Done(c context.Context, id string, exitStatus model.StatusValue) error

	// Error signals the task is done with an error.
	Error(c context.Context, id string, err error) error

	// ErrorAtOnce signals multiple tasks are done and complete with an error.
	// If still pending they will just get removed from the queue. A running
	// task canceled (ErrCancel) is told so and stays running, holding its
	// lease and its agent, until its Done or Error, or its lease expires.
	ErrorAtOnce(c context.Context, ids []string, err error) error

	// CancelAtOnce cancels tasks as ErrorAtOnce with ErrCancel does, and
	// returns the ones canceling: running, their agents told. One canceling
	// already stays as it is, unless escalate is set: an explicit second
	// cancel, which stops its finalizers too.
	CancelAtOnce(c context.Context, ids []string, escalate bool) ([]string, error)

	// PrioritizeAtOnce moves the given tasks still pending, or waiting on
	// their dependencies, to the top of the queue: above all others pending,
	// whatever their repository and priority. boost is a stamp from
	// NextBoost (see model.Task.Boost), a task with a higher one keeps it. It
	// returns the ones it holds pending or waiting; none if none of them is.
	PrioritizeAtOnce(c context.Context, ids []string, boost int64) ([]string, error)

	// WaitKilled waits, for a task its agent was told canceled, until its
	// finalizers are to be stopped too: by a second cancel, or because the
	// queue gave up on it. It then returns ErrCancel; nil for a task not
	// canceled. For a task the queue does not have, as after a server
	// restart, it waits until c ends: the server checks the workflow's stored
	// state meanwhile (see rpc.RPC.WaitKilled).
	WaitKilled(c context.Context, holder Holder, id string) error

	// SetCanceledExpiredHandler sets what settles a running task whose
	// lease expired before its Done or Error that is not run again: one
	// canceled, one adopted without its config (see WithTaskStore), or one
	// that lost its agents too often (see model.Task.RunsAgain). Its agent is gone.
	SetCanceledExpiredHandler(handler func(task *model.Task))

	// Wait waits until the task is complete.
	// Also signals via error ErrCancel if workflow got canceled, and
	// ErrNotFound for a task it does not hold running, by its holder.
	Wait(c context.Context, holder Holder, id string) error

	// SetAttemptEndedHandler sets what follows the end of an attempt of a
	// workflow whose agent is gone and that runs again: given its task and as it is stored
	// then: called before it may be given to another agent.
	SetAttemptEndedHandler(handler func(lost *model.Task, workflow *model.Workflow))

	// Info returns internal queue information.
	Info(c context.Context) InfoT

	// WaitingForAgent tells of the pipelines a workflow of which waits for an
	// agent now, not for others to end, a concurrency limit or a paused queue:
	// since when, which is since it was queued, or queued again, if it waited for
	// nothing else then. The rest are left out.
	WaitingForAgent(pipelineIDs []int64) map[int64]time.Time

	// Waits tells what the queued tasks of a pipeline wait for, and what
	// stands before them; nil if it has none.
	Waits(pipelineID int64) *Waits

	// Line tells of all tasks the queue holds, as of now.
	Line() *Line

	// Pause stops the queue from handing out new work items in Poll
	Pause()

	// Resume starts the queue again.
	Resume()

	// KickAgentWorkers kicks all workers for a given agent.
	KickAgentWorkers(agentID int64)
}

// Waits is what the queued tasks of a pipeline wait for, as of now.
type Waits struct {
	// Paused: no task is given out.
	Paused bool
	// Tasks are its tasks, and those of others that wait for an agent, in the
	// order they are given out; without those its others are to end before.
	Tasks []WaitingTask
	// Running is how many tasks each agent runs, by its id.
	Running map[int64]int
}

// Line is all the queue holds: its Tasks are those of every pipeline that wait for an
// agent or for their limit, in the order they are given out.
type Line struct {
	Waits
	// After are the tasks that wait for others to end first.
	After []*model.Task
	// Runs are the tasks the agents run. All are copies, without their DepStatus.
	Runs []*model.Task
}

// WaitingTask is a queued task.
type WaitingTask struct {
	// Task is a copy, without its DepStatus.
	Task *model.Task
	// Limited: it waits for a place among those of its concurrency limit.
	Limited bool
	// Since is when it began to wait for that, whether the queue was paused meanwhile or not.
	Since time.Time
	// Queued is since when it waits for no other task, whatever it waited for since.
	Queued time.Time
}

// Config holds the configuration for the queue.
type Config struct {
	Backend Type
	Store   store.Store
}

// Queue type.
type Type string

const (
	TypeMemory Type = "memory"
)

// New creates a new queue based on the provided configuration.
func New(ctx context.Context, config Config) (Queue, error) {
	var q Queue

	switch config.Backend {
	case TypeMemory:
		q = NewMemoryQueue(ctx)
		if config.Store != nil {
			q = WithTaskStore(ctx, q, config.Store)
		}
	default:
		return nil, fmt.Errorf("unsupported queue backend: %s", config.Backend)
	}

	return q, nil
}
