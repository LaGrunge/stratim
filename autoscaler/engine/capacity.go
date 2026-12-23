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

// tryAgainAfter is how long what an agent deployed was able to is taken to be what
// another would be: the image they run may be a newer one by then.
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

// withoutHopeless leaves out the tasks another machine is of no use for: they
// require what the last one deployed is not able to, nor any there is.
func (a *Autoscaler) withoutHopeless(buckets []agentBucket, pending []woodpecker.Task) []woodpecker.Task {
	var left []woodpecker.Task
	var hopeless []string
	for _, task := range pending {
		if a.isHopeless(buckets, task) {
			hopeless = append(hopeless, task.ID)
		} else {
			left = append(left, task)
		}
	}
	if len(hopeless) > 0 {
		log.Warn().Strs("tasks", hopeless).Msg(
			"pending tasks require what the agents deployed here are not able to: is the agent image of an older version? Not scaling for them",
		)
	}
	return left
}

func (a *Autoscaler) isHopeless(buckets []agentBucket, task woodpecker.Task) bool {
	if len(task.Requires) == 0 {
		return false
	}
	i := routeTaskToBucket(task, buckets)
	if i < 0 {
		return false
	}
	tried, some := a.tried[buckets[i].Capability]
	if !some || a.clock().Sub(tried.at) > tryAgainAfter || hasAll(tried.capabilities, task.Requires) {
		return false
	}
	for _, agent := range a.agents {
		if agentMatchesBucket(agent, buckets[i]) && ableTo(agent, task) {
			return false
		}
	}
	return true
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
