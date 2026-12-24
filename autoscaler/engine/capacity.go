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

package engine

import (
	"maps"
	"slices"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/engine/types"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// silentAfter is how long an agent, which reports its health every ten
// seconds, may be silent and still be taken for capacity. The server gives up
// on what a silent one runs after a minute.
const silentAfter = 2 * time.Minute

// silent tells that the agent reported before and does not any more. It is not
// told until the server answered for as long: agents could not reach one that
// was away.
func (a *Autoscaler) silent(agent *woodpecker.Agent) bool {
	now := a.clock()
	return agent.LastContact != 0 && now.Sub(time.Unix(agent.LastContact, 0)) > silentAfter &&
		!a.answeringSince.IsZero() && now.Sub(a.answeringSince) > silentAfter
}

// answered notes whether the server answered.
func (a *Autoscaler) answered(err error) {
	switch {
	case err != nil:
		a.answeringSince = time.Time{}
	case a.answeringSince.IsZero():
		a.answeringSince = a.clock()
	}
}

// barredAgents are the agents of a bucket whose pending tasks are all barred
// from them, as they held them before (see woodpecker.Task.Holders) or are not
// able to (see woodpecker.Task.Requires).
func (a *Autoscaler) barredAgents(buckets []agentBucket, pending []woodpecker.Task) map[string]struct{} {
	waiting := make([][]woodpecker.Task, len(buckets))
	for _, task := range pending {
		if i := routeTaskToBucket(task, buckets); i >= 0 {
			waiting[i] = append(waiting[i], task)
		}
	}
	barred := make(map[string]struct{})
	for name, agent := range a.agents {
		i := matchAgentToBucket(agent, buckets)
		if i >= 0 && len(waiting[i]) > 0 && !slices.ContainsFunc(waiting[i], func(task woodpecker.Task) bool {
			return !slices.Contains(task.Holders, agent.ID) && ableTo(agent, task)
		}) {
			barred[name] = struct{}{}
		}
	}
	return barred
}

// ableTo tells that the agent has what the task requires: one that did not
// connect yet may.
func ableTo(agent *woodpecker.Agent, task woodpecker.Task) bool {
	return agent.LastContact == 0 || hasAll(agent.Capabilities, task.Requires)
}

// tryAgainAfter is how long what an agent deployed was not able to is taken to be
// what another would not be: the image they run may be a newer one by then.
const tryAgainAfter = time.Hour

// triedAgent is what an agent this autoscaler deployed was able to as it connected.
type triedAgent struct {
	capabilities []string
	at           time.Time
}

func (a *Autoscaler) keepTried(capability types.Capability, agent *woodpecker.Agent) {
	if a.tried == nil {
		a.tried = make(map[types.Capability]triedAgent)
	}
	a.tried[capability] = triedAgent{capabilities: agent.Capabilities, at: a.clock()}
}

// worthScaling are the pending tasks machines are planned for. The others require
// what a new agent is not known to be able to:
//   - each agent there is that is able to, and free, counts for one of them;
//   - if it is not known, or was found out long ago, one more counts, whatever
//     their number: its machine shows it, while the others wait;
//   - the rest do not count.
func (a *Autoscaler) worthScaling(buckets []agentBucket, pending, running []woodpecker.Task) []woodpecker.Task {
	var worth []woodpecker.Task
	var hopeless []string
	var free map[string]int // what agents may take still, by name; made once needed
	trial := make(map[int]bool)
	for _, task := range pending {
		i := routeTaskToBucket(task, buckets)
		if i < 0 || len(task.Requires) == 0 {
			worth = append(worth, task)
			continue
		}
		able, known := a.newAgentsAble(buckets[i], task)
		if able {
			worth = append(worth, task)
			continue
		}
		if free == nil {
			free = a.freeSlots(running)
		}
		if name := a.freeAgentFor(task, buckets[i], free); name != "" {
			free[name]--
			worth = append(worth, task)
			continue
		}
		if known {
			hopeless = append(hopeless, task.ID)
		} else if !trial[i] {
			trial[i] = true
			worth = append(worth, task)
		}
	}
	if len(hopeless) > 0 {
		log.Warn().Strs("tasks", hopeless).Msg(
			"pending tasks require what the agents deployed here are not able to: is the agent image of an older version? Not scaling for them",
		)
	}
	return worth
}

// newAgentsAble tells whether an agent deployed now is able to what the task
// requires, and whether that is known. The last one deployed tells. If there was
// none since the autoscaler started, one that is there and is able to does: images
// become newer, not older.
func (a *Autoscaler) newAgentsAble(bucket agentBucket, task woodpecker.Task) (able, known bool) {
	if tried, some := a.tried[bucket.Capability]; some {
		able = hasAll(tried.capabilities, task.Requires)
		return able, able || a.clock().Sub(tried.at) <= tryAgainAfter
	}
	for _, agent := range a.agents {
		if a.connectedAndAble(agent, bucket, task) {
			return true, true
		}
	}
	return false, false
}

func (a *Autoscaler) connectedAndAble(agent *woodpecker.Agent, bucket agentBucket, task woodpecker.Task) bool {
	return agent.LastContact != 0 && !a.silent(agent) && agentMatchesBucket(agent, bucket) && ableTo(agent, task)
}

// freeSlots are how many workflows each agent may take now, by its name.
func (a *Autoscaler) freeSlots(running []woodpecker.Task) map[string]int {
	busy := make(map[int64]int)
	for _, task := range running {
		busy[task.AgentID]++
	}
	free := make(map[string]int, len(a.agents))
	for name, agent := range a.agents {
		free[name] = max(a.config.WorkflowsPerAgent, 1) - busy[agent.ID]
	}
	return free
}

// freeAgentFor is the name of an agent that is there and may take the task now.
func (a *Autoscaler) freeAgentFor(task woodpecker.Task, bucket agentBucket, free map[string]int) string {
	for name, agent := range a.agents {
		if free[name] > 0 && !slices.Contains(task.Holders, agent.ID) && a.connectedAndAble(agent, bucket, task) {
			return name
		}
	}
	return ""
}

func hasAll(capabilities, required []string) bool {
	return !slices.ContainsFunc(required, func(r string) bool { return !slices.Contains(capabilities, r) })
}

// isCapacity tells that the agent may take a pending task, by the last plan.
// One that may not, silent or barred, holds its slot of MaxAgents still.
func (a *Autoscaler) isCapacity(agent *woodpecker.Agent) bool {
	_, barred := a.barred[agent.Name]
	return !barred && !a.silent(agent)
}

// capacity are the agents that may take a pending task.
func (a *Autoscaler) capacity() map[string]*woodpecker.Agent {
	agents := maps.Clone(a.agents)
	maps.DeleteFunc(agents, func(_ string, agent *woodpecker.Agent) bool { return !a.isCapacity(agent) })
	return agents
}

// drainBarred drains barred agents of the bucket, for others in their slots.
func (a *Autoscaler) drainBarred(bucket agentBucket, amount int) error {
	for name := range a.barred {
		agent := a.agents[name]
		if amount <= 0 {
			break
		}
		if !agentMatchesBucket(agent, bucket) || !a.agentReadyForDrain(agent) {
			continue
		}
		if err := a.markAgentForDrain(agent); err != nil {
			return err
		}
		amount--
	}
	return nil
}
