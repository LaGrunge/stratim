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

// Package file keeps blobs as files of a directory.
package file

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
)

const (
	// Has the objects, each a file at its key with objectSuffix.
	objectsDir = "objects"
	// Has the writes that did not end.
	tmpDir = "tmp"
	// Tells the file of the object a from the directory of the
	// object a/b. No key has it.
	objectSuffix = "~"

	dirMode  = 0o700
	fileMode = 0o600
	// How much of an object is in memory while it is written.
	copyBuffer = 256 << 10
	// How many directories are remembered as kept.
	maxKept = 100_000
)

// Store is a blob.Store in a directory. A write goes to a file of tmp, which
// is synced and then linked or renamed to its name.
type Store struct {
	// root keeps every path within the directory, whatever links are in it.
	root *os.Root
	// tree orders what changes the directories: a Delete removes those it
	// leaves empty, a Put needs those of its key.
	tree sync.Mutex
	// kept are directories whose names are known to stay through a crash,
	// under tree: that one is there does not tell it.
	kept map[string]struct{}
	// buffers are those the writes copy with.
	buffers sync.Pool
	// create opens the file of a write; a variable for tests.
	create func(name string) (writeFile, error)
	// syncDir has the names in a directory kept through a crash; a variable
	// for tests.
	syncDir func(dir string) error
}

// writeFile is the part of os.File a write needs.
type writeFile interface {
	io.WriteCloser
	Sync() error
}

// New opens the store in the directory dir, made if there is none.
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("the directory of the file blob store is not set")
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, temporary(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, temporary(err)
	}
	for _, sub := range []string{objectsDir, tmpDir} {
		if err := root.Mkdir(sub, dirMode); err != nil && !errors.Is(err, fs.ErrExist) {
			root.Close()
			return nil, temporary(err)
		}
	}
	s := &Store{root: root, kept: make(map[string]struct{}), buffers: sync.Pool{New: func() any { return new([copyBuffer]byte) }}}
	s.create = func(name string) (writeFile, error) {
		return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	}
	s.syncDir = func(dir string) error {
		if runtime.GOOS == "windows" {
			return nil // it cannot, and journals them
		}
		d, err := root.Open(dir)
		if err != nil {
			return err
		}
		return errors.Join(d.Sync(), d.Close())
	}
	if err := s.syncDir("."); err != nil {
		root.Close()
		return nil, temporary(err)
	}
	return s, nil
}

// Close closes the directory.
func (s *Store) Close() error { return s.root.Close() }

// objectPath is where the object with the key is.
func objectPath(key string) string { return objectsDir + "/" + key + objectSuffix }

// temporary has an error that may pass be a blob.ErrTemporary.
func temporary(err error) error {
	for _, passes := range []error{syscall.ENOSPC, syscall.EDQUOT, syscall.EMFILE, syscall.ENFILE, syscall.EAGAIN} {
		if errors.Is(err, passes) {
			return fmt.Errorf("%w: %w", blob.ErrTemporary, err)
		}
	}
	return err
}

// fail names what failed, and is one of the errors of blob if it is that.
func fail(what, key string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s %s: %w", what, key, blob.ErrNotFound)
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%s %s: %w", what, key, blob.ErrExists)
	}
	return fmt.Errorf("%s %s: %w", what, key, temporary(err))
}

// failWrite is fail for a write: of what is missing none is the object, but
// what was swept as too old, or a directory another process removed.
func failWrite(key string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("write %s: %w: %w", key, blob.ErrTemporary, err)
	}
	return fail("write", key, err)
}

// Put implements blob.Store.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) (blob.Written, error) {
	if err := blob.CheckPut(key, size, opts); err != nil {
		return blob.Written{}, err
	}
	if opts.IfAbsent {
		// known before the content is read; the link below decides
		if _, err := s.root.Lstat(objectPath(key)); err == nil {
			return blob.Written{}, s.exists(key)
		}
	}

	src := blob.NewSource(ctx, r, size, opts)
	tmp := tmpDir + "/" + rand.Text()
	defer func() { _ = s.root.Remove(tmp) }() // gone already if it was renamed
	if err := s.write(tmp, key, src); err != nil {
		return blob.Written{}, err
	}
	if err := ctx.Err(); err != nil {
		return blob.Written{}, err
	}
	if err := s.commit(tmp, objectPath(key), opts.IfAbsent); errors.Is(err, fs.ErrExist) {
		return blob.Written{}, s.exists(key)
	} else if err != nil {
		return blob.Written{}, failWrite(key, err)
	}
	if err := s.syncPath(key); err != nil {
		return blob.Written{}, err
	}
	return src.Written(), nil
}

// exists is the ErrExists of a write. Who gets it may refer to the object,
// so it has to stay, also if its own writer did not come to that yet.
func (s *Store) exists(key string) error {
	if err := s.syncPath(key); err != nil {
		return err
	}
	return fmt.Errorf("write %s: %w", key, blob.ErrExists)
}

// syncPath has the name of an object, and those of the directories it is in,
// kept through a crash.
func (s *Store) syncPath(key string) error {
	dir := path.Dir(objectPath(key))
	// one that is gone was removed with the object: written and then deleted
	if err := s.syncDir(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return failWrite(key, err)
	}
	s.tree.Lock()
	defer s.tree.Unlock()
	var synced []string
	for ; dir != objectsDir; dir = path.Dir(dir) {
		if _, ok := s.kept[dir]; ok {
			break // and so are those it is in
		}
		if _, err := s.root.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err := s.syncDir(path.Dir(dir)); err != nil {
			return failWrite(key, err)
		}
		synced = append(synced, dir)
	}
	if len(s.kept) > maxKept {
		clear(s.kept)
	}
	for _, dir := range synced {
		s.kept[dir] = struct{}{}
	}
	return nil
}

// write writes src to the new file tmp, down to the disk.
func (s *Store) write(tmp, key string, src *blob.Source) error {
	f, err := s.create(tmp)
	if err != nil {
		return failWrite(key, err)
	}
	buf, _ := s.buffers.Get().(*[copyBuffer]byte)
	defer s.buffers.Put(buf)
	for done := false; !done; {
		var n int
		if n, done, err = src.Fill(buf[:]); err != nil {
			f.Close()
			return fmt.Errorf("write %s: %w", key, err)
		}
		if _, err := f.Write(buf[:n]); err != nil {
			f.Close()
			return failWrite(key, err)
		}
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return failWrite(key, err)
	}
	return nil
}

// commit gives the file tmp its name.
func (s *Store) commit(tmp, name string, ifAbsent bool) error {
	s.tree.Lock()
	defer s.tree.Unlock()
	if err := s.root.MkdirAll(path.Dir(name), dirMode); err != nil {
		return err
	}
	if ifAbsent {
		return s.root.Link(tmp, name)
	}
	return s.root.Rename(tmp, name)
}

// open opens the file of an object.
func (s *Store) open(key string) (*os.File, blob.Info, error) {
	f, err := s.root.Open(objectPath(key))
	if err != nil {
		return nil, blob.Info{}, err
	}
	stat, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, blob.Info{}, err
	}
	return f, infoOf(key, stat), nil
}

func infoOf(key string, stat fs.FileInfo) blob.Info {
	return blob.Info{Key: key, Size: stat.Size(), ModTime: stat.ModTime()}
}

// Get implements blob.Store.
func (s *Store) Get(ctx context.Context, key string, rng blob.Range) (io.ReadCloser, blob.Info, error) {
	if err := blob.CheckGet(key, rng); err != nil {
		return nil, blob.Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, blob.Info{}, err
	}
	f, info, err := s.open(key)
	if err != nil {
		return nil, blob.Info{}, fail("read", key, err)
	}
	if rng.Offset > 0 && rng.Offset >= info.Size {
		f.Close()
		return nil, blob.Info{}, fmt.Errorf("read %s from %d of %d: %w", key, rng.Offset, info.Size, blob.ErrRange)
	}
	length := info.Size - rng.Offset
	if rng.Length > 0 {
		length = min(length, rng.Length)
	}
	return &reader{ctx: ctx, f: f, r: io.NewSectionReader(f, rng.Offset, length)}, info, nil
}

// reader reads a part of a file until its context is done.
type reader struct {
	ctx context.Context //nolint:containedctx // of the one Get it is made for
	f   *os.File
	r   io.Reader
}

func (r *reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (r *reader) Close() error { return r.f.Close() }

// Stat implements blob.Store.
func (s *Store) Stat(ctx context.Context, key string) (blob.Info, error) {
	if err := cmp.Or(blob.CheckKey(key), ctx.Err()); err != nil {
		return blob.Info{}, err
	}
	stat, err := s.root.Stat(objectPath(key))
	if err != nil {
		return blob.Info{}, fail("stat", key, err)
	}
	return infoOf(key, stat), nil
}

// Delete implements blob.Store. The directories it leaves empty go too. A
// crash may bring the object back.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := cmp.Or(blob.CheckKey(key), ctx.Err()); err != nil {
		return err
	}
	s.tree.Lock()
	defer s.tree.Unlock()
	name := objectPath(key)
	if err := s.root.Remove(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fail("delete", key, err)
	}
	for dir := path.Dir(name); dir != objectsDir; dir = path.Dir(dir) {
		if s.root.Remove(dir) != nil {
			break // not empty
		}
		delete(s.kept, dir)
	}
	return nil
}

// List implements blob.Store. It reads the directories the page is in, not
// those before it.
func (s *Store) List(ctx context.Context, prefix, after string, limit int) (blob.Page, error) {
	if err := blob.CheckList(prefix, limit); err != nil {
		return blob.Page{}, err
	}
	l := &lister{store: s, prefix: prefix, after: after, limit: limit}
	if err := l.dir(ctx, prefix[:strings.LastIndexByte(prefix, '/')+1]); err != nil {
		return blob.Page{}, err
	}
	return l.page, nil
}

type lister struct {
	store         *Store
	prefix, after string
	limit         int
	page          blob.Page
}

// dir lists what is in a directory, "" or one with a slash at its end, until
// the page is full and there is more.
func (l *lister) dir(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	names, err := l.store.readDir(path.Join(objectsDir, dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // none yet, or removed meanwhile
	}
	if err != nil {
		return fail("list", dir, err)
	}
	for _, name := range names {
		name = dir + name
		if strings.HasSuffix(name, "/") {
			before := name < l.after && !strings.HasPrefix(l.after, name)
			if before || !strings.HasPrefix(name, l.prefix) {
				continue
			}
			if err := l.dir(ctx, name); err != nil {
				return err
			}
			if l.page.Next != "" {
				return nil
			}
			continue
		}
		if name <= l.after || !strings.HasPrefix(name, l.prefix) || blob.CheckKey(name) != nil {
			continue
		}
		stat, err := l.store.root.Lstat(objectPath(name))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted meanwhile
		}
		if err != nil {
			return fail("list", name, err)
		}
		if len(l.page.Objects) == l.limit {
			l.page.Next = l.page.Objects[l.limit-1].Key
			return nil
		}
		l.page.Objects = append(l.page.Objects, infoOf(name, stat))
	}
	return nil
}

// readDir gives what a directory has, in the order of the keys: the last
// part of the key of an object, that of a directory with a slash.
func (s *Store) readDir(dir string) ([]string, error) {
	d, err := s.root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name()+"/")
		} else if name, ok := strings.CutSuffix(entry.Name(), objectSuffix); ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// SignGet implements blob.Store: a file has no link.
func (s *Store) SignGet(_ context.Context, key string, opts blob.SignGetOptions) (blob.SignedURL, error) {
	return blob.SignedURL{}, cmp.Or(blob.CheckSign(key, opts.Expires), blob.ErrUnsupported)
}

// SignPut implements blob.Store: a file has no link.
func (s *Store) SignPut(_ context.Context, key string, opts blob.SignPutOptions) (blob.SignedURL, error) {
	return blob.SignedURL{}, cmp.Or(blob.CheckSignPut(key, opts), blob.ErrUnsupported)
}

// Sweep implements blob.Store: the files of tmp nothing was written to since.
func (s *Store) Sweep(ctx context.Context, olderThan time.Duration) (int, error) {
	d, err := s.root.Open(tmpDir)
	if err != nil {
		return 0, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return 0, err
	}
	before := time.Now().Add(-olderThan)
	n := 0
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		stat, err := entry.Info()
		if err != nil || stat.ModTime().After(before) {
			continue // ended meanwhile, or not old
		}
		if err := s.root.Remove(tmpDir + "/" + entry.Name()); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return n, err
		}
		n++
	}
	return n, nil
}
