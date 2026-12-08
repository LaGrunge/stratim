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
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// MaxPullsPerRepo are the open pull requests of a repo read from its
	// forge at most.
	MaxPullsPerRepo = 300
	// One read of the forge asks for pullsPerPage pull requests; a forge
	// may give fewer, up to its own page size.
	pullsPerPage = 100
	// PullsTTL is how long the open pull requests of a repo read from its
	// forge are told before they are read again, in the background.
	PullsTTL = time.Minute
	// A forge that did not answer is asked again after pullsFailTTL at the
	// earliest.
	pullsFailTTL = 10 * time.Second
	// One read of the open pull requests of a repo takes pullsTimeout at
	// most.
	pullsTimeout = 15 * time.Second
	// A repo nobody asked for in pullsIdle is no longer read; its pull
	// requests are forgotten.
	pullsIdle = 30 * time.Minute
	// At most pullsReaders reads of forges run at once.
	pullsReaders = 4
	// PullsStale is how long after the last read that succeeded a list of
	// pull requests is still told without the error of the reads since.
	PullsStale = 10 * time.Minute
	// MaxWarmRepos are the active repos read on start at most.
	MaxWarmRepos = 200
)

// StaleError is the error of the reads of a repo's pull requests that
// failed since ReadAt, longer ago than PullsStale: the list told with it is
// of then.
type StaleError struct {
	Err    error
	ReadAt time.Time
}

func (e *StaleError) Error() string {
	return "the pull requests are of " + e.ReadAt.UTC().Format(time.RFC3339) + ": " + e.Err.Error()
}

func (e *StaleError) Unwrap() error { return e.Err }

// ErrWarming tells that the open pull requests of a repo are read from its
// forge for the first time: they are told once read.
var ErrWarming = errors.New("the open pull requests are read for the first time")

// PageReader reads a page of the open pull requests of a repo, as
// forge.Forge.PullRequests does.
type PageReader func(ctx context.Context, st store.Store, repo *model.Repo, page, perPage int) ([]*model.PullRequest, error)

// PullSource tells the open pull requests of repos from memory, never
// waiting for a forge: they are read in the background, once a repo is
// asked for, again after the TTL while it is asked for, and at once when a
// webhook tells they changed. One read of a repo at a time.
type PullSource struct {
	read    PageReader
	ttl     time.Duration
	failTTL time.Duration
	timeout time.Duration
	idle    time.Duration
	now     func() time.Time
	// changed is told the repos whose open pull requests changed
	changed func(repoID int64)
	slots   chan struct{}

	mu      sync.Mutex
	base    context.Context
	entries map[int64]*pullEntry
	wg      sync.WaitGroup
}

type pullEntry struct {
	repo *model.Repo
	st   store.Store
	// asked is when the repo was last asked for; zero for a repo only
	// warmed, never asked for: it is read once and not again
	asked time.Time
	// readAt is when the last read ended; zero before one did
	readAt time.Time
	// ok tells pulls are of a read that succeeded, at okAt; err is the
	// last read's
	ok    bool
	okAt  time.Time
	pulls []*model.PullRequest
	err   error
	// reading tells a read is on its way
	reading bool
	// again tells the pull requests changed while it was: read once more
	again bool
}

// NewPullSource reads with read, again after ttl, after a failure no sooner
// than ttl and pullsFailTTL. Until Start the reads are of the background
// context.
func NewPullSource(read PageReader, ttl time.Duration) *PullSource {
	return &PullSource{
		read: read, ttl: ttl, failTTL: min(ttl, pullsFailTTL), timeout: pullsTimeout, idle: pullsIdle,
		now: time.Now, slots: make(chan struct{}, pullsReaders), base: context.Background(),
	}
}

// OnChange tells f the repos whose open pull requests changed, as read;
// set before Start.
func (p *PullSource) OnChange(f func(repoID int64)) { p.changed = f }

// ForgePages reads the open pull requests of a repo on its forge as the
// user of the repo, as the forge's page of them does.
func ForgePages(forgeOf func(*model.Repo) (forge.Forge, error)) PageReader {
	return func(ctx context.Context, st store.Store, repo *model.Repo, page, perPage int) ([]*model.PullRequest, error) {
		f, err := forgeOf(repo)
		if err != nil {
			return nil, err
		}
		user, err := st.GetUser(repo.UserID)
		if err != nil {
			return nil, err
		}
		forge.Refresh(ctx, f, st, user)
		return f.PullRequests(ctx, user, repo, &model.ListOptions{Page: page, PerPage: perPage})
	}
}

// Start reads the open pull requests of the active repos, MaxWarmRepos of
// them at most, and again those asked for once they are older than the
// TTL, until ctx ends.
func (p *PullSource) Start(ctx context.Context, st store.Store) {
	p.mu.Lock()
	p.base = ctx
	p.mu.Unlock()
	p.wg.Go(func() {
		repos, err := st.RepoListAll(true, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: MaxWarmRepos}})
		if err != nil {
			log.Error().Err(err).Msg("view: cannot list the repos to read the pull requests of")
		}
		for _, repo := range repos {
			p.warm(st, repo)
		}
		tick := time.NewTicker(max(p.failTTL, time.Second))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				p.sweep()
			}
		}
	})
}

// Wait waits for the reads to end, once the context of Start ended.
func (p *PullSource) Wait() { p.wg.Wait() }

// Open are the open pull requests of the repo, MaxPullsPerRepo at most, as
// last read; ErrWarming before the first read ended, or the error of the
// last read when none succeeded. When the reads failed for longer than
// PullsStale the list read before comes with the error of the last one. It never waits for the forge: a repo not
// read yet, or read longer ago than the TTL, is read in the background.
func (p *PullSource) Open(st store.Store, repo *model.Repo) ([]*model.PullRequest, error) {
	e := p.touch(st, repo)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case e.ok && e.err != nil && p.now().Sub(e.okAt) >= PullsStale:
		return e.pulls, &StaleError{Err: e.err, ReadAt: e.okAt}
	case e.ok:
		return e.pulls, nil
	case e.err != nil:
		return nil, e.err
	default:
		return nil, ErrWarming
	}
}

// Changed tells that the open pull requests of the repo changed, as a
// webhook tells: they are read again at once, if the repo is asked for.
func (p *PullSource) Changed(repoID int64) {
	p.mu.Lock()
	e, ok := p.entries[repoID]
	if !ok {
		p.mu.Unlock()
		return
	}
	if e.reading {
		e.again = true
		p.mu.Unlock()
		return
	}
	e.reading = true
	p.mu.Unlock()
	p.goRefresh(e)
}

// goRefresh reads a repo in the background; reading is set.
func (p *PullSource) goRefresh(e *pullEntry) {
	p.wg.Go(func() { p.refresh(e) })
}

// warm reads a repo once, as Start does, without counting it asked for:
// unless asked for, it is not read again, and forgotten after the idle
// time.
func (p *PullSource) warm(st store.Store, repo *model.Repo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = make(map[int64]*pullEntry)
	}
	if _, ok := p.entries[repo.ID]; ok {
		return
	}
	e := &pullEntry{repo: repo, st: st, reading: true}
	p.entries[repo.ID] = e
	p.goRefresh(e)
}

// touch records the repo asked for, and reads it in the background when
// it is due: never read, or read longer ago than the TTL (or failTTL after a
// failure).
func (p *PullSource) touch(st store.Store, repo *model.Repo) *pullEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = make(map[int64]*pullEntry)
	}
	e, ok := p.entries[repo.ID]
	if !ok {
		e = &pullEntry{}
		p.entries[repo.ID] = e
	}
	e.repo, e.st, e.asked = repo, st, p.now()
	if p.dueLocked(e) {
		e.reading = true
		p.goRefresh(e)
	}
	return e
}

// dueLocked tells whether a repo is to be read now.
func (p *PullSource) dueLocked(e *pullEntry) bool {
	if e.reading {
		return false
	}
	if e.readAt.IsZero() {
		return true
	}
	ttl := p.ttl
	if e.err != nil {
		ttl = p.failTTL
	}
	return p.now().Sub(e.readAt) >= ttl
}

// sweep reads again the repos asked for that are due, and forgets those
// nobody asked for in a while.
func (p *PullSource) sweep() {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for id, e := range p.entries {
		switch {
		case e.reading:
		case e.asked.IsZero(): // warmed only
			if now.Sub(e.readAt) >= p.idle {
				delete(p.entries, id)
			}
		case now.Sub(e.asked) >= p.idle:
			delete(p.entries, id)
		case p.dueLocked(e):
			e.reading = true
			p.goRefresh(e)
		}
	}
}

// refresh reads the open pull requests of a repo, pullsReaders at once,
// and tells when they changed. It reads of the context the source started
// with, not of a request's: the read outlives the request that asked.
//
//nolint:contextcheck,nolintlint // the read must outlive the request; the directive keeps contextcheck from its callers
func (p *PullSource) refresh(e *pullEntry) {
	p.mu.Lock()
	base, repo, st := p.base, e.repo, e.st
	p.mu.Unlock()
	select {
	case p.slots <- struct{}{}:
	case <-base.Done():
		p.mu.Lock()
		e.reading = false
		p.mu.Unlock()
		return
	}
	pulls, err := p.readSafely(base, st, repo)
	<-p.slots

	p.mu.Lock()
	var changed bool
	if err != nil {
		level := zerolog.DebugLevel
		if e.err == nil { // ok, or not read, to failing: told once
			level = zerolog.WarnLevel
		}
		log.WithLevel(level).Err(err).Int64("repo", repo.ID).Msg("view: the forge did not list the pull requests of a repo")
		changed = !e.ok && e.err == nil // the first read failed
	} else {
		if e.err != nil && !e.readAt.IsZero() {
			log.Info().Int64("repo", repo.ID).Msg("view: the forge lists the pull requests of a repo again")
		}
		changed = !e.ok || !samePulls(e.pulls, pulls)
		e.ok, e.okAt, e.pulls = true, p.now(), pulls
	}
	e.err, e.readAt = err, p.now()
	again := e.again
	e.again = false
	e.reading = again
	p.mu.Unlock()
	if changed && p.changed != nil {
		p.changed(repo.ID)
	}
	if again {
		p.refresh(e)
	}
}

// readSafely reads the open pull requests of a repo within the timeout; a
// panic of the forge's client is an error of the read, not the end of the
// server.
func (p *PullSource) readSafely(base context.Context, st store.Store, repo *model.Repo) (pulls []*model.PullRequest, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Error().Int64("repo", repo.ID).Interface("panic", r).Str("stack", string(debug.Stack())).
				Msg("view: a read of the pull requests of a repo panicked")
			pulls, err = nil, fmt.Errorf("the read of the pull requests panicked: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(base, p.timeout)
	defer cancel()
	return readAllPulls(ctx, st, p.read, repo)
}

// samePulls tells whether two reads of open pull requests tell the same.
func samePulls(a, b []*model.PullRequest) bool {
	return slices.EqualFunc(a, b, func(x, y *model.PullRequest) bool { return *x == *y })
}

// readAllPulls reads the pages of open pull requests until one is empty,
// MaxPullsPerRepo of them at most: a forge may give fewer to a page than
// asked. A forge that cannot list them lists none.
func readAllPulls(ctx context.Context, st store.Store, read PageReader, repo *model.Repo) ([]*model.PullRequest, error) {
	var all []*model.PullRequest
	for page := 1; len(all) < MaxPullsPerRepo; page++ {
		pulls, err := read(ctx, st, repo, page, pullsPerPage)
		if errors.Is(err, forge_types.ErrNotImplemented) {
			return all, nil
		}
		if err != nil {
			return nil, err
		}
		if len(pulls) == 0 {
			break
		}
		all = append(all, pulls...)
	}
	if len(all) > MaxPullsPerRepo {
		all = all[:MaxPullsPerRepo]
	}
	return all, nil
}
