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
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// maxAgentBoot is the longest time from an agent made to its first
// registration taken for a boot: one an admin made and started by hand
// later is not one.
const maxAgentBoot = time.Hour

// clock is the time the SLIs are timed on.
func (s *RPC) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// pipelineStarted observes the start of the pipeline's first workflow on
// the agent, from when it could start: made, or approved if it waited for
// that. Cold if the agent was made since, for it, say; one made the same
// second counts as made for it.
func (s *RPC) pipelineStarted(agent *model.Agent, p *model.Pipeline) {
	ready := max(p.Created, p.Reviewed)
	kind := sli.AgentWarm
	if agent.Created >= ready {
		kind = sli.AgentCold
	}
	sli.Since(sli.PipelineStart.WithLabelValues(kind), time.Unix(ready, 0), s.clock())
}

// agentBooted observes the first registration of an agent.
func (s *RPC) agentBooted(agent *model.Agent) {
	made := time.Unix(agent.Created, 0)
	now := s.clock()
	if agent.Created == 0 || now.Sub(made) > maxAgentBoot {
		return
	}
	sli.Since(sli.AgentBoot, made, now)
}

// logsStored observes the lag of the log lines stored that tell when their
// agent took them.
func (s *RPC) logsStored(entries []*rpc.LogEntry) {
	now := s.clock()
	for _, e := range entries {
		if e.Taken > 0 {
			sli.Since(sli.LogLag, time.UnixMilli(e.Taken), now)
		}
	}
}
