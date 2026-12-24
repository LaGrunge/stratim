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
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// StartStepWith implements delivery.Backend.
func (e *local) StartStepWith(ctx context.Context, step *types.Step, taskUUID string, files []delivery.File, placed func()) error {
	state, err := e.getWorkflowState(taskUUID)
	if err != nil {
		return err
	}
	if err := place(ctx, state.workspaceDir, step, files); err != nil {
		return &delivery.PlaceError{Err: withoutPath(err)}
	}
	placed()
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
				return f.Refused("the local backend puts no files out of the working directory", "give the input a `path` in it")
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
			return f.Refused("it could not be written: "+withoutPath(err).Error(), "look at the disk of the agent")
		}
	}
	// what is in the way is found before the first is in its place
	for i, name := range names {
		in, why := follow(workspace, dir, path.Dir(name))
		if why != "" {
			return files[i].Refused(why, delivery.OtherPath)
		}
		if err := workspace.MkdirAll(in, 0o755); err != nil {
			return files[i].Refused("its directory could not be made: "+withoutPath(err).Error(), "look at the disk of the agent")
		}
		names[i] = path.Join(in, path.Base(name))
		if info, err := workspace.Lstat(names[i]); err == nil && info.IsDir() {
			return files[i].Refused("a directory is there", delivery.OtherPath)
		}
	}
	for i, name := range names {
		if err := workspace.Rename(path.Join(staged, strconv.Itoa(i)), name); err != nil {
			return files[i].Refused("it could not be put there: "+withoutPath(err).Error(), delivery.OtherPath)
		}
	}
	return nil
}

// follow gives a directory of the workspace without the links on the way, or why
// there can be none: a link has to stay in it, relative or not.
func follow(workspace *os.Root, dir, name string) (at, why string) {
	const most = 40 // links, as the system
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	at = "."
	links := 0
	for left := strings.Split(name, "/"); len(left) > 0; {
		next := left[0]
		left = left[1:]
		switch next {
		case ".", "":
			continue
		case "..":
			if at == "." {
				return "", "a directory on the way is a link out of the workspace"
			}
			at = path.Dir(at)
			continue
		}
		next = path.Join(at, next)
		info, err := workspace.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist) || err == nil && info.IsDir():
			at = next
		case err != nil:
			return "", withoutPath(err).Error()
		case info.Mode()&fs.ModeSymlink == 0:
			return "", snapshot.Text(next) + " is a file, and has to be a directory"
		default:
			target, err := workspace.Readlink(next)
			if links++; err != nil || links > most {
				return "", snapshot.Text(next) + " is a link that leads nowhere"
			}
			if filepath.IsAbs(target) {
				if target, err = filepath.Rel(dir, target); err != nil {
					return "", snapshot.Text(next) + " is a link out of the workspace"
				}
				at = "."
			}
			left = append(strings.Split(filepath.ToSlash(target), "/"), left...)
		}
	}
	return at, ""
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
