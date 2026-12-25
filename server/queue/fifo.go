// Copyright 2022 Woodpecker Authors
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
	"container/list"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

type entry struct {
	item     *model.Task
	done     chan bool
	error    error
	deadline time.Time
	// canceling is set once the task was canceled while running: its agent
	// was told (done is closed) and stops it, its finalizers may still run.
	// It holds its lease, and its agent, until Done or its lease expires.
	canceling bool
	// canceledAt is when it was canceled: its lease is extended for its
	// finalizers' time and a grace from then, not longer.
	canceledAt time.Time
	// finalizeDeadline is when its finalizers' time ends, as its agent
	// reported it (ExtendFinalizing); zero if it did not.
	finalizeDeadline time.Time
	// killed is closed by a second cancel, which stops its finalizers too,
	// or once the queue gives up on it: its lease expired or was capped, or
	// it left the queue. Set when it is canceled.
	killed chan bool
	// adopted is set for a task the queue took over running without its
	// config (see persistentQueue): its lease expiring, it is not run again
	// but settled, its agent gone, and held running until its Done.
	adopted bool
	// ending is set while the end of its attempt is stored, its lease expired:
	// it stays running until that is known.
	ending bool
}

// runningTask is a task handed out to an agent before the queue was
// started: restoreRunning holds it running again.
type runningTask struct {
	task *model.Task
	// canceledAt is when it was canceled, zero if it was not.
	canceledAt time.Time
	// adopted is set for one without its config, see entry.
	adopted bool
}

// kill closes the killed channel of a canceling entry, once.
func (e *entry) kill() {
	if e.killed == nil {
		return
	}
	select {
	case <-e.killed:
	default:
		close(e.killed)
	}
}

type worker struct {
	agentID int64
	// namesAttempt is told by Poll
	namesAttempt bool
	filter       func(*model.Task) (bool, int)
	channel      chan *model.Task
	stop         context.CancelCauseFunc
}

type fifo struct {
	sync.Mutex

	ctx           context.Context
	workers       map[*worker]struct{}
	running       map[string]*entry
	pending       *list.List
	waitingOnDeps *list.List
	extension     time.Duration
	// canceledGrace is how long past its finalizers' time a canceled task's
	// lease is extended.
	canceledGrace time.Duration
	paused        bool
	// dirty is set when the pending tasks may be out of the queue's order:
	// tasks were pushed, released by their dependencies, resubmitted or
	// moved. sortPending orders them only then.
	dirty bool
	// onCanceledExpired settles a canceled task whose lease expired before
	// its Done: its agent is gone. Nil if not set.
	onCanceledExpired func(task *model.Task)
	// endAttempt stores the end of the attempt of a task whose lease expired,
	// see persistentQueue.endAttempt; nil keeps the attempts in memory only.
	endAttempt func(task *model.Task) (attemptEnded, error)
	// background are process and the ends of attempts.
	background sync.WaitGroup
	// missing are tasks the queue does not have and others wait for all the same,
	// until it is told of their end, see persistentQueue.holdForMissing.
	missing map[string]struct{}
	// waits are why the tasks queued wait, by ID, to time their waits.
	waits map[string]*waiting
	// waitTick counts the ticks that noted why the tasks wait.
	waitTick uint64
	// now is the clock the waits are timed on.
	now func() time.Time
}

// processTimeInterval is the time till the queue rearranges things,
// as the agent pull in 10 milliseconds we should also give them work asap.
const processTimeInterval = 100 * time.Millisecond

// canceledLeaseGrace is how long past its finalizers' time the lease of a
// canceled task is extended: the regular steps stopping, and the agent's
// own grace (a minute), fit in it.
const canceledLeaseGrace = 2 * time.Minute

// maxFinalizeStartDelay bounds how much later than its finalizers' time
// counted from the cancel the end its agent reports may be: the time its
// regular steps took to stop.
const maxFinalizeStartDelay = 15 * time.Minute

// MaxCanceledHold is how long after its cancel the queue holds a canceled
// task whose finalizers' time is finalizeTimeout at most: its lease extended
// until the latest end its agent may report and the grace, then expiring.
func MaxCanceledHold(finalizeTimeout time.Duration) time.Duration {
	return finalizeTimeout + canceledLeaseGrace + maxFinalizeStartDelay + constant.TaskTimeout + processTimeInterval
}

// NewMemoryQueue returns a new fifo queue.
func NewMemoryQueue(ctx context.Context) Queue {
	q := &fifo{
		ctx:           ctx,
		workers:       make(map[*worker]struct{}),
		running:       make(map[string]*entry),
		pending:       list.New(),
		waitingOnDeps: list.New(),
		extension:     constant.TaskTimeout,
		canceledGrace: canceledLeaseGrace,
		paused:        false,
		waits:         make(map[string]*waiting),
		now:           time.Now,
	}
	q.background.Go(q.process)
	return q
}

// attemptEnded is what became of a task whose attempt ended.
type attemptEnded struct {
	// attempt is the one to queue it again at, 0 if the workflow ended.
	attempt int
	// state is the one the workflow ended with then.
	state model.StatusValue
}

// PushAtOnce pushes multiple tasks to the tail of this queue.
func (q *fifo) PushAtOnce(_ context.Context, tasks []*model.Task) error {
	stampQueued(tasks)
	q.Lock()
	for _, task := range tasks {
		q.pending.PushBack(task)
	}
	q.startWaiting(tasks)
	q.dirty = true
	q.Unlock()
	return nil
}

// restoreRunning holds tasks handed out to agents before as running, each
// with a new lease from now: their agents extend it, or it expires. A
// canceled one is held canceling, as from its cancel. One held already is
// left as it is.
func (q *fifo) restoreRunning(tasks []runningTask) {
	q.Lock()
	defer q.Unlock()
	for _, restored := range tasks {
		task := restored.task
		if _, ok := q.running[task.ID]; ok {
			continue
		}
		taskEntry := &entry{
			item:     task,
			done:     make(chan bool),
			deadline: time.Now().Add(q.extension),
			adopted:  restored.adopted,
		}
		if !restored.canceledAt.IsZero() {
			taskEntry.error = NewErrExternal(ErrCancel)
			close(taskEntry.done)
			taskEntry.canceling = true
			taskEntry.canceledAt = restored.canceledAt
			taskEntry.killed = make(chan bool)
		}
		q.running[task.ID] = taskEntry
	}
	q.dirty = true
}

// waitFor has the tasks that depend on the one of id, which the queue does not
// have, wait for its end; not if it runs, see depsInQueue.
func (q *fifo) waitFor(id string) {
	q.Lock()
	defer q.Unlock()
	if _, ok := q.running[id]; ok {
		return
	}
	if q.missing == nil {
		q.missing = make(map[string]struct{})
	}
	q.missing[id] = struct{}{}
}

// waitedFor are the IDs waitFor was told of whose end is not known yet.
func (q *fifo) waitedFor() []string {
	q.Lock()
	defer q.Unlock()
	return slices.Collect(maps.Keys(q.missing))
}

// putBack puts the task polled back to pending, at the head, as if its
// lease expired: one handed out to no agent after all. A canceled one, one
// whose attempt is ending, or one not running, a later attempt maybe in its
// place, is left as it is.
func (q *fifo) putBack(polled *model.Task) {
	q.Lock()
	defer q.Unlock()
	taskEntry, ok := q.running[polled.ID]
	if !ok || taskEntry.item != polled || taskEntry.canceling || taskEntry.ending {
		return
	}
	// not the task itself, which who polled it may read still
	task := *polled
	task.AgentID, task.NamesAttempt = 0, false
	q.requeue(taskEntry, &task)
}

// release takes a task the server settled, with the state its workflow ended
// with, from the queue: the tasks depending on it get the state, and its
// agent, if it is there after all, is told to stop.
func (q *fifo) release(id string, state model.StatusValue) error {
	q.Lock()
	taskEntry, ok := q.running[id]
	if !ok || taskEntry.canceling {
		q.Unlock()
		return q.Done(q.ctx, id, state) // told canceled already
	}
	defer q.Unlock()
	taskEntry.error = NewErrExternal(ErrCancel)
	close(taskEntry.done)
	delete(q.running, id)
	q.dirty = true
	q.updateDepStatusInQueue(id, depStatus(taskEntry.item, state))
	return nil
}

// requeue puts next, the task of the entry to run again, at the head of the
// pending ones, and has those who wait for the entry go.
// Expects the queue to be locked by the caller.
func (q *fifo) requeue(taskEntry *entry, next *model.Task) {
	delete(q.running, next.ID)
	taskEntry.error = ErrTaskExpired
	close(taskEntry.done)
	q.pending.PushFront(next)
	q.dirty = true
}

// Poll retrieves and removes a task head of this queue.
func (q *fifo) Poll(c context.Context, agentID int64, namesAttempt bool, filter func(*model.Task) (bool, int), stillTakes ...func() bool) (*model.Task, error) {
	q.Lock()
	ctx, stop := context.WithCancelCause(c)

	w := &worker{
		agentID: agentID, namesAttempt: namesAttempt,
		channel: make(chan *model.Task, 1),
		filter:  filter,
		stop:    stop,
	}
	q.workers[w] = struct{}{}
	q.Unlock()

	// what changed before it was there to be kicked: it would wait by the old filter
	// beside a task it takes now
	for _, takes := range stillTakes {
		if !takes() {
			stop(ErrWorkerKicked)
		}
	}

	for {
		select {
		case <-ctx.Done():
			q.Lock()
			delete(q.workers, w)
			q.Unlock()
			select {
			case t := <-w.channel:
				// given to it as it left: it never had it
				q.putBack(t)
			default:
			}
			return nil, context.Cause(ctx)
		case t := <-w.channel:
			stop(nil)
			for _, takes := range stillTakes {
				// one not to run no agent has
				if t.ShouldRun() && !takes() {
					q.putBack(t)
					return nil, ErrWorkerKicked
				}
			}
			return t, nil
		}
	}
}

// Done signals the task is complete.
func (q *fifo) Done(_ context.Context, id string, exitStatus model.StatusValue) error {
	_, err := q.finished([]string{id}, exitStatus, nil, false)
	return err
}

// Error signals the task is done with an error.
func (q *fifo) Error(_ context.Context, id string, err error) error {
	_, err = q.finished([]string{id}, model.StatusFailure, err, false)
	return err
}

// ErrorAtOnce signals multiple tasks are done and complete with an error.
// If still pending they will just get removed from the queue.
func (q *fifo) ErrorAtOnce(_ context.Context, ids []string, err error) error {
	if errors.Is(err, ErrCancel) {
		_, err := q.finished(ids, model.StatusKilled, err, false)
		return err
	}
	_, err = q.finished(ids, model.StatusFailure, err, false)
	return err
}

// PrioritizeAtOnce moves the given tasks still pending, or waiting on their
// dependencies, to the top of the queue: they get the boost, a stamp from
// NextBoost, unless they have a higher one already. It returns the ones it
// holds pending or waiting; none if it holds none of them. The queue tells the new
// order once it returns, paused too.
func (q *fifo) PrioritizeAtOnce(_ context.Context, ids []string, boost int64) ([]string, error) {
	q.Lock()
	defer q.Unlock()

	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	var moved []string
	for _, tasks := range []*list.List{q.pending, q.waitingOnDeps} {
		for element := tasks.Front(); element != nil; element = element.Next() {
			task, _ := element.Value.(*model.Task)
			if _, ok := wanted[task.ID]; !ok {
				continue
			}
			task.Boost = max(task.Boost, boost)
			moved = append(moved, task.ID)
		}
	}
	// a running one gets it too, not counted: if its lease expires it comes
	// back with the boost the store has for it, and its pipeline's tasks keep
	// one boost (see taskOrderLess)
	for _, id := range ids {
		if running, ok := q.running[id]; ok {
			running.item.Boost = max(running.item.Boost, boost)
		}
	}
	q.dirty = true
	// at once: who is answered may ask for the order next
	q.arrange()
	return moved, nil
}

// CancelAtOnce cancels the tasks as ErrorAtOnce with ErrCancel does, and
// returns the ones canceling: running, their agents told and stopping them,
// the ones canceled before told to stop their finalizers too.
func (q *fifo) CancelAtOnce(_ context.Context, ids []string, escalate bool) ([]string, error) {
	return q.finished(ids, model.StatusKilled, ErrCancel, escalate)
}

// locks the queue itself!
func (q *fifo) finished(ids []string, exitStatus model.StatusValue, err error, escalate bool) (canceling []string, _ error) {
	q.Lock()
	defer q.Unlock()

	// it's an external error so we wrap it
	err = NewErrExternal(err)

	canceled := errors.Is(err, ErrCancel)
	q.dirty = true
	var errs []error
	updated := make(map[string]model.StatusValue, len(ids))
	// we first process the tasks itself
	for _, id := range ids {
		taskEntry, ok := q.running[id]
		status := exitStatus
		if ok {
			status = depStatus(taskEntry.item, exitStatus)
		}
		switch {
		case !ok:
			errs = append(errs, q.removeFromPendingAndWaiting(id))
		case taskEntry.canceling && canceled:
			// canceled again: only an explicit second cancel (escalate) stops its
			// finalizers too
			if escalate {
				taskEntry.kill()
			}
			canceling = append(canceling, id)
			continue
		case taskEntry.canceling:
			// its agent reports it done after the cancel
			taskEntry.kill()
			delete(q.running, id)
		case canceled:
			// its agent stops it, and runs its finalizers: it stays running,
			// holding its lease and its agent, until Done or its lease expires
			taskEntry.error = err
			close(taskEntry.done)
			taskEntry.canceling = true
			taskEntry.canceledAt = time.Now()
			taskEntry.killed = make(chan bool)
			canceling = append(canceling, id)
		default:
			taskEntry.error = err
			close(taskEntry.done)
			delete(q.running, id)
		}
		updated[id] = status
	}

	// next we aim for there dependencies
	// we do this because in our ids list there could be tasks and its dependencies
	// so not to mess things up
	for _, id := range ids {
		if status, ok := updated[id]; ok {
			q.updateDepStatusInQueue(id, status)
		}
	}

	return canceling, errors.Join(errs...)
}

// Wait waits until the item is done executing.
// Also signals via error ErrCancel if workflow got canceled, as often as
// asked once canceled. ErrNotFound for a task the holder does not run: ended
// already, given to another, or one the queue does not hold (yet), see
// rpc.RPC.Wait.
func (q *fifo) Wait(ctx context.Context, holder Holder, taskID string) error {
	q.Lock()
	state := q.running[taskID]
	held := state != nil && holder.holds(state.item)
	q.Unlock()
	if !held {
		return ErrNotFound
	}
	select {
	case <-ctx.Done():
	case <-state.done:
		// check if we have a wrapped cancel error and unwrap it
		if errors.Is(state.error, ErrCancel) {
			return ErrCancel
		}
		// or return queue errors and no workflow errors
		if !errors.Is(state.error, new(ErrExternal)) {
			return state.error
		}
	}
	return nil
}

// WaitKilled waits, for a task its agent was told canceled, until its
// finalizers are to be stopped too: a second cancel, or the queue giving up
// on it. It returns ErrCancel then; nil for a task not canceled, or when ctx
// ends first. For a task the queue does not have, as after a server restart
// (its agent's wait retried), it waits until ctx ends: the restart is no
// reason to stop the finalizers, their time or the sweep ends them.
func (q *fifo) WaitKilled(ctx context.Context, holder Holder, taskID string) error {
	q.Lock()
	state, ok := q.running[taskID]
	ok = ok && holder.holds(state.item)
	var killed chan bool
	if ok {
		killed = state.killed
	}
	q.Unlock()
	switch {
	case !ok:
		<-ctx.Done()
		return nil
	case killed == nil:
		return nil
	}
	select {
	case <-ctx.Done():
		return nil
	case <-killed:
		return ErrCancel
	}
}

// Extend extends the task execution deadline.
func (q *fifo) Extend(_ context.Context, holder Holder, taskID string) error {
	return q.extend(holder, taskID, time.Time{})
}

// ExtendFinalizing extends the task execution deadline, its agent telling
// when its finalizers' time ends: a canceled task is held until then (and a
// grace), not until its finalizers' time counted from the cancel.
func (q *fifo) ExtendFinalizing(_ context.Context, holder Holder, taskID string, finalizeDeadline time.Time) error {
	return q.extend(holder, taskID, finalizeDeadline)
}

func (q *fifo) extend(holder Holder, taskID string, finalizeDeadline time.Time) error {
	q.Lock()
	defer q.Unlock()

	state, ok := q.running[taskID]
	if !ok {
		return ErrNotFound
	}
	if !holder.holds(state.item) {
		return ErrAgentMissMatch
	}
	if !finalizeDeadline.IsZero() {
		state.finalizeDeadline = finalizeDeadline
	}
	// a canceled task is held for its finalizers' time, not as long as its
	// agent extends it: its lease then expires and it is settled
	if state.canceling && time.Now().After(q.canceledLeaseEnd(state)) {
		// the server gives up on it: a live agent stops its finalizers
		state.kill()
		return ErrCanceledLeaseOver
	}

	state.deadline = time.Now().Add(q.extension)
	return nil
}

// canceledLeaseEnd is when the lease of a canceled task ends: the end of its
// finalizers' time its agent reported, or, from an agent that reports none,
// that time counted from the cancel; a grace after either. The finalizers
// start once the regular steps stopped, so a reported end may come later,
// but never more than maxFinalizeStartDelay later: an agent cannot hold it
// for ever.
func (q *fifo) canceledLeaseEnd(state *entry) time.Time {
	finalize := time.Duration(state.item.FinalizeTimeout) * time.Second
	fromCancel := state.canceledAt.Add(finalize + q.canceledGrace)
	if state.finalizeDeadline.IsZero() {
		return fromCancel
	}
	return minTime(state.finalizeDeadline.Add(q.canceledGrace), fromCancel.Add(maxFinalizeStartDelay))
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Info returns internal queue information.
func (q *fifo) Info(_ context.Context) InfoT {
	q.Lock()
	stats := InfoT{}
	stats.Stats.Workers = len(q.workers)
	stats.Stats.Pending = q.pending.Len()
	stats.Stats.WaitingOnDeps = q.waitingOnDeps.Len()
	stats.Stats.Running = len(q.running)

	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		stats.Pending = append(stats.Pending, task)
	}
	for element := q.waitingOnDeps.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		stats.WaitingOnDeps = append(stats.WaitingOnDeps, task)
	}
	for _, entry := range q.running {
		stats.Running = append(stats.Running, entry.item)
	}
	stats.Paused = q.paused

	q.Unlock()
	return stats
}

// Pause stops the queue from handing out new work items in Poll.
func (q *fifo) Pause() {
	q.Lock()
	q.paused = true
	q.Unlock()
}

// Resume starts the queue again.
func (q *fifo) Resume() {
	q.Lock()
	q.paused = false
	q.Unlock()
}

// KickAgentWorkers kicks all workers for a given agent.
func (q *fifo) KickAgentWorkers(agentID int64) {
	q.Lock()
	defer q.Unlock()

	for worker := range q.workers {
		if worker.agentID == agentID {
			worker.stop(ErrWorkerKicked)
			delete(q.workers, worker)
		}
	}
}

// helper function that loops through the queue and attempts to
// match the item to a single subscriber until context got cancel.
func (q *fifo) process() {
	for {
		select {
		case <-time.After(processTimeInterval):
		case <-q.ctx.Done():
			return
		}

		q.Lock()
		canceledExpired := q.resubmitExpiredPipelines()
		if handler := q.onCanceledExpired; handler != nil {
			for _, task := range canceledExpired {
				go handler(task)
			}
		}
		q.arrange()
		if q.paused {
			// nothing is handed out, but the order holds, and who waits for whom
			q.Unlock()
			continue
		}
		for pending, worker := q.assignToWorker(); pending != nil && worker != nil; pending, worker = q.assignToWorker() {
			task, _ := pending.Value.(*model.Task)
			q.handedOut(task)
			if task.ShouldRun() {
				task.AgentID, task.NamesAttempt = worker.agentID, worker.namesAttempt
			}
			delete(q.workers, worker)
			q.pending.Remove(pending)
			q.running[task.ID] = &entry{
				item:     task,
				done:     make(chan bool),
				deadline: time.Now().Add(q.extension),
			}
			worker.channel <- task
		}
		q.Unlock()
	}
}

// arrange puts the tasks queued where they belong, and notes why they wait: what the
// queue tells of them holds then.
// Expects the queue to be locked by the caller.
func (q *fifo) arrange() {
	q.filterWaiting()
	q.sortPending()
	q.trackWaits()
}

func (q *fifo) filterWaiting() {
	// resubmits all waiting tasks to pending, deps may have cleared
	var requeued []*list.Element
	for element := q.waitingOnDeps.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		requeued = append(requeued, q.pending.PushBack(task))
	}

	// rebuild waitingDeps
	q.waitingOnDeps = list.New()
	var filtered []*list.Element
	var pendingIDs map[string]struct{}
	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		if len(task.Dependencies) == 0 {
			continue
		}
		if pendingIDs == nil {
			// Snapshot all queued IDs before removing any blocked tasks. Waiting
			// tasks have been requeued above and can themselves be dependencies.
			// Build the index only when dependencies need checking.
			pendingIDs = make(map[string]struct{}, q.pending.Len())
			for pending := q.pending.Front(); pending != nil; pending = pending.Next() {
				queued, _ := pending.Value.(*model.Task)
				pendingIDs[queued.ID] = struct{}{}
			}
		}
		if q.depsInQueue(task, pendingIDs) {
			q.waitingOnDeps.PushBack(task)
			filtered = append(filtered, element)
		}
	}

	// filter waiting tasks
	blocked := make(map[*list.Element]struct{}, len(filtered))
	for _, f := range filtered {
		blocked[f] = struct{}{}
		q.pending.Remove(f)
	}

	// a task its dependencies released is queued now, at the tail
	for _, element := range requeued {
		if _, ok := blocked[element]; !ok {
			task, _ := element.Value.(*model.Task)
			task.Queued = nextStamp()
			if w := q.waits[task.ID]; w != nil {
				w.queued = q.clock()
			}
			q.dirty = true
		}
	}
}

// sortPending puts the pending tasks in the queue's order, see orderPending,
// if they may be out of it (dirty). A task leaving the pending ones leaves
// the others in order: their stamps are those of their places.
// Expects the queue to be locked by the caller.
func (q *fifo) sortPending() {
	if !q.dirty {
		return
	}
	q.dirty = false
	tasks := make([]*model.Task, 0, q.pending.Len())
	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		tasks = append(tasks, task)
	}
	if !orderPending(tasks) {
		return
	}
	element := q.pending.Front()
	for _, task := range tasks {
		element.Value = task
		element = element.Next()
	}
}

func (q *fifo) assignToWorker() (*list.Element, *worker) {
	var bestWorker *worker
	var bestScore int

	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)

		// skip tasks that would exceed their workflow concurrency limit, they
		// stay pending and are retried on the next process tick.
		if !q.canRunConcurrent(task) {
			continue
		}

		for worker := range q.workers {
			matched, score := worker.filter(task)
			if matched && score > bestScore {
				bestWorker = worker
				bestScore = score
			}
		}
		if bestWorker != nil {
			log.Debug().
				Str("task_id", task.ID).
				Strs("dependencies", task.Dependencies).
				Int("score", bestScore).
				Msg("queue: assigned task to worker")
			return element, bestWorker
		}
	}

	return nil, nil
}

// canRunConcurrent reports whether the given task may currently start without
// violating its workflow concurrency limit. Tasks without a limit always pass,
// keeping the default scheduling behavior unchanged.
//
// Slots within a concurrency group are granted in creation order (a pipeline
// an admin moved to the top first, then the earliest pipeline, by the task's
// Created timestamp, see taskOrderLess) rather than in the order tasks become
// ready, and not by priority. This
// guarantees that a later pipeline whose dependencies happen to finish faster
// cannot overtake an earlier one that is still waiting.
//
// The ordering reservation only applies across pipelines. Within a single
// pipeline, execution order is already defined by depends_on, and reserving a
// slot for an earlier workflow could deadlock when it depends on a later
// workflow that shares the same group (e.g. deploy.yaml depending on
// test.yaml). Because dependencies never cross pipelines, restricting the
// reservation to other pipelines keeps the ordering guarantee while making
// such deadlocks impossible.
//
// Expects the queue to be locked by the caller.
func (q *fifo) canRunConcurrent(task *model.Task) bool {
	if task.ConcurrencyLimit <= 0 || task.ConcurrencyGroup == "" {
		return true
	}

	group := task.ConcurrencyGroup

	// count tasks of the same group that already occupy a running slot.
	running := 0
	for _, e := range q.running {
		if e.item.ConcurrencyGroup == group {
			running++
		}
	}
	if running >= task.ConcurrencyLimit {
		return false
	}

	// count not-yet-running members of the group from earlier pipelines. They
	// have priority for the remaining slots, even if they are still waiting on
	// their dependencies, so cross-pipeline ordering is preserved.
	ahead := 0
	countAhead := func(other *model.Task) {
		if other.ConcurrencyGroup != group || other.ID == task.ID {
			return
		}
		// only reserve order across pipelines; see the function doc above.
		if other.PipelineID == task.PipelineID {
			return
		}
		if taskOrderLess(other, task) {
			ahead++
		}
	}
	for element := q.pending.Front(); element != nil; element = element.Next() {
		other, _ := element.Value.(*model.Task)
		countAhead(other)
	}
	for element := q.waitingOnDeps.Front(); element != nil; element = element.Next() {
		other, _ := element.Value.(*model.Task)
		countAhead(other)
	}

	return running+ahead < task.ConcurrencyLimit
}

// taskOrderLess reports whether task a comes before task b for a slot of a
// concurrency group: of a pipeline moved to the top later, or else
// instantiated before. That is by the Created timestamp (the pipeline
// creation time), with the pipeline, then the workflow name as deterministic
// tiebreakers for tasks created within the same second. The task ID is
// intentionally not used for ordering.
//
// The order is one of pipelines (a move sets the boost of all the tasks a
// pipeline has queued): a task never counts ahead of an older pipeline on a
// key its dependencies in its own pipeline do not share, so two pipelines
// cannot each hold the other's slot. A priority would break that and is left
// out (see TestFifoConcurrencyPriorityNoDeadlock).
func taskOrderLess(a, b *model.Task) bool {
	if a.Boost != b.Boost {
		return a.Boost > b.Boost
	}
	if a.Created != b.Created {
		return a.Created < b.Created
	}
	if a.PipelineID != b.PipelineID {
		return a.PipelineID < b.PipelineID
	}
	return a.Name < b.Name
}

// depStatus is the status task ended with for the tasks depending on it. A
// task skipped while it waits for a skipped dependency (status: skipped)
// waited for one that did not come: it counts as canceled for them, not as
// a skip the ones waiting for a skip would run on.
func depStatus(task *model.Task, status model.StatusValue) model.StatusValue {
	if status == model.StatusSkipped && slices.Contains(task.RunOn, string(model.StatusSkipped)) {
		return model.StatusCanceled
	}
	return status
}

// SetCanceledExpiredHandler sets what settles a task whose lease expired
// before its Done that is not run again: canceled, or adopted.
func (q *fifo) SetCanceledExpiredHandler(handler func(task *model.Task)) {
	q.Lock()
	defer q.Unlock()
	q.onCanceledExpired = handler
}

// SetAttemptEndedHandler does nothing: without a store the queue knows of no
// workflow.
func (q *fifo) SetAttemptEndedHandler(func(*model.Task, *model.Workflow)) {}

// resubmitExpiredPipelines ends the attempts of the running tasks whose
// lease expired: they go back to pending, for another agent. A canceled one,
// one adopted without its config, or one that lost its agents too often, is
// not run again: it is returned, to be settled by the caller once the queue
// is unlocked. The latter two stay running until their Done. While the queue
// is paused only the canceled ones end.
// Expects the queue to be locked by the caller.
func (q *fifo) resubmitExpiredPipelines() (canceledExpired []*model.Task) {
	now := time.Now()
	for taskID, taskState := range q.running {
		if taskState.ending || !now.After(taskState.deadline) || q.paused && !taskState.canceling {
			continue
		}
		logger := log.With().Str("task_id", taskID).Int("attempt", taskState.item.Attempt).
			Int64("agent_id", taskState.item.AgentID).Logger()
		switch {
		case taskState.canceling:
			logger.Info().Msg("queue: canceled task expired before its agent reported it done")
			q.giveUp(taskState)
			canceledExpired = append(canceledExpired, taskState.item)
		case taskState.item.AgentID == 0:
			// not to run, and not ended by who polled it: no attempt was lost
			logger.Info().Msg("queue: task to skip expired, tried again")
			q.requeue(taskState, taskState.item)
		case taskState.adopted || q.endAttempt != nil && !taskState.item.RunsAgain():
			// held until settled: its Done then releases the tasks depending
			// on it with the state its workflow ended with; if that fails, it
			// expires again
			logger.Warn().Msg("queue: task expired, its agent is gone: not run again")
			taskState.deadline = now.Add(q.extension)
			canceledExpired = append(canceledExpired, taskState.item)
		case q.endAttempt == nil:
			logger.Info().Msg("queue: resubmitting expired task")
			q.requeue(taskState, taskState.item.NextAttempt(taskState.item.Attempt+1, model.AttemptAgentLost))
		default:
			// not here: the queue hands out other tasks while the store is slow
			logger.Warn().Msg("queue: task expired, its agent is gone: its attempt ends")
			taskState.ending = true
			q.background.Go(func() { q.attemptOver(taskState) })
		}
	}
	return canceledExpired
}

// giveUp takes a canceled task whose agent is gone from the running ones.
// Expects the queue to be locked by the caller.
func (q *fifo) giveUp(taskState *entry) {
	delete(q.running, taskState.item.ID)
	taskState.kill()
}

// attemptOver ends the attempt of an expired task in the store, then queues
// it again. If the store cannot, its agent has a whole lease again to report:
// it may be there still, and the store that was away kept it from being told.
func (q *fifo) attemptOver(taskState *entry) {
	task := taskState.item
	ended, err := q.endAttempt(task)

	q.Lock()
	if q.running[task.ID] != taskState {
		q.Unlock()
		return // released meanwhile, its workflow ended
	}
	taskState.ending = false
	// made with the queue locked: who moves it to the top writes to the task
	next := task.NextAttempt(ended.attempt, model.AttemptAgentLost)
	switch {
	case err != nil:
		log.Error().Err(err).Str("task_id", task.ID).Msg("queue: cannot end the attempt of an expired task, held on")
		taskState.deadline = time.Now().Add(q.extension)
	case ended.attempt == 0:
		q.Unlock()
		if err := q.Done(q.ctx, task.ID, ended.state); err != nil && !errors.Is(err, ErrNotFound) {
			log.Error().Err(err).Str("task_id", task.ID).Msg("queue: cannot release an expired task that ended")
		}
		return
	case taskState.canceling:
		// canceled meanwhile, its agent refused by now: nobody else ends it
		q.giveUp(taskState)
		if handler := q.onCanceledExpired; handler != nil {
			q.Unlock()
			handler(task)
			return
		}
	default:
		q.requeue(taskState, next)
	}
	q.Unlock()
}

func (q *fifo) depsInQueue(task *model.Task, pendingIDs map[string]struct{}) bool {
	for _, dep := range task.Dependencies {
		if _, ok := pendingIDs[dep]; ok {
			return true
		}
		if _, ok := q.missing[dep]; ok {
			return true
		}
		// a canceled one ended for its dependents: they got its status
		if running, ok := q.running[dep]; ok && !running.canceling {
			return true
		}
	}
	return false
}

// expects the q to be currently owned e.g. locked by caller!
func (q *fifo) updateDepStatusInQueue(taskID string, status model.StatusValue) {
	delete(q.missing, taskID)
	for element := q.pending.Front(); element != nil; element = element.Next() {
		pending, _ := element.Value.(*model.Task)
		for _, dep := range pending.Dependencies {
			if taskID == dep {
				pending.DepStatus[dep] = status
			}
		}
	}

	for _, running := range q.running {
		for _, dep := range running.item.Dependencies {
			if taskID == dep {
				running.item.DepStatus[dep] = status
			}
		}
	}

	for element := q.waitingOnDeps.Front(); element != nil; element = element.Next() {
		waiting, _ := element.Value.(*model.Task)
		for _, dep := range waiting.Dependencies {
			if taskID == dep {
				waiting.DepStatus[dep] = status
			}
		}
	}
}

// expects the q to be currently owned e.g. locked by caller!
func (q *fifo) removeFromPendingAndWaiting(taskID string) error {
	// we assume pending first
	for element := q.pending.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		if task.ID == taskID {
			log.Debug().Str("task_id", taskID).Msg("queue: task removed from pending")
			_ = q.pending.Remove(element)
			return nil
		}
	}

	// well looks like it's waiting
	for element := q.waitingOnDeps.Front(); element != nil; element = element.Next() {
		task, _ := element.Value.(*model.Task)
		if task.ID == taskID {
			log.Debug().Str("task_id", taskID).Msg("queue: task removed from waitingOnDeps")
			_ = q.waitingOnDeps.Remove(element)
			return nil
		}
	}

	// well it could not be found
	return ErrNotFound
}
