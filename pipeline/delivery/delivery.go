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

// Package delivery puts the files a step has as input in its workspace before it
// starts.
package delivery

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// ErrOutside is a file a backend cannot put where it is to be.
var ErrOutside = errors.New("this backend puts no files out of the working directory")

// Backend is a backend that can put files in the workspace of a step.
type Backend interface {
	// StartStepWith is StartStep with the files put in the workspace before the
	// step starts, in place of those that are there. If it cannot put them all the
	// step does not start, and the error is a PlaceError.
	StartStepWith(ctx context.Context, step *backend_types.Step, taskUUID string, files []File) error
}

// File is a file to put in a workspace. Its content was checked: it is the one it
// is to have.
type File struct {
	// Path is with slashes, relative to the base of the workspace. It is one a
	// snapshot.CheckPath takes.
	Path string
	Mode fs.FileMode
	Size int64
	// Open reads the content. It may be called again.
	Open func() io.Reader
}

// PlaceError tells why files could not be put in a workspace.
type PlaceError struct{ Err error }

func (e *PlaceError) Error() string {
	return fmt.Sprintf("its files could not be put in the workspace: %s", e.Err)
}

func (e *PlaceError) Unwrap() error { return e.Err }

// WriteTar writes the files as an archive, to be unpacked in the base of the
// workspace. Directories are none of its entries: those that are there stay as
// they are. All files are as if made at once then, for make and the like.
func WriteTar(w io.Writer, files []File, made time.Time) error {
	archive := tar.NewWriter(w)
	for _, f := range files {
		if err := archive.WriteHeader(&tar.Header{
			Typeflag: tar.TypeReg, Name: f.Path, Mode: int64(f.Mode.Perm()), Size: f.Size, ModTime: made, Format: tar.FormatPAX,
		}); err != nil {
			return err
		}
		if _, err := io.Copy(archive, f.Open()); err != nil {
			return err
		}
	}
	return archive.Close()
}
