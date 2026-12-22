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
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// newMissed has n pipelines missed, one after another, two of which ended each
// second; done are those done.
func newMissed(s *fakeStore, n int64, do func(id int64) error) (*Backfill, *[]int64) {
	b, done := newBackfill(s, do)
	first := int64(noon - 3600)
	b.Missed = func(_ context.Context, from, before, beforeID int64, limit int) ([]*model.Pipeline, error) {
		var left []*model.Pipeline
		for id := n; id > 0 && len(left) < limit; id-- {
			at := first + id/2
			if at >= from && (at < before || at == before && id < beforeID) {
				left = append(left, &model.Pipeline{ID: id, Finished: at})
			}
		}
		return left, nil
	}
	b.Count = func(context.Context, int64, int64, int64) (int64, error) { return 0, nil }
	return b, done
}

// More than a batch missed is gone over at once, though none can be done: each
// is tried once a pass, those that ended in one second too.
func TestMissedGoesOn(t *testing.T) {
	s := &fakeStore{}
	const n = 2*Batch + 31 // a batch ends amid a second
	tried := make(map[int64]int)
	b, _ := newMissed(s, n, func(id int64) error {
		tried[id]++
		return jobs.NotYet(errors.New("left"))
	})
	for range 2 {
		clear(tried)
		require.True(t, jobs.IsNotYet(b.missed(t.Context(), jobs.Job{})))
		require.True(t, jobs.IsNotYet(b.missed(t.Context(), jobs.Job{})))
		require.NoError(t, b.missed(t.Context(), jobs.Job{}), "the pass is over, and the next begins anew")
		assert.Len(t, tried, n)
		for id, times := range tried {
			assert.Equal(t, 1, times, id)
		}
	}
	assert.Zero(t, s.progress["k"], "that of the history is left alone")
}

// Those looked for ended within days, but not just now.
func TestMissedWindow(t *testing.T) {
	b, _ := newMissed(&fakeStore{}, 0, all)
	b.Missed = func(_ context.Context, from, before, beforeID int64, limit int) ([]*model.Pipeline, error) {
		assert.Equal(t, []int64{noon - 3*model.DaySeconds, noon - 600, 0, Batch}, []int64{from, before, beforeID, int64(limit)})
		return nil, nil
	}
	require.NoError(t, b.missed(t.Context(), jobs.Job{}))
}

// Those given up are told by the metric, once the history is done.
func TestMissedCounts(t *testing.T) {
	s := &fakeStore{}
	b, _ := newMissed(s, 3, all)
	b.Key = "counted"
	given, asked := int64(4), 0
	b.Count = func(_ context.Context, since, endedBefore, givenUp int64) (int64, error) {
		asked++
		assert.Equal(t, []int64{5 * model.DaySeconds, noon - 600, noon - 3*model.DaySeconds}, []int64{since, endedBefore, givenUp})
		return given, nil
	}
	gauge := func() float64 { return testutil.ToFloat64(givenUpPipelines.WithLabelValues("counted")) }
	require.NoError(t, b.missed(t.Context(), jobs.Job{}))
	assert.Zero(t, asked, "before the history began")
	s.set("counted", model.Backfill{Since: 5 * model.DaySeconds})
	require.NoError(t, b.missed(t.Context(), jobs.Job{}))
	assert.Equal(t, 1, asked)
	assert.Zero(t, gauge(), "the history may do them")
	s.set("counted", model.Backfill{Since: 5 * model.DaySeconds, Done: true})
	require.NoError(t, b.missed(t.Context(), jobs.Job{}))
	assert.InDelta(t, 4, gauge(), 0)
	given = 0
	require.NoError(t, b.missed(t.Context(), jobs.Job{}))
	assert.Zero(t, gauge())

	b.Now = func() time.Time { return time.Unix(noon+200*model.DaySeconds, 0) }
	b.Count = func(_ context.Context, since, _, _ int64) (int64, error) {
		assert.Equal(t, int64(210-model.MaxReportDays)*model.DaySeconds, since, "no more days than a report tells")
		return 0, nil
	}
	require.NoError(t, b.missed(t.Context(), jobs.Job{}))
}
