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
	"context"
	"sync"
	"testing"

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
	const total = 4000
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	erasedLines := 0
	wg.Go(func() {
		for ctx.Err() == nil {
			kept, err := other.LogKept(t.Context(), step)
			if !assert.NoError(t, err) {
				return
			}
			if erased, err := other.LogErase(t.Context(), step, kept); assert.NoError(t, err) && erased {
				erasedLines += kept.Count
			}
		}
	})
	for i := range total {
		require.NoError(t, one.LogAppend(t.Context(), step, entriesOf(i, 1)))
	}
	stop(nil)
	wg.Wait()
	left, err := one.LogKept(t.Context(), step)
	require.NoError(t, err)
	assert.Positive(t, erasedLines)
	assert.Equal(t, total, erasedLines+left.Count)
}
