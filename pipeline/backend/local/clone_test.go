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

package local

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

func TestBuiltCommit(t *testing.T) {
	backend, _ := New().(*local)
	workspace := t.TempDir()
	backend.workflows.Store("task", &workflowState{workspaceDir: workspace})
	assert.Equal(t, types.BuiltCommitUnknown, backend.builtCommit("task"), "no repository")
	assert.Equal(t, types.BuiltCommitUnknown, backend.builtCommit("other task"))

	sha := strings.Repeat("a1", 20)
	heads := filepath.Join(workspace, ".git", "refs", "heads")
	require.NoError(t, os.MkdirAll(heads, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(workspace, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600))
	assert.Equal(t, types.BuiltCommitUnknown, backend.builtCommit("task"), "a branch with no commit")
	require.NoError(t, os.WriteFile(filepath.Join(heads, "main"), []byte(sha+"\n"), 0o600))
	assert.Equal(t, sha, backend.builtCommit("task"))
}

// WaitStep tells the commit of a clone step that passed, and of no other.
func TestWaitStepBuiltCommit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the clone plugin of the test is a shell script")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	sha := strings.Repeat("a1", 20)
	for name, c := range map[string]struct {
		stepType types.StepType
		exit     int
		want     string
	}{
		"a clone":            {types.StepTypeClone, 0, sha},
		"a clone failed":     {types.StepTypeClone, 1, ""},
		"a step not a clone": {types.StepTypeCommands, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			script := fmt.Sprintf("mkdir .git && echo %s >.git/HEAD\nexit %d\n", sha, c.exit)
			plugin := filepath.Join(t.TempDir(), "plugin-git")
			require.NoError(t, os.WriteFile(plugin, []byte("#!/bin/sh\n"+script), 0o700))
			backend, _ := New().(*local)
			backend.tempDir = t.TempDir()
			backend.pluginGitBinary = plugin
			require.NoError(t, backend.SetupWorkflow(t.Context(), &types.Config{}, "task"))
			step := &types.Step{UUID: "step", Name: "step", Type: c.stepType, Image: "sh", Commands: []string{script}, Environment: make(map[string]string)}
			if c.stepType == types.StepTypeClone {
				step.Image = "plugin-git"
			}
			require.NoError(t, backend.StartStep(t.Context(), step, "task"))
			state, err := backend.WaitStep(t.Context(), step, "task")
			require.NoError(t, err)
			assert.Equal(t, c.exit, state.ExitCode)
			assert.FileExists(t, filepath.Join(workspaceOf(t, backend), ".git", "HEAD"))
			assert.Equal(t, c.want, state.BuiltCommit)
			require.NoError(t, backend.DestroyStep(t.Context(), step, "task"))
			require.NoError(t, backend.DestroyWorkflow(t.Context(), &types.Config{}, "task"))
		})
	}
}

func workspaceOf(t *testing.T, backend *local) string {
	t.Helper()
	state, err := backend.getWorkflowState("task")
	require.NoError(t, err)
	return state.workspaceDir
}
