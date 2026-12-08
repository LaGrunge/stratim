// Copyright 2026 LaGrunge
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

//go:build test && perf

package perf

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOutDir: a relative PERF_OUT is of the module's root, wherever the test
// runs below it; an absolute one is as given; none is none.
func TestOutDir(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o600))
	pkg := filepath.Join(root, "e2e", "perf")
	require.NoError(t, os.MkdirAll(pkg, 0o755))
	t.Chdir(pkg)

	t.Setenv(OutEnv, "")
	assert.Empty(t, outDir(t))
	t.Setenv(OutEnv, "perf-out")
	assert.Equal(t, filepath.Join(root, "perf-out"), outDir(t))
	abs := filepath.Join(t.TempDir(), "out")
	t.Setenv(OutEnv, abs)
	assert.Equal(t, abs, outDir(t))
}
