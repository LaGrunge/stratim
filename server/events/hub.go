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

package events

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

const (
	// DefaultBufferSize is how many of the latest events are kept for replay.
	DefaultBufferSize = 10000
	// MaxBufferSize is the most events that can be kept for replay.
	MaxBufferSize = 100000
	// DefaultQueueLimit bounds the events queued for one subscriber.
	DefaultQueueLimit = 1000
)

// ErrTooSlow ends a subscription that fell DefaultQueueLimit events behind.
// The subscriber can subscribe again from the last event it got.
var ErrTooSlow = errors.New("subscriber does not keep up with the events")

// CheckBufferSize tells whether n events can be kept for replay.
func CheckBufferSize(n int) error {
	if n < 1 || n > MaxBufferSize {
		return fmt.Errorf("the events kept for replay must be between 1 and %d, not %d", MaxBufferSize, n)
	}
	return nil
}

// Record is an event as the hub keeps it: the event and its JSON.
type Record struct {
	Event Event
	// Data is the event's JSON.
	Data []byte
	// At is when the hub took the event, on its clock.
	At time.Time
}

// Delivered observes the time from the hub taking the event to now, when
// it was written to a subscriber.
func (r *Record) Delivered(now time.Time) {
	sli.Since(sli.StateToEvent, r.At, now)
}

// Filter selects the events a subscriber gets. A zero field selects all.
type Filter struct {
	RepoIDs     []int64
	Branch      string
	PipelineID  int64
	MinSeverity Severity
	Types       []Type
	// FocusPipelineID is a pipeline whose events are selected whatever
	// their severity; the other fields select them as any other.
	FocusPipelineID int64
}

// Match tells whether the filter selects the event.
func (f *Filter) Match(e *Event) bool {
	return (e.Severity >= f.MinSeverity || f.FocusPipelineID != 0 && f.FocusPipelineID == e.PipelineID) &&
		(len(f.RepoIDs) == 0 || slices.Contains(f.RepoIDs, e.RepoID)) &&
		(f.Branch == "" || f.Branch == e.Branch) &&
		(f.PipelineID == 0 || f.PipelineID == e.PipelineID) &&
		(len(f.Types) == 0 || slices.Contains(f.Types, e.Type))
}

// Cursor is where a subscription starts: live only when not Set, with
// every event kept when Oldest, else after the event with ID.
type Cursor struct {
	ID     int64
	Set    bool
	Oldest bool
}

// Start is how a subscription starts.
type Start struct {
	// Epoch is the hub's: see Hub.Epoch.
	Epoch int64
	// Head is the id of the newest event, Oldest of the oldest kept: Head+1
	// when none is.
	Head, Oldest int64
	// Resume is where the subscription goes on from: the cursor when its
	// events are replayed, else Head. A subscriber that subscribes again from
	// it misses nothing in between.
	Resume int64
	// Replay are the events after the cursor the filter selects.
	Replay []Record
	// Reset, if set, says the events after the cursor are not all kept any
	// more: none is replayed, and the subscriber has to load the current
	// state.
	Reset ResetReason
}

// Options configure a hub; zero fields take the defaults.
type Options struct {
	// BufferSize is how many events are kept for replay, at most
	// MaxBufferSize.
	BufferSize   int
	MaxPipelines int
	QueueLimit   int
	// Enrich, if set, completes each event before it gets its id, e.g. with
	// what made a step fail. It is called in the order of the events.
	Enrich func(*Event)
	// Now is the clock, time.Now by default.
	Now func() time.Time
	// Recorders are told of each event appended, such as an EndIndex.
	Recorders []Recorder
}

// Hub makes the events of the pipeline snapshots it observes, keeps the
// latest of them and hands them to its subscribers.
//
// Event ids follow each other from the microsecond the hub was made, so they
// keep growing across restarts of the server, and a cursor from before one is
// told by being older than the first id.
type Hub struct {
	// observing orders Observe: diffing, enriching and appending the events
	// of one snapshot before those of the next.
	observing sync.Mutex
	differ    *Differ
	enrich    func(*Event)

	mu         sync.Mutex
	ring       *ring
	subs       map[*Subscription]struct{}
	firstID    int64
	nextID     int64
	bufferSize int
	queueLimit int
	now        func() time.Time
	recorders  []Recorder
}

// NewHub makes a hub. A buffer size beyond MaxBufferSize is cut to it.
func NewHub(o Options) *Hub {
	if o.BufferSize <= 0 {
		o.BufferSize = DefaultBufferSize
	}
	o.BufferSize = min(o.BufferSize, MaxBufferSize)
	if o.QueueLimit <= 0 {
		o.QueueLimit = DefaultQueueLimit
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	started := o.Now()
	first := started.UnixMicro()
	return &Hub{
		differ:     NewDiffer(o.MaxPipelines, started),
		enrich:     o.Enrich,
		ring:       newRing(o.BufferSize),
		subs:       make(map[*Subscription]struct{}),
		firstID:    first,
		nextID:     first,
		bufferSize: o.BufferSize,
		queueLimit: o.QueueLimit,
		now:        o.Now,
		recorders:  o.Recorders,
	}
}

// Observe takes the next snapshot of a pipeline: the pipeline with its
// workflows and their steps. Its events are enriched and appended. It never
// waits for a subscriber.
func (h *Hub) Observe(repo *model.Repo, pipeline *model.Pipeline) {
	h.observing.Lock()
	defer h.observing.Unlock()

	events := h.differ.Observe(repo, pipeline, h.now())
	if h.enrich != nil {
		for i := range events {
			h.enrich(&events[i])
		}
	}
	h.Append(events...)
}

// Store reads the pipelines that run, for Seed.
type Store interface {
	PipelinesRunning(afterID int64, limit int) ([]*model.Pipeline, error)
	WorkflowTrees(pipelineIDs ...int64) (map[int64][]*model.Workflow, error)
}

// seedPage is how many pipelines Seed reads at once.
const seedPage = 200

// Seed has the hub know the pipelines that ran as the server started, so that the first
// change of each is an event. It is called before agents are served, and makes no event.
func (h *Hub) Seed(s Store) error {
	h.observing.Lock()
	defer h.observing.Unlock()
	for after := int64(0); ; {
		pipelines, err := s.PipelinesRunning(after, seedPage)
		if err != nil {
			return fmt.Errorf("list the pipelines that run: %w", err)
		}
		if len(pipelines) == 0 {
			return nil
		}
		ids := make([]int64, len(pipelines))
		for i, p := range pipelines {
			ids[i] = p.ID
		}
		trees, err := s.WorkflowTrees(ids...)
		if err != nil {
			return fmt.Errorf("read the workflows of the pipelines that run: %w", err)
		}
		for _, p := range pipelines {
			p.Workflows = trees[p.ID]
			h.differ.Seed(p, h.now())
		}
		after = ids[len(ids)-1]
	}
}

// Append gives the events their ids, keeps them and hands them to the
// subscribers whose filter selects them.
func (h *Hub) Append(events ...Event) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, e := range events {
		e.V = SchemaVersion
		e.ID = h.nextID
		data, err := Encode(e)
		if err != nil {
			log.Error().Err(err).Str("type", string(e.Type)).Msg("events: cannot encode an event")
			continue
		}
		h.nextID++
		rec := Record{Event: e, Data: data, At: h.now()}
		h.ring.push(rec)
		for _, r := range h.recorders {
			r.Record(&rec)
		}
		for s := range h.subs {
			if s.filter.Match(&rec.Event) {
				s.enqueue(rec)
			}
		}
	}
}

// DropExcerpts takes the lines of the log out of the events kept of the step and not
// handed out yet, those of its attempts up to the one given: its log is deleted. The
// events stay, with their ids.
func (h *Hub) DropExcerpts(stepID int64, through int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	through = max(through, 1)
	drop := func(r *Record) {
		e := r.Event
		if e.StepID != stepID || max(e.Attempt, 1) > through || e.Cause == nil || len(e.Cause.Excerpt) == 0 {
			return
		}
		cause := *e.Cause // others may read that of the event
		cause.Excerpt = nil
		e.Cause = &cause
		data, err := Encode(e)
		if err != nil {
			log.Error().Err(err).Str("type", string(e.Type)).Msg("events: cannot encode an event without its excerpt")
			e.Cause, data = nil, []byte("{}")
		}
		r.Event, r.Data = e, data
	}
	h.ring.after(-1, drop)
	for s := range h.subs {
		s.mu.Lock()
		for i := range s.queue {
			drop(&s.queue[i])
		}
		s.mu.Unlock()
	}
}

// Now is the time on the clock of the hub, that of its records.
func (h *Hub) Now() time.Time { return h.now() }

// Head is the id of the newest event; the one before the first event when
// there is none yet. A state read from the store after Head has every
// change of the events up to it: a change is in the store before its event
// is in the hub.
func (h *Hub) Head() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nextID - 1
}

// Epoch is the id the events of the hub start after: the events of a server
// that restarted start after a greater one.
func (h *Hub) Epoch() int64 { return h.firstID - 1 }

// Kept is how many of the latest events the hub keeps for replay.
func (h *Hub) Kept() int { return h.bufferSize }

// QueueLimit is how many events may wait for one subscriber before it is
// ended as too slow.
func (h *Hub) QueueLimit() int { return h.queueLimit }

// Subscribe starts a subscription at the cursor. The events after the cursor
// are in the start, the ones after them come from the subscription; none is
// missed or repeated between them. The subscription ends with Close.
func (h *Hub) Subscribe(f Filter, c Cursor) (*Subscription, Start) {
	h.mu.Lock()
	defer h.mu.Unlock()

	start := Start{Epoch: h.Epoch(), Head: h.nextID - 1, Oldest: h.nextID}
	if oldest, ok := h.ring.oldest(); ok {
		start.Oldest = oldest
	}
	start.Resume = start.Head

	replayAfter := int64(-1) // none
	switch {
	case !c.Set:
	case c.Oldest:
		replayAfter = start.Oldest - 1
	case c.ID < h.firstID-1:
		start.Reset = ResetRestart
	case c.ID > start.Head:
		start.Reset = ResetInvalid
	case c.ID < start.Oldest-1:
		start.Reset = ResetExpired
	default:
		replayAfter = c.ID
	}
	if replayAfter >= 0 {
		start.Resume = replayAfter
		h.ring.after(replayAfter, func(r *Record) {
			if f.Match(&r.Event) {
				start.Replay = append(start.Replay, *r)
			}
		})
	}

	s := &Subscription{hub: h, filter: f, limit: h.queueLimit, wake: make(chan struct{}, 1)}
	h.subs[s] = struct{}{}
	return s, start
}

// Subscribers is how many subscriptions are open.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Subscription gets the events its filter selects, in order.
type Subscription struct {
	hub    *Hub
	filter Filter
	limit  int

	mu        sync.Mutex
	queue     []Record
	overflown bool
	wake      chan struct{}
}

func (s *Subscription) enqueue(r Record) {
	s.mu.Lock()
	switch {
	case s.overflown:
	case len(s.queue) >= s.limit:
		s.overflown = true
		s.queue = nil
	default:
		s.queue = append(s.queue, r)
	}
	s.mu.Unlock()

	select {
	case s.wake <- struct{}{}:
	default: // a wake-up is pending
	}
}

// Next waits for the next event. It returns ErrTooSlow once the subscriber
// fell too far behind, and the context's error once it is done.
func (s *Subscription) Next(ctx context.Context) (Record, error) {
	for {
		if r, ok, err := s.TryNext(); ok || err != nil {
			return r, err
		}
		select {
		case <-ctx.Done():
			return Record{}, ctx.Err()
		case <-s.wake:
		}
	}
}

// Wake returns a channel that is ready when an event may be queued; Next
// after it does not block if one is. Callers that wait for other things too
// use it with TryNext.
func (s *Subscription) Wake() <-chan struct{} {
	return s.wake
}

// TryNext takes the next queued event without waiting: false if there is
// none, ErrTooSlow once the subscriber fell too far behind.
func (s *Subscription) TryNext() (Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.overflown {
		return Record{}, false, ErrTooSlow
	}
	if len(s.queue) == 0 {
		return Record{}, false, nil
	}
	r := s.queue[0]
	s.queue[0] = Record{}
	s.queue = s.queue[1:]
	return r, true, nil
}

// Position is where a cursor at the id given can be moved without missing an
// event of the subscription: past the events the buffer no longer keeps, if
// no event is queued for it. A subscriber that was handed all its events up
// to the id given lost none of the ones dropped.
func (s *Subscription) Position(id int64) int64 {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	oldest, ok := s.hub.ring.oldest()
	if !ok || len(s.queue) > 0 || s.overflown {
		return id
	}
	return max(id, oldest-1)
}

// Close ends the subscription.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	delete(s.hub.subs, s)
	s.hub.mu.Unlock()
}
