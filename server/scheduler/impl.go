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
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/restarts"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

type impl struct {
	ctx context.Context

	store store.Store
	q     queue.Queue
	ps    pubsub.PubSub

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
// PubSub.
//

func (p *impl) Subscribe(c context.Context, t pubsub.Topics, r pubsub.Receiver) error {
	return p.ps.Subscribe(c, t, r)
}

//
// Scheduler.
//

// PublishPipelineEvent builds a pipeline state-change event and publishes it
// to the repo topic (and the public topic for public repos).
func (p *impl) PublishPipelineEvent(c context.Context, repo *model.Repo, pipeline *model.Pipeline) error {
	for _, o := range p.observers {
		o.Observe(repo, pipeline)
	}
	return p.publish(c, repo, pipeline)
}

// PublishWorkflowEvent gives the observers the pipeline with the workflows
// that changed, as they take a snapshot of part of it, and reads the whole
// tree only for the WebUI's subscribers: a step's change in a pipeline of
// thousands reads its workflow, not the thousands.
func (p *impl) PublishWorkflowEvent(c context.Context, repo *model.Repo, pipeline *model.Pipeline, tree func() ([]*model.Workflow, error)) error {
	for _, o := range p.observers {
		o.Observe(repo, pipeline)
	}
	if !p.ps.Listened(topicsOf(repo)) {
		return nil
	}
	whole := *pipeline
	var err error
	if whole.Workflows, err = tree(); err != nil {
		return err
	}
	return p.publish(c, repo, &whole)
}

// topicsOf are the topics of the changes of the pipelines of a repo: its
// own, and the public one for a public repo.
func topicsOf(repo *model.Repo) pubsub.Topics {
	topics := pubsub.Topics{pubsub.GetRepoTopic(repo): struct{}{}}
	if repo.Visibility() == model.VisibilityPublic {
		topics[pubsub.PublicTopic] = struct{}{}
	}
	return topics
}

// publish sends the pipeline to the WebUI's subscribers of its repo.
func (p *impl) publish(c context.Context, repo *model.Repo, pipeline *model.Pipeline) error {
	// ToAPIModel rewrites some fields of the pipeline it wraps: give it a copy.
	apiPipeline := *pipeline
	if p.store != nil {
		restarts.Annotate(p.store, &apiPipeline)
	}
	data, err := json.Marshal(model.Event{
		Repo:     *repo,
		Pipeline: *apiPipeline.ToAPIModel(),
	})
	if err != nil {
		return fmt.Errorf("can't marshal JSON: %w", err)
	}

	message := pubsub.Message{
		ID:   ulid.Make().String(),
		Data: data,
		Key:  pubsub.PipelineKey(pipeline.ID),
	}

	return p.ps.Publish(c, topicsOf(repo), message)
}

// StartPipeline announces a new pipeline to UI subscribers and enqueues its
// workflow tasks. The pubsub notification is best-effort and only logged on
// failure, matching the previous behavior where a failed announcement did not
// prevent the pipeline from being queued.
func (p *impl) StartPipeline(c context.Context, repo *model.Repo, pipeline *model.Pipeline, tasks []*model.Task) error {
	if err := p.PublishPipelineEvent(c, repo, pipeline); err != nil {
		log.Error().Err(err).Msg("could not push pipeline status change to pubsub provider")
	}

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
