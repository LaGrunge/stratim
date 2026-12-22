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

package stats

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/backfill"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// The steps of a workflow that ended are waited for, but not for ever: its
// agent may be gone.
func TestCountWaitsForSteps(t *testing.T) {
	w := ran(model.StatusSuccess, created, created+100)
	w.Children[0].State, w.Children[0].Finished = model.StatusRunning, 0
	s := store_mocks.NewMockStore(t)
	s.EXPECT().GetPipeline(int64(5)).Return(&model.Pipeline{ID: 5, RepoID: 3, Status: model.StatusSuccess, Created: created, Finished: created + 100}, nil)
	s.EXPECT().WorkflowGetTree(mock.Anything).Return([]*model.Workflow{w}, nil)
	now := time.Unix(created+100, 0).Add(backfill.Grace - time.Second)
	c := &counter{store: s, now: func() time.Time { return now }}
	assert.True(t, jobs.IsNotYet(c.count(t.Context(), 5)))

	s.EXPECT().GetRepo(int64(3)).Return(&model.Repo{ID: 3}, nil)
	s.EXPECT().StatsAdd(mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()
	now = now.Add(time.Second)
	require.NoError(t, c.count(t.Context(), 5))
}

// A pipeline whose workflows are deleted as it is read is not counted as one
// that ran nothing.
func TestCountDeletedMeanwhile(t *testing.T) {
	p := &model.Pipeline{ID: 5, RepoID: 3, Status: model.StatusSuccess, Started: created}
	s := store_mocks.NewMockStore(t)
	s.EXPECT().WorkflowGetTree(mock.Anything).Return(nil, nil)
	c := &counter{store: s, now: time.Now}
	s.EXPECT().GetPipeline(int64(5)).Return(p, nil).Once()
	s.EXPECT().GetPipeline(int64(5)).Return(nil, types.ErrRecordNotExist).Once()
	require.NoError(t, c.count(t.Context(), 5), "gone")

	s.EXPECT().GetPipeline(int64(5)).Return(p, nil).Twice()
	assert.True(t, jobs.IsNotYet(c.count(t.Context(), 5)), "going")
}

// queue records the kinds of the jobs queued; it is away at first.
type queue struct {
	sync.Mutex
	kinds []string
	away  int
}

func (q *queue) Enqueue(kind, _ string, _ any, _ time.Duration) (bool, error) {
	q.Lock()
	defer q.Unlock()
	if q.away > 0 {
		q.away--
		return false, errors.New("away")
	}
	q.kinds = append(q.kinds, kind)
	return true, nil
}

func (q *queue) queued(kind string) int {
	q.Lock()
	defer q.Unlock()
	n := 0
	for _, k := range q.kinds {
		if k == kind {
			n++
		}
	}
	return n
}

// The history is queued until it is done, not at the start alone.
func TestRunQueuesHistoryUntilDone(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	var mu sync.Mutex
	var progress model.Backfill
	s.EXPECT().BackfillGet(model.StatsHistory).RunAndReturn(func(string) (model.Backfill, error) {
		mu.Lock()
		defer mu.Unlock()
		return progress, nil
	})
	q := &queue{away: 2}
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { runEvery(ctx, q, s, time.Millisecond) })
	require.Eventually(t, func() bool { return q.queued(KindHistory) > 1 }, 5*time.Second, time.Millisecond)
	mu.Lock()
	progress.Done = true
	mu.Unlock()
	missed := q.queued(KindMissed)
	require.Eventually(t, func() bool { return q.queued(KindMissed) > missed+2 }, 5*time.Second, time.Millisecond)
	stop(nil)
	wg.Wait()
	assert.NotContains(t, q.kinds[len(q.kinds)-2:], KindHistory)
	assert.True(t, slices.Contains(q.kinds, KindMissed))
}
