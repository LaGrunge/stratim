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

//go:build test

package pulls

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

var errDown = errors.New("the forge is down")

// fakeForge lists open pull requests, pageSize to a page.
type fakeForge struct {
	forge.Forge
	mu       sync.Mutex
	open     []*model.PullRequest
	pageSize int
	// listErr fails the list from the page listErrPage on
	listErr     error
	listErrPage int
	repoErr     error
	lists       int
	asked       []int64
	// onList is called before each page is told
	onList func(page int)
}

func (f *fakeForge) PullRequests(_ context.Context, _ *model.User, _ *model.Repo, p *model.ListOptions) ([]*model.PullRequest, error) {
	if f.onList != nil {
		f.onList(p.Page)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.Page == 1 {
		f.lists++
	}
	if f.listErr != nil && p.Page >= f.listErrPage {
		return nil, f.listErr
	}
	from := min((p.Page-1)*f.pageSize, len(f.open))
	return slices.Clone(f.open[from:min(from+f.pageSize, len(f.open))]), nil
}

func (f *fakeForge) Repo(context.Context, *model.User, model.ForgeRemoteID, string, string) (*model.Repo, error) {
	return new(model.Repo), f.repoErr
}

func (f *fakeForge) set(prs ...*model.PullRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open = prs
}

// readerForge is a fakeForge that tells how pull requests ended.
type readerForge struct {
	*fakeForge
	ended map[int64]*forge_types.PullRequest
	errs  map[int64]error
}

func (f *readerForge) PullRequest(_ context.Context, _ *model.User, _ *model.Repo, number int64) (*forge_types.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, number)
	if err := f.errs[number]; err != nil {
		return nil, err
	}
	if pr, ok := f.ended[number]; ok {
		return pr, nil
	}
	return nil, forge_types.ErrPullRequestNotFound
}

func pr(number, updated int64, title string) *model.PullRequest {
	return &model.PullRequest{Index: model.ForgeRemoteID(strconv.FormatInt(number, 10)), Title: title, HeadSHA: "a" + title, UpdatedAt: updated}
}

func endedPR(number, at int64, state model.PullState) *forge_types.PullRequest {
	told := &forge_types.PullRequest{PullRequest: *pr(number, at, "ended"), State: state, ClosedAt: at}
	if state == model.PullMerged {
		told.MergedAt = at
	}
	return told
}

// fixture is a Reader of a repo on a store, its clock set by the test.
type fixture struct {
	*Reader
	repo    *model.Repo
	forge   *fakeForge
	at      time.Time
	changed int
}

// newFixture makes a fixture whose forge is f, or a fakeForge that tells of
// no single pull request if nil.
func newFixture(t *testing.T, f *readerForge) *fixture {
	t.Helper()
	st := datastore.NewTestStore(t)
	user := &model.User{Login: "owner", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(t, st.CreateUser(user))
	repo := &model.Repo{UserID: user.ID, Owner: "o", Name: "r", FullName: "o/r", ForgeRemoteID: "r1", IsActive: true}
	require.NoError(t, st.CreateRepo(repo))
	fx := &fixture{repo: repo, at: time.Unix(1_800_000_000, 0)}
	var theForge forge.Forge
	if f == nil {
		fx.forge = &fakeForge{pageSize: 100}
		theForge = fx.forge
	} else {
		if f.fakeForge == nil {
			f.fakeForge = &fakeForge{pageSize: 100}
		}
		fx.forge = f.fakeForge
		theForge = f
	}
	fx.Reader = New(st, func(*model.Repo) (forge.Forge, error) { return theForge, nil }, func(id int64) {
		assert.Equal(t, repo.ID, id)
		fx.changed++
	})
	fx.now = func() time.Time { return fx.at }
	return fx
}

// read reads the repo once it is due, telling whether it changed.
func (fx *fixture) read(t *testing.T) bool {
	t.Helper()
	fx.at = fx.at.Add(syncEveryMax)
	before := fx.changed
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	return fx.changed > before
}

func (fx *fixture) status(t *testing.T) *model.PullSync {
	t.Helper()
	sync, err := fx.store.PullSyncGet(fx.repo.ID)
	require.NoError(t, err)
	return sync
}

func (fx *fixture) openNumbers(t *testing.T) []int64 {
	t.Helper()
	open, err := fx.store.PullsOpen(fx.repo.ID)
	require.NoError(t, err)
	numbers := []int64{}
	for _, p := range open {
		numbers = append(numbers, p.Number)
	}
	return numbers
}

func (fx *fixture) pull(t *testing.T, number int64) *model.Pull {
	t.Helper()
	p, err := fx.store.PullFind(fx.repo.ID, number)
	require.NoError(t, err)
	return p
}

func TestSyncList(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.pageSize = 2
	fx.forge.set(pr(5, 50, "five"), pr(4, 40, "four"), pr(3, 30, "three"))
	assert.True(t, fx.read(t))
	assert.Equal(t, []int64{3, 4, 5}, fx.openNumbers(t), "of every page")
	first := fx.status(t)
	assert.Equal(t, fx.at.Unix(), first.SeededAt)
	assert.Equal(t, fx.at.Unix(), first.ListSyncedAt)
	assert.Equal(t, fx.at.Add(syncEvery).Unix(), first.DueAt)
	assert.Empty(t, TroubleOf(first, fx.at))

	assert.False(t, fx.read(t), "nothing new")
	assert.EqualValues(t, 1, fx.pull(t, 5).Rev, "nor written")
	assert.Equal(t, first.SeededAt, fx.status(t).SeededAt)
	assert.Equal(t, fx.at.Unix(), fx.status(t).ListSyncedAt)

	fx.forge.set(pr(5, 51, "FIVE"), pr(4, 39, "older"), pr(3, 30, "three"))
	assert.True(t, fx.read(t))
	assert.Equal(t, "FIVE", fx.pull(t, 5).Title)
	assert.Equal(t, "four", fx.pull(t, 4).Title, "what is older by the forge's clock is not taken")

	// not due: another server read it since the job was queued
	lists := fx.forge.lists
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, lists, fx.forge.lists)
}

func TestSyncEnded(t *testing.T) {
	f := &readerForge{ended: map[int64]*forge_types.PullRequest{
		1: endedPR(1, 90, model.PullMerged),
		2: endedPR(2, 90, model.PullClosed),
		3: {PullRequest: *pr(3, 10, "three"), State: model.PullOpen},
		5: {PullRequest: *pr(5, 90, "five")}, // no state told
		6: endedPR(66, 90, model.PullClosed), // another one
	}, errs: map[int64]error{4: errDown}}
	fx := newFixture(t, f)
	all := []*model.PullRequest{pr(1, 10, "one"), pr(2, 10, "two"), pr(3, 10, "three"), pr(4, 10, "four"), pr(5, 10, "five"), pr(6, 10, "six"), pr(7, 10, "seven")}
	fx.forge.set(all...)
	fx.read(t)
	require.Len(t, fx.openNumbers(t), 7)
	assert.Empty(t, f.asked, "those listed are not asked for")

	fx.forge.set(all[6])
	assert.True(t, fx.read(t))
	merged, closed := fx.pull(t, 1), fx.pull(t, 2)
	assert.Equal(t, model.PullMerged, merged.State)
	assert.EqualValues(t, 90, merged.MergedAt)
	assert.Equal(t, fx.at.Unix(), merged.SyncedAt)
	assert.Equal(t, model.PullClosed, closed.State)
	assert.EqualValues(t, 90, closed.ClosedAt)
	assert.Equal(t, []int64{3, 4, 5, 6, 7}, fx.openNumbers(t), "what the forge does not tell ended is open")
	sync := fx.status(t)
	assert.NotEmpty(t, sync.Error)
	assert.Equal(t, fx.at.Unix(), sync.ListSyncedAt, "the list was read")

	f.asked = nil
	fx.read(t)
	assert.ElementsMatch(t, []int64{3, 4, 5, 6}, f.asked, "those ended are not asked for again")

	// opened again
	fx.forge.set(all[6], pr(2, 95, "two again"))
	fx.read(t)
	again := fx.pull(t, 2)
	assert.Equal(t, model.PullOpen, again.State)
	assert.Zero(t, again.ClosedAt)
	assert.Equal(t, closed.ID, again.ID)
}

// TestSyncNotFound: a pull request the forge has no more is forgotten, but
// not while the forge does not tell the repo either: the user may read it no
// more.
func TestSyncNotFound(t *testing.T) {
	for _, f := range []*readerForge{nil, {}} {
		fx := newFixture(t, f)
		fx.forge.set(pr(1, 10, "one"), pr(2, 10, "two"))
		fx.read(t)
		fx.forge.set()
		fx.forge.repoErr = errDown
		assert.False(t, fx.read(t))
		assert.Equal(t, []int64{1, 2}, fx.openNumbers(t))
		assert.NotEmpty(t, fx.status(t).Error)

		fx.forge.repoErr = nil
		assert.True(t, fx.read(t))
		_, err := fx.store.PullFind(fx.repo.ID, 1)
		assert.ErrorIs(t, err, types.ErrRecordNotExist)
		assert.Empty(t, fx.status(t).Error)
	}
}

// TestSyncMovingPages: a pull request the pages of a list leave out as they
// move is not taken for one ended by a forge that does not tell how one did.
func TestSyncMovingPages(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.pageSize = 1
	one, two, three := pr(1, 10, "one"), pr(2, 10, "two"), pr(3, 10, "three")
	fx.forge.set(three, two, one)
	fx.read(t)
	moved := false
	fx.forge.onList = func(page int) {
		if page == 2 && !moved {
			moved = true
			fx.forge.set(two, one) // 3 ended: 2 is on the first page now
		}
	}
	fx.read(t)
	require.True(t, moved)
	assert.Equal(t, []int64{1, 2, 3}, fx.openNumbers(t), "3 was listed, 2 is by the second list")
	fx.read(t)
	assert.Equal(t, []int64{1, 2}, fx.openNumbers(t))
}

func TestSyncManyEnded(t *testing.T) {
	f := &readerForge{ended: make(map[int64]*forge_types.PullRequest)}
	fx := newFixture(t, f)
	var all []*model.PullRequest
	for n := range int64(endsAtOnce + 5) {
		all = append(all, pr(n+1, 10, "x"))
		f.ended[n+1] = endedPR(n+1, 90, model.PullClosed)
	}
	fx.forge.set(all...)
	fx.read(t)
	fx.forge.set()
	fx.read(t)
	assert.Len(t, fx.openNumbers(t), 5, "a bounded number of calls")
	fx.read(t)
	assert.Empty(t, fx.openNumbers(t))
}

// TestSyncFailures: a forge that fails changes no pull request; it is asked
// again later and later, and not before a limit it told ends.
func TestSyncFailures(t *testing.T) {
	f := &readerForge{}
	fx := newFixture(t, f)
	fx.forge.pageSize = 1
	assert.Equal(t, Warming, TroubleOf(nil, fx.at))
	fx.forge.listErr, fx.forge.listErrPage = errDown, 1
	assert.True(t, fx.read(t), "warming no more")
	sync := fx.status(t)
	assert.Equal(t, ForgeUnavailable, TroubleOf(sync, fx.at))
	assert.Equal(t, "the forge is down", sync.Error)
	assert.False(t, fx.read(t), "as before")
	assert.Equal(t, sync.ErrorAt, fx.status(t).ErrorAt, "since the first failure")

	fx.forge.listErr = nil
	fx.forge.set(pr(2, 10, "two"), pr(1, 10, "one"))
	assert.True(t, fx.read(t))
	good := fx.status(t)
	assert.Empty(t, good.Error)
	assert.Zero(t, good.ErrorAt)

	// the second page fails
	fx.forge.set(pr(2, 20, "TWO"))
	fx.forge.listErr, fx.forge.listErrPage = errDown, 2
	assert.False(t, fx.read(t))
	assert.Empty(t, TroubleOf(fx.status(t), fx.at), "not for long yet")
	fx.read(t)
	assert.Equal(t, "two", fx.pull(t, 2).Title)
	assert.Equal(t, []int64{1, 2}, fx.openNumbers(t), "part of a list ends none")
	assert.Empty(t, f.asked)
	assert.Equal(t, good.ListSyncedAt, fx.status(t).ListSyncedAt)
	assert.Equal(t, Stale, TroubleOf(fx.status(t), fx.at))

	fx.forge.listErr = &forge_types.RateLimitError{Reset: fx.at.Add(syncEveryMax + 40*time.Minute)}
	fx.read(t)
	assert.Equal(t, fx.at.Add(40*time.Minute).Unix(), fx.status(t).DueAt)
	fx.at = fx.at.Add(40 * time.Minute)

	fx.forge.listErr = nil
	fx.forge.onList = func(int) { panic("a client of a forge") } //nolint:forbidigo // as a client may
	fx.read(t)
	assert.Contains(t, fx.status(t).Error, "panicked")
	assert.Equal(t, []int64{1, 2}, fx.openNumbers(t))

	fx.forge.onList = nil
	fx.forge.set(pr(2, 10, "two"), pr(1, 10, "one"))
	assert.True(t, fx.read(t), "stale no more")
	fx.forge.set(pr(1, 10, "one"), &model.PullRequest{Index: "x"})
	fx.read(t)
	assert.Contains(t, fx.status(t).Error, "no number")
	assert.Equal(t, []int64{1, 2}, fx.openNumbers(t))
}

func TestRetryAfter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	limited := func(d time.Duration) error { return &forge_types.RateLimitError{Reset: now.Add(d)} }
	for _, tt := range []struct {
		err  error
		ago  time.Duration
		want time.Duration
	}{
		{errDown, 0, syncEvery},
		{errDown, 2 * time.Minute, 2 * time.Minute},
		{errDown, time.Hour, failEveryMax},
		{limited(20 * time.Minute), 0, 20 * time.Minute},
		{limited(24 * time.Hour), 0, limitedMax},
		{limited(-time.Minute), 0, syncEvery},
		{&forge_types.RateLimitError{}, 0, syncEvery},
	} {
		assert.Equal(t, tt.want, retryAfter(tt.err, now, now.Add(-tt.ago)), "%v %s", tt.err, tt.ago)
	}
}

// TestSyncStopped: a server that stops does not tell the forge failed.
func TestSyncStopped(t *testing.T) {
	fx := newFixture(t, nil)
	ctx, stop := context.WithCancelCause(t.Context())
	fx.forge.onList = func(int) { stop(nil) }
	fx.forge.listErr, fx.forge.listErrPage = context.Canceled, 1
	_, err := fx.Sync(ctx, fx.repo.ID)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, fx.status(t).Error)
}

// TestSyncAsked: a repo asked for while it is read is due still.
func TestSyncAsked(t *testing.T) {
	fx := newFixture(t, nil)
	runner, err := jobs.New(fx.store, jobs.Options{})
	require.NoError(t, err)
	require.NoError(t, fx.Register(runner))
	fx.forge.onList = func(page int) {
		if page == 1 && fx.forge.lists == 0 {
			fx.Changed(fx.repo.ID)
		}
	}
	require.NoError(t, fx.run(t.Context(), jobs.Job{Payload: []byte(`{"repo_id":` + strconv.FormatInt(fx.repo.ID, 10) + `}`)}))
	assert.Equal(t, 2, fx.forge.lists, "read again at once")
	assert.NotZero(t, fx.status(t).DueAt)
}

// TestSyncRepoDeleted: the pull requests of a repo deleted while it is read
// are not kept.
func TestSyncRepoDeleted(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.set(pr(1, 10, "one"))
	fx.forge.onList = func(int) { _ = fx.store.DeleteRepo(fx.repo) }
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, fx.openNumbers(t))
	_, err = fx.store.PullSyncGet(fx.repo.ID)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)

	_, err = fx.Sync(t.Context(), fx.repo.ID)
	assert.NoError(t, err, "of no repo")
}

// TestSyncBusy: the reads of slow forges leave workers to the other jobs.
func TestSyncBusy(t *testing.T) {
	fx := newFixture(t, nil)
	for range syncsAtOnce {
		fx.slots <- struct{}{}
	}
	err := fx.run(t.Context(), jobs.Job{Payload: []byte(`{"repo_id":1}`)})
	assert.True(t, jobs.IsNotYet(err))
	assert.Zero(t, fx.forge.lists)
}

// TestTwoServers: servers on one store read a repo due once between them.
func TestTwoServers(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.set(pr(1, 10, "one"))
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	for range 2 {
		s := New(fx.store, fx.forgeOf, nil)
		runner, err := jobs.New(fx.store, jobs.Options{Poll: 5 * time.Millisecond})
		require.NoError(t, err)
		require.NoError(t, s.Register(runner))
		wg.Go(func() { runner.Run(ctx) })
		wg.Go(func() {
			for ctx.Err() == nil {
				s.sweep()
				time.Sleep(time.Millisecond)
			}
		})
	}
	require.Eventually(t, func() bool {
		sync, err := fx.store.PullSyncGet(fx.repo.ID)
		return err == nil && sync.SeededAt != 0
	}, 10*time.Second, 5*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	stop(nil)
	wg.Wait()
	assert.Equal(t, 1, fx.forge.lists)
	assert.Equal(t, []int64{1}, fx.openNumbers(t))
}

// contended is a store whose row is written by another before each write.
type contended struct {
	store.Store
	left int
}

func (c *contended) PullSave(p *model.Pull) (bool, error) {
	if c.left > 0 {
		c.left--
		row, err := c.PullFind(p.RepoID, p.Number)
		if err != nil {
			return false, err
		}
		row.SyncedAt++
		if _, err := c.Store.PullSave(row); err != nil {
			return false, err
		}
	}
	return c.Store.PullSave(p)
}

func TestApplyContended(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.set(pr(1, 10, "one"))
	fx.read(t)
	row := fx.pull(t, 1)
	told := endedPR(1, 20, model.PullMerged)
	changed, err := Apply(&contended{Store: fx.store, left: 2}, fx.repo.ID, row, told, fx.at)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)

	// of an older list, by a server that was away meanwhile
	changed, err = Apply(fx.store, fx.repo.ID, row, &forge_types.PullRequest{PullRequest: *pr(1, 11, "old"), State: model.PullOpen}, fx.at)
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)

	_, err = Apply(&contended{Store: fx.store, left: 100}, fx.repo.ID, nil, endedPR(1, 30, model.PullClosed), fx.at)
	assert.ErrorIs(t, err, errContended)
	_, err = Apply(fx.store, fx.repo.ID, nil, &forge_types.PullRequest{PullRequest: *pr(1, 40, "x"), State: "locked"}, fx.at)
	assert.Error(t, err)
}

// TestSyncNotActive: a repo no longer active is not read, though queued.
func TestSyncNotActive(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.set(pr(1, 10, "one"))
	fx.repo.IsActive = false
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	assert.False(t, fx.read(t))
	assert.Zero(t, fx.forge.lists)
	assert.Empty(t, fx.openNumbers(t))
}
