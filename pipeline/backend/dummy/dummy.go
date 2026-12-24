// Copyright 2024 Woodpecker Authors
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

//go:build test

package dummy

import (
	"context"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

type dummy struct {
	kv sync.Map
}

const (
	// Step names to control behavior of dummy backend.
	WorkflowSetupFailUUID = "WorkflowSetupShouldFail"
	EnvKeyStepSleep       = "SLEEP"
	EnvKeyStepType        = "EXPECT_TYPE"
	EnvKeyStepStartFail   = "STEP_START_FAIL"
	EnvKeyStepExitCode    = "STEP_EXIT_CODE"
	EnvKeyStepTailFail    = "STEP_TAIL_FAIL"
	EnvKeyStepOOMKilled   = "STEP_OOM_KILLED"
	// EnvKeyStepBuiltCommit is the commit a clone step that passes tells it
	// left; without it, the backend is one that does not tell.
	EnvKeyStepBuiltCommit = "STEP_BUILT_COMMIT"
	// EnvKeyStepImageDigest is the digest of the image the step ran in; without
	// it, it is not known.
	EnvKeyStepImageDigest = "STEP_IMAGE_DIGEST"
	// EnvKeyStepWaitFail makes WaitStep return an error instead of a state,
	// like the kubernetes backend on an image pull failure or the docker
	// backend when ContainerWait/ContainerInspect fail.
	EnvKeyStepWaitFail = "STEP_WAIT_FAIL"
	// EnvKeyStepStateError makes WaitStep return a state carrying an error
	// while the exit code stays as configured, like the local backend does.
	EnvKeyStepStateError = "STEP_STATE_ERROR"
	// EnvKeyStepDestroyFail makes DestroyStep fail after the step finished.
	EnvKeyStepDestroyFail = "STEP_DESTROY_FAIL"
	// EnvKeyStepEchoEnv lists, comma separated, environment variables the
	// step prints as NAME=value after its commands.
	EnvKeyStepEchoEnv = "ECHO_ENV"
	// EnvKeyStepTick makes the step write "tick N" every so long while it
	// sleeps (see EnvKeyStepSleep): SLEEP/TICK lines after its output.
	EnvKeyStepTick = "TICK"
	// EnvKeyStepPlaceFail makes StartStepWith fail to put the files of inputs in
	// the workspace.
	EnvKeyStepPlaceFail = "STEP_PLACE_FAIL"
	// EnvKeyStepFiles are the files the step leaves in the workspace, as the
	// JSON of a list of File.
	EnvKeyStepFiles = "STEP_FILES"
	// EnvKeyAfterPrefix before one of the names above has it control the after of
	// the step, which heeds none without it.
	EnvKeyAfterPrefix = "AFTER_"

	// Internal const.
	stepStateStarted   = "started"
	stepStateDone      = "done"
	testServiceTimeout = 1 * time.Second

	// ExitCodeCanceled is the exit code returned when a step's context is
	// canceled while it is sleeping. 130 matches the SIGINT shell convention
	// (128 + signal 2) used by real container runtimes.
	ExitCodeCanceled = 130
)

// stepKey returns the kv-store key for a step's state.
func stepKey(taskUUID, stepUUID string) string {
	return "task_" + taskUUID + "_step_" + stepUUID
}

// controls are the names that control the step they are set for.
var controls = []string{
	EnvKeyStepSleep, EnvKeyStepType, EnvKeyStepStartFail, EnvKeyStepExitCode, EnvKeyStepTailFail, EnvKeyStepOOMKilled,
	EnvKeyStepWaitFail, EnvKeyStepStateError, EnvKeyStepDestroyFail, EnvKeyStepEchoEnv, EnvKeyStepTick,
}

// controlled is the step, or one controlled by its AFTER_ names if it is the after of one.
func controlled(step *backend_types.Step) *backend_types.Step {
	if _, after := step.Environment["STRATIM_STEP_STATUS"]; !after {
		return step
	}
	is := *step
	is.Environment = maps.Clone(step.Environment)
	for _, name := range controls {
		delete(is.Environment, name)
		if value, ok := step.Environment[EnvKeyAfterPrefix+name]; ok {
			is.Environment[name] = value
		}
	}
	return &is
}

// startedStep is when a step started, and what stops it.
type startedStep struct {
	at      time.Time
	stopped context.Context
	stop    context.CancelCauseFunc
}

func startedKey(taskUUID, stepUUID string) string {
	return stepKey(taskUUID, stepUUID) + "_started"
}

// started is the start of a step, nil if there was none.
func (e *dummy) started(taskUUID, stepUUID string) *startedStep {
	value, _ := e.kv.Load(startedKey(taskUUID, stepUUID))
	started, _ := value.(*startedStep)
	return started
}

// workflowKey returns the kv-store key for a workflow's state.
func workflowKey(taskUUID string) string {
	return "task_" + taskUUID
}

// New returns a dummy backend.
func New() backend_types.Backend {
	return &dummy{
		kv: sync.Map{},
	}
}

func (e *dummy) Name() string {
	return "dummy"
}

func (e *dummy) IsAvailable(_ context.Context) bool {
	return true
}

func (e *dummy) Flags() []cli.Flag {
	return nil
}

// Load new client for Docker Backend using environment variables.
func (e *dummy) Load(_ context.Context) (*backend_types.BackendInfo, error) {
	return &backend_types.BackendInfo{
		Platform: "dummy",
	}, nil
}

func (e *dummy) SetupWorkflow(_ context.Context, _ *backend_types.Config, taskUUID string) error {
	if taskUUID == WorkflowSetupFailUUID {
		return fmt.Errorf("expected fail to setup workflow")
	}
	log.Trace().Str("taskUUID", taskUUID).Msg("create workflow environment")
	e.kv.Store(workflowKey(taskUUID), make(chan struct{}))
	return nil
}

func (e *dummy) StartStep(_ context.Context, step *backend_types.Step, taskUUID string) error {
	step = controlled(step)
	log.Trace().Str("taskUUID", taskUUID).Msgf("start step %s", step.Name)

	// internal state checks
	_, exist := e.kv.Load(workflowKey(taskUUID))
	if !exist {
		return fmt.Errorf("expect env of workflow %s to exist but found none to destroy", taskUUID)
	}
	key := stepKey(taskUUID, step.UUID)
	stepState, stepExist := e.kv.Load(key)
	if stepExist {
		// Detect issues like https://github.com/woodpecker-ci/woodpecker/issues/3494
		return fmt.Errorf("StartStep detected already started step '%s' (%s) in state: %s", step.Name, step.UUID, stepState)
	}

	e.kv.Delete(startedKey(taskUUID, step.UUID))
	if stepStartFail, _ := strconv.ParseBool(step.Environment[EnvKeyStepStartFail]); stepStartFail {
		return fmt.Errorf("expected fail to start step")
	}

	expectStepType, testStepType := step.Environment[EnvKeyStepType]
	if testStepType && string(step.Type) != expectStepType {
		return fmt.Errorf("expected step type '%s' but got '%s'", expectStepType, step.Type)
	}

	stopped, stop := context.WithCancelCause(context.Background())
	e.kv.Store(startedKey(taskUUID, step.UUID), &startedStep{at: time.Now(), stopped: stopped, stop: stop})
	e.kv.Store(key, stepStateStarted)
	return nil
}

// StepRunning implements types.Backend: a step runs as long as it sleeps, a service until
// it is stopped, any other ends at once.
func (e *dummy) StepRunning(_ context.Context, step *backend_types.Step, taskUUID string) (bool, error) {
	step = controlled(step)
	started := e.started(taskUUID, step.UUID)
	if state, _ := e.kv.Load(stepKey(taskUUID, step.UUID)); started == nil || state != stepStateStarted || started.stopped.Err() != nil {
		return false, nil
	}
	if sleep, ok := step.Environment[EnvKeyStepSleep]; ok {
		toSleep, err := time.ParseDuration(sleep)
		return time.Since(started.at) < toSleep, err
	}
	return step.Type == backend_types.StepTypeService, nil
}

// canceledState returns the state for a step whose context was canceled.
func canceledState() *backend_types.State {
	return &backend_types.State{ExitCode: ExitCodeCanceled, Exited: true}
}

// sleepWithContext blocks for the given duration or until ctx is canceled.
// Returns true if canceled, false if the sleep completed normally.
func sleepWithContext(ctx context.Context, workflowEnd, stop <-chan struct{}, d time.Duration) (canceled bool) {
	if ctx.Err() != nil {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return false
	case <-ctx.Done():
		return true
	case <-workflowEnd:
		return false
	case <-stop:
		return false
	}
}

func (e *dummy) WaitStep(ctx context.Context, step *backend_types.Step, taskUUID string) (*backend_types.State, error) {
	step = controlled(step)
	log.Trace().Str("taskUUID", taskUUID).Msgf("wait for step %s", step.Name)

	rawWC, exist := e.kv.Load(workflowKey(taskUUID))
	if !exist {
		err := fmt.Errorf("expect env of workflow %s to exist but found none to destroy", taskUUID)
		return &backend_types.State{Error: err}, err
	}
	wc, ok := rawWC.(chan struct{})
	if !ok {
		return nil, fmt.Errorf("workflow stop chan not found")
	}

	key := stepKey(taskUUID, step.UUID)

	// check state
	stepState, stepExist := e.kv.Load(key)
	if !stepExist {
		err := fmt.Errorf("WaitStep expect step '%s' (%s) to be created but found none", step.Name, step.UUID)
		return &backend_types.State{Error: err}, err
	}
	if stepState != stepStateStarted {
		err := fmt.Errorf("WaitStep expect step '%s' (%s) to be '%s' but it is: %s", step.Name, step.UUID, stepStateStarted, stepState)
		return &backend_types.State{Error: err}, err
	}

	var stopped <-chan struct{}
	if started := e.started(taskUUID, step.UUID); started != nil {
		stopped = started.stopped.Done()
	}
	if sleep, sleepExist := step.Environment[EnvKeyStepSleep]; sleepExist {
		toSleep, err := time.ParseDuration(sleep)
		if err != nil {
			err = fmt.Errorf("WaitStep fail to parse sleep duration: %w", err)
			return &backend_types.State{Error: err}, err
		}
		if sleepWithContext(ctx, wc, stopped, toSleep) {
			e.kv.Store(key, stepStateDone)
			state := canceledState()
			state.Error = ctx.Err() // nil when the workflow was torn down
			return state, nil
		}
	} else if step.Type == backend_types.StepTypeService {
		if sleepWithContext(ctx, wc, stopped, testServiceTimeout) {
			// context for service closed — we can move forward
		} else {
			err := fmt.Errorf("WaitStep fail due to timeout of service after 1 second")
			return &backend_types.State{Error: err}, err
		}
	} else {
		time.Sleep(time.Nanosecond)
	}

	e.kv.Store(key, stepStateDone)

	if waitFail, _ := strconv.ParseBool(step.Environment[EnvKeyStepWaitFail]); waitFail {
		return nil, fmt.Errorf("expected fail to wait for step")
	}

	oomKilled, _ := strconv.ParseBool(step.Environment[EnvKeyStepOOMKilled])
	exitCode := 0

	if code, exist := step.Environment[EnvKeyStepExitCode]; exist {
		exitCode, _ = strconv.Atoi(strings.TrimSpace(code))
	}

	var stateErr error
	if withErr, _ := strconv.ParseBool(step.Environment[EnvKeyStepStateError]); withErr {
		stateErr = fmt.Errorf("expected step state error")
	}

	builtCommit := ""
	if step.Type == backend_types.StepTypeClone && exitCode == 0 {
		builtCommit = step.Environment[EnvKeyStepBuiltCommit]
	}

	return &backend_types.State{
		ExitCode:    exitCode,
		Exited:      true,
		OOMKilled:   oomKilled,
		BuiltCommit: builtCommit,
		Error:       stateErr,
	}, nil
}

func (e *dummy) TailStep(ctx context.Context, step *backend_types.Step, taskUUID string) (io.ReadCloser, error) {
	step = controlled(step)
	log.Trace().Str("taskUUID", taskUUID).Msgf("tail logs of step %s", step.Name)

	_, exist := e.kv.Load(workflowKey(taskUUID))
	if !exist {
		return nil, fmt.Errorf("expect env of workflow %s to exist but found none to destroy", taskUUID)
	}

	key := stepKey(taskUUID, step.UUID)

	// check state
	stepState, stepExist := e.kv.Load(key)
	if !stepExist {
		return nil, fmt.Errorf("TailStep expect step '%s' (%s) to be created but found none", step.Name, step.UUID)
	}
	if stepState != stepStateStarted {
		return nil, fmt.Errorf("TailStep expect step '%s' (%s) to be '%s' but it is: %s", step.Name, step.UUID, stepStateStarted, stepState)
	}

	if tailShouldFail, _ := strconv.ParseBool(step.Environment[EnvKeyStepTailFail]); tailShouldFail {
		return nil, fmt.Errorf("expected fail to read stdout of step")
	}

	if tick, ok := step.Environment[EnvKeyStepTick]; ok {
		return tickingOutput(ctx, step, tick)
	}
	return io.NopCloser(strings.NewReader(e.placed(step, taskUUID) + dummyExecStepOutput(step))), nil
}

// tickingOutput is the output of a step writing a line every tick while it
// sleeps.
func tickingOutput(ctx context.Context, step *backend_types.Step, tick string) (io.ReadCloser, error) {
	every, err := time.ParseDuration(tick)
	if err != nil || every <= 0 {
		return nil, fmt.Errorf("TailStep: invalid tick %q", tick)
	}
	sleep, err := time.ParseDuration(step.Environment[EnvKeyStepSleep])
	if err != nil {
		return nil, fmt.Errorf("TailStep: a ticking step needs a sleep: %w", err)
	}
	r, w := io.Pipe()
	go func() {
		defer w.Close()
		if _, err := io.WriteString(w, dummyExecStepOutput(step)); err != nil {
			return
		}
		for i := 1; i <= int(sleep/every); i++ {
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
			if _, err := fmt.Fprintf(w, "tick %d\n", i); err != nil {
				return
			}
		}
	}()
	return r, nil
}

// ImageDigest implements types.ImageDigester.
func (e *dummy) ImageDigest(_ context.Context, step *backend_types.Step, _ string) string {
	return step.Environment[EnvKeyStepImageDigest]
}

func (e *dummy) DestroyStep(_ context.Context, step *backend_types.Step, taskUUID string) error {
	step = controlled(step)
	log.Trace().Str("taskUUID", taskUUID).Msgf("stop step %s", step.Name)

	_, exist := e.kv.Load(workflowKey(taskUUID))
	if !exist {
		return nil
	}

	key := stepKey(taskUUID, step.UUID)

	// check state
	stepState, stepExist := e.kv.Load(key)
	if !stepExist && e.started(taskUUID, step.UUID) != nil {
		return nil // destroyed already
	}
	if !stepExist {
		return fmt.Errorf("DestroyStep expect step '%s' (%s) to be created but found none", step.Name, step.UUID)
	}
	// Allow destroying a step in 'started' state: this happens when the
	// workflow context is canceled before WaitStep completes.
	if stepState != stepStateDone && stepState != stepStateStarted {
		return fmt.Errorf("DestroyStep expect step '%s' (%s) to be '%s' or '%s' but it is: %s", step.Name, step.UUID, stepStateDone, stepStateStarted, stepState)
	}

	if started := e.started(taskUUID, step.UUID); started != nil {
		started.stop(nil)
	}
	e.kv.Delete(key)

	if destroyFail, _ := strconv.ParseBool(step.Environment[EnvKeyStepDestroyFail]); destroyFail {
		return fmt.Errorf("expected fail to destroy step")
	}
	return nil
}

func (e *dummy) DestroyWorkflow(_ context.Context, _ *backend_types.Config, taskUUID string) error {
	log.Trace().Str("taskUUID", taskUUID).Msgf("delete workflow environment")

	rawWC, exist := e.kv.Load(workflowKey(taskUUID))
	if !exist {
		return fmt.Errorf("expect env of workflow %s to exist but found none to destroy", taskUUID)
	}
	wc, ok := rawWC.(chan struct{})
	if !ok {
		return fmt.Errorf("workflow stop chan not found")
	}
	close(wc)

	e.kv.Delete(workflowKey(taskUUID))
	return nil
}

func dummyExecStepOutput(step *backend_types.Step) string {
	var out strings.Builder
	fmt.Fprintf(&out, `StepName: %s
StepType: %s
StepUUID: %s
StepCommands:
------------------
%s
------------------
`, step.Name, step.Type, step.UUID, strings.Join(step.Commands, "\n"))
	for name := range strings.SplitSeq(step.Environment[EnvKeyStepEchoEnv], ",") {
		if name = strings.TrimSpace(name); name != "" {
			fmt.Fprintf(&out, "%s=%s\n", name, step.Environment[name])
		}
	}
	return out.String()
}
