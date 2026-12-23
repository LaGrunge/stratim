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

package snapshot

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrOutside is that of a root the backend does not read, whatever is there.
var ErrOutside = errors.New("this backend keeps no files out of the working directory")

// Entry is something a backend found in a root.
type Entry struct {
	// Path is relative to what the path of the root is.
	Path string
	Mode fs.FileMode
	Size int64
	// Content has the Size bytes of a file.
	Content io.Reader
	// LinkTo is the path of another file, which has the content of this one.
	LinkTo string
}

// Visit is told of an entry. It answers whether the content of one with a
// LinkTo is still to be told, as the other file was not taken.
type Visit func(Entry) (again bool, err error)

// ReadRoot has a backend visit all there is in a root but directories. A
// symbolic link is not followed, not one on the way to the root either, which
// it visits instead. Nothing being there is no error. One of visit ends it.
type ReadRoot func(ctx context.Context, root Root, visit Visit) error

// Copy makes a snapshot of copies of the files.
func Copy(ctx context.Context, req Request, read ReadRoot) (Snapshot, error) {
	file, remove, err := req.Disk.create()
	if err != nil {
		return nil, fmt.Errorf("a file to copy them to: %w", err)
	}
	c := &copied{Request: req, file: file, remove: remove}
	var roots []Root
	for i, o := range req.Outputs {
		g := globsOf(o)
		c.wants = append(c.wants, g)
		c.results = append(c.results, &Result{Output: o})
		for _, root := range g.roots() {
			if !fs.ValidPath(root.Dir) || !fs.ValidPath(root.Path) {
				c.fail(i, "a path of it is not in the workspace")
			}
		}
		if c.results[i].Failed == "" {
			roots = append(roots, g.roots()...)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, req.Limits.Time)
	defer cancel()
	for _, root := range widest(roots) {
		c.taken = make(map[string]*File)
		err := read(ctx, root, func(e Entry) (bool, error) { return c.visit(ctx, root, e) })
		if ctx.Err() != nil {
			err = ctx.Err()
			if errors.Is(err, context.DeadlineExceeded) {
				err = fmt.Errorf("it took longer than %s", req.Limits.Time)
			}
		}
		if err == nil {
			continue
		}
		for i, g := range c.wants {
			if slices.ContainsFunc(g.roots(), root.has) {
				c.fail(i, fmt.Sprintf("its files could not be read: %s", err))
			}
		}
	}
	return c, nil
}

// copied is a snapshot in a file, one content after the other.
type copied struct {
	Request
	wants   []globs
	results []*Result

	file   *os.File
	remove func() error
	// end is where the next content goes; reserved is what the disk was asked
	// for.
	end, reserved int64
	// taken are the files of the root being read, by path.
	taken map[string]*File
	// what the outputs that did not fail have
	files, paths int
	bytes        int64
}

// Read implements Snapshot: all was read already.
func (c *copied) Read(context.Context) ([]*Result, error) { return c.results, nil }

// Close implements Snapshot.
func (c *copied) Close() error {
	err := errors.Join(c.file.Close(), c.remove())
	c.Disk.give(c.reserved)
	c.reserved = 0
	return err
}

// fail gives up on an output.
func (c *copied) fail(i int, reason string) {
	r := c.results[i]
	if r.Failed != "" {
		return
	}
	for _, f := range r.Files {
		c.files--
		c.paths -= len(f.Path)
		if f.refs--; f.refs == 0 {
			c.bytes -= f.Size
		}
	}
	r.Failed, r.Files = reason, nil
}

// visit is a Visit.
func (c *copied) visit(ctx context.Context, root Root, e Entry) (again bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	link := e.Mode&fs.ModeSymlink != 0
	here := root
	here.Path = e.Path
	var wanted []int
	for i, g := range c.wants {
		if c.results[i].Failed == "" && here.Dir == g.dir.Dir && here.FromBase == g.dir.FromBase &&
			// a link may be in place of a root, or on the way to it
			(g.match(e.Path) || link && slices.ContainsFunc(g.roots(), here.has)) {
			wanted = append(wanted, i)
		}
	}
	if len(wanted) == 0 {
		return false, nil
	}
	if link || !e.Mode.IsRegular() || !c.nameable(e.Path) {
		for _, i := range wanted {
			c.results[i].leave(e.Path, link)
		}
		return false, nil
	}

	f := &File{Path: e.Path, Mode: e.Mode.Perm(), Size: e.Size, from: c.file}
	if e.LinkTo != "" {
		target := c.taken[e.LinkTo]
		if target == nil {
			return true, nil
		}
		// its content counts once more: such files are few
		f.Size, f.SHA256, f.offset = target.Size, target.SHA256, target.offset
	}
	wanted = c.within(wanted, f)
	if len(wanted) == 0 {
		return false, nil
	}
	if e.LinkTo == "" {
		lack, err := c.copy(ctx, f, e.Content)
		if err != nil {
			return false, fmt.Errorf("%s: %w", e.Path, err)
		}
		if lack != "" {
			for _, i := range wanted {
				c.fail(i, lack)
			}
			return false, nil
		}
	}
	for _, i := range wanted {
		c.results[i].Files = append(c.results[i].Files, f)
		c.files++
		c.paths += len(f.Path)
	}
	f.refs = len(wanted)
	c.bytes += f.Size
	c.taken[f.Path] = f
	return false, nil
}

// leave counts what is not taken.
func (r *Result) leave(path string, link bool) {
	if !link {
		r.Others++
		return
	}
	if r.Links++; r.Links == 1 {
		r.FirstLink = strings.ToValidUTF8(path, "?")
	}
}

// nameable tells whether a server keeps a file with the path: it checks the
// same.
func (c *copied) nameable(p string) bool {
	return len(p) <= c.Limits.PathBytes && utf8.ValidString(p) && !strings.ContainsFunc(p, unicode.IsControl) &&
		!strings.Contains(p, `\`) && fs.ValidPath(p)
}

// within are the outputs that may have the file too: the others fail.
func (c *copied) within(wanted []int, f *File) []int {
	for n, i := range wanted {
		more := len(wanted) - n
		switch {
		case f.Size > c.Limits.FileBytes:
			c.fail(i, fmt.Sprintf("%s has %s, more than the %s a file may have", f.Path, Bytes(f.Size), Bytes(c.Limits.FileBytes)))
		case c.bytes+f.Size > c.Limits.StepBytes:
			c.fail(i, fmt.Sprintf("the step may keep %s at most, and %s was too much", Bytes(c.Limits.StepBytes), f.Path))
		case c.files+more > c.Limits.Files:
			c.fail(i, fmt.Sprintf("the step may keep %d files at most: pack them into one", c.Limits.Files))
		case c.paths+more*len(f.Path) > c.Limits.PathsBytes:
			c.fail(i, "the paths of its files are too long together: pack them into one")
		}
	}
	return slices.DeleteFunc(wanted, func(i int) bool { return c.results[i].Failed != "" })
}

// piece is how much is written before it is looked again for free space.
const piece = 64 << 20

// ErrChanged is a file that has less than it had when it was looked at.
var ErrChanged = errors.New("a file changed while it was read")

// copy adds the content of f to the file. It gives why there is no room for it,
// and an error if it could not be read.
func (c *copied) copy(ctx context.Context, f *File, content io.Reader) (lack string, err error) {
	if err := c.Disk.take(f.Size); err != nil {
		return err.Error(), nil
	}
	c.reserved += f.Size
	f.offset = c.end
	c.end += f.Size
	sum := sha256.New()
	to := &writer{w: io.MultiWriter(io.NewOffsetWriter(c.file, f.offset), sum)}
	for left := f.Size; left > 0; {
		n := min(left, piece)
		if err := c.Disk.left(n); err != nil {
			return err.Error(), nil
		}
		_, err := io.CopyN(to, content, n)
		switch {
		case to.err != nil:
			return fmt.Sprintf("the agent could not write them: %s", to.err), nil
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return "", ErrChanged
		case err != nil:
			return "", err
		case ctx.Err() != nil:
			return "", ctx.Err()
		}
		left -= n
	}
	f.SHA256 = sum.Sum(nil)
	return "", nil
}

// writer tells the errors of writing from those of reading.
type writer struct {
	w   io.Writer
	err error
}

func (w *writer) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.err = err
	return n, err
}
