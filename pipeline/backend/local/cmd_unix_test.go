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

//go:build !windows

package local

import (
	"context"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// startCanceledStep stores a step state whose command was created but never
// started. The local backend stores the step state before it calls cmd.Start(),
// and Start() returns early without setting cmd.Process if the context is
// already canceled. This is what happens when a workflow gets canceled (e.g. by
// a new push) after the agent picked it up but before the step was started.
func startCanceledStep(t *testing.T, backend *local, taskUUID string) *types.Step {
	t.Helper()

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(nil) // pre-cancel

	step := &types.Step{
		UUID:     "step-canceled-before-start",
		Name:     "canceled-before-start",
		Type:     types.StepTypeCommands,
		Image:    "sh",
		Commands: []string{"echo never executed"},
	}

	require.Error(t, backend.StartStep(ctx, step, taskUUID), "step must not start on a canceled context")

	state, err := backend.getStepState(taskUUID, step.UUID)
	require.NoError(t, err)
	require.NotNil(t, state.cmd, "step command must be stored")
	require.Nil(t, state.cmd.Process, "step command must not have been started")

	return step
}

// A workflow is destroyed by its next attempt while its own runtime starts,
// waits for and destroys its steps: neither trips over the other.
func TestDestroyWorkflowWhileStepRuns(t *testing.T) {
	backend, _ := New().(*local)
	backend.tempDir = t.TempDir()
	ctx := t.Context()
	for i := range 100 {
		taskUUID := fmt.Sprint("task-", i)
		require.NoError(t, backend.SetupWorkflow(ctx, &types.Config{}, taskUUID))
		step := &types.Step{UUID: "step", Name: "step", Type: types.StepTypeCommands, Image: "sh", Commands: []string{"sleep 5"}}
		var running, all sync.WaitGroup
		running.Add(1)
		all.Go(func() {
			if i%2 == 0 {
				running.Done() // destroyed as it starts
			}
			err := backend.StartStep(ctx, step, taskUUID)
			if i%2 != 0 {
				assert.NoError(t, err)
				running.Done()
			}
			all.Go(func() { _, _ = backend.TailStep(ctx, step, taskUUID) })
			all.Go(func() { _, _ = backend.WaitStep(ctx, step, taskUUID) })
			_ = backend.DestroyStep(ctx, step, taskUUID)
		})
		all.Go(func() {
			running.Wait()
			_ = backend.DestroyWorkflow(ctx, &types.Config{}, taskUUID)
		})
		all.Wait()
	}
}

// TestDestroyWorkflowOfNotStartedStep ensures the workflow cleanup does not
// panic if a step command was created but never started. DestroyWorkflow calls
// the cancel hook of every stored step command, and the hook set by newCmd
// dereferences cmd.Process, which is nil for a command that never started.
//
// Regression test for: agent panic on canceled workflow using the local backend.
func TestDestroyWorkflowOfNotStartedStep(t *testing.T) {
	backend, _ := New().(*local)
	backend.tempDir = t.TempDir()

	ctx := t.Context()
	taskUUID := "test-destroy-workflow-not-started"
	require.NoError(t, backend.SetupWorkflow(ctx, &types.Config{}, taskUUID))

	startCanceledStep(t, backend, taskUUID)

	state, err := backend.getWorkflowState(taskUUID)
	require.NoError(t, err)

	assert.NoError(t, backend.DestroyWorkflow(ctx, &types.Config{}, taskUUID))
	assert.NoDirExists(t, state.baseDir, "workflow directory must be cleaned up")
}

// TestDestroyStepOfNotStartedStep ensures the step cleanup does not panic if the
// step command was created but never started.
//
// Regression test for: agent panic on canceled workflow using the local backend.
func TestDestroyStepOfNotStartedStep(t *testing.T) {
	backend, _ := New().(*local)
	backend.tempDir = t.TempDir()

	ctx := t.Context()
	taskUUID := "test-destroy-step-not-started"
	require.NoError(t, backend.SetupWorkflow(ctx, &types.Config{}, taskUUID))
	t.Cleanup(func() {
		_ = backend.DestroyWorkflow(ctx, &types.Config{}, taskUUID)
	})

	step := startCanceledStep(t, backend, taskUUID)

	assert.NoError(t, backend.DestroyStep(ctx, step, taskUUID))
}

// A step that ended by itself does not run, though nobody waited for it. Stopped after,
// with what it left behind, it keeps its code and what is not read of its output.
func TestStopOfStepThatEnded(t *testing.T) {
	backend, _ := New().(*local)
	backend.tempDir = t.TempDir()
	ctx := t.Context()
	require.NoError(t, backend.SetupWorkflow(ctx, &types.Config{}, "task"))
	defer func() { _ = backend.DestroyWorkflow(ctx, &types.Config{}, "task") }()
	start := func(command string) *types.Step {
		step := &types.Step{UUID: command, Name: "db", Type: types.StepTypeCommands, Image: "sh", Commands: []string{command}}
		require.NoError(t, backend.StartStep(ctx, step, "task"))
		return step
	}
	runs := func(step *types.Step) bool {
		running, err := backend.StepRunning(ctx, step, "task")
		require.NoError(t, err)
		return running
	}

	crashed := start("sleep 60 & echo the last words; exit 3")
	output, err := backend.TailStep(ctx, crashed, "task")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return !runs(crashed) }, 10*time.Second, 10*time.Millisecond)
	require.NoError(t, backend.StopStep(ctx, crashed, "task"))
	log, err := io.ReadAll(output)
	require.NoError(t, err, "its output ends, with the process it left behind")
	assert.Contains(t, string(log), "the last words")
	state, err := backend.WaitStep(ctx, crashed, "task")
	require.NoError(t, err)
	assert.Equal(t, 3, state.ExitCode)
	require.NoError(t, backend.DestroyStep(ctx, crashed, "task"))
	assert.False(t, runs(crashed), "it is gone")

	stopped := start("sleep 60")
	assert.True(t, runs(stopped))
	require.NoError(t, backend.StopStep(ctx, stopped, "task"))
	state, err = backend.WaitStep(ctx, stopped, "task")
	require.NoError(t, err)
	assert.NotZero(t, state.ExitCode)
	assert.False(t, runs(stopped))
}
