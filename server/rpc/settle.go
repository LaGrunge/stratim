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

package rpc

import (
	"context"
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// What became of a workflow that lost its agent.
const (
	lostRunsAgain = "runs_again"
	lostFailed    = "failed" // too often
	lostKilled    = "killed" // canceled, or its config lost
)

// attemptsLost counts the attempts of workflows whose agents were lost.
var attemptsLost = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: "woodpecker",
	Name:      "workflow_attempts_lost_total",
	Help:      "Attempts of workflows that lost their agents, by what became of the workflow.",
}, []string{"outcome"})

// settleWorkflow ends a workflow whose lease expired before its agent
// reported it done and that is not run again, as the agent is gone: it ends
// killed (see pipeline.KillWorkflow), unless its Done came meanwhile, and what
// follows a workflow's end, as after Done. One that lost its agents too often
// fails, unless its pipeline was canceled.
func (s *RPC) settleWorkflow(task *model.Task) {
	ctx := context.Background()
	logger := log.With().Str("workflow_id", task.ID).Int64("pipeline_id", task.PipelineID).
		Int64("agent_id", task.AgentID).Int("attempt", task.Attempt).Logger()

	workflowID, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		logger.Error().Err(err).Msg("settle workflow: invalid workflow id")
		return
	}
	workflow, err := s.store.WorkflowLoad(workflowID)
	if err != nil {
		logger.Error().Err(err).Msg("settle workflow: cannot find it")
		return
	}
	if workflow.Children, err = s.store.StepListFromWorkflowFind(workflow); err != nil {
		logger.Error().Err(err).Msg("settle workflow: cannot load its steps")
		return
	}
	end, outcome := s.end.KillAndEnd, lostKilled
	if !task.RunsAgain() {
		p, err := s.store.GetPipeline(workflow.PipelineID)
		if err != nil {
			logger.Error().Err(err).Msg("settle workflow: cannot load its pipeline")
			return
		}
		if !p.Status.IsDone() {
			end, outcome = s.end.FailLostAndEnd, lostFailed
		}
	}
	if err := end(ctx, logger, workflow); err != nil {
		logger.Error().Err(err).Msg("settle workflow: cannot end it")
		return
	}
	logger.Warn().Str("outcome", outcome).Msg("a workflow lost its agent: it does not run again")
	attemptsLost.WithLabelValues(outcome).Inc()
}

// attemptEnded follows the end of an attempt of a workflow whose agent is
// gone, before it is given to another: the live logs of its steps end, and
// what changed is told.
func (s *RPC) attemptEnded(lost *model.Task, workflow *model.Workflow) {
	ctx := context.Background()
	logger := log.With().Int64("workflow_id", workflow.ID).Int64("pipeline_id", workflow.PipelineID).
		Int("attempt", workflow.Attempt).Logger()
	logger.Warn().Int64("agent_id", lost.AgentID).Str("reason", string(workflow.RequeueReason)).
		Msg("a workflow lost its agent: it runs again")
	attemptsLost.WithLabelValues(lostRunsAgain).Inc()

	for _, step := range workflow.Children {
		if s.logger == nil || s.logger.Close(ctx, step.ID) != nil {
			continue // it logged nothing
		}
		past := *step
		past.Attempt--
		s.stepFinished(ctx, &past)
	}

	p, err := s.store.GetPipeline(workflow.PipelineID)
	if err != nil {
		logger.Error().Err(err).Msg("cannot load the pipeline of a workflow that runs again")
		return
	}
	s.end.MarkStatuses(p.Event, workflow.PipelineID, workflow.ID)
	repo, err := s.store.GetRepo(p.RepoID)
	if err != nil {
		logger.Error().Err(err).Msg("cannot load the repo of a workflow that runs again")
		return
	}
	if err := s.publishStep(ctx, repo, p, workflow); err != nil {
		logger.Error().Err(err).Msg("cannot tell of a workflow that runs again")
	}
}
