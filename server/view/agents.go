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
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// The name of an agent is read again after agentNameTTL: agents are
	// seldom renamed.
	agentNameTTL = 10 * time.Minute
	// At most maxAgentNames names are kept; then all are forgotten.
	maxAgentNames = 10_000
)

// agentNameReader reads the names of agents, as the store does.
type agentNameReader interface {
	AgentNames(ids ...int64) (map[int64]string, error)
}

// agentNames keeps the names of the agents asked for, so that a view of a
// pipeline seldom reads them. Its zero value is ready.
type agentNames struct {
	mu    sync.Mutex
	names map[int64]agentName
}

// agentName is the name of an agent as read at a time; "" for one gone.
type agentName struct {
	name string
	at   time.Time
}

// of gives the names of the agents of the workflows, by id: those kept, the
// others read in one query. When they cannot be read, which is logged, those
// kept before stand, and the view tells the ids alone of the rest.
func (n *agentNames) of(r agentNameReader, workflows []*model.Workflow, now time.Time) map[int64]string {
	names := make(map[int64]string)
	missing := make(map[int64]struct{})
	stale := make(map[int64]string)
	n.mu.Lock()
	for _, w := range workflows {
		if w.AgentID <= 0 {
			continue
		}
		if kept, ok := n.names[w.AgentID]; ok && now.Sub(kept.at) < agentNameTTL {
			names[w.AgentID] = kept.name
		} else {
			missing[w.AgentID] = struct{}{}
			if ok {
				stale[w.AgentID] = kept.name
			}
		}
	}
	n.mu.Unlock()
	if len(missing) == 0 {
		return names
	}
	read, err := r.AgentNames(slices.Sorted(maps.Keys(missing))...)
	if err != nil {
		log.Warn().Err(err).Msg("view: cannot read the names of agents")
		maps.Copy(names, stale)
		return names
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.names == nil || len(n.names)+len(missing) > maxAgentNames {
		n.names = make(map[int64]agentName, len(missing))
	}
	for id := range missing {
		names[id] = read[id]
		n.names[id] = agentName{name: read[id], at: now}
	}
	return names
}
