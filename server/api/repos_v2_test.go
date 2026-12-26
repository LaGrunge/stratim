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

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func repoNames(list view.RepoList) []string {
	names := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		names = append(names, item.FullName)
	}
	return names
}

// reposEnv adds to the repos of eventsV2Env: shared, of another user, that
// the user may read; quiet, the user's, without a pipeline; and gone, the
// user's, not active. The user may not read theirs, and has no permission
// on open.
func reposEnv(t *testing.T) (*eventsV2Env, *model.Repo) {
	t.Helper()
	env := newEventsV2Env(t)
	repo := func(name, owner string, active bool) *model.Repo {
		r := &model.Repo{
			UserID: env.user.ID, ForgeRemoteID: model.ForgeRemoteID("r-" + name), Owner: owner, Name: name,
			FullName: owner + "/" + name, IsActive: active, ForgeVisibility: model.VisibilityPrivate, IsSCMPrivate: true,
			Branch: "trunk", ForgeURL: "https://forge.example.test/" + owner + "/" + name,
		}
		require.NoError(t, env.store.CreateRepo(r))
		env.perm(t, r, true)
		return r
	}
	shared := repo("shared", "other", true)
	repo("quiet", "me", true)
	gone := repo("gone", "me", false)
	for _, r := range []*model.Repo{env.theirs, gone, env.mine, shared} { // shared's the newest
		require.NoError(t, env.store.CreatePipeline(&model.Pipeline{RepoID: r.ID, Event: model.EventPush, Status: model.StatusSuccess}))
	}
	return env, shared
}

func TestReposV2(t *testing.T) {
	env, shared := reposEnv(t)

	list := fetchJSON[view.RepoList](t, env, "/api/v2/repos")
	assert.Equal(t, []string{"other/shared", "me/mine", "me/quiet"}, repoNames(list),
		"the newest pipeline first, without one last; neither a repo the user may not read, nor one without a permission, nor one not active")
	assert.Equal(t, view.RepoView{
		ID: shared.ID, FullName: "other/shared", Owner: "other", Name: "shared", DefaultBranch: "trunk",
		ForgeURL: "https://forge.example.test/other/shared", Private: true, Active: true, TimeoutMinutes: 60,
		Rights: view.RepoRights{Pull: true, State: perm.Fresh, At: list.Items[0].Rights.At},
	}, list.Items[0])

	assert.Equal(t, []string{"other/shared"}, repoNames(fetchJSON[view.RepoList](t, env, "/api/v2/repos?limit=1")))

	resp := env.fetch(t, "/api/v2/repos")
	etag := resp.Header.Get("ETag")
	resp.Body.Close()
	require.NotEmpty(t, etag)
	resp = env.fetch(t, "/api/v2/repos", "If-None-Match", etag)
	resp.Body.Close()
	assert.Equal(t, http.StatusNotModified, resp.StatusCode)

	env.perm(t, shared, false)
	assert.Equal(t, []string{"me/mine", "me/quiet"}, repoNames(fetchJSON[view.RepoList](t, env, "/api/v2/repos")),
		"a permission taken away")
}

func TestReposV2Limit(t *testing.T) {
	env, _ := reposEnv(t)
	for _, limit := range []string{"0", "-1", "201", "x"} {
		resp := env.fetch(t, "/api/v2/repos?limit="+limit)
		e := decodeV2Error(t, resp)
		resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, limit)
		assert.Equal(t, "limit", e.Param, limit)
	}
	assert.Len(t, fetchJSON[view.RepoList](t, env, "/api/v2/repos?limit=200").Items, 3)
}

// TestReposV2Bot: a bot token restricted to repos lists those only, one
// that is not lists the owner's.
func TestReposV2Bot(t *testing.T) {
	env, _ := reposEnv(t)
	restricted := env.createBot(t, BotTokenRequest{Name: "watcher", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.mine.ID}})
	status, body := env.call(t, http.MethodGet, "/api/v2/repos", botAuth(restricted.Token), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	var list view.RepoList
	require.NoError(t, json.Unmarshal(body, &list))
	assert.Equal(t, []string{"me/mine"}, repoNames(list))

	open := env.createBot(t, BotTokenRequest{Name: "all", Scopes: []model.BotScope{model.BotScopeRead}})
	status, body = env.call(t, http.MethodGet, "/api/v2/repos", botAuth(open.Token), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	require.NoError(t, json.Unmarshal(body, &list))
	assert.Equal(t, []string{"other/shared", "me/mine", "me/quiet"}, repoNames(list))
}

// TestReposV2Empty: a user without repos gets an empty list, not null.
func TestReposV2Empty(t *testing.T) {
	env := newEventsV2Env(t)
	require.NoError(t, env.store.PermPrune(env.user.ID, nil, 1<<40))
	status, body := env.call(t, http.MethodGet, "/api/v2/repos", userAuth(t, env.user), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	assert.JSONEq(t, `{"items":[]}`, string(body))
}

// TestReposV2Forge: a repo asked for by name tells who may push how it stands with its
// forge; a list does not.
func TestReposV2Forge(t *testing.T) {
	env, shared := reposEnv(t)
	named := "/api/v2/repos?repo=me/mine,other/shared,me/gone"
	forges := func() []*view.RepoForge {
		var all []*view.RepoForge
		for _, item := range fetchJSON[view.RepoList](t, env, named).Items {
			all = append(all, item.Forge)
		}
		return all
	}
	push := func(repo *model.Repo) {
		require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: repo.ID, Pull: true, Push: true, Synced: env.synced()}))
	}
	push(env.mine)
	assert.Equal(t, []*view.RepoForge{{State: model.ForgeUnchecked, ActsAs: "me"}, nil, nil}, forges(), "not looked at yet; a reader; one turned off")

	push(shared)
	require.NoError(t, env.store.RepoForgeChecked(env.mine.ID, model.ForgeCheck{State: model.ForgeRestored, Reason: "The webhook was missing.", CheckedAt: 120, RestoredAt: 60}, nil))
	_, err := env.store.WebhookDeliveryCreate(&model.WebhookDelivery{RepoID: env.mine.ID, GUID: "a", State: model.DeliveryDone, Received: 180})
	require.NoError(t, err)
	assert.Equal(t, []*view.RepoForge{{
		State: model.ForgeRestored, Reason: "The webhook was missing.",
		CheckedAt: "1970-01-01T00:02:00Z", RestoredAt: "1970-01-01T00:01:00Z", LastEventAt: "1970-01-01T00:03:00Z",
		ActsAs: "me",
	}, {State: model.ForgeUnchecked, ActsAs: "me"}, nil}, forges())
	for _, item := range fetchJSON[view.RepoList](t, env, "/api/v2/repos").Items {
		assert.Nil(t, item.Forge, item.FullName)
	}
}
