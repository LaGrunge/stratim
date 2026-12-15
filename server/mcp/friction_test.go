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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// frictionHarness is a harness on a clock the test moves, whose pipeline
// 48213 runs until the test ends it.
type frictionHarness struct {
	*harness
	clock time.Time
	// ended is when the pipeline ended; zero while it runs
	ended time.Time
}

func newFrictionHarness(t *testing.T) *frictionHarness {
	t.Helper()
	h := &frictionHarness{harness: newHarness(t), clock: now}
	h.srv.Now = func() time.Time { return h.clock }
	h.backend.wait = func(context.Context, int64, time.Duration) (*view.WaitResult, error) {
		p := h.backend.pipelines[0]
		if h.ended.IsZero() {
			p.Status, p.FinishedAt, p.FailedSteps, p.StepsFailed = "running", "", nil, 0
			return &view.WaitResult{Reason: view.WaitTimeout, Until: "finished", Pipeline: p}, nil
		}
		p.FinishedAt = h.ended.Format(time.RFC3339)
		return &view.WaitResult{Done: true, Met: true, Reason: events.ReasonPipelineFinished, Until: "finished", Pipeline: p}, nil
	}
	h.backend.finished = func(int64) (time.Time, error) { return h.ended, nil }
	return h
}

func (h *frictionHarness) wait() string {
	h.t.Helper()
	return h.ok("ci_wait", map[string]any{"pipeline": 48213})
}

func lag() (uint64, float64) { return sli.Totals(sli.MCPVerdictLag) }

// The time from a pipeline ending to the agent that waited told so, as the
// final answer is written; not of a wait asked after the end, nor of other
// tools.
func TestFrictionVerdictLag(t *testing.T) {
	h := newFrictionHarness(t)
	count, sum := lag()
	require.True(t, strings.HasPrefix(h.wait(), "WAIT "))
	h.clock = h.clock.Add(50 * time.Second)
	require.True(t, strings.HasPrefix(h.wait(), "WAIT "))
	h.ended = h.clock.Add(20 * time.Second)
	h.clock = h.ended.Add(3 * time.Second)
	require.True(t, strings.HasPrefix(h.wait(), "END "))
	c, s := lag()
	assert.Equal(t, count+1, c)
	assert.InDelta(t, 3, s-sum, 1e-9)

	// asked again, and by ci_status, after the end: not waited for
	h.clock = h.clock.Add(time.Hour)
	require.True(t, strings.HasPrefix(h.wait(), "END "))
	h.ok("ci_status", map[string]any{"pipeline": 48213})
	c, _ = lag()
	assert.Equal(t, count+1, c)

	// a first call in the second it ended in, which may be before the end
	h.ended = h.clock
	h.clock = h.clock.Add(800 * time.Millisecond)
	h.wait()
	c, s = lag()
	assert.Equal(t, count+2, c)
	assert.InDelta(t, 3.8, s-sum, 1e-9)
}

// Of a commit, the time from the last of its pipelines ending.
func TestFrictionVerdictLagOfCommit(t *testing.T) {
	const sha = "5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e"
	h := newFrictionHarness(t)
	h.defaults = Defaults{Repo: "lagrunge/stratim"}
	var ends [2]time.Time
	h.backend.waitCommit = func(_ context.Context, commit string, _ []view.PipelineView, until events.Until, _ time.Duration) (*view.CommitWaitResult, error) {
		r := &view.CommitWaitResult{Until: until.String(), Repo: "lagrunge/stratim", Commit: commit, Reason: view.WaitTimeout}
		for i, end := range ends {
			p := view.PipelineView{ID: 48301 + int64(i), RepoID: 3, Repo: "lagrunge/stratim", Commit: commit, Status: "running"}
			w := view.WaitResult{Reason: view.WaitTimeout, Pipeline: p}
			if !end.IsZero() {
				w.Pipeline.Status, w.Pipeline.FinishedAt = "success", end.Format(time.RFC3339)
				w.Done, w.Met, w.Reason = true, true, events.ReasonPipelineFinished
			}
			r.Pipelines = append(r.Pipelines, w)
		}
		r.Decide(until)
		return r, nil
	}
	count, sum := lag()
	require.True(t, strings.HasPrefix(h.ok("ci_wait", map[string]any{"commit": sha}), "WAIT "))
	ends[0] = h.clock.Add(10 * time.Second)
	h.clock = ends[0].Add(time.Second)
	require.True(t, strings.HasPrefix(h.ok("ci_wait", map[string]any{"commit": sha}), "WAIT "))
	ends[1] = h.clock.Add(30 * time.Second)
	h.clock = ends[1].Add(2 * time.Second)
	require.True(t, strings.HasPrefix(h.ok("ci_wait", map[string]any{"commit": strings.ToUpper(sha)}), "END success"))
	c, s := lag()
	assert.Equal(t, count+1, c)
	assert.InDelta(t, 2, s-sum, 1e-9, "from the last end")
}

// A wait answered WAIT for 10 minutes since its first call counts once;
// each caller, pipeline and condition is a chain of its own, and a chain
// left idle starts anew.
func TestFrictionWaitNoVerdict(t *testing.T) {
	h := newFrictionHarness(t)
	h.backend.finished = func(int64) (time.Time, error) { return time.Time{}, nil }
	base := testutil.ToFloat64(sli.MCPWaitNoVerdict)
	counted := func() float64 { return testutil.ToFloat64(sli.MCPWaitNoVerdict) - base }

	for range 9 {
		h.wait()
		h.clock = h.clock.Add(time.Minute)
	}
	h.wait() // 9m after the first
	assert.Zero(t, counted())
	h.clock = h.clock.Add(time.Minute)
	h.wait()
	assert.InDelta(t, 1, counted(), 0, "10m without a verdict")
	h.clock = h.clock.Add(time.Minute)
	h.wait()
	assert.InDelta(t, 1, counted(), 0, "counted once")

	// another condition is another chain
	h.ok("ci_wait", map[string]any{"pipeline": 48213, "until": "failed"})
	assert.InDelta(t, 1, counted(), 0)

	// idle for longer than a chain is kept: a new one
	h.clock = h.clock.Add(waitChainIdle + time.Second)
	h.wait()
	h.clock = h.clock.Add(9 * time.Minute)
	h.wait()
	assert.InDelta(t, 1, counted(), 0)

	// a final answer ends the chain
	h.ended = h.clock
	h.clock = h.clock.Add(2 * time.Minute)
	require.True(t, strings.HasPrefix(h.wait(), "END "))
	assert.InDelta(t, 1, counted(), 0)
	_, kept := h.srv.waits.chains["|pipeline:48213|finished"]
	assert.False(t, kept)
}

func TestWaitChainsPerCaller(t *testing.T) {
	var c waitChains
	// each calls again at once, and is answered 50s later
	call := func(key string, at time.Duration) bool {
		start := now.Add(at)
		return c.waited(key, start, start.Add(50*time.Second))
	}
	for at := time.Duration(0); at < 9*time.Minute; at += time.Minute {
		assert.False(t, call("bot:1|pipeline:1|finished", at))
		assert.False(t, call("bot:2|pipeline:1|finished", at+5*time.Minute))
	}
	assert.True(t, call("bot:1|pipeline:1|finished", 9*time.Minute+10*time.Second))
	assert.False(t, call("bot:2|pipeline:1|finished", 14*time.Minute), "9m50s of its own")

	// a single call longer than 10m counts of itself
	assert.True(t, c.waited("bot:3|pipeline:1|finished", now, now.Add(25*time.Minute)))
}

// The chains kept are bounded: the idle ones are dropped once a minute, or
// when there are too many; beyond the bound a chain is told by its call.
func TestWaitChainsBounded(t *testing.T) {
	var c waitChains
	for i := range maxWaitChains {
		c.waited(fmt.Sprintf("bot:%d", i), now, now)
	}
	require.Len(t, c.chains, maxWaitChains)
	assert.False(t, c.waited("bot:new", now, now.Add(time.Second)), "not kept")
	assert.Len(t, c.chains, maxWaitChains)
	assert.True(t, c.waited("bot:long", now.Add(time.Second-sli.NoVerdictAfter), now.Add(time.Second)), "told by its call alone")

	later := now.Add(waitChainIdle + time.Minute)
	c.waited("bot:0", later, later)
	assert.Len(t, c.chains, 1, "the idle ones dropped")

	_, ok := c.end("bot:none", later)
	assert.False(t, ok)
	first, ok := c.end("bot:0", later)
	assert.True(t, ok)
	assert.Equal(t, later, first)
	assert.Empty(t, c.chains)
}

// A WAIT about a pipeline the store has ended over a second before counts
// as a missed end; one that ended within the second, or of a server that
// stops, does not.
func TestFrictionMissedEnd(t *testing.T) {
	h := newFrictionHarness(t)
	base := testutil.ToFloat64(sli.MCPMissedEnd)
	missed := func() float64 { return testutil.ToFloat64(sli.MCPMissedEnd) - base }
	var stored time.Time
	h.backend.finished = func(id int64) (time.Time, error) {
		assert.Equal(t, int64(48213), id)
		return stored, nil
	}

	h.wait()
	assert.Zero(t, missed(), "it runs")
	stored = h.clock.Truncate(time.Second).Add(-time.Second)
	h.wait()
	assert.Zero(t, missed(), "it ended within the second before")
	stored = h.clock.Add(-5 * time.Second)
	h.wait()
	assert.InDelta(t, 1, missed(), 0)

	h.backend.finished = func(int64) (time.Time, error) { return time.Time{}, errors.New("the store is away") }
	h.wait()
	assert.InDelta(t, 1, missed(), 0, "not known")

	h.backend.finished = func(int64) (time.Time, error) { return stored, nil }
	h.backend.wait = func(context.Context, int64, time.Duration) (*view.WaitResult, error) {
		p := h.backend.pipelines[0]
		p.Status, p.FinishedAt = "running", ""
		return &view.WaitResult{Reason: view.WaitStopping, Until: "finished", Pipeline: p}, nil
	}
	require.True(t, strings.HasPrefix(h.wait(), "WAIT the server is restarting"))
	assert.InDelta(t, 1, missed(), 0, "the server stops: it reads no more")
}

// Each call of a tool counts by its result, and the size of its answer.
func TestFrictionToolCalls(t *testing.T) {
	h := newHarness(t)
	calls := func(tool, result string) float64 {
		return testutil.ToFloat64(sli.MCPToolCalls.WithLabelValues(tool, result))
	}
	bytes := func(tool string) uint64 {
		count, _ := sli.Totals(sli.MCPAnswerBytes.WithLabelValues(tool))
		return count
	}
	ok, notFound, invalid := calls("ci_explain", sli.ResultOK), calls("ci_explain", "not_found"), calls("ci_wait", "invalid_request")
	sized := bytes("ci_explain")

	h.ok("ci_explain", map[string]any{"step": 9912})
	_, isError := h.call("ci_explain", map[string]any{"step": 1})
	require.True(t, isError)
	_, isError = h.call("ci_wait", make(map[string]any))
	require.True(t, isError)

	assert.InDelta(t, ok+1, calls("ci_explain", sli.ResultOK), 0)
	assert.InDelta(t, notFound+1, calls("ci_explain", "not_found"), 0)
	assert.InDelta(t, invalid+1, calls("ci_wait", "invalid_request"), 0)
	assert.Equal(t, sized+2, bytes("ci_explain"))
}

func TestErrorCode(t *testing.T) {
	assert.Equal(t, "not_found", errorCode(view.ErrNotFound))
	assert.Equal(t, "missing_scope", errorCode(&view.Error{Kind: view.MissingScope}))
	assert.Equal(t, "internal", errorCode(&view.Error{Kind: "made_up"}), "a bounded set")
	assert.Equal(t, "timeout", errorCode(context.DeadlineExceeded))
	assert.Equal(t, "canceled", errorCode(context.Canceled))
	assert.Equal(t, "internal", errorCode(errors.New("boom")))
}
