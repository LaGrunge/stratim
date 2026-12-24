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

package local

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
)

func fileOf(path, content string) delivery.File {
	return delivery.File{Path: path, From: "build/packages", Mode: 0o755, Size: int64(len(content)), Open: func() io.Reader { return strings.NewReader(content) }}
}

func inputStep() *types.Step {
	return &types.Step{Inputs: []*types.Input{{Dir: "src/repo"}}}
}

func TestPlace(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "run"), []byte("old"), 0o600))
	require.NoError(t, place(t.Context(), dir, inputStep(), []delivery.File{fileOf("src/repo/pkg/a.deb", "a"), fileOf("src/repo/run", "new")}))
	for name, want := range map[string]string{"pkg/a.deb": "a", "run": "new"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		assert.Equal(t, want, string(got))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "run"))
		require.NoError(t, err)
		assert.EqualValues(t, 0o755, info.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "nothing else is left")
}

// A link that stays in the workspace is followed, relative or not.
func TestPlaceBehindLinks(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "real", "deep"), 0o700))
	for link, to := range map[string]string{"in": "real", "whole": filepath.Join(dir, "real"), "real/deep/up": "../../real", "new": "not/yet"} {
		require.NoError(t, os.Symlink(to, filepath.Join(dir, link)))
	}
	for name, want := range map[string]string{"in/x/a": "real/x/a", "whole/b": "real/b", "in/deep/up/c": "real/c", "new/d": "not/yet/d"} {
		require.NoError(t, place(t.Context(), dir, inputStep(), []delivery.File{fileOf("src/repo/"+name, name)}))
		got, err := os.ReadFile(filepath.Join(dir, want))
		require.NoError(t, err)
		assert.Equal(t, name, string(got))
	}
}

// None of the files is there if one cannot be.
func TestPlaceNone(t *testing.T) {
	broken := fileOf("src/repo/b", "b")
	broken.Open = func() io.Reader { return iotest.ErrReader(errors.New("the disk is full")) }
	for name, c := range map[string]struct {
		last delivery.File
		want string
	}{
		"cannot be written": {broken, "src/repo/b of build/packages: it could not be written: the disk is full; "},
		"is outside":        {fileOf("other/b", "b"), "other/b of build/packages: the local backend puts no files out of the working directory; "},
		"is a directory":    {fileOf("src/repo/there", "b"), "src/repo/there of build/packages: a directory is there; give the input another `path`"},
		"leads out":         {fileOf("src/repo/out/b", "b"), "a directory on the way is a link out of the workspace; give the input another `path`"},
		"leads up":          {fileOf("src/repo/up/b", "b"), "a directory on the way is a link out of the workspace; "},
		"in a circle":       {fileOf("src/repo/circle/b", "b"), "circle is a link that leads nowhere; "},
		"a file on the way": {fileOf("src/repo/file/x/b", "b"), "file is a file, and has to be a directory; "},
	} {
		t.Run(name, func(t *testing.T) {
			dir, outside := t.TempDir(), t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "there"), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "file"), nil, 0o600))
			for link, to := range map[string]string{"out": outside, "up": "there/../..", "circle": "circle"} {
				require.NoError(t, os.Symlink(to, filepath.Join(dir, link)))
			}
			require.ErrorContains(t, place(t.Context(), dir, inputStep(), []delivery.File{fileOf("src/repo/a", "a"), c.last}), c.want)
			assert.NoFileExists(t, filepath.Join(dir, "a"))
			entries, err := os.ReadDir(outside)
			require.NoError(t, err)
			assert.Empty(t, entries)
			left, err := filepath.Glob(filepath.Join(dir, ".stratim-inputs-*"))
			require.NoError(t, err)
			assert.Empty(t, left)
		})
	}
}
