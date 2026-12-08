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
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// The events of a repo that come within boardSettle of each other are
	// taken together: its rows are read again once after them.
	boardSettle = 100 * time.Millisecond
	// The rows of a repo are read again every boardRefresh even without an
	// event: a cron or the default branch may change without one.
	boardRefresh = 30 * time.Second
	// The rows of a repo nobody asked for in boardIdle are forgotten.
	boardIdle = 10 * time.Minute
)

// Board keeps what the open pull requests and the heads of each repo asked
// for tell, as read from the store, and reads them again in the background
// after the events of the repo, so that a request reads none of them. The
// rows a request gets are as they were after the events up to Seen.
type Board struct {
	hub     *events.Hub
	settle  time.Duration
	refresh time.Duration
	idle    time.Duration
	now     func() time.Time

	mu sync.Mutex
	// seen is the newest event taken: the rows kept have the changes of
	// the events up to it
	seen  int64
	live  bool
	repos map[int64]*boardEntry
	dirty map[int64]bool
	kick  chan struct{}
	reads singleflight.Group
}

// boardEntry are the rows kept of a repo.
type boardEntry struct {
	// ver counts the changes of the repo; rows read at an older one are
	// stale
	ver   uint64
	asked time.Time
	// what reads them again: the repo, the store and the source of pull
	// requests of the last request
	repo  *model.Repo
	st    store.Store
	pulls *PullSource

	pullRows *repoPulls
	pullVer  uint64
	headRows []headRow
	headVer  uint64
}

// NewBoard makes a board of the events of the hub; it keeps nothing until
// Start.
func NewBoard(hub *events.Hub) *Board {
	return &Board{
		hub: hub, settle: boardSettle, refresh: boardRefresh, idle: boardIdle, now: time.Now,
		repos: make(map[int64]*boardEntry), dirty: make(map[int64]bool), kick: make(chan struct{}, 1),
	}
}

// Start takes the events of the hub and reads the rows of the repos they
// change again, until ctx ends.
func (b *Board) Start(ctx context.Context) {
	sub := b.subscribe()
	go b.take(ctx, sub)
	go b.work(ctx)
}

// subscribe subscribes to the hub from its head: every row kept before is
// stale, as events may have been missed.
func (b *Board) subscribe() *events.Subscription {
	sub, start := b.hub.Subscribe(events.Filter{}, events.Cursor{})
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seen, b.live = start.Head, true
	for id, e := range b.repos {
		e.ver++
		b.dirty[id] = true
	}
	return sub
}

// take takes the events in order: each makes the rows of its repo stale.
// A subscription ended as too slow is made again.
func (b *Board) take(ctx context.Context, sub *events.Subscription) {
	defer func() { sub.Close() }()
	for {
		rec, err := sub.Next(ctx)
		if ctx.Err() != nil {
			b.mu.Lock()
			b.live = false
			b.mu.Unlock()
			return
		}
		if err != nil {
			log.Warn().Err(err).Msg("view: the board missed events; reading every repo again")
			sub.Close()
			sub = b.subscribe()
			b.poke()
			continue
		}
		b.mu.Lock()
		if e, ok := b.repos[rec.Event.RepoID]; ok {
			e.ver++
			b.dirty[rec.Event.RepoID] = true
		}
		b.seen = rec.Event.ID
		b.mu.Unlock()
		b.poke()
	}
}

// Changed makes the rows of a repo stale, as a change without an event does:
// its open pull requests read from the forge.
func (b *Board) Changed(repoID int64) {
	b.mu.Lock()
	if e, ok := b.repos[repoID]; ok {
		e.ver++
		b.dirty[repoID] = true
	}
	b.mu.Unlock()
	b.poke()
}

func (b *Board) poke() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// Seen is the newest event the rows kept have the changes of; false while
// the board takes no events, when nothing is kept.
func (b *Board) Seen() (int64, bool) {
	if b == nil {
		return 0, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seen, b.live
}

// work reads the stale rows again a moment after the events that made them
// so, and every row once in a while.
func (b *Board) work(ctx context.Context) {
	tick := time.NewTicker(b.refresh)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			b.age()
		case <-b.kick:
			select {
			case <-ctx.Done():
				return
			case <-time.After(b.settle):
			}
		}
		b.readDirty()
	}
}

// age makes every row stale, and forgets those nobody asked for in a while.
func (b *Board) age() {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for id, e := range b.repos {
		if now.Sub(e.asked) >= b.idle {
			delete(b.repos, id)
			delete(b.dirty, id)
			continue
		}
		e.ver++
		b.dirty[id] = true
	}
}

// readDirty reads the stale rows kept again.
func (b *Board) readDirty() {
	b.mu.Lock()
	type job struct {
		id    int64
		e     boardEntry
		pulls bool
		heads bool
	}
	jobs := make([]job, 0, len(b.dirty))
	for id := range b.dirty {
		if e, ok := b.repos[id]; ok && e.st != nil {
			jobs = append(jobs, job{id: id, e: *e, pulls: e.pullRows != nil, heads: e.headRows != nil})
		}
	}
	clear(b.dirty)
	b.mu.Unlock()
	for _, j := range jobs {
		if j.pulls {
			if _, err := b.pullsOf(j.e.st, j.e.repo, j.e.pulls, false); err != nil {
				log.Warn().Err(err).Int64("repo", j.id).Msg("view: cannot read the pull requests of a repo again")
			}
		}
		if j.heads {
			if _, err := b.headsOf(j.e.st, j.e.repo, false); err != nil {
				log.Warn().Err(err).Int64("repo", j.id).Msg("view: cannot read the heads of a repo again")
			}
		}
	}
}

// entry is the entry of a repo, made when first asked for.
func (b *Board) entry(st store.Store, repo *model.Repo, src *PullSource, ask bool) *boardEntry {
	e, ok := b.repos[repo.ID]
	if !ok {
		e = &boardEntry{}
		b.repos[repo.ID] = e
	}
	e.repo, e.st = repo, st
	if src != nil {
		e.pulls = src
	}
	if ask {
		e.asked = b.now()
	}
	return e
}

// pullsOf are the rows of the open pull requests of a repo: those kept, or
// read now and kept. Without a board they are read.
func (b *Board) pullsOf(st store.Store, repo *model.Repo, src *PullSource, ask bool) (*repoPulls, error) {
	if b == nil {
		return readPulls(st, repo, src)
	}
	b.mu.Lock()
	e := b.entry(st, repo, src, ask)
	if e.pullRows != nil && e.pullVer == e.ver && b.live {
		rows := e.pullRows
		b.mu.Unlock()
		return rows, nil
	}
	ver := e.ver
	b.mu.Unlock()
	v, err, _ := b.reads.Do("pulls/"+strconv.FormatInt(repo.ID, 10)+"/"+strconv.FormatUint(ver, 10), func() (any, error) {
		return readPulls(st, repo, src)
	})
	if err != nil {
		return nil, err
	}
	rows, _ := v.(*repoPulls)
	b.mu.Lock()
	if e.pullRows == nil || ver >= e.pullVer {
		e.pullRows, e.pullVer = rows, ver
	}
	b.mu.Unlock()
	return rows, nil
}

// headsOf are the rows of the default branch and the crons of a repo: those
// kept, or read now and kept. Without a board they are read.
func (b *Board) headsOf(st store.Store, repo *model.Repo, ask bool) ([]headRow, error) {
	if b == nil {
		return readHeads(st, repo)
	}
	b.mu.Lock()
	e := b.entry(st, repo, nil, ask)
	if e.headRows != nil && e.headVer == e.ver && b.live {
		rows := e.headRows
		b.mu.Unlock()
		return rows, nil
	}
	ver := e.ver
	b.mu.Unlock()
	v, err, _ := b.reads.Do("heads/"+strconv.FormatInt(repo.ID, 10)+"/"+strconv.FormatUint(ver, 10), func() (any, error) {
		return readHeads(st, repo)
	})
	if err != nil {
		return nil, err
	}
	rows, _ := v.([]headRow)
	b.mu.Lock()
	if e.headRows == nil || ver >= e.headVer {
		e.headRows, e.headVer = rows, ver
	}
	b.mu.Unlock()
	return rows, nil
}
