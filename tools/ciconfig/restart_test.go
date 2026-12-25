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

package ciconfig

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
)

// TestRestartFromFailedStep checks that every step of the long workflows names
// its inputs. One that does not makes a restart of the failed workflow run all
// of it again, not only what failed.
func TestRestartFromFailedStep(t *testing.T) {
	yamls, _ := readConfig(t)
	rendered, err := jsonnet.Expand(yamls)
	require.NoError(t, err)

	long := map[string]bool{"test": false, "web": false, "binaries": false}
	for _, w := range rendered {
		name := jsonnet.WorkflowName(w.Name)
		if _, ok := long[name]; !ok {
			continue
		}
		long[name] = true
		var workflow struct {
			Steps []map[string]any `json:"steps"`
		}
		require.NoError(t, yaml.Unmarshal(w.Data, &workflow), name)
		require.NotEmpty(t, workflow.Steps, name)
		for _, s := range workflow.Steps {
			assert.Contains(t, s, "inputs", "%s: step %v names no inputs ([] if the checkout is all it needs)", name, s["name"])
			assert.Contains(t, s, "outputs", "%s: step %v does not tell what it leaves for others ({} if nothing)", name, s["name"])
		}
	}
	for name, found := range long {
		assert.True(t, found, "no workflow %s", name)
	}
}

// TestPrepareArchive runs the command that packs the modules: the same files
// make the same bytes, whenever they were written, so that the server has them
// already.
func TestPrepareArchive(t *testing.T) {
	commands := prepareStep(t).Commands
	pack := commands[len(commands)-1]
	require.Contains(t, pack, "tar ")

	archive := func(files []string, written time.Time) []byte {
		dir := t.TempDir()
		for _, f := range files {
			path := filepath.Join(dir, f)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, []byte(f), 0o600))
			require.NoError(t, os.Chtimes(path, written, written))
		}
		cmd := exec.Command("sh", "-c", pack)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		packed, err := filepath.Glob(filepath.Join(dir, "*.tgz"))
		require.NoError(t, err)
		require.Len(t, packed, 1)
		data, err := os.ReadFile(packed[0])
		require.NoError(t, err)
		return data
	}
	files := strings.Fields("vendor/a/a.go vendor/b/b.go vendor/modules.txt web/dist/index.html web-next/dist/index.html")
	reversed := strings.Fields("web-next/dist/index.html web/dist/index.html vendor/modules.txt vendor/b/b.go vendor/a/a.go")
	assert.Equal(t, archive(files, time.Unix(1, 0)), archive(reversed, time.Now()))
}
