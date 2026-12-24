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
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
)

// StartStepWith implements delivery.Backend.
func (e *local) StartStepWith(ctx context.Context, step *types.Step, taskUUID string, files []delivery.File) error {
	state, err := e.getWorkflowState(taskUUID)
	if err != nil {
		return err
	}
	if err := place(ctx, state.workspaceDir, step, files); err != nil {
		return &delivery.PlaceError{Err: withoutPath(err)}
	}
	return e.StartStep(ctx, step, taskUUID)
}

// place puts the files in the workspace, which is the working directory. They are
// written beside it all first, so that a disk that is full leaves none of them. A
// name leads nowhere out of it, whatever it links to.
func place(ctx context.Context, dir string, step *types.Step, files []delivery.File) (err error) {
	workspace, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer workspace.Close()
	names := make([]string, len(files))
	for i, f := range files {
		in := f.Path
		if workDir := workDirOf(step); workDir != "." {
			var inside bool
			if in, inside = strings.CutPrefix(f.Path, workDir+"/"); !inside {
				return delivery.ErrOutside
			}
		}
		names[i] = in
	}

	staged := ".stratim-inputs-" + strings.ToLower(rand.Text())
	if err := workspace.Mkdir(staged, 0o700); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, workspace.RemoveAll(staged)) }()
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeStaged(workspace, path.Join(staged, strconv.Itoa(i)), f); err != nil {
			return err
		}
	}
	// what is in the way is found before the first is in its place
	for _, name := range names {
		if err := workspace.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		if info, err := workspace.Lstat(name); err == nil && info.IsDir() {
			return fmt.Errorf("%s is a directory", name)
		}
	}
	for i, name := range names {
		if err := workspace.Rename(path.Join(staged, strconv.Itoa(i)), name); err != nil {
			return err
		}
	}
	return nil
}

// workDirOf is the working directory of the workflow, relative to the base of the
// workspace.
func workDirOf(step *types.Step) string {
	for _, in := range step.Inputs {
		return path.Clean(in.Dir)
	}
	return "."
}

func writeStaged(workspace *os.Root, name string, f delivery.File) error {
	to, err := workspace.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, f.Open())
	// not with the file: the umask would take of it
	return errors.Join(err, to.Chmod(f.Mode.Perm()), to.Close())
}
