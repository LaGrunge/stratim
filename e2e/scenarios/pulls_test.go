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

package scenarios

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// getPulls gets the path under /api/v2/pulls as the owner of the repo.
func getPulls(t *testing.T, env *setup.ServerEnv, path string, out any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.APIURL(t)+"/api/v2/pulls"+path, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, path)
	require.NoError(t, json.NewDecoder(resp.Body).Decode(out))
}

// TestPullsKept: the pull requests of the forge are kept in the store: told
// at once after a restart with no call of the forge, and one that ended
// keeps its page, told after its webhook how it did.
func TestPullsKept(t *testing.T) {
	env := setup.StartServer(t.Context(), t, nil)
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	env.OpenPulls.Set(repo.ID, []*model.PullRequest{
		{Index: "7", Title: "Fix the join", Author: "anna", HeadSHA: "a7", UpdatedAt: 100},
		{Index: "8", Title: "Bump a pin", Author: "anna", HeadSHA: "a8", UpdatedAt: 100},
	})
	env.Pulls.Changed(model.PullAsk{RepoID: repo.ID, Number: 0})
	get := func(path string, out any) {
		t.Helper()
		getPulls(t, env, path, out)
	}
	numbers := func() []int64 {
		var list view.PullList
		get("", &list)
		assert.Empty(t, list.Errors)
		found := []int64{}
		for _, p := range list.Items {
			found = append(found, p.Number)
		}
		return found
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var list view.PullList
		get("", &list)
		assert.Len(c, list.Items, 2)
	}, 10*time.Second, 50*time.Millisecond, "read from the forge")

	calls := env.OpenPulls.Calls()
	env.RestartServer(t)
	assert.ElementsMatch(t, []int64{7, 8}, numbers(), "told by the first request after the restart")
	assert.Equal(t, calls, env.OpenPulls.Calls(), "no forge asked")

	env.OpenPulls.End(repo.ID, 7, model.PullMerged)
	env.Pulls.Changed(model.PullAsk{RepoID: repo.ID, Number: 7})
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var d view.PullDetail
		get("/"+repo.FullName+"/7", &d)
		assert.Equal(c, "merged", d.Pull.State)
	}, 10*time.Second, 50*time.Millisecond, "its page tells how it ended")
	require.Eventually(t, func() bool { return len(numbers()) == 1 }, 10*time.Second, 50*time.Millisecond, "the list only those open")
}

// TestPullReviews: the review of an open pull request is told a moment after it
// is listed, and one that changes after its webhook, through a restart too.
func TestPullReviews(t *testing.T) {
	env := setup.StartServer(t.Context(), t, nil)
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	env.OpenPulls.Set(repo.ID, []*model.PullRequest{{Index: "7", Title: "Fix the join", Author: "anna", HeadSHA: "a7", TargetBranch: "main", UpdatedAt: 100}})
	review := forge_types.PullSnapshot{
		Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts,
		Requested: []forge_types.PullReviewer{{Login: "bert"}},
	}
	env.OpenPulls.Review(repo.ID, 7, review)
	env.Pulls.Changed(model.PullAsk{RepoID: repo.ID})
	eventually := func(check func(*assert.CollectT, view.PullView)) {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			var list view.PullList
			getPulls(t, env, "", &list)
			if assert.Len(c, list.Items, 1) {
				check(c, list.Items[0])
			}
		}, 15*time.Second, 50*time.Millisecond)
	}
	eventually(func(c *assert.CollectT, p view.PullView) {
		assert.Equal(c, []view.PullReviewer{{Login: "bert", Requested: true}}, p.Reviewers)
		assert.NotEmpty(c, p.ConflictSince)
		assert.Equal(c, "conflicts", p.MergeState)
	})

	env.RestartServer(t)
	review.Requested = nil
	review.Events = []forge_types.PullEvent{{Kind: forge_types.PullEventReview, At: 200, Actor: forge_types.PullUser{Login: "bert"}, State: model.PullReviewApproved}}
	review.Threads = []forge_types.PullThread{{ID: "t", Path: "a.go", Total: 1, Comments: []forge_types.PullComment{{Author: forge_types.PullUser{Login: "bert"}, At: 200}}}}
	env.OpenPulls.Review(repo.ID, 7, review)
	status, _ := env.Deliver(t, "review-1", setup.HookPayload{Reviewed: 7})
	require.Less(t, status, 300)
	eventually(func(c *assert.CollectT, p view.PullView) {
		assert.Equal(c, []view.PullReviewer{{Login: "bert", State: "approved", ReviewedAt: view.TimeAt(200)}}, p.Reviewers)
		assert.Equal(c, new(1), p.ThreadsOpen)
		assert.Equal(c, []string{"no_ci", "author", "anna"}, append([]string{p.Group, p.MoverRole}, p.Movers...))
	})

	// its CI passes: it waits for the conflicts to be resolved, which its event
	// tells
	sub, _ := env.Events.Subscribe(events.Filter{RepoIDs: []int64{repo.ID}, MinSeverity: events.Debug}, events.Cursor{})
	defer sub.Close()
	p := &model.Pipeline{
		RepoID: repo.ID, Event: model.EventPull, PullRequest: "7", Ref: "refs/pull/7/head", Commit: "a7",
		Status: model.StatusSuccess, Started: 300, Finished: 400,
	}
	require.NoError(t, env.Store.CreatePipeline(p))
	require.NoError(t, server.Config.Services.Scheduler.PublishPipelineEvent(t.Context(), repo, p))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		r, err := sub.Next(ctx)
		require.NoError(t, err)
		if r.Event.Type == events.PullUpdated && r.Event.Group == "conflicts" {
			assert.Equal(t, "author", r.Event.MoverRole)
			break
		}
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var list view.PullList
		getPulls(t, env, "?person=BERT", &list)
		if assert.Len(c, list.Items, 1, "who awaits an answer in it") && assert.Len(c, list.Items[0].Unanswered, 1) {
			assert.Equal(c, []string{"conflicts", "bert"}, []string{list.Items[0].Group, list.Items[0].Unanswered[0].Login})
		}
	}, 10*time.Second, 50*time.Millisecond)
	var list view.PullList
	getPulls(t, env, "?person=carl", &list)
	assert.Empty(t, list.Items)
}

// TestPullReviewNotRequired: a repo that asks for no review has a green pull
// request nobody was asked to review wait for its author to merge it, at once and
// after a restart, and since it was green.
func TestPullReviewNotRequired(t *testing.T) {
	env := setup.StartServer(t.Context(), t, nil)
	repo := env.Fixtures.Repo
	require.NoError(t, env.Store.PermUpsert(&model.Perm{
		UserID: env.Fixtures.Owner.ID, RepoID: repo.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix(),
	}))
	env.OpenPulls.Set(repo.ID, []*model.PullRequest{{Index: "7", Title: "Fix the join", Author: "anna", HeadSHA: "a7", TargetBranch: "main", UpdatedAt: 100}})
	env.OpenPulls.Review(repo.ID, 7, forge_types.PullSnapshot{Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady})
	finished := time.Now().Add(-time.Minute).Unix()
	require.NoError(t, env.Store.CreatePipeline(&model.Pipeline{
		RepoID: repo.ID, Event: model.EventPull, PullRequest: "7", Ref: "refs/pull/7/head", Commit: "a7",
		Status: model.StatusSuccess, Started: finished - 60, Finished: finished,
	}))
	env.Pulls.Changed(model.PullAsk{RepoID: repo.ID})
	waitsFor := func(group string) (p view.PullView) {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			var list view.PullList
			getPulls(t, env, "", &list)
			if assert.Len(c, list.Items, 1) {
				p = list.Items[0]
				assert.Equal(c, group, p.Group)
			}
		}, 15*time.Second, 50*time.Millisecond)
		return p
	}
	client := env.OwnerClient(t)
	waitsFor("no_reviewer")

	settings, err := client.RepoSettingsPatch(repo.ID, woodpecker.SettingsChange{Settings: woodpecker.SettingsPatch{woodpecker.SettingReviewBeforeMerge: woodpecker.ReviewNotRequired}})
	require.NoError(t, err)
	require.NotNil(t, settings.Settings[woodpecker.SettingReviewBeforeMerge].Changed)
	assert.Equal(t, woodpecker.SettingValue{
		Value: json.RawMessage(`"not_required"`), From: "repo", FromID: repo.ID, FromName: repo.FullName,
		Own: json.RawMessage(`"not_required"`), Inherited: json.RawMessage(`"required"`), CanChange: true,
		Changed: settings.Settings[woodpecker.SettingReviewBeforeMerge].Changed,
	}, settings.Settings[woodpecker.SettingReviewBeforeMerge])
	p := waitsFor("approved_merge")
	assert.True(t, p.Unreviewed)
	assert.Equal(t, []string{"anna"}, p.Movers)
	assert.Equal(t, view.TimeAt(finished), p.WaitingSince, "not since the setting was changed")

	env.RestartServer(t)
	waitsFor("approved_merge")
	_, err = client.RepoSettingsPatch(repo.ID, woodpecker.SettingsChange{Settings: woodpecker.SettingsPatch{woodpecker.SettingReviewBeforeMerge: nil}})
	require.NoError(t, err)
	waitsFor("no_reviewer")
}

// TestPullWebhook: a webhook of a pull request writes its row and tells it as
// an event, with no call of the forge; the CI of its head is in the row before
// the event of its pipeline.
func TestPullWebhook(t *testing.T) {
	env := setup.StartServer(t.Context(), t, nil)
	repo := env.Fixtures.Repo
	sub, _ := env.Events.Subscribe(events.Filter{RepoIDs: []int64{repo.ID}, MinSeverity: events.Debug}, events.Cursor{})
	defer sub.Close()
	next := func() events.Event {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		r, err := sub.Next(ctx)
		require.NoError(t, err)
		return r.Event
	}
	env.OpenPulls.Set(repo.ID, []*model.PullRequest{{Index: "7", Title: "Fix the join", Author: "anna", HeadSHA: "a7", UpdatedAt: 100}})
	env.Pulls.Changed(model.PullAsk{RepoID: repo.ID, Number: 0})
	require.Eventually(t, func() bool {
		// the server reads by itself as it starts, maybe before there was one
		_, err := env.Store.PullFind(repo.ID, 7)
		if err != nil {
			return false
		}
		sync, err := env.Store.PullSyncGet(repo.ID)
		return err == nil && sync.DueAt > time.Now().Unix()
	}, 10*time.Second, 50*time.Millisecond, "read from the forge, and no other read due")
	require.Eventually(t, func() bool {
		pull, err := env.Store.PullFind(repo.ID, 7)
		return err == nil && pull.ReviewOf != 0
	}, 10*time.Second, 50*time.Millisecond, "its review too")
	// a row is written before its event is told, so both are taken here
	for range 2 {
		require.Equal(t, events.PullUpdated, next().Type)
	}

	calls := env.OpenPulls.Calls()
	row := func() *model.Pull {
		t.Helper()
		row, err := env.Store.PullFind(repo.ID, 7)
		require.NoError(t, err)
		return row
	}
	deliver := func(guid string, state model.PullState, at int64, title string) {
		t.Helper()
		status, _ := env.Deliver(t, guid, setup.HookPayload{Pull: &forge_types.PullRequest{
			State: state, BaseRepoID: repo.ForgeRemoteID,
			Index: "7", Title: title, Author: "anna", HeadSHA: "a7", UpdatedAt: at,
		}})
		require.Equal(t, 2, status/100)
	}

	deliver("renamed", model.PullOpen, 110, "Fix the outer join")
	ev := next()
	assert.Equal(t, events.PullUpdated, ev.Type)
	assert.EqualValues(t, 7, ev.Pull)
	assert.Equal(t, "open", ev.Status)
	assert.Equal(t, "Fix the outer join", row().Title)

	p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PullRequest: "7", Ref: "refs/pull/7/head", Commit: "a7", Status: model.StatusPending}
	require.NoError(t, env.Store.CreatePipeline(p))
	require.NoError(t, server.Config.Services.Scheduler.PublishPipelineEvent(t.Context(), repo, p))
	assert.Equal(t, events.PullUpdated, next().Type, "before the event of the pipeline")
	assert.Equal(t, p.ID, row().HeadPipelineID)
	assert.Equal(t, p.ID, next().PipelineID)

	// one with no config is deleted: its head has none again
	require.NoError(t, pipeline.Delete(env.Store, repo, p))
	assert.Equal(t, events.PullUpdated, next().Type)
	assert.Zero(t, row().HeadPipelineID)

	// one that comes late changes nothing: the next event is of the one after
	deliver("late", model.PullOpen, 105, "Fix the join")
	deliver("merged", model.PullMerged, 120, "Fix the outer join")
	for ev = next(); ev.Type != events.PullUpdated; ev = next() {
	}
	assert.Equal(t, "merged", ev.Status)
	assert.Equal(t, "Fix the outer join", row().Title)
	assert.Equal(t, calls, env.OpenPulls.Calls(), "no forge asked")
}
