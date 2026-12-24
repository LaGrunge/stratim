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
	return delivery.File{Path: path, Mode: 0o755, Size: int64(len(content)), Open: func() io.Reader { return strings.NewReader(content) }}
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

// None of the files is there if one cannot be.
func TestPlaceNone(t *testing.T) {
	broken := fileOf("src/repo/b", "b")
	broken.Open = func() io.Reader { return iotest.ErrReader(errors.New("the disk is full")) }
	for name, last := range map[string]delivery.File{
		"cannot be written": broken,
		"is outside":        fileOf("other/b", "b"),
		"is a directory":    fileOf("src/repo/there", "b"),
		"leads out":         fileOf("src/repo/out/b", "b"),
	} {
		t.Run(name, func(t *testing.T) {
			dir, outside := t.TempDir(), t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "there"), 0o700))
			require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out")))
			require.Error(t, place(t.Context(), dir, inputStep(), []delivery.File{fileOf("src/repo/a", "a"), last}))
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
