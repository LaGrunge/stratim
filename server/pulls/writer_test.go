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
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// hooked has a webhook of the fixture repo tell the pull request.
func (fx *fixture) hooked(told *forge_types.PullRequest) {
	number, _ := numberOf(&told.PullRequest)
	fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: number, Pull: told})
}

func openPR(at int64, head string) *forge_types.PullRequest {
	p := pr(1, at, "one")
	p.Author, p.HeadSHA, p.TargetBranch, p.CreatedAt = "anna", head, "main", 10
	return &forge_types.PullRequest{PullRequest: *p, State: model.PullOpen, BaseRepoID: "r1"}
}

// known writes that the pull request 1 merges.
func (fx *fixture) known(t *testing.T) {
	t.Helper()
	_, err := fx.writer.Apply(fx.repo, 1, nil, func(row *model.Pull) bool {
		row.Mergeable, row.MergeState = model.PullMergeableYes, model.PullMergeStateReady
		return true
	})
	require.NoError(t, err)
}

// TestHookedInAnyOrder: webhooks that come late, twice or in any order leave
// the row the last of them tells, and ask the forge nothing.
func TestHookedInAnyOrder(t *testing.T) {
	merged := openPR(50, "c")
	merged.State, merged.ClosedAt, merged.MergedAt = model.PullMerged, 50, 50
	told := []*forge_types.PullRequest{openPR(10, "a"), openPR(20, "b"), openPR(30, "b"), openPR(40, "c"), merged}
	for range 30 {
		fx, _ := newPagedFixture(t)
		order := append(rand.Perm(len(told)), rand.IntN(len(told)), rand.IntN(len(told)))
		for _, i := range order {
			fx.hooked(told[i])
		}
		row := fx.pull(t, 1)
		assert.Equal(t, model.PullMerged, row.State, "%v", order)
		assert.Equal(t, "c", row.HeadSHA)
		assert.EqualValues(t, []int64{50, 50, 50}, []int64{row.ForgeUpdatedAt, row.ClosedAt, row.MergedAt})
		asks, err := fx.store.PullAsks(fx.repo.ID)
		require.NoError(t, err)
		assert.Empty(t, asks, "%v", order)
		assert.Zero(t, fx.forge.calls)
	}
}

// TestHookedPush: a push raises when the author last pushed and acted, and
// makes it unknown whether the pull request merges; nothing else does.
func TestHookedPush(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.hooked(openPR(10, "a"))
	fx.known(t)
	fx.hooked(openPR(20, "a"))
	row := fx.pull(t, 1)
	assert.Equal(t, []int64{10, 10}, []int64{row.LastPushAt, row.LastAuthorAt}, "renamed or commented")
	assert.Equal(t, model.PullMergeableYes, row.Mergeable)

	fx.hooked(openPR(30, "b"))
	row = fx.pull(t, 1)
	assert.Equal(t, []int64{30, 30}, []int64{row.LastPushAt, row.LastAuthorAt})
	assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
	assert.Equal(t, model.PullMergeStateUnknown, row.MergeState)

	fx.known(t)
	fx.BasePushed(fx.repo, "another")
	assert.Equal(t, model.PullMergeableYes, fx.pull(t, 1).Mergeable)
	fx.BasePushed(fx.repo, "main")
	row = fx.pull(t, 1)
	assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
	assert.EqualValues(t, 30, row.LastPushAt)

	fx.known(t)
	retargeted := openPR(40, "b")
	retargeted.TargetBranch = "next"
	fx.hooked(retargeted)
	assert.Equal(t, model.PullMergeableUnknown, fx.pull(t, 1).Mergeable)
}

// TestHookedAsks: what a webhook does not settle is asked of the forge.
func TestHookedAsks(t *testing.T) {
	asks := func(fx *fixture) int {
		asks, err := fx.store.PullAsks(fx.repo.ID)
		require.NoError(t, err)
		return len(asks)
	}
	t.Run("a signal", func(t *testing.T) {
		fx, _ := newPagedFixture(t)
		fx.queue(t)
		fx.Hooked(fx.repo, &forge_types.PullRequestHook{Number: 1})
		assert.Equal(t, 1, asks(fx))
	})
	t.Run("closed and opened again in a second", func(t *testing.T) {
		fx, _ := newPagedFixture(t)
		fx.queue(t)
		closed := openPR(20, "a")
		closed.State = model.PullClosed
		fx.hooked(closed)
		require.Zero(t, asks(fx))
		fx.hooked(openPR(20, "a"))
		assert.Equal(t, 1, asks(fx))
	})
	for name, late := range map[string]func(*forge_types.PullRequest){
		"title": func(p *forge_types.PullRequest) { p.Title = "before" },
		"base":  func(p *forge_types.PullRequest) { p.TargetBranch = "before" },
		"draft": func(p *forge_types.PullRequest) { p.Draft = true },
		"head":  func(p *forge_types.PullRequest) { p.HeadSHA = "before" },
	} {
		t.Run("another "+name+" in the same second", func(t *testing.T) {
			fx, _ := newPagedFixture(t)
			fx.queue(t)
			fx.hooked(openPR(20, "a"))
			fx.hooked(openPR(20, "a"))
			require.Zero(t, asks(fx), "the same twice settles")
			told := openPR(20, "a")
			late(told)
			fx.hooked(told)
			assert.Equal(t, 1, asks(fx))
		})
	}
	t.Run("another repo", func(t *testing.T) {
		fx, _ := newPagedFixture(t)
		fx.queue(t)
		other := openPR(20, "a")
		other.BaseRepoID = "another"
		fx.hooked(other)
		assert.Zero(t, asks(fx))
		assert.Empty(t, fx.openNumbers(t))
	})
}

// TestPullUpdated: a change one sees is told as an event, after it is stored;
// what only counts tells the repo, and what changes nothing nobody.
func TestPullUpdated(t *testing.T) {
	fx, _ := newPagedFixture(t)
	hub := events.NewHub(events.Options{})
	var repos []int64
	fx.writer = NewWriter(fx.store, fx.itsForge, hub, func(id int64) { repos = append(repos, id) })
	sub, _ := hub.Subscribe(events.Filter{}, events.Cursor{})
	defer sub.Close()
	told := func() (got []events.Event) {
		for {
			r, ok, err := sub.TryNext()
			require.NoError(t, err)
			if !ok {
				return got
			}
			got = append(got, r.Event)
		}
	}

	fx.hooked(openPR(10, "a"))
	got := told()
	require.Len(t, got, 1)
	assert.Equal(t, events.PullUpdated, got[0].Type)
	assert.Equal(t, "open", got[0].Status)
	assert.EqualValues(t, 1, got[0].Pull)
	assert.Equal(t, fx.repo.ID, got[0].RepoID)
	assert.Zero(t, got[0].PipelineID)

	fx.hooked(openPR(10, "a"))
	assert.Empty(t, told(), "delivered twice")
	assert.Empty(t, repos)

	fx.known(t)
	assert.Empty(t, told(), "no screen has it")
	assert.Equal(t, []int64{fx.repo.ID}, repos)

	p := &model.Pipeline{RepoID: fx.repo.ID, Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "a", Status: model.StatusRunning}
	require.NoError(t, fx.store.CreatePipeline(p))
	observer := NewHeadObserver(fx.Reader)
	observer.Observe(fx.repo, p)
	assert.Len(t, told(), 1)
	assert.Equal(t, model.StatusRunning, fx.pull(t, 1).HeadStatus)
	observer.Observe(fx.repo, p)
	assert.Empty(t, told(), "a step of it changed")

	p.Status, p.Finished = model.StatusSuccess, 77
	require.NoError(t, fx.store.UpdatePipeline(p))
	observer.Observe(fx.repo, p)
	got = told()
	require.Len(t, got, 1, "it waits for something else")
	assert.Equal(t, []string{"ci_only", "none"}, []string{got[0].Group, got[0].MoverRole})
	assert.Equal(t, "pull request #1 changed: open, ci_only", got[0].Summary)
	row := fx.pull(t, 1)
	assert.Equal(t, model.StatusSuccess, row.HeadStatus)
	assert.EqualValues(t, 77, row.HeadFinishedAt)

	// approved: no pipeline event tells it, until it starts
	p = &model.Pipeline{RepoID: fx.repo.ID, Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "a", Status: model.StatusBlocked}
	require.NoError(t, fx.store.CreatePipeline(p))
	observer.Observe(fx.repo, p)
	assert.Len(t, told(), 1)
	p.Status = model.StatusPending
	require.NoError(t, fx.store.UpdatePipeline(p))
	observer.Observe(fx.repo, p)
	assert.Len(t, told(), 1)

	// deleted: the one before is the newest again
	require.NoError(t, fx.store.DeletePipeline(p))
	fx.Refold(fx.repo, p)
	assert.Len(t, told(), 1)
	row = fx.pull(t, 1)
	assert.Equal(t, model.StatusSuccess, row.HeadStatus)
	assert.Equal(t, 1, row.Attempts)

	require.NoError(t, fx.writer.Delete(fx.repo, row))
	got = told()
	require.Len(t, got, 1)
	assert.Equal(t, StateGone, got[0].Status)
}

// TestRefold: the CI a server that stopped did not write is written as the
// next starts, and nothing when all rows are right.
func TestRefold(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.hooked(openPR(10, "a"))
	p := &model.Pipeline{RepoID: fx.repo.ID, Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "a", Status: model.StatusFailure}
	require.NoError(t, fx.store.CreatePipeline(p))
	fx.refoldAll(t.Context())
	row := fx.pull(t, 1)
	assert.Equal(t, p.ID, row.HeadPipelineID)
	fx.refoldAll(t.Context())
	assert.Equal(t, row.Rev, fx.pull(t, 1).Rev)
}

// TestShown: what the marks of a pull request are of is told, not what is only
// counted with.
func TestShown(t *testing.T) {
	base := func() *model.Pull {
		return &model.Pull{Rev: 1, ReviewOf: 5, Reviewers: []model.PullReviewer{{Login: "bert", Requested: true}}}
	}
	for name, tt := range map[string]struct {
		change func(*model.Pull)
		want   bool
	}{
		"nothing":        {func(*model.Pull) {}, false},
		"read again":     {func(p *model.Pull) { p.ReviewOf, p.ReviewReadAt, p.ReviewAskedAt = 9, 9, 9 }, false},
		"read first":     {func(p *model.Pull) { p.ReviewOf = 0 }, true},
		"merges":         {func(p *model.Pull) { p.Mergeable, p.MergeState = model.PullMergeableYes, model.PullMergeStateReady }, false},
		"behind":         {func(p *model.Pull) { p.MergeState, p.BehindSince = model.PullMergeStateBehind, 9 }, true},
		"not told":       {func(p *model.Pull) { p.ReviewFailedAt, p.ReviewRetryAt = 9, 9 }, false},
		"conflict":       {func(p *model.Pull) { p.ConflictSince = 9 }, true},
		"open thread":    {func(p *model.Pull) { p.OpenThreads = 1 }, true},
		"verdict":        {func(p *model.Pull) { p.Reviewers[0].State = model.PullReviewApproved }, true},
		"reviewer asked": {func(p *model.Pull) { p.Reviewers = nil }, true},
		"answered":       {func(p *model.Pull) { p.Reviewers[0].AnsweredAt = 9 }, false},
		"CI runs":        {func(p *model.Pull) { p.HeadStatus, p.HeadCreatedAt, p.HeadFinishedAt = model.StatusRunning, 8, 9 }, false},
		"main broken":    {func(p *model.Pull) { p.MainOwner, p.MainOwnerAt = "dora", 9 }, false},                               // but what it waits for then
		"CI fails":       {func(p *model.Pull) { p.HeadFailingAt, p.Also = 9, []model.PullTag{model.PullTagCIRunning} }, false}, // but what it waits for then
		"told of review": {func(p *model.Pull) { p.Reviews = model.PullReviewsRead }, true},
	} {
		is := base()
		tt.change(is)
		assert.Equal(t, tt.want, shown(base(), is), name)
	}
}

// TestHeadsAsFolded: the pipelines of the heads as refold reads them all at
// once are those a write of each row folds.
func TestHeadsAsFolded(t *testing.T) {
	fx, _ := newPagedFixture(t)
	for number, sha := range map[int64]string{1: "a", 2: "a", 3: "", 4: "none", 5: "", 6: "b"} {
		require.NoError(t, savePull(fx.store, fx.repo, &model.Pull{Number: number, State: model.PullOpen, HeadSHA: sha}))
	}
	for i, p := range []struct {
		number, sha string
		event       model.WebhookEvent
	}{
		{"1", "a", model.EventPull},
		{"1", "a", model.EventPull},
		{"1", "older", model.EventPull}, // newer than those of the head
		{"2", "a", model.EventPull},     // the same commit, as of a stacked branch
		{"3", "x", model.EventPull},
		{"3", "y", model.EventPull},
		{"3", "y", model.EventPull},
		{"4", "a", model.EventPull},
		{"6", "b", model.EventPull},
		{"6", "b", model.EventPullClosed},
		{"6", "b", model.EventPullMetadata},
	} {
		require.NoError(t, fx.store.CreatePipeline(&model.Pipeline{
			RepoID: fx.repo.ID, Event: p.event, PullRequest: p.number, Commit: p.sha, Status: model.StatusFailure, Finished: int64(i + 1),
		}))
	}
	open, err := fx.store.PullsOpen(fx.repo.ID)
	require.NoError(t, err)
	heads, err := fx.heads(fx.repo.ID, open)
	require.NoError(t, err)
	attempts := make(map[int64]int)
	for _, row := range open {
		h := heads[row.Number]
		row.FoldHead(h.newest, h.attempts)
		_, err := fx.writer.Apply(fx.repo, row.Number, nil, unchanged)
		require.NoError(t, err)
		folded := fx.pull(t, row.Number)
		row.Rev, row.PullTurn, row.HeadStale = folded.Rev, folded.PullTurn, folded.HeadStale
		assert.Equal(t, folded, row, "pull request %d", row.Number)
		attempts[row.Number] = row.Attempts
	}
	assert.Equal(t, map[int64]int{1: 2, 2: 1, 3: 2, 4: 0, 5: 0, 6: 1}, attempts)
}
