// Copyright 2026 Woodpecker Authors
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

package scheduler

import (
	"context"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// FilterFn filters tasks when polling the queue. If it returns false the task
// is skipped; the int is a match score (higher is better).
type FilterFn func(*model.Task) (bool, int)

// Scheduler coordinates the queue and pubsub providers behind a single
// surface. The low-level enqueue (queue.PushAtOnce) and publish
// (pubsub.Publish) calls are intentionally not exposed: callers use the
// consolidated StartPipeline and PublishPipelineEvent methods instead, which
// pair the related queue and pubsub calls of a single logical action.
type Scheduler interface {
	// Queue operations.
	//
	// Poll blocks until the next runnable workflow for the given agent is
	// available. It applies the agent's label filter, transparently skips
	// tasks whose dependencies preclude running (invoking markSkipped so the
	// caller can finalize them), and returns the runnable workflow.
	// TODO: markSkipped is a callback helper that is only needed as we use the rpc.Done to mark skipped workflows as done
	// this is a hack for another refactor later.
	// stillTakes tells, once the agent waits and once a task is picked for it, whether
	// the agent is as it was when it asked, see queue.Queue.Poll.
	Poll(c context.Context, agentID int64, agentFilter rpc.Filter, stillTakes func() bool, markSkipped func(task *model.Task) error) (*rpc.Workflow, error)
	Extend(c context.Context, holder queue.Holder, workflowID string) error
	// ExtendFinalizing is Extend from an agent telling when the finalizers'
	// time of the workflow ends (see queue.Queue.ExtendFinalizing).
	ExtendFinalizing(c context.Context, holder queue.Holder, workflowID string, finalizeDeadline time.Time) error
	Done(c context.Context, id string, exitStatus model.StatusValue) error
	Error(c context.Context, id string, err error) error
	Wait(c context.Context, holder queue.Holder, id string) error
	// WaitKilled waits, for a workflow its agent was told canceled, until
	// its finalizers are to be stopped too (see queue.Queue.WaitKilled).
	WaitKilled(c context.Context, holder queue.Holder, id string) error
	Info(c context.Context) queue.InfoT
	// WaitingForAgent tells of the pipelines a workflow of which waits for an
	// agent now (see queue.Queue.WaitingForAgent).
	WaitingForAgent(pipelineIDs []int64) map[int64]time.Time
	// Waits tells what the queued workflows of a pipeline wait for (see
	// queue.Queue.Waits).
	Waits(pipelineID int64) *queue.Waits

	// Line tells of all tasks the queue holds (see queue.Queue).
	Line() *queue.Line
	Pause()
	Resume()
	KickAgentWorkers(agentID int64)

	// PubSub operations.
	Subscribe(c context.Context, t pubsub.Topics, r pubsub.Receiver) error

	// Consolidated operations.
	PublishPipelineEvent(c context.Context, repo *model.Repo, pipeline *model.Pipeline) error
	// PublishWorkflowEvent publishes a change of the workflows the pipeline
	// carries, the others left out: the observers take it so, the WebUI's
	// subscribers, if there are any, get the whole pipeline, with the
	// workflows tree reads.
	PublishWorkflowEvent(c context.Context, repo *model.Repo, pipeline *model.Pipeline, tree func() ([]*model.Workflow, error)) error
	StartPipeline(c context.Context, repo *model.Repo, pipeline *model.Pipeline, tasks []*model.Task) error

	// CancelWorkflows cancels the given workflows: it evicts them from the
	// queue and signals the cancellation to any agents waiting on them. This is
	// the entry point for the scheduler to later own the full cancel cleanup.
	// It returns the ones canceling: running, their agents stopping them and
	// running their finalizers. One canceling already stays as it is, unless
	// escalate is set: an explicit second cancel, which stops its finalizers
	// too.
	CancelWorkflows(c context.Context, workflowIDs []string, escalate bool) ([]string, error)

	// PrioritizeWorkflows moves the given workflows still pending in the
	// queue to its top, above all others pending, and returns the ones moved.
	PrioritizeWorkflows(c context.Context, workflowIDs []string) ([]string, error)

	// SetCanceledExpiredHandler sets what settles a running workflow whose
	// lease expired before its agent reported it done that is not run
	// again: canceled, adopted by the queue without its config, or having lost
	// its agents too often.
	SetCanceledExpiredHandler(handler func(task *model.Task))

	// SetAttemptEndedHandler sets what follows the end of an attempt of a
	// workflow whose agent is gone and that runs again (see
	// queue.Queue.SetAttemptEndedHandler).
	SetAttemptEndedHandler(handler func(lost *model.Task, workflow *model.Workflow))
}

// PipelineObserver takes every pipeline snapshot the scheduler publishes,
// e.g. to make typed events of them (server/events). It must not block.
type PipelineObserver interface {
	Observe(repo *model.Repo, pipeline *model.Pipeline)
}

// Option configures a scheduler.
type Option func(*impl)

// WithPipelineObserver hands every published pipeline snapshot to o too,
// after the observers given before.
func WithPipelineObserver(o PipelineObserver) Option {
	return func(p *impl) { p.observers = append(p.observers, o) }
}

func NewScheduler(ctx context.Context, store store.Store, q queue.Queue, ps pubsub.PubSub, opts ...Option) Scheduler {
	p := &impl{
		ctx:   ctx,
		store: store,
		q:     q,
		ps:    ps,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}
