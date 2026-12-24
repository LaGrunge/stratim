// Copyright 2026 Woodpecker Authors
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

package rpc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

const logStreamDelayAllowed = service_log.LateFor

// leased is what an agent's call about a workflow is checked against.
type leased struct {
	agent    *model.Agent
	workflow *model.Workflow
	pipeline *model.Pipeline
	repo     *model.Repo
}

// holder is who called, naming attempt.
func (l *leased) holder(attempt int) queue.Holder {
	return queue.Holder{AgentID: l.agent.ID, Attempt: attempt}
}

// lease gives what the agent's call about the attempt of the workflow is on,
// if it is the agent's: rpc.ErrAttemptOver if that attempt is over, or was
// never its own. An attempt of 0 is the one it holds, of an agent that names
// none (see model.Workflow.NamesAttempt).
//
// It is the one check of all calls, also of those that follow the workflow's
// end: whether the workflow ended is the caller's to check. What it tells may
// be over as soon as it is told: a write that follows names the attempt too
// (see store.Store.WorkflowFinish), a step's own as it was read before this
// check.
func (s *RPC) lease(ctx context.Context, strWorkflowID string, attempt int) (*leased, error) {
	workflowID, err := strconv.ParseInt(strWorkflowID, 10, 64)
	if err != nil {
		return nil, err
	}
	workflow, err := s.store.WorkflowLoad(workflowID)
	if err != nil {
		log.Error().Err(err).Msgf("cannot find workflow with id %d", workflowID)
		return nil, err
	}
	held, err := s.leaseOf(ctx, workflow, attempt)
	if errors.Is(err, rpc.ErrAttemptOver) {
		log.Warn().Err(err).Int64("workflow_id", workflowID).Msg("refused a call of an agent about a workflow")
	}
	return held, err
}

// leaseOf is lease of a workflow just read, a refusal not logged: an agent that
// comes back sends all it logged since.
func (s *RPC) leaseOf(ctx context.Context, workflow *model.Workflow, attempt int) (*leased, error) {
	agent, err := s.getAgentFromContext(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.store.GetPipeline(workflow.PipelineID)
	if err != nil {
		log.Error().Err(err).Msgf("cannot find pipeline with id %d", workflow.PipelineID)
		return nil, err
	}
	repo, err := s.store.GetRepo(p.RepoID)
	if err != nil {
		log.Error().Err(err).Msgf("cannot find repo with id %d", p.RepoID)
		return nil, err
	}
	if !agent.CanAccessRepo(repo) {
		log.Error().Err(ErrAgentIllegalRepo).Int64("agentID", agent.ID).Int64("repoId", repo.ID).Send()
		return nil, fmt.Errorf("%w: agentId=%d repoID=%d", ErrAgentIllegalRepo, agent.ID, repo.ID)
	}
	if err := checkHolder(workflow, queue.Holder{AgentID: agent.ID, Attempt: attempt}); err != nil {
		return nil, err
	}
	return &leased{agent: agent, workflow: workflow, pipeline: p, repo: repo}, nil
}

// checkHolder checks that the attempt of the workflow, as stored, is the
// holder's.
func checkHolder(workflow *model.Workflow, holder queue.Holder) error {
	switch {
	case workflow.AgentID != holder.AgentID:
		return fmt.Errorf("%w: %w: agentId=%d workflowAgentId=%d", rpc.ErrAttemptOver, ErrAgentIllegalWorkflowAgentID,
			holder.AgentID, workflow.AgentID)
	case !holder.Named(workflow.Attempt, workflow.NamesAttempt):
		return fmt.Errorf("%w: attempt=%d workflowAttempt=%d", rpc.ErrAttemptOver, holder.Attempt, workflow.Attempt)
	}
	return nil
}

// isActiveState returns true for states where work is in progress or not yet started.
func isActiveState(state model.StatusValue) bool {
	switch state {
	case model.StatusCreated,
		model.StatusPending,
		model.StatusRunning:
		return true
	default:
		return false
	}
}

// isDoneState returns true for terminal states where no further work will happen.
func isDoneState(state model.StatusValue) bool {
	return state.IsDone()
}

// checkWorkflowAllowsStepUpdate validates whether the workflow state permits
// the given step state update. If the workflow is active (created/pending/running),
// any step update is allowed. If the workflow is in a terminal state, only
// updates that would move the step into a terminal state are permitted — this
// lets the agent report final results for steps that completed after the
// workflow was already marked done.
func checkWorkflowAllowsStepUpdate(workflowState model.StatusValue, step *model.Step, state rpc.StepState) error {
	if isActiveState(workflowState) {
		return nil
	}

	newStep, _, err := pipeline.CalcStepStatus(*step, state)
	if err != nil {
		return err
	}
	if isDoneState(newStep.State) {
		return nil
	}

	retErr := ErrAgentIllegalWorkflowReRunStateChange
	log.Error().Err(retErr).Msg("caught agent performing illegal instruction")
	return retErr
}

// checkAgentReportedInitState validates the workflow state an agent reports
// on Init. An agent always stamps Started before calling Init and cannot know
// a cancel or timeout result yet, so a zero Started or a set Canceled or
// TimedOut flag cannot come from a compatible agent.
func checkAgentReportedInitState(agentID int64, state rpc.WorkflowState) error {
	if state.Started == 0 || state.Canceled || state.TimedOut {
		retErr := ErrAgentImpossibleWorkflowState
		log.Error().Err(retErr).Int64("agentID", agentID).Msgf("init: impossible workflow state reported: %#v", state)
		return retErr
	}
	return nil
}

// checkAgentReportedDoneState validates the workflow state an agent reports
// on Done. A canceled or timed out workflow was necessarily started, so
// Canceled or TimedOut combined with a zero Started timestamp cannot come from
// a compatible agent.
// A timed out workflow is a canceled one, so TimedOut without Canceled
// cannot come from one either.
func checkAgentReportedDoneState(agentID int64, state rpc.WorkflowState) error {
	if ((state.Canceled || state.TimedOut) && state.Started == 0) || (state.TimedOut && !state.Canceled) {
		retErr := ErrAgentImpossibleWorkflowState
		log.Error().Err(retErr).Int64("agentID", agentID).Msgf("done: impossible workflow state reported: %#v", state)
		return retErr
	}
	return nil
}

// checkWorkflowState checks if a workflow's own state allows it to be
// initialized or marked as done. A workflow that is already in a terminal
// state (success, failure, killed, …) must not be re-run, and a blocked
// workflow must not be started by an agent.
func checkWorkflowState(state model.StatusValue) (err error) {
	switch state {
	case model.StatusCreated,
		model.StatusPending,
		model.StatusRunning:
		return nil

	case model.StatusBlocked:
		err = ErrAgentIllegalWorkflowRun

	default:
		err = ErrAgentIllegalWorkflowReRunStateChange
	}

	if err != nil {
		log.Error().Err(err).Msg("caught agent performing illegal instruction")
	}
	return err
}

func allowAppendingLogs(currPipeline *model.Pipeline, currStep *model.Step) error {
	// As long as pipeline is running just let the agent send logs
	if currStep.State == model.StatusRunning || currPipeline.Status == model.StatusRunning {
		return nil
	}
	// else give some delay where log caches can drain and be send ... because of network outage / server restart / ...
	if time.Unix(max(currPipeline.Finished, currStep.Finished), 0).Add(logStreamDelayAllowed).After(time.Now()) {
		return nil
	}

	err := ErrAgentIllegalLogStreaming
	log.Error().Err(err).Msg("caught agent performing illegal instruction")
	return err
}

// checkAgentReportedStepState validates a step state an agent reports on
// Update. A step its own timeout ended has exited, one the workflow's timeout
// stopped is canceled, and a skipped step never ran to time out: TimedOut
// with neither, or with Skipped, cannot come from a compatible agent.
func checkAgentReportedStepState(agentID int64, state rpc.StepState) error {
	if state.TimedOut && (state.Skipped || !state.Exited && !state.Canceled) {
		retErr := ErrAgentImpossibleStepState
		log.Error().Err(retErr).Int64("agentID", agentID).Msgf("update: impossible step state reported: %#v", state)
		return retErr
	}
	if after := state.After; after != nil {
		if !slices.Contains(afterStatuses, after.CommandsStatus) || after.Status != string(model.StatusRunning) && !slices.Contains(afterStatuses, after.Status) || after.LogFrom < 0 {
			log.Error().Err(ErrAgentImpossibleStepState).Int64("agentID", agentID).Msgf("update: impossible after of a step reported: %#v", *after)
			return ErrAgentImpossibleStepState
		}
	}
	return nil
}

// afterStatuses are how the commands of a step with an after may end, and that itself.
var afterStatuses = []string{
	string(model.StatusSuccess), string(model.StatusFailure), string(model.StatusTimeout), string(model.StatusKilled),
}
