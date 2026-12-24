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

// Package snapshot takes the files steps leave in their workspace, for an
// agent to keep them as the steps' outputs.
package snapshot

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// Backend is a backend that can take the files of its steps. Of one that is
// not, no outputs are kept.
type Backend interface {
	// StopStep ends the processes of a step as DestroyStep does, which is
	// called after it, and leaves the files.
	StopStep(ctx context.Context, step *backend_types.Step, taskUUID string) error

	// Snapshot takes the files of a step that was stopped. The steps after it
	// start once it returned, and may change the workspace then. What it could
	// not take the snapshot tells, output by output. See Copy.
	Snapshot(ctx context.Context, step *backend_types.Step, taskUUID string, req Request) (Snapshot, error)
}

// Request is what to take.
type Request struct {
	Outputs []*backend_types.Output
	Limits  Limits
	// Disk is where to keep the files meanwhile.
	Disk *Disk
}

// Limits bound what is taken of a step.
type Limits struct {
	// StepBytes are those of all files, FileBytes those of one.
	StepBytes, FileBytes int64
	// Files are how many in all outputs, a file in two of them counts twice.
	Files int
	// PathBytes are those of the path of a file, PathsBytes of all of them.
	PathBytes, PathsBytes int
	// Time is how long it may take.
	Time time.Duration
}

// Snapshot are the files of a step as they were when it was taken.
type Snapshot interface {
	// Read gives what was taken for each of the outputs, in their order. It runs
	// beside the steps after, and only once.
	Read(ctx context.Context) ([]*Result, error)
	// Close frees the files, which are not read any more.
	Close() error
}

// Result is what was taken for an output.
type Result struct {
	Output *backend_types.Output
	Files  []*File
	// Failed tells why it cannot be kept, "" if it can: it has no files then.
	Failed string
	// Links are how many symbolic links were left out, and Others how many other
	// things: pipes, sockets, and files whose name a server does not take. The
	// first of each is told, as Text.
	Links, Others         int
	FirstLink, FirstOther string
}

// Size is that of all files.
func (r *Result) Size() int64 {
	var size int64
	for _, f := range r.Files {
		size += f.Size
	}
	return size
}

// File is a file of a snapshot.
type File struct {
	// Path is with slashes, relative to what the globs of its output are.
	Path   string
	Mode   fs.FileMode
	Size   int64
	SHA256 []byte

	from io.ReaderAt
	*content
}

// Open reads the content, until the snapshot is closed. It may be opened more
// than once at a time.
func (f *File) Open() *io.SectionReader { return io.NewSectionReader(f.from, f.offset, f.Size) }

// Text is text for a log or a message, whatever a name in it has: of one line,
// and valid UTF-8.
func Text(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

// DigestLine is that of a file in what the digest of an output is the SHA-256 of:
// the lines of all its files, in the order of their paths.
func DigestLine(sum string, size int64, mode fs.FileMode, path string) string {
	return fmt.Sprintf("%s %d %o %s\n", sum, size, uint32(mode.Perm()), path)
}

// CheckPath tells whether a server keeps a file with the path: a relative one,
// split by slashes, without "." or "..", of text that can be shown.
func CheckPath(p string) bool {
	return utf8.ValidString(p) && !strings.ContainsFunc(p, unicode.IsControl) && !strings.Contains(p, `\`) && p != "." && fs.ValidPath(p)
}

// Bytes is a number of bytes for people to read.
func Bytes(n int64) string {
	const unit = 1 << 10
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value, name := float64(n), ""
	for _, name = range []string{"KiB", "MiB", "GiB", "TiB"} {
		if value /= unit; value < unit {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", value, name)
}
