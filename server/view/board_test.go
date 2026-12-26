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
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

func newTestBoard(t *testing.T, hub *events.Hub) (*Board, *clock) {
	t.Helper()
	st := mocks.NewMockStore(t)
	st.On("GetRepo", mock.Anything).Return(nil, errors.New("not in this test")).Maybe()
	b := NewBoard(hub, st)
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

// TestBoardBehind: rows made stale by events of their repo still answer for
// a while, as of the event they were read at; then they are read again,
// and so are rows read of another default branch.
func TestBoardBehind(t *testing.T) {
	b, c := newTestBoard(t, events.NewHub(events.Options{}))
	b.live = true
	repo := &model.Repo{ID: 1, Branch: "main"}
	e := keepHeads(b, repo)
	e.heads.seen = 7
	reads := 0
	read := func(*model.Repo) ([]headRow, int64, error) {
		reads++
		return []headRow{}, 42, nil
	}
	of := func(e *boardEntry) *kept[[]headRow] { return &e.heads }

	b.seen = 9
	_, upTo, err := held(b, repo, "main", of, read)
	require.NoError(t, err)
	assert.Equal(t, int64(9), upTo, "fresh: as of the newest event taken")

	b.mu.Lock()
	e.heads.want++ // an event of the repo
	b.seen = 10
	b.mu.Unlock()
	_, upTo, err = held(b, repo, "main", of, read)
	require.NoError(t, err)
	assert.Equal(t, int64(7), upTo, "behind: as of the event they were read at")
	assert.Zero(t, reads, "nothing read")

	_, _, err = held(b, repo, "dev", of, read)
	require.NoError(t, err)
	assert.Equal(t, 1, reads, "another default branch is read")

	c.add(b.lag)
	_, upTo, err = held(b, repo, "main", of, read)
	require.NoError(t, err)
	assert.Equal(t, 2, reads, "too far behind: read again")
	assert.Equal(t, int64(42), upTo)
}

// TestBoardJoinedRead: a request that joins a read in flight, after an event
// the read began before, is told the read's event, not the newer one: the
// rows have not its changes.
func TestBoardJoinedRead(t *testing.T) {
	b, _ := newTestBoard(t, events.NewHub(events.Options{}))
	repo := &model.Repo{ID: 1, Branch: "main"}
	keepHeads(b, repo)
	b.seen = 5
	started, release := make(chan struct{}), make(chan struct{})
	read := func() ([]headRow, int64, error) { //nolint:unparam // as keep reads
		close(started)
		<-release
		return []headRow{}, math.MaxInt64, nil
	}
	of := func(e *boardEntry) *kept[[]headRow] { return &e.heads }
	leader := make(chan int64)
	go func() {
		_, seen, _ := keep(b, repo, "heads", "main", of, read)
		leader <- seen
	}()
	<-started
	b.mu.Lock()
	b.seen = 9 // an event of another repo: the version stays, the read is joined
	b.mu.Unlock()
	joined := make(chan int64)
	go func() {
		_, seen, _ := keep(b, repo, "heads", "main", of, func() ([]headRow, int64, error) {
			t.Error("read again, not joined")
			return nil, 0, nil
		})
		joined <- seen
	}()
	time.Sleep(20 * time.Millisecond) // the joiner waits in the read before it ends
	close(release)
	assert.Equal(t, int64(5), <-leader)
	assert.Equal(t, int64(5), <-joined, "as of the read's event")
	b.mu.Lock()
	defer b.mu.Unlock()
	assert.Equal(t, int64(5), b.repos[1].heads.seen)
}

// TestBoardKeepBound: rows made of kept trees older than the newest event
// are kept and told as of the trees' event, not the newer one.
func TestBoardKeepBound(t *testing.T) {
	b, _ := newTestBoard(t, events.NewHub(events.Options{}))
	repo := &model.Repo{ID: 1, Branch: "main"}
	keepHeads(b, repo)
	b.seen = 9
	of := func(e *boardEntry) *kept[[]headRow] { return &e.heads }
	_, seen, err := keep(b, repo, "heads", "main", of, func() ([]headRow, int64, error) { return []headRow{}, 3, nil })
	require.NoError(t, err)
	assert.Equal(t, int64(3), seen)
	b.mu.Lock()
	defer b.mu.Unlock()
	assert.Equal(t, int64(3), b.repos[1].heads.seen, "kept as of the trees' event")
}

// TestBoardWarm: a board that starts reads the rows of the active repos before anybody asks for them.
func TestBoardWarm(t *testing.T) {
	st := datastore.NewTestStore(t)
	active := &model.Repo{UserID: 1, Owner: "o", Name: "a", FullName: "o/a", ForgeRemoteID: "1", IsActive: true}
	require.NoError(t, st.CreateRepo(active))
	require.NoError(t, st.CreateRepo(&model.Repo{UserID: 1, Owner: "o", Name: "b", FullName: "o/b", ForgeRemoteID: "2"}))
	b := NewBoard(events.NewHub(events.Options{}), st)
	ctx, stop := context.WithCancelCause(t.Context())
	defer func() { stop(nil); b.Wait() }()
	b.Start(ctx)

	require.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		e, ok := b.repos[active.ID]
		return ok && e.pulls.has && e.heads.has
	}, 5*time.Second, time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	assert.Len(t, b.repos, 1, "the active repo only")
}

// TestHeadsMoves: the rows to repair are those of who asks, whatever the case of
// their login; a break that is nobody's is not of one without a login.
func TestHeadsMoves(t *testing.T) {
	st := mocks.NewMockStore(t)
	b := NewBoard(events.NewHub(events.Options{}), st)
	b.live = true
	repo := &model.Repo{ID: 1, FullName: "o/one", Branch: "main", IsActive: true, ForgeVisibility: model.VisibilityPublic}
	st.On("RepoFindMany", mock.Anything, mock.Anything).Return([]*model.Repo{repo}, nil)
	st.On("PermFindMany", mock.Anything, mock.Anything).Return(make(map[int64]*model.Perm), nil).Maybe()
	row := func(owner string) headRow {
		return headRow{view: HeadView{Break: &HeadBreak{Owner: owner}, Runs: []RunCell{{ID: 1}}}}
	}
	keepHeads(b, repo).heads.rows = []headRow{row("Anna"), row(""), row("bert"), {view: HeadView{Runs: []RunCell{{ID: 1}}}}}
	s := &Service{Board: b}
	for login, moves := range map[string]int{"anna": 1, "BERT": 1, "carl": 0, "": 0} {
		list, err := s.Heads(NewAccess(st, Principal{User: &model.User{ID: 1, Login: login}}), []string{"o/one"})
		require.NoError(t, err)
		assert.Len(t, list.Items, 4)
		assert.Equal(t, moves, list.Moves, "of %q", login)
	}
}

// TestBoardLists: a list of heads, or of states, is as of the oldest event its rows
// have the changes of, which alone does not change its ETag; one with a repo that
// could not be read is no list.
func TestBoardLists(t *testing.T) {
	st := mocks.NewMockStore(t)
	b := NewBoard(events.NewHub(events.Options{}), st)
	b.live, b.seen = true, 7
	repos := []*model.Repo{
		{ID: 1, FullName: "o/one", Branch: "main", IsActive: true, ForgeVisibility: model.VisibilityPublic},
		{ID: 2, FullName: "o/two", Branch: "main", IsActive: true, ForgeVisibility: model.VisibilityPublic},
	}
	st.On("RepoFindMany", mock.Anything, mock.Anything).Return(repos, nil)
	st.On("PermFindMany", mock.Anything, mock.Anything).Return(make(map[int64]*model.Perm), nil)
	for _, repo := range repos {
		e := keepHeads(b, repo)
		e.heads.seen = 7
		e.pulls = kept[*repoPulls]{rows: &repoPulls{}, has: true, at: b.now(), seen: 7}
	}
	s := &Service{Board: b}
	type list interface{ ETag() string }
	lists := map[string]func() (list, int64, error){
		"heads": func() (list, int64, error) {
			l, err := s.Heads(NewAccess(st, Principal{User: &model.User{ID: 1}}), []string{"o/one", "o/two"})
			if err != nil {
				return nil, 0, err
			}
			return l, l.EventID, nil
		},
		"states": func() (list, int64, error) {
			l, err := s.RepoStates(NewAccess(st, Principal{User: &model.User{ID: 1}}), []string{"o/one", "o/two"})
			if err != nil {
				return nil, 0, err
			}
			return l, l.EventID, nil
		},
	}
	tags := make(map[string]string)
	for name, get := range lists {
		l, eventID, err := get()
		require.NoError(t, err, name)
		assert.Equal(t, int64(7), eventID, name)
		tags[name] = l.ETag()
	}

	b.mu.Lock()
	b.seen = 9 // of another repo
	b.mu.Unlock()
	for name, get := range lists {
		l, eventID, err := get()
		require.NoError(t, err, name)
		assert.Equal(t, int64(9), eventID, name)
		assert.Equal(t, tags[name], l.ETag(), "%s: the same but for the event", name)
	}

	b.mu.Lock()
	b.repos[2].heads.want++ // an event of the second, not read again yet
	b.mu.Unlock()
	for name, get := range lists {
		_, eventID, err := get()
		require.NoError(t, err, name)
		assert.Equal(t, int64(7), eventID, "%s: as of the oldest rows", name)
	}

	st.On("PipelineFind", mock.Anything, mock.Anything).Panic("a read that panics")
	b.mu.Lock()
	b.repos[2].heads.has = false
	b.mu.Unlock()
	for name, get := range lists {
		_, _, err := get()
		assert.ErrorIs(t, err, errBoardNotRead, name)
	}
}
