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
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

func TestLogErase(t *testing.T) {
	l := newTestLogs(t, t.TempDir())
	step := &model.Step{ID: 1}
	none := service_log.Kept{First: -1, Last: -1}
	kept, err := l.LogKept(t.Context(), step)
	require.NoError(t, err)
	assert.Equal(t, none, kept)
	require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(2, 3)))
	require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(9, 2)))
	kept, err = l.LogKept(t.Context(), step)
	require.NoError(t, err)
	assert.Equal(t, service_log.Kept{First: 2, Last: 10, Count: 5}, kept)

	for _, other := range []service_log.Kept{none, {First: 2, Last: 10, Count: 4}, {First: 1, Last: 10, Count: 5}, {First: 2, Last: 9, Count: 5}} {
		erased, err := l.LogErase(t.Context(), step, other)
		require.NoError(t, err)
		assert.False(t, erased, "%v", other)
	}
	erased, err := l.LogErase(t.Context(), step, kept)
	require.NoError(t, err)
	assert.True(t, erased)
	assert.NoFileExists(t, l.filePath(step))
}

// Two servers, as one still runs while the next one starts, have the same
// files: a line that one appends is not lost as the other erases the log.
func TestLogEraseWhileAnotherServerAppends(t *testing.T) {
	dir := t.TempDir()
	one, other := newTestLogs(t, dir), newTestLogs(t, dir)
	step := &model.Step{ID: 1}
	var done atomic.Bool
	var wg sync.WaitGroup
	var erasedLines atomic.Int64
	wg.Go(func() {
		for !done.Load() {
			kept, err := other.LogKept(t.Context(), step)
			if !assert.NoError(t, err) {
				return
			}
			if erased, err := other.LogErase(t.Context(), step, kept); assert.NoError(t, err) && erased {
				erasedLines.Add(int64(kept.Count))
			}
		}
	})
	total := 0
	for ; total < 4000 || erasedLines.Load() == 0 && total < 100_000; total++ {
		i := total
		if i%50 == 0 {
			time.Sleep(time.Millisecond) // the other one gets to erase what it read
		}
		require.NoError(t, one.LogAppend(t.Context(), step, entriesOf(i, 1)))
	}
	done.Store(true)
	wg.Wait()
	left, err := one.LogKept(t.Context(), step)
	require.NoError(t, err)
	assert.Positive(t, erasedLines.Load())
	assert.Equal(t, total, int(erasedLines.Load())+left.Count)
}

// Where files cannot be locked, lines are kept as ever, and no log is erased.
func TestNoLocks(t *testing.T) {
	for _, no := range []error{syscall.ENOLCK, syscall.EOPNOTSUPP, syscall.ENOSYS} {
		t.Run(no.Error(), func(t *testing.T) {
			l := newTestLogs(t, t.TempDir())
			l.lock = func(*os.File) error { return no }
			step := &model.Step{ID: 1}
			assert.True(t, l.CanErase(), "it is not known yet")
			require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(0, 3)))
			require.NoError(t, l.LogAppend(t.Context(), step, entriesOf(2, 3)))
			assert.False(t, l.CanErase())
			kept, err := l.LogKept(t.Context(), step)
			require.NoError(t, err)
			assert.Equal(t, service_log.Kept{First: 0, Last: 4, Count: 5}, kept)
			_, err = l.LogErase(t.Context(), step, kept)
			require.ErrorIs(t, err, errors.ErrUnsupported)
			assert.FileExists(t, l.filePath(step))
		})
	}
	l := newTestLogs(t, t.TempDir())
	l.lock = func(*os.File) error { return syscall.EIO }
	require.ErrorIs(t, l.LogAppend(t.Context(), &model.Step{ID: 1}, entriesOf(0, 3)), syscall.EIO)
}
