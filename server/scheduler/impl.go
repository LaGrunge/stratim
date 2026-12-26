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
	"encoding/json"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
)

type impl struct {
	q queue.Queue

	// observers take every published pipeline snapshot too.
	observers []PipelineObserver
}

//
// Queue.
//

func (p *impl) Done(c context.Context, id string, exitStatus model.StatusValue) error {
	return p.q.Done(c, id, exitStatus)
}

func (p *impl) Error(c context.Context, id string, err error) error {
	return p.q.Error(c, id, err)
}

func (p *impl) Extend(c context.Context, holder queue.Holder, workflowID string) error {
	return p.q.Extend(c, holder, workflowID)
}

func (p *impl) ExtendFinalizing(c context.Context, holder queue.Holder, workflowID string, finalizeDeadline time.Time) error {
	return p.q.ExtendFinalizing(c, holder, workflowID, finalizeDeadline)
}

func (p *impl) Info(c context.Context) queue.InfoT {
	return p.q.Info(c)
}

func (p *impl) WaitingForAgent(pipelineIDs []int64) map[int64]time.Time {
	return p.q.WaitingForAgent(pipelineIDs)
}

func (p *impl) Waits(pipelineID int64) *queue.Waits {
	return p.q.Waits(pipelineID)
}

func (p *impl) Line() *queue.Line {
	return p.q.Line()
}

func (p *impl) KickAgentWorkers(agentID int64) {
	p.q.KickAgentWorkers(agentID)
}

func (p *impl) Pause() {
	p.q.Pause()
}

// Poll gives the agent its next workflow. One that is not to run no agent
// gets: markSkipped ends it.
func (p *impl) Poll(c context.Context, agentID int64, agentFilter rpc.Filter, stillTakes func() bool, markSkipped func(task *model.Task) error) (*rpc.Workflow, error) {
	filter := createFilterFunc(agentID, agentFilter)

	for {
		// poll blocks until a task is available or the context is canceled / worker is kicked
		task, err := p.q.Poll(c, agentID, agentFilter.Attempts, filter, stillTakes)
		if err != nil || task == nil {
			return nil, err
		}

		if task.ShouldRun() {
			workflow := new(rpc.Workflow)
			err = json.Unmarshal(task.Data, workflow)
			workflow.Attempt = task.Attempt
			return workflow, err
		}

		// task should not run, so let the caller mark it as done; if that
		// fails, it comes again
		if err := markSkipped(task); err != nil {
			log.Error().Err(err).Msgf("marking workflow task '%s' as done failed", task.ID)
		}
	}
}

func (p *impl) Resume() {
	p.q.Resume()
}

func (p *impl) Wait(c context.Context, holder queue.Holder, id string) error {
	return p.q.Wait(c, holder, id)
}

func (p *impl) WaitKilled(c context.Context, holder queue.Holder, id string) error {
	return p.q.WaitKilled(c, holder, id)
}

//
// Scheduler.
//

func (p *impl) PublishPipelineEvent(repo *model.Repo, pipeline *model.Pipeline) {
	for _, o := range p.observers {
		o.Observe(repo, pipeline)
	}
}

// StartPipeline tells the observers of a new pipeline and enqueues its workflow tasks.
func (p *impl) StartPipeline(c context.Context, repo *model.Repo, pipeline *model.Pipeline, tasks []*model.Task) error {
	p.PublishPipelineEvent(repo, pipeline)

	return p.q.PushAtOnce(c, tasks)
}

// CancelWorkflows evicts the given workflows from the queue, signaling a
// cancellation (queue.ErrCancel) to any agents currently waiting on them.
// An empty list is a no-op.
func (p *impl) CancelWorkflows(c context.Context, workflowIDs []string, escalate bool) ([]string, error) {
	if len(workflowIDs) == 0 {
		return nil, nil
	}

	return p.q.CancelAtOnce(c, workflowIDs, escalate)
}

// PrioritizeWorkflows moves the given workflows still pending to the top of
// the queue. An empty list is a no-op.
func (p *impl) PrioritizeWorkflows(c context.Context, workflowIDs []string) ([]string, error) {
	if len(workflowIDs) == 0 {
		return nil, nil
	}

	return p.q.PrioritizeAtOnce(c, workflowIDs, queue.NextBoost())
}

func (p *impl) SetCanceledExpiredHandler(handler func(task *model.Task)) {
	p.q.SetCanceledExpiredHandler(handler)
}

func (p *impl) SetAttemptEndedHandler(handler func(lost *model.Task, workflow *model.Workflow)) {
	p.q.SetAttemptEndedHandler(handler)
}
