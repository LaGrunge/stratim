// Copyright 2022 Woodpecker Authors
// Copyright 2021 Informatyka Boguslawski sp. z o.o. sp.k., http://www.ib.pl/
// Copyright 2018 Drone.IO Inc.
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
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	grpc_metadata "google.golang.org/grpc/metadata"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/metric"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
)

type ctxKey struct{}

// agentIDKey is a non imitable context key.
var agentIDKey = &ctxKey{}

// updateAgentLastWorkDelay the delay before the LastWork info should be updated.
const updateAgentLastWorkDelay = time.Minute

type RPC struct {
	scheduler scheduler.Scheduler
	logger    logging.Log
	store     store.Store
	// end follows a workflow's end, its Done's or its settle's.
	end pipeline.WorkflowEnd
	// stepJobs queues the background jobs of the steps that end; none if
	// nil.
	stepJobs StepJobs
	// outputs keeps the outputs of the steps; none are if nil.
	outputs *outputs.Service
	// killedCheckInterval replaces the const of the name when set; only
	// tests set it.
	killedCheckInterval time.Duration
	// working are the agents whose leases are extended.
	working workingAgents
	// now is the clock the SLIs are timed on; time.Now if nil.
	now func() time.Time
}

// Next blocks until it provides the next workflow to execute.
func (s *RPC) Next(c context.Context, agentFilter rpc.Filter) (*rpc.Workflow, error) {
	if hostname, err := s.getHostnameFromContext(c); err == nil {
		log.Debug().Msgf("agent connected: %s: polling", hostname)
	}

	agent, err := s.getAgentFromContext(c)
	if err != nil {
		return nil, err
	}

	if agent.NoSchedule {
		time.Sleep(1 * time.Second)
		return nil, nil
	}

	agentServerLabels, err := agent.GetServerLabels()
	if err != nil {
		return nil, err
	}

	// enforce labels from server by overwriting agent labels
	if agentFilter.Labels == nil {
		agentFilter.Labels = make(map[string]string)
	}
	maps.Copy(agentFilter.Labels, agentServerLabels)

	agentFilter.Capabilities = capabilitiesOf(c)

	log.Trace().Msgf("Agent %s[%d] tries to pull task with labels: %v", agent.Name, agent.ID, agentFilter.Labels)

	rpcWorkflow, err := s.scheduler.Poll(c, agent.ID, agentFilter, func() bool { return s.unchanged(agent) }, func(task *model.Task) error {
		return s.skip(c, task)
	})
	if errors.Is(err, queue.ErrWorkerKicked) {
		return nil, nil // it polls again at once
	}
	if err != nil || rpcWorkflow == nil {
		return nil, err
	}
	s.declareOutputs(c, rpcWorkflow)
	return rpcWorkflow, nil
}

// unchanged tells whether the agent is still there and takes the same tasks as when it was
// read: it may have been changed after that, before its poll was in the queue to be ended.
func (s *RPC) unchanged(agent *model.Agent) bool {
	now, err := s.store.AgentFind(agent.ID)
	if err != nil {
		log.Warn().Err(err).Int64("agent_id", agent.ID).Msg("the agent gets no task: it cannot be read")
		return false
	}
	return !now.NoSchedule && now.OrgID == agent.OrgID && maps.Equal(now.Filters, agent.Filters) &&
		slices.Equal(now.Capabilities, agent.Capabilities)
}

// Wait blocks until the workflow with the given ID is completed or got canceled.
// Used to let agents wait for cancel signals from server side.
func (s *RPC) Wait(c context.Context, workflowID string, attempt int) (canceled bool, err error) {
	held, err := s.lease(c, workflowID, attempt)
	if err != nil {
		return false, err
	}

	if err := s.waitHeld(c, workflowID, held.holder(attempt)); err != nil {
		if errors.Is(err, queue.ErrCancel) {
			// we explicit send a cancel signal
			log.Debug().Str("workflowID", workflowID).Msg("while waiting the queue reported the workflow as canceled")
			return true, nil
		}
		if errors.Is(err, queue.ErrTaskExpired) {
			err = fmt.Errorf("%w: %w", rpc.ErrAttemptOver, err)
		}
		// unknown error happened
		log.Error().Err(err).Str("workflowID", workflowID).Msg("while waiting the queue returned an unexpected error")
		return false, err
	}

	// workflow finished and on issues appeared
	log.Debug().Str("workflowID", workflowID).Msg("queue reported the workflow as finished")
	return false, nil
}

// killedCheckInterval is how often WaitKilled checks the workflow's
// stored state, and Wait whether the queue holds a workflow it did not: more
// often than the queue looks for workflows to adopt (a minute), so that the
// agent of one adopted listens for a cancel soon after.
const killedCheckInterval = 15 * time.Second

// waitHeld waits on the workflow of id in the queue, see queue.Queue.Wait.
// One the queue does not hold, not ended in the store, it waits for: the
// queue adopts one running that it lost (see queue.WithTaskStore), which this
// checks every killedCheckInterval, its agent listening for a cancel from
// then. One ended meanwhile, the server ended it, as for a workflow canceled:
// ErrCancel, its agent stops. So it does of one whose attempt is over
// meanwhile: rpc.ErrAttemptOver.
func (s *RPC) waitHeld(c context.Context, workflowID string, holder queue.Holder) error {
	interval := s.killedCheckInterval
	if interval == 0 {
		interval = killedCheckInterval
	}
	for {
		err := s.scheduler.Wait(c, holder, workflowID)
		if !errors.Is(err, queue.ErrNotFound) {
			return err
		}
		if state, err := s.storedState(workflowID, holder); err != nil {
			return err
		} else if state.IsDone() {
			return queue.ErrCancel
		}
		select {
		case <-c.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// WaitKilled blocks, for a workflow its agent was told canceled, until its
// finalizers are to be stopped too: the queue tells, or the workflow is
// stored ended. The queue does not have a task after a server restart: a
// second cancel then kills the workflow in the store only, which this
// checks every killedCheckInterval.
func (s *RPC) WaitKilled(c context.Context, workflowID string, attempt int) (killed bool, err error) {
	held, err := s.lease(c, workflowID, attempt)
	if err != nil {
		return false, err
	}
	holder := held.holder(attempt)

	ctx, cancel := context.WithCancelCause(c)
	defer cancel(nil)
	waited := make(chan error, 1)
	go func() { waited <- s.scheduler.WaitKilled(ctx, holder, workflowID) }()

	interval := s.killedCheckInterval
	if interval == 0 {
		interval = killedCheckInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case err := <-waited:
			if errors.Is(err, queue.ErrCancel) {
				log.Debug().Str("workflowID", workflowID).Msg("the queue stops the canceled workflow's finalizers")
				return true, nil
			}
			return false, err
		case <-ticker.C:
			state, err := s.storedState(workflowID, holder)
			if err != nil {
				return false, err
			}
			if state.IsDone() {
				log.Debug().Str("workflowID", workflowID).Msg("the workflow ended: its finalizers stop")
				return true, nil
			}
		}
	}
}

// storedState is the state the workflow of id is stored with now, none when
// it cannot tell, and rpc.ErrAttemptOver if its attempt is not the holder's
// any more.
func (s *RPC) storedState(id string, holder queue.Holder) (model.StatusValue, error) {
	workflowID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return "", nil //nolint:nilerr // not told
	}
	workflow, err := s.store.WorkflowLoad(workflowID)
	if err != nil {
		log.Error().Err(err).Str("workflowID", id).Msg("cannot load the workflow its agent asks about")
		return "", nil
	}
	return workflow.State, checkHolder(workflow, holder)
}

// Extend extends the lease for the workflow with the given ID.
func (s *RPC) Extend(c context.Context, workflowID string, attempt int) error {
	return s.extend(c, workflowID, attempt, func(holder queue.Holder) error {
		return s.scheduler.Extend(c, holder, workflowID)
	})
}

// ExtendFinalizing extends the lease for the workflow with the given ID, its
// agent telling when its finalizers' time ends.
func (s *RPC) ExtendFinalizing(c context.Context, workflowID string, attempt int, finalizeDeadline time.Time) error {
	return s.extend(c, workflowID, attempt, func(holder queue.Holder) error {
		return s.scheduler.ExtendFinalizing(c, holder, workflowID, finalizeDeadline)
	})
}

// extend extends a lease with extendLease. The queue holds the lease and
// knows its holder: the store is not asked, so that a store away for longer
// than a lease lasts ends none.
func (s *RPC) extend(c context.Context, workflowID string, attempt int, extendLease func(queue.Holder) error) error {
	agentID, err := agentIDFromContext(c)
	if err != nil {
		return err
	}
	err = extendLease(queue.Holder{AgentID: agentID, Attempt: attempt})
	if errors.Is(err, queue.ErrNotFound) || errors.Is(err, queue.ErrAgentMissMatch) {
		// the store tells whether its attempt is over
		if _, leaseErr := s.lease(c, workflowID, attempt); leaseErr != nil {
			return leaseErr
		}
	}
	if err != nil {
		return err
	}
	if s.working.due(agentID, s.clock()) {
		go func() { // the next extension waits for the answer to this one
			agent, err := s.store.AgentFind(agentID)
			if err == nil {
				err = s.updateAgentLastWork(agent)
			}
			if err != nil {
				log.Warn().Err(err).Int64("agent_id", agentID).Msg("cannot store when the agent last worked")
			}
		}()
	}
	return nil
}

// Update let agent updates the step state at the server.
func (s *RPC) Update(c context.Context, strWorkflowID string, attempt int, state rpc.StepState) error {
	// before the lease is checked: a step read of an attempt that is over then
	// is not written, as it is at another one of its own by then
	step, err := s.store.StepByUUID(state.StepUUID)
	if err != nil {
		log.Error().Err(err).Msgf("cannot find step with uuid %s", state.StepUUID)
		return err
	}

	// check before agent can alter some state
	held, err := s.lease(c, strWorkflowID, attempt)
	if err != nil {
		return err
	}
	agent, workflow, currentPipeline, repo := held.agent, held.workflow, held.pipeline, held.repo

	if step.PipelineID != workflow.PipelineID || step.PPID != workflow.PID {
		msg := fmt.Sprintf("agent returned status with step uuid '%s' which does not belong to current pipeline", state.StepUUID)
		log.Error().
			Int64("stepPipelineID", step.PipelineID).
			Int64("currentPipelineID", currentPipeline.ID).
			Int64("workflowID", workflow.ID).
			Msg(msg)
		return errors.New(msg)
	}

	// sanitize agent input: reject states no compatible agent can produce
	if err := checkAgentReportedStepState(agent.ID, state); err != nil {
		return err
	}

	// sanitize agent input: only allow step updates that the workflow state permits
	if err := checkWorkflowAllowsStepUpdate(workflow.State, step, state); err != nil {
		if state.Exited && step.State.IsDone() {
			// its end is written, and its report made again, or late
			s.stepFinished(c, step)
			return nil
		}
		return err
	}

	if s.stepJobs != nil && stepEnds(state) && !step.State.IsDone() {
		// queued before the end is written: a server that stops in between
		// leaves the jobs, which wait for the end, never the end without them
		if err := s.stepJobs.Ended(step); err != nil {
			if transient.Is(err) {
				// the agent reports the end again
				return fmt.Errorf("queue the jobs of the end of step %d: %w", step.ID, err)
			}
			log.Error().Err(err).Int64("step", step.ID).Msg("rpc.update: cannot queue the jobs of the step's end")
		}
	}
	if step.Type == model.StepTypeClone && state.Exited && state.ExitCode == 0 && (state.Error == "" || state.BuiltCommit != "") && !state.Canceled {
		// before the end too: an ended clone has its commit, and a report
		// tried again finds the step not ended
		if err := s.storeBuiltCommit(workflow, step, state.BuiltCommit); err != nil {
			if transient.Is(err) {
				// the agent reports the end again
				return fmt.Errorf("store the commit built by workflow %d: %w", workflow.ID, err)
			}
			log.Error().Err(err).Int64("workflow", workflow.ID).Msg("rpc.update: cannot store the commit the workflow builds")
		}
	}
	wasDone := step.State.IsDone()
	updateErr := pipeline.UpdateStepStatus(c, s.store, s.end, step, state)
	if errors.Is(updateErr, pipeline.ErrStepEnded) {
		if _, err := s.storedState(strWorkflowID, held.holder(attempt)); err != nil {
			return err
		}
	}
	// counted by the report that ended the step, not by one made again
	ended := state.Exited && !wasDone && step.State.IsDone()

	if metric.FailurePipelineStepInfoCount != nil && ended && step.State.IsFailure() {
		metric.FailurePipelineStepInfoCount.WithLabelValues(workflow.Name, repo.FullName, step.Name, string(step.Type)).Inc()
	}

	if metric.StepDurationRecord != nil && ended && step.Started > 0 && step.CommandsEnd() >= step.Started {
		duration := step.CommandsEnd() - step.Started
		metric.StepDurationRecord.WithLabelValues(
			workflow.Name,
			repo.FullName,
			step.Name,
			string(step.Type),
		).Observe(float64(duration))
	}

	if updateErr != nil {
		if (state.Skipped || state.After != nil || stepEnds(state)) && transient.Is(updateErr) {
			// the agent reports the end again
			return fmt.Errorf("store the end of step %d: %w", step.ID, updateErr)
		}
		log.Error().Err(updateErr).Msg("rpc.update: cannot update step")
	}

	err = s.publishStep(c, repo, currentPipeline, workflow)
	if state.Exited && !transient.Is(err) { // else the agent reports again
		s.stepFinished(c, step)
	}
	return err
}

// stepFinished has the log of a step that ended finalized.
func (s *RPC) stepFinished(c context.Context, step *model.Step) {
	if err := server.Config.Services.LogStore.StepFinished(c, step); err != nil {
		log.Error().Err(err).Int64("step", step.ID).Msg("log store could not finalize the step log")
	}
}

// publishStep tells that a step of the workflow changed.
func (s *RPC) publishStep(c context.Context, repo *model.Repo, currentPipeline *model.Pipeline, workflow *model.Workflow) error {
	// a step changes its workflow alone: the pipeline is published with it,
	// as reading the whole tree on each step's change of a pipeline of
	// thousands of steps costs the server more than the steps do
	var err error
	if workflow.Children, err = s.store.StepListFromWorkflowFind(workflow); err != nil {
		log.Error().Err(err).Msg("cannot list the steps of the workflow")
		return err
	}
	changed := *currentPipeline
	changed.Workflows = []*model.Workflow{workflow}
	return s.scheduler.PublishWorkflowEvent(c, repo, &changed, func() ([]*model.Workflow, error) {
		return s.store.WorkflowGetTree(currentPipeline)
	})
}

// storeBuiltCommit stores the commit a clone step that passed reported, see
// WorkflowBuiltCommit; what is no commit is one not known. A step after the
// clone that started already tells that the clone had ended before, its
// report lost: the workflow runs again.
func (s *RPC) storeBuiltCommit(workflow *model.Workflow, clone *model.Step, commit string) error {
	if commit != "" && !model.IsFullCommit(commit) {
		commit = model.BuiltCommitUnknown
	}
	first := !clone.State.IsDone()
	if first {
		steps, err := s.store.StepListFromWorkflowFind(workflow)
		if err != nil {
			return err
		}
		first = !slices.ContainsFunc(steps, func(step *model.Step) bool {
			return step.PID > clone.PID && step.Started != 0
		})
	}
	return s.store.WorkflowBuiltCommit(workflow.ID, workflow.Attempt, commit, first)
}

// Init signals the workflow is initialized.
func (s *RPC) Init(c context.Context, strWorkflowID string, attempt int, state rpc.WorkflowState) error {
	// check before agent can alter some state
	held, err := s.lease(c, strWorkflowID, attempt)
	if err != nil {
		return err
	}
	agent, workflow, currentPipeline, repo := held.agent, held.workflow, held.pipeline, held.repo

	// check workflow's own state to prevent re-initializing a finished or blocked workflow
	if err := checkWorkflowState(workflow.State); err != nil {
		return err
	}

	// sanitize agent input: reject states no compatible agent can produce
	if err := checkAgentReportedInitState(agent.ID, state); err != nil {
		return err
	}

	if currentPipeline.Status == model.StatusPending {
		// only a pending one: a cancel claimed meanwhile stays
		started, won, err := pipeline.UpdateToStatusRunning(s.store, *currentPipeline, state.Started)
		switch {
		case err != nil:
			log.Error().Err(err).Msgf("init: cannot update pipeline %d state", currentPipeline.ID)
		case won:
			currentPipeline = started
			s.pipelineStarted(agent, started)
		default:
			if latest, err := s.store.GetPipeline(currentPipeline.ID); err == nil {
				currentPipeline = latest
			}
		}
	}

	event := currentPipeline.Event
	defer func() {
		s.end.MarkStatuses(event, workflow.PipelineID, workflow.ID)
		currentPipeline.Workflows, _ = s.store.WorkflowGetTree(currentPipeline)

		if err := s.scheduler.PublishPipelineEvent(c, repo, currentPipeline); err != nil {
			log.Error().Err(err).Msg("could not publish pipeline state change to pubsub")
		}
	}()

	// only a pending one: an Init retried, or a cancel that skipped it
	// meanwhile, leaves it as it is
	if _, won, err := pipeline.UpdateWorkflowStatusToRunning(s.store, *workflow, state); err != nil {
		return err
	} else if !won {
		log.Debug().Msgf("init: workflow %d is not pending any more", workflow.ID)
		if _, err := s.storedState(strWorkflowID, held.holder(attempt)); err != nil {
			return err
		}
	}

	return s.updateAgentLastWork(agent)
}

// Done marks the workflow with the given ID as stopped.
func (s *RPC) Done(c context.Context, strWorkflowID string, attempt int, state rpc.WorkflowState) error {
	// check before agent can alter some state
	held, err := s.lease(c, strWorkflowID, attempt)
	if err != nil {
		return err
	}
	// sanitize agent input: reject states no compatible agent can produce
	if err := checkAgentReportedDoneState(held.agent.ID, state); err != nil {
		return err
	}
	if err := s.done(c, held, held.holder(attempt), state); err != nil {
		return err
	}
	return s.updateAgentLastWork(held.agent)
}

// skip ends a workflow that is not to run, as its dependencies ended: no agent
// has it.
func (s *RPC) skip(c context.Context, task *model.Task) error {
	workflowID, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		return err
	}
	held := new(leased)
	if held.workflow, err = s.store.WorkflowLoad(workflowID); err != nil {
		return err
	}
	if held.pipeline, err = s.store.GetPipeline(held.workflow.PipelineID); err != nil {
		return err
	}
	if held.repo, err = s.store.GetRepo(held.pipeline.RepoID); err != nil {
		return err
	}
	holder := queue.Holder{Attempt: task.Attempt}
	if err := checkHolder(held.workflow, holder); err != nil {
		return err
	}
	return s.done(c, held, holder, rpc.WorkflowState{})
}

// done ends the workflow with the state, as its holder tells.
func (s *RPC) done(c context.Context, held *leased, holder queue.Holder, state rpc.WorkflowState) (err error) {
	workflow, currentPipeline, repo := held.workflow, held.pipeline, held.repo
	strWorkflowID := strconv.FormatInt(workflow.ID, 10)

	// read after: if its end is written below, no attempt began meanwhile
	workflow.Children, err = s.store.StepListFromWorkflowFind(workflow)
	if err != nil {
		return err
	}

	// check workflow's own state to prevent finishing an already-finished or blocked workflow
	if err := checkWorkflowState(workflow.State); err != nil {
		s.releaseEnded(c, strWorkflowID, workflow.State)
		// a Done tried again: its first try may have ended the workflow but
		// not its steps or its pipeline
		if endErr := s.endRestOfEnded(c, repo, currentPipeline, workflow, state); endErr != nil {
			return endErr
		}
		return err
	}

	logger := log.With().
		Str("repo_id", fmt.Sprint(repo.ID)).
		Str("pipeline_id", fmt.Sprint(currentPipeline.ID)).
		Str("workflow_id", strWorkflowID).Logger()

	logger.Debug().Msgf("workflow state in store: %#v", workflow)
	logger.Debug().Msgf("gRPC Done with state: %#v", state)

	// End any still-running children (e.g. service containers) before
	// computing the workflow status, so their final state is reflected;
	// they are written once the workflow's end is.
	ended := s.completeChildrenIfParentCompleted(workflow, state)

	if workflow, err = pipeline.UpdateWorkflowStatusToDone(s.store, *workflow, state); err != nil {
		if errors.Is(err, pipeline.ErrWorkflowEnded) {
			ended, err := s.storedState(strWorkflowID, holder)
			if err != nil {
				// it runs again: the queue holds another attempt, not this one
				return err
			}
			// settled or swept meanwhile: that end stands
			logger.Warn().Msg("done: the workflow ended already")
			if ended != "" {
				s.releaseEnded(c, strWorkflowID, ended)
			}
			return nil
		}
		// not written: the agent tries again, the compare-and-set making that
		// safe; nothing else is written, the queue keeps it
		logger.Error().Err(err).Msgf("pipeline.UpdateWorkflowStatusToDone: cannot update workflow state: %s", err)
		return err
	}
	// steps not written: the agent tries again for them (see endRestOfEnded)
	stepsErr := s.storeSteps(ended)

	// The queue gets the status the workflow was stored with: the workflows
	// depending on it run or not by it.
	var queueErr error
	if workflow.State == model.StatusFailure && state.Error != "" {
		queueErr = s.scheduler.Error(c, strWorkflowID, fmt.Errorf("workflow finished with error %s", state.Error))
	} else {
		queueErr = s.scheduler.Done(c, strWorkflowID, workflow.State)
	}
	if queueErr != nil {
		logger.Error().Err(queueErr).Msg("queue.Done: cannot ack workflow")
	}

	if err := s.end.Ended(c, logger, repo, currentPipeline, workflow); err != nil {
		return err
	}
	return stepsErr
}

// Log writes a log entry to the database and publishes it to the pubsub.
// An explicit stepUUID makes it obvious that all entries must come from the same step.
// They are kept in the log of the attempt of the step they are of.
func (s *RPC) Log(c context.Context, stepUUID string, attempt int, rpcLogEntries []*rpc.LogEntry) error {
	// before the lease is checked: the lines go to the log of the attempt of
	// the step read here, whichever is over by the time they are written
	step, err := s.store.StepByUUID(stepUUID)
	if err != nil {
		return fmt.Errorf("could not find step with uuid %s in store: %w", stepUUID, err)
	}

	workflow, err := s.store.WorkflowByStep(step)
	if err != nil {
		log.Error().Err(err).Msgf("cannot find workflow for step uuid %s", stepUUID)
		return err
	}

	// check before agent can alter some state
	held, err := s.leaseOf(c, workflow, attempt)
	if err != nil {
		return err
	}
	agent, currentPipeline := held.agent, held.pipeline

	// sanitize agent input
	if err := allowAppendingLogs(currentPipeline, step); err != nil {
		return fmt.Errorf("can not alter logs: %w", err)
	}

	err = s.updateAgentLastWork(agent)
	if err != nil {
		return err
	}

	if step.LogGone(step.Attempt) {
		// late lines of a log that somebody deleted: taken, so that they are not sent
		// again, and not kept
		return nil
	}

	if s.stepJobs != nil && step.State.IsDone() {
		// lines held back by the agent, after the step's end: what was read
		// of its log is read again
		if err := s.stepJobs.Logged(step); err != nil {
			log.Error().Err(err).Int64("step", step.ID).Msg("rpc.log: cannot queue the jobs of lines logged after the end")
		}
	}

	var logEntries []*model.LogEntry

	for _, rpcLogEntry := range rpcLogEntries {
		if rpcLogEntry.StepUUID != stepUUID {
			return fmt.Errorf("expected step UUID %s, got %s", stepUUID, rpcLogEntry.StepUUID)
		}
		logEntries = append(logEntries, &model.LogEntry{
			StepID:  step.ID,
			Time:    rpcLogEntry.Time,
			Line:    rpcLogEntry.Line,
			Data:    rpcLogEntry.Data,
			Type:    model.LogEntryType(rpcLogEntry.Type),
			Attempt: step.Attempt,
		})
	}

	// the step wrote, whether its lines are stored or not
	if stalls := server.Config.Services.Stalls; stalls != nil {
		stalls.Output(step.ID, s.clock())
	}

	err = server.Config.Services.LogStore.LogAppend(c, step, logEntries)
	if s.deletedMeanwhile(context.WithoutCancel(c), step, stepUUID) {
		return nil
	}
	if transient.Is(err) {
		// the agent sends the lines again, which drops the ones written already
		return logNotStoredError{fmt.Errorf("store log entries: %w", err)}
	}

	// once they are stored, or never will be: those sent again are not shown twice.
	// make sure writes to pubsub are non blocking (https://github.com/woodpecker-ci/woodpecker/blob/c919f32e0b6432a95e1a6d3d0ad662f591adf73f/server/logging/log.go#L9)
	go func() {
		// write line to listening web clients
		if err := s.logger.Write(c, step.ID, logEntries); err != nil {
			log.Error().Err(err).Msgf("rpc server could not write to logger")
		}
	}()

	if err != nil {
		// the agent says in the log that they are missing
		return logNotStoredError{fmt.Errorf("store log entries: %w", err)}
	}
	s.logsStored(rpcLogEntries)

	return nil
}

// deletedMeanwhile tells whether the log of the attempt of the step was deleted since the
// step was read, and deletes the lines written since then. Lines written before the step is
// marked are deleted by who marks it, those after it here.
func (s *RPC) deletedMeanwhile(ctx context.Context, step *model.Step, uuid string) bool {
	now, err := s.store.StepByUUID(uuid)
	if err != nil {
		// nobody reads them if it was, and the scan of the logs deletes them
		log.Warn().Err(err).Int64("step", step.ID).Msg("rpc.log: cannot tell whether the log was deleted meanwhile")
		return false
	}
	if !now.LogGone(step.Attempt) {
		return false
	}
	now.Attempt = step.Attempt // it may run again since
	if err := server.Config.Services.LogStore.LogDelete(ctx, now); err != nil {
		log.Error().Err(err).Int64("step", step.ID).Msg("rpc.log: cannot delete the lines that came while the log was deleted, the scan of the logs does")
	}
	return true
}

func (s *RPC) RegisterAgent(ctx context.Context, info rpc.AgentInfo) (int64, error) {
	agent, err := s.getAgentFromContext(ctx)
	if err != nil {
		return -1, err
	}

	if agent.Name == "" {
		if hostname, err := s.getHostnameFromContext(ctx); err == nil {
			agent.Name = hostname
		}
	}

	// an agent registers with no backend the first time only
	booted := agent.Backend == "" && !agent.IsSystemAgent()
	agent.Backend = info.Backend
	agent.Platform = info.Platform
	agent.Capacity = int32(info.Capacity)
	agent.Version = info.Version
	agent.ProtoVersion = proto.Version // it was refused else
	agent.CustomLabels = info.CustomLabels
	had := agent.Capabilities
	agent.Capabilities, agent.Lacks = capabilitiesOf(ctx), info.Lacks

	err = s.store.AgentUpdate(agent)
	if err != nil {
		return -1, err
	}
	if len(model.Lacks(agent.Capabilities, had)) > 0 {
		// its open polls came without what it is able to now: it polls again
		s.scheduler.KickAgentWorkers(agent.ID)
	}
	if booted {
		s.agentBooted(agent)
	}

	return agent.ID, nil
}

// UnregisterAgent removes the agent from the database.
func (s *RPC) UnregisterAgent(ctx context.Context) error {
	agent, err := s.getAgentFromContext(ctx)
	if !agent.IsSystemAgent() {
		// registered with individual agent token -> do not unregister
		return nil
	}
	log.Debug().Msgf("un-registering agent with ID %d", agent.ID)
	if err != nil {
		return err
	}

	err = s.store.AgentDelete(agent)

	return err
}

func (s *RPC) ReportHealth(ctx context.Context, status string, sending bool) error {
	agent, err := s.getAgentFromContext(ctx)
	if err != nil {
		return err
	}

	if status != "I am alive!" {
		//nolint:staticcheck
		return errors.New("Are you alive?")
	}

	agent.LastContact = time.Now().Unix()
	agent.ProtoVersion = proto.Version // it was refused else
	if sending {
		agent.LastWork = agent.LastContact
	}

	return s.store.AgentSeen(agent)
}

// completeChildrenIfParentCompleted ends, in memory, the steps of a done
// workflow still pending or running, and returns them to be written once
// the workflow's end is. A step the workflow's end stopped was killed (a
// service: success); one that never started when the workflow was canceled
// or timed out is canceled: it was not killed by anyone.
func (s *RPC) completeChildrenIfParentCompleted(completedWorkflow *model.Workflow, state rpc.WorkflowState) []*model.Step {
	var ended []*model.Step
	for _, c := range completedWorkflow.Children {
		if !c.Running() {
			continue
		}
		end := pipeline.StepEndWorkflowDone
		if state.Canceled || state.TimedOut {
			end = pipeline.StepEndWorkflowStopped
		}
		c.State = pipeline.StepEndState(c, end)
		if c.Started != 0 {
			c.Finished = state.Finished
		}
		ended = append(ended, c)
	}
	return ended
}

// releaseEnded drops from the queue a workflow its agent reports done that
// ended already (settled, swept), with the state it ended with, so that its
// agent does not hold it any more; not one blocked, which never ran.
func (s *RPC) releaseEnded(c context.Context, workflowID string, state model.StatusValue) {
	if state == model.StatusBlocked {
		return
	}
	if err := s.scheduler.Done(c, workflowID, state); err != nil && !errors.Is(err, queue.ErrNotFound) {
		log.Error().Err(err).Str("workflow_id", workflowID).Msg("cannot release an ended workflow from the queue")
	}
}

// endRestOfEnded writes what a Done whose workflow ended already may not
// have written, the store failing after the workflow's end: the ends of
// its steps still running, as state tells, and the end of its pipeline if
// it was its last workflow. Both writes are compare-and-set, so a Done sent
// again after one that wrote everything changes nothing. The agent tries
// again on the error of either. The status of the workflow is sent to its forge
// too, which is told once of the same.
func (s *RPC) endRestOfEnded(c context.Context, repo *model.Repo, currentPipeline *model.Pipeline, workflow *model.Workflow, state rpc.WorkflowState) error {
	if !workflow.State.IsDone() {
		return nil
	}
	if err := s.storeSteps(s.completeChildrenIfParentCompleted(workflow, state)); err != nil {
		return err
	}
	s.end.MarkStatuses(currentPipeline.Event, currentPipeline.ID, workflow.ID)
	if currentPipeline.Status.IsDone() {
		return s.publishEnd(c, repo, currentPipeline.ID)
	}
	logger := log.With().
		Str("repo_id", fmt.Sprint(repo.ID)).
		Str("pipeline_id", fmt.Sprint(currentPipeline.ID)).
		Str("workflow_id", fmt.Sprint(workflow.ID)).Logger()
	if err := s.end.EndPipeline(c, logger, repo, currentPipeline); err != nil {
		return err
	}
	return s.publishEnd(c, repo, currentPipeline.ID)
}

// publishEnd tells of a pipeline as it is stored: the end of it, or of its
// workflow, was written, the event of it may not have been told. One told
// already changes nothing.
func (s *RPC) publishEnd(c context.Context, repo *model.Repo, pipelineID int64) error {
	stored, err := s.store.GetPipeline(pipelineID)
	if err != nil {
		return err
	}
	if stored.Workflows, err = s.store.WorkflowGetTree(stored); err != nil {
		return err
	}
	return s.scheduler.PublishPipelineEvent(c, repo, stored)
}

// storeSteps writes the ends of steps not ended meanwhile, logging what it
// cannot.
func (s *RPC) storeSteps(steps []*model.Step) error {
	var errs error
	for _, step := range steps {
		if s.stepJobs != nil && step.Started != 0 {
			// ended by its workflow's end, it may have logged results
			if err := s.stepJobs.Ended(step); err != nil {
				log.Error().Err(err).Int64("step", step.ID).Msg("done: cannot queue the jobs of the step's end")
			}
		}
		if _, err := s.store.StepFinish(step, model.StatusPending, model.StatusRunning); err != nil {
			log.Error().Err(err).Msgf("done: cannot update step_id %d child state", step.ID)
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

func agentIDFromContext(ctx context.Context) (int64, error) {
	rawAgentID := ctx.Value(agentIDKey)
	if rawAgentID == nil {
		return 0, errors.New("agent_id is not provided")
	}
	agentID, ok := rawAgentID.(int64)
	if !ok {
		return 0, errors.New("agent_id is not a valid integer")
	}
	return agentID, nil
}

func (s *RPC) getAgentFromContext(ctx context.Context) (*model.Agent, error) {
	agentID, err := agentIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.store.AgentFind(agentID)
}

// workingAgents tells when it is time to store that an agent works, so that
// extending a lease does not read it from the store each time.
type workingAgents struct {
	mu   sync.Mutex
	told map[int64]time.Time
}

// due tells that it was not told of the agent for updateAgentLastWorkDelay.
func (w *workingAgents) due(agentID int64, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.told[agentID]) < updateAgentLastWorkDelay {
		return false
	}
	if w.told == nil {
		w.told = make(map[int64]time.Time)
	}
	w.told[agentID] = now
	return true
}

func (s *RPC) getHostnameFromContext(ctx context.Context) (string, error) {
	metadata, ok := grpc_metadata.FromIncomingContext(ctx)
	if ok {
		hostname, ok := metadata[rpc.HostnameHeader]
		if ok && len(hostname) != 0 {
			return hostname[0], nil
		}
	}
	return "", errors.New("no hostname in metadata")
}

func (s *RPC) updateAgentLastWork(agent *model.Agent) error {
	// only update agent.LastWork if not recently updated
	if time.Unix(agent.LastWork, 0).Add(updateAgentLastWorkDelay).After(time.Now()) {
		return nil
	}

	agent.LastWork = time.Now().Unix()
	agent.ProtoVersion = proto.Version // it was refused else
	if err := s.store.AgentSeen(agent); err != nil {
		return err
	}

	return nil
}

// StepJobs queues the background jobs of a step's end: Ended before its end
// is written, Logged when it logs lines after it.
type StepJobs interface {
	Ended(step *model.Step) error
	Logged(step *model.Step) error
}

// stepEnds tells that a step ends with the state, as CalcStepStatus has it,
// having run: skipped steps logged nothing.
func stepEnds(state rpc.StepState) bool {
	return !state.Skipped && (state.Exited || state.Error != "" || state.Canceled)
}
