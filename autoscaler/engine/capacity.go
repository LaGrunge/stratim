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

// worthScaling are the pending tasks machines are planned for: not those that require
// what no agent of their bucket was able to so far. A new one has the same settings.
func (a *Autoscaler) worthScaling(buckets []agentBucket, pending []woodpecker.Task) []woodpecker.Task {
	if a.able == nil {
		a.able = make(map[types.Capability][]string)
	}
	for _, agent := range a.agents {
		if i := matchAgentToBucket(agent, buckets); i >= 0 && agent.LastContact != 0 {
			able := slices.Concat(a.able[buckets[i].Capability], agent.Capabilities)
			slices.Sort(able)
			a.able[buckets[i].Capability] = slices.Compact(able)
		}
	}
	return slices.DeleteFunc(slices.Clone(pending), func(task woodpecker.Task) bool {
		i := routeTaskToBucket(task, buckets)
		if i < 0 {
			return false
		}
		able, known := a.able[buckets[i].Capability]
		if !known || hasAll(able, task.Requires) {
			return false
		}
		log.Warn().Str("task", task.ID).Strs("requires", task.Requires).
			Msg("the settings of the agents here do not let them do what a task requires: not scaling for it")
		return true
	})
}

func hasAll(capabilities, required []string) bool {
	return !slices.ContainsFunc(required, func(r string) bool { return !slices.Contains(capabilities, r) })
}

// isCapacity tells that the agent may take a pending task, by the last plan.
// One that may not, silent or barred, holds its slot of MaxAgents still.
func (a *Autoscaler) isCapacity(agent *woodpecker.Agent) bool {
	_, barred := a.barred[agent.Name]
	return !barred && !agent.Outdated && !a.silent(agent)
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
