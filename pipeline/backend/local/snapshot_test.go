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
//go:build !windows

package local

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// filesOf takes the outputs of a step in a workspace that prepare filled, which
// has the directory beside it.
func filesOf(t *testing.T, prepare func(workspace, beside string), outputs ...*types.Output) map[string]*snapshot.Result {
	t.Helper()
	backend, _ := New().(*local)
	backend.tempDir = t.TempDir()
	require.NoError(t, backend.SetupWorkflow(t.Context(), &types.Config{}, "task"))
	state, err := backend.getWorkflowState("task")
	require.NoError(t, err)
	beside := filepath.Join(state.baseDir, "beside")
	require.NoError(t, os.Mkdir(beside, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(beside, "x"), []byte("not of the step"), 0o600))
	prepare(state.workspaceDir, beside)

	s, err := backend.Snapshot(t.Context(), &types.Step{}, "task", snapshot.Request{
		Outputs: outputs, Disk: snapshot.NewDisk(t.TempDir(), 1<<30),
		Limits: snapshot.Limits{StepBytes: 1 << 20, FileBytes: 1 << 20, Files: 100, PathBytes: 1000, PathsBytes: 1 << 20, Time: time.Minute},
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	results, err := s.Read(t.Context())
	require.NoError(t, err)
	got := make(map[string]*snapshot.Result)
	for _, r := range results {
		got[r.Output.Name] = r
	}
	return got
}

func write(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o640))
}

func pathsOf(r *snapshot.Result) []string {
	var paths []string
	for _, f := range r.Files {
		paths = append(paths, f.Path)
	}
	return paths
}

func TestSnapshot(t *testing.T) {
	got := filesOf(t, func(workspace, _ string) {
		for _, name := range []string{"build/a.deb", "build/sub/b.deb", "build/c.txt", "logs/a.log", "logs/deep/b.log", "logs/dir\xff/c.log"} {
			write(t, filepath.Join(workspace, name))
		}
		require.NoError(t, syscall.Mkfifo(filepath.Join(workspace, "logs/pipe"), 0o600))
	},
		&types.Output{Name: "debs", Paths: []string{"build/**/*.deb"}},
		&types.Output{Name: "logs", Paths: []string{"logs"}},
		&types.Output{Name: "none", Paths: []string{"core.*", "missing/*"}},
	)
	assert.Equal(t, []string{"build/a.deb", "build/sub/b.deb"}, pathsOf(got["debs"]))
	assert.Equal(t, []string{"logs/a.log", "logs/deep/b.log"}, pathsOf(got["logs"]))
	assert.Positive(t, got["logs"].Others)
	assert.Empty(t, got["none"].Files)
	content, err := io.ReadAll(got["debs"].Files[0].Open())
	require.NoError(t, err)
	assert.Equal(t, "content", string(content))
	assert.Equal(t, os.FileMode(0o640), got["debs"].Files[0].Mode)
	for name, r := range got {
		assert.Empty(t, r.Failed, name)
	}
}

// TestSnapshotStaysInWorkspace: only files of the workspace are taken, whatever
// links are in it and whatever the config has.
func TestSnapshotStaysInWorkspace(t *testing.T) {
	outputs := []*types.Output{
		{Name: "file", Paths: []string{"links/file"}},
		{Name: "dir", Paths: []string{"links/dir/*"}},
		{Name: "inside", Paths: []string{"links/in/*"}},
		{Name: "all", Paths: []string{"links"}},
		{Name: "glob", Paths: []string{"links/*/x"}},
		{Name: "up", Paths: []string{"../beside/*"}},
		{Name: "up after", Paths: []string{"links/../../beside/*"}},
		{Name: "absolute", Paths: []string{"/etc/hostname"}},
		{Name: "of dir", Dir: "../beside", Paths: []string{"x"}},
		{Name: "of base", Dir: ".", FromBase: true, Paths: []string{"beside/x"}},
	}
	got := filesOf(t, func(workspace, beside string) {
		write(t, filepath.Join(workspace, "links/plain"))
		write(t, filepath.Join(workspace, "real/x"))
		for name, to := range map[string]string{
			"file": filepath.Join(beside, "x"), "dir": beside, "in": "../real", "relative": "../../beside/x",
		} {
			require.NoError(t, os.Symlink(to, filepath.Join(workspace, "links", name)))
		}
	}, outputs...)
	for _, o := range outputs {
		r := got[o.Name]
		if o.Name == "all" {
			assert.Equal(t, []string{"links/plain"}, pathsOf(r))
			assert.Equal(t, 4, r.Links)
			continue
		}
		assert.Empty(t, r.Files, o.Name)
		if o.Name != "glob" { // which matches nothing
			assert.True(t, r.Failed != "" || r.Links > 0, o.Name)
		}
	}
}

// TestSnapshotOfLink: a link in place of the root of an output is told of, not
// followed, whatever else is asked for.
func TestSnapshotOfLink(t *testing.T) {
	for _, glob := range []string{"link/*", "link", "link/x", "in/link/*", "link/**/x"} {
		got := filesOf(t, func(workspace, _ string) {
			write(t, filepath.Join(workspace, "real/x"))
			require.NoError(t, os.Mkdir(filepath.Join(workspace, "in"), 0o700))
			require.NoError(t, os.Symlink("real", filepath.Join(workspace, "link")))
			require.NoError(t, os.Symlink("../real", filepath.Join(workspace, "in/link")))
		}, &types.Output{Name: "a", Paths: []string{glob}})["a"]
		assert.Empty(t, got.Failed, glob)
		assert.Empty(t, got.Files, glob)
		assert.Equal(t, 1, got.Links, glob)
	}
}

// TestSnapshotUnreadable: files and directories nobody may read do no harm to
// the outputs that do not want them.
func TestSnapshotUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may read all")
	}
	got := filesOf(t, func(workspace, _ string) {
		for _, name := range []string{"d/a.log", "d/secret", "d/priv/x", "plain", "d/bad\xff"} {
			write(t, filepath.Join(workspace, name))
		}
		for _, name := range []string{"d/secret", "d/priv", "d/bad\xff"} {
			path := filepath.Join(workspace, name)
			require.NoError(t, os.Chmod(path, 0))
			t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
		}
	},
		&types.Output{Name: "logs", Paths: []string{"d/*.log"}},
		&types.Output{Name: "without", Paths: []string{"d", "!d/priv", "!d/secret"}},
		&types.Output{Name: "secret", Paths: []string{"d/secret"}},
		&types.Output{Name: "priv", Paths: []string{"d/priv/*"}},
		&types.Output{Name: "plain", Paths: []string{"plain/sub/*"}},
	)
	assert.Equal(t, []string{"d/a.log"}, pathsOf(got["logs"]))
	assert.Equal(t, []string{"d/a.log"}, pathsOf(got["without"]))
	assert.Equal(t, "d/bad?", got["without"].FirstOther)
	assert.Equal(t, "d/secret could not be read: permission denied", got["secret"].Failed)
	assert.Equal(t, "d/priv could not be read: permission denied", got["priv"].Failed)
	assert.Empty(t, got["plain"].Failed, "nothing is there")
}
