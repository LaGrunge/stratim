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

package rpc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// changedStore calls back around what a change of an agent does.
type changedStore struct {
	store.Store
	// beforeWrite is called before an agent is changed or deleted.
	beforeWrite func()
	// afterRead is called once an agent is read.
	afterRead func()
}

func (s *changedStore) AgentUpdate(agent *model.Agent) error {
	s.beforeWrite()
	return s.Store.AgentUpdate(agent)
}

func (s *changedStore) AgentDelete(agent *model.Agent) error {
	s.beforeWrite()
	return s.Store.AgentDelete(agent)
}

func (s *changedStore) AgentFind(id int64) (*model.Agent, error) {
	agent, err := s.Store.AgentFind(id)
	s.afterRead()
	return agent, err
}

// agentChanges are the requests after which the first agent takes the task no more.
var agentChanges = map[string]struct {
	do     gin.HandlerFunc
	method string
	body   string
}{
	"paused":      {do: api.PatchAgent, method: http.MethodPatch, body: `{"name":"agent0","no_schedule":true}`},
	"new filters": {do: api.PatchAgent, method: http.MethodPatch, body: `{"name":"agent0","filters":{"repo":"other/repo"}}`},
	"deleted":     {do: api.DeleteAgent, method: http.MethodDelete},
}

// TestChangedAgentTakesNoTask: an agent whose poll is open is changed, and polls again at
// once, as an agent does: it gets no task by what it was before.
func TestChangedAgentTakesNoTask(t *testing.T) {
	for name := range agentChanges {
		t.Run(name, func(t *testing.T) {
			rig := newAttemptRig(t)
			polling := func() bool { return rig.queue.Info(t.Context()).Stats.Workers > 0 }
			// a slow write: an agent told to poll again before it does so by then
			changed := &changedStore{Store: rig.store, afterRead: func() {}, beforeWrite: func() {
				time.Sleep(300 * time.Millisecond)
			}}
			given := pollOn(t, rig)
			require.Eventually(t, polling, 5*time.Second, time.Millisecond)

			assert.Less(t, serveChange(t, rig, changed, name), http.StatusBadRequest)
			rig.push(t)
			assertLeftToTheOther(t, rig, given)
		})
	}
}

// TestAgentChangedAsItPolls: the agent is changed between the look of its poll at it and
// the place it takes in the queue: no kick finds the poll, the look at it there does.
func TestAgentChangedAsItPolls(t *testing.T) {
	for name := range agentChanges {
		t.Run(name, func(t *testing.T) {
			rig := newAttemptRig(t)
			plain := rig.store
			var once sync.Once
			rig.RPC.store = &changedStore{Store: plain, afterRead: func() {
				once.Do(func() { assert.Less(t, serveChange(t, rig, plain, name), http.StatusBadRequest) })
			}}
			given := pollOn(t, rig)
			rig.push(t)
			assertLeftToTheOther(t, rig, given)
		})
	}
}

// TestAgentChangedBeforeTheKick: a task that comes between the change of an agent and the
// kick of its poll is not given by what the agent was.
func TestAgentChangedBeforeTheKick(t *testing.T) {
	rig := newAttemptRig(t)
	given := pollOn(t, rig)
	require.Eventually(t, func() bool { return rig.queue.Info(t.Context()).Stats.Workers > 0 }, 5*time.Second, time.Millisecond)
	agent := agent0(t, rig)
	agent.Filters = map[string]string{"repo": "other/repo"}
	require.NoError(t, rig.store.AgentUpdate(agent))
	rig.push(t)
	assertLeftToTheOther(t, rig, given)
}

// TestAgentTakesMoreAsItPolls: the agent takes more tasks since its poll looked at it, and
// no kick finds the poll yet: it does not wait beside a task it takes now.
func TestAgentTakesMoreAsItPolls(t *testing.T) {
	rig := newAttemptRig(t)
	plain := rig.store
	agent := agent0(t, rig)
	agent.Filters = map[string]string{"repo": "other/repo"}
	require.NoError(t, plain.AgentUpdate(agent))
	rig.push(t)
	var once sync.Once
	rig.RPC.store = &changedStore{Store: plain, afterRead: func() {
		once.Do(func() {
			agent.Filters = nil
			assert.NoError(t, plain.AgentUpdate(agent))
			rig.queue.KickAgentWorkers(agent.ID)
		})
	}}
	select {
	case got := <-pollOn(t, rig):
		assert.NotNil(t, got)
	case <-time.After(5 * time.Second):
		t.Fatal("it waits beside the task")
	}
}

func TestUnchanged(t *testing.T) {
	rig := newAttemptRig(t)
	was := agent0(t, rig)
	assert.True(t, rig.unchanged(was))
	able := agent0(t, rig)
	able.Capabilities = append(able.Capabilities, "new")
	require.NoError(t, rig.store.AgentUpdate(able))
	assert.False(t, rig.unchanged(was), "it is able to more")
	assert.True(t, rig.unchanged(able))
}

func agent0(t *testing.T, rig *attemptRig) *model.Agent {
	t.Helper()
	agents, err := rig.store.AgentList(nil)
	require.NoError(t, err)
	for _, agent := range agents {
		if agent.Name == "agent0" {
			return agent
		}
	}
	require.Fail(t, "no agent0")
	return nil
}

// TestKickedPoll: an agent whose poll the server ended is told of no error and gets nothing.
func TestKickedPoll(t *testing.T) {
	rig := newAttemptRig(t)
	agents, err := rig.store.AgentList(nil)
	require.NoError(t, err)
	time.AfterFunc(100*time.Millisecond, func() {
		for _, agent := range agents {
			rig.queue.KickAgentWorkers(agent.ID)
		}
	})
	got, err := rig.Next(rig.agents[0], rpc.Filter{Labels: map[string]string{"repo": "*"}, Attempts: true})
	assert.NoError(t, err)
	assert.Nil(t, got)
	assert.NoError(t, rig.agents[0].Err(), "it was the kick that ended it")
}

// pollOn polls for the first agent until the test ends, and tells of what it is given.
func pollOn(t *testing.T, rig *attemptRig) <-chan *rpc.Workflow {
	t.Helper()
	given := make(chan *rpc.Workflow, 1)
	ctx, stop := context.WithCancelCause(rig.agents[0])
	var polls sync.WaitGroup
	polls.Go(func() {
		for ctx.Err() == nil {
			got, err := rig.Next(ctx, rpc.Filter{Labels: map[string]string{"repo": "*"}, Attempts: true})
			if got != nil {
				given <- got
				return
			}
			if err != nil {
				time.Sleep(10 * time.Millisecond)
			}
		}
	})
	t.Cleanup(func() {
		stop(nil)
		polls.Wait()
	})
	return given
}

// serveChange has the first agent changed, as named, by the API on the store.
func serveChange(t *testing.T, rig *attemptRig, on store.Store, name string) int {
	t.Helper()
	saved := server.Config.Services.Scheduler
	server.Config.Services.Scheduler = rig.scheduler
	defer func() { server.Config.Services.Scheduler = saved }()

	change := agentChanges[name]
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", on)
	c.AddParam("agent_id", fmt.Sprint(agent0(t, rig).ID))
	c.Request = httptest.NewRequestWithContext(t.Context(), change.method, "/", strings.NewReader(change.body))
	c.Request.Header.Set("Content-Type", "application/json")
	change.do(c)
	c.Writer.WriteHeaderNow()
	return w.Code
}

// assertLeftToTheOther: the first agent is not given the task, the second is.
func assertLeftToTheOther(t *testing.T, rig *attemptRig, given <-chan *rpc.Workflow) {
	t.Helper()
	select {
	case <-given:
		t.Fatal("the agent is given a task it is not to have any more")
	case <-time.After(300 * time.Millisecond):
	}
	assert.Equal(t, 1, pendingTasks(rig.queue))
	assert.NotNil(t, rig.next(1, true, 5*time.Second), "the task is put back for the others")
	stored := rig.stored(t)
	assert.Equal(t, 1, stored.Attempt, "the one put back was no attempt")
}

func pendingTasks(q queue.Queue) int {
	return len(q.Info(context.Background()).Pending)
}
