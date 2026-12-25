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
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
)

// ciStep is what the tests read of a step of a rendered workflow.
type ciStep struct {
	Name        string         `json:"name"`
	Image       string         `json:"image"`
	Commands    []string       `json:"commands"`
	Environment map[string]any `json:"environment"`
}

// ciSteps are the steps of the workflows of .woodpecker/, by workflow.
func ciSteps(t *testing.T) map[string][]ciStep {
	t.Helper()
	yamls, _ := readConfig(t)
	rendered, err := jsonnet.Expand(yamls)
	require.NoError(t, err)
	steps := make(map[string][]ciStep)
	for _, w := range rendered {
		var workflow struct {
			Steps []ciStep `json:"steps"`
		}
		require.NoError(t, yaml.Unmarshal(w.Data, &workflow), w.Name)
		steps[jsonnet.WorkflowName(w.Name)] = workflow.Steps
	}
	return steps
}

// prepareStep is the step of the test workflow that downloads the modules.
func prepareStep(t *testing.T) ciStep {
	t.Helper()
	for _, step := range ciSteps(t)["test"] {
		if step.Name == "prepare" {
			return step
		}
	}
	require.Fail(t, "no step prepare")
	return ciStep{}
}

// TestGoStepsHaveProxy: every step in the Go image, and the one that lints,
// gets a module from its own repository when the proxy fails to give it.
func TestGoStepsHaveProxy(t *testing.T) {
	found := 0
	for workflow, steps := range ciSteps(t) {
		for _, step := range steps {
			if !strings.HasPrefix(step.Image, "docker.io/golang:") && !strings.HasPrefix(step.Image, "golangci/") {
				continue
			}
			found++
			assert.Equal(t, "https://proxy.golang.org|direct", step.Environment["GOPROXY"], "%s/%s", workflow, step.Name)
		}
	}
	assert.Greater(t, found, 10)
}

// depFiles are the files of the module example.com/dep v1.0.0.
var depFiles = map[string]string{"go.mod": "module example.com/dep\n\ngo 1.21\n", "dep.go": "package dep\n"}

// goSum is the hash go.sum has of the files: of the sorted list of theirs.
func goSum(files map[string]string) string {
	list := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(list, "%x  %s\n", sha256.Sum256([]byte(files[name])), name)
	}
	return "h1:" + base64.StdEncoding.EncodeToString(list.Sum(nil))
}

// moduleProxy serves the module example.com/dep v1.0.0. It cuts the
// connection in the middle of the first cuts downloads of it.
func moduleProxy(t *testing.T, cuts int64) (url string, downloads *atomic.Int64) {
	t.Helper()
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	for name, content := range depFiles {
		f, err := w.Create("example.com/dep@v1.0.0/" + name)
		require.NoError(t, err)
		_, err = f.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())

	downloads = new(atomic.Int64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/example.com/dep/@v/v1.0.0.") {
		case "info":
			_, _ = w.Write([]byte(`{"Version":"v1.0.0"}`))
		case "mod":
			_, _ = w.Write([]byte(depFiles["go.mod"]))
		case "zip":
			w.Header().Set("Content-Length", strconv.Itoa(archive.Len()))
			if downloads.Add(1) <= cuts {
				_, _ = w.Write(archive.Bytes()[:archive.Len()/2])
				panic(http.ErrAbortHandler) //nolint:forbidigo // how a handler cuts its connection
			}
			_, _ = w.Write(archive.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, downloads
}

// runVendor runs the commands in a module that needs example.com/dep, with
// an empty module cache, and tells whether the module was vendored.
func runVendor(t *testing.T, goproxy string, commands []string) (vendored bool, out string, err error) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755)) //nolint:gosec // a script among them
	}
	write("go.mod", "module example.com/main\n\ngo 1.21\n\nrequire example.com/dep v1.0.0\n")
	write("main.go", "package main\n\nimport _ \"example.com/dep\"\n\nfunc main() {}\n")
	sources := make(map[string]string)
	for name, content := range depFiles {
		sources["example.com/dep@v1.0.0/"+name] = content
	}
	write("go.sum", fmt.Sprintf("example.com/dep v1.0.0 %s\nexample.com/dep v1.0.0/go.mod %s\n",
		goSum(sources), goSum(map[string]string{"go.mod": depFiles["go.mod"]})))
	retry, err := os.ReadFile(filepath.Join(configDir, "retry.sh"))
	require.NoError(t, err)
	write(".woodpecker/retry.sh", string(retry))

	cmd := exec.Command("sh", "-ec", strings.Join(commands, "\n"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY="+goproxy, "GOMODCACHE="+t.TempDir(), "GOFLAGS=-modcacherw", "GOWORK=off",
		"GONOSUMDB=*", "GONOPROXY=none", "GOPRIVATE=", "RETRY_DELAY=0")
	data, err := cmd.CombinedOutput()
	_, statErr := os.Stat(filepath.Join(dir, "vendor", "example.com", "dep", "dep.go"))
	return statErr == nil, string(data), err
}

// TestVendorRetries runs the commands of the step prepare against a proxy that
// cuts the connection.
func TestVendorRetries(t *testing.T) {
	commands := prepareStep(t).Commands

	t.Run("without a retry", func(t *testing.T) {
		url, _ := moduleProxy(t, 1)
		vendored, out, err := runVendor(t, url, []string{"go mod vendor"})
		require.Error(t, err, out)
		assert.False(t, vendored)
	})
	t.Run("cut twice", func(t *testing.T) {
		url, downloads := moduleProxy(t, 2)
		vendored, out, err := runVendor(t, url, commands)
		require.NoError(t, err, out)
		assert.True(t, vendored)
		assert.Equal(t, int64(3), downloads.Load())
		assert.Contains(t, out, "retry: 'go mod vendor' failed, exit code 1: run 2 of 3")
	})
	t.Run("always cut", func(t *testing.T) {
		url, downloads := moduleProxy(t, 100)
		_, out, err := runVendor(t, url, commands)
		require.Error(t, err, out)
		assert.Equal(t, int64(3), downloads.Load())
		assert.Contains(t, out, "retry: 'go mod vendor' failed 3 times, exit code 1")
	})
}

// TestVendorFallsBack: what the proxy cuts comes from the next source of the
// step's GOPROXY, at the first run.
func TestVendorFallsBack(t *testing.T) {
	broken, _ := moduleProxy(t, 100)
	next, downloads := moduleProxy(t, 0)
	goproxy, ok := prepareStep(t).Environment["GOPROXY"].(string)
	require.True(t, ok)
	goproxy = strings.NewReplacer("https://proxy.golang.org", broken, "direct", next).Replace(goproxy)

	vendored, out, err := runVendor(t, goproxy, []string{"go mod vendor"})
	require.NoError(t, err, out)
	assert.True(t, vendored)
	assert.Equal(t, int64(1), downloads.Load())
}
