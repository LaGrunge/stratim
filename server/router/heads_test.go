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

package router

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	queue_mocks "go.woodpecker-ci.org/woodpecker/v3/server/queue/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestHeadsAskTheQueue: the heads are told by the server's queue which run waits
// for an agent.
func TestHeadsAskTheQueue(t *testing.T) {
	env := newBotRouterEnv(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	p := &model.Pipeline{RepoID: env.mine.ID, Number: 2, Event: model.EventPush, Branch: "main", Status: model.StatusPending}
	require.NoError(t, env.store.CreatePipeline(p))
	since := time.Unix(1_800_000_000, 0)
	q := queue_mocks.NewMockQueue(t)
	q.EXPECT().WaitingForAgent([]int64{p.ID}).Return(map[int64]time.Time{p.ID: since})
	server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), env.store, q, memory.New())
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })

	w := env.do(http.MethodGet, "/api/v2/heads?repo=owner/mine", personalAuth(t, env.owner))
	require.Equal(t, http.StatusOK, w.Code)
	var list view.HeadList
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
	require.Len(t, list.Items, 1)
	assert.Equal(t, view.TimeAt(since.Unix()), list.Items[0].WaitingSince)
}
