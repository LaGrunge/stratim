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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func newTestBoard(t *testing.T, hub *events.Hub) (*Board, *clock) {
	t.Helper()
	st := mocks.NewMockStore(t)
	st.On("GetRepo", mock.Anything).Return(nil, errors.New("not in this test")).Maybe()
	b := NewBoard(hub, st, nil)
	c := &clock{at: time.Unix(1_800_000_000, 0)}
	b.now, b.backoff = c.now, time.Millisecond
	return b, c
}

// keepHeads keeps rows of the heads of a repo, fresh.
func keepHeads(b *Board, repo *model.Repo) *boardEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(repo)
	e.heads = kept[[]headRow]{rows: []headRow{}, has: true, at: b.now(), key: repo.Branch}
	return e
}

// TestBoardMissedEvents: a subscription ended as too slow is made again;
// until it is, nothing kept answers, and every row kept is read again.
func TestBoardMissedEvents(t *testing.T) {
	hub := events.NewHub(events.Options{QueueLimit: 1})
	b, _ := newTestBoard(t, hub)
	repo := &model.Repo{ID: 1, Branch: "main"}
	sub := b.subscribe()
	e := keepHeads(b, repo)
	hub.Append(events.Event{RepoID: 9}, events.Event{RepoID: 9}, events.Event{RepoID: 9})
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	go b.take(ctx, sub)

	require.Eventually(t, func() bool {
		id, live := b.Seen()
		return live && id == hub.Head()
	}, 5*time.Second, time.Millisecond, "subscribed again, from the head")
	b.mu.Lock()
	defer b.mu.Unlock()
	assert.Positive(t, e.heads.want, "the rows kept are stale")
	assert.True(t, b.dirty[repo.ID], "and read again")
}

// TestBoardHeadsKey: rows of the heads read of another default branch, or
// older than the stale time, do not answer.
func TestBoardHeadsKey(t *testing.T) {
	b, c := newTestBoard(t, events.NewHub(events.Options{}))
	b.live = true
	repo := &model.Repo{ID: 1, Branch: "main"}
	e := keepHeads(b, repo)
	assert.True(t, e.heads.fresh("main", c.now(), b.stale))
	assert.False(t, e.heads.fresh("dev", c.now(), b.stale), "the default branch changed")
	c.add(b.stale)
	assert.False(t, e.heads.fresh("main", c.now(), b.stale), "too old")
}

// TestBoardAge: only the repos asked for lately are read again in the
// background; those nobody asked for in a while are forgotten.
func TestBoardAge(t *testing.T) {
	b, c := newTestBoard(t, events.NewHub(events.Options{}))
	keepHeads(b, &model.Repo{ID: 1})
	c.add(b.hot)
	keepHeads(b, &model.Repo{ID: 2})
	b.age()
	b.mu.Lock()
	assert.False(t, b.dirty[1], "not asked for lately: left to age")
	assert.True(t, b.dirty[2], "asked for lately: read again")
	b.mu.Unlock()

	c.add(b.idle)
	b.age()
	b.mu.Lock()
	defer b.mu.Unlock()
	assert.Empty(t, b.repos, "forgotten")
}
