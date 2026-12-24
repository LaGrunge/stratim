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

package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestRepoStatesV2: a repo is red by its default branch, by an enabled cron that is
// red or did not start; a run that runs changes no color.
func TestRepoStatesV2(t *testing.T) {
	env := newEventsV2Env(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	run := func(event model.WebhookEvent, status model.StatusValue) {
		p := model.Pipeline{Event: event, Branch: "main", Commit: "c", Status: status}
		if event == model.EventCron {
			p.Cron = "nightly"
		}
		env.makePipeline(t, env.mine, p, wf{"build", status})
	}
	state := func() view.RepoState {
		t.Helper()
		list := fetchJSON[view.RepoStateList](t, env, "/api/v2/repos/state?repo=me/mine")
		require.Len(t, list.Items, 1)
		return list.Items[0]
	}
	want := view.RepoState{Repo: "me/mine", RepoID: env.mine.ID, State: view.HeadNone, Main: view.HeadNone}
	assert.Equal(t, want, state(), "no run, and no pull request known")

	run(model.EventPush, model.StatusSuccess)
	want.State, want.Main = view.HeadGreen, view.HeadGreen
	assert.Equal(t, want, state())
	run(model.EventPush, model.StatusRunning)
	want.MainRunning = true
	assert.Equal(t, want, state(), "green while the next runs")

	nightly := &model.Cron{Name: "nightly", RepoID: env.mine.ID, Schedule: "@daily", Enabled: true, NextExec: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, env.store.CronCreate(nightly, model.ChangedBy{}))
	run(model.EventCron, model.StatusSuccess)
	assert.Equal(t, want, state(), "a green cron")
	nightly.NextExec, nightly.Rescheduled = time.Now().Add(-time.Hour).Unix(), true
	require.NoError(t, env.store.CronUpdate(env.mine, nightly.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *nightly; return nil }))
	want.State, want.CronsMissed = view.HeadRed, 1
	assert.Equal(t, want, state(), "a cron that did not start")
	run(model.EventCron, model.StatusFailure)
	want.CronsRed = 1
	assert.Equal(t, want, state(), "red and not started")
	nightly.MissedAt = nightly.NextExec
	require.NoError(t, env.store.CronUpdate(env.mine, nightly.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *nightly; return nil }))
	env.mine.IsActive = false
	require.NoError(t, env.store.UpdateRepo(env.mine))
	assert.Zero(t, state().CronsMissed, "a repo that is off starts no cron")
	env.mine.IsActive = true
	require.NoError(t, env.store.UpdateRepo(env.mine))
	nightly.Enabled = false
	require.NoError(t, env.store.CronUpdate(env.mine, nightly.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *nightly; return nil }))
	want.State, want.CronsMissed, want.CronsRed = view.HeadGreen, 0, 0
	assert.Equal(t, want, state(), "one that is off tells nothing")

	run(model.EventPush, model.StatusFailure)
	run(model.EventPush, model.StatusRunning)
	want.State, want.Main = view.HeadRed, view.HeadRed
	assert.Equal(t, want, state(), "red while the next runs")
}

// TestRepoStatesV2Pulls: the pull requests are counted as their list counts them,
// and not told while they are not known.
func TestRepoStatesV2Pulls(t *testing.T) {
	env := newEventsV2Env(t)
	path := "/api/v2/repos/state"
	list := fetchJSON[view.RepoStateList](t, env, path)
	require.Len(t, list.Items, 1)
	assert.Nil(t, list.Items[0].PullsOpen)
	assert.Nil(t, list.Items[0].PullsRed)
	require.Len(t, list.Errors, 1)
	assert.Equal(t, env.mine.FullName, list.Errors[0].Repo)

	env.seedPulls(t)
	counts := env.pulls(t, "/api/v2/pulls").Counts
	require.Positive(t, counts.FixCI)
	require.Greater(t, counts.Total, counts.FixCI)
	list = fetchJSON[view.RepoStateList](t, env, path)
	require.NotNil(t, list.Items[0].PullsOpen)
	require.NotNil(t, list.Items[0].PullsRed)
	assert.Equal(t, []int{counts.Total, counts.FixCI}, []int{*list.Items[0].PullsOpen, *list.Items[0].PullsRed})
	assert.Empty(t, list.Errors)

	env.mine.IsActive = false
	require.NoError(t, env.store.UpdateRepo(env.mine))
	list = fetchJSON[view.RepoStateList](t, env, path+"?repo=me/mine")
	assert.Nil(t, list.Items[0].PullsOpen, "of a repo that is off they are of before")
	assert.Equal(t, []view.RepoError{{Repo: "me/mine", Code: "inactive"}}, list.Errors)
}

// TestRepoStatesV2Scope: more repos than a list of heads takes; only those the user
// may read.
func TestRepoStatesV2Scope(t *testing.T) {
	env := newEventsV2Env(t)
	query := "?repo=me/mine"
	for i := range view.MaxStateRepos {
		name := fmt.Sprintf("r%d", i)
		repo := &model.Repo{
			UserID: env.user.ID, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "me", Name: name, FullName: "me/" + name,
			IsActive: true, ForgeVisibility: model.VisibilityPrivate,
		}
		require.NoError(t, env.store.CreateRepo(repo))
		env.perm(t, repo, i > 0)
		if i > 0 {
			query += ",me/" + name
		}
	}
	queries := datastore.CountQueries(t, env.store)
	list := fetchJSON[view.RepoStateList](t, env, "/api/v2/repos/state"+query)
	require.Len(t, list.Items, view.MaxStateRepos)
	reads := make(map[string]int)
	for _, sql := range queries.Take() {
		for _, table := range []string{"repos", "perms"} {
			if strings.Contains(sql, "FROM `"+table+"`") || strings.Contains(sql, `FROM "`+table+`"`) {
				reads[table]++
			}
		}
	}
	assert.Equal(t, map[string]int{"repos": 1, "perms": 1}, reads, "read at once, however many are named")
	ids := fetchJSON[view.RepoStateList](t, env, fmt.Sprintf("/api/v2/repos/state?repo=ME/r1,%d,me/r1", env.mine.ID))
	require.Len(t, ids.Items, 2)
	assert.Equal(t, []string{"me/r1", "me/mine"}, []string{ids.Items[0].Repo, ids.Items[1].Repo}, "by id, and in any case")
	assert.Equal(t, []string{"me/mine", "me/r1"}, []string{list.Items[0].Repo, list.Items[1].Repo}, "in the order asked for")
	assert.Len(t, fetchJSON[view.RepoStateList](t, env, "/api/v2/repos/state").Items, view.MaxStateRepos)

	status, _ := env.call(t, http.MethodGet, "/api/v2/repos/state"+query+",me/r0", userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusBadRequest, status, "too many")
	status, _ = env.call(t, http.MethodGet, "/api/v2/repos/state?repo=me/r0", userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusNotFound, status, "not one to read")
	status, _ = env.call(t, http.MethodGet, "/api/v2/repos/state?repo=me/mine,me/r0", userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusNotFound, status, "nor beside another")
}

// TestRepoStatesV2Gate: the states come from the rows kept, which a cron that is
// turned off changes at once.
func TestRepoStatesV2Gate(t *testing.T) {
	env := newEventsV2Env(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	env.seedPulls(t)
	nightly := &model.Cron{Name: "nightly", RepoID: env.mine.ID, Schedule: "@daily", Enabled: true, NextExec: 1}
	require.NoError(t, env.store.CronCreate(nightly, model.ChangedBy{}))
	queries := env.withBoard(t)
	was := server.Config.Services.Board
	server.Config.Services.Board = env.views.Board
	t.Cleanup(func() { server.Config.Services.Board = was })
	path := "/api/v2/repos/state?repo=me/mine"
	first := fetchJSON[view.RepoStateList](t, env, path)
	require.Len(t, first.Items, 1)
	assert.Equal(t, 1, first.Items[0].CronsMissed)

	queries.Take()
	for range 3 {
		assert.Equal(t, first.Items, fetchJSON[view.RepoStateList](t, env, path).Items)
		statements := queries.Take()
		assert.LessOrEqual(t, len(statements), maxBoardQueries, "statements of a request: %v", statements)
		assert.Empty(t, readsKept(statements), "nothing kept is read again")
	}

	nightly.Enabled = false
	require.NoError(t, env.store.CronUpdate(env.mine, nightly.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *nightly; return nil }))
	cronsChanged(env.mine)
	require.Eventually(t, func() bool {
		return fetchJSON[view.RepoStateList](t, env, path).Items[0].CronsMissed == 0
	}, 5*time.Second, 5*time.Millisecond)
}
