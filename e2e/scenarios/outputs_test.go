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

//go:build test

package scenarios

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// keptOutputs waits until all outputs of the step are told of, by their names.
func keptOutputs(t *testing.T, env *setup.ServerEnv, step *model.Step, timeout time.Duration) map[string]*model.StepOutput {
	t.Helper()
	outputs := make(map[string]*model.StepOutput)
	require.Eventually(t, func() bool {
		rows, err := env.Store.OutputsOfStep(step.ID)
		require.NoError(t, err)
		for _, row := range rows {
			if row.State == model.OutputPending {
				return false
			}
			outputs[row.Name] = row
		}
		return true
	}, timeout, 50*time.Millisecond, "the outputs of step %s are not told of", step.Name)
	return outputs
}

// loggedOutputs is the log of the step once it has the text.
func loggedOutputs(t *testing.T, env *setup.ServerEnv, step *model.Step, has string) string {
	t.Helper()
	var text string
	require.Eventually(t, func() bool {
		lines, err := env.Store.LogFind(t.Context(), step)
		require.NoError(t, err)
		text = ""
		for _, line := range lines {
			text += string(line.Data) + "\n"
		}
		return strings.Contains(text, has)
	}, 20*time.Second, 50*time.Millisecond, "the log of step %s has no %q", step.Name, has)
	return text
}

func download(t *testing.T, env *setup.ServerEnv, step *model.Step, output, path string) string {
	t.Helper()
	body := env.GetOutput(t, step.ID, output+"/files/"+path)
	defer body.Close()
	content, err := io.ReadAll(body)
	require.NoError(t, err)
	return string(content)
}

func startOutputs(t *testing.T, config string, opts ...setup.AgentOption) (*setup.ServerEnv, *model.Pipeline) {
	t.Helper()
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(config)}})
	env.AllowOwner(t, true)
	agent := setup.StartAgent(t, env.GRPCAddr, opts...)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	return env, created
}

// TestOutputs: the files of a step that failed and of one that runs after are
// there with their content, the same one once, and the log tells of them.
func TestOutputs(t *testing.T) {
	env, created := startOutputs(t, `
skip_clone: true

steps:
  - name: test
    image: dummy
    environment:
      STEP_EXIT_CODE: '1'
      STEP_FILES: >-
        [{"path": "logs/a b.log", "content": "log of a"}, {"path": "logs/again", "content": "log of a"},
        {"path": "build/x.deb", "content": "a package"}, {"path": "logs/link", "link": true}]
    commands:
      - echo testing
    outputs:
      logs: logs
      debs: { path: 'build/*.{deb,rpm}', when: success }
      cores: { path: 'core.*', when: failure, keep: 2d }
  - name: cleanup
    image: dummy
    on_finish: true
    environment:
      STEP_FILES: '[{"path": "logs/a b.log", "content": "cleaned"}]'
    commands:
      - echo cleaning up
    outputs:
      last: logs
  - name: never
    image: dummy
    commands:
      - echo never
    outputs:
      none: logs
`)
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusFailure, finished.Status)
	setup.WaitForWorkflowsDone(t, env.Store, finished)

	step := setup.WaitForStep(t, env.Store, finished, "test")
	assert.Equal(t, model.StatusFailure, step.State)
	assert.Equal(t, 1, step.ExitCode)
	outputs := keptOutputs(t, env, step, time.Second)
	assert.Equal(t, model.OutputKept, outputs["logs"].State)
	assert.EqualValues(t, 16, outputs["logs"].Size)
	assert.Equal(t, model.OutputSkipped, outputs["debs"].State)
	assert.Equal(t, model.OutputEmpty, outputs["cores"].State)
	assert.Equal(t, "log of a", download(t, env, step, "logs", "logs/a b.log"))
	assert.Equal(t, "log of a", download(t, env, step, "logs", "logs/again"))
	log := loggedOutputs(t, env, step, "outputs: cores: ")
	assert.Contains(t, log, "outputs: logs: kept 2 files, 16 B (read in ")
	assert.Contains(t, log, "sent 8 B in ")
	assert.Contains(t, log, "symbolic links are not followed: 1, as logs/link")
	assert.Contains(t, log, "outputs: cores: nothing matched core.*")

	cleanup := setup.WaitForStep(t, env.Store, finished, "cleanup")
	assert.Equal(t, model.OutputKept, keptOutputs(t, env, cleanup, time.Second)["last"].State)
	assert.Contains(t, loggedOutputs(t, env, cleanup, "outputs: last: "), "kept 1 file, 7 B (read in ")

	steps, err := env.Store.StepList(finished.ID)
	require.NoError(t, err)
	never := steps[slices.IndexFunc(steps, func(s *model.Step) bool { return s.Name == "never" })]
	assert.Equal(t, model.StatusSkipped, never.State)
	assert.Equal(t, model.OutputSkipped, keptOutputs(t, env, never, time.Second)["none"].State)

	// another pipeline with the same files has them sent no more
	stored := func() int {
		page, err := env.Blobs.List(t.Context(), "outputs/", "", 100)
		require.NoError(t, err)
		return len(page.Objects)
	}
	assert.Equal(t, 2, stored(), "the same content once")
	created, err = pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	finished = setup.WaitForPipeline(t, env.Store, created.ID)
	setup.WaitForWorkflowsDone(t, env.Store, finished)
	step = setup.WaitForStep(t, env.Store, finished, "test")
	assert.Equal(t, model.OutputKept, keptOutputs(t, env, step, time.Second)["logs"].State)
	assert.Contains(t, loggedOutputs(t, env, step, "outputs: logs: "), "sent 0 B in ")
	assert.Equal(t, 2, stored())
}

const canceledOutputs = `
skip_clone: true

steps:
  - name: hangs
    image: dummy
    environment:
      SLEEP: '60s'
      STEP_FILES: '[{"path": "logs/a", "content": "until then"}]'
    commands:
      - echo a long job
    outputs:
      logs: logs/*
`

// TestOutputsOfCanceled: a step a cancel stopped has its files kept.
func TestOutputsOfCanceled(t *testing.T) {
	env, created := startOutputs(t, canceledOutputs)
	setup.WaitForStepRunning(t, env.Store, created.ID, "hangs")
	forge, err := env.Manager.ForgeByID(env.Fixtures.Forge.ID)
	require.NoError(t, err, "resolve forge")
	running, err := env.Store.GetPipeline(created.ID)
	require.NoError(t, err)
	require.NoError(t, pipeline.Cancel(t.Context(), forge, env.Store, env.WorkflowEnd, env.Fixtures.Repo, env.Fixtures.Owner, running, nil))

	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusKilled, finished.Status)
	step := setup.WaitForStep(t, env.Store, finished, "hangs")
	assert.Equal(t, model.OutputKept, keptOutputs(t, env, step, 30*time.Second)["logs"].State)
	assert.Equal(t, "until then", download(t, env, step, "logs", "logs/a"))
	loggedOutputs(t, env, step, "outputs: logs: kept 1 file, 10 B")
}

// TestOutputsOfAnOldAgent: the step is as it was, and its output tells why it is
// not kept.
func TestOutputsOfAnOldAgent(t *testing.T) {
	env, created := startOutputs(t, strings.Replace(canceledOutputs, "60s", "10ms", 1), setup.KeepingNoOutputs())
	finished := setup.WaitForPipeline(t, env.Store, created.ID)
	assert.Equal(t, model.StatusSuccess, finished.Status)
	step := setup.WaitForStep(t, env.Store, finished, "hangs")
	output := keptOutputs(t, env, step, time.Second)["logs"]
	assert.Equal(t, model.OutputFailed, output.State)
	assert.Equal(t, model.OutputAgentTooOld, output.Reason)
}

// TestOutputsWhileServerRestarts: a server that restarts while the files are
// sent has them whole in the end.
func TestOutputsWhileServerRestarts(t *testing.T) {
	const size = 200 << 20
	env, created := startOutputs(t, fmt.Sprintf(`
skip_clone: true

steps:
  - name: build
    image: dummy
    environment:
      STEP_FILES: '[{"path": "build/big", "size": %d}, {"path": "build/small", "count": 20, "size": 1000}]'
    commands:
      - echo building
    outputs:
      build: build
`, size))
	running, err := env.Store.GetPipeline(created.ID)
	require.NoError(t, err)
	step := setup.WaitForStepStatus(t, env.Store, running, "build", model.StatusSuccess, 20*time.Second)
	restarts := 0
	for ; restarts < 3; restarts++ {
		rows, err := env.Store.OutputsOfStep(step.ID)
		require.NoError(t, err)
		if rows[0].State != model.OutputPending {
			break
		}
		time.Sleep(300 * time.Millisecond)
		env.RestartServer(t)
	}
	t.Logf("%d restarts while they were sent", restarts)
	assert.Positive(t, restarts)
	output := keptOutputs(t, env, step, time.Minute)["build"]
	require.Equal(t, model.OutputKept, output.State, output.Reason)
	assert.EqualValues(t, size+20000, output.Size)
	checkFile(t, env, step, "build", "build/big", size)

	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, time.Minute)
	setup.WaitForWorkflowsDone(t, env.Store, finished)
}

// checkFile downloads a file and checks it is what the server tells it is.
func checkFile(t *testing.T, env *setup.ServerEnv, step *model.Step, output, path string, size int64) {
	t.Helper()
	about := env.GetOutput(t, step.ID, output)
	defer about.Close()
	var told view.OutputPage
	require.NoError(t, json.NewDecoder(about).Decode(&told))
	body := env.GetOutput(t, step.ID, output+"/files/"+path)
	defer body.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, body)
	require.NoError(t, err)
	assert.Equal(t, size, n)
	assert.Equal(t, told.Files[0].SHA256, hex.EncodeToString(sum.Sum(nil)))
}

// TestOutputsBig keeps 2000 small files and one of 2 GB, and measures the memory
// of the agent and the server, which are this process. It runs where
// STRATIM_E2E_BIG is set, with 5 GB free in the temporary directory.
func TestOutputsBig(t *testing.T) {
	if os.Getenv("STRATIM_E2E_BIG") == "" {
		t.Skip("STRATIM_E2E_BIG is not set")
	}
	const size = 2 << 30
	for name, files := range map[string]string{
		"small": `{"path": "out/f", "count": 2000, "size": 2000}`,
		"big":   fmt.Sprintf(`{"path": "out/big", "size": %d}`, size),
	} {
		t.Run(name, func(t *testing.T) {
			runtime.GC()
			var before runtime.MemStats
			runtime.ReadMemStats(&before)
			env, created := startOutputs(t, fmt.Sprintf(`
skip_clone: true

steps:
  - name: build
    image: dummy
    environment:
      STEP_FILES: '[%s]'
    commands:
      - echo building
    outputs:
      out: out
`, files))
			var most uint64
			stop, stopped := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(stopped)
				for {
					var now runtime.MemStats
					runtime.ReadMemStats(&now)
					most = max(most, now.HeapInuse+now.StackInuse)
					select {
					case <-stop:
						return
					case <-time.After(20 * time.Millisecond):
					}
				}
			}()
			began := time.Now()
			finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 5*time.Minute)
			step := setup.WaitForStep(t, env.Store, finished, "build")
			output := keptOutputs(t, env, step, 5*time.Minute)["out"]
			took := time.Since(began)
			close(stop)
			<-stopped
			require.Equal(t, model.OutputKept, output.State, output.Reason)
			log := loggedOutputs(t, env, step, "outputs: out: kept")
			t.Logf("%s: in %s, %d MiB of memory at most, %d before\n%s", name, took, most>>20, (before.HeapInuse+before.StackInuse)>>20, log)
			assert.Less(t, most, uint64(300<<20))
			if name == "big" {
				checkFile(t, env, step, "out", "out/big", size)
			}
		})
	}
}
