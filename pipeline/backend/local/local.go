// Copyright 2022 Woodpecker Authors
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

package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

type workflowState struct {
	stepState       sync.Map // map of *stepState
	baseDir         string
	homeDir         string
	workspaceDir    string
	pluginGitBinary string
}

// stepState is the process of a step. The runtime destroys it, and so may who
// destroys its workflow at the same time: each reads it once, with the lock.
type stepState struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	output io.ReadCloser
	// gone is closed once the process ended, nil if it did not start: then
	// exited is how it did, or waitErr why that is not known.
	gone    chan struct{}
	exited  *os.ProcessState
	waitErr error
}

// errStepDestroyed is that of a step destroyed before it started.
var errStepDestroyed = errors.New("exec: step destroyed")

// start starts the process, unless the step was destroyed.
func (s *stepState) start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd == nil {
		return errStepDestroyed
	}
	if err := s.cmd.Start(); err != nil {
		return err
	}
	// not cmd.Wait: it closes the output, though not all of it was read
	process, gone := s.cmd.Process, make(chan struct{})
	s.gone = gone
	go func() {
		defer close(gone)
		s.exited, s.waitErr = process.Wait()
	}()
	return nil
}

// ended is closed once the process of the step ended, nil if it did not start.
func (s *stepState) ended() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gone
}

// kill kills the processes of the step, and closes its output if told to: it may not all
// be read yet. It gives the command to the one who killed it, nil to any other.
func (s *stepState) kill(closeOutput bool) *exec.Cmd {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.output != nil && closeOutput {
		_ = s.output.Close()
		s.output = nil
	}
	cmd := s.cmd
	if cmd == nil {
		return nil
	}
	s.cmd = nil
	_ = cmd.Cancel()
	return cmd
}

type local struct {
	tempDir         string
	isolatedHome    bool
	workflows       sync.Map
	pluginGitBinary string
	os, arch        string
}

var CLIWorkaroundExecAtDir string // To handle edge case for running local backend via cli exec

// New returns a new local Backend.
func New() types.Backend {
	return &local{
		os:   runtime.GOOS,
		arch: runtime.GOARCH,
	}
}

func (e *local) Name() string {
	return "local"
}

func (e *local) IsAvailable(ctx context.Context) bool {
	if c, ok := ctx.Value(types.CliCommand).(*cli.Command); ok {
		if c.String("backend-engine") == e.Name() {
			return true
		}
	}
	_, inContainer := os.LookupEnv("WOODPECKER_IN_CONTAINER")
	return !inContainer
}

func (e *local) Flags() []cli.Flag {
	return Flags
}

func (e *local) Load(ctx context.Context) (*types.BackendInfo, error) {
	c, ok := ctx.Value(types.CliCommand).(*cli.Command)
	if ok {
		e.tempDir = c.String("backend-local-temp-dir")
		e.isolatedHome = c.Bool("backend-local-isolated-home")
	}

	e.loadClone()

	return &types.BackendInfo{
		Platform: e.os + "/" + e.arch,
	}, nil
}

func (e *local) SetupWorkflow(_ context.Context, _ *types.Config, taskUUID string) error {
	log.Trace().Str("taskUUID", taskUUID).Msg("create workflow environment")

	baseDir, err := os.MkdirTemp(e.tempDir, "woodpecker-local-*")
	if err != nil {
		return err
	}

	state := &workflowState{
		baseDir: baseDir,
		homeDir: filepath.Join(baseDir, "home"),
	}
	e.workflows.Store(taskUUID, state)

	if err := os.Mkdir(state.homeDir, 0o700); err != nil {
		return err
	}

	// normal workspace setup case
	if CLIWorkaroundExecAtDir == "" {
		state.workspaceDir = filepath.Join(baseDir, "workspace")
		if err := os.Mkdir(state.workspaceDir, 0o700); err != nil {
			return err
		}
	} else
	// setup workspace via internal flag signaled from cli exec to a specific dir
	{
		state.workspaceDir = CLIWorkaroundExecAtDir
		if stat, err := os.Stat(CLIWorkaroundExecAtDir); os.IsNotExist(err) {
			log.Debug().Msgf("create workspace directory '%s' set by internal flag", CLIWorkaroundExecAtDir)
			if err := os.Mkdir(state.workspaceDir, 0o700); err != nil {
				return err
			}
		} else if !stat.IsDir() {
			//nolint:forbidigo
			log.Fatal().Msg("This should never happen! internalExecDir was set to an non directory path!")
		}
	}

	e.workflows.Store(taskUUID, state)

	return nil
}

func (e *local) StartStep(ctx context.Context, step *types.Step, taskUUID string) error {
	log.Trace().Str("taskUUID", taskUUID).Msgf("start step %s", step.Name)

	state, err := e.getWorkflowState(taskUUID)
	if err != nil {
		return err
	}

	// Get environment variables
	env := os.Environ()
	for a, b := range step.Environment {
		// append allowed env vars to command env
		if !slices.Contains(notAllowedEnvVarOverwrites, a) {
			env = append(env, a+"="+b)
		}
	}

	if e.isolatedHome {
		env = append(env, "HOME="+state.homeDir)
		env = append(env, "USERPROFILE="+state.homeDir)
	}

	env = append(env, "CI_WORKSPACE="+state.workspaceDir)

	switch step.Type {
	case types.StepTypeClone:
		return e.execClone(ctx, step, state, env)
	case types.StepTypeCommands:
		return e.execCommands(ctx, step, state, env)
	case types.StepTypePlugin:
		return e.execPlugin(ctx, step, state, env)
	default:
		return ErrUnsupportedStepType
	}
}

func (e *local) WaitStep(ctx context.Context, step *types.Step, taskUUID string) (*types.State, error) {
	log.Trace().Str("taskUUID", taskUUID).Msgf("wait for step %s", step.Name)

	stepState := &types.State{
		Exited: true,
	}

	if err := ctx.Err(); err != nil {
		stepState.Error = err
		return stepState, nil
	}

	state, err := e.getStepState(taskUUID, step.UUID)
	if err != nil {
		return nil, err
	}

	gone := state.ended()
	if gone == nil {
		return nil, errors.New("exec: not started")
	}
	// for the process, or for ctx: a step's timeout ends the wait, and
	// DestroyStep kills the process
	select {
	case <-gone:
	case <-ctx.Done():
		stepState.Error = ctx.Err()
		return stepState, nil
	}
	if state.waitErr != nil {
		return nil, state.waitErr
	}
	stepState.ExitCode = state.exited.ExitCode()

	if step.Type == types.StepTypeClone && stepState.ExitCode == 0 {
		stepState.BuiltCommit = e.builtCommit(taskUUID)
	}

	return stepState, err
}

func (e *local) TailStep(_ context.Context, step *types.Step, taskUUID string) (io.ReadCloser, error) {
	state, err := e.getStepState(taskUUID, step.UUID)
	if err != nil {
		return nil, err
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.output == nil {
		return nil, ErrStepReaderNotFound
	}
	return state.output, nil
}

// StepRunning implements types.Backend.
func (e *local) StepRunning(_ context.Context, step *types.Step, taskUUID string) (bool, error) {
	state, err := e.getStepState(taskUUID, step.UUID)
	if errors.Is(err, ErrStepStateNotFound) || errors.Is(err, ErrWorkflowStateNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	gone := state.ended()
	if gone == nil {
		return false, nil
	}
	select {
	case <-gone:
		return false, nil
	default:
		return true, nil
	}
}

func (e *local) DestroyStep(ctx context.Context, step *types.Step, taskUUID string) error {
	if err := e.killStep(ctx, step, taskUUID, true); err != nil {
		return err
	}
	workflowState, err := e.getWorkflowState(taskUUID)
	if errors.Is(err, ErrWorkflowStateNotFound) {
		return nil // the workflow was destroyed meanwhile
	} else if err != nil {
		return err
	}

	workflowState.stepState.Delete(step.UUID)
	return nil
}

// StopStep implements snapshot.Backend.
func (e *local) StopStep(ctx context.Context, step *types.Step, taskUUID string) error {
	return e.killStep(ctx, step, taskUUID, false)
}

// killStep kills what the step runs, see stepState.kill.
func (e *local) killStep(ctx context.Context, step *types.Step, taskUUID string, closeOutput bool) error {
	state, err := e.getStepState(taskUUID, step.UUID)
	if err != nil {
		if errors.Is(err, ErrStepStateNotFound) {
			return nil
		}
		return err
	}

	if cmd := state.kill(closeOutput); cmd != nil {
		waitProcessGroupGone(ctx, cmd)
	}
	return nil
}

func (e *local) DestroyWorkflow(_ context.Context, _ *types.Config, taskUUID string) error {
	log.Trace().Str("taskUUID", taskUUID).Msg("delete workflow environment")

	state, err := e.getWorkflowState(taskUUID)
	if err != nil {
		return err
	}

	// clean up steps not cleaned up because of context cancel or detached function
	state.stepState.Range(func(_, value any) bool {
		if state, ok := value.(*stepState); ok && state != nil {
			state.kill(true)
		}
		return true
	})

	err = os.RemoveAll(state.baseDir)
	if err != nil {
		return err
	}

	// hint for the gc to clean stuff
	state.stepState.Clear()
	e.workflows.Delete(taskUUID)

	return err
}

func (e *local) getWorkflowState(taskUUID string) (*workflowState, error) {
	state, ok := e.workflows.Load(taskUUID)
	if !ok {
		return nil, ErrWorkflowStateNotFound
	}

	s, ok := state.(*workflowState)
	if !ok || s == nil {
		return nil, fmt.Errorf("could not parse state: %v", state)
	}

	return s, nil
}

func (e *local) getStepState(taskUUID, stepUUID string) (*stepState, error) {
	wState, err := e.getWorkflowState(taskUUID)
	if err != nil {
		return nil, err
	}

	state, ok := wState.stepState.Load(stepUUID)
	if !ok {
		return nil, ErrStepStateNotFound
	}

	s, ok := state.(*stepState)
	if !ok || s == nil {
		return nil, fmt.Errorf("could not parse state: %v", state)
	}

	return s, nil
}
