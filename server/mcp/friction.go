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

package mcp

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
)

// The friction of agents is measured as the answers are written: how soon
// a wait tells an agent that waits the end, how often waits go on without
// a verdict, ends a wait missed, and the errors and sizes of the answers.

const (
	// At most maxWaitChains chains of waits are kept; a chain ends when
	// its caller has not called again for waitChainIdle after an answer.
	maxWaitChains = 4096
	waitChainIdle = 5 * time.Minute
	// How often the idle chains are dropped, at least.
	waitChainSweep = time.Minute
	// A pipeline that ended over missedEndAfter before a WAIT answer about
	// it, counted from the second it ended in, was missed.
	missedEndAfter = 2 * time.Second
)

// waitAnswer is what an answer of ci_wait told.
type waitAnswer struct {
	// target is what is waited for: pipeline:<id> or commit:<repo>@<sha>
	target string
	until  string
	// line is the verdict
	line string
	// stopping: the server stops, the answer is from what it read last
	stopping bool
	// ended is when the last of the pipelines finished, to the second, if
	// every one did and each tells when; zero else
	ended time.Time
	// open are the pipelines the answer tells not ended
	open []int64
}

// pipelineAnswer is what an answer about one pipeline told.
func pipelineAnswer(id int64, until, line string, p *view.PipelineView, stopping bool) *waitAnswer {
	w := &waitAnswer{target: "pipeline:" + strconv.FormatInt(id, 10), until: until, line: line, stopping: stopping}
	if p != nil {
		w.add([]*view.PipelineView{p})
	}
	return w
}

// commitAnswer is what an answer about the pipelines of a commit told.
func commitAnswer(repo, commit, until, line string, r *view.CommitWaitResult, stopping bool) *waitAnswer {
	w := &waitAnswer{target: "commit:" + repo + "@" + strings.ToLower(commit), until: until, line: line, stopping: stopping}
	if r != nil && len(r.Pipelines) > 0 {
		pipelines := make([]*view.PipelineView, len(r.Pipelines))
		for i := range r.Pipelines {
			pipelines[i] = &r.Pipelines[i].Pipeline
		}
		w.add(pipelines)
	}
	return w
}

// add tells the pipelines of the answer: those not ended, and when the last
// ended if every one did.
func (w *waitAnswer) add(pipelines []*view.PipelineView) {
	var last time.Time
	known := true
	for _, p := range pipelines {
		if !verdict.Ended(p.Status) {
			w.open = append(w.open, p.ID)
			continue
		}
		at, err := time.Parse(time.RFC3339, p.FinishedAt)
		known = known && err == nil
		if at.After(last) {
			last = at
		}
	}
	if len(w.open) == 0 && known {
		w.ended = last
	}
}

// observeWait measures an answer of ci_wait, as it is written: of a final
// one about pipelines that ended, the time since the end, if the caller
// waited before it; of WAIT, whether its chain goes on without a verdict for
// too long, and whether a pipeline it tells not ended had ended.
func (s *Server) observeWait(call *Call, env *Env) {
	w, now := env.wait, s.now()
	key := call.Principal + "|" + w.target + "|" + w.until
	if verdict.Final(w.line) {
		first, ok := s.waits.end(key, env.Now)
		if !ok {
			first = env.Now
		}
		// asked before the second it ended in was over
		if !w.ended.IsZero() && first.Before(w.ended.Add(time.Second)) {
			sli.Since(sli.MCPVerdictLag, w.ended, now)
		}
		return
	}
	if !verdict.IsWait(w.line) {
		return
	}
	if s.waits.waited(key, env.Now, now) {
		sli.MCPWaitNoVerdict.Inc()
	}
	if !w.stopping && missedEnd(call.Backend, w.open, now) {
		sli.MCPMissedEnd.Inc()
	}
}

// missedEnd tells whether one of the pipelines had ended over
// missedEndAfter before now, as the store has it.
func missedEnd(b Backend, ids []int64, now time.Time) bool {
	for _, id := range ids {
		at, err := b.Finished(id)
		if err != nil {
			log.Debug().Err(err).Int64("pipeline", id).Msg("mcp: cannot read when a pipeline ended")
			continue
		}
		if !at.IsZero() && !now.Before(at.Add(missedEndAfter)) {
			return true
		}
	}
	return false
}

// waitChains are the chains of waits not decided yet, of this server
// process: the calls of ci_wait of one caller for one pipeline, or the
// pipelines of one commit, and one condition, each made again within
// waitChainIdle of the answer before.
type waitChains struct {
	mu     sync.Mutex
	chains map[string]*waitChain
	swept  time.Time
}

type waitChain struct {
	// first is when its first call started, last when its last answer was
	// written
	first, last time.Time
	// counted: it counted in sli.MCPWaitNoVerdict
	counted bool
}

// waited keeps a WAIT answer written at now of a call of the chain of key
// started at start; it tells whether the chain went on without a verdict
// for sli.NoVerdictAfter, once of a chain. A chain not kept, as there are
// too many, is told by the call alone.
func (c *waitChains) waited(key string, start, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweep(now)
	ch := c.chains[key]
	if ch == nil || start.Sub(ch.last) > waitChainIdle {
		if ch == nil && len(c.chains) >= maxWaitChains {
			return now.Sub(start) >= sli.NoVerdictAfter
		}
		ch = &waitChain{first: start}
		c.chains[key] = ch
	}
	ch.last = now
	if ch.counted || now.Sub(ch.first) < sli.NoVerdictAfter {
		return false
	}
	ch.counted = true
	return true
}

// end ends the chain of key with a final answer of a call started at start:
// when its first call started, if it is kept.
func (c *waitChains) end(key string, start time.Time) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.chains[key]
	if !ok {
		return time.Time{}, false
	}
	delete(c.chains, key)
	if start.Sub(ch.last) > waitChainIdle {
		return time.Time{}, false
	}
	return ch.first, true
}

// sweep drops the idle chains, at most once a waitChainSweep unless there
// are too many.
func (c *waitChains) sweep(now time.Time) {
	if c.chains == nil {
		c.chains = make(map[string]*waitChain)
	}
	if now.Sub(c.swept) < waitChainSweep && len(c.chains) < maxWaitChains {
		return
	}
	c.swept = now
	for key, ch := range c.chains {
		if now.Sub(ch.last) > waitChainIdle {
			delete(c.chains, key)
		}
	}
}

// observeCall counts a call of a tool by its result, and the size of its
// answer.
func observeCall(tool, result, text string) {
	sli.MCPToolCalls.WithLabelValues(tool, result).Inc()
	sli.MCPAnswerBytes.WithLabelValues(tool).Observe(float64(len(text)))
}

// errorCode is the code of a tool's error, as ErrorText tells it: one of
// the kinds of API v2's errors, or canceled.
func errorCode(err error) string {
	if e, ok := errors.AsType[*view.Error](err); ok {
		switch e.Kind {
		case view.Invalid, view.Unauthorized, view.Forbidden, view.MissingScope, view.NotFound, view.Conflict,
			view.Overloaded, view.Timeout, view.Unavailable, view.Stopping, view.Internal:
			return string(e.Kind)
		}
		return string(view.Internal)
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return string(view.Timeout)
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return string(view.Internal)
}
