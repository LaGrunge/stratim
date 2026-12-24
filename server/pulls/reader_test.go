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
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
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
	// nameID is the id of the repo the name leads to, not told if empty
	nameID model.ForgeRemoteID
	lists  int
	// calls are all made
	calls int
	asked []int64
	// onList is called before each page is told
	onList func(page int)
}

func (f *fakeForge) PullRequests(_ context.Context, _ *model.User, _ *model.Repo, p *model.ListOptions) ([]*model.PullRequest, error) {
	if f.onList != nil {
		f.onList(p.Page)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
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
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return &model.Repo{ForgeRemoteID: f.nameID}, f.repoErr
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
	// onOne is called once one is asked for by number, before it is told
	onOne func()
}

func (f *readerForge) PullRequest(_ context.Context, _ *model.User, _ *model.Repo, number int64) (*forge_types.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.asked = append(f.asked, number)
	if err := f.errs[number]; err != nil {
		return nil, err
	}
	if pr, ok := f.ended[number]; ok {
		if f.onOne != nil {
			f.onOne()
		}
		return pr, nil
	}
	return nil, forge_types.ErrPullRequestNotFound
}

// pagedForge is a readerForge that tells whether another page follows, and of
// which repo each pull request is.
type pagedForge struct {
	*readerForge
	repoID model.ForgeRemoteID
}

func (f *pagedForge) PullRequestPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) ([]*forge_types.PullRequest, bool, error) {
	page, err := f.PullRequests(ctx, u, r, p)
	if err != nil {
		return nil, false, err
	}
	told := make([]*forge_types.PullRequest, len(page))
	for i, pr := range page {
		told[i] = &forge_types.PullRequest{PullRequest: *pr, State: model.PullOpen, BaseRepoID: f.repoID}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return told, p.Page*f.pageSize < len(f.open), nil
}

func (f *pagedForge) PullRequest(ctx context.Context, u *model.User, r *model.Repo, number int64) (*forge_types.PullRequest, error) {
	told, err := f.readerForge.PullRequest(ctx, u, r, number)
	if err != nil {
		return nil, err
	}
	of := *told
	of.BaseRepoID = f.repoID
	return &of, nil
}

// savePull stores the pull request as given, unless the row was written since it
// was read.
func savePull(st store.Store, repo *model.Repo, pull *model.Pull) error {
	pull.Mergeable = cmp.Or(pull.Mergeable, model.PullMergeableUnknown)
	pull.MergeState = cmp.Or(pull.MergeState, model.PullMergeStateUnknown)
	_, is, err := st.PullApply(repo, pull.Number, 0, func(row *model.Pull) bool {
		if row.Rev != pull.Rev {
			return false
		}
		*row = *pull
		return true
	}, nil)
	if is != nil {
		*pull = *is
	}
	return err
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

// newPagedFixture makes a fixture whose forge is a pagedForge of its repo.
func newPagedFixture(t *testing.T) (*fixture, *pagedForge) {
	t.Helper()
	f := &pagedForge{
		readerForge: &readerForge{fakeForge: &fakeForge{pageSize: 100}, ended: make(map[int64]*forge_types.PullRequest), errs: make(map[int64]error)},
		repoID:      "r1",
	}
	fx := newFixture(t, f.readerForge)
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return f, nil }
	return fx, f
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
	fx.Reader = New(st, func(*model.Repo) (forge.Forge, error) { return theForge, nil }, NewWriter(st, fx.itsForge, nil, func(id int64) {
		assert.Equal(t, repo.ID, id)
		fx.changed++
	}))
	fx.now = func() time.Time { return fx.at }
	fx.writer.now = fx.now
	return fx
}

// itsForge is the forge of the fixture as it is by now.
func (fx *fixture) itsForge(repo *model.Repo) (forge.Forge, error) { return fx.forgeOf(repo) }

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
	for n := range int64(lookupsAtOnce + 5) {
		all = append(all, pr(n+1, 10, "x"))
		f.ended[n+1] = endedPR(n+1, 90, model.PullClosed)
	}
	fx.forge.set(all...)
	fx.read(t)
	fx.forge.set()
	fx.at = fx.at.Add(syncEveryMax)
	again, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Len(t, fx.openNumbers(t), 5, "a bounded number of calls")
	assert.True(t, again, "the others at once")
	assert.LessOrEqual(t, fx.status(t).DueAt, fx.at.Unix())
	again, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.False(t, again)
	assert.Empty(t, fx.openNumbers(t))
	assert.Len(t, f.asked, lookupsAtOnce+5)

	// all open still, though not listed: no end of reads
	for n := range f.ended {
		f.ended[n] = &forge_types.PullRequest{PullRequest: *pr(n, 95, "x"), State: model.PullOpen}
	}
	for _, p := range all {
		p.UpdatedAt = 94
	}
	fx.forge.set(all...)
	fx.read(t)
	require.Len(t, fx.openNumbers(t), lookupsAtOnce+5)
	fx.forge.set()
	fx.at = fx.at.Add(syncEveryMax)
	again, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.False(t, again)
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
	assert.True(t, fx.read(t), "the first page")
	assert.Empty(t, TroubleOf(fx.status(t), fx.at), "not for long yet")
	fx.read(t)
	assert.Equal(t, "TWO", fx.pull(t, 2).Title, "the part read is kept")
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
	fx.forge.set(pr(2, 20, "TWO"), pr(1, 10, "one"))
	assert.True(t, fx.read(t), "stale no more")
	fx.forge.set(pr(1, 10, "one"), &model.PullRequest{Index: "x"})
	fx.read(t)
	assert.Contains(t, fx.status(t).Error, "no number")
	assert.Equal(t, []int64{1, 2}, fx.openNumbers(t))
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
	require.NoError(t, fx.Register(runner, nil))
	fx.forge.onList = func(page int) {
		if page == 1 && fx.forge.lists == 0 {
			fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 0})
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

// TestTwoServers: servers on one store read a repo due once between them.
func TestTwoServers(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.set(pr(1, 10, "one"))
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	for range 2 {
		s := New(fx.store, fx.forgeOf, NewWriter(fx.store, fx.itsForge, nil, nil))
		runner, err := jobs.New(fx.store, jobs.Options{Poll: 5 * time.Millisecond})
		require.NoError(t, err)
		require.NoError(t, s.Register(runner, nil))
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

func TestApplyStale(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.set(pr(1, 10, "one"))
	fx.read(t)
	row := fx.pull(t, 1)
	apply := func(row *model.Pull, told *forge_types.PullRequest) (bool, int) {
		n := 0
		changed, err := NewWriter(fx.store, fx.itsForge, nil, func(int64) { n++ }).Apply(fx.repo, 1, row, merge(told, fx.at))
		require.NoError(t, err)
		return changed, n
	}
	changed, told := apply(row, endedPR(1, 20, model.PullMerged))
	assert.True(t, changed)
	assert.Equal(t, 1, told, "a row written is told, once")

	// of an older list, by a server that was away meanwhile
	changed, told = apply(row, &forge_types.PullRequest{PullRequest: *pr(1, 11, "old"), State: model.PullOpen})
	assert.False(t, changed)
	assert.Zero(t, told)
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)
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

// queue has the fixture queue its reads, run by nobody.
func (fx *fixture) queue(t *testing.T) *jobs.Runner {
	t.Helper()
	runner, err := jobs.New(fx.store, jobs.Options{Now: fx.now})
	require.NoError(t, err)
	require.NoError(t, fx.Register(runner, nil))
	return runner
}

func (fx *fixture) queued(t *testing.T) []string {
	t.Helper()
	stored, err := fx.store.JobsOfKind(JobKind)
	require.NoError(t, err)
	keys := []string{}
	for _, job := range stored {
		keys = append(keys, job.Key)
	}
	return keys
}

func (fx *fixture) addRepo(t *testing.T, name string, userID int64) *model.Repo {
	t.Helper()
	repo := &model.Repo{UserID: userID, Owner: "o", Name: name, FullName: "o/" + name, ForgeRemoteID: model.ForgeRemoteID(name), IsActive: true}
	require.NoError(t, fx.store.CreateRepo(repo))
	return repo
}

// TestQueueBounded (1): few reads are queued however many repos are due, none
// of a repo twice, and the next is as one ends; one a webhook asks for goes
// before them.
func TestQueueBounded(t *testing.T) {
	fx := newFixture(t, nil)
	fx.writer.changed = nil
	fx.queue(t)
	var last *model.Repo
	for i := range 20 {
		last = fx.addRepo(t, "n"+strconv.Itoa(i), fx.repo.UserID)
	}
	for range 3 {
		fx.sweep()
	}
	assert.Equal(t, []string{"1", "2", "3", "4"}, fx.queued(t))

	fx.Changed(model.PullAsk{RepoID: last.ID, Number: 0})
	first, err := fx.store.JobsClaim([]string{JobKind}, fx.at.UnixMilli(), fx.at.Add(time.Minute).UnixMilli(), 1, false)
	require.NoError(t, err)
	require.Len(t, first, 1)
	assert.Equal(t, strconv.FormatInt(last.ID, 10), first[0].Key, "the webhook's before the planned")

	// as one read ends the next is queued, its own job stored still
	done, err := fx.store.JobDone(first[0])
	require.NoError(t, err)
	require.True(t, done)
	require.Len(t, fx.queued(t), queued)
	running, err := fx.store.JobsClaim([]string{JobKind}, fx.at.UnixMilli(), fx.at.Add(time.Minute).UnixMilli(), 1, false)
	require.NoError(t, err)
	require.Len(t, running, 1)
	require.NoError(t, fx.run(t.Context(), jobs.Job{Payload: running[0].Payload}))
	assert.Len(t, fx.queued(t), queued+1)
}

// TestOrphansTakeNoPlace: the reads of a server that is gone take no place in
// the queue.
func TestOrphansTakeNoPlace(t *testing.T) {
	fx := newFixture(t, nil)
	fx.queue(t)
	for i := range 20 {
		fx.addRepo(t, "n"+strconv.Itoa(i), fx.repo.UserID)
	}
	for range 2 {
		fx.sweep()
		taken, err := fx.store.JobsClaim([]string{JobKind}, fx.at.UnixMilli(), fx.at.Add(time.Hour).UnixMilli(), queued, false)
		require.NoError(t, err)
		require.Len(t, taken, queued)
	}
	fx.sweep()
	assert.Len(t, fx.queued(t), 3*queued)
}

// TestLimitKept (2): the limit of a token holds for every repo of its owner,
// whatever webhooks come, on another server and after a restart; not for the
// repos of another. What the webhooks asked for is read once it ends.
func TestLimitKept(t *testing.T) {
	fx := newFixture(t, nil)
	fx.writer.changed = nil
	fx.queue(t)
	second := fx.addRepo(t, "second", fx.repo.UserID)
	other := &model.User{Login: "other", ForgeRemoteID: "u2", Hash: "h2"}
	require.NoError(t, fx.store.CreateUser(other))
	others := fx.addRepo(t, "others", other.ID)
	fx.read(t)
	_, err := fx.Sync(t.Context(), second.ID)
	require.NoError(t, err)

	fx.at = fx.at.Add(syncEveryMax)
	reset := fx.at.Add(50 * time.Minute)
	fx.forge.listErr, fx.forge.listErrPage = &forge_types.RateLimitError{Reset: reset}, 1
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, reset.Unix(), fx.status(t).DueAt)
	calls := fx.forge.calls
	restarted := New(fx.store, fx.forgeOf, NewWriter(fx.store, fx.itsForge, nil, nil))
	restarted.now = fx.now
	for range 5 {
		fx.at = fx.at.Add(5 * time.Minute)
		for _, repo := range []*model.Repo{fx.repo, second} {
			fx.Changed(model.PullAsk{RepoID: repo.ID, Number: 9})
			for _, s := range []*Reader{fx.Reader, restarted} {
				_, err := s.Sync(t.Context(), repo.ID)
				require.NoError(t, err)
			}
		}
	}
	assert.Equal(t, calls, fx.forge.calls, "not asked before it said")

	// one never read is told as not answered, without a call
	fresh := fx.addRepo(t, "fresh", fx.repo.UserID)
	_, err = fx.Sync(t.Context(), fresh.ID)
	require.NoError(t, err)
	assert.Equal(t, calls, fx.forge.calls)
	sync, err := fx.store.PullSyncGet(fresh.ID)
	require.NoError(t, err)
	assert.Equal(t, ForgeUnavailable, TroubleOf(sync, fx.at))

	fx.forge.listErr = nil
	_, err = fx.Sync(t.Context(), others.ID)
	require.NoError(t, err)
	assert.Equal(t, calls+1, fx.forge.calls, "another's token is not limited")

	fx.at = reset
	due, err := fx.store.PullSyncsDue(fx.at.Unix(), nil, 10)
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{fx.repo.ID, second.ID, fresh.ID, others.ID}, due)
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, fx.status(t).Error)
}

func TestLimitedFor(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, tt := range []struct{ reset, want time.Duration }{
		{20 * time.Minute, 20 * time.Minute},
		{24 * time.Hour, limitedMax},
		{-time.Minute, syncEvery},
	} {
		assert.Equal(t, tt.want, limitedFor(&forge_types.RateLimitError{Reset: now.Add(tt.reset)}, now), "%s", tt.reset)
	}
	assert.Equal(t, syncEvery, limitedFor(&forge_types.RateLimitError{}, now))
	assert.Equal(t, syncEvery, limitedFor(forge_types.ErrRateLimited, now))
}

// TestFailedWait (2): a repo whose forge fails is asked for less and less
// often; a webhook brings the next read forward, no more often than askRetry.
func TestFailedWait(t *testing.T) {
	fx := newFixture(t, nil)
	fx.queue(t)
	fx.forge.listErr, fx.forge.listErrPage = errDown, 1
	fx.read(t)
	assert.Equal(t, fx.at.Add(syncEvery).Unix(), fx.status(t).DueAt)
	fx.at = fx.at.Add(syncEvery)
	since := fx.status(t).ErrorAt
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	fx.read(t)
	assert.Equal(t, since, fx.status(t).ErrorAt)
	assert.Equal(t, fx.at.Add(failEveryMax).Unix(), fx.status(t).DueAt)

	lists := fx.forge.lists
	tried := fx.at
	for range 10 {
		fx.at = fx.at.Add(time.Second)
		fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 0})
		_, err := fx.Sync(t.Context(), fx.repo.ID)
		require.NoError(t, err)
	}
	assert.Equal(t, lists, fx.forge.lists)
	assert.Equal(t, tried.Add(askRetry).Unix(), fx.status(t).DueAt)
	fx.at = tried.Add(askRetry)
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, lists+1, fx.forge.lists)
}

// TestPace (4, 5): a repo is read again the later the more calls the reads of
// its owner's repos take, those of others not counted.
func TestPace(t *testing.T) {
	fx, f := newPagedFixture(t)
	wait := func() time.Duration {
		fx.read(t)
		return time.Duration(fx.status(t).DueAt-fx.at.Unix()) * time.Second
	}
	fx.forge.set(pr(1, 10, "one"))
	for i := range 40 {
		fx.addRepo(t, "x"+strconv.Itoa(i), 77)
	}
	assert.Equal(t, syncEvery, wait(), "the repos of others")
	calls := f.calls
	fx.read(t)
	assert.Equal(t, calls+1, f.calls, "one call, the forge tells there is no other page")
	for i := range 39 {
		fx.addRepo(t, "y"+strconv.Itoa(i), fx.repo.UserID)
	}
	assert.Equal(t, 40*callShare, wait())
	f.pageSize = 1
	fx.forge.set(pr(1, 10, "one"), pr(2, 10, "two"), pr(3, 10, "three"))
	assert.Equal(t, 42*callShare, wait(), "three pages")
	assert.EqualValues(t, 3, fx.status(t).Calls)
	for i := range 300 {
		fx.addRepo(t, "z"+strconv.Itoa(i), fx.repo.UserID)
	}
	assert.Equal(t, syncEveryMax, wait())
}

// TestManyPages (6): each page has its own time, and thousands of open pull
// requests are read; of a list that fails late the part read is kept.
func TestManyPages(t *testing.T) {
	fx, f := newPagedFixture(t)
	fx.writer.changed = nil
	var all []*model.PullRequest
	for n := range int64(3000) {
		all = append(all, pr(n+1, 10, "x"))
	}
	fx.forge.set(all[:2500]...)
	var deadlines []time.Time
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return &deadlineForge{pagedForge: f, seen: &deadlines}, nil }
	fx.read(t)
	assert.Len(t, fx.openNumbers(t), 2500)
	require.Len(t, deadlines, 25)
	assert.True(t, deadlines[24].After(deadlines[0]), "a page's own")

	fx.forge.set(all[100:]...)
	f.listErr, f.listErrPage = errDown, 29
	fx.read(t)
	assert.Len(t, fx.openNumbers(t), 2900, "2,800 listed, and none of the others ended")
	assert.Empty(t, f.asked)
	assert.NotEmpty(t, fx.status(t).Error)
	f.listErr = nil
}

// deadlineForge notes until when each page may take.
type deadlineForge struct {
	*pagedForge
	seen *[]time.Time
}

func (f *deadlineForge) PullRequestPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) ([]*forge_types.PullRequest, bool, error) {
	until, _ := ctx.Deadline()
	*f.seen = append(*f.seen, until)
	return f.pagedForge.PullRequestPage(ctx, u, r, p)
}

// TestUnlisted (8): one the list leaves out while the forge does not tell of
// it is as of the last list that had it, not of the lists since.
func TestUnlisted(t *testing.T) {
	fx, f := newPagedFixture(t)
	one, two := pr(1, 10, "one"), pr(2, 10, "two")
	fx.forge.set(one, two)
	fx.read(t)
	synced := func(number int64) int64 { return SyncedOf(fx.pull(t, number), fx.status(t)) }
	last := fx.at.Unix()
	fx.forge.set(one)
	f.errs[2] = errDown
	for range 3 {
		fx.read(t)
		assert.Equal(t, fx.at.Unix(), synced(1))
		assert.Equal(t, last, synced(2))
	}
	assert.True(t, IsStale(synced(2), fx.at))

	delete(f.errs, 2)
	f.ended[2] = &forge_types.PullRequest{PullRequest: *two, State: model.PullOpen}
	fx.read(t)
	assert.Equal(t, fx.at.Unix(), synced(2), "told open by itself")
	fx.forge.set(one, two)
	fx.read(t)
	assert.Zero(t, fx.pull(t, 2).UnlistedAt)
	fx.read(t)
	assert.Equal(t, fx.at.Unix(), synced(2))
}

// TestAskedByNumber (9, 10): one a webhook told of that is not listed is asked
// for by its number: opened again and merged, or opened and merged, between
// two lists. What was asked for outlives a restart and a forge that fails.
func TestAskedByNumber(t *testing.T) {
	fx, f := newPagedFixture(t)
	fx.queue(t)
	fx.forge.set(pr(1, 10, "one"))
	fx.read(t)
	fx.forge.set()
	f.ended[1] = endedPR(1, 20, model.PullClosed)
	fx.read(t)
	require.Equal(t, model.PullClosed, fx.pull(t, 1).State)

	f.ended[1] = endedPR(1, 40, model.PullMerged)
	f.ended[7] = endedPR(7, 40, model.PullMerged)
	f.asked = nil
	fx.read(t)
	assert.Empty(t, f.asked, "nobody told of them")

	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 1})
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 7})
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 404})
	f.listErr, f.listErrPage = errDown, 1
	fx.read(t)
	assert.Equal(t, model.PullClosed, fx.pull(t, 1).State)
	f.listErr = nil
	restarted := New(fx.store, fx.forgeOf, NewWriter(fx.store, fx.itsForge, nil, nil))
	restarted.now = fx.now
	fx.at = fx.at.Add(syncEveryMax)
	_, err := restarted.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)
	assert.Equal(t, model.PullMerged, fx.pull(t, 7).State)
	assert.ElementsMatch(t, []int64{1, 7, 404}, f.asked)
	fx.read(t)
	assert.Len(t, f.asked, 3, "once")

	// listed open: not asked for besides
	fx.forge.set(pr(8, 50, "eight"))
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 8})
	calls := f.calls
	fx.read(t)
	assert.Equal(t, calls+1, f.calls)
	asks, err := fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, asks)

	// one the forge never tells of is given up
	f.errs[9] = errDown
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 9})
	fx.read(t)
	asks, err = fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	assert.Len(t, asks, 1)
	fx.at = fx.at.Add(askKeep)
	fx.read(t)
	asks, err = fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, asks)
}

// TestOtherRepo (12): a forge that tells of another repo by the name of the
// repo changes nothing.
func TestOtherRepo(t *testing.T) {
	t.Run("told by each pull request", func(t *testing.T) {
		fx, f := newPagedFixture(t)
		fx.forge.set(pr(1, 10, "one"), pr(2, 10, "two"))
		fx.read(t)
		f.repoID = "another"
		fx.forge.set(pr(1, 90, "of another"), pr(3, 90, "of another"))
		calls := f.calls
		fx.read(t)
		assert.Equal(t, calls+1, f.calls)
		assert.Contains(t, fx.status(t).Error, errOtherRepo.Error())
		assert.Equal(t, []int64{1, 2}, fx.openNumbers(t))
		assert.Equal(t, "one", fx.pull(t, 1).Title)
	})
	t.Run("an empty list", func(t *testing.T) {
		fx, f := newPagedFixture(t)
		fx.forge.set(pr(1, 10, "one"))
		fx.read(t)
		fx.forge.set()
		f.nameID = "another"
		f.ended[1] = endedPR(1, 90, model.PullClosed)
		fx.read(t)
		assert.Equal(t, []int64{1}, fx.openNumbers(t))
		assert.Empty(t, f.asked)
		f.nameID = "r1"
		fx.read(t)
		assert.Empty(t, fx.openNumbers(t))
	})
	t.Run("a forge that tells of none which repo it is of", func(t *testing.T) {
		fx := newFixture(t, nil)
		fx.forge.set(pr(1, 10, "one"), pr(2, 10, "two"))
		fx.read(t)
		fx.forge.set(pr(1, 90, "of another"))
		fx.forge.nameID = "another"
		fx.read(t)
		assert.Equal(t, []int64{1, 2}, fx.openNumbers(t))
		assert.Equal(t, "one", fx.pull(t, 1).Title)
		assert.Contains(t, fx.status(t).Error, errOtherRepo.Error())
	})
}

// TestPartialList (14): what a forge's list does not tell stays as it was, and
// one without dates does not open an ended pull request again by itself.
func TestPartialList(t *testing.T) {
	f := &readerForge{ended: make(map[int64]*forge_types.PullRequest)}
	fx := newFixture(t, f)
	whole := &model.Pull{
		Number: 1, State: model.PullOpen, Title: "one", Author: "anna", AuthorAvatar: "a", Draft: true, URL: "u",
		HeadSHA: "h", HeadRef: "fix", FromFork: true, BaseRef: "main", CreatedAt: 5, ForgeUpdatedAt: 9, SyncedAt: 10,
	}
	err := savePull(fx.store, fx.repo, whole)
	require.NoError(t, err)
	fx.forge.set(&model.PullRequest{Index: "1", Title: "renamed"})
	fx.read(t)
	want := *whole
	want.Title, want.Rev, want.SyncedAt = "renamed", 2, fx.at.Unix()
	want.PullTurn = turnOf(&want, model.SettingsInForce{}, false, fx.at)
	assert.Equal(t, &want, fx.pull(t, 1))

	fx.forge.set()
	f.ended[1] = endedPR(1, 20, model.PullClosed)
	fx.read(t)
	require.Equal(t, model.PullClosed, fx.pull(t, 1).State)
	// listed still, or again: the forge tells which by its number
	fx.forge.set(&model.PullRequest{Index: "1", Title: "renamed"})
	f.asked = nil
	fx.read(t)
	assert.Equal(t, []int64{1}, f.asked)
	assert.Equal(t, model.PullClosed, fx.pull(t, 1).State)
	f.ended[1] = &forge_types.PullRequest{PullRequest: *pr(1, 30, "again"), State: model.PullOpen}
	fx.read(t)
	assert.Equal(t, model.PullOpen, fx.pull(t, 1).State)
}

// TestEveryField (21): each thing the forge tells of a pull request is taken
// anew, also as it becomes empty or false.
func TestEveryField(t *testing.T) {
	fx, _ := newPagedFixture(t)
	told := []model.PullRequest{
		{Title: "one", Author: "anna", AuthorAvatar: "a", Draft: true, URL: "u", HeadSHA: "h", SourceBranch: "fix", FromFork: true, TargetBranch: "main", CreatedAt: 5, UpdatedAt: 10},
		{Title: "ONE", Author: "bert", AuthorAvatar: "b", URL: "v", HeadSHA: "i", SourceBranch: "fix2", TargetBranch: "dev", CreatedAt: 6, UpdatedAt: 11},
		{Title: "ONE", Draft: true, URL: "v", HeadSHA: "j", SourceBranch: "fix2", TargetBranch: "dev", CreatedAt: 6, UpdatedAt: 11},
	}
	for i, pr := range told {
		pr.Index = "1"
		fx.forge.set(&pr)
		assert.True(t, fx.read(t))
		got := fx.pull(t, 1)
		want := &model.Pull{
			ID: got.ID, RepoID: fx.repo.ID, Number: 1, State: model.PullOpen, Title: pr.Title, Author: pr.Author, AuthorAvatar: pr.AuthorAvatar,
			Draft: pr.Draft, URL: pr.URL, HeadSHA: pr.HeadSHA, HeadRef: pr.SourceBranch, FromFork: pr.FromFork, BaseRef: pr.TargetBranch,
			CreatedAt: pr.CreatedAt, ForgeUpdatedAt: pr.UpdatedAt, SyncedAt: fx.at.Unix(), Rev: int64(i + 1),
			// opened, then pushed to twice
			ReadySince: []int64{0, 11, 11}[i], LastPushAt: []int64{5, 11, 11}[i], LastAuthorAt: []int64{5, 11, 11}[i],
			HeadPushedAt: []int64{0, 11, 11}[i],
			Mergeable:    model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown,
			OpenSince:    time.Unix(1_800_000_000, 0).Add(syncEveryMax).Unix(),
			MergeResetAt: []int64{0, fx.at.Unix(), fx.at.Unix()}[i],
		}
		want.PullTurn = turnOf(want, model.SettingsInForce{}, false, fx.at)
		assert.NotEmpty(t, want.Group)
		assert.Equal(t, want, got)
	}
}

// TestReadsCounted (18): the reads are counted by how they went.
func TestReadsCounted(t *testing.T) {
	fx := newFixture(t, nil)
	count := func(outcome string) float64 { return testutil.ToFloat64(fx.reads.WithLabelValues(outcome)) }
	fx.read(t)
	fx.forge.listErr, fx.forge.listErrPage = errDown, 1
	fx.read(t)
	fx.read(t)
	fx.forge.listErr = forge_types.ErrRateLimited
	fx.read(t)
	assert.Equal(t, []float64{1, 2, 1}, []float64{count("ok"), count("failed"), count("limited")})
}

// TestMoved (11): the pull requests of a repo that is of another repo of the
// forge now are read at once.
func TestMoved(t *testing.T) {
	fx := newFixture(t, nil)
	fx.queue(t)
	fx.forge.set(pr(1, 10, "one"))
	fx.read(t)
	fx.repo.ForgeRemoteID = "r2"
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	told := fx.changed
	fx.Moved(fx.repo.ID)
	assert.Equal(t, told+1, fx.changed)
	assert.Len(t, fx.queued(t), 1)
	assert.Equal(t, Warming, TroubleOf(nil, fx.at))
	fx.forge.set(pr(2, 5, "of that one"))
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []int64{2}, fx.openNumbers(t))
}

// TestReadOver: a read another began after writes nothing more.
func TestReadOver(t *testing.T) {
	fx, f := newPagedFixture(t)
	fx.forge.set(pr(1, 10, "one"))
	fx.read(t)
	fx.forge.set(pr(1, 20, "old"), pr(2, 20, "old"))
	other := &overForge{pagedForge: f, during: func() {
		_, err := fx.store.PullSyncBegin(fx.repo)
		require.NoError(t, err)
	}}
	fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return other, nil }
	fx.at = fx.at.Add(syncEveryMax)
	before := fx.status(t)
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	assert.ErrorIs(t, err, types.ErrPullReadOver)
	assert.Equal(t, []int64{1}, fx.openNumbers(t))
	assert.Equal(t, "one", fx.pull(t, 1).Title)
	assert.Equal(t, before.ListSyncedAt, fx.status(t).ListSyncedAt)
}

// overForge has during happen while a page is read.
type overForge struct {
	*pagedForge
	during func()
}

func (f *overForge) PullRequestPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) ([]*forge_types.PullRequest, bool, error) {
	f.during()
	return f.pagedForge.PullRequestPage(ctx, u, r, p)
}

// TestForgeDown: a forge that does not answer one read is not asked for the
// other repos of the owner, but by one read at a time; those of another are
// read. An answer ends it.
func TestForgeDown(t *testing.T) {
	fx := newFixture(t, nil)
	fx.writer.changed = nil
	fx.queue(t)
	second := fx.addRepo(t, "second", fx.repo.UserID)
	fresh := fx.addRepo(t, "fresh", fx.repo.UserID)
	fx.read(t)
	sync := func(repo *model.Repo) {
		t.Helper()
		_, err := fx.Sync(t.Context(), repo.ID)
		require.NoError(t, err)
	}
	sync(second)
	fx.at = fx.at.Add(syncEveryMax)
	hung := &url.Error{Op: "Get", URL: "https://forge", Err: context.DeadlineExceeded}
	fx.forge.listErr, fx.forge.listErrPage = hung, 1
	sync(fx.repo)
	calls := fx.forge.calls
	down := fx.at
	for range 5 {
		fx.Changed(model.PullAsk{RepoID: second.ID, Number: 9})
		sync(second)
		sync(fresh)
		fx.at = fx.at.Add(10 * time.Second)
	}
	assert.Equal(t, calls, fx.forge.calls)
	stands, err := fx.store.PullSyncGet(fresh.ID)
	require.NoError(t, err)
	assert.Equal(t, ForgeUnavailable, TroubleOf(stands, fx.at))

	fx.at = down.Add(syncEvery)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	let, err := fx.store.PullDownProbe(limit, fx.at.Add(probeFor).Unix())
	require.NoError(t, err)
	require.True(t, let)
	sync(second)
	assert.Equal(t, calls, fx.forge.calls, "another asks")
	fx.at = fx.at.Add(probeFor)
	sync(second)
	assert.Equal(t, calls+1, fx.forge.calls, "one asks")
	sync(fresh)
	assert.Equal(t, calls+1, fx.forge.calls, "down still")
	limit, err = fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, down.Unix(), limit.DownSince)
	assert.Equal(t, fx.at.Add(fx.at.Sub(down)).Unix(), limit.Until, "the longer it is down the less often")

	fx.at = time.Unix(limit.Until, 0)
	fx.forge.listErr = errDown // it answers, though with an error
	sync(second)
	fx.forge.listErr = nil
	sync(fresh)
	assert.Equal(t, calls+3, fx.forge.calls)
	limit, err = fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Zero(t, limit.Until+limit.DownSince)
}

func TestUnanswered(t *testing.T) {
	refused := &url.Error{Op: "Get", Err: errors.New("connection refused")}
	reset := fmt.Errorf("read: %w", &net.OpError{Op: "read", Err: errors.New("reset")})
	for _, err := range []error{context.DeadlineExceeded, refused, reset} {
		assert.True(t, unanswered(err), "%v", err)
	}
	for _, err := range []error{errDown, forge_types.ErrRateLimited, nil} {
		assert.False(t, unanswered(err), "%v", err)
	}
}

// TestClosedByWebhook: one a webhook told was closed is asked for by its number
// though the list, late, tells it is open, until the forge tells of it as of
// after the webhook.
func TestClosedByWebhook(t *testing.T) {
	fx, f := newPagedFixture(t)
	fx.queue(t)
	fx.forge.set(pr(1, 10, "one"))
	fx.read(t)
	next := func() {
		t.Helper()
		fx.at = time.Unix(fx.status(t).DueAt, 0)
		_, err := fx.Sync(t.Context(), fx.repo.ID)
		require.NoError(t, err)
	}
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 1, Closed: true, UpdatedAt: 20})
	f.ended[1] = &forge_types.PullRequest{PullRequest: *pr(1, 10, "one"), State: model.PullOpen}
	_, err := fx.Sync(t.Context(), fx.repo.ID) // both late
	require.NoError(t, err)
	assert.Equal(t, []int64{1}, f.asked)
	assert.Equal(t, model.PullOpen, fx.pull(t, 1).State)
	assert.Equal(t, fx.at.Add(askRetry).Unix(), fx.status(t).DueAt, "again soon")
	f.ended[1] = endedPR(1, 20, model.PullMerged)
	next() // the list late only
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)
	next()
	assert.Equal(t, model.PullMerged, fx.pull(t, 1).State)

	// one pushed to is asked for too as long as the list is of before
	fx.forge.set(pr(2, 30, "two"))
	fx.read(t)
	f.asked = nil
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 2, UpdatedAt: 40})
	f.ended[2] = &forge_types.PullRequest{PullRequest: *pr(2, 40, "TWO"), State: model.PullOpen}
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []int64{2}, f.asked)
	assert.Equal(t, "TWO", fx.pull(t, 2).Title)
	asks, err := fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, asks)

	// a forge that never tells otherwise is believed in the end
	fx.forge.set(pr(2, 40, "TWO"))
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 2, Closed: true})
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	fx.at = fx.at.Add(askLag)
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	asks, err = fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, asks)
}

// TestClosedByWebhookUnread: of a forge that tells of none by number one closed
// is read again soon while the list has it.
func TestClosedByWebhookUnread(t *testing.T) {
	fx := newFixture(t, nil)
	fx.queue(t)
	fx.forge.set(pr(1, 10, "one"))
	fx.read(t)
	fx.Changed(model.PullAsk{RepoID: fx.repo.ID, Number: 1, Closed: true, UpdatedAt: 20})
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, fx.at.Add(askRetry).Unix(), fx.status(t).DueAt)
	fx.forge.set()
	fx.at = fx.at.Add(askRetry)
	_, err = fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, fx.openNumbers(t))
	asks, err := fx.store.PullAsks(fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, asks)
}

// TestRefusalIsNoLimit: a read not made for a known limit does not make it
// longer.
func TestRefusalIsNoLimit(t *testing.T) {
	fx := newFixture(t, nil)
	until := fx.at.Add(10 * time.Second).Unix()
	require.NoError(t, fx.store.PullLimitSave(fx.repo.UserID, until))
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Zero(t, fx.forge.calls)
	limit, err := fx.store.PullLimit(fx.repo.UserID)
	require.NoError(t, err)
	assert.Equal(t, until, limit.Until)
	assert.Equal(t, until, fx.status(t).DueAt)
	assert.Zero(t, testutil.ToFloat64(fx.reads.WithLabelValues("limited")))
}

// TestFirstListOfTheRepo: the list must be of this repo also while none of its
// pull requests is kept.
func TestFirstListOfTheRepo(t *testing.T) {
	fx := newFixture(t, nil)
	fx.forge.set(pr(1, 10, "of another"))
	fx.forge.nameID = "another"
	fx.read(t)
	assert.Empty(t, fx.openNumbers(t))
	assert.Contains(t, fx.status(t).Error, errOtherRepo.Error())
	fx.forge.nameID = "r1"
	fx.read(t)
	assert.Equal(t, []int64{1}, fx.openNumbers(t))
}

// lateStore lets another read ask a forge that is down as this one is about to.
type lateStore struct{ store.Store }

func (l lateStore) PullDownProbe(limit *model.PullLimit, until int64) (bool, error) {
	if _, err := l.Store.PullDownProbe(limit, until+1); err != nil {
		return false, err
	}
	return l.Store.PullDownProbe(limit, until)
}

// TestForgeDownOneAsks: of two reads that find a forge down due to be asked
// again, one asks it.
func TestForgeDownOneAsks(t *testing.T) {
	fx := newFixture(t, nil)
	at := fx.at.Unix()
	require.NoError(t, fx.store.PullDownSave(fx.repo.UserID, at-90, at-30, at-90))
	fx.store = lateStore{fx.store}
	_, err := fx.Sync(t.Context(), fx.repo.ID)
	require.NoError(t, err)
	assert.Zero(t, fx.forge.calls)
	assert.Equal(t, fx.at.Add(probeFor).Unix(), fx.status(t).DueAt)
}
