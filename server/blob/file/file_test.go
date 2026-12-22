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

package file

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/blobtest"
)

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := New(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// files are the paths of all files and empty directories under dir.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var paths []string
	require.NoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if name != "." {
			paths = append(paths, filepath.ToSlash(name))
		}
		return err
	}))
	return paths
}

func TestStore(t *testing.T) {
	blobtest.Run(t, func(t *testing.T) blob.Store { return open(t, t.TempDir()) })
}

func TestNew(t *testing.T) {
	_, err := New("")
	assert.Error(t, err)

	parent := t.TempDir()
	taken := filepath.Join(parent, "file")
	require.NoError(t, os.WriteFile(taken, nil, 0o600))
	_, err = New(taken)
	assert.Error(t, err)

	dir := filepath.Join(parent, "a", "b")
	s := open(t, dir)
	_, err = s.Put(t.Context(), "x", strings.NewReader("1"), 1, blob.PutOptions{})
	require.NoError(t, err)
	// opened again it has them
	_, err = open(t, dir).Stat(t.Context(), "x")
	assert.NoError(t, err)
}

func TestObjectBesideItsDirectory(t *testing.T) {
	s := open(t, t.TempDir())
	keys := []string{"a", "a-b", "a/b", "a/b/c", "a0"}
	for _, key := range keys {
		_, err := s.Put(t.Context(), key, strings.NewReader(key), int64(len(key)), blob.PutOptions{})
		require.NoError(t, err)
	}
	page, err := s.List(t.Context(), "", "", 10)
	require.NoError(t, err)
	var got []string
	for _, object := range page.Objects {
		got = append(got, object.Key)
		assert.EqualValues(t, len(object.Key), object.Size)
	}
	assert.Equal(t, keys, got)
}

func TestDeleteLeavesNoDirectories(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	for _, key := range []string{"a/b/c", "a/d"} {
		_, err := s.Put(t.Context(), key, strings.NewReader("1"), 1, blob.PutOptions{})
		require.NoError(t, err)
	}
	require.NoError(t, s.Delete(t.Context(), "a/b/c"))
	assert.Equal(t, []string{"objects", "objects/a", "objects/a/d~", "tmp"}, files(t, dir))
	require.NoError(t, s.Delete(t.Context(), "a/d"))
	assert.Equal(t, []string{"objects", "tmp"}, files(t, dir))
}

// TestDirectoryGoesWhileNeeded has some put objects into a directory while
// others delete the last one in it.
func TestDirectoryGoesWhileNeeded(t *testing.T) {
	s := open(t, t.TempDir())
	var group errgroup.Group
	for i := range 4 {
		group.Go(func() error {
			key, tmp := fmt.Sprintf("shared/%d", i), fmt.Sprintf("%s/%d", tmpDir, i)
			for range 1000 {
				f, err := s.create(tmp)
				if err != nil {
					return err
				}
				// the part of a Put that is ordered, without its syncs
				if err := errors.Join(f.Close(), s.commit(tmp, objectPath(key), false), s.Delete(t.Context(), key)); err != nil {
					return err
				}
			}
			return nil
		})
	}
	assert.NoError(t, group.Wait())
}

func TestStaysWithinDirectory(t *testing.T) {
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret~"), []byte("x"), 0o600))
	dir := t.TempDir()
	s := open(t, dir)
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "objects", "link")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret~"), filepath.Join(dir, "objects", "secret~")))

	for _, key := range []string{"link/secret", "secret"} {
		_, _, err := s.Get(t.Context(), key, blob.Range{})
		assert.Error(t, err)
		_, err = s.Stat(t.Context(), key)
		assert.Error(t, err)
	}
	_, err := s.Put(t.Context(), "link/new", strings.NewReader("1"), 1, blob.PutOptions{})
	assert.Error(t, err)
	assert.Error(t, s.Delete(t.Context(), "link/secret"))
	assert.Equal(t, []string{"secret~"}, files(t, outside))
}

func TestListLeavesOutOtherFiles(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	_, err := s.Put(t.Context(), "b/c", strings.NewReader("1"), 1, blob.PutOptions{})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "objects", "a", "empty"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "objects", "LOST"), 0o700))
	for _, name := range []string{"a/README", "a/.x~", "LOST/x~", "x"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "objects", name), nil, 0o600))
	}
	page, err := s.List(t.Context(), "", "", 1)
	require.NoError(t, err)
	require.Len(t, page.Objects, 1)
	assert.Equal(t, "b/c", page.Objects[0].Key)
	assert.Empty(t, page.Next)
}

// fullFile has room for so many bytes.
type fullFile struct {
	*os.File
	room    int
	syncErr error
}

func (f *fullFile) Write(p []byte) (int, error) {
	if len(p) > f.room {
		n, _ := f.File.Write(p[:f.room])
		f.room = 0
		return n, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC}
	}
	f.room -= len(p)
	return f.File.Write(p)
}

func (f *fullFile) Sync() error { return errors.Join(f.syncErr, f.File.Sync()) }

func TestFullDisk(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	_, err := s.Put(t.Context(), "kept", strings.NewReader("before"), 6, blob.PutOptions{})
	require.NoError(t, err)
	before := files(t, dir)

	create := s.create
	for _, full := range []fullFile{
		{room: 0},
		{room: copyBuffer + 10},
		// told only once it is written out
		{room: 1 << 30, syncErr: syscall.ENOSPC},
	} {
		s.create = func(name string) (writeFile, error) {
			f, err := create(name)
			require.NoError(t, err)
			full.File, _ = f.(*os.File)
			return &full, nil
		}
		for _, key := range []string{"new", "kept"} {
			content := blobtest.Content(1, 3*copyBuffer)
			_, err = s.Put(t.Context(), key, bytes.NewReader(content), int64(len(content)), blob.PutOptions{})
			require.ErrorIs(t, err, blob.ErrTemporary)
			require.ErrorIs(t, err, syscall.ENOSPC)
		}
		assert.Equal(t, before, files(t, dir), "nothing is left of it")
	}
	s.create = create
	r, _, err := s.Get(t.Context(), "kept", blob.Range{})
	require.NoError(t, err)
	defer r.Close()
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, "before", string(got))
}

func TestNamesAreKept(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	all := []string{"objects/a/b", "objects/a", "objects"}
	var synced []string
	record := func(s *Store) {
		sync := s.syncDir
		s.syncDir = func(dir string) error { synced = append(synced, dir); return sync(dir) }
	}
	record(s)
	put := func(key string) error {
		synced = nil
		_, err := s.Put(t.Context(), key, strings.NewReader("1"), 1, blob.PutOptions{IfAbsent: true})
		return err
	}
	require.NoError(t, put("a/b/c"))
	assert.Equal(t, all, synced)
	require.NoError(t, put("a/b/d"))
	assert.Equal(t, all[:1], synced, "those above are known to be kept")
	require.ErrorIs(t, put("a/b/c"), blob.ErrExists)
	assert.Equal(t, all[:1], synced, "another writer may not have come to it")

	// directories made again
	require.NoError(t, errors.Join(s.Delete(t.Context(), "a/b/c"), s.Delete(t.Context(), "a/b/d")))
	require.NoError(t, put("a/b/c"))
	assert.Equal(t, all, synced)

	// directories that were there before this process
	s = open(t, dir)
	record(s)
	require.ErrorIs(t, put("a/b/c"), blob.ErrExists)
	assert.Equal(t, all, synced)

	// a sync that failed is done again
	s = open(t, dir)
	sync := s.syncDir
	s.syncDir = func(dir string) error {
		if dir == "objects" {
			return syscall.EIO
		}
		return sync(dir)
	}
	require.ErrorIs(t, put("a/b/e"), syscall.EIO)
	require.ErrorIs(t, put("a/b/e"), syscall.EIO)

	s.syncDir = func(string) error { return syscall.EIO }
	err := put("a/b/c")
	require.ErrorIs(t, err, syscall.EIO)
	require.NotErrorIs(t, err, blob.ErrExists)

	// also if it was written since the Put began
	s.syncDir = func(string) error { return nil }
	late := io.MultiReader(strings.NewReader("1"), readerFunc(func([]byte) (int, error) {
		require.NoError(t, put("a/late"))
		s.syncDir = func(string) error { return syscall.EIO }
		return 0, io.EOF
	}))
	_, err = s.Put(t.Context(), "a/late", late, blob.SizeUnknown, blob.PutOptions{IfAbsent: true})
	require.ErrorIs(t, err, syscall.EIO)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestNewLater(t *testing.T) {
	dir := t.TempDir()
	var limit syscall.Rlimit
	require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit))
	none := limit
	none.Cur = 0
	require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &none))
	_, err := New(dir)
	require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit))
	require.ErrorIs(t, err, syscall.EMFILE)
	require.ErrorIs(t, err, blob.ErrTemporary, "it may work later")

	assert.ErrorIs(t, temporary(&os.PathError{Op: "mkdir", Err: syscall.ENOSPC}), blob.ErrTemporary)
	assert.NotErrorIs(t, temporary(&os.PathError{Op: "mkdir", Err: syscall.EROFS}), blob.ErrTemporary)
}

// zeros is a content without an end.
type zeros struct{ n int64 }

func (z *zeros) Read(p []byte) (int, error) {
	clear(p)
	z.n += int64(len(p))
	return len(p), nil
}

// TestFullDiskForReal fills the disk of STRATIM_TEST_SMALL_DIR, which has
// to be a small one: the CI gives the /dev/shm of a container.
func TestFullDiskForReal(t *testing.T) {
	small := os.Getenv("STRATIM_TEST_SMALL_DIR")
	if small == "" {
		t.Skip("STRATIM_TEST_SMALL_DIR is not set")
	}
	var disk syscall.Statfs_t
	require.NoError(t, syscall.Statfs(small, &disk))
	require.Less(t, disk.Blocks*uint64(disk.Bsize), uint64(1<<30), "%s is not small", small) //nolint:gosec // a size
	// not of t: on that disk
	dir, err := os.MkdirTemp(small, "blob") //nolint:usetesting // see above
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := open(t, dir)

	content := new(zeros)
	_, err = s.Put(t.Context(), "a", content, blob.SizeUnknown, blob.PutOptions{})
	require.ErrorIs(t, err, blob.ErrTemporary)
	require.ErrorIs(t, err, syscall.ENOSPC)
	assert.Greater(t, content.n, int64(copyBuffer))
	assert.Equal(t, []string{"objects", "tmp"}, files(t, dir))
	_, err = s.Put(t.Context(), "a", bytes.NewReader(make([]byte, 1<<20)), 1<<20, blob.PutOptions{})
	assert.NoError(t, err, "the room is free again")
}

// killedDir tells the test binary to be the process TestKilled kills.
const killedDir = "STRATIM_TEST_KILLED_DIR"

func TestKilled(t *testing.T) {
	if dir := os.Getenv(killedDir); dir != "" {
		s, err := New(dir)
		require.NoError(t, err)
		_, err = s.Put(t.Context(), "a", io.MultiReader(bytes.NewReader(make([]byte, 4*copyBuffer)), os.Stdin), blob.SizeUnknown, blob.PutOptions{})
		t.Fatalf("not killed: %v", err)
	}

	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run", "^TestKilled$")
	cmd.Env = append(os.Environ(), killedDir+"="+dir)
	stdin, err := cmd.StdinPipe() // it waits for more of the object
	require.NoError(t, err)
	defer stdin.Close()
	require.NoError(t, cmd.Start())
	tmp := filepath.Join(dir, tmpDir)
	require.Eventually(t, func() bool {
		entries, err := os.ReadDir(tmp)
		if err != nil || len(entries) == 0 {
			return false
		}
		stat, err := entries[0].Info()
		return err == nil && stat.Size() == 4*copyBuffer
	}, 20*time.Second, 10*time.Millisecond)
	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()

	s := open(t, dir)
	_, err = s.Stat(t.Context(), "a")
	require.ErrorIs(t, err, blob.ErrNotFound)
	page, err := s.List(t.Context(), "", "", 10)
	require.NoError(t, err)
	assert.Empty(t, page.Objects)

	n, err := s.Sweep(t.Context(), time.Hour)
	require.NoError(t, err)
	assert.Zero(t, n, "it may be a write of another process")
	old := time.Now().Add(-2 * time.Hour)
	entries, err := os.ReadDir(tmp)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.NoError(t, os.Chtimes(filepath.Join(tmp, entries[0].Name()), old, old))
	n, err = s.Sweep(t.Context(), time.Hour)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{"objects", "tmp"}, files(t, dir))
}
