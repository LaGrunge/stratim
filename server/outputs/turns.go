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

package outputs

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// turns lets as many through at a time as it has room for, and of one agent no
// more than its share.
type turns struct {
	all   chan struct{}
	share int
	wait  time.Duration

	mu     sync.Mutex
	agents map[int64]*agentTurns
}

type agentTurns struct {
	turns chan struct{}
	// asking is how many have one or wait for it: with none it is forgotten.
	asking int
}

func newTurns(atOnce, share int) *turns {
	return &turns{all: make(chan struct{}, atOnce), share: share, wait: putWait, agents: make(map[int64]*agentTurns)}
}

// take waits for a turn of the agent. The caller calls done after it.
func (t *turns) take(ctx context.Context, agent int64) (done func(), err error) {
	of := t.agent(agent)
	timer := time.NewTimer(t.wait)
	defer timer.Stop()
	// its own first: it takes no turn of others while it waits for that
	if err := enter(ctx, timer, of.turns); err != nil {
		t.leave(agent)
		return nil, err
	}
	if err := enter(ctx, timer, t.all); err != nil {
		<-of.turns
		t.leave(agent)
		return nil, err
	}
	return func() {
		<-t.all
		<-of.turns
		t.leave(agent)
	}, nil
}

func enter(ctx context.Context, timer *time.Timer, turns chan struct{}) error {
	select {
	case turns <- struct{}{}:
		return nil
	case <-timer.C:
		return fmt.Errorf("%w: try it again later", ErrBusy)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *turns) agent(id int64) *agentTurns {
	t.mu.Lock()
	defer t.mu.Unlock()
	of := t.agents[id]
	if of == nil {
		of = &agentTurns{turns: make(chan struct{}, t.share)}
		t.agents[id] = of
	}
	of.asking++
	return of
}

func (t *turns) leave(id int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if of := t.agents[id]; of != nil {
		if of.asking--; of.asking == 0 {
			delete(t.agents, id)
		}
	}
}
