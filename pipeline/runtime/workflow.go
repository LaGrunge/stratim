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

package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/state"
)

// Run starts the workflow, executes all stages sequentially, and tears down the
// workflow on exit. The runnerCtx must outlive workflow cancellation so that cleanup
// can still reach the backend (e.g. stopping Docker containers).
func (r *Runtime) Run(runnerCtx context.Context) error {
	if err := r.validateConfig(); err != nil {
		return err
	}

	logger := r.makeLogger()
	r.logStages()

	cleanUpCtx := func() context.Context {
		if runnerCtx.Err() != nil {
			// runnerCtx itself is done — fall back to a short-lived shutdown context.
			return GetShutdownCtx()
		}
		return runnerCtx
	}
	destroyWorkflowFunc := sync.OnceFunc(func() { //nolint:contextcheck // cleanUpCtx has it
		if err := r.engine.DestroyWorkflow(cleanUpCtx(), r.spec, r.taskUUID); err != nil {
			logger.Error().Err(err).Msg("could not destroy workflow")
		}
	})

	// we make sure cleanup always happens
	defer destroyWorkflowFunc()

	r.started = time.Now().Unix()

	if err := r.engine.SetupWorkflow(r.ctx, r.spec, r.taskUUID); err != nil { //nolint:contextcheck
		r.traceWorkflowSetupError(err)
		return err
	}

	stages, finalizers := splitFinalizers(r.spec.Stages)
	r.finalizers = finalizerSteps(finalizers)
	var endDetached context.CancelCauseFunc
	if len(finalizers) > 0 || r.spec.AfterTimeout > 0 {
		// detached steps, services above all, stay up for the finalizers, and for the
		// after of steps
		detachedCtx, end := context.WithCancelCause(context.WithoutCancel(r.ctx))
		defer end(nil)
		endDetached = end
		r.detachedCtx = detachedCtx
	}

	canceled := false
	reached := 0
	for _, stage := range stages {
		reached++
		stageChan := r.runStage(runnerCtx, stage.Steps)
		select {
		case <-r.ctx.Done():
			<-stageChan //nolint:errcheck
			canceled = true
		case err := <-stageChan:
			if err != nil {
				r.err.Set(err)
			}
			// the stage may end by the very cancel, and select takes either then
			canceled = r.ctx.Err() != nil
		}
		if canceled {
			break
		}
	}

	if len(finalizers) > 0 {
		r.traceNotReached(stages[reached:])
		if r.runFinalizers(runnerCtx, finalizers, canceled) {
			canceled = true
		}
	}
	if canceled {
		return pipeline_errors.ErrCancel
	}

	// Now we can shutdown the workflow
	if !r.stopDetached(cleanUpCtx()) { //nolint:contextcheck
		destroyWorkflowFunc() // what still runs ends with it, else the wait below may not
	}

	close(r.detachedStopped)
	if endDetached != nil {
		// none is needed any more once the workflow is to end, as by its timeout
		defer context.AfterFunc(r.ctx, func() { endDetached(context.Cause(r.ctx)) })() //nolint:contextcheck // the workflow's own
	}

	// Ensure all logs/traces are uploaded before finishing, and that it is read how
	// each step in the background ended: that is lost with the workflow.
	logger.Debug().Msg("waiting for logs and traces upload")
	r.uploadWait.Wait()
	logger.Debug().Msg("logs and traces uploaded")
	destroyWorkflowFunc()

	// A failing step is a successfully executed task from the runtime's point of
	// view. It is reported through the step states, which make the workflow fail,
	// so it must not surface as a runtime error. Use Err() to get it anyway.
	if err := r.err.Get(); !pipeline_errors.IsStepFailure(err) {
		return err
	}

	return nil
}

// updateDetached changes the detached steps that did not end yet.
func (r *Runtime) updateDetached(change func(steps map[*backend_types.Step]bool)) {
	r.detached.Update(func(steps map[*backend_types.Step]bool) map[*backend_types.Step]bool {
		steps = maps.Clone(steps) // others may read it
		change(steps)
		return steps
	})
}

// stopDetached stops the detached steps, which are to run no longer than the others, and
// notes those that still ran. One that ended by itself is not among them, though its log
// may be read still: its code tells whether it failed. It returns false if one could not
// be stopped.
func (r *Runtime) stopDetached(ctx context.Context) bool {
	var stops errgroup.Group
	for step := range r.detached.Get() {
		stops.Go(func() error {
			running, err := r.engine.StepRunning(ctx, step, r.taskUUID)
			if err != nil {
				// taken to have ended by itself: better one failure too many
				// than one that nobody sees
				logger := r.makeLogger()
				logger.Error().Err(err).Str("step", step.Name).Msg("could not tell whether a detached step still runs")
			}
			if running {
				r.updateDetached(func(steps map[*backend_types.Step]bool) { steps[step] = true })
			}
			switch {
			case r.files != nil:
				// how it ended can be read after; what it left behind is killed
				return r.files.StopStep(ctx, step, r.taskUUID)
			case running || err != nil:
				return r.engine.DestroyStep(ctx, step, r.taskUUID)
			}
			return nil
		})
	}
	if err := stops.Wait(); err != nil {
		logger := r.makeLogger()
		logger.Error().Err(err).Msg("could not stop the detached steps")
		return false
	}
	return true
}

// The validateConfig checks if a dev made a mistake,
// this should be values a user has no control over.
func (r *Runtime) validateConfig() error {
	if r.tracer == nil {
		return fmt.Errorf("runtime misconfiguration: tracer must not be nil")
	}
	if r.logger == nil {
		return fmt.Errorf("runtime misconfiguration: logger must not be nil")
	}
	if r.spec == nil {
		return fmt.Errorf("runtime misconfiguration: backend configuration is missing")
	}
	return nil
}

// logStages logs the ordered list of stages and their steps at debug level.
func (r *Runtime) logStages() {
	logger := r.makeLogger()
	logger.Debug().Msgf("executing %d stages, in order of:", len(r.spec.Stages))
	for stagePos, stage := range r.spec.Stages {
		stepNames := make([]string, 0, len(stage.Steps))
		for _, step := range stage.Steps {
			stepNames = append(stepNames, step.Name)
		}
		logger.Debug().
			Int("StagePos", stagePos).
			Str("Steps", strings.Join(stepNames, ",")).
			Msg("stage")
	}
}

// traceWorkflowSetupError traces an ErrInvalidWorkflowSetup to the tracer.
func (r *Runtime) traceWorkflowSetupError(err error) {
	var stepErr *pipeline_errors.ErrInvalidWorkflowSetup
	if !errors.As(err, &stepErr) {
		return
	}

	s := new(state.State)
	s.CurrStep = stepErr.Step
	s.Workflow.Error = stepErr.Err
	s.CurrStepState = backend_types.State{
		Error:    stepErr.Err,
		Exited:   true,
		ExitCode: 1,
	}

	if traceErr := r.tracer.Trace(s); traceErr != nil {
		logger := r.makeLogger()
		logger.Error().Err(traceErr).Msg("failed to trace workflow setup error")
	}
}

// runStage executes all steps of a stage in parallel.
// It returns a channel that emits the combined error (if any) once all steps finish.
func (r *Runtime) runStage(runnerCtx context.Context, steps []*backend_types.Step) <-chan error {
	var g errgroup.Group
	done := make(chan error)

	for _, step := range steps {
		g.Go(func() error {
			return r.executeStep(runnerCtx, step)
		})
	}

	go func() {
		err := g.Wait()
		// a skip counts for the stages after this one
		if r.skippedInStage.Load() {
			r.skipped.Store(true)
		}
		done <- err
		close(done)
	}()

	return done
}
