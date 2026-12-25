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

package view

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestAgentState(t *testing.T) {
	now := time.Unix(100_000, 0)
	at := func(ago time.Duration) int64 { return now.Add(-ago).Unix() }
	for name, tt := range map[string]struct {
		agent model.Agent
		want  string
	}{
		"there":                       {model.Agent{LastContact: at(0)}, "here"},
		"as long as it may":           {model.Agent{LastContact: at(agentSilentAfter)}, "here"},
		"turned off, but there":       {model.Agent{LastContact: at(0), NoSchedule: true}, "here"},
		"silent":                      {model.Agent{LastContact: at(agentSilentAfter + time.Second)}, "silent"},
		"of another release":          {model.Agent{LastContact: at(time.Hour), Outdated: true}, "outdated"},
		"added just now":              {model.Agent{Created: at(agentStartsWithin)}, "new"},
		"added long ago, never there": {model.Agent{Created: at(agentStartsWithin + time.Second)}, "never"},
	} {
		assert.Equal(t, tt.want, agentState(&tt.agent, now), name)
	}
}

func TestPoolName(t *testing.T) {
	for name, pool := range map[string]string{
		"pool-1-agent-x7Ab": "1", "pool-arm-agent-spot-agent-x7Ab": "arm-agent-spot", "pool-1-agent-": "", "pool--agent-x": "",
		"my-pool-1-agent-x": "", "arm64-metal": "", "": "",
	} {
		got := ""
		if m := poolName.FindStringSubmatch(name); m != nil {
			got = m[1]
		}
		assert.Equal(t, pool, got, name)
	}
}
