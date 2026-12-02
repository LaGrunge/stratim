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
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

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
	// forge are kept by default.
	PullsTTL = time.Minute
	// A forge that did not answer is not asked again for pullsFailTTL at
	// most.
	pullsFailTTL = 10 * time.Second
	// One read of the open pull requests of a repo takes pullsTimeout at
	// most.
	pullsTimeout = 15 * time.Second
)

// PageReader reads a page of the open pull requests of a repo, as
// forge.Forge.PullRequests does.
type PageReader func(ctx context.Context, st store.Store, repo *model.Repo, page, perPage int) ([]*model.PullRequest, error)

// PullSource gives the open pull requests of repos read from their forges,
// keeping them for a while: one read of a repo at a time, the readers of it
// waiting on that one.
type PullSource struct {
	read    PageReader
	ttl     time.Duration
	failTTL time.Duration
	timeout time.Duration

	mu      sync.Mutex
	entries map[int64]pullEntry
	reads   singleflight.Group
}

type pullEntry struct {
	at    time.Time
	pulls []*model.PullRequest
	err   error
}

// NewPullSource reads with read and keeps what it read for ttl, a failure
// for no longer than ttl and pullsFailTTL.
func NewPullSource(read PageReader, ttl time.Duration) *PullSource {
	return &PullSource{read: read, ttl: ttl, failTTL: min(ttl, pullsFailTTL), timeout: pullsTimeout}
}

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

// Open are the open pull requests of the repo, MaxPullsPerRepo at most:
// from what was kept, or read page by page. The read is the source's own:
// a reader that leaves does not end it for the others waiting on it.
func (p *PullSource) Open(ctx context.Context, st store.Store, repo *model.Repo) ([]*model.PullRequest, error) {
	p.mu.Lock()
	entry, ok := p.entries[repo.ID]
	p.mu.Unlock()
	if ok {
		age := time.Since(entry.at)
		switch {
		case entry.err == nil && age < p.ttl:
			return entry.pulls, nil
		case entry.err != nil && age < p.failTTL:
			return nil, entry.err
		}
	}
	v, err, _ := p.reads.Do(strconv.FormatInt(repo.ID, 10), func() (any, error) {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.timeout)
		defer cancel()
		pulls, err := readAllPulls(readCtx, st, p.read, repo)
		p.mu.Lock()
		if p.entries == nil {
			p.entries = make(map[int64]pullEntry)
		}
		p.entries[repo.ID] = pullEntry{at: time.Now(), pulls: pulls, err: err}
		p.mu.Unlock()
		return pulls, err
	})
	if err != nil {
		return nil, err
	}
	pulls, _ := v.([]*model.PullRequest)
	return pulls, nil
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
