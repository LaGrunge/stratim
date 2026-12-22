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

package backfill

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// noon of the 11th day.
const noon = 10*model.DaySeconds + model.DaySeconds/2

// fakeStore has pipelines, by id one after another, and the progress.
type fakeStore struct {
	created  []int64 // of the pipelines 1, 2, …
	progress model.Backfill
	away     error
}

func (s *fakeStore) BackfillGet(string) (model.Backfill, error) { return s.progress, s.away }

func (s *fakeStore) BackfillSet(_ string, progress model.Backfill) error {
	s.progress = progress
	return s.away
}

func (s *fakeStore) left(_ context.Context, since, beforeID, _ int64, limit int) ([]*model.Pipeline, error) {
	var left []*model.Pipeline
	for i, created := range slices.Backward(s.created) {
		if id := int64(i + 1); id < beforeID && created >= since && len(left) < limit {
			left = append(left, &model.Pipeline{ID: id, Created: created})
		}
	}
	return left, nil
}

func newBackfill(s *fakeStore, do func(id int64) error) (*Backfill, *[]int64) {
	var done []int64
	return &Backfill{
		Key: "k", Kind: "kind", Days: 5, Store: s, Left: s.left,
		Do: func(_ context.Context, id int64) error {
			if err := do(id); err != nil {
				return err
			}
			done = append(done, id)
			return nil
		},
		Now: func() time.Time { return time.Unix(noon, 0) },
	}, &done
}

func all(int64) error { return nil }

// The first day told whole is one of which no pipeline is left to a later
// run: not one cut between two of them.
func TestBackfillDays(t *testing.T) {
	s := &fakeStore{}
	const daily = 60 // so that the runs end amid the days 9, 7 and 6
	for day := int64(3); day <= 10; day++ {
		for i := range int64(daily) {
			s.created = append(s.created, day*model.DaySeconds+i)
		}
	}
	b, done := newBackfill(s, all)
	var told []int64
	for len(told) < 10 {
		err := b.run(t.Context(), jobs.Job{})
		told = append(told, s.progress.Whole/model.DaySeconds)
		assert.Equal(t, int64(5), s.progress.Since/model.DaySeconds)
		if err == nil {
			break
		}
		require.True(t, jobs.IsNotYet(err), err)
	}
	assert.Equal(t, []int64{10, 8, 7, 5}, told)
	assert.True(t, s.progress.Done)
	assert.Len(t, *done, 6*daily, "those of the days since, each once")
	assert.Len(t, slices.Compact(slices.Sorted(slices.Values(*done))), 6*daily)

	require.NoError(t, b.run(t.Context(), jobs.Job{}))
	assert.Len(t, *done, 6*daily, "done: not gone over again")
}

// A pipeline that cannot be read keeps none of the older ones; neither does
// one that runs.
func TestBackfillPassesOver(t *testing.T) {
	s := &fakeStore{created: []int64{noon, noon, noon, noon, noon}}
	b, done := newBackfill(s, func(id int64) error {
		switch id {
		case 4:
			return fmt.Errorf("decode: %w", &json.SyntaxError{})
		case 2:
			return jobs.NotYet(errors.New("runs"))
		}
		return nil
	})
	require.NoError(t, b.run(t.Context(), jobs.Job{}))
	assert.Equal(t, []int64{5, 3, 1}, *done)
	assert.True(t, s.progress.Done)
}

// A store that fails, by its error or by what it answers next, and a server
// that stops pass over no pipeline.
func TestBackfillStopsWithTheStore(t *testing.T) {
	for name, fail := range map[string]func(s *fakeStore, stop context.CancelCauseFunc) error{
		"the connection": func(*fakeStore, context.CancelCauseFunc) error { return fmt.Errorf("read: %w", driver.ErrBadConn) },
		"an error unknown, the store away": func(s *fakeStore, _ context.CancelCauseFunc) error {
			s.away = errors.New("away")
			return errors.New("unknown")
		},
		"a stop": func(_ *fakeStore, stop context.CancelCauseFunc) error {
			stop(nil)
			return errors.New("interrupted")
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			s := &fakeStore{created: []int64{noon, noon, noon}}
			broken := true
			b, done := newBackfill(s, func(id int64) error {
				if id == 1 && broken {
					return fail(s, stop)
				}
				return nil
			})
			require.Error(t, b.run(ctx, jobs.Job{}))
			assert.False(t, jobs.IsNotYet(b.run(ctx, jobs.Job{})))
			assert.Zero(t, s.progress, "nothing is told done")

			broken, s.away = false, nil
			require.NoError(t, b.run(context.WithoutCancel(ctx), jobs.Job{}))
			assert.Contains(t, *done, int64(1), "the last of its batch")
		})
	}
}

type queue struct{ kinds []string }

func (q *queue) Enqueue(kind, _ string, _ any, _ time.Duration) (bool, error) {
	q.kinds = append(q.kinds, kind)
	return true, nil
}

func TestBackfillQueue(t *testing.T) {
	s, q := &fakeStore{}, &queue{}
	b, _ := newBackfill(s, all)
	require.NoError(t, b.Queue(q))
	assert.Equal(t, []string{"kind"}, q.kinds)
	s.progress.Done = true
	require.NoError(t, b.Queue(q))
	assert.Len(t, q.kinds, 1, "none once it is done")
}
