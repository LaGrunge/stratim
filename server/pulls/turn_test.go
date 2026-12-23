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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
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
	assert.Equal(t, model.PullGroupPending, fx.group(t), "its review is not read")
	fx.after(t, 0)
	row := fx.pull(t, 1)
	assert.Equal(t, model.PullTurn{
		Group: model.PullGroupAwaitingReview, MoverRole: model.PullRoleReviewer, Movers: []string{"carl"}, WaitingSince: asked,
		Tasks: []model.PullTask{{Login: "carl", Kind: model.PullTaskReview, Since: asked}}, FlipAt: asked + 2*day + 1,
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
	fx.flip()
	assert.Equal(t, row.Rev, fx.pull(t, 1).Rev, "not due")
	fx.at = time.Unix(row.FlipAt, 0)
	fx.flip()
	row = fx.pull(t, 1)
	assert.Equal(t, model.PullGroupReviewersSilent, row.Group)
	assert.Greater(t, row.FlipAt, fx.at.Unix())
	fx.flip()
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

// TestTurnOfMain: the end of a run of the default branch has the red pull
// requests judged again.
func TestTurnOfMain(t *testing.T) {
	fx, _ := newPagedFixture(t)
	fx.repo.Branch = "main"
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	observer := NewHeadObserver(fx.Reader)
	run := func(p model.Pipeline, status model.StatusValue) {
		t.Helper()
		p.RepoID, p.Status, p.Finished = fx.repo.ID, status, 9
		require.NoError(t, fx.store.CreatePipeline(&p))
		require.NoError(t, fx.store.WorkflowsCreate([]*model.Workflow{{
			PipelineID: p.ID, PID: 1, Name: "test", State: status,
			Children: []*model.Step{{UUID: p.Commit + string(status), PipelineID: p.ID, PID: 2, PPID: 1, Name: "unit", State: status, Failure: model.FailureFail}},
		}}))
		observer.Observe(fx.repo, &p)
		fx.judgeEnded()
	}
	main := func(sender, commit string, status model.StatusValue) {
		t.Helper()
		run(model.Pipeline{Event: model.EventPush, Branch: "main", Ref: "refs/heads/main", Sender: sender, Commit: commit}, status)
	}
	red := openPR(10, "a")
	red.TargetBranch = "main"
	fx.hooked(red)
	run(model.Pipeline{Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "a", Branch: "main"}, model.StatusFailure)
	assert.Equal(t, model.PullGroupReadyRed, fx.group(t))
	main("bert", "m1", model.StatusFailure)
	assert.Equal(t, model.PullGroupReadyRed, fx.group(t))
	main("carl", "m2", model.StatusFailure)
	row := fx.pull(t, 1)
	assert.Equal(t, []any{model.PullGroupMainRed, model.PullRoleMainOwner, []string{"carl"}}, []any{row.Group, row.MoverRole, row.Movers})
	main("dora", "m3", model.StatusFailure)
	assert.Equal(t, []string{"dora"}, fx.pull(t, 1).Movers)
	main("dora", "m4", model.StatusSuccess)
	assert.Equal(t, model.PullGroupReadyRed, fx.group(t))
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
	row.PullTurn = turnOf(row, true, time.Unix(200, 0))
	since := row.WaitingSince
	require.NotZero(t, since)
	row.ForgeUpdatedAt = 150
	assert.Equal(t, since, turnOf(row, true, time.Unix(200, 0)).WaitingSince)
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
			HeadFinishedAt: at(), HeadStale: r.IntN(3) == 0, MainOwner: pick(r, "", "carl"), ReviewOf: r.Int64N(3), OpenThreads: r.IntN(2),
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
		row.PullTurn = turnOf(row, reviews, time.Unix(now, 0))
		require.NotEmpty(t, row.Group)
		until := row.FlipAt - 1
		if row.FlipAt == 0 {
			until = now + 100*day
		}
		for _, then := range []int64{now, until} {
			again := turnOf(row, reviews, time.Unix(then, 0))
			require.True(t, again.Equal(&row.PullTurn), "%+v\n%+v\nof %+v", again, row.PullTurn, row)
		}
	}
}
