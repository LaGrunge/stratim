// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package logging

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestLogging(t *testing.T) {
	var (
		wg sync.WaitGroup

		testStepID = int64(123)
		testEntry  = &model.LogEntry{
			Data: []byte("test"),
		}
	)

	ctx, cancel := context.WithCancelCause(
		t.Context(),
	)

	receiver := make(LogChan, 10)
	defer close(receiver)

	go func() {
		for range receiver {
			wg.Done()
		}
	}()

	logger := New()
	assert.NoError(t, logger.Open(ctx, testStepID))
	go func() {
		assert.NoError(t, logger.Tail(ctx, testStepID, receiver))
	}()
	go func() {
		assert.NoError(t, logger.Tail(ctx, testStepID, receiver))
	}()

	<-time.After(500 * time.Millisecond)

	wg.Add(4)
	go func() {
		assert.NoError(t, logger.Write(ctx, testStepID, []*model.LogEntry{testEntry}))
		assert.NoError(t, logger.Write(ctx, testStepID, []*model.LogEntry{{Line: testEntry.Line + 1, Data: testEntry.Data}}))
	}()

	wg.Wait()

	wg.Add(1)
	go func() {
		assert.NoError(t, logger.Tail(ctx, testStepID, receiver))
	}()

	<-time.After(500 * time.Millisecond)

	wg.Wait()
	cancel(nil)
}

// A step killed before it ran never opened a stream.
func TestCloseUnopenedStreamReturnsErrNotFound(t *testing.T) {
	t.Parallel()

	err := New().Close(t.Context(), int64(123))

	assert.ErrorIs(t, err, ErrNotFound)
}

func TestCloseOpenStreamSucceeds(t *testing.T) {
	t.Parallel()

	stepID := int64(456)
	logger := New()
	assert.NoError(t, logger.Open(t.Context(), stepID))

	assert.NoError(t, logger.Close(t.Context(), stepID))

	// Closing again finds the stream already retired.
	assert.ErrorIs(t, logger.Close(t.Context(), stepID), ErrNotFound)
}

// The end of a workflow told twice closes the logs of its steps twice, maybe at once.
func TestCloseAtOnce(t *testing.T) {
	logger := New()
	for step := range int64(2000) {
		require.NoError(t, logger.Open(t.Context(), step))
		var closed atomic.Int32
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				if logger.Close(t.Context(), step) == nil {
					closed.Add(1)
				}
			})
		}
		wg.Wait()
		assert.EqualValues(t, 1, closed.Load())
	}
}

func TestTailUnopenedStreamReturnsErrNotFound(t *testing.T) {
	t.Parallel()

	receiver := make(LogChan, 1)
	err := New().Tail(t.Context(), int64(789), receiver)

	assert.ErrorIs(t, err, ErrNotFound)
}

// Who follows the log of a step that runs again gets the lines of one attempt
// or the other as they come, and none of the one before once the next began.
func TestLogStartsOverWithAttempt(t *testing.T) {
	logger := New()
	require.NoError(t, logger.Open(t.Context(), 1))
	write := func(attempt int, data string) {
		require.NoError(t, logger.Write(t.Context(), 1, []*model.LogEntry{{StepID: 1, Attempt: attempt, Data: []byte(data)}}))
	}
	write(1, "first")
	write(2, "second")
	write(1, "late")
	lines := make(LogChan, 10)
	ctx, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	_ = logger.Tail(ctx, 1, lines)
	close(lines)
	var got []string
	for entries := range lines {
		for _, e := range entries {
			got = append(got, string(e.Data))
		}
	}
	assert.Equal(t, []string{"second"}, got)
}

// Lines sent again are shown once, whatever order they come in.
func TestLinesAreShownOnce(t *testing.T) {
	logger := New()
	entries := func(lines ...int) []*model.LogEntry {
		var entries []*model.LogEntry
		for _, line := range lines {
			entries = append(entries, &model.LogEntry{StepID: 1, Line: line})
		}
		return entries
	}
	for range 20 {
		require.NoError(t, logger.Write(t.Context(), 1, entries(0, 1)))
	}
	require.NoError(t, logger.Write(t.Context(), 1, entries(5, 6)))
	require.NoError(t, logger.Write(t.Context(), 1, entries(1, 2, 4)))
	require.NoError(t, logger.Write(t.Context(), 1, entries(3, 4, 7)))
	receiver := make(LogChan, 1)
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	go func() { _ = logger.Tail(ctx, 1, receiver) }()
	var got []int
	for _, entry := range <-receiver {
		got = append(got, entry.Line)
	}
	assert.Equal(t, []int{0, 1, 5, 6, 2, 4, 3, 7}, got)
}
