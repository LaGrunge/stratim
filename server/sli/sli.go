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

// Package sli measures how fast the server does what its users wait for:
// a webhook answered and made into a pipeline, a workflow waiting in the
// queue, an agent booting, an event reaching a subscriber, a status
// reaching the forge, a log line reaching the server, and the time of its
// HTTP requests, RPCs and queries; and how agents fare with the tools of
// MCP: how soon a wait tells them a pipeline ended, how often it does not,
// and the errors and sizes of the answers.
//
// The histograms and counters are made when the package loads, so code anywhere can
// observe them; Register exposes them in /metrics. A Tracker reads them to
// tell how each objective of the server fared in the last hour.
package sli

import (
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

const namespace = "stratim"

// Label values of QueueWait: why a workflow waited.
const (
	// ReasonDeps: workflows of its pipeline it depends on had not ended.
	ReasonDeps = "deps"
	// ReasonConcurrency: its concurrency group was full.
	ReasonConcurrency = "concurrency"
	// ReasonAgent: no agent free to take it asked for work.
	ReasonAgent = "agent"
	// ReasonPaused: the queue was paused.
	ReasonPaused = "paused"
)

// Label values of PipelineStart: whether the agent that took the first
// workflow was there before the pipeline, or was started for it.
const (
	AgentWarm = "warm"
	AgentCold = "cold"
)

var (
	// WebhookAck is the time from a webhook arriving to its answer.
	WebhookAck = newHistogram("webhook_ack_seconds",
		"Time from a webhook arriving to its answer.",
		[]float64{.005, .01, .025, .05, .1, .2, .5, 1, 2.5, 5})

	// WebhookToPipeline is the time from a webhook arriving to its pipeline
	// made and queued.
	WebhookToPipeline = newHistogram("webhook_to_pipeline_seconds",
		"Time from a webhook arriving to its pipeline made and queued.",
		[]float64{.05, .1, .25, .5, 1, 1.5, 2.5, 5, 10, 30, 60})

	// PipelineStart is the time from a pipeline made, or approved if it
	// waited for that, to its first workflow started on an agent, by whether
	// that agent was warm or cold. It counts from the second the pipeline
	// was made in.
	PipelineStart = newHistogramVec("pipeline_start_seconds",
		"Time from a pipeline made, or approved, to its first workflow started on an agent; from the second it was made in.",
		[]float64{1, 2.5, 5, 10, 20, 30, 60, 90, 120, 180, 300, 600},
		"agent")

	// QueueWait is how long a workflow waited in the queue before an agent
	// took it, by why it waited; a workflow observes each reason it had.
	QueueWait = newHistogramVec("queue_wait_seconds",
		"Time a workflow waited in the queue before an agent took it, by reason.",
		[]float64{.1, .5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800, 3600},
		"reason")

	// AgentBoot is the time from an agent made (by the autoscaler, say) to
	// it registering with the server the first time.
	AgentBoot = newHistogram("agent_boot_seconds",
		"Time from an agent made to it registering with the server the first time.",
		[]float64{5, 10, 20, 30, 45, 60, 90, 120, 180, 300, 600})

	// StateToEvent is the time from a pipeline's state stored to its event
	// written to a subscriber of events or wait.
	StateToEvent = newHistogram("state_to_event_seconds",
		"Time from a pipeline state change to its event written to a subscriber.",
		[]float64{.005, .01, .025, .05, .1, .2, .5, 1, 2.5, 5})

	// EventToForgeStatus is the time from a workflow's state change to the
	// forge taking its status.
	EventToForgeStatus = newHistogram("event_to_forge_status_seconds",
		"Time from a workflow state change to the forge taking its status.",
		[]float64{.1, .25, .5, 1, 2, 3, 5, 10, 30, 60, 300})

	// LogLag is the time from an agent taking a log line to the server
	// storing it: to its request sent on the agent's clock, from its
	// request received on the server's, so the clocks need not agree; the
	// request's way over the network is left out.
	LogLag = newHistogram("log_lag_seconds",
		"Time from an agent taking a log line to the server storing it, the request's way over the network left out.",
		[]float64{.05, .1, .25, .5, 1, 2, 3, 5, 10, 30, 60})

	// HTTP is the time of the server's HTTP requests, by method, route and
	// status class; streams and long polls are left out.
	HTTP = newHistogramVec("http_request_duration_seconds",
		"Time of HTTP requests, by method, route and status class; streams and long polls left out.",
		[]float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
		"method", "route", "code")

	// RPC is the time of the agents' RPCs, by method and code; the long
	// polls are left out.
	RPC = newHistogramVec("rpc_duration_seconds",
		"Time of agent RPCs, by method and code; long polls left out.",
		[]float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
		"method", "code")

	// DB is the time of the queries to the store, by kind: from asking for
	// a connection to the result, or to the first rows of a read.
	DB = newHistogramVec("db_query_duration_seconds",
		"Time of queries to the store, by kind of statement: from asking for a connection to the result, or the first rows of a read.",
		[]float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5},
		"op")

	// MCPVerdictLag is the time from a pipeline ending to the agent that was
	// waiting for it told so: from the second the pipeline, or the last of
	// the pipelines of a commit, finished in to the final answer of ci_wait
	// written. Only waits asked before the end count.
	MCPVerdictLag = newHistogram("mcp_verdict_lag_seconds",
		"Time from a pipeline ending, from the second it finished in, to the final answer of a ci_wait asked before the end.",
		[]float64{.25, .5, 1, 2, 3, 5, 10, 30, 60, 120, 300, 900})

	// MCPWaitNoVerdict counts the waits of ci_wait still answered WAIT
	// NoVerdictAfter after their first call: the same caller, the same
	// pipeline or commit and condition, called again and again.
	MCPWaitNoVerdict = newCounter("mcp_wait_no_verdict_total",
		"Waits of ci_wait still answered WAIT 10 minutes after their first call, each counted once.")

	// MCPMissedEnd counts the answers WAIT of ci_wait about a pipeline that
	// had ended over a second before the answer was written: an end the
	// wait missed. It should stay 0.
	MCPMissedEnd = newCounter("mcp_missed_end_total",
		"Answers WAIT of ci_wait about a pipeline that had ended over a second before.")

	// MCPToolCalls counts the calls of the tools of MCP, by tool and result:
	// ok, or the code of the tool's error.
	MCPToolCalls = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "mcp_tool_calls_total",
		Help:      "Calls of the tools of MCP, by tool and result: ok, or the code of the error.",
	}, []string{"tool", "result"})

	// MCPAnswerBytes is the size of the answers of the tools of MCP, their
	// text, by tool.
	MCPAnswerBytes = newHistogramVec("mcp_tool_answer_bytes",
		"Bytes of the text of the answers of the tools of MCP, by tool.",
		[]float64{256, 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536},
		"tool")
)

// NoVerdictAfter is how long a wait may be answered WAIT before it counts
// in MCPWaitNoVerdict.
const NoVerdictAfter = 10 * time.Minute

// ResultOK is the result label of MCPToolCalls of a call that succeeded.
const ResultOK = "ok"

// collectors are the histograms a pipeline's run observes, in the order
// they are listed above.
var collectors = []prometheus.Collector{
	WebhookAck, WebhookToPipeline, PipelineStart, QueueWait, AgentBoot,
	StateToEvent, EventToForgeStatus, LogLag, HTTP, RPC, DB,
}

// agentCollectors are the metrics of the tools of MCP, which only the calls
// of agents observe.
var agentCollectors = []prometheus.Collector{
	MCPVerdictLag, MCPWaitNoVerdict, MCPMissedEnd, MCPToolCalls, MCPAnswerBytes,
}

// Register registers the histograms and counters with r. They can be
// registered with several registries; one that has them already is left as
// it is.
func Register(r prometheus.Registerer) error {
	var errs []error
	for _, c := range slices.Concat(collectors, agentCollectors) {
		if err := r.Register(c); err != nil {
			if are := (prometheus.AlreadyRegisteredError{}); errors.As(err, &are) {
				continue
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Since observes on h the time since start, as now tells; a time before
// start counts as none.
func Since(h prometheus.Observer, start, now time.Time) {
	h.Observe(max(now.Sub(start), 0).Seconds())
}

func newHistogram(name, help string, buckets []float64) prometheus.Histogram {
	return prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      name,
		Help:      help,
		Buckets:   buckets,
	})
}

func newCounter(name, help string) prometheus.Counter {
	return prometheus.NewCounter(prometheus.CounterOpts{Namespace: namespace, Name: name, Help: help})
}

func newHistogramVec(name, help string, buckets []float64, labels ...string) *prometheus.HistogramVec {
	return prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      name,
		Help:      help,
		Buckets:   buckets,
	}, labels)
}

// Totals tells how many observations a histogram has and their sum; zeros
// for anything else.
func Totals(o prometheus.Observer) (count uint64, sum float64) {
	m, ok := o.(prometheus.Metric)
	if !ok {
		return 0, 0
	}
	var d dto.Metric
	if m.Write(&d) != nil || d.GetHistogram() == nil {
		return 0, 0
	}
	return d.GetHistogram().GetSampleCount(), d.GetHistogram().GetSampleSum()
}

// fqNamePattern finds the name in a Desc's text: Desc has no getter of it.
var fqNamePattern = regexp.MustCompile(`fqName: "([^"]+)"`)

// Names are the names of the histograms a pipeline's run observes, as
// /metrics lists them.
func Names() []string {
	names := make([]string, 0, len(collectors))
	for _, c := range collectors {
		names = append(names, fqName(c))
	}
	return names
}

// fqName is the name of the one metric c describes.
func fqName(c prometheus.Collector) string {
	described := make(chan *prometheus.Desc, 1)
	c.Describe(described)
	if m := fqNamePattern.FindStringSubmatch((<-described).String()); m != nil {
		return m[1]
	}
	return ""
}
