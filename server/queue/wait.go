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
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// waiting is why a queued task waits, and how long it waited for each
// reason before.
type waiting struct {
	reason string
	since  time.Time
	spent  map[string]time.Duration
	// queued is since when it waits for no other task: from its push, or the end of the
	// last one it depended on. Neither a pause nor another reason changes it.
	queued time.Time
	// needs is what it waits for but for a pause, and needsSince since when: a pause
	// leaves them.
	needs      string
	needsSince time.Time
	// tick is the last tick of the queue that saw the task queued.
	tick uint64
}

// startWaiting starts timing the wait of the tasks pushed now, for an
// agent until the queue tells otherwise.
// Expects the queue to be locked by the caller.
func (q *fifo) startWaiting(tasks []*model.Task) {
	now := q.clock()
	if q.waits == nil {
		q.waits = make(map[string]*waiting, len(tasks))
	}
	for _, task := range tasks {
		if _, ok := q.waits[task.ID]; !ok {
			w := &waiting{reason: sli.ReasonAgent, since: now, queued: now, needs: sli.ReasonAgent, needsSince: now}
			// one restored was queued before
			if stamp := time.Unix(0, task.Queued); task.Queued != 0 && stamp.Before(now) {
				w.queued = stamp
			}
			q.waits[task.ID] = w
		}
	}
}

// trackWaits notes why each task still queued waits; a task the queue
// does not hold any more is forgotten.
// Expects the queue to be locked by the caller.
func (q *fifo) trackWaits() {
	now := q.clock()
	q.waitTick++
	if q.waits == nil {
		q.waits = make(map[string]*waiting)
	}
	note := func(task *model.Task, reason string) {
		w, ok := q.waits[task.ID]
		switch {
		case !ok:
			// queued again, its lease expired, say
			w = &waiting{reason: reason, since: now, queued: now, needsSince: now}
			q.waits[task.ID] = w
		case w.reason != reason:
			w.add(now)
			w.reason = reason
		}
		if reason != sli.ReasonPaused && reason != w.needs {
			w.needs, w.needsSince = reason, now
		}
		w.tick = q.waitTick
	}
	for element := q.waitingOnDeps.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		reason := sli.ReasonDeps
		if q.paused {
			reason = sli.ReasonPaused
		}
		note(task, reason)
	}
	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		reason := sli.ReasonAgent
		switch {
		case q.paused:
			reason = sli.ReasonPaused
		case !q.canRunConcurrent(task):
			reason = sli.ReasonConcurrency
		}
		note(task, reason)
	}
	for id, w := range q.waits {
		if w.tick != q.waitTick {
			delete(q.waits, id)
		}
	}
}

// queuedSince has the restored tasks wait since then, if that is after they were queued.
func (q *fifo) queuedSince(since map[string]time.Time) {
	q.Lock()
	defer q.Unlock()
	for id, at := range since {
		if w := q.waits[id]; w != nil && at.After(w.queued) {
			w.queued = at
		}
	}
}

// WaitingForAgent is told as of the last tick of the queue.
func (q *fifo) WaitingForAgent(pipelineIDs []int64) map[int64]time.Time {
	found := make(map[int64]time.Time)
	q.Lock()
	defer q.Unlock()
	if q.paused { // which the reasons tell from the next tick on
		return found
	}
	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		w, ok := q.waits[task.ID]
		if !ok || w.reason != sli.ReasonAgent || !slices.Contains(pipelineIDs, task.PipelineID) {
			continue
		}
		if first, ok := found[task.PipelineID]; !ok || w.since.Before(first) {
			found[task.PipelineID] = w.since
		}
	}
	return found
}

// Waits is told as of the last tick of the queue, or the last move to its top, but
// whether it is paused.
func (q *fifo) Waits(pipelineID int64) *Waits {
	q.Lock()
	defer q.Unlock()
	found := &Waits{Paused: q.paused}
	has := false
	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		w, ok := q.waits[task.ID]
		own := task.PipelineID == pipelineID
		// one to skip needs no agent
		if !ok || !task.ShouldRun() || w.reason == sli.ReasonConcurrency && !own {
			continue
		}
		has = has || own
		found.Tasks = append(found.Tasks, w.tell(task))
	}
	if !has {
		return nil
	}
	found.Running = q.runningOn()
	return found
}

// Line is told as Waits is. The tasks to skip are left out: they end without an agent.
func (q *fifo) Line() *Line {
	q.Lock()
	defer q.Unlock()
	line := &Line{Paused: q.paused, Running: q.runningOn()}
	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		if w, ok := q.waits[task.ID]; ok && task.ShouldRun() {
			line.Tasks = append(line.Tasks, w.tell(task))
		}
	}
	for element := q.waitingOnDeps.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		line.After = append(line.After, copyOf(task))
	}
	for _, e := range q.running {
		line.Runs = append(line.Runs, copyOf(e.item))
	}
	return line
}

// copyOf is the task without what changes as the others end.
func copyOf(task *model.Task) *model.Task {
	told := *task
	told.DepStatus = nil
	return &told
}

func (w *waiting) tell(task *model.Task) WaitingTask {
	return WaitingTask{Task: copyOf(task), Limited: w.reason == sli.ReasonConcurrency, Since: w.needsSince, Queued: w.queued}
}

// runningOn is how many tasks each agent runs, by its id.
// Expects the queue to be locked by the caller.
func (q *fifo) runningOn() map[int64]int {
	running := make(map[int64]int)
	for _, e := range q.running {
		running[e.item.AgentID]++
	}
	return running
}

// handedOut observes how long the task waited, for each reason it had,
// and forgets it.
// Expects the queue to be locked by the caller.
func (q *fifo) handedOut(task *model.Task) {
	w, ok := q.waits[task.ID]
	if !ok {
		return
	}
	delete(q.waits, task.ID)
	w.add(q.clock())
	for reason, d := range w.spent {
		if d > 0 || reason == w.reason {
			sli.QueueWait.WithLabelValues(reason).Observe(d.Seconds())
		}
	}
}

// clock is the time the waits are timed on.
func (q *fifo) clock() time.Time {
	if q.now == nil {
		return time.Now()
	}
	return q.now()
}

// add counts the time since the wait's reason was noted to it.
func (w *waiting) add(now time.Time) {
	if w.spent == nil {
		w.spent = make(map[string]time.Duration, 1)
	}
	w.spent[w.reason] += max(now.Sub(w.since), 0)
	w.since = now
}
