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

package pulls

import (
	"context"
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

func (fx *fixture) group(t *testing.T) model.PullGroup {
	t.Helper()
	return fx.pull(t, 1).Group
}

// ran stores a pipeline of pull request 1 on its head, h, and has it observed.
func (fx *fixture) ran(t *testing.T, status model.StatusValue) {
	t.Helper()
	p := &model.Pipeline{
		RepoID: fx.repo.ID, Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "h", Status: status,
		Started: fx.at.Unix(), Finished: fx.at.Unix(),
	}
	require.NoError(t, fx.store.CreatePipeline(p))
	NewHeadObserver(fx.Reader).Observe(fx.repo, p)
}

// TestTurnStored: every write of a pull request tells what it waits for of the
// whole row, its review and its CI too.
func TestTurnStored(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	s.Requested = []forge_types.PullReviewer{{PullUser: user("carl")}}
	asked := fx.at.Unix()
	s.Events = []forge_types.PullEvent{{Kind: forge_types.PullEventRequested, At: asked, Actor: user("anna"), Subject: forge_types.PullReviewer{PullUser: user("carl")}}}
	fx.read(t)
	assert.Equal(t, model.PullGroupNoCI, fx.group(t))
	fx.ran(t, model.StatusSuccess)
	assert.Equal(t, model.PullGroupReviewsUnread, fx.group(t), "its review is not read")
	assert.Equal(t, ReviewsUnread, fx.pull(t, 1).Reviews)
	fx.after(t, 0)
	row := fx.pull(t, 1)
	assert.Equal(t, model.PullTurn{
		Group: model.PullGroupAwaitingReview, MoverRole: model.PullRoleReviewer, Movers: []string{"carl"}, WaitingSince: asked,
		Tasks: []model.PullTask{{Login: "carl", Kind: model.PullTaskReview, Since: asked}}, Reviews: ReviewsRead, FlipAt: asked + 2*day + 1,
	}, row.PullTurn)

	// a push to its base makes unknown whether it merges, not what it waits for
	fx.BasePushed(fx.repo, "main")
	was := row.PullTurn
	row = fx.pull(t, 1)
	assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
	_, err := fx.writer.Apply(fx.repo, 1, nil, unchanged)
	require.NoError(t, err)
	assert.Equal(t, was, fx.pull(t, 1).PullTurn)

	// the time alone
	fx.flip(t.Context())
	assert.Equal(t, row.Rev, fx.pull(t, 1).Rev, "not due")
	fx.at = time.Unix(row.FlipAt, 0)
	fx.flip(t.Context())
	row = fx.pull(t, 1)
	assert.Equal(t, model.PullGroupReviewersSilent, row.Group)
	assert.Greater(t, row.FlipAt, fx.at.Unix())
	fx.flip(t.Context())
	assert.Equal(t, row.Rev, fx.pull(t, 1).Rev, "once")

	fx.ran(t, model.StatusFailure)
	row = fx.pull(t, 1)
	assert.Equal(t, []any{model.PullGroupReadyRed, model.PullRoleAuthor, []string{"anna"}, fx.at.Unix()}, []any{row.Group, row.MoverRole, row.Movers, row.WaitingSince})

	fx.hooked(endedPR(1, fx.at.Unix(), model.PullMerged))
	assert.Equal(t, model.PullTurn{}, fx.pull(t, 1).PullTurn, "it waits for nothing")
}

// TestTurnRefold: rows that tell nothing of what they wait for, or another, get
// it as the server starts and with each read.
func TestTurnRefold(t *testing.T) {
	fx, _ := newPagedFixture(t)
	require.NoError(t, savePull(fx.store, fx.repo, &model.Pull{Number: 1, State: model.PullOpen, Title: "one", Author: "anna", HeadSHA: "h", BaseRef: "main", LastPushAt: 7}))
	assert.Empty(t, fx.group(t))
	fx.refoldAll(t.Context())
	row := fx.pull(t, 1)
	assert.Equal(t, model.PullGroupNoCI, row.Group)
	assert.EqualValues(t, 7, row.WaitingSince)
	fx.refoldAll(t.Context())
	assert.Equal(t, row.Rev, fx.pull(t, 1).Rev)
}

// TestTurnRefoldAgain: of rows that are right, one of a pull request that waits
// for the owner of the default branch too, none is written.
func TestTurnRefoldAgain(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.repo.Branch = "main"
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	run := func(p model.Pipeline) {
		t.Helper()
		p.RepoID, p.Status, p.Finished = fx.repo.ID, model.StatusFailure, 9
		require.NoError(t, fx.store.CreatePipeline(&p))
		require.NoError(t, fx.store.WorkflowsCreate([]*model.Workflow{{
			PipelineID: p.ID, PID: 1, Name: "test", State: p.Status,
			Children: []*model.Step{{UUID: p.Commit, PipelineID: p.ID, PID: 2, PPID: 1, Name: "unit", State: p.Status, Failure: model.FailureFail}},
		}}))
	}
	for number := range int64(3) {
		require.NoError(t, savePull(fx.store, fx.repo, &model.Pull{Number: number + 1, State: model.PullOpen, Author: "anna", HeadSHA: "h", BaseRef: "main", LastPushAt: 7}))
	}
	run(model.Pipeline{Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "h", Branch: "main"})
	for _, commit := range []string{"m1", "m2"} {
		run(model.Pipeline{Event: model.EventPush, Branch: "main", Ref: "refs/heads/main", Sender: "bert", Commit: commit})
	}
	st := &failingStore{PullStore: fx.store}
	fx.writer.store = st
	require.NoError(t, fx.refold(t.Context(), fx.repo))
	assert.ElementsMatch(t, []int64{1, 2, 3}, st.tried)
	assert.Equal(t, model.PullGroupMainRed, fx.group(t))
	st.tried = nil
	fx.at = fx.at.Add(time.Second)
	require.NoError(t, fx.refold(t.Context(), fx.repo))
	assert.Empty(t, st.tried)
}

// TestTurnOfMain: the end of a run of the default branch has the red pull
// requests judged again.
func TestTurnOfMain(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.repo.Branch = "main"
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	observer := NewHeadObserver(fx.Reader)
	run := func(p model.Pipeline, status model.StatusValue) *model.Pipeline {
		t.Helper()
		p.RepoID, p.Status, p.Finished = fx.repo.ID, status, 9
		require.NoError(t, fx.store.CreatePipeline(&p))
		require.NoError(t, fx.store.WorkflowsCreate([]*model.Workflow{{
			PipelineID: p.ID, PID: 1, Name: "test", State: status,
			Children: []*model.Step{{UUID: p.Commit + string(status), PipelineID: p.ID, PID: 2, PPID: 1, Name: "unit", State: status, Failure: model.FailureFail}},
		}}))
		observer.Observe(fx.repo, &p)
		fx.judgeEnded(t.Context())
		return &p
	}
	main := func(sender, commit string, status model.StatusValue) *model.Pipeline {
		t.Helper()
		return run(model.Pipeline{Event: model.EventPush, Branch: "main", Ref: "refs/heads/main", Sender: sender, Commit: commit}, status)
	}
	waits := func(group model.PullGroup, mover string, since int64) {
		t.Helper()
		row := fx.pull(t, 1)
		assert.Equal(t, []any{group, []string{mover}, since}, []any{row.Group, row.Movers, row.WaitingSince})
	}
	later := func() int64 {
		fx.at = fx.at.Add(time.Hour)
		return fx.at.Unix()
	}
	fx.hooked(openPR(10, "a"))
	run(model.Pipeline{Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "a", Branch: "main"}, model.StatusFailure)
	waits(model.PullGroupReadyRed, "anna", 9)
	main("bert", "m1", model.StatusFailure)
	waits(model.PullGroupReadyRed, "anna", 9)
	since := later()
	main("carl", "m2", model.StatusFailure)
	waits(model.PullGroupMainRed, "carl", since)
	assert.Equal(t, model.PullRoleMainOwner, fx.pull(t, 1).MoverRole)
	later()
	main("carl", "m3", model.StatusFailure)
	waits(model.PullGroupMainRed, "carl", since)
	since = later()
	main("dora", "m4", model.StatusFailure)
	waits(model.PullGroupMainRed, "dora", since)
	since = later()
	green := main("dora", "m5", model.StatusSuccess)
	waits(model.PullGroupReadyRed, "anna", since)

	// deleted: it is broken again
	since = later()
	require.NoError(t, fx.store.DeletePipeline(green))
	fx.Refold(fx.repo, green)
	fx.judgeEnded(t.Context())
	waits(model.PullGroupMainRed, "dora", since)

	// pushed to, it is not for the owner of the branch any more
	fx.hooked(openPR(20, "b"))
	assert.Equal(t, model.PullGroupNoCI, fx.group(t))
}

// TestCronEnded: how a cron is broken is told as its run ends, before the timer,
// and is not once the run is deleted or the cron disabled.
func TestCronEnded(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.repo.Branch = "main"
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	cron := &model.Cron{RepoID: fx.repo.ID, Name: "nightly", Schedule: "@daily", Enabled: true}
	require.NoError(t, fx.store.CronCreate(cron, model.ChangedBy{}))
	observer := NewHeadObserver(fx.Reader)
	run := func(event model.WebhookEvent, status model.StatusValue) *model.Pipeline {
		p := &model.Pipeline{RepoID: fx.repo.ID, Event: event, Cron: "nightly", Branch: "main", Status: status}
		require.NoError(t, fx.store.CreatePipeline(p))
		observer.Observe(fx.repo, p)
		return p
	}
	broken := func() int {
		breaks, err := fx.store.MainBreaks(fx.repo.ID)
		require.NoError(t, err)
		return len(breaks)
	}
	red := run(model.EventCron, model.StatusFailure)
	assert.Equal(t, 1, broken())
	fx.mu.Lock()
	assert.Empty(t, fx.ended, "no pull request waits for a cron")
	fx.mu.Unlock()

	require.NoError(t, fx.store.DeletePipeline(red))
	fx.Refold(fx.repo, red)
	assert.Zero(t, broken())

	run(model.EventCron, model.StatusFailure)
	cron.Enabled = false
	require.NoError(t, fx.store.CronUpdate(fx.repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
	run(model.EventManual, model.StatusFailure)
	assert.Equal(t, 1, broken(), "of neither")
	fx.CronsChanged(fx.repo.ID)
	fx.judgeEnded(t.Context())
	assert.Zero(t, broken())
}

// judgeStore counts what is judged as runs end, and fails to while broken.
type judgeStore struct {
	store.Store
	broken bool
	judged int
}

func (s *judgeStore) PullMainJudgeOf(repo *model.Repo, run *model.Pipeline) error {
	s.judged++
	if s.broken {
		return errors.New("locked")
	}
	return s.Store.PullMainJudgeOf(repo, run)
}

// TestMainJudgedOnce: a run is judged as it ends, not with each of its steps told
// after that, and when it is deleted; the timer judges again what failed to be.
func TestMainJudgedOnce(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.repo.Branch = "main"
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	require.NoError(t, fx.store.CronCreate(&model.Cron{RepoID: fx.repo.ID, Name: "nightly", Schedule: "@daily", Enabled: true}, model.ChangedBy{}))
	st := &judgeStore{Store: fx.store, broken: true}
	fx.store = st
	observer := NewHeadObserver(fx.Reader)
	p := &model.Pipeline{RepoID: fx.repo.ID, Event: model.EventCron, Cron: "nightly", Branch: "main", Status: model.StatusFailure}
	require.NoError(t, fx.store.CreatePipeline(p))
	for range 5 {
		observer.Observe(fx.repo, p)
	}
	assert.Equal(t, 1, st.judged)
	breaks, err := fx.store.MainBreaks(fx.repo.ID)
	require.NoError(t, err)
	assert.Empty(t, breaks)
	fx.judgeEnded(t.Context())
	breaks, err = fx.store.MainBreaks(fx.repo.ID)
	require.NoError(t, err)
	assert.Len(t, breaks, 1)

	p.Status = model.StatusKilled
	observer.Observe(fx.repo, p)
	assert.Equal(t, 2, st.judged, "it ended otherwise")
	fx.Refold(fx.repo, p)
	fx.Refold(fx.repo, p)
	assert.Equal(t, 4, st.judged)
	for id := range int64(2 * ranKept) {
		observer.firstEnd(&model.Pipeline{ID: 1000 + id, Status: model.StatusKilled})
	}
	assert.Len(t, observer.ran, ranKept)
	assert.Len(t, observer.ended, ranKept)
}

// TestTurnNoRun: a pipeline is waited for 10 minutes after the pull request is
// opened or made ready, whatever the age of its head commit.
func TestTurnNoRun(t *testing.T) {
	fx, f := newReviewFixture(t)
	opened := fx.at.Unix()
	p := openPR(opened, "h")
	p.CreatedAt = opened
	s := f.told(1, opened)
	s.CreatedAt, s.HeadCommittedAt = opened, opened-day
	s.Requested = []forge_types.PullReviewer{{PullUser: user("carl")}}
	s.Events = []forge_types.PullEvent{{Kind: forge_types.PullEventRequested, At: opened, Actor: user("anna"), Subject: forge_types.PullReviewer{PullUser: user("carl")}}}
	waits := func() {
		t.Helper()
		row := fx.pull(t, 1)
		assert.Equal(t, opened-day, row.LastPushAt)
		assert.Equal(t, model.PullGroupNoCI, row.Group)
		assert.Equal(t, fx.at.Add(-15*time.Second).Add(RunsWithin).Unix()+1, row.FlipAt)
	}
	fx.hooked(p)
	fx.after(t, 15*time.Second)
	waits()

	later := func(draft bool) {
		t.Helper()
		fx.at = fx.at.Add(time.Hour)
		p.UpdatedAt, p.Draft = fx.at.Unix(), draft
		fx.hooked(p)
	}
	later(true)
	later(false)
	assert.Equal(t, model.PullGroupNoCI, fx.group(t), "its review is not read since")
	s.Events = append(s.Events, forge_types.PullEvent{Kind: forge_types.PullEventReady, At: fx.at.Unix(), Actor: user("anna")})
	fx.after(t, 15*time.Second)
	waits()

	fx.at = time.Unix(fx.pull(t, 1).FlipAt, 0)
	fx.flip(t.Context())
	row := fx.pull(t, 1)
	assert.Equal(t, model.PullGroupAwaitingReview, row.Group)
	assert.Equal(t, []model.PullTag{model.PullTagNoCI}, row.Also)
}

// failingStore fails to write the pull requests with the numbers.
type failingStore struct {
	store.PullStore
	fail  map[int64]bool
	tried []int64
}

func (s *failingStore) PullApply(repo *model.Repo, number, read int64, change func(*model.Pull) bool, settle func(*model.Pull, model.PullAround) bool) (was, is *model.Pull, err error) {
	s.tried = append(s.tried, number)
	if s.fail[number] {
		return nil, nil, errors.New("locked")
	}
	return s.PullStore.PullApply(repo, number, read, change, settle)
}

// TestTurnFails: a pull request the store fails to write does not stop the
// others of a repo, and they are judged again; the timer stops at it.
func TestTurnFails(t *testing.T) {
	fx, _ := newPagedFixture(t)
	for number := range int64(3) {
		require.NoError(t, savePull(fx.store, fx.repo, &model.Pull{Number: number + 1, State: model.PullOpen, Author: "anna", HeadSHA: "h"}))
	}
	st := &failingStore{PullStore: fx.store, fail: map[int64]bool{2: true}}
	fx.writer.store = st
	fx.mainEnded(fx.repo.ID)
	fx.judgeEnded(t.Context())
	groups := func() (groups []model.PullGroup) {
		for number := range int64(3) {
			groups = append(groups, fx.pull(t, number+1).Group)
		}
		return groups
	}
	assert.Equal(t, []model.PullGroup{model.PullGroupNoCI, "", model.PullGroupNoCI}, groups())
	st.fail = nil
	fx.judgeEnded(t.Context())
	assert.Equal(t, []model.PullGroup{model.PullGroupNoCI, model.PullGroupNoCI, model.PullGroupNoCI}, groups())
	st.tried = nil
	fx.judgeEnded(t.Context())
	assert.Empty(t, st.tried, "judged")

	for number := range int64(3) {
		row := fx.pull(t, number+1)
		row.FlipAt = number + 1
		require.NoError(t, savePull(fx.store, fx.repo, row))
	}
	st.fail = map[int64]bool{2: true}
	fx.flip(t.Context())
	assert.Equal(t, []int64{1, 2}, st.tried)
	st.tried = nil
	over, stop := context.WithCancelCause(t.Context())
	stop(nil)
	fx.flip(over)
	assert.Empty(t, st.tried)
}

// TestReopened: one that is opened again waits since then, not since before it
// was closed.
func TestReopened(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	s.Events = []forge_types.PullEvent{{Kind: forge_types.PullEventReview, At: fx.at.Unix(), Actor: user("bert"), State: model.PullReviewApproved}}
	fx.read(t)
	fx.ran(t, model.StatusSuccess)
	fx.after(t, 0)
	assert.Equal(t, model.PullGroupApprovedMerge, fx.group(t))
	assert.Zero(t, fx.pull(t, 1).ReopenedAt)

	opened := openPR(fx.at.Unix(), "h")
	opened.Author = "anna"
	closed := *opened
	closed.State, closed.ClosedAt = model.PullClosed, fx.at.Unix()
	fx.hooked(&closed)
	assert.Empty(t, fx.group(t))
	fx.at = fx.at.Add(20 * 24 * time.Hour)
	opened.UpdatedAt = fx.at.Unix()
	fx.hooked(opened)
	row := fx.pull(t, 1)
	assert.Equal(t, []any{model.PullGroupApprovedMerge, fx.at.Unix()}, []any{row.Group, row.WaitingSince})
	assert.Equal(t, fx.at.Unix()+14*day+1, row.FlipAt)
}

// TestTurnForgeUnknown: while it is not known which forge a repo is of, what it
// was told to tell of reviews holds.
func TestTurnForgeUnknown(t *testing.T) {
	for _, tells := range []bool{true, false} {
		var fx *fixture
		if tells {
			fx, _ = newReviewFixture(t)
		} else {
			fx, _ = newPagedFixture(t)
		}
		fx.hooked(openPR(10, "h"))
		fx.ran(t, model.StatusSuccess)
		row := fx.pull(t, 1)
		want := ReviewsUnsupported
		if tells {
			want = ReviewsUnread
		}
		assert.Equal(t, want, row.Reviews)
		fx.forgeOf = func(*model.Repo) (forge.Forge, error) { return nil, errors.New("no database") }
		changed, err := fx.writer.Apply(fx.repo, 1, nil, unchanged)
		require.NoError(t, err)
		assert.False(t, changed)
	}
}

// TestTurnOfBot: a bot has no move, also where the forge does not tell it is
// one but by its name.
func TestTurnOfBot(t *testing.T) {
	fx, _ := newPagedFixture(t)
	told := openPR(10, "h")
	told.Author = "renovate[bot]"
	fx.hooked(told)
	fx.ran(t, model.StatusFailure)
	row := fx.pull(t, 1)
	assert.Equal(t, []any{model.PullGroupReadyRed, []string(nil), model.PullOrphanBotAuthor}, []any{row.Group, row.Movers, row.Orphan})
}

// TestTurnInProgress: it waits for its pipeline since that was made, also once
// it starts.
func TestTurnInProgress(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.hooked(openPR(10, "h"))
	p := &model.Pipeline{RepoID: fx.repo.ID, Event: model.EventPull, PullRequest: "1", Commit: "h", Status: model.StatusPending}
	require.NoError(t, fx.store.CreatePipeline(p))
	observer := NewHeadObserver(fx.Reader)
	observer.Observe(fx.repo, p)
	row := fx.pull(t, 1)
	assert.Equal(t, []any{model.PullGroupInProgress, p.Created}, []any{row.Group, row.WaitingSince})
	p.Status, p.Started = model.StatusRunning, p.Created+30
	require.NoError(t, fx.store.UpdatePipeline(p))
	observer.Observe(fx.repo, p)
	is := fx.pull(t, 1)
	assert.Equal(t, model.StatusRunning, is.HeadStatus)
	assert.Equal(t, p.Created, is.WaitingSince)
	assert.False(t, shown(row, is), "the pipeline tells it")
}

// TestBlockedThenGreen: the forge is asked again whether a pull request may be
// merged once its CI passed, if it was blocked: that was what it lacked.
func TestBlockedThenGreen(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	s.MergeState = model.PullMergeStateBlocked
	s.Events = []forge_types.PullEvent{{Kind: forge_types.PullEventReview, At: 600, Actor: user("bert"), State: model.PullReviewApproved}}
	fx.read(t)
	fx.ran(t, model.StatusRunning)
	fx.after(t, 0)
	asked := f.merges
	fx.at = fx.at.Add(time.Minute)
	fx.ran(t, model.StatusSuccess)
	assert.Equal(t, model.PullGroupApprovedBlocked, fx.group(t))

	s.MergeState = model.PullMergeStateReady
	fx.after(t, mergeSettle)
	assert.Equal(t, asked+1, f.merges)
	assert.Equal(t, model.PullGroupApprovedMerge, fx.group(t))
}

// TestTurnHeld: a row told of anything but its waiting waits since then still.
func TestTurnHeld(t *testing.T) {
	row := &model.Pull{State: model.PullOpen, Author: "anna", Title: "[DNM] one", ForgeUpdatedAt: 100, ReviewOf: 1, HeadPipelineID: 1, HeadStatus: model.StatusSuccess}
	row.PullTurn = turnOf(row, model.SettingsInForce{}, true, time.Unix(200, 0))
	since := row.WaitingSince
	require.NotZero(t, since)
	row.ForgeUpdatedAt = 150
	assert.Equal(t, since, turnOf(row, model.SettingsInForce{}, true, time.Unix(200, 0)).WaitingSince)
}

// TestTurnIsKept: until FlipAt the row tells what it would be told to wait for
// anew, and writing that changes nothing.
func TestTurnIsKept(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6)) //nolint:gosec // a test
	at := func() int64 { return pick(r, 0, now-r.Int64N(20*day)) }
	for range sampled(20_000) {
		row := &model.Pull{
			State: model.PullOpen, Author: pick(r, "anna", "anna", ""), AuthorBot: r.IntN(9) == 0, Draft: r.IntN(5) == 0, Title: pick(r, "one", "one", "DNM: one"),
			ForgeUpdatedAt: at(), LastPushAt: at(), LastAuthorAt: at(), ReadySince: at(), WithdrawnAt: at(),
			Mergeable:  pick(r, model.PullMergeableYes, model.PullMergeableNo, model.PullMergeableUnknown),
			MergeState: pick(r, model.PullMergeStateReady, model.PullMergeStateBehind, model.PullMergeStateBlocked, model.PullMergeStateUnknown),
			MergeHeld:  pick(r, "", model.PullMergeStateReady, model.PullMergeStateConflicts), ConflictSince: at(), BehindSince: at(), BaseGoneSince: pick(r, 0, 0, at()),
			HeadPipelineID: r.Int64N(4), HeadStatus: pick(r, model.StatusSuccess, model.StatusSuccess, model.StatusFailure, model.StatusRunning, model.StatusBlocked, model.StatusKilled),
			HeadFinishedAt: at(), HeadFailingAt: pick(r, 0, at()), HeadStale: r.IntN(3) == 0, MainOwner: pick(r, "", "carl"), ReviewOf: r.Int64N(3), OpenThreads: r.IntN(2),
		}
		for _, login := range []string{"bert", "dora"} {
			if r.IntN(3) > 0 {
				row.Reviewers = append(row.Reviewers, model.PullReviewer{
					Login: login, Requested: r.IntN(2) == 0, RequestedAt: at(), State: pick(r, "", model.PullReviewApproved, model.PullReviewChangesRequested, model.PullReviewCommented),
					ReviewedAt: at(), StateAt: at(), UnansweredSince: pick(r, 0, at()), AnsweredAt: at(),
				})
			}
		}
		reviews := r.IntN(4) > 0
		settings := storetest.InForce(t, model.ReviewBeforeMerge.Patch(pick(r, model.ReviewRequired, model.ReviewNotRequired)))
		row.PullTurn = turnOf(row, settings, reviews, time.Unix(now, 0))
		require.NotEmpty(t, row.Group)
		until := row.FlipAt - 1
		if row.FlipAt == 0 {
			until = now + 100*day
		}
		for _, then := range []int64{now, until} {
			again := turnOf(row, settings, reviews, time.Unix(then, 0))
			require.True(t, again.Equal(&row.PullTurn), "%+v\n%+v\nof %+v", again, row.PullTurn, row)
		}
	}
}
