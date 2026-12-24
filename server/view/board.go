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
	"runtime/debug"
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
	// The rows of a repo asked for within boardHot are read again every
	// boardRefresh even without an event: a cron may change without one.
	boardRefresh = 30 * time.Second
	boardHot     = 2 * time.Minute
	// Rows older than boardStale are read again on the request that finds
	// them: those of a repo not asked for within boardHot.
	boardStale = 2 * boardRefresh
	// Rows read within boardLag answer though events of their repo came
	// since, as up to the event they were read at: a busy repo's events
	// keep coming faster than its rows are read again, and the UI reads a
	// list again no sooner than 1.5 s after an event that moves it.
	boardLag = time.Second
	// The rows of a repo nobody asked for in boardIdle are forgotten.
	boardIdle = 10 * time.Minute
	// At most boardReaders repos are read again at once.
	boardReaders = 4
	// The rows of boardWarm active repos at most are read when the board
	// starts.
	boardWarm = 200
	// A subscription ended as too slow is made again after boardBackoff,
	// twice as long each time in a row, boardBackoffMax at most.
	boardBackoff    = time.Second
	boardBackoffMax = 30 * time.Second
)

// Board keeps what the open pull requests and the heads of each repo asked
// for tell, as read from the store, and reads them again in the background
// after the events of the repo, so that a request reads none of them. The
// rows a request gets are as they were after the events up to Seen.
type Board struct {
	hub     *events.Hub
	st      store.Store
	settle  time.Duration
	refresh time.Duration
	hot     time.Duration
	stale   time.Duration
	lag     time.Duration
	idle    time.Duration
	backoff time.Duration
	now     func() time.Time

	mu sync.Mutex
	// seen is the newest event taken: the rows kept have the changes of
	// the events up to it
	seen  int64
	live  bool
	repos map[int64]*boardEntry
	dirty map[int64]bool
	// trees are the workflows trees kept, by pipeline (trees.go)
	trees        map[int64]*treeEntry
	dirtyTrees   map[int64]bool
	treeSteps    int
	maxTreeSteps int
	kick         chan struct{}
	reads        singleflight.Group
	wg           sync.WaitGroup
}

// kept are rows of one kind kept of a repo. Its want counts the changes of
// the repo that change them: rows read at an older one are stale.
type kept[T any] struct {
	rows T
	has  bool
	ver  uint64
	want uint64
	// at is when they were read; key what they were read of that a request
	// may tell changed, as the default branch for the heads
	at  time.Time
	key string
	// seen is the newest event taken when they were read: they have the
	// changes of the events up to it
	seen int64
}

// fresh tells whether the rows answer a request for key at now.
func (k *kept[T]) fresh(key string, now time.Time, stale time.Duration) bool {
	return k.has && k.ver == k.want && k.key == key && now.Sub(k.at) < stale
}

// behind tells whether the rows, stale or not, were read of key within lag
// before now: they answer as up to the event they were read at.
func (k *kept[T]) behind(key string, now time.Time, lag time.Duration) bool {
	return k.has && k.key == key && now.Sub(k.at) < lag
}

// boardEntry are the rows kept of a repo.
type boardEntry struct {
	asked time.Time
	pulls kept[*repoPulls]
	heads kept[[]headRow]
}

// NewBoard makes a board of the events of the hub, reading the store; it
// keeps nothing until Start.
func NewBoard(hub *events.Hub, st store.Store) *Board {
	return &Board{
		hub: hub, st: st, settle: boardSettle, refresh: boardRefresh, hot: boardHot,
		stale: boardStale, lag: boardLag, idle: boardIdle, backoff: boardBackoff, now: time.Now,
		repos: make(map[int64]*boardEntry), dirty: make(map[int64]bool), kick: make(chan struct{}, 1),
		trees: make(map[int64]*treeEntry), dirtyTrees: make(map[int64]bool), maxTreeSteps: treeSteps,
	}
}

// Start takes the events of the hub and reads the rows of the repos they
// change again, until ctx ends. It reads the rows of the active repos
// first, for the first request to find them.
func (b *Board) Start(ctx context.Context) {
	sub := b.subscribe()
	b.wg.Go(func() { b.take(ctx, sub) })
	b.wg.Go(func() { b.work(ctx) })
	b.wg.Go(func() { b.warm(ctx) })
}

// warm reads the pull requests and the heads of the active repos, as if asked for
// now.
func (b *Board) warm(ctx context.Context) {
	repos, err := b.st.RepoListAll(true, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: boardWarm}})
	if err != nil {
		log.Error().Err(err).Msg("view: cannot list the repos to read the rows of")
		return
	}
	reads := make([]func(), 0, len(repos)+len(repos))
	for _, repo := range repos {
		reads = append(reads, func() {
			defer recoverRead("the board", repo.ID)
			if _, _, err := b.pullsOf(b.st, repo); err != nil {
				log.Warn().Err(err).Int64("repo", repo.ID).Msg("view: cannot read the pull requests of a repo")
			}
		})
	}
	for _, repo := range repos {
		reads = append(reads, func() {
			defer recoverRead("the board", repo.ID)
			if _, _, err := b.headsOf(b.st, repo); err != nil {
				log.Warn().Err(err).Int64("repo", repo.ID).Msg("view: cannot read the heads of a repo")
			}
		})
	}
	runAll(ctx, reads)
}

// runAll runs the reads, boardReaders at once, until ctx ends.
func runAll(ctx context.Context, reads []func()) {
	next := make(chan func(), len(reads))
	for _, read := range reads {
		next <- read
	}
	close(next)
	var wg sync.WaitGroup
	for range boardReaders {
		wg.Go(func() {
			for read := range next {
				if ctx.Err() != nil {
					return
				}
				read()
			}
		})
	}
	wg.Wait()
}

// Wait waits for the board's reads to end, once the context of Start
// ended.
func (b *Board) Wait() { b.wg.Wait() }

// subscribe subscribes to the hub from its head: every row kept before is
// stale, as events may have been missed.
func (b *Board) subscribe() *events.Subscription {
	sub, start := b.hub.Subscribe(events.Filter{}, events.Cursor{})
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seen, b.live = start.Head, true
	for id, e := range b.repos {
		e.pulls.want++
		e.heads.want++
		b.dirty[id] = true
	}
	// stale, read again when asked for: a burst of every tree would be
	// mostly of pipelines nobody looks at
	for _, e := range b.trees {
		e.tree.want++
	}
	return sub
}

// take takes the events in order: each makes the rows of its repo stale.
// A subscription ended as too slow is made again, after a while that grows
// while it keeps ending so.
func (b *Board) take(ctx context.Context, sub *events.Subscription) {
	defer func() { sub.Close() }()
	backoff := time.Duration(0)
	for {
		rec, err := sub.Next(ctx)
		if ctx.Err() != nil {
			b.mu.Lock()
			b.live = false
			b.mu.Unlock()
			return
		}
		if err != nil {
			sub.Close()
			b.mu.Lock()
			b.live = false // nothing kept answers until subscribed again
			b.mu.Unlock()
			backoff = min(max(backoff+backoff, b.backoff), boardBackoffMax)
			log.Warn().Err(err).Dur("after", backoff).Msg("view: the board missed events; reading every repo again")
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			sub = b.subscribe()
			b.poke()
			continue
		}
		backoff = 0
		b.mu.Lock()
		if e, ok := b.repos[rec.Event.RepoID]; ok {
			e.pulls.want++
			if rec.Event.Type != events.PullUpdated {
				e.heads.want++
			}
			b.dirty[rec.Event.RepoID] = true
		}
		if e, ok := b.trees[rec.Event.PipelineID]; ok {
			e.tree.want++
			// read again in the background only if asked for lately; else
			// when asked for
			if b.now().Sub(e.asked) < b.hot {
				b.dirtyTrees[rec.Event.PipelineID] = true
			}
		}
		b.seen = rec.Event.ID
		b.mu.Unlock()
		b.poke()
	}
}

// Changed makes the pull request rows of a repo stale, as a change without
// an event does: what its forge tells of them.
func (b *Board) Changed(repoID int64) {
	b.mu.Lock()
	if e, ok := b.repos[repoID]; ok {
		e.pulls.want++
		b.dirty[repoID] = true
	}
	b.mu.Unlock()
	b.poke()
}

// HeadsChanged makes the rows of the default branch and the crons of a repo
// stale, as a cron that could not start does, which is no event.
func (b *Board) HeadsChanged(repoID int64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if e, ok := b.repos[repoID]; ok {
		e.heads.want++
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
// so, and the rows of the repos asked for lately once in a while.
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
		b.readDirty(ctx)
	}
}

// age marks the repos asked for lately to be read again, and forgets those
// nobody asked for in a while. The rows of the others are left to age: a
// request finds them stale and reads them.
func (b *Board) age() {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for id, e := range b.repos {
		switch idle := now.Sub(e.asked); {
		case idle >= b.idle:
			delete(b.repos, id)
			delete(b.dirty, id)
		case idle < b.hot:
			b.dirty[id] = true
		}
	}
	for id, e := range b.trees {
		if now.Sub(e.asked) >= b.idle {
			b.forgetTree(id)
		}
	}
}

// readDirty reads again the rows of the repos marked, and the trees of
// the pipelines marked, boardReaders at once, until ctx ends. The repo is
// read again too: its default branch may have changed.
func (b *Board) readDirty(ctx context.Context) {
	b.mu.Lock()
	reads := make([]func(), 0, len(b.dirty)+len(b.dirtyTrees))
	for id := range b.dirty {
		reads = append(reads, func() { b.readAgain(id) })
	}
	for id := range b.dirtyTrees {
		reads = append(reads, func() { b.readTreeAgain(id) })
	}
	clear(b.dirty)
	clear(b.dirtyTrees)
	b.mu.Unlock()
	runAll(ctx, reads)
}

// readAgain reads again the rows kept of a repo.
func (b *Board) readAgain(id int64) {
	defer recoverRead("the board", id)
	b.mu.Lock()
	e, ok := b.repos[id]
	pulls, heads := ok && e.pulls.has, ok && e.heads.has
	b.mu.Unlock()
	if !pulls && !heads {
		return
	}
	repo, err := b.st.GetRepo(id)
	if err != nil {
		log.Warn().Err(err).Int64("repo", id).Msg("view: cannot read a repo of the board again")
		return
	}
	if pulls {
		if _, _, err := b.readPulls(repo); err != nil {
			log.Warn().Err(err).Int64("repo", id).Msg("view: cannot read the pull requests of a repo again")
		}
	}
	if heads {
		if _, _, err := b.readHeads(repo); err != nil {
			log.Warn().Err(err).Int64("repo", id).Msg("view: cannot read the heads of a repo again")
		}
	}
}

// recoverRead keeps a panic of a background read from ending the server.
func recoverRead(what string, id int64) {
	if r := recover(); r != nil {
		log.Error().Int64("id", id).Interface("panic", r).Str("stack", string(debug.Stack())).
			Msgf("view: a read of %s panicked", what)
	}
}

// entry is the entry of a repo, made when first asked for; asked for now.
func (b *Board) entry(repo *model.Repo) *boardEntry {
	e, ok := b.repos[repo.ID]
	if !ok {
		e = &boardEntry{}
		b.repos[repo.ID] = e
	}
	e.asked = b.now()
	return e
}

// pullsOf are the rows of the open pull requests of a repo: those kept, or
// read now and kept, with the newest event they have the changes of.
// Without a board they are read of st, as of no event.
func (b *Board) pullsOf(st store.Store, repo *model.Repo) (*repoPulls, int64, error) {
	if b == nil {
		rows, _, err := readPulls(st, repo, b.treesOf(st))
		return rows, 0, err
	}
	return held(b, repo, "", func(e *boardEntry) *kept[*repoPulls] { return &e.pulls }, b.readPulls)
}

// headsOf are the rows of the default branch and the crons of a repo: those
// kept, or read now and kept, with the newest event they have the changes
// of. Without a board they are read of st, as of no event.
func (b *Board) headsOf(st store.Store, repo *model.Repo) ([]headRow, int64, error) {
	if b == nil {
		rows, _, err := readHeads(st, repo, b.treesOf(st))
		return rows, 0, err
	}
	return held(b, repo, repo.Branch, func(e *boardEntry) *kept[[]headRow] { return &e.heads }, b.readHeads)
}

// held are the rows of a kind of a repo kept for key: fresh ones, as of the
// newest event taken; ones read lately, as of the event they were read at;
// else read now.
func held[T any](b *Board, repo *model.Repo, key string, of func(*boardEntry) *kept[T], read func(*model.Repo) (T, int64, error)) (T, int64, error) {
	b.mu.Lock()
	k, now := of(b.entry(repo)), b.now()
	switch {
	case b.live && k.fresh(key, now, b.stale):
		rows, seen := k.rows, b.seen
		b.mu.Unlock()
		return rows, seen, nil
	case b.live && k.behind(key, now, b.lag):
		rows, seen := k.rows, k.seen
		b.mu.Unlock()
		return rows, seen, nil
	}
	b.mu.Unlock()
	return read(repo)
}

func (b *Board) readPulls(repo *model.Repo) (*repoPulls, int64, error) {
	return keep(b, repo, "pulls", "", func(e *boardEntry) *kept[*repoPulls] { return &e.pulls }, func() (*repoPulls, int64, error) {
		return readPulls(b.st, repo, b.freshTrees())
	})
}

func (b *Board) readHeads(repo *model.Repo) ([]headRow, int64, error) {
	return keep(b, repo, "heads", repo.Branch, func(e *boardEntry) *kept[[]headRow] { return &e.heads }, func() ([]headRow, int64, error) {
		return readHeads(b.st, repo, b.freshTrees())
	})
}

// keep reads rows of a kind of a repo, one read of a version and key at a
// time, and keeps them unless rows of a newer version are kept already. It
// tells the newest event taken before the read began: they have its
// changes, or the older event read tells: the kept trees it used are as of
// it. A caller that joins a read in flight gets that read's event and time,
// not its own: the rows are as old as the read.
func keep[T any](b *Board, repo *model.Repo, kind, key string, of func(*boardEntry) *kept[T], read func() (T, int64, error)) (T, int64, error) {
	b.mu.Lock()
	var ver uint64
	if e, ok := b.repos[repo.ID]; ok {
		ver = of(e).want
	}
	b.mu.Unlock()
	type result struct {
		rows T
		seen int64
		at   time.Time
	}
	v, err, _ := b.reads.Do(kind+"/"+strconv.FormatInt(repo.ID, 10)+"/"+strconv.FormatUint(ver, 10)+"/"+key, func() (any, error) {
		b.mu.Lock()
		r := result{seen: b.seen}
		b.mu.Unlock()
		r.at = b.now()
		rows, upTo, err := read()
		r.rows, r.seen = rows, min(r.seen, upTo)
		return r, err
	})
	if err != nil {
		var none T
		return none, 0, err
	}
	r, _ := v.(result)
	b.mu.Lock()
	if e, ok := b.repos[repo.ID]; ok {
		k := of(e)
		if !k.has || ver > k.ver || (ver == k.ver && !r.at.Before(k.at)) {
			k.rows, k.has, k.ver, k.at, k.key, k.seen = r.rows, true, ver, r.at, key, r.seen
		}
	}
	b.mu.Unlock()
	return r.rows, r.seen, nil
}
