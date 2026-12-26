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

package router

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/cache"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	queue_mocks "go.woodpecker-ci.org/woodpecker/v3/server/queue/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestAgentLists: who administers a level is told its agents and what they run, never a
// token, and nobody else is told of them.
func TestAgentLists(t *testing.T) {
	env := newBotRouterEnv(t)
	acme := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(acme))
	env.mine.OrgID, env.other.OrgID = acme.ID, acme.ID
	require.NoError(t, env.store.UpdateRepo(env.mine))
	require.NoError(t, env.store.UpdateRepo(env.other))

	now := time.Now().Unix()
	agent := func(name string, org int64, change func(*model.Agent)) *model.Agent {
		a := &model.Agent{Name: name, OrgID: org, OwnerID: env.owner.ID, Token: "TOKEN-" + name}
		change(a)
		require.NoError(t, env.store.AgentCreate(a))
		return a
	}
	box := agent("box", acme.ID, func(a *model.Agent) {
		a.LastContact, a.Platform, a.Backend, a.Version, a.Capacity = now, "linux/arm64", "docker", "next", 4
		a.CustomLabels, a.Filters = map[string]string{"gpu": "yes"}, map[string]string{"disk": "fast"}
	})
	pooled := agent("pool-1-agent-x7Ab", model.IDNotSet, func(a *model.Agent) { a.NoSchedule = true })
	shared := agent("shared", model.IDNotSet, func(a *model.Agent) { a.OwnerID, a.Capacity = model.IDNotSet, -1 })
	lost := agent("lost", 9999, func(*model.Agent) {})
	far := &model.Org{Name: "acme", ForgeID: acme.ForgeID + 1}
	require.NoError(t, env.store.OrgCreate(far))
	agent("far", far.ID, func(*model.Agent) {})

	q := queue_mocks.NewMockQueue(t)
	task := func(id, name string, repo *model.Repo, a *model.Agent) *model.Task {
		return &model.Task{ID: id, Name: name, RepoID: repo.ID, PipelineID: env.pipelines[repo.ID].ID, AgentID: a.ID}
	}
	q.EXPECT().Info(mock.Anything).Return(queue.InfoT{Running: []*model.Task{
		// two of a matrix have one name
		task("4", "test", env.mine, box), task("2", "test", env.mine, box), task("3", "build", env.mine, box),
		task("5", "hidden", env.other, box), task("1", "web", env.other, shared),
	}}).Maybe()
	server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), env.store, q, memory.New())
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })

	server.Config.Services.Membership = cache.NewMembershipService()
	members := map[string]*model.OrgPerm{"org admin": {Member: true, Admin: true}, "member": {Member: true}, "stranger": {}, "passer-by": {}}
	env.forge(t).EXPECT().OrgMembership(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, u *model.User, _ string) (*model.OrgPerm, error) { return members[u.Login], nil }).Maybe()

	const all = "/api/v2/agents"
	ofOrg := fmt.Sprintf("/api/v2/orgs/%d/agents", acme.ID)
	one := fmt.Sprintf("/api/orgs/%d/agents/", acme.ID)
	admin := personalAuth(t, env.person(t, "root", true, nil))
	for name, codes := range map[string][3]int{
		"org admin": {http.StatusForbidden, http.StatusOK, http.StatusOK},
		"member":    {http.StatusForbidden, http.StatusForbidden, http.StatusForbidden},
		"stranger":  {http.StatusForbidden, http.StatusNotFound, http.StatusForbidden},
	} {
		user := env.person(t, name, false, nil)
		require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: user.ID, RepoID: env.mine.ID, Pull: true, Synced: now}))
		auth := personalAuth(t, user)
		for i, path := range []string{all, ofOrg, one + fmt.Sprint(box.ID)} {
			assert.Equal(t, codes[i], env.do(http.MethodGet, path, auth).Code, "%s %s", name, path)
		}
		if codes[1] != http.StatusOK {
			continue
		}
		list := tell[view.AgentList](t, env, ofOrg, auth)
		require.Len(t, list.Items, 1)
		is := list.Items[0]
		assert.NotEmpty(t, is.LastContactAt)
		assert.NotEmpty(t, is.CreatedAt)
		is.LastContactAt, is.CreatedAt = "", ""
		of := env.pipelines[env.mine.ID].ID
		assert.Equal(t, view.AgentRow{
			ID: box.ID, Name: "box", Org: &view.AgentOrg{ID: acme.ID, Name: "acme"}, State: is.State,
			Platform: "linux/arm64", Backend: "docker", Version: "next", Capacity: 4,
			Labels: map[string]string{"gpu": "yes"}, Filters: map[string]string{"disk": "fast"},
			Running: 4, Runs: []view.AgentRun{
				{ID: "3", Repo: "owner/mine", PipelineID: of, Pipeline: 1, Workflow: "build"},
				{ID: "2", Repo: "owner/mine", PipelineID: of, Pipeline: 1, Workflow: "test"},
				{ID: "4", Repo: "owner/mine", PipelineID: of, Pipeline: 1, Workflow: "test"},
			},
		}, is, "one in a repo they may not read is counted alone")

		// the token is told of the one asked for, and of the organization's own only
		assert.Equal(t, box.Token, tell[model.Agent](t, env, one+fmt.Sprint(box.ID), auth).Token)
		assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, one+fmt.Sprint(shared.ID), auth).Code)
		assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, one+"9999", auth).Code)
		assert.Equal(t, http.StatusBadRequest, env.do(http.MethodGet, one+"x", auth).Code)
	}

	list := tell[view.AgentList](t, env, all, admin)
	require.Len(t, list.Items, 5)
	assert.Equal(t, &view.AgentOrg{ID: acme.ID, Name: "acme"}, list.Items[0].Org)
	assert.Len(t, list.Items[0].Runs, 4)
	assert.Equal(t, pooled.Name, list.Items[1].Name)
	assert.Equal(t, "1", list.Items[1].Pool)
	assert.True(t, list.Items[1].TurnedOff)
	assert.Nil(t, list.Items[1].Org)
	assert.Equal(t, "new", list.Items[1].State)
	assert.True(t, list.Items[2].SharedToken)
	assert.Zero(t, list.Items[2].Capacity, "not told yet")
	assert.Equal(t, []view.AgentRun{{ID: "1", Repo: "owner/other", PipelineID: env.pipelines[env.other.ID].ID, Pipeline: 1, Workflow: "web"}}, list.Items[2].Runs)
	assert.Equal(t, &view.AgentOrg{ID: lost.OrgID}, list.Items[3].Org, "its organization is deleted")
	assert.Equal(t, &view.AgentOrg{ID: far.ID, Name: "acme", OtherForge: true, ForgeID: far.ForgeID}, list.Items[4].Org)

	for _, path := range []string{all, ofOrg} {
		w := env.do(http.MethodGet, path, admin)
		assert.NotContains(t, w.Body.String(), "TOKEN-", path)
		assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, nil).Code)
		bot := http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}
		assert.NotEqual(t, http.StatusOK, env.do(http.MethodGet, path, bot).Code, "not with a bot token")
	}

	// an admin of the server opens the own organization of anybody by its name
	theirs := &model.Org{Name: "somebody", IsUser: true, ForgeID: env.owner.ForgeID}
	require.NoError(t, env.store.OrgCreate(theirs))
	assert.Equal(t, theirs.ID, tell[model.Org](t, env, "/api/orgs/lookup/somebody", admin).ID)
	for _, path := range []string{"settings", "agents"} {
		assert.Equal(t, http.StatusOK, env.do(http.MethodGet, fmt.Sprintf("/api/v2/orgs/%d/%s", theirs.ID, path), admin).Code, path)
	}
	// nobody else does
	passer := personalAuth(t, env.person(t, "passer-by", false, nil))
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, fmt.Sprintf("/api/v2/orgs/%d/agents", theirs.ID), passer).Code)
	assert.Equal(t, http.StatusForbidden, env.doBody(http.MethodPost, fmt.Sprintf("/api/orgs/%d/agents", theirs.ID), "{}", passer).Code)

	orig := server.Config.Agent.DisableUserRegisteredAgentRegistration
	t.Cleanup(func() { server.Config.Agent.DisableUserRegisteredAgentRegistration = orig })
	server.Config.Agent.DisableUserRegisteredAgentRegistration = true
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, ofOrg, admin).Code)
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, one+fmt.Sprint(box.ID), admin).Code)
	assert.Equal(t, http.StatusOK, env.do(http.MethodGet, all, admin).Code)
}
