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

package e2e_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

func heldBefore(task woodpecker.Task, agents ...int64) woodpecker.Task {
	task.Holders = agents
	return task
}

// A task no agent of the pool gets, as they all held it before, has a machine
// of its own, however free they are; a slot of a full pool is made for it.
func TestTaskBarredFromItsHoldersGetsAnAgent(t *testing.T) {
	t.Parallel()
	task := realWorkflowTask("build", "linux/amd64")

	t.Run("a free holder is no capacity", func(t *testing.T) {
		h := newHarness(t, testConfig(0, 3), dockerAMD64)
		holder := h.addConnectedAgent(t, "pool-e2e-agent-holder", dockerAMD64)
		h.woodpecker.queue.Pending = []woodpecker.Task{heldBefore(task, holder.ID)}
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2, "the one that boots is")
	})
	t.Run("nor the free half of a busy one", func(t *testing.T) {
		cfg := testConfig(0, 3)
		cfg.WorkflowsPerAgent = 2
		h := newHarness(t, cfg, dockerAMD64)
		holder := h.addConnectedAgent(t, "pool-e2e-agent-holder", dockerAMD64)
		h.woodpecker.queue.Running = []woodpecker.Task{runningOn(realWorkflowTask("other", "linux/amd64"), holder.ID)}
		h.woodpecker.queue.Pending = []woodpecker.Task{heldBefore(task, holder.ID)}
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
	})
	t.Run("one that may take another task is", func(t *testing.T) {
		h := newHarness(t, testConfig(0, 3), dockerAMD64)
		first := h.addConnectedAgent(t, "pool-e2e-agent-first", dockerAMD64)
		h.addConnectedAgent(t, "pool-e2e-agent-second", dockerAMD64)
		h.woodpecker.queue.Pending = []woodpecker.Task{heldBefore(task, first.ID), realWorkflowTask("other", "linux/amd64")}
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
	})
	t.Run("a full pool", func(t *testing.T) {
		h := newHarness(t, testConfig(1, 1), dockerAMD64)
		holder := h.addConnectedAgent(t, "pool-e2e-agent-holder", dockerAMD64)
		h.woodpecker.queue.Pending = []woodpecker.Task{heldBefore(task, holder.ID)}
		for range 3 {
			h.reconcile(t)
			require.LessOrEqual(t, len(h.provider.deployed), 1)
		}
		require.Len(t, h.provider.deployed, 1)
		require.NotContains(t, h.provider.deployed, holder.Name)
	})
	t.Run("a drained holder is not taken back", func(t *testing.T) {
		h := newHarness(t, testConfig(0, 2), dockerAMD64)
		holder := h.addConnectedAgent(t, "pool-e2e-agent-holder", dockerAMD64)
		holder.NoSchedule = true
		h.woodpecker.put(holder)
		h.woodpecker.queue.Pending = []woodpecker.Task{heldBefore(task, holder.ID)}
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 1)
		require.NotContains(t, h.provider.deployed, holder.Name)
	})
}

// A machine that stopped reporting is replaced at once, not when it is
// removed; MaxAgents holds, and its removal does not wait for it to be idle.
func TestSilentAgentIsNoCapacity(t *testing.T) {
	t.Parallel()
	start := time.Now()
	newSilent := func(t *testing.T, maxAgents int) (*harness, *time.Time) {
		h := newHarness(t, testConfig(0, maxAgents), dockerAMD64)
		now := start
		h.autoscaler.SetClock(func() time.Time { return now })
		agent := h.addConnectedAgent(t, "pool-e2e-agent-silent", dockerAMD64)
		agent.LastWork = time.Now().Unix()
		h.woodpecker.put(agent)
		h.woodpecker.queue.Pending = []woodpecker.Task{realWorkflowTask("build", "linux/amd64")}
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 1)
		return h, &now
	}

	t.Run("replaced", func(t *testing.T) {
		h, now := newSilent(t, 3)
		*now = start.Add(time.Minute)
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 1, "it may report still")
		*now = start.Add(3 * time.Minute)
		h.reconcile(t)
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
	})
	t.Run("holds its slot, and goes without being idle", func(t *testing.T) {
		h, now := newSilent(t, 1)
		*now = start.Add(3 * time.Minute)
		h.reconcile(t)
		require.Contains(t, h.provider.deployed, "pool-e2e-agent-silent")
		h.config.AgentInactivityTimeout = 0
		time.Sleep(time.Until(start.Truncate(time.Second).Add(1100 * time.Millisecond)))
		h.reconcile(t)
		require.NotContains(t, h.provider.deployed, "pool-e2e-agent-silent")
		h.config.AgentInactivityTimeout = time.Hour
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 1)
	})
	t.Run("not told while the server was away", func(t *testing.T) {
		h, now := newSilent(t, 3)
		*now = start.Add(3 * time.Minute)
		h.woodpecker.listErr = errors.New("the server is away")
		require.Error(t, h.autoscaler.Reconcile(t.Context()))
		h.woodpecker.listErr = nil
		*now = start.Add(4 * time.Minute)
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 1)
		*now = start.Add(7 * time.Minute)
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
	})
}

// A server away for longer than AgentInactivityTimeout costs no machine: only
// an agent that stays silent once it is back goes.
func TestServerAwayKeepsMachines(t *testing.T) {
	t.Parallel()
	h := newHarness(t, testConfig(2, 2), dockerAMD64)
	now := time.Now()
	h.autoscaler.SetClock(func() time.Time { return now })
	back := h.addConnectedAgent(t, "pool-e2e-agent-back", dockerAMD64)
	gone := h.addConnectedAgent(t, "pool-e2e-agent-gone", dockerAMD64)
	h.reconcile(t)

	h.woodpecker.listErr = errors.New("the server is away")
	require.Error(t, h.autoscaler.Reconcile(t.Context()))
	h.woodpecker.listErr = nil
	for _, agent := range []*woodpecker.Agent{back, gone} {
		agent.LastContact = now.Add(-2 * time.Hour).Unix()
		h.woodpecker.put(agent)
	}
	h.reconcile(t)
	require.Contains(t, h.provider.deployed, back.Name)
	require.Contains(t, h.provider.deployed, gone.Name)

	now = now.Add(121 * time.Second)
	back.LastContact = now.Unix()
	h.woodpecker.put(back)
	h.reconcile(t)
	require.Contains(t, h.provider.deployed, back.Name)
	require.NotContains(t, h.provider.deployed, gone.Name)
}

// An agent of an older version is no capacity for a task that requires more of
// it than it is able to.
func TestTaskNoAgentIsAbleToGetsOne(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		capabilities []string
		deployed     int
	}{"older": {[]string{"outputs"}, 2}, "able": {[]string{"outputs", "inputs"}, 1}} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, testConfig(0, 3), dockerAMD64)
			agent := h.addConnectedAgent(t, "pool-e2e-agent-first", dockerAMD64)
			agent.Capabilities = tc.capabilities
			h.woodpecker.put(agent)
			task := realWorkflowTask("test", "linux/amd64")
			task.Requires = []string{"inputs"}
			h.woodpecker.queue.Pending = []woodpecker.Task{task}
			h.reconcile(t)
			require.Len(t, h.provider.deployed, tc.deployed)
		})
	}
}

// Machines whose agents are not able to what a task requires do not become more for
// it: one shows that. An hour later it is tried again.
func TestTaskNoNewAgentIsAbleTo(t *testing.T) {
	t.Parallel()
	h := newHarness(t, testConfig(0, 5), dockerAMD64)
	task := realWorkflowTask("test", "linux/amd64")
	task.Requires = []string{"inputs"}
	h.woodpecker.queue.Pending = []woodpecker.Task{task}
	for range 6 {
		h.reconcile(t)
		h.connectAgents(t)
	}
	require.Len(t, h.provider.deployed, 1)

	// other tasks get theirs
	h.woodpecker.queue.Pending = append(h.woodpecker.queue.Pending, realWorkflowTask("a", "linux/amd64"), realWorkflowTask("b", "linux/amd64"))
	h.reconcile(t)
	h.connectAgents(t)
	require.Len(t, h.provider.deployed, 2)

	h.reconcile(t)
	h.woodpecker.queue.Pending = []woodpecker.Task{task}
	later := time.Now().Add(61 * time.Minute)
	h.autoscaler.SetClock(func() time.Time { return later })
	for _, agent := range h.woodpecker.agents {
		agent.LastContact = later.Unix()
	}
	h.reconcile(t)
	require.Len(t, h.provider.deployed, 3)
}

// inputsTasks are n tasks that require an agent with inputs.
func inputsTasks(n int) []woodpecker.Task {
	tasks := make([]woodpecker.Task, 0, n)
	for i := range n {
		task := realWorkflowTask(fmt.Sprintf("inputs-%d", i), "linux/amd64")
		task.Requires = []string{"inputs"}
		tasks = append(tasks, task)
	}
	return tasks
}

// One machine shows whether new agents are able to what tasks require, whatever the
// number of them. If they are, the others get theirs; if not, only tasks that others
// can take do, while machines start too.
func TestOneMachineShowsWhatNewAgentsAreAbleTo(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, maxAgents int, capabilities ...string) *harness {
		h := newHarness(t, testConfig(0, maxAgents), dockerAMD64, dockerARM64)
		h.woodpecker.queue.Pending = inputsTasks(6)
		for range 3 {
			h.reconcile(t)
			require.Len(t, h.provider.deployed, 1)
		}
		h.connectAgents(t)
		for _, agent := range h.woodpecker.agents {
			agent.Capabilities = capabilities
		}
		return h
	}
	t.Run("able", func(t *testing.T) {
		h := setup(t, 20, "inputs")
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 6)
	})
	t.Run("not able", func(t *testing.T) {
		h := setup(t, 4)
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 1)
		h.woodpecker.queue.Pending = append(h.woodpecker.queue.Pending,
			realWorkflowTask("a", "linux/amd64"), realWorkflowTask("b", "linux/amd64"), realWorkflowTask("c", "linux/arm64"))
		for range 4 { // with one that starts
			h.reconcile(t)
			require.Len(t, h.provider.deployed, 3)
		}
		require.Contains(t, slices.Collect(maps.Values(h.provider.deployed)), dockerARM64)
	})
	t.Run("an hour later", func(t *testing.T) {
		h := setup(t, 20)
		h.reconcile(t)
		later := time.Now().Add(61 * time.Minute)
		h.autoscaler.SetClock(func() time.Time { return later })
		for _, agent := range h.woodpecker.agents {
			agent.LastContact = later.Unix()
		}
		for range 3 {
			h.reconcile(t)
			require.Len(t, h.provider.deployed, 2)
		}
	})
}

// What an agent is able to is kept if a round is between its registration and its
// first report.
func TestAgentRegisteredBeforeItReports(t *testing.T) {
	t.Parallel()
	h := newHarness(t, testConfig(0, 5), dockerAMD64)
	h.woodpecker.queue.Pending = inputsTasks(3)
	h.reconcile(t)
	h.connectAgents(t)
	for _, agent := range h.woodpecker.agents {
		agent.LastContact = 0
	}
	h.reconcile(t)
	require.Len(t, h.provider.deployed, 1)
	h.connectAgents(t)
	for range 3 {
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 1)
	}
}

// After a restart of the autoscaler an agent that is there and able to tells that new
// ones are.
func TestAbleAgentTellsOfNewOnes(t *testing.T) {
	t.Parallel()
	h := newHarness(t, testConfig(0, 9), dockerAMD64)
	agent := h.addConnectedAgent(t, "pool-e2e-agent-first", dockerAMD64)
	agent.Capabilities = []string{"inputs"}
	h.woodpecker.put(agent)
	h.woodpecker.queue.Pending = inputsTasks(5)
	h.reconcile(t)
	require.Len(t, h.provider.deployed, 5)
}

// If new agents are not able to, one that is takes the tasks one after the other: no
// machines are made beside it, busy or free, nor if it held the task before.
func TestOnlyOneAgentIsAbleTo(t *testing.T) {
	t.Parallel()
	h := newHarness(t, testConfig(0, 9), dockerAMD64)
	h.woodpecker.queue.Pending = inputsTasks(1)
	h.reconcile(t)
	h.connectAgents(t)
	h.reconcile(t)
	able := h.addConnectedAgent(t, "pool-e2e-agent-able", dockerAMD64)
	able.Capabilities = []string{"inputs"}
	able.LastWork = time.Now().Unix() // else it goes, idle, once it may take none
	h.woodpecker.put(able)
	h.woodpecker.queue.Pending = inputsTasks(4)
	for range 3 {
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
	}
	took := h.woodpecker.queue.Pending[0]
	took.AgentID = able.ID
	h.woodpecker.queue.Pending, h.woodpecker.queue.Running = h.woodpecker.queue.Pending[1:], []woodpecker.Task{took}
	for range 3 {
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
	}
	h.woodpecker.queue.Running = nil
	for i := range h.woodpecker.queue.Pending {
		h.woodpecker.queue.Pending[i].Holders = []int64{able.ID}
	}
	for range 3 {
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2)
	}
}
