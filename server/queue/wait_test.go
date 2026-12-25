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

package queue

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// testClock is a clock that moves only when told.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type waitTotals struct {
	count uint64
	sum   float64
}

func queueWaitTotals() map[string]waitTotals {
	totals := make(map[string]waitTotals)
	for _, reason := range []string{sli.ReasonAgent, sli.ReasonDeps, sli.ReasonConcurrency, sli.ReasonPaused} {
		count, sum := sli.Totals(sli.QueueWait.WithLabelValues(reason))
		totals[reason] = waitTotals{count, sum}
	}
	return totals
}

func TestQueueWaitByReason(t *testing.T) {
	ctx := t.Context()
	q, _ := NewMemoryQueue(ctx).(*fifo)
	clock := &testClock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	q.Lock()
	q.now = clock.now
	q.Unlock()
	before := queueWaitTotals()

	first := &model.Task{ID: "wait-1"}
	second := &model.Task{ID: "wait-2", Dependencies: []string{"wait-1"}, DepStatus: make(map[string]model.StatusValue)}
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{first, second}))
	// the tick that held the second back noted why it waits
	require.Eventually(t, func() bool { return q.Info(ctx).Stats.WaitingOnDeps == 1 }, 5*time.Second, 10*time.Millisecond)

	clock.advance(10 * time.Second)
	got, err := q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)
	require.Equal(t, first, got)

	clock.advance(5 * time.Second)
	require.NoError(t, q.Done(ctx, first.ID, model.StatusSuccess))
	require.Eventually(t, func() bool { return q.Info(ctx).Stats.Pending == 1 }, 5*time.Second, 10*time.Millisecond)

	clock.advance(3 * time.Second)
	got, err = q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)
	require.Equal(t, second, got)

	after := queueWaitTotals()
	// the first waited 10s for an agent; the second 15s for the first,
	// then 3s for an agent
	assert.Equal(t, uint64(2), after[sli.ReasonAgent].count-before[sli.ReasonAgent].count)
	assert.InDelta(t, 13, after[sli.ReasonAgent].sum-before[sli.ReasonAgent].sum, 1e-9)
	assert.Equal(t, uint64(1), after[sli.ReasonDeps].count-before[sli.ReasonDeps].count)
	assert.InDelta(t, 15, after[sli.ReasonDeps].sum-before[sli.ReasonDeps].sum, 1e-9)
	assert.Equal(t, before[sli.ReasonPaused], after[sli.ReasonPaused])

	q.Lock()
	assert.Empty(t, q.waits, "the tasks handed out are forgotten")
	q.Unlock()
}

func TestQueueWaitPausedAndForgotten(t *testing.T) {
	ctx := t.Context()
	q, _ := NewMemoryQueue(ctx).(*fifo)
	clock := &testClock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	q.Lock()
	q.now = clock.now
	q.Unlock()
	before := queueWaitTotals()

	q.Pause()
	task := &model.Task{ID: "paused-1"}
	gone := &model.Task{ID: "paused-2"}
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{task, gone}))
	require.Eventually(t, func() bool {
		q.Lock()
		defer q.Unlock()
		w := q.waits[task.ID]
		return w != nil && w.reason == sli.ReasonPaused
	}, 5*time.Second, 10*time.Millisecond)

	// one canceled while queued is forgotten without an observation
	require.NoError(t, q.ErrorAtOnce(ctx, []string{gone.ID}, ErrCancel))
	clock.advance(7 * time.Second)
	q.Resume()
	got, err := q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)
	require.Equal(t, task, got)

	after := queueWaitTotals()
	assert.Equal(t, uint64(1), after[sli.ReasonPaused].count-before[sli.ReasonPaused].count)
	assert.InDelta(t, 7, after[sli.ReasonPaused].sum-before[sli.ReasonPaused].sum, 1e-9)
	q.Lock()
	assert.Empty(t, q.waits)
	q.Unlock()
}

func newWaitQueue(t *testing.T) (*fifo, *testClock) {
	t.Helper()
	q, _ := NewMemoryQueue(t.Context()).(*fifo)
	clock := &testClock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	q.Lock()
	q.now = clock.now
	q.Unlock()
	return q, clock
}

func TestQueueWaitForConcurrency(t *testing.T) {
	ctx := t.Context()
	q, clock := newWaitQueue(t)
	first := &model.Task{ID: "group-1", PipelineID: 1, ConcurrencyGroup: "deploy", ConcurrencyLimit: 1}
	second := &model.Task{ID: "group-2", PipelineID: 2, ConcurrencyGroup: "deploy", ConcurrencyLimit: 1}
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{first, second}))
	got, err := q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)
	require.Equal(t, first, got)
	// a tick saw the second held back by the group
	require.Eventually(t, func() bool {
		q.Lock()
		defer q.Unlock()
		w := q.waits[second.ID]
		return w != nil && w.reason == sli.ReasonConcurrency
	}, 5*time.Second, 10*time.Millisecond)
	before := queueWaitTotals()
	assert.Empty(t, q.WaitingForAgent([]int64{1, 2}), "an agent is of no help")

	clock.advance(6 * time.Second)
	require.NoError(t, q.Done(ctx, first.ID, model.StatusSuccess))
	got, err = q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)
	require.Equal(t, second, got)

	after := queueWaitTotals()
	assert.Equal(t, uint64(1), after[sli.ReasonConcurrency].count-before[sli.ReasonConcurrency].count)
	assert.InDelta(t, 6, after[sli.ReasonConcurrency].sum-before[sli.ReasonConcurrency].sum, 1e-9)
}

func TestQueueWaitAgainWhenPutBack(t *testing.T) {
	ctx := t.Context()
	q, clock := newWaitQueue(t)
	task := &model.Task{ID: "put-back", PipelineID: 7}
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{task}))
	clock.advance(time.Minute)
	_, err := q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)
	before := queueWaitTotals()

	// handed to no agent after all: queued again, and waits again
	q.putBack(task)
	require.Eventually(t, func() bool {
		q.Lock()
		defer q.Unlock()
		return q.waits[task.ID] != nil
	}, 5*time.Second, 10*time.Millisecond)
	again := clock.now()
	clock.advance(4 * time.Second)
	assert.Equal(t, map[int64]time.Time{7: again}, q.WaitingForAgent([]int64{7}), "since it was queued again")
	_, err = q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)

	after := queueWaitTotals()
	assert.Equal(t, uint64(1), after[sli.ReasonAgent].count-before[sli.ReasonAgent].count)
	assert.InDelta(t, 4, after[sli.ReasonAgent].sum-before[sli.ReasonAgent].sum, 1e-9)
}

// TestWaitingForAgent: a pipeline waits for an agent while a workflow of it does,
// since it waits for nothing else.
func TestWaitingForAgent(t *testing.T) {
	ctx := t.Context()
	q, clock := newWaitQueue(t)
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{
		{ID: "agent-1", PipelineID: 1},
		{ID: "agent-2", PipelineID: 1, Dependencies: []string{"agent-1"}, DepStatus: make(map[string]model.StatusValue)},
		{ID: "agent-3", PipelineID: 3},
	}))
	waits := func() map[int64]time.Time { return q.WaitingForAgent([]int64{1, 2}) }
	require.Eventually(t, func() bool { return len(waits()) == 1 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, map[int64]time.Time{1: clock.now()}, waits(), "since it was queued; the third was not asked for")

	q.Pause()
	assert.Empty(t, waits(), "no agent gets it, told at once")
	require.Eventually(t, func() bool {
		q.Lock()
		defer q.Unlock()
		return q.waits["agent-1"].reason == sli.ReasonPaused
	}, 5*time.Second, time.Millisecond)
	clock.advance(time.Minute)
	q.Resume()
	require.Eventually(t, func() bool { return len(waits()) == 1 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, clock.now(), waits()[1], "since the queue goes on")

	_, err := q.Poll(ctx, 1, false, func(task *model.Task) (bool, int) { return task.PipelineID == 1, 1 })
	require.NoError(t, err)
	assert.Empty(t, waits(), "the second waits for the first")
}

// TestWaitingForAgentEarliest: a pipeline waits since the first of its workflows
// does, wherever that is in the queue.
func TestWaitingForAgentEarliest(t *testing.T) {
	ctx := t.Context()
	q, clock := newWaitQueue(t)
	holder := &model.Task{ID: "holder", PipelineID: 9, ConcurrencyGroup: "deploy", ConcurrencyLimit: 1}
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{holder}))
	_, err := q.Poll(ctx, 1, false, filterFnTrue)
	require.NoError(t, err)
	first := &model.Task{ID: "first", PipelineID: 1, ConcurrencyGroup: "deploy", ConcurrencyLimit: 1}
	last := &model.Task{ID: "last", PipelineID: 1, ConcurrencyGroup: "deploy", ConcurrencyLimit: 1}
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{first, {ID: "free", PipelineID: 1}, last}))
	reason := func(id, want string) {
		t.Helper()
		require.Eventually(t, func() bool {
			q.Lock()
			defer q.Unlock()
			return q.waits[id].reason == want
		}, 5*time.Second, time.Millisecond)
	}
	reason("first", sli.ReasonConcurrency)
	reason("last", sli.ReasonConcurrency)
	queued := clock.now()
	clock.advance(time.Minute)
	require.NoError(t, q.Done(ctx, holder.ID, model.StatusSuccess))
	reason("first", sli.ReasonAgent)
	reason("last", sli.ReasonAgent)
	assert.Equal(t, map[int64]time.Time{1: queued}, q.WaitingForAgent([]int64{1}))
}

// TestWaits: the tasks of a pipeline are told with those of others before and after
// them, in the order they are given out, and how many each agent runs.
func TestWaits(t *testing.T) {
	ctx := t.Context()
	q, _ := newWaitQueue(t)
	assert.Nil(t, q.Waits(1))
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{
		{ID: "a", PipelineID: 2, Created: 1, ConcurrencyGroup: "g", ConcurrencyLimit: 1},
		{ID: "b", PipelineID: 1, Created: 2, ConcurrencyGroup: "g", ConcurrencyLimit: 1},
		{ID: "c", PipelineID: 3, Created: 3, ConcurrencyGroup: "g", ConcurrencyLimit: 1},
		{ID: "d", PipelineID: 1, Created: 2},
		{ID: "e", PipelineID: 1, Created: 2, Dependencies: []string{"d"}, DepStatus: make(map[string]model.StatusValue)},
	}))
	_, err := q.Poll(ctx, 7, false, func(task *model.Task) (bool, int) { return task.ID == "a", 1 })
	require.NoError(t, err)

	told := func() (ids []string) {
		for _, w := range q.Waits(1).Tasks {
			id := w.Task.ID
			if w.Limited {
				id += " limited"
			}
			ids = append(ids, id)
		}
		return ids
	}
	require.Eventually(t, func() bool { return assert.ObjectsAreEqual([]string{"b limited", "d"}, told()) }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, map[int64]int{7: 1}, q.Waits(1).Running)
	assert.Nil(t, q.Waits(2), "it runs")
	_, err = q.Poll(ctx, 7, false, func(task *model.Task) (bool, int) { return task.ID == "d", 1 })
	require.NoError(t, err)
	// one to skip is no wait for an agent
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{
		{ID: "skip", PipelineID: 1, Created: 2, RunOn: []string{"failure"}, DepStatus: map[string]model.StatusValue{"d": model.StatusSuccess}},
		{ID: "f", PipelineID: 1, Created: 9},
	}))
	require.Eventually(t, func() bool { return assert.ObjectsAreEqual([]string{"b limited", "f"}, told()) }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, map[int64]int{7: 2}, q.Waits(1).Running)
	assert.False(t, q.Waits(1).Paused)
	q.Pause()
	assert.True(t, q.Waits(1).Paused)
}

func TestLine(t *testing.T) {
	ctx := t.Context()
	q := NewMemoryQueue(ctx)
	assert.Equal(t, &Line{Running: make(map[int64]int)}, q.Line())
	task := func(id string, pipeline int64, change func(*model.Task)) *model.Task {
		made := &model.Task{ID: id, PipelineID: pipeline, DepStatus: make(map[string]model.StatusValue)}
		change(made)
		return made
	}
	none := func(*model.Task) {}
	limited := func(t *model.Task) { t.ConcurrencyGroup, t.ConcurrencyLimit = "one", 1 }
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{
		task("1", 1, limited), task("2", 1, limited), task("3", 2, none),
		task("4", 2, func(t *model.Task) { t.Dependencies = []string{"3"} }),
	}))
	_, err := q.Poll(ctx, 7, false, filterFnTrue)
	require.NoError(t, err)

	ids := func(tasks []*model.Task) (ids []string) {
		for _, one := range tasks {
			ids = append(ids, one.ID)
			assert.Nil(t, one.DepStatus)
		}
		return ids
	}
	require.Eventually(t, func() bool { line := q.Line(); return len(line.Tasks) == 2 && line.Tasks[0].Limited }, 5*time.Second, 10*time.Millisecond)
	line := q.Line()
	assert.Equal(t, []string{"2", "3"}, []string{line.Tasks[0].Task.ID, line.Tasks[1].Task.ID}, "one at its limit is told, whosever it is")
	assert.False(t, line.Tasks[1].Limited)
	assert.False(t, line.Tasks[1].Since.IsZero())
	assert.Equal(t, []string{"4"}, ids(line.After))
	assert.Equal(t, []string{"1"}, ids(line.Runs))
	assert.Equal(t, map[int64]int{7: 1}, line.Running)
	assert.False(t, line.Paused)
	// one to skip ends without an agent
	require.NoError(t, q.PushAtOnce(ctx, []*model.Task{
		{ID: "skip", PipelineID: 3, RunOn: []string{"failure"}, DepStatus: map[string]model.StatusValue{"0": model.StatusSuccess}},
		{ID: "5", PipelineID: 3},
	}))
	require.Eventually(t, func() bool { return len(q.Line().Tasks) == 3 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, "5", q.Line().Tasks[2].Task.ID)
	q.Pause()
	assert.True(t, q.Line().Paused)
}

// TestLinePaused: a paused queue tells the order, and who waits for others, as one that
// runs does; after a restart too.
func TestLinePaused(t *testing.T) {
	s := newSQLiteStore(t)
	dep, gate := createDepAndGate(t, s, []string{string(model.StatusSuccess)})
	hi := &model.Task{ID: "900", Name: "hi", RepoID: dep.RepoID, PipelineID: dep.PipelineID, Priority: 9}
	queued := time.Now().Add(-time.Hour).Truncate(time.Second)
	dep.Queued, gate.Queued, hi.Queued = queued.UnixNano(), queued.UnixNano()+1, queued.UnixNano()+2
	is := func(q Queue) {
		t.Helper()
		ids := func() (tasks, after []string) {
			line := q.Line()
			for _, w := range line.Tasks {
				tasks = append(tasks, w.Task.ID)
			}
			for _, one := range line.After {
				after = append(after, one.ID)
			}
			return tasks, after
		}
		assert.EventuallyWithT(t, func(c *assert.CollectT) {
			tasks, after := ids()
			assert.Equal(c, []string{hi.ID, dep.ID}, tasks)
			assert.Equal(c, []string{gate.ID}, after)
		}, 5*time.Second, 10*time.Millisecond)
	}
	ctx1, stop1 := context.WithCancelCause(t.Context())
	q1 := WithTaskStore(ctx1, NewMemoryQueue(ctx1), s)
	q1.Pause()
	require.NoError(t, q1.PushAtOnce(ctx1, []*model.Task{dep, gate, hi}))
	is(q1)
	assert.WithinDuration(t, queued, q1.Line().Tasks[1].Queued, 0)
	stop1(nil)

	q2 := WithTaskStore(t.Context(), NewMemoryQueue(t.Context()), s)
	is(q2)
	line := q2.Line()
	assert.True(t, line.Paused)
	assert.WithinDuration(t, queued, line.Tasks[1].Queued, 0, "since it was queued, not since the restart")
}

// TestQueuedSince: how long a task waits counts from when it waits for no other, and its
// need of an agent from when it began: a pause leaves both.
func TestQueuedSince(t *testing.T) {
	q, clock := newWaitQueue(t)
	require.NoError(t, q.PushAtOnce(t.Context(), []*model.Task{
		{ID: "first", PipelineID: 1},
		{ID: "next", PipelineID: 1, RunOn: []string{"killed"}, Dependencies: []string{"first"}, DepStatus: make(map[string]model.StatusValue)},
		{ID: "limited", PipelineID: 2, ConcurrencyGroup: "g", ConcurrencyLimit: 1},
		{ID: "after limited", PipelineID: 3, ConcurrencyGroup: "g", ConcurrencyLimit: 1},
	}))
	told := func(id string) (found WaitingTask) {
		for _, w := range q.Line().Tasks {
			if w.Task.ID == id {
				found = w
			}
		}
		return found
	}
	reason := func(id, want string) {
		t.Helper()
		require.Eventually(t, func() bool {
			q.Lock()
			defer q.Unlock()
			return q.waits[id] != nil && q.waits[id].reason == want
		}, 5*time.Second, time.Millisecond)
	}
	start := clock.now()
	reason("next", sli.ReasonDeps)
	reason("after limited", sli.ReasonConcurrency)
	clock.advance(time.Minute)
	q.Pause()
	reason("first", sli.ReasonPaused)
	assert.Equal(t, []time.Time{start, start}, []time.Time{told("first").Queued, told("first").Since})
	clock.advance(time.Minute)
	q.Resume()
	reason("first", sli.ReasonAgent)
	assert.Equal(t, []time.Time{start, start}, []time.Time{told("first").Queued, told("first").Since})

	clock.advance(time.Minute)
	require.NoError(t, q.ErrorAtOnce(t.Context(), []string{"first", "limited"}, ErrCancel))
	reason("next", sli.ReasonAgent)
	reason("after limited", sli.ReasonAgent)
	assert.Equal(t, clock.now(), told("next").Queued, "since the first is over")
	assert.Equal(t, start, told("after limited").Queued)
	assert.Equal(t, clock.now(), told("after limited").Since, "it waits for an agent only now")
}

// TestQueuedSinceRestart: one its dependencies let go before a restart waits since then.
func TestQueuedSinceRestart(t *testing.T) {
	s := newSQLiteStore(t)
	dep, gate := createDepAndGate(t, s, []string{string(model.StatusSuccess)})
	ended := time.Now().Add(-time.Hour).Truncate(time.Second)
	gate.Queued = ended.Add(-time.Hour).UnixNano()
	require.NoError(t, s.TaskInsert(gate))
	id, err := strconv.ParseInt(dep.ID, 10, 64)
	require.NoError(t, err)
	w, err := s.WorkflowLoad(id)
	require.NoError(t, err)
	w.State, w.Finished = model.StatusSuccess, ended.Unix()
	require.NoError(t, s.WorkflowUpdate(w))

	q := WithTaskStore(t.Context(), NewMemoryQueue(t.Context()), s)
	line := q.Line()
	require.Len(t, line.Tasks, 1)
	assert.WithinDuration(t, ended, line.Tasks[0].Queued, 0)
}
