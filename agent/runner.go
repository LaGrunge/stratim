// Copyright 2022 Woodpecker Authors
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

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	"google.golang.org/grpc/metadata"

	"go.woodpecker-ci.org/woodpecker/v3/agent/outputs"
	agent_rpc "go.woodpecker-ci.org/woodpecker/v3/agent/rpc"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	pipeline_runtime "go.woodpecker-ci.org/woodpecker/v3/pipeline/runtime"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
	"go.woodpecker-ci.org/woodpecker/v3/shared/utils"
)

const (
	shutdownTimeout = time.Second * 5
	// Leases are extended extendsPerLease times in the time one lasts.
	extendsPerLease = 3
	// The lease of a workflow whose finalizers ran is extended for
	// finalizeLeaseGrace past the end of their time (the runtime's grace
	// included): the workflow's services are torn down after them.
	finalizeLeaseGrace = time.Minute
)

type Runner struct {
	client   rpc.Peer
	filter   rpc.Filter
	hostname string
	agentID  int64
	counter  *State
	backend  backend_types.Backend
	// outputs keeps the files of the steps, nil if none are.
	outputs *outputs.Keeper
	// timeoutUnit is what one unit of a workflow timeout lasts; zero means a
	// minute, as the server means it.
	timeoutUnit time.Duration
	// finalizeLeaseGrace replaces the const of the name when set; only tests
	// set it (see WithFinalizeLeaseGrace).
	finalizeLeaseGrace time.Duration
}

func NewRunner(workEngine rpc.Peer, f rpc.Filter, h string, agentID int64, state *State, backend backend_types.Backend) Runner {
	f.Attempts = true // it names them
	return Runner{
		client:   workEngine,
		filter:   f,
		hostname: h,
		agentID:  agentID,
		counter:  state,
		backend:  backend,
	}
}

// WithOutputs returns the runner with the outputs of its steps kept.
func (r Runner) WithOutputs(keeper *outputs.Keeper) Runner {
	r.outputs = keeper
	return r
}

// workflowTimeout is how long a workflow may run: the server sends the
// timeout in minutes, zero meaning none set, which gets an hour. A non-zero
// unit replaces the minute; only tests set one (see WithTimeoutUnit).
func workflowTimeout(timeout int64, unit time.Duration) time.Duration {
	if timeout == 0 {
		return time.Hour
	}
	if unit == 0 {
		unit = time.Minute
	}
	return time.Duration(timeout) * unit
}

// formatAgentLabels renders the agent's labels as a JSON object so they can be
// exposed to steps through a single environment variable. JSON keeps the format
// consistent with other structured pipeline data such as CI_PIPELINE_FILES.
// Map keys are sorted by json.Marshal, so the output is deterministic across runs.
func formatAgentLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	out, err := json.Marshal(labels)
	if err != nil {
		return ""
	}
	return string(out)
}

func GetShutdownContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), shutdownTimeout)
}

// TODO: refactor this big function into subfunctions in it's own subpackage

// Take runs workflows one after another until ctx is done, or only one if single:
// polls that brought none do not count. An error ends it too if single, any other
// only if the server is lost for good: that one it returns. It waits for pause
// after the others, not to hammer the server.
func (r *Runner) Take(ctx context.Context, single bool, pause time.Duration) error {
	for ctx.Err() == nil {
		log.Debug().Msg("polling new workflow")
		ran, err := r.Run(ctx)
		switch {
		case errors.Is(err, agent_rpc.ErrConnectionLost), proto.IsAgentVersion(err):
			return err
		case err != nil && single:
			log.Error().Err(err).Msg("runner done with error")
			return nil
		case err != nil:
			log.Error().Err(err).Msg("runner error, retrying...")
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
		case ran && single:
			return nil
		}
	}
	return nil
}

// Run executes a workflow using a backend, tracks its state and reports the state back
// to the server. It returns whether there was one: a poll can end without.
func (r *Runner) Run(runnerCtx context.Context) (ran bool, _ error) {
	log.Debug().Msg("request next execution")

	// Preserve metadata AND cancellation from runnerCtx.
	meta, _ := metadata.FromOutgoingContext(runnerCtx)
	ctxMeta := metadata.NewOutgoingContext(runnerCtx, meta)

	// Fetch next workflow from the queue
	workflow, err := r.client.Next(runnerCtx, r.filter)
	if err != nil || workflow == nil {
		return false, err
	}

	// Compute workflow timeout
	timeout := workflowTimeout(workflow.Timeout, r.timeoutUnit)

	repoName := extractRepositoryName(workflow.Config)       // hack
	pipelineNumber := extractPipelineNumber(workflow.Config) // hack

	attempt := newAttemptRun(workflow)

	// Track workflow execution in runner state
	r.counter.Add(attempt.id, timeout, repoName, pipelineNumber)
	defer r.counter.Done(attempt.id)

	logger := log.With().
		Str("repo", repoName).
		Str("pipeline", pipelineNumber).
		Str("workflow_id", workflow.ID).
		Int("attempt", workflow.Attempt).
		Logger()

	logger.Debug().Msg("received execution")

	// Workflow execution context.
	// This context is the SINGLE source of truth for cancellation.
	workflowCtx, _ := context.WithTimeout(ctxMeta, timeout) //nolint:govet
	workflowCtx, cancelWorkflowCtx := context.WithCancelCause(workflowCtx)
	defer cancelWorkflowCtx(nil)

	// Add sigterm support for internal context.
	// Required to be able to terminate the running workflow by external signals.
	workflowCtx = utils.WithContextSigtermCallback(workflowCtx, func() {
		logger.Error().Msg("received sigterm termination signal")
		// WithContextSigtermCallback would cancel the context too, but  we want our own custom error
		cancelWorkflowCtx(pipeline_errors.ErrCancel)
	})

	// Listen for remote cancel events (UI / API).
	// When canceled, we MUST cancel the workflow context
	// so that workflow execution stops immediately.
	// It listens until the run ended, not the workflow's context: a cancel
	// also stops the finalizers running after that ended, through
	// cancelSignal.
	runCtx, stopRun := context.WithCancelCause(ctxMeta)
	defer stopRun(nil)
	cancelSignal, signalCancel := context.WithCancelCause(context.Background())
	defer signalCancel(nil)
	// A second cancel stops the finalizers too, whenever it comes.
	killSignal, signalKill := context.WithCancelCause(context.Background())
	defer signalKill(nil)
	// The server runs the workflow again as another attempt: this one stops at
	// once, its finalizers too, as they are the other's to run, and what they
	// clean up may be the other's by now. Nothing it reports is taken.
	var isOver atomic.Bool
	logs := r.newStepLogs(workflow, attempt)
	var kept *outputs.Workflow
	if r.outputs != nil {
		flush := func(ctx context.Context) { r.flushLogs(ctx, workflow.ID, workflow.Attempt) }
		kept = r.outputs.Workflow(outputs.Config{Workflow: workflow, TaskUUID: attempt.id, StepUUID: attempt.stepUUID, Line: logs.line, Flush: flush})
	}
	attemptOver := func(err error) {
		isOver.Store(true)
		if kept != nil {
			kept.Abandon(err)
		}
		logger.Warn().Err(err).Msg("this attempt of the workflow is over: stopping it")
		signalKill(err)
		cancelWorkflowCtx(err)
	}
	go func() {
		logger.Debug().Msg("start listening for server side cancel signal")

		canceled, err := r.client.Wait(runCtx, workflow.ID, workflow.Attempt)
		switch {
		case errors.Is(err, rpc.ErrAttemptOver):
			attemptOver(err)
		case runCtx.Err() != nil:
			logger.Debug().Msg("cancel listener exited with the run")
		case err != nil:
			logger.Error().Err(err).Msg("server returned unexpected err while waiting for workflow to finish run")
			cancelWorkflowCtx(err)
		case canceled:
			logger.Debug().Msg("server side cancel signal received")
			// the signal first: the runtime, seeing the workflow's context
			// canceled, must find it given already, not stop the finalizers
			// it starts on it
			signalCancel(pipeline_errors.ErrCancel)
			cancelWorkflowCtx(pipeline_errors.ErrCancel)

			// then wait for the finalizers to be stopped too: a second
			// cancel, or the server giving up on the workflow
			killed, err := r.client.WaitKilled(runCtx, workflow.ID, workflow.Attempt)
			switch {
			case errors.Is(err, rpc.ErrAttemptOver):
				attemptOver(err)
			case err == nil && killed && runCtx.Err() == nil:
				logger.Debug().Msg("server side signal to stop the finalizers received")
				signalKill(pipeline_errors.ErrCancel)
			}
		default:
			// Wait returned without error, meaning the workflow finished normally
			logger.Debug().Msg("cancel listener exited normally")
		}
	}()

	options := []pipeline_runtime.Option{
		pipeline_runtime.WithContext(workflowCtx),
		pipeline_runtime.WithCancelSignal(cancelSignal),
		pipeline_runtime.WithKillSignal(killSignal),
		pipeline_runtime.WithTaskUUID(attempt.id),
		pipeline_runtime.WithLogger(r.createLogger(logger, logs)),
		pipeline_runtime.WithTracer(r.createTracer(ctxMeta, workflowCtx, logger, workflow, attempt, logs, attemptOver)),
		pipeline_runtime.WithDescription(map[string]string{
			"workflow_id":     workflow.ID,
			"repo":            repoName,
			"pipeline_number": pipelineNumber,
		}),
	}
	if kept != nil {
		options = append(options, pipeline_runtime.WithOutputs(kept), pipeline_runtime.WithInputs(kept))
	}
	run := pipeline_runtime.New(workflow.Config, r.backend, options...)

	// Periodically extend the workflow lease while running: until the server
	// took its end, not the workflow's context, as finalizers run after that
	// ended, and the end may have to wait for a server that is away: its lease
	// over, the workflow would run again. A canceled one's no longer than a
	// grace past the end of their time, for the teardown of the workflow (its
	// services) after them
	leaseGrace := r.finalizeLeaseGrace
	if leaseGrace == 0 {
		leaseGrace = finalizeLeaseGrace
	}
	leaseCtx, stopLease := context.WithCancelCause(ctxMeta)
	defer stopLease(nil)
	extendEvery := constant.TaskTimeout / extendsPerLease
	go func() {
		for {
			select {
			case <-leaseCtx.Done():
				logger.Debug().Msg("workflow run done")
				return

			case <-time.After(extendEvery):
				finalizeDeadline := run.FinalizeDeadline()
				// only a canceled workflow's lease ends with its finalizers'
				// time: one not canceled is held until its run ended, long
				// teardown included, or the server would run it again
				if !leaseExtendable(cancelSignal.Err() != nil, finalizeDeadline, time.Now(), leaseGrace) {
					logger.Warn().Msg("canceled workflow's finalizers' time is up: its lease is no longer extended")
					return
				}
				logger.Debug().Msg("renewing workflow lease")
				extend := func() error { return r.client.Extend(leaseCtx, workflow.ID, workflow.Attempt) }
				if !finalizeDeadline.IsZero() {
					// the server caps a canceled workflow's lease by it
					extend = func() error {
						return r.client.ExtendFinalizing(leaseCtx, workflow.ID, workflow.Attempt, finalizeDeadline)
					}
				}
				if err := extend(); errors.Is(err, rpc.ErrAttemptOver) {
					attemptOver(err)
					return
				} else if err != nil {
					// a canceled workflow left the queue: nothing to extend
					if workflowCtx.Err() != nil {
						logger.Debug().Err(err).Msg("failed to extend the lease of a stopped workflow")
					} else {
						logger.Error().Err(err).Msg("failed to extend workflow lease")
					}
				}
			}
		}
	}()

	state := rpc.WorkflowState{
		Started: time.Now().Unix(),
	}

	if err := r.client.Init(runnerCtx, workflow.ID, workflow.Attempt, state); err != nil {
		logger.Error().Err(err).Msg("signaling workflow initialization to server failed")
		// We have an error, maybe the server is currently unreachable or other server-side errors occurred.
		// So let's clean up and end this not yet started workflow run.
		cancelWorkflowCtx(err)
		if kept != nil {
			kept.Abandon(err)
		}
		return true, err
	}

	// Enrich workflow env with agent info
	// TODO: find better way to track this state
	for _, stage := range workflow.Config.Stages {
		for _, step := range stage.Steps {
			step.Environment["CI_MACHINE"] = r.hostname
			step.Environment["CI_SYSTEM_PLATFORM"] = runtime.GOOS + "/" + runtime.GOARCH
			step.Environment["CI_AGENT_ID"] = strconv.FormatInt(r.agentID, 10)
			step.Environment["CI_AGENT_LABELS"] = formatAgentLabels(r.filter.Labels)
		}
	}

	attempt.cleanUp(workflowCtx, logger, r.backend)

	// Run pipeline
	err = run.Run(runnerCtx)
	stopRun(nil)
	if isOver.Load() {
		logger.Info().Msg("stopped an attempt of the workflow that is over")
		return true, nil
	}

	state.Finished = time.Now().Unix()
	if kept != nil {
		// a while only: what is left is sent beside the next workflow
		kept.End(runnerCtx, workflow.Config)
	}

	if err != nil {
		if errors.Is(err, pipeline_errors.ErrCancel) {
			// A canceled workflow did not fail. The server stores Error as the
			// workflow error and shows it as a runtime error, so only report
			// the cancellation itself, and whether the timeout caused it.
			state.Canceled = true
			state.TimedOut = workflowTimedOut(workflowCtx)
		} else {
			state.Error = err.Error()
		}
	}

	logger.Debug().
		Str("error", state.Error).
		Bool("canceled", state.Canceled).
		Bool("timed_out", state.TimedOut).
		Msg("workflow finished")

	// Update workflow state
	doneCtx := runnerCtx //nolint:contextcheck
	if doneCtx.Err() != nil {
		shutdownCtx, shutdownCtxCancel := GetShutdownContext()
		defer shutdownCtxCancel()
		// keep the gRPC metadata
		doneCtx = metadata.NewOutgoingContext(shutdownCtx, meta)
	}

	if err := r.client.Done(doneCtx, workflow.ID, workflow.Attempt, state); err != nil {
		logger.Error().Err(err).Msg("failed to update workflow status")
	} else {
		logger.Debug().Msg("signaling workflow stopped done")
	}

	return true, nil
}

// flushLogs sends the lines of the logs so far, as long as ctx lasts, for the
// attempt of the workflow.
func (r *Runner) flushLogs(ctx context.Context, workflowID string, attempt int) {
	if client, ok := r.client.(LogFlusher); ok {
		client.FlushLogs(ctx, workflowID, attempt)
	}
}

// LogFlusher is a client that queues the lines of logs, and sends them at once
// if asked. The ends of a workflow's steps wait for them a while in all.
type LogFlusher interface {
	FlushLogs(ctx context.Context, workflowID string, attempt int)
}

// leaseExtendable reports whether a workflow's lease is still extended at
// now: always for a workflow not canceled, held until its run ended, long
// teardown included, or the server would run it again elsewhere; for a
// canceled one until grace past the end of its finalizers' time,
// finalizeDeadline, always while they did not start (it is zero then).
func leaseExtendable(canceled bool, finalizeDeadline, now time.Time, grace time.Duration) bool {
	return !canceled || finalizeDeadline.IsZero() || !now.After(finalizeDeadline.Add(grace))
}

func extractRepositoryName(config *backend_types.Config) string {
	return config.Stages[0].Steps[0].Environment["CI_REPO"]
}

func extractPipelineNumber(config *backend_types.Config) string {
	return config.Stages[0].Steps[0].Environment["CI_PIPELINE_NUMBER"]
}
