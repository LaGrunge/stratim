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

package outputs

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (l links) SignGet(_ context.Context, key string, opts blob.SignGetOptions) (blob.SignedURL, error) {
	return blob.SignedURL{Method: "GET", URL: l.url + "/" + key, Expires: time.Now().Add(opts.Expires)}, nil
}

// inputsEnv has a pipeline with the workflow pkg, whose step build has the
// outputs packages and logs, and the workflow test, whose step has inputs.
type inputsEnv struct {
	*testEnv
	from, to Step
	declared []*Input
}

func newInputsEnv(t *testing.T, blobs blob.Store) *inputsEnv {
	t.Helper()
	env := &inputsEnv{testEnv: newTestEnv(t, blobs, testOptions)}
	p := &model.Pipeline{RepoID: 1}
	require.NoError(t, env.store.CreatePipeline(p))
	workflow := func(pid int, name, step string, environ map[string]string) Step {
		s := &model.Step{PipelineID: p.ID, UUID: rand.Text(), Name: step, PID: 10 * pid, PPID: pid, State: model.StatusRunning}
		w := &model.Workflow{PipelineID: p.ID, PID: pid, Name: name, Environ: environ, State: model.StatusRunning, Children: []*model.Step{s}}
		require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{w}))
		return Step{Step: s, Workflow: w, Pipeline: p, RepoID: 1, AgentID: 1, OrgID: 1}
	}
	workflow(1, "pkg", "build", map[string]string{"arch": "arm"})
	env.from = workflow(2, "pkg", "build", map[string]string{"arch": "amd"})
	env.to = workflow(3, "test", "test", nil)
	env.to.Inputs = func() ([]*Input, error) { return env.declared, nil }
	require.NoError(t, env.Declare(env.from.Workflow, []Declaration{
		{StepUUID: env.from.UUID, Name: "packages"}, {StepUUID: env.from.UUID, Name: "logs", FromBase: true},
	}, true))
	env.has(env.input("packages"))
	return env
}

func (env *inputsEnv) input(output string) *Input {
	return &Input{Step: "build", Output: output, Workflow: "pkg", Environ: map[string]string{"arch": "amd"}, Dir: "src/a"}
}

// has gives the step the inputs, none of them looked for yet.
func (env *inputsEnv) has(inputs ...*Input) { env.declared = inputs }

// publish keeps an output of the step build.
func (env *inputsEnv) publish(r *model.OutputResult, contents ...string) {
	env.t.Helper()
	env.send(env.from, contents...)
	missing, err := env.Publish(env.t.Context(), env.from, []*model.OutputResult{r})
	require.NoError(env.t, err)
	require.Empty(env.t, missing)
}

func (env *inputsEnv) ask() []*model.StepInput {
	env.t.Helper()
	inputs, waitsFor, err := env.Inputs(env.t.Context(), env.to)
	require.NoError(env.t, err)
	require.Empty(env.t, waitsFor)
	return inputs
}

func (env *inputsEnv) contentOf(position int, path string, offset int64) string {
	env.t.Helper()
	file, done, err := env.OpenInput(env.t.Context(), env.to, position, path, offset)
	require.NoError(env.t, err)
	defer done()
	content, err := io.ReadAll(file)
	require.NoError(env.t, err)
	require.NoError(env.t, file.Err())
	return string(content)
}

func TestInputsDelivered(t *testing.T) {
	env := newInputsEnv(t, directory(t))
	env.publish(keptOf("packages", [2]string{"build/a.deb", "a package"}), "a package")
	env.publish(keptOf("logs", [2]string{"src/a/b.log", "log"}), "log")
	to := env.input("packages")
	to.Path = "pkg/all"
	base := env.input("packages")
	base.Path = "."
	env.has(env.input("packages"), env.input("logs"), to, base)

	inputs := env.ask()
	require.Len(t, inputs, 4)
	var dirs []string
	for _, in := range inputs {
		assert.Equal(t, model.InputPending, in.State)
		dirs = append(dirs, in.Path)
	}
	assert.Equal(t, []string{"src/a", "", "pkg/all", ""}, dirs, "where the files were, or as it says")
	o := env.output(env.from, "packages")
	first := inputs[0]
	assert.Equal(t, []any{o.ID, o.Digest, 1, int64(9), env.from.ID, 1, env.from.PipelineID, "pkg", "build"},
		[]any{first.OutputID, first.Digest, first.Files, first.Size, first.FromStepID, first.FromAttempt, first.FromPipelineID, first.FromWorkflow, first.FromStep})
	assert.Equal(t, inputs, env.ask(), "asked again")

	files, next, err := env.InputFiles(t.Context(), env.to, 0, 0)
	require.NoError(t, err)
	assert.Zero(t, next)
	require.Len(t, files, 1)
	assert.Equal(t, "build/a.deb", files[0].Path)
	assert.Empty(t, files[0].Link, "a directory has none")
	assert.Equal(t, "a package", env.contentOf(0, "build/a.deb", 0))
	assert.Equal(t, "package", env.contentOf(0, "build/a.deb", 2))
	assert.Equal(t, "log", env.contentOf(1, "src/a/b.log", 0))
	for _, c := range []struct {
		position int
		path     string
		offset   int64
	}{{0, "x", 0}, {0, "build/a.deb", 9}, {0, "build/a.deb", -1}, {7, "build/a.deb", 0}} {
		_, _, err := env.OpenInput(t.Context(), env.to, c.position, c.path, c.offset)
		assert.ErrorIs(t, err, ErrInvalid, "%+v", c)
	}

	for range 2 { // the answer of the first lost
		require.NoError(t, env.InputsDone(t.Context(), env.to, []*model.InputResult{
			{Position: 0, State: model.InputDelivered, TookMS: 5}, {Position: 1, State: model.InputFailed, Reason: " no room "},
		}))
	}
	inputs = env.ask()
	assert.Equal(t, model.InputDelivered, inputs[0].State)
	assert.Equal(t, model.InputFailed, inputs[1].State)
	assert.Equal(t, "no room", inputs[1].Reason)
	assert.ErrorIs(t, env.InputsDone(t.Context(), env.to, []*model.InputResult{{State: model.InputLocal}}), ErrInvalid)
}

func TestInputFilesPages(t *testing.T) {
	env := newInputsEnv(t, linked(t))
	env.opts.MaxFiles = inputFiles + 1
	kept := &model.OutputResult{Name: "packages", State: model.OutputKept}
	for i := range inputFiles + 1 {
		kept.Files = append(kept.Files, model.OutputFile{Path: fmt.Sprintf("f%04d", i), SHA256: sum("x"), Size: 1, Mode: 0o644})
	}
	env.publish(kept, "x")
	env.ask()
	files, next, err := env.InputFiles(t.Context(), env.to, 0, 0)
	require.NoError(t, err)
	require.Len(t, files, inputFiles)
	assert.NotEmpty(t, files[0].Link)
	files, last, err := env.InputFiles(t.Context(), env.to, 0, next)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, fmt.Sprintf("f%04d", inputFiles), files[0].Path)
	assert.Zero(t, last)
}

// What there is no file of fails with why.
func TestInputsLacking(t *testing.T) {
	for name, c := range map[string]struct {
		given func(*inputsEnv)
		want  string
	}{
		"empty":   {func(env *inputsEnv) { env.publish(&model.OutputResult{Name: "packages", State: model.OutputEmpty}) }, "the step left no files for it"},
		"skipped": {func(env *inputsEnv) { env.publish(&model.OutputResult{Name: "packages", State: model.OutputSkipped}) }, "it is not kept after the outcome the step had"},
		"failed": {func(env *inputsEnv) {
			env.publish(&model.OutputResult{Name: "packages", State: model.OutputFailed, Reason: "too large"})
		}, "its files could not be kept: too large"},
		"expired": {func(env *inputsEnv) {
			env.publish(keptOf("packages", [2]string{"a", "x"}), "x")
			env.at = env.at.Add(24*time.Hour + time.Second)
		}, "UTC: restart the whole pipeline to make them again"},
		"no output":   {func(env *inputsEnv) { env.has(env.input("other")) }, "the server was not told of it"},
		"no step":     {func(env *inputsEnv) { env.declared[0].Step = "make" }, "the workflow ran without the step"},
		"no workflow": {func(env *inputsEnv) { env.declared[0].Environ = nil }, "the workflow did not run in this pipeline"},
	} {
		t.Run(name, func(t *testing.T) {
			env := newInputsEnv(t, directory(t))
			c.given(env)
			inputs := env.ask()
			require.Len(t, inputs, 1)
			assert.Equal(t, model.InputFailed, inputs[0].State)
			assert.Contains(t, inputs[0].Reason, c.want)
			_, _, err := env.InputFiles(t.Context(), env.to, 0, 0)
			assert.Error(t, err)
		})
	}
}

// Files that expire after they were found are not read any more.
func TestInputsExpireBeforeTheyAreRead(t *testing.T) {
	env := newInputsEnv(t, directory(t))
	env.publish(keptOf("packages", [2]string{"a", "x"}), "x")
	assert.Equal(t, model.InputPending, env.ask()[0].State)
	env.at = env.at.Add(25 * time.Hour)
	_, _, err := env.InputFiles(t.Context(), env.to, 0, 0)
	assert.ErrorIs(t, err, ErrNoFiles)
	_, _, err = env.OpenInput(t.Context(), env.to, 0, "a", 0)
	assert.ErrorIs(t, err, ErrNoFiles)
	again := env.ask()[0]
	assert.Equal(t, model.InputFailed, again.State)
	assert.Contains(t, again.Reason, "its files expired on")
}

func TestInputsOfTheWorkspace(t *testing.T) {
	env := newInputsEnv(t, directory(t))
	env.from.Pipeline = env.to.Pipeline
	env.from.Inputs = func() ([]*Input, error) {
		return []*Input{{Step: "build", Output: "packages", Dir: "src/a", InWorkspace: true}}, nil
	}
	inputs, _, err := env.Inputs(t.Context(), env.from)
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.Equal(t, model.InputLocal, inputs[0].State, "though its files are on their way still")
	assert.Equal(t, "pkg", inputs[0].FromWorkflow)
	_, _, err = env.InputFiles(t.Context(), env.from, 0, 0)
	assert.ErrorIs(t, err, ErrInvalid)
}

// A restart took the workflow over: its files are those of the pipeline that
// ran it, also after a restart of the restart.
func TestInputsOfAWorkflowTakenOver(t *testing.T) {
	env := newInputsEnv(t, directory(t))
	env.publish(keptOf("packages", [2]string{"a", "x"}), "x")
	restart := &model.Pipeline{RepoID: 1, ReusedWorkflows: []*model.ReusedWorkflow{
		{Name: "pkg", Environ: map[string]string{"arch": "arm"}, PipelineNumber: 1, WorkflowID: env.from.Workflow.ID - 1},
		{Name: "pkg", Environ: map[string]string{"arch": "amd"}, PipelineNumber: 1, WorkflowID: env.from.Workflow.ID},
		{Name: "docs", PipelineNumber: 1},
		{Name: "gone", PipelineNumber: 1, WorkflowID: 999},
	}}
	require.NoError(t, env.store.CreatePipeline(restart))
	step := &model.Step{PipelineID: restart.ID, UUID: rand.Text(), Name: "test", PID: 30, PPID: 3, State: model.StatusRunning}
	w := &model.Workflow{PipelineID: restart.ID, PID: 3, Name: "test", State: model.StatusRunning, Children: []*model.Step{step}}
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{w}))
	env.to.Step, env.to.Workflow, env.to.Pipeline = step, w, restart
	env.has(env.input("packages"),
		&Input{Step: "a", Output: "b", Workflow: "docs"}, &Input{Step: "a", Output: "b", Workflow: "gone"})

	inputs := env.ask()
	require.Len(t, inputs, 3)
	assert.Equal(t, model.InputPending, inputs[0].State)
	assert.Equal(t, env.from.PipelineID, inputs[0].FromPipelineID)
	assert.EqualValues(t, 1, inputs[0].FromPipeline)
	assert.Equal(t, env.from.ID, inputs[0].FromStepID)
	assert.Equal(t, "x", env.contentOf(0, "a", 0))
	assert.Equal(t, "the workflow did not run", inputs[1].Reason)
	assert.Equal(t, "pipeline #1 that made it was deleted", inputs[2].Reason)
}

// An output on its way is waited for, first by the call, then by the agent, but
// not for ever once its step ended.
func TestInputsWaitForTheirFiles(t *testing.T) {
	env := newInputsEnv(t, directory(t))
	synctest.Test(t, func(t *testing.T) {
		env.at = time.Now()
		_, waitsFor, err := env.Inputs(t.Context(), env.to)
		require.NoError(t, err)
		assert.Equal(t, "build/packages of workflow pkg", waitsFor)
		rows, err := env.store.InputsOfStep(env.to.ID)
		require.NoError(t, err)
		assert.Empty(t, rows)
	})

	ended := *env.from.Step
	ended.State, ended.Started, ended.Finished = model.StatusSuccess, 1, env.at.Unix()
	won, err := env.store.StepReport(&ended, model.StatusRunning)
	require.NoError(t, err)
	require.True(t, won)
	env.at = env.at.Add(inputWait + time.Second)
	assert.Contains(t, env.ask()[0].Reason, "did not send its files within 10 minutes")
}

func TestInputsOfAStepThatIsOver(t *testing.T) {
	env := newInputsEnv(t, directory(t))
	env.publish(keptOf("packages", [2]string{"a", "x"}), "x")
	env.to.Attempt = 2
	_, _, err := env.Inputs(t.Context(), env.to)
	assert.ErrorIs(t, err, ErrOver)
	env.to.Attempt = 1
	env.to.Workflow.State = model.StatusSuccess
	_, _, err = env.Inputs(t.Context(), env.to)
	assert.ErrorIs(t, err, ErrOver)
}
