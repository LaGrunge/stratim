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
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/config"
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

// Agents that are not able to what a task requires are no capacity for it. If none of
// those connected is, no machines are made for it: a new one has the same settings.
func TestTaskAgentsAreNotAbleTo(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		agents   [][]string // what each is able to
		deployed int
	}{
		"none there":   {nil, 2},
		"none is able": {[][]string{{"outputs"}, nil}, 2},
		"one is":       {[][]string{{"outputs"}, {"inputs"}}, 3},
		"it is enough": {[][]string{{"inputs"}, {"inputs"}}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, testConfig(0, 9), dockerAMD64)
			for i, capabilities := range tc.agents {
				agent := h.addConnectedAgent(t, fmt.Sprintf("pool-e2e-agent-%d", i), dockerAMD64)
				agent.Capabilities = capabilities
				agent.LastWork = time.Now().Unix() // else it goes, idle
				h.woodpecker.put(agent)
			}
			for _, id := range []string{"a", "b"} {
				task := realWorkflowTask(id, "linux/amd64")
				task.Requires = []string{"inputs"}
				h.woodpecker.queue.Pending = append(h.woodpecker.queue.Pending, task)
			}
			for range 3 {
				h.reconcile(t)
				require.Len(t, h.provider.deployed, tc.deployed)
			}
		})
	}
}

// Once the agents of a pool were seen not to be able to, no more are made for the task,
// also when they are gone.
func TestTaskNoAgentWasAbleTo(t *testing.T) {
	t.Parallel()
	h := newHarness(t, testConfig(0, 5), dockerAMD64)
	task := realWorkflowTask("test", "linux/amd64")
	task.Requires = []string{"inputs"}
	h.woodpecker.queue.Pending = []woodpecker.Task{task}
	h.reconcile(t)
	require.Len(t, h.provider.deployed, 1)
	h.connectAgents(t)
	h.reconcile(t)
	for id, agent := range h.woodpecker.agents {
		delete(h.provider.deployed, agent.Name)
		delete(h.woodpecker.agents, id)
	}
	for range 3 {
		h.reconcile(t)
		require.Empty(t, h.provider.deployed)
	}
	h.woodpecker.queue.Pending = append(h.woodpecker.queue.Pending, realWorkflowTask("other", "linux/amd64"))
	h.reconcile(t)
	require.Len(t, h.provider.deployed, 1)
}

// An agent of another version than the server, which refuses it, is no capacity from the
// first look and gets no work: a machine starts at once if the pool is not full, and its
// own goes at the next look, once the server took back what it ran.
func TestOutdatedAgentIsNoCapacity(t *testing.T) {
	t.Parallel()
	const name = "pool-e2e-agent-outdated"
	outdated := func(t *testing.T, cfg *config.Config, noSchedule bool) (*harness, *woodpecker.Agent) {
		h := newHarness(t, cfg, dockerAMD64)
		agent := h.addConnectedAgent(t, name, dockerAMD64)
		agent.Outdated, agent.NoSchedule = true, noSchedule
		h.woodpecker.put(agent)
		h.woodpecker.queue.Pending = []woodpecker.Task{realWorkflowTask("build", "linux/amd64")}
		return h, agent
	}
	for title, noSchedule := range map[string]bool{"at work": false, "drained": true} {
		t.Run(title, func(t *testing.T) {
			for billing, cfg := range map[string]*config.Config{"per second": testConfig(0, 1), "hourly": hourlyConfig()} {
				h, _ := outdated(t, cfg, noSchedule)
				h.reconcile(t)
				if !noSchedule {
					require.Contains(t, h.provider.deployed, name, billing)
					require.True(t, h.woodpecker.agentByName(t, name).NoSchedule, billing)
					h.reconcile(t)
				}
				require.Len(t, h.provider.deployed, 1, billing)
				require.NotContains(t, h.provider.deployed, name, billing)
				h.reconcile(t)
				require.Len(t, h.provider.deployed, 1, billing)
			}
		})
	}
	t.Run("given work before it was turned off", func(t *testing.T) {
		h, agent := outdated(t, testConfig(0, 2), false)
		h.reconcile(t)
		require.Len(t, h.provider.deployed, 2, "a new one starts at the first look")
		h.woodpecker.queue.Pending = nil
		h.woodpecker.queue.Running = []woodpecker.Task{runningOn(realWorkflowTask("build", "linux/amd64"), agent.ID)}
		for range 2 {
			h.reconcile(t)
			require.Contains(t, h.provider.deployed, name)
			require.True(t, h.woodpecker.agentByName(t, name).NoSchedule, "it is not woken")
		}
		h.woodpecker.queue.Running = nil
		h.reconcile(t)
		require.NotContains(t, h.provider.deployed, name)
	})
	t.Run("told so by mistake", func(t *testing.T) {
		h, _ := outdated(t, testConfig(0, 1), false)
		h.reconcile(t)
		agent := h.woodpecker.agentByName(t, name)
		agent.Outdated = false
		h.woodpecker.put(agent)
		h.reconcile(t)
		require.Contains(t, h.provider.deployed, name)
		require.False(t, h.woodpecker.agentByName(t, name).NoSchedule, "it is woken for the work")
	})
	t.Run("its machine cannot be removed", func(t *testing.T) {
		h, _ := outdated(t, testConfig(0, 2), true)
		h.provider.removeErr = errors.New("the provider is away")
		require.ErrorContains(t, h.autoscaler.Reconcile(t.Context()), "removing outdated agents failed")
		require.Len(t, h.provider.deployed, 2)
	})
}
