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
	"sync"
	"testing"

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
