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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuiltCommit(t *testing.T) {
	backend, _ := New().(*local)
	workspace := t.TempDir()
	backend.workflows.Store("task", &workflowState{workspaceDir: workspace})
	assert.Empty(t, backend.builtCommit("task"), "no repository")
	assert.Empty(t, backend.builtCommit("other task"))

	sha := strings.Repeat("a1", 20)
	heads := filepath.Join(workspace, ".git", "refs", "heads")
	require.NoError(t, os.MkdirAll(heads, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(workspace, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600))
	assert.Empty(t, backend.builtCommit("task"), "a branch with no commit")
	require.NoError(t, os.WriteFile(filepath.Join(heads, "main"), []byte(sha+"\n"), 0o600))
	assert.Equal(t, sha, backend.builtCommit("task"))
}
