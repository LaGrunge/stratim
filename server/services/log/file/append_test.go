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
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
)

func entriesOf(from, n int) []*model.LogEntry {
	var entries []*model.LogEntry
	for i := from; i < from+n; i++ {
		entries = append(entries, &model.LogEntry{StepID: 1, Line: i, Data: []byte("a line of the log")})
	}
	return entries
}

func requireLines(t *testing.T, l logStore, n int) {
	t.Helper()
	got, err := l.LogFind(t.Context(), &model.Step{ID: 1})
	require.NoError(t, err)
	require.Len(t, got, n)
	for i, entry := range got {
		require.Equal(t, i, entry.Line)
	}
}

func newTestLogs(t *testing.T, dir string) logStore {
	t.Helper()
	s, err := NewLogStore(dir)
	require.NoError(t, err)
	l, ok := s.(logStore)
	require.True(t, ok)
	return l
}

// The disk is full within a record, or between two: the error is told, nothing
// of the entries is left, and they are written once they are sent again.
func TestLogAppendOnFullDisk(t *testing.T) {
	step := &model.Step{ID: 1}
	for _, room := range []int{0, 10, 200} {
		l := newTestLogs(t, t.TempDir())
		require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(0, 3)))
		l.write = func(f *os.File, data []byte) (int, error) {
			n, err := f.Write(data[:room])
			return n, errors.Join(err, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC})
		}
		err := l.LogAppend(t.Context(), step, entriesOf(3, 10))
		require.ErrorIs(t, err, syscall.ENOSPC)
		assert.True(t, transient.Is(err), "the agent sends them again")
		requireLines(t, l, 3)

		l.write = (*os.File).Write
		require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(3, 10)))
		requireLines(t, l, 13)
	}
}

// cutFile is a file whose end is cut off after its size was read.
type cutFile struct{ *bytes.Reader }

// A reader that saw a part of an append that was cut off then takes the end of
// the file for the end of the log.
func TestReadOfACutFile(t *testing.T) {
	log := []byte("{\"line\":0}\n{\"line\":1}\n")
	size := int64(len(log)) + 2*tailChunk
	file := cutFile{bytes.NewReader(log)}
	last, err := lastLine(file, size)
	require.NoError(t, err)
	assert.Equal(t, 1, last)
	last, err = lastLine(file, int64(len(log))+5)
	require.NoError(t, err)
	assert.Equal(t, 1, last)
	_, _, ok, err := recordAfter(file, size, size-1)
	require.NoError(t, err)
	assert.False(t, ok)
	off, err := firstRecordOf(file, size, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 11, off)
}

// A server that was killed within an append leaves a part of a record: what
// comes after it does not become a part of that one.
func TestLogAppendAfterATornRecord(t *testing.T) {
	step := &model.Step{ID: 1}
	for _, torn := range []string{`{"line":3,"da`, `{"line":3,"data":"` + string(make([]byte, 3*recordChunk))} {
		for _, whole := range []int{0, 3} {
			dir := t.TempDir()
			l := newTestLogs(t, dir)
			require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(0, whole)))
			f, err := os.OpenFile(filepath.Join(dir, "1.json"), os.O_APPEND|os.O_WRONLY, 0)
			require.NoError(t, err)
			_, err = f.WriteString(torn)
			require.NoError(t, errors.Join(err, f.Close()))
			require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(whole, 5)))
			requireLines(t, l, whole+5)
		}
	}
}

// TestLogAppendOnFullDiskForReal fills the disk of STRATIM_TEST_SMALL_DIR.
func TestLogAppendOnFullDiskForReal(t *testing.T) {
	small := os.Getenv("STRATIM_TEST_SMALL_DIR")
	if small == "" {
		t.Skip("STRATIM_TEST_SMALL_DIR is not set")
	}
	var disk syscall.Statfs_t
	require.NoError(t, syscall.Statfs(small, &disk))
	require.Less(t, disk.Blocks*uint64(disk.Bsize), uint64(1<<30), "%s is not small", small) //nolint:gosec // a size
	dir, err := os.MkdirTemp(small, "logs")                                                  //nolint:usetesting // on that disk
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	l := newTestLogs(t, dir)
	step := &model.Step{ID: 1}
	require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(0, 3)))

	filler, err := os.Create(filepath.Join(dir, "filler"))
	require.NoError(t, err)
	defer filler.Close()
	for err == nil {
		_, err = filler.Write(make([]byte, 1<<20))
	}
	require.ErrorIs(t, err, syscall.ENOSPC)
	err = l.LogAppend(t.Context(), step, entriesOf(3, 5000))
	require.ErrorIs(t, err, syscall.ENOSPC)
	requireLines(t, l, 3)
	require.NoError(t, filler.Truncate(0))
	require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(3, 5000)))
	requireLines(t, l, 5003)
}
