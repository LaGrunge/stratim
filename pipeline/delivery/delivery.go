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
	"context"
	"fmt"
	"io"
	"io/fs"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// Backend is a backend that can give a step that names inputs a folder of its own for
// its workspace, with what was cloned and those files.
type Backend interface {
	// Folders tells why no step can have such a folder here, nil if they can. It may
	// try it, which takes a while. Only an UnableError is for good.
	Folders(ctx context.Context) error
	// StartStepWith is StartStep with the files put in the workspace before the
	// step starts, in place of those that are there. If it cannot put them all the
	// step does not start, and the error is a PlaceError. It calls placed between the
	// two.
	StartStepWith(ctx context.Context, step *backend_types.Step, taskUUID string, files []File, placed func()) error
}

// File is a file to put in a workspace. Its content was checked: it is the one it
// is to have.
type File struct {
	// Path is with slashes, relative to the base of the workspace. It is one a
	// snapshot.CheckPath takes.
	Path string
	// From is the input it is of, for people.
	From string
	Mode fs.FileMode
	Size int64
	// Sum is the SHA-256 of the content, "" if it is not known.
	Sum string
	// Open reads the content. It may be called again.
	Open func() io.Reader
}

// OtherPath is what to do about a place that cannot have a file.
const OtherPath = "give the input another `path`, or take away what is in the way"

// Refused tells why the file cannot be put in its place, and what to do about it.
func (f File) Refused(why, do string) error {
	of := ""
	if f.From != "" {
		of = " of " + f.From
	}
	return fmt.Errorf("%s%s: %s; %s", snapshot.Text(f.Path), of, why, do)
}

// UnableError is that of a backend that will not be able to.
type UnableError struct {
	// Why is for the users of the server: it tells nothing of the machine.
	Why string
	// Err is for the log of the agent, nil if there is no more to tell.
	Err error
}

func (e *UnableError) Error() string {
	if e.Err == nil {
		return e.Why
	}
	return e.Why + ": " + e.Err.Error()
}

func (e *UnableError) Unwrap() error { return e.Err }

type tellKey struct{}

// WithTell has what a backend tells of the folder of a step passed to tell, for the log
// of the step.
func WithTell(ctx context.Context, tell func(text string)) context.Context {
	return context.WithValue(ctx, tellKey{}, tell)
}

// Tell tells something of the folder of a step.
func Tell(ctx context.Context, text string) {
	if tell, ok := ctx.Value(tellKey{}).(func(string)); ok {
		tell(text)
	}
}

// PlaceError tells why files could not be put in a workspace.
type PlaceError struct{ Err error }

func (e *PlaceError) Error() string {
	return fmt.Sprintf("its files could not be put in the workspace: %s", e.Err)
}

func (e *PlaceError) Unwrap() error { return e.Err }
