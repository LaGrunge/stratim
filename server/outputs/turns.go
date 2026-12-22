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
	"slices"
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// turns lets as many through at a time as it has room for, of one agent and of
// all of one owner no more than their share.
type turns struct {
	all  chan struct{}
	wait time.Duration

	mu     sync.Mutex
	shares map[sharer]*share
}

// sharer is an agent, or whose agents they are.
type sharer struct {
	agent bool
	id    int64
}

type share struct {
	turns chan struct{}
	// asking is how many have one or wait for it: with none it is forgotten.
	asking int
}

func newTurns(atOnce int) *turns {
	return &turns{all: make(chan struct{}, atOnce), wait: putWait, shares: make(map[sharer]*share)}
}

// take waits for a turn of the agent of an organization, or of the system. The
// caller calls done after it.
func (t *turns) take(ctx context.Context, agent, org int64) (done func(), err error) {
	of := putsOfOrg
	if org == model.IDNotSet {
		of = putsOfSystem
	}
	var held []func()
	done = func() {
		for _, leave := range slices.Backward(held) {
			leave()
		}
	}
	timer := time.NewTimer(t.wait)
	defer timer.Stop()
	// its own first: it takes no turn of others while it waits for that
	for _, s := range []struct {
		sharer
		most int
	}{{sharer{agent: true, id: agent}, PutsOfAgent}, {sharer{id: org}, of}} {
		own := t.ask(s.sharer, s.most)
		held = append(held, func() { t.leave(s.sharer) })
		if err := enter(ctx, timer, own.turns); err != nil {
			done()
			return nil, err
		}
		held = append(held, func() { <-own.turns })
	}
	if err := enter(ctx, timer, t.all); err != nil {
		done()
		return nil, err
	}
	held = append(held, func() { <-t.all })
	return done, nil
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

func (t *turns) ask(of sharer, most int) *share {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.shares[of]
	if s == nil {
		s = &share{turns: make(chan struct{}, most)}
		t.shares[of] = s
	}
	s.asking++
	return s
}

func (t *turns) leave(of sharer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := t.shares[of]; s != nil {
		if s.asking--; s.asking == 0 {
			delete(t.shares, of)
		}
	}
}
