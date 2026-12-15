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
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// fakeEnds are the ends of pipelines as the hub would tell them.
type fakeEnds map[int64]time.Time

func (e fakeEnds) Ended(id int64) (time.Time, bool) {
	at, ok := e[id]
	return at, ok
}

func testMetrics() FrictionMetrics {
	return FrictionMetrics{
		VerdictLag:    prometheus.NewHistogram(prometheus.HistogramOpts{Name: "lag", Buckets: []float64{1, 5}}),
		WaitNoVerdict: prometheus.NewCounter(prometheus.CounterOpts{Name: "no_verdict"}),
		MissedEnd:     prometheus.NewCounter(prometheus.CounterOpts{Name: "missed"}),
		ToolCalls:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "calls"}, []string{"tool", "result"}),
		AnswerBytes:   prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "bytes"}, []string{"tool"}),
	}
}

// frictionHarness is a harness measured by a Friction of its own, on a
// clock the test moves, whose pipeline 48213 runs until the test ends it.
type frictionHarness struct {
	*harness
	metrics FrictionMetrics
	ends    fakeEnds
	clock   time.Time
	// readAt is when the wait reads the pipeline: the clock if zero
	readAt time.Time
	// during, if set, runs while the wait waits
	during func()
}

func newFrictionHarness(t *testing.T) *frictionHarness {
	t.Helper()
	h := &frictionHarness{harness: newHarness(t), metrics: testMetrics(), ends: make(fakeEnds), clock: now}
	h.principal = "bot:1"
	h.srv.Now = func() time.Time { return h.clock }
	h.srv.Friction = NewFriction(h.ends, h.metrics)
	h.backend.wait = func(context.Context, int64, time.Duration) (*view.WaitResult, error) {
		if h.during != nil {
			h.during()
		}
		readAt := h.readAt
		if readAt.IsZero() {
			readAt = h.clock
		}
		p := h.backend.pipelines[0]
		end, ended := h.ends[p.ID]
		if !ended || readAt.Before(end) {
			p.Status, p.FinishedAt, p.FailedSteps, p.StepsFailed = "running", "", nil, 0
			return &view.WaitResult{Reason: view.WaitTimeout, Until: "finished", Pipeline: p, ReadAt: readAt}, nil
		}
		p.FinishedAt = end.Format(time.RFC3339)
		return &view.WaitResult{Done: true, Met: true, Reason: events.ReasonPipelineFinished, Until: "finished", Pipeline: p, ReadAt: readAt}, nil
	}
	return h
}

func (h *frictionHarness) wait() string {
	h.t.Helper()
	return h.ok("ci_wait", map[string]any{"pipeline": 48213})
}

func (h *frictionHarness) lag() (uint64, float64) { return sli.Totals(h.metrics.VerdictLag) }

func (h *frictionHarness) noVerdict() float64 { return testutil.ToFloat64(h.metrics.WaitNoVerdict) }

func (h *frictionHarness) missed() float64 { return testutil.ToFloat64(h.metrics.MissedEnd) }

// The time from the end to the answer of a call that waited for it, in one
// long poll.
func TestFrictionVerdictLag(t *testing.T) {
	h := newFrictionHarness(t)
	h.during = func() {
		h.ends[48213] = h.clock.Add(20 * time.Second)
		h.clock = h.clock.Add(20*time.Second + 300*time.Millisecond)
	}
	require.True(t, strings.HasPrefix(h.wait(), "END "))
	count, sum := h.lag()
	assert.Equal(t, uint64(1), count)
	assert.InDelta(t, .3, sum, 1e-9, "the answer written 300ms after the end")

	// asked again after the end, and by ci_status: not waited for
	h.during = nil
	h.clock = h.clock.Add(time.Hour)
	require.True(t, strings.HasPrefix(h.wait(), "END "))
	h.ok("ci_status", map[string]any{"pipeline": 48213})
	count, _ = h.lag()
	assert.Equal(t, uint64(1), count)
}

// The time an agent leaves between its calls is not the server's: a WAIT,
// the end, 4 minutes, then the final answer tells no time.
func TestFrictionVerdictLagNotThinkTime(t *testing.T) {
	h := newFrictionHarness(t)
	require.True(t, strings.HasPrefix(h.wait(), "WAIT "))
	h.ends[48213] = h.clock.Add(10 * time.Second)
	h.clock = h.clock.Add(10*time.Second + 4*time.Minute)
	require.True(t, strings.HasPrefix(h.wait(), "END "))
	count, _ := h.lag()
	assert.Zero(t, count)
}

// A call that started within StartTolerance after the end tells the time
// to it; one that started that long after does not.
func TestFrictionVerdictLagTolerance(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		count uint64
	}{{StartTolerance - time.Millisecond, 1}, {StartTolerance, 0}} {
		h := newFrictionHarness(t)
		h.ends[48213] = h.clock.Add(-tc.after)
		h.wait()
		count, _ := h.lag()
		assert.Equal(t, tc.count, count, "started %s after the end", tc.after)
	}
}

// Of a commit, the time from the last of its pipelines ending; none when
// the end of one of them is not known.
func TestFrictionVerdictLagOfCommit(t *testing.T) {
	const sha = "5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e"
	h := newFrictionHarness(t)
	h.defaults = Defaults{Repo: "lagrunge/stratim"}
	ids := []int64{48301, 48302}
	h.backend.waitCommit = func(_ context.Context, commit string, _ []view.PipelineView, until events.Until, _ time.Duration) (*view.CommitWaitResult, error) {
		h.ends[48301] = h.clock.Add(10 * time.Second)
		h.ends[48302] = h.clock.Add(30 * time.Second)
		h.clock = h.clock.Add(32 * time.Second)
		r := &view.CommitWaitResult{Until: until.String(), Repo: "LaGrunge/Stratim", Commit: commit}
		for _, id := range ids {
			p := view.PipelineView{ID: id, RepoID: 3, Repo: "lagrunge/stratim", Commit: commit, Status: "success", FinishedAt: rfc(0)}
			r.Pipelines = append(r.Pipelines, view.WaitResult{Done: true, Met: true, Reason: events.ReasonPipelineFinished, Pipeline: p, ReadAt: h.clock})
		}
		r.Decide(until)
		return r, nil
	}
	require.True(t, strings.HasPrefix(h.ok("ci_wait", map[string]any{"commit": sha}), "END success"))
	count, sum := h.lag()
	assert.Equal(t, uint64(1), count)
	assert.InDelta(t, 2, sum, 1e-9, "from the last end")

	// one ended before the server knew of it: no time
	ids = append(ids, 48299)
	require.True(t, strings.HasPrefix(h.ok("ci_wait", map[string]any{"commit": sha}), "END success"))
	count, _ = h.lag()
	assert.Equal(t, uint64(1), count, "the end of 48299 is not known")
}

// A chain of waits answered WAIT for 10 minutes since its first call counts
// once; each caller, pipeline and condition is a chain of its own, a chain
// left idle starts anew, and calls of no caller make none.
func TestFrictionWaitNoVerdict(t *testing.T) {
	h := newFrictionHarness(t)
	for range 9 {
		h.wait()
		h.clock = h.clock.Add(time.Minute)
	}
	h.wait() // 9m after the first
	assert.Zero(t, h.noVerdict())
	h.clock = h.clock.Add(time.Minute)
	h.wait()
	assert.InDelta(t, 1, h.noVerdict(), 0, "10m without a verdict")
	h.clock = h.clock.Add(time.Minute)
	h.wait()
	assert.InDelta(t, 1, h.noVerdict(), 0, "counted once")

	// another condition is another chain
	h.ok("ci_wait", map[string]any{"pipeline": 48213, "until": "failed"})
	assert.InDelta(t, 1, h.noVerdict(), 0)

	// idle for longer than a chain is kept: a new one
	h.clock = h.clock.Add(waitChainIdle + time.Second)
	h.wait()
	h.clock = h.clock.Add(9 * time.Minute)
	h.wait()
	assert.InDelta(t, 1, h.noVerdict(), 0)

	// a final answer ends the chain
	h.ends[48213] = h.clock
	h.clock = h.clock.Add(2 * time.Minute)
	require.True(t, strings.HasPrefix(h.wait(), "END "))
	assert.Empty(t, h.srv.Friction.chains.chains)
	assert.Empty(t, h.srv.Friction.chains.perCaller)
}

// Two callers waiting for the same pipeline are two chains, each counted.
func TestFrictionWaitNoVerdictPerCaller(t *testing.T) {
	h := newFrictionHarness(t)
	for range 11 {
		for _, principal := range []string{"bot:1", "user:2", ""} {
			h.principal = principal
			h.wait()
		}
		h.clock = h.clock.Add(time.Minute)
	}
	assert.InDelta(t, 2, h.noVerdict(), 0, "of no caller: no chain")
}

// The chain of a commit is the same whatever the case its repo and sha are
// given in.
func TestFrictionWaitNoVerdictOfCommit(t *testing.T) {
	const sha = "5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e"
	h := newFrictionHarness(t)
	h.backend.waitCommit = func(_ context.Context, commit string, _ []view.PipelineView, until events.Until, _ time.Duration) (*view.CommitWaitResult, error) {
		return &view.CommitWaitResult{Reason: view.WaitTimeout, Until: until.String(), Repo: "LaGrunge/Stratim", Commit: commit}, nil
	}
	for i := range 11 {
		repo, commit := "lagrunge/stratim", sha
		if i%2 == 1 {
			repo, commit = "LaGrunge/Stratim", strings.ToUpper(sha)
		}
		require.True(t, strings.HasPrefix(h.ok("ci_wait", map[string]any{"commit": commit, "repo": repo}), "WAIT "))
		h.clock = h.clock.Add(time.Minute)
	}
	assert.InDelta(t, 1, h.noVerdict(), 0, "one chain, counted once")
	assert.Len(t, h.srv.Friction.chains.chains, 1)
}

func TestWaitChainsPerCaller(t *testing.T) {
	var c waitChains
	// each calls again at once, and is answered 50s later
	call := func(principal string, at time.Duration) bool {
		start := now.Add(at)
		return c.waited(principal, "pipeline:1|finished", start, start.Add(50*time.Second))
	}
	for at := time.Duration(0); at < 9*time.Minute; at += time.Minute {
		assert.False(t, call("bot:1", at))
		assert.False(t, call("bot:2", at+5*time.Minute))
	}
	assert.True(t, call("bot:1", 9*time.Minute+10*time.Second))
	assert.False(t, call("bot:2", 14*time.Minute), "9m50s of its own")

	// a single call longer than 10m counts of itself
	assert.True(t, c.waited("bot:3", "pipeline:1|finished", now, now.Add(25*time.Minute)))
}

// The chains kept are bounded, of all callers and of each: beyond the
// bound a chain is told by its call; the idle ones are dropped once a
// minute, or once a second when there are too many.
func TestWaitChainsBounded(t *testing.T) {
	var c waitChains
	for i := range maxCallerChains + 1 {
		c.waited("bot:greedy", fmt.Sprintf("pipeline:%d|finished", i), now, now)
	}
	assert.Equal(t, maxCallerChains, c.perCaller["bot:greedy"], "one caller takes its share at most")
	for i := len(c.chains); i < maxWaitChains; i++ {
		c.waited(fmt.Sprintf("bot:%d", i), "pipeline:1|finished", now, now)
	}
	require.Len(t, c.chains, maxWaitChains)
	assert.False(t, c.waited("bot:new", "x", now, now.Add(time.Second)), "not kept")
	assert.Len(t, c.chains, maxWaitChains)
	assert.True(t, c.waited("bot:long", "x", now.Add(time.Second-NoVerdictAfter), now.Add(time.Second)), "told by its call alone")

	// full: swept at most once a second
	c.swept = now.Add(waitChainIdle + time.Minute)
	later := c.swept.Add(minSweep - time.Millisecond)
	c.waited("bot:late", "x", later, later)
	assert.Len(t, c.chains, maxWaitChains, "swept less than a second ago")
	later = c.swept.Add(minSweep)
	c.waited("bot:late", "x", later, later)
	assert.Len(t, c.chains, 1, "the idle ones dropped")
	assert.Equal(t, map[string]int{"bot:late": 1}, c.perCaller)

	c.end("bot:none", "x")
	c.end("bot:late", "x")
	assert.Empty(t, c.chains)
	assert.Empty(t, c.perCaller)
}

// A WAIT about a pipeline whose end was published MissedEndMargin or more
// before the wait read it counts as a missed end; one published later, of
// no known end, or of a server that stops, does not.
func TestFrictionMissedEnd(t *testing.T) {
	h := newFrictionHarness(t)
	// the fake reads the pipeline as running whatever its end
	h.backend.wait = func(context.Context, int64, time.Duration) (*view.WaitResult, error) {
		p := h.backend.pipelines[0]
		p.Status, p.FinishedAt = "running", ""
		return &view.WaitResult{Reason: view.WaitTimeout, Until: "finished", Pipeline: p, ReadAt: h.clock}, nil
	}
	h.wait()
	assert.Zero(t, h.missed(), "no end known")
	h.ends[48213] = h.clock.Add(-MissedEndMargin + time.Nanosecond)
	h.wait()
	assert.Zero(t, h.missed(), "published within the margin before the read")
	h.ends[48213] = h.clock.Add(-MissedEndMargin)
	h.wait()
	assert.InDelta(t, 1, h.missed(), 0, "published the margin before the read")

	// a read of no known time, as of a wait that read nothing: not told
	h.backend.wait = func(context.Context, int64, time.Duration) (*view.WaitResult, error) {
		p := h.backend.pipelines[0]
		p.Status, p.FinishedAt = "running", ""
		return &view.WaitResult{Reason: view.WaitTimeout, Until: "finished", Pipeline: p}, nil
	}
	h.ends[48213] = h.clock.Add(-time.Hour)
	require.True(t, strings.HasPrefix(h.wait(), "WAIT "))
	assert.InDelta(t, 1, h.missed(), 0, "no time of the read: not counted")

	h.backend.wait = func(context.Context, int64, time.Duration) (*view.WaitResult, error) {
		p := h.backend.pipelines[0]
		p.Status, p.FinishedAt = "running", ""
		return &view.WaitResult{Reason: view.WaitStopping, Until: "finished", Pipeline: p, ReadAt: h.clock}, nil
	}
	require.True(t, strings.HasPrefix(h.wait(), "WAIT the server is restarting"))
	assert.InDelta(t, 1, h.missed(), 0, "the server stops: from an older read")
}

// Each call of a tool counts by its result, and the size of its answer; a
// client that went away is not an error of the tool, and a call refused
// before a tool ran counts as of the tool unknown.
func TestFrictionToolCalls(t *testing.T) {
	h := newFrictionHarness(t)
	calls := func(tool, result string) float64 {
		return testutil.ToFloat64(h.metrics.ToolCalls.WithLabelValues(tool, result))
	}
	text := h.ok("ci_explain", map[string]any{"step": 9912})
	_, isError := h.call("ci_explain", map[string]any{"step": 1})
	require.True(t, isError)
	_, isError = h.call("ci_wait", make(map[string]any))
	require.True(t, isError)
	h.backend.wait = func(ctx context.Context, _ int64, _ time.Duration) (*view.WaitResult, error) {
		return nil, context.Canceled
	}
	canceled, isError := h.call("ci_wait", map[string]any{"pipeline": 48213})
	require.True(t, isError)
	assert.Equal(t, "canceled", canceled)
	for _, params := range []string{`{"name":"ci_nothing"}`, `{"arguments":{}}`} {
		a := h.answer(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + params + `}`)
		require.NotNil(t, a.Error, "refused: a JSON-RPC error")
	}

	assert.InDelta(t, 1, calls("ci_explain", ResultOK), 0)
	assert.InDelta(t, 1, calls("ci_explain", "not_found"), 0)
	assert.InDelta(t, 1, calls("ci_wait", "invalid_request"), 0)
	assert.InDelta(t, 1, calls("ci_wait", ResultCanceled), 0)
	assert.InDelta(t, 2, calls(ToolUnknown, "invalid_request"), 0)
	assert.Equal(t, 5, testutil.CollectAndCount(h.metrics.ToolCalls), "no other series")
	count, sum := sli.Totals(h.metrics.AnswerBytes.WithLabelValues("ci_explain"))
	assert.Equal(t, uint64(2), count)
	assert.Greater(t, sum, float64(len(text)))
	assert.Equal(t, 2, testutil.CollectAndCount(h.metrics.AnswerBytes), "none of the tool unknown")
}

// The counters a report tells are those of the metrics, by their names;
// the errors are those but of a client that went away.
func TestCounters(t *testing.T) {
	desc := regexp.MustCompile(`fqName: "([^"]+)"`)
	for _, c := range Counters() {
		described := make(chan *prometheus.Desc, 1)
		c.Source.Describe(described)
		assert.Equal(t, c.Metric, desc.FindStringSubmatch((<-described).String())[1], c.Name)
	}
	errs := Counters()[3]
	require.Equal(t, CounterToolErrors, errs.Name)
	for result, isError := range map[string]bool{ResultOK: false, ResultCanceled: false, "not_found": true, "internal": true} {
		assert.Equal(t, isError, errs.Match(map[string]string{"result": result}), result)
	}
	assert.Contains(t, Counters()[0].Description, "10m")
}

func TestErrorCode(t *testing.T) {
	assert.Equal(t, "not_found", errorCode(view.ErrNotFound))
	assert.Equal(t, "missing_scope", errorCode(&view.Error{Kind: view.MissingScope}))
	assert.Equal(t, "internal", errorCode(&view.Error{Kind: "made_up"}), "a bounded set")
	assert.Equal(t, "internal: made up", ErrorText(&view.Error{Kind: "made_up", Msg: "made up"}), "the text tells the same code")
	assert.Equal(t, "timeout", errorCode(context.DeadlineExceeded))
	assert.Equal(t, "canceled", errorCode(context.Canceled))
	assert.Equal(t, "internal", errorCode(fmt.Errorf("boom")))
}

// The objective of agents names its histogram, and its target is a bound
// of a bucket, so that the share within it is exact.
func TestObjectives(t *testing.T) {
	objectives := Objectives()
	require.Len(t, objectives, 1)
	o := objectives[0]
	described := make(chan *prometheus.Desc, 1)
	o.Source.Describe(described)
	assert.Contains(t, (<-described).String(), `fqName: "`+o.Metric+`"`)
	h, ok := o.Source.(prometheus.Histogram)
	require.True(t, ok)
	var m dto.Metric
	require.NoError(t, h.Write(&m))
	var bounds []float64
	for _, b := range m.GetHistogram().GetBucket() {
		bounds = append(bounds, b.GetUpperBound())
	}
	assert.Contains(t, bounds, o.Target.Seconds())
}

// Setup registers the metrics of agents, again too, and gives what a
// report of the server tells of them.
func TestSetup(t *testing.T) {
	r := prometheus.NewRegistry()
	f, counters, objectives, err := Setup(r, make(fakeEnds))
	require.NoError(t, err)
	assert.NotNil(t, f)
	assert.Len(t, counters, 4)
	assert.Len(t, objectives, 1)
	again, _, _, err := Setup(r, make(fakeEnds))
	require.NoError(t, err, "registered already: left as it is")
	assert.NotSame(t, f, again)
	families, err := r.Gather()
	require.NoError(t, err)
	names := make([]string, 0, len(families))
	for _, f := range families {
		names = append(names, f.GetName())
	}
	assert.Contains(t, names, "stratim_mcp_verdict_lag_seconds")
}
