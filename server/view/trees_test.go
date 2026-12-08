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

package view

import (
	"context"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// treeStore is a store whose trees have one workflow of steps steps per
// pipeline, and that counts the pipelines it read the trees of.
func treeStore(t *testing.T, steps int) (*mocks.MockStore, *atomic.Int64) {
	t.Helper()
	st := mocks.NewMockStore(t)
	read := &atomic.Int64{}
	st.On("WorkflowTrees", mock.Anything).Return(func(ids ...int64) (map[int64][]*model.Workflow, error) {
		read.Add(int64(len(ids)))
		trees := make(map[int64][]*model.Workflow, len(ids))
		for _, id := range ids {
			w := &model.Workflow{ID: id, PipelineID: id, Children: make([]*model.Step, steps)}
			for i := range w.Children {
				w.Children[i] = &model.Step{PipelineID: id}
			}
			trees[id] = []*model.Workflow{w}
		}
		return trees, nil
	}).Maybe()
	return st, read
}

func newTreeBoard(t *testing.T, hub *events.Hub, steps int) (*Board, *clock, *atomic.Int64) {
	t.Helper()
	st, read := treeStore(t, steps)
	b := NewBoard(hub, st, nil)
	c := &clock{at: time.Unix(1_800_000_000, 0)}
	b.now = c.now
	return b, c, read
}

// TestTreesKept: a tree is read once, then kept; an event of its pipeline
// makes it stale, but it answers for a while as of the event it was read
// at, and is read again after; an event of another pipeline leaves it be.
func TestTreesKept(t *testing.T) {
	b, c, read := newTreeBoard(t, events.NewHub(events.Options{}), 3)
	b.live, b.seen = true, 5

	trees, upTo, err := b.heldTrees(nil, 1, 2)
	require.NoError(t, err)
	assert.Len(t, trees[1][0].Children, 3)
	assert.Equal(t, int64(5), upTo)
	assert.Equal(t, int64(2), read.Load(), "both read, at once")

	trees2, upTo, err := b.heldTrees(nil, 1, 2)
	require.NoError(t, err)
	assert.Same(t, trees[1][0], trees2[1][0], "kept")
	assert.Equal(t, int64(5), upTo)
	assert.Equal(t, int64(2), read.Load(), "nothing read")

	b.mu.Lock()
	b.trees[1].tree.want++ // an event of pipeline 1
	b.seen = 8
	b.mu.Unlock()
	_, upTo, err = b.heldTrees(nil, 1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(5), upTo, "behind: as of the event it was read at")
	assert.Equal(t, int64(2), read.Load(), "nothing read")

	_, upTo, err = b.heldTrees(nil, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(8), upTo, "pipeline 2 is fresh")

	c.add(b.lag)
	_, upTo, err = b.heldTrees(nil, 1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), read.Load(), "too far behind: pipeline 1 read again")
	assert.Equal(t, int64(8), upTo)

	c.add(treeStale)
	_, _, err = b.heldTrees(nil, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(4), read.Load(), "too old: read again")
}

// TestTreesNotLive: while the board takes no events, trees are read, and as
// of now.
func TestTreesNotLive(t *testing.T) {
	b, _, read := newTreeBoard(t, events.NewHub(events.Options{}), 1)
	for range 2 {
		_, upTo, err := b.heldTrees(nil, 1)
		require.NoError(t, err)
		assert.Equal(t, int64(math.MaxInt64), upTo)
	}
	assert.Equal(t, int64(2), read.Load())

	var none *Board
	st, read := treeStore(t, 1)
	_, upTo, err := none.treesOf(st)(1)
	require.NoError(t, err)
	assert.Equal(t, int64(math.MaxInt64), upTo, "no board: of the store, as of now")
	assert.Equal(t, int64(1), read.Load())
}

// TestTreesEvents: the events of a pipeline whose tree is kept make it be
// read again in the background; then it answers as of the newest event.
func TestTreesEvents(t *testing.T) {
	hub := events.NewHub(events.Options{})
	b, _, read := newTreeBoard(t, hub, 2)
	b.settle = time.Millisecond
	ctx, stop := context.WithCancelCause(t.Context())
	defer func() { stop(nil); b.Wait() }()
	b.Start(ctx)
	require.Eventually(t, func() bool { _, live := b.Seen(); return live }, 5*time.Second, time.Millisecond)

	_, _, err := b.heldTrees(nil, 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{1}, b.keptTrees())

	hub.Append(events.Event{RepoID: 1, PipelineID: 7}) // another pipeline
	hub.Append(events.Event{RepoID: 1, PipelineID: 1})
	require.Eventually(t, func() bool { return read.Load() == 2 }, 5*time.Second, time.Millisecond, "read again")
	require.Eventually(t, func() bool {
		_, upTo, err := b.heldTrees(nil, 1)
		return err == nil && upTo == hub.Head()
	}, 5*time.Second, time.Millisecond, "fresh, as of the newest event")
	assert.Equal(t, int64(2), read.Load(), "pipeline 7 is not kept: not read")
}

// TestTreesForgotten: past the steps kept at most, the trees asked for
// least lately are forgotten; so are those nobody asked for in a while.
func TestTreesForgotten(t *testing.T) {
	b, c, _ := newTreeBoard(t, events.NewHub(events.Options{}), 9) // 10 with the workflow
	b.live, b.maxTreeSteps = true, 25
	for id := range int64(3) {
		_, _, err := b.heldTrees(nil, id+1)
		require.NoError(t, err)
		c.add(time.Second)
	}
	assert.Equal(t, []int64{2, 3}, b.keptTrees(), "the least lately asked for is forgotten")
	b.mu.Lock()
	assert.Equal(t, 20, b.treeSteps)
	b.mu.Unlock()

	c.add(b.idle)
	_, _, err := b.heldTrees(nil, 3)
	require.NoError(t, err)
	b.age()
	assert.Equal(t, []int64{3}, b.keptTrees(), "not asked for in a while: forgotten")
	b.mu.Lock()
	defer b.mu.Unlock()
	assert.Equal(t, 10, b.treeSteps)
}
