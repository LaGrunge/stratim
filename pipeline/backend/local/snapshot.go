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
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"syscall"
	"unicode/utf8"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// Snapshot implements snapshot.Backend. All of it is read through the workspace
// as a root: a name leads nowhere out of it, whatever it links to.
func (e *local) Snapshot(ctx context.Context, _ *types.Step, taskUUID string, req snapshot.Request) (snapshot.Snapshot, error) {
	state, err := e.getWorkflowState(taskUUID)
	if err != nil {
		return nil, err
	}
	workspace, err := os.OpenRoot(state.workspaceDir)
	if err != nil {
		return nil, err
	}
	defer workspace.Close()
	return snapshot.Copy(ctx, req, func(_ context.Context, root snapshot.Root, visit snapshot.Visit) error {
		if root.FromBase {
			return snapshot.ErrOutside
		}
		return readRoot(workspace, root.Path, visit)
	})
}

func readRoot(workspace *os.Root, root string, visit snapshot.Visit) error {
	// a link on the way is told of, as is one in place of the root
	for i := 0; i <= len(root); i++ {
		if i < len(root) && root[i] != '/' {
			continue
		}
		if info, err := workspace.Lstat(root[:i]); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			_, err := visit(snapshot.Entry{Path: root[:i], Mode: info.Mode()})
			return err
		}
	}
	return fs.WalkDir(workspace.FS(), root, func(name string, entry fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			return nil // or gone since
		case err != nil:
			dir := snapshot.Entry{Path: name, Mode: fs.ModeDir, Err: withoutPath(err)}
			if !utf8.ValidString(name) {
				dir.Err = nil // of a name that is no text, it is not listed
			}
			if _, err := visit(dir); err != nil {
				return err
			}
			return fs.SkipDir
		case entry.IsDir():
			return nil
		}
		_, err = visit(snapshot.Entry{Path: name, Mode: entry.Type(), Open: func(e *snapshot.Entry) (io.Closer, error) {
			return openFile(workspace, name, e)
		}})
		return err
	})
}

// openFile opens a file that is wanted.
func openFile(workspace *os.Root, name string, e *snapshot.Entry) (io.Closer, error) {
	// a pipe put in its place meanwhile is not waited for
	f, err := workspace.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, withoutPath(err)
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = snapshot.ErrChanged
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	e.Mode, e.Size, e.Content = info.Mode(), info.Size(), f
	return f, nil
}

// withoutPath is the error without the path of the workspace on this machine.
func withoutPath(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err
	}
	return err
}
