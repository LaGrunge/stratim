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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
)

// The friction of agents is measured as the answers are written: how soon
// a wait tells an agent that waits the end, how often waits go on without
// a verdict, ends a wait missed, and the results and sizes of the answers.

const (
	// NoVerdictAfter is how long a chain of waits may be answered WAIT
	// before it counts as one without a verdict.
	NoVerdictAfter = 10 * time.Minute

	// ResultOK is the result of a call that succeeded; ResultCanceled of
	// one whose client went away, not an error of the tool.
	ResultOK       = "ok"
	ResultCanceled = "canceled"
	// ToolUnknown is the tool of a call refused before a tool ran: one not
	// offered, or whose params do not parse.
	ToolUnknown = "unknown"

	// The names of the counters of agents in a report.
	CounterWaitNoVerdict = "agent_wait_no_verdict"
	CounterMissedEnd     = "agent_missed_end"
	CounterToolCalls     = "agent_tool_calls"
	CounterToolErrors    = "agent_tool_errors"

	// MissedEndMargin: a pipeline that ended at least this long before the
	// read a WAIT answer tells of started was missed.
	MissedEndMargin = 100 * time.Millisecond
	// StartTolerance: a final answer of a call that started less than this
	// after the end tells the time to it.
	StartTolerance = 100 * time.Millisecond

	// At most maxWaitChains chains of waits are kept, maxCallerChains of
	// one caller; a chain ends when its caller has not called again within
	// waitChainIdle of an answer.
	maxWaitChains   = 4096
	maxCallerChains = 256
	waitChainIdle   = 5 * time.Minute
	// The idle chains are dropped once a waitChainSweep, sooner but at most
	// once a minSweep when there are too many.
	waitChainSweep = time.Minute
	minSweep       = time.Second
)

// The metrics of agents of the server, registered by Setup.
var (
	// The time the server takes to tell an agent that waits that a
	// pipeline ended: from the end (see EndTimes) of the pipeline, of
	// a commit the last of its pipelines, to the final answer of a ci_wait
	// call that started before it, written; both on the server's clock.
	verdictLag = sli.NewHistogram("mcp_verdict_lag_seconds",
		"Time from a pipeline's end, on the server's clock, to the final answer of a ci_wait call that started before it.",
		[]float64{.05, .1, .25, .5, 1, 2, 3, 5, 10, 30, 60, 300})
	waitNoVerdict = sli.NewCounter("mcp_wait_no_verdict_total",
		"Chains of ci_wait calls of one caller still answered WAIT "+verdict.Duration(NoVerdictAfter)+" after their first call, each counted once.")
	missedEnd = sli.NewCounter("mcp_missed_end_total",
		"Answers WAIT of ci_wait about a pipeline that had ended "+MissedEndMargin.String()+
			" or more before the wait read it, on the server's clock.")
	toolCalls = sli.NewCounterVec("mcp_tool_calls_total",
		"Calls of the tools of MCP, by tool and result: ok, or the code of the error; tool unknown for one refused before it ran.",
		"tool", "result")
	answerBytes = sli.NewHistogramVec("mcp_tool_answer_bytes",
		"Bytes of the text of the answers of the tools of MCP, by tool.",
		[]float64{256, 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536},
		"tool")
)

// Setup registers the metrics of agents with r, and returns the Friction
// that measures them with the ends told, and the counters and objectives
// a report of the server tells of them.
func Setup(r prometheus.Registerer, ends EndTimes) (*Friction, []sli.Counter, []sli.Objective, error) {
	if err := sli.RegisterAll(r, verdictLag, waitNoVerdict, missedEnd, toolCalls, answerBytes); err != nil {
		return nil, nil, nil, err
	}
	return NewFriction(ends, DefaultFrictionMetrics()), Counters(), Objectives(), nil
}

// Objectives are the objectives of agents: the time to tell one that waits
// that its pipeline ended.
func Objectives() []sli.Objective {
	return []sli.Objective{{
		Name: "agent_learned", Description: "agent waiting told its pipeline ended",
		Metric: "stratim_mcp_verdict_lag_seconds", Quantile: agentLearnedQuantile, Target: agentLearnedTarget,
		Source: verdictLag,
	}}
}

// agent_learned: 95% within agentLearnedTarget, a bound of a bucket of
// verdictLag.
const (
	agentLearnedQuantile = .95
	agentLearnedTarget   = 5 * time.Second
)

// Counters are the counters of agents a report of the objectives tells.
func Counters() []sli.Counter {
	return []sli.Counter{
		{
			Name: CounterWaitNoVerdict, Description: "ci_wait still answered WAIT " + verdict.Duration(NoVerdictAfter) + " after its first call",
			Metric: "stratim_mcp_wait_no_verdict_total", Source: waitNoVerdict,
		},
		{
			Name: CounterMissedEnd, Description: "ci_wait answered WAIT about a pipeline that had ended; should be 0",
			Metric: "stratim_mcp_missed_end_total", Source: missedEnd,
		},
		{
			Name: CounterToolCalls, Description: "calls of the tools of MCP",
			Metric: "stratim_mcp_tool_calls_total", Source: toolCalls,
		},
		{
			Name: CounterToolErrors, Description: "calls of the tools of MCP that answered an error, not those whose client went away",
			Metric: "stratim_mcp_tool_calls_total", Selector: `result!~"ok|canceled"`, Source: toolCalls,
			Match: func(l map[string]string) bool { return l["result"] != ResultOK && l["result"] != ResultCanceled },
		},
	}
}

// Answer is a call of a tool as it is answered.
type Answer struct {
	Tool      string
	Principal string
	// Result is ResultOK, or the code of the error.
	Result string
	// Bytes are those of the text of the answer.
	Bytes int
	// Started is when the call started, Written when its answer is written.
	Started, Written time.Time
	// wait is what an answer of ci_wait that succeeded told; nil of others
	wait *waitAnswer
}

// EndTimes tell when a pipeline ended, on the server's clock: when the
// server wrote its end, or published it; false if they do not know.
type EndTimes interface {
	Ended(pipelineID int64) (time.Time, bool)
}

// FrictionMetrics are what Friction observes.
type FrictionMetrics struct {
	VerdictLag    prometheus.Observer
	WaitNoVerdict prometheus.Counter
	MissedEnd     prometheus.Counter
	ToolCalls     *prometheus.CounterVec
	AnswerBytes   *prometheus.HistogramVec
}

// DefaultFrictionMetrics are the metrics of the server.
func DefaultFrictionMetrics() FrictionMetrics {
	return FrictionMetrics{
		VerdictLag: verdictLag, WaitNoVerdict: waitNoVerdict, MissedEnd: missedEnd,
		ToolCalls: toolCalls, AnswerBytes: answerBytes,
	}
}

// Friction measures the calls of the tools as they are answered.
type Friction struct {
	ends    EndTimes
	metrics FrictionMetrics
	chains  waitChains
}

// NewFriction measures the calls into the metrics, the ends of pipelines
// told by ends; nil ends tells none.
func NewFriction(ends EndTimes, metrics FrictionMetrics) *Friction {
	return &Friction{ends: ends, metrics: metrics}
}

// Answered counts a call by its result, the size of its answer, and of
// ci_wait what the answer tells of the waits of agents.
func (f *Friction) Answered(a Answer) {
	f.metrics.ToolCalls.WithLabelValues(a.Tool, a.Result).Inc()
	if a.Tool == ToolUnknown {
		return
	}
	f.metrics.AnswerBytes.WithLabelValues(a.Tool).Observe(float64(a.Bytes))
	if a.wait != nil {
		f.observeWait(a)
	}
}

// waitAnswer is what an answer of ci_wait told.
type waitAnswer struct {
	// target is what is waited for: pipeline:<id> or commit:<repo>@<sha>
	target string
	until  string
	// line is the verdict
	line string
	// stopping: the server stops, the answer is from what it read last
	stopping bool
	// pipelines are those the answer tells
	pipelines []toldPipeline
}

// toldPipeline is a pipeline as an answer tells it.
type toldPipeline struct {
	id    int64
	ended bool
	// readAt is when the read it is told from started
	readAt time.Time
}

// pipelineAnswer is what an answer about one pipeline told.
func pipelineAnswer(id int64, until, line string, r *view.WaitResult, stopping bool) *waitAnswer {
	w := &waitAnswer{target: "pipeline:" + strconv.FormatInt(id, 10), until: until, line: line, stopping: stopping}
	if r != nil {
		w.pipelines = []toldPipeline{told(r)}
	}
	return w
}

// commitAnswer is what an answer about the pipelines of a commit of a repo,
// by its full name, told.
func commitAnswer(repo, commit, until, line string, r *view.CommitWaitResult, stopping bool) *waitAnswer {
	w := &waitAnswer{
		target: "commit:" + strings.ToLower(repo) + "@" + strings.ToLower(commit),
		until:  until, line: line, stopping: stopping,
	}
	if r != nil {
		for i := range r.Pipelines {
			w.pipelines = append(w.pipelines, told(&r.Pipelines[i]))
		}
	}
	return w
}

func told(r *view.WaitResult) toldPipeline {
	return toldPipeline{id: r.Pipeline.ID, ended: verdict.Ended(r.Pipeline.Status), readAt: r.ReadAt}
}

// observeWait measures an answer of ci_wait: of a final one about pipelines
// that all ended, the time from the end of the last to the answer, if the
// call started before it; of WAIT, whether its chain goes on without a
// verdict for too long, and whether it tells of a pipeline that had ended
// before the wait read it.
func (f *Friction) observeWait(a Answer) {
	w := a.wait
	key := w.target + "|" + w.until
	switch {
	case verdict.Final(w.line):
		if a.Principal != "" {
			f.chains.end(a.Principal, key)
		}
		if end, ok := f.lastEnd(w.pipelines); ok && a.Started.Before(end.Add(StartTolerance)) {
			sli.Since(f.metrics.VerdictLag, end, a.Written)
		}
	case verdict.IsWait(w.line):
		if a.Principal != "" && f.chains.waited(a.Principal, key, a.Started, a.Written) {
			f.metrics.WaitNoVerdict.Inc()
		}
		if !w.stopping && f.missed(w.pipelines) {
			f.metrics.MissedEnd.Inc()
		}
	}
}

// lastEnd is when the last of the pipelines ended, if every one did and
// the end of each is known.
func (f *Friction) lastEnd(pipelines []toldPipeline) (time.Time, bool) {
	if f.ends == nil || len(pipelines) == 0 {
		return time.Time{}, false
	}
	var last time.Time
	for _, p := range pipelines {
		if !p.ended {
			return time.Time{}, false
		}
		at, ok := f.ends.Ended(p.id)
		if !ok {
			return time.Time{}, false
		}
		if at.After(last) {
			last = at
		}
	}
	return last, true
}

// missed tells whether a pipeline told not ended had ended MissedEndMargin
// or more before the read it is told from started: the store had its end
// by then.
func (f *Friction) missed(pipelines []toldPipeline) bool {
	if f.ends == nil {
		return false
	}
	for _, p := range pipelines {
		if p.ended || p.readAt.IsZero() {
			continue
		}
		if at, ok := f.ends.Ended(p.id); ok && !p.readAt.Before(at.Add(MissedEndMargin)) {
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
	chains map[chainKey]*waitChain
	// perCaller counts the chains of each caller
	perCaller map[string]int
	swept     time.Time
}

type chainKey struct{ principal, key string }

type waitChain struct {
	// first is when its first call started, last when its last answer was
	// written
	first, last time.Time
	// counted: it counted as one without a verdict
	counted bool
}

// waited keeps a WAIT answer written at now of a call of a caller's chain
// started at start; it tells whether the chain went on without a verdict
// for NoVerdictAfter, once of a chain. A chain not kept, as there are too
// many, is told by the call alone.
func (c *waitChains) waited(principal, key string, start, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweep(now)
	k := chainKey{principal, key}
	ch := c.chains[k]
	if ch == nil || start.Sub(ch.last) > waitChainIdle {
		if ch == nil && (len(c.chains) >= maxWaitChains || c.perCaller[principal] >= maxCallerChains) {
			return now.Sub(start) >= NoVerdictAfter
		}
		if ch == nil {
			c.perCaller[principal]++
		}
		ch = &waitChain{first: start}
		c.chains[k] = ch
	}
	ch.last = now
	if ch.counted || now.Sub(ch.first) < NoVerdictAfter {
		return false
	}
	ch.counted = true
	return true
}

// end ends a caller's chain with a final answer.
func (c *waitChains) end(principal, key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop(chainKey{principal, key})
}

func (c *waitChains) drop(k chainKey) {
	if _, ok := c.chains[k]; !ok {
		return
	}
	delete(c.chains, k)
	if c.perCaller[k.principal]--; c.perCaller[k.principal] <= 0 {
		delete(c.perCaller, k.principal)
	}
}

// sweep drops the idle chains once a waitChainSweep, or once a minSweep
// while there are too many.
func (c *waitChains) sweep(now time.Time) {
	if c.chains == nil {
		c.chains = make(map[chainKey]*waitChain)
		c.perCaller = make(map[string]int)
	}
	since := now.Sub(c.swept)
	if since < minSweep || since < waitChainSweep && len(c.chains) < maxWaitChains {
		return
	}
	c.swept = now
	for k, ch := range c.chains {
		if now.Sub(ch.last) > waitChainIdle {
			c.drop(k)
		}
	}
}
