// Copyright 2026 LaGrunge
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
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/state"
)

// canceledExitCode tells commands that were stopped, as the shell does.
const canceledExitCode = 130

// afterRun is the `after` of a step at work: of is the step, ctx what it runs in.
type afterRun struct {
	of  *backend_types.Step
	ctx context.Context
}

func (r *Runtime) afterOf(step *backend_types.Step) *afterRun {
	run, _ := r.afters.Load(step)
	after, _ := run.(*afterRun)
	return after
}

// stepOf is the step itself, or the one it is the `after` of: whose log it writes to.
func (r *Runtime) stepOf(step *backend_types.Step) *backend_types.Step {
	if after := r.afterOf(step); after != nil {
		return after.of
	}
	return step
}

// runAfter runs the `after` of a step whose commands ended, or were stopped, with the
// state and err. It gives those of the whole step.
func (r *Runtime) runAfter(runnerCtx context.Context, step *backend_types.Step, commands *backend_types.State, err error) (*backend_types.State, error) {
	is := &state.After{
		CommandsStatus: r.commandsStatus(commands, err), CommandsExitCode: commands.ExitCode, CommandsFinished: commands.Finished,
		Status: state.AfterRunning,
	}
	if commands.Error != nil {
		is.CommandsError = commands.Error.Error()
	}
	if is.CommandsStatus == statusKilled {
		is.CommandsError = "the commands were " + r.howStopped()
	}
	if is.CommandsExitCode == 0 { // not every backend tells one of commands it stopped
		switch is.CommandsStatus {
		case statusTimeout:
			is.CommandsExitCode = pipeline_errors.TimeoutExitCode
		case statusKilled:
			is.CommandsExitCode = canceledExitCode
		}
	}
	passed := is.CommandsStatus == statusSuccess

	step.After.Env = map[string]string{
		"STRATIM_STEP_STATUS":    is.CommandsStatus,
		"STRATIM_STEP_EXIT_CODE": strconv.Itoa(is.CommandsExitCode),
	}
	after := step.AfterStep()
	ctx, begin, release := r.afterContext(runnerCtx, step.After.Timeout)
	r.afters.Store(after, &afterRun{of: step, ctx: ctx})
	defer func() {
		r.afters.Delete(after)
		release()
	}()

	var afterErr error
	if afterErr = ctx.Err(); afterErr == nil {
		is.Started = time.Now().Unix()
		r.traceAfter(commands, *is, step)
		if now := time.Now().Unix(); now > is.Started+1 { // the server was away: it begins now
			is.Started = now
			r.traceAfter(commands, *is, step)
		}
		begin()
		var ended *backend_types.State
		ended, afterErr = r.runAfterStep(runnerCtx, after)
		if ended != nil {
			is.ExitCode = ended.ExitCode
			afterErr = errors.Join(afterErr, ended.Error)
		}
	}
	r.endAfter(ctx, is, afterErr)

	whole := *commands
	whole.Finished = is.Finished
	switch {
	case !passed || is.Status == statusSuccess:
	case is.Status == statusKilled: // nothing tells whether it would have passed
		whole.Error = pipeline_errors.ErrCancel
	default:
		err = &pipeline_errors.AfterError{UUID: step.UUID, Text: is.Error}
		whole.Error = err
		// that of the commands tells they passed
		whole.ExitCode = cmp.Or(is.ExitCode, 1)
		if is.Status == statusTimeout {
			whole.ExitCode = pipeline_errors.TimeoutExitCode
		}
	}
	r.afterEnds.Store(step, is) // for the trace of the end
	return &whole, err
}

// runAfterStep runs the step to its end, as runBlockingStep does.
func (r *Runtime) runAfterStep(runnerCtx context.Context, after *backend_types.Step) (*backend_types.State, error) {
	stepCtx, release, waitForLogs, startTime, err := r.startStep(after)
	if err != nil {
		// what of it was made is in nobody's way: a second container of the step
		if err := r.engine.DestroyStep(runnerCtx, after, r.taskUUID); err != nil {
			logger := r.makeLogger()
			logger.Debug().Err(err).Str("step", after.Name).Msg("could not destroy the after of a step that did not start")
		}
		return nil, fmt.Errorf("it could not start: %w", err)
	}
	defer release()
	ended, err := r.completeStep(runnerCtx, stepCtx, after, waitForLogs, startTime)
	if ended == nil && err != nil { // it may still run, beside what comes next
		if err := r.engine.DestroyStep(runnerCtx, after, r.taskUUID); err != nil {
			logger := r.makeLogger()
			logger.Debug().Err(err).Str("step", after.Name).Msg("could not destroy the after of a step that was lost")
		}
	}
	return ended, err
}

// endAfter tells how an `after` ended, whose context is ctx, that gave err.
func (r *Runtime) endAfter(ctx context.Context, is *state.After, err error) {
	is.Finished = time.Now().Unix()
	timeoutErr, timedOut := errors.AsType[*pipeline_errors.TimeoutError](err)
	_, oom := errors.AsType[*pipeline_errors.OomError](err)
	_, exit := errors.AsType[*pipeline_errors.ExitError](err)
	switch {
	case err == nil:
		is.Status = statusSuccess
	case errors.Is(context.Cause(ctx), errFinalizeTimeUp):
		is.Status, is.Error = statusTimeout, "after: it had no more time, as the workflow was stopped or it did not start"
	case timedOut:
		is.Status, is.Error = statusTimeout, fmt.Sprintf("after ran longer than %s", timeoutErr.Timeout)
	case ctx.Err() != nil:
		is.Status, is.Error = statusKilled, "after was "+r.howStopped()
	case oom:
		is.Status, is.Error = statusFailure, "after: out of memory"
	case exit:
		is.Status, is.Error = statusFailure, fmt.Sprintf("after: exit code %d", is.ExitCode)
	default:
		is.Status, is.Error = statusFailure, "after: "+err.Error()
	}
}

// howStopped tells a cancel from the shutdown of the agent.
func (r *Runtime) howStopped() string {
	if r.cancelSignal != nil && r.cancelSignal.Err() != nil {
		return "canceled"
	}
	return "stopped"
}

// commandsStatus is how the commands of a step ended, with the state and err.
func (r *Runtime) commandsStatus(commands *backend_types.State, err error) string {
	_, timedOut := errors.AsType[*pipeline_errors.TimeoutError](err)
	switch {
	case timedOut:
		return statusTimeout
	case errors.Is(err, pipeline_errors.ErrCancel) || errors.Is(commands.Error, pipeline_errors.ErrCancel):
		return r.stoppedStatus()
	case err != nil || commands.Error != nil || commands.ExitCode != 0:
		return statusFailure
	default:
		return statusSuccess
	}
}

// afterContext is the context an `after` with the timeout runs in. The workflow's end by a
// cancel or its timeout does not end it, but for the time the config leaves after that; the
// kill signal and runnerCtx do, and, counted from begin, a grace after its own timeout,
// should it not start.
func (r *Runtime) afterContext(runnerCtx context.Context, timeout time.Duration) (_ context.Context, begin, release func()) {
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(r.ctx))
	grace := r.finalizeGrace
	if grace == 0 {
		grace = finalizeGrace
	}
	timeUp := func() { cancel(errFinalizeTimeUp) }
	stops := []func() bool{
		context.AfterFunc(runnerCtx, func() { cancel(pipeline_errors.ErrCancel) }),
	}
	if left := r.spec.AfterTimeout; left > 0 {
		stops = append(stops, context.AfterFunc(r.ctx, func() {
			timer := time.AfterFunc(left, timeUp)
			context.AfterFunc(ctx, func() { timer.Stop() })
		}))
	}
	if signal := r.killSignal; signal != nil {
		stops = append(stops, context.AfterFunc(signal, func() { cancel(pipeline_errors.ErrCancel) }))
	}
	if runnerCtx.Err() != nil || r.killSignal != nil && r.killSignal.Err() != nil {
		cancel(pipeline_errors.ErrCancel) // now, not once the functions above run
	}
	begin = func() {
		hard := time.AfterFunc(timeout+grace, timeUp)
		context.AfterFunc(ctx, func() { hard.Stop() })
	}
	return ctx, begin, func() {
		for _, stop := range stops {
			stop()
		}
		cancel(nil)
	}
}

// traceAfter reports that the commands of a step ended and its `after` begins.
func (r *Runtime) traceAfter(commands *backend_types.State, is state.After, step *backend_types.Step) {
	r.afterEnds.Store(step, &is)
	defer r.afterEnds.Delete(step)
	_ = r.traceStep(&backend_types.State{Started: commands.Started}, nil, step)
}
