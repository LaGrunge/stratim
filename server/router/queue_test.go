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
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	queue_mocks "go.woodpecker-ci.org/woodpecker/v3/server/queue/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestQueueV2: the queue is told to the admins of the server alone, and no token with it.
func TestQueueV2(t *testing.T) {
	env := newBotRouterEnv(t)
	box := &model.Agent{Name: "box", OrgID: model.IDNotSet, Token: "TOKEN-box", Capacity: 1, LastContact: time.Now().Unix()}
	require.NoError(t, env.store.AgentCreate(box))
	of := env.pipelines[env.mine.ID]
	task := func(name string) *model.Task {
		return &model.Task{ID: name, Name: name, RepoID: env.mine.ID, PipelineID: of.ID, Labels: map[string]string{"sign": "yes"}}
	}
	runs := task("build")
	runs.AgentID = box.ID
	q := queue_mocks.NewMockQueue(t)
	q.EXPECT().Line().Return(&queue.Line{
		Tasks:   []queue.WaitingTask{{Task: task("sign"), Since: time.Now()}},
		Running: map[int64]int{box.ID: 1},
		Runs:    []*model.Task{runs},
	}).Maybe()
	server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), env.store, q, memory.New())
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })

	const path = "/api/v2/queue"
	admin := personalAuth(t, env.person(t, "root", true, nil))
	told := tell[view.QueueView](t, env, path, admin)
	is := view.QueueOf{Repo: env.mine.FullName, PipelineID: of.ID, Pipeline: of.Number}
	require.Len(t, told.Waits, 1)
	assert.Equal(t, is, told.Waits[0].QueueOf)
	assert.Equal(t, "No agent has the label sign=yes.", told.Waits[0].Waiting.Title)
	assert.Equal(t, []view.QueueRun{{QueueOf: is, Workflows: []view.QueueRunning{{Name: "build", Labels: []string{"sign=yes"}, AgentID: box.ID, Agent: "box"}}}}, told.Runs)
	w := env.do(http.MethodGet, path, admin)
	assert.NotContains(t, w.Body.String(), "TOKEN-")
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")

	repoAdmin := env.person(t, "repo-admin", false, &model.Perm{Synced: time.Now().Unix(), Pull: true, Push: true, Admin: true})
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, personalAuth(t, repoAdmin)).Code)
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, nil).Code)
	bot := http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}
	assert.NotEqual(t, http.StatusOK, env.do(http.MethodGet, path, bot).Code)
	for _, does := range []string{"pause", "resume"} {
		assert.Equal(t, http.StatusForbidden, env.do(http.MethodPost, fmt.Sprint("/api/queue/", does), personalAuth(t, repoAdmin)).Code)
	}
}
