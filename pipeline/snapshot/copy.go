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
)

// ErrOutside is that of a root the backend does not read, whatever is there.
var ErrOutside = errors.New("this backend keeps no files out of the working directory")

// errDone ends a root none of whose outputs can be kept any more.
var errDone = errors.New("no output is left to read for")

// Entry is something a backend found in a root.
type Entry struct {
	// Path is relative to what the path of the root is.
	Path string
	Mode fs.FileMode
	Size int64
	// Content has the Size bytes of a file.
	Content io.Reader
	// Open is there instead for a file that is opened only if an output wants
	// it: it sets the Mode, the Size and the Content, and gives what closes it.
	Open func(*Entry) (io.Closer, error)
	// Err tells why a directory could not be read.
	Err error
	// LinkTo is the path of another file, which has the content of this one.
	LinkTo string
}

// Visit is told of an entry. It answers whether the content of one with a
// LinkTo is still to be told, as the other file was not taken.
type Visit func(Entry) (again bool, err error)

// ReadRoot has a backend visit all there is in a root but directories, of which
// it visits those it cannot look into. A
// symbolic link is not followed, not one on the way to the root either, which
// it visits instead. Nothing being there is no error. One of visit ends it.
type ReadRoot func(ctx context.Context, root Root, visit Visit) error

// Copy makes a snapshot of copies of the files.
func Copy(ctx context.Context, req Request, read ReadRoot) (Snapshot, error) {
	if req.Disk.refused != nil {
		return nil, req.Disk.refused
	}
	file, remove, err := req.Disk.create()
	if err != nil {
		return nil, fmt.Errorf("a file to copy them to: %w", err)
	}
	c := &copied{Request: req, file: file, remove: remove, contents: make(map[string]*content), sizes: make(map[int64]int)}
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
		if c.done(root) {
			continue
		}
		c.taken = make(map[string]*File)
		err := read(ctx, root, func(e Entry) (bool, error) {
			failed := c.failed
			again, err := c.visit(ctx, root, e)
			if err == nil && c.failed > failed && c.done(root) {
				err = errDone
			}
			return again, err
		})
		if errors.Is(err, errDone) {
			continue
		}
		if ctx.Err() != nil {
			err = context.Cause(ctx)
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
	// contents are those that files of outputs have, by their hash, sizes how
	// many of them there are of a size.
	contents map[string]*content
	sizes    map[int64]int
	// failed are how many outputs did.
	failed int
	// taken are the files of the root being read, by path.
	taken map[string]*File
	// what the outputs that did not fail have
	files, paths int
	bytes        int64
}

// content is what files have, once in the file of the snapshot whatever they
// are in: it counts once for the limits too.
type content struct {
	offset, size int64
	sum          []byte
	// refs are the files of the outputs that have it.
	refs int
}

// done tells whether no output that the root is read for is left.
func (c *copied) done(root Root) bool {
	for i, g := range c.wants {
		if c.results[i].Failed == "" && slices.ContainsFunc(g.roots(), root.has) {
			return false
		}
	}
	return true
}

// Read implements Snapshot: all was read already.
func (c *copied) Read(context.Context) ([]*Result, error) { return c.results, nil }

// Close implements Snapshot.
func (c *copied) Close() error {
	err := errors.Join(c.file.Close(), c.remove())
	c.Disk.give(c.reserved, c.file, 1)
	c.reserved = 0
	return err
}

// fail gives up on an output.
func (c *copied) fail(i int, reason string) {
	r := c.results[i]
	if r.Failed != "" {
		return
	}
	c.failed++
	for _, f := range r.Files {
		c.files--
		c.paths -= len(f.Path)
		if f.refs--; f.refs == 0 {
			c.bytes -= f.Size
			c.sizes[f.Size]--
			delete(c.contents, string(f.sum))
			c.free(f.content)
		}
	}
	r.Failed, r.Files = Text(reason), nil
}

// free gives the room of a content back, where that can be.
func (c *copied) free(of *content) {
	switch {
	case of.size == 0:
		return
	case of.offset+of.size == c.end:
		if c.file.Truncate(of.offset) != nil {
			return
		}
		c.end = of.offset
	case punch(c.file, of.offset, of.size) != nil:
		return
	}
	c.reserved -= of.size
	c.Disk.give(of.size, c.file, 1)
}

// visit is a Visit.
func (c *copied) visit(ctx context.Context, root Root, e Entry) (again bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if e.Mode.IsDir() {
		c.unread(root, e)
		return false, nil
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
	if link || !e.Mode.IsRegular() || len(e.Path) > c.Limits.PathBytes || !CheckPath(e.Path) {
		for _, i := range wanted {
			c.results[i].leave(e.Path, link)
		}
		return false, nil
	}

	if e.Open != nil {
		closer, err := e.Open(&e)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil // gone since
		} else if err != nil {
			c.failAll(wanted, fmt.Sprintf("%s could not be read: %s", e.Path, err))
			return false, nil
		}
		defer closer.Close()
	}

	f := &File{Path: e.Path, Mode: e.Mode.Perm(), Size: e.Size, from: c.file, content: new(content)}
	if e.LinkTo != "" {
		target := c.taken[e.LinkTo]
		if target == nil || target.refs == 0 {
			return true, nil
		}
		f.Size, f.content = target.Size, target.content
	}
	if wanted = c.within(wanted, f); len(wanted) == 0 {
		return false, nil
	}
	if f.refs == 0 {
		if e.LinkTo != "" {
			return true, nil // it went with an output that failed just now
		}
		lack, err := c.copy(ctx, f, e.Content)
		if err != nil {
			return false, fmt.Errorf("%s: %w", e.Path, err)
		}
		if lack != "" {
			c.failAll(wanted, lack)
			return false, nil
		}
	}
	f.SHA256 = f.sum
	f.refs += len(wanted)
	for _, i := range wanted {
		c.results[i].Files = append(c.results[i].Files, f)
		c.files++
		c.paths += len(f.Path)
	}
	c.taken[f.Path] = f
	return false, nil
}

func (c *copied) failAll(outputs []int, reason string) {
	for _, i := range outputs {
		c.fail(i, reason)
	}
}

// unread has the outputs fail that may have files in a directory that could not
// be read. One of a name no file is kept with is only left out.
func (c *copied) unread(root Root, e Entry) {
	for i, g := range c.wants {
		if c.results[i].Failed != "" || root.Dir != g.dir.Dir || root.FromBase != g.dir.FromBase || !g.reach(e.Path) {
			continue
		}
		if e.Err == nil {
			c.results[i].leave(e.Path, false)
		} else {
			c.fail(i, fmt.Sprintf("%s could not be read: %s", e.Path, e.Err))
		}
	}
}

// leave counts what is not taken.
func (r *Result) leave(path string, link bool) {
	count, first := &r.Others, &r.FirstOther
	if link {
		count, first = &r.Links, &r.FirstLink
	}
	if *count++; *count == 1 {
		*first = Text(path)
	}
}

// within are the outputs that may have the file too: the others fail.
func (c *copied) within(wanted []int, f *File) []int {
	for n, i := range wanted {
		more := len(wanted) - n
		switch {
		case f.Size > c.Limits.FileBytes:
			c.fail(i, fmt.Sprintf("%s has %s, more than the %s a file may have", f.Path, Bytes(f.Size), Bytes(c.Limits.FileBytes)))
		// with one of the size there it may be the same: copy tells
		case f.refs == 0 && c.sizes[f.Size] == 0 && c.bytes+f.Size > c.Limits.StepBytes:
			c.fail(i, c.tooMuch(f))
		case c.files+more > c.Limits.Files:
			c.fail(i, fmt.Sprintf("the step may keep %d files at most: pack them into one", c.Limits.Files))
		case c.paths+more*len(f.Path) > c.Limits.PathsBytes:
			c.fail(i, "the paths of its files are too long together: pack them into one")
		}
	}
	return slices.DeleteFunc(wanted, func(i int) bool { return c.results[i].Failed != "" })
}

func (c *copied) tooMuch(f *File) string {
	return fmt.Sprintf("the step may keep %s at most, and %s was too much", Bytes(c.Limits.StepBytes), f.Path)
}

// piece is how much is written before it is looked again for free space.
const piece = 64 << 20

// ErrChanged is a file that has less than it had when it was looked at.
var ErrChanged = errors.New("a file changed while it was read")

// copy adds the content of f to the file, or finds it there. It gives why there
// is no room for it, and an error if it could not be read.
func (c *copied) copy(ctx context.Context, f *File, from io.Reader) (lack string, err error) {
	if err := c.Disk.take(f.Size, c.file, 1); err != nil {
		return err.Error(), nil
	}
	c.reserved += f.Size
	f.content = &content{offset: c.end, size: f.Size}
	c.end += f.Size
	added := f.content
	defer func() {
		if f.content != added || lack != "" || err != nil {
			c.free(added)
		}
	}()
	sum := sha256.New()
	to := &writer{w: io.MultiWriter(io.NewOffsetWriter(c.file, f.offset), sum)}
	for left := f.Size; left > 0; {
		n := min(left, piece)
		if err := c.Disk.left(0); err != nil { // the file is reserved
			return err.Error(), nil
		}
		_, err := io.CopyN(to, from, n)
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
	added.sum = sum.Sum(nil)
	if same := c.contents[string(added.sum)]; same != nil {
		f.content = same
		return "", nil
	}
	if c.bytes+f.Size > c.Limits.StepBytes {
		return c.tooMuch(f), nil
	}
	c.contents[string(added.sum)] = added
	c.sizes[f.Size]++
	c.bytes += f.Size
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
