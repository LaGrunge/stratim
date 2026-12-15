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

package sli

import (
	"context"
	"iter"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

const (
	// Window is how far back a report looks.
	Window = time.Hour
	// How often a tracker keeps the counts of its histograms: the window of
	// a report moves in such steps.
	snapshotEvery = time.Minute

	// The quantiles of the objectives.
	p95 = .95
	p99 = .99
)

// Statuses of an objective and of a report.
const (
	StatusOK     = "ok"
	StatusBreach = "breach"
	// StatusNoData: nothing was observed in the window.
	StatusNoData = "no_data"
)

// Objective is a target of the server: Quantile of the observations of an
// SLI within Target.
type Objective struct {
	Name        string
	Description string
	// Metric is the name of the histogram in /metrics, Selector the series
	// of it the objective covers, as a reader would select them; all if
	// empty.
	Metric   string
	Selector string
	Quantile float64
	Target   time.Duration

	source prometheus.Collector
	// match tells the series covered by their labels; all if nil.
	match func(labels map[string]string) bool
}

// DefaultObjectives are the server's objectives.
//
//nolint:mnd // the targets
func DefaultObjectives() []Objective {
	return []Objective{
		{
			Name: "webhook_ack", Description: "webhook answered",
			Metric: "stratim_webhook_ack_seconds", Quantile: p95, Target: 200 * time.Millisecond,
			source: WebhookAck,
		},
		{
			Name: "webhook_to_pipeline", Description: "webhook made into a pipeline",
			Metric: "stratim_webhook_to_pipeline_seconds", Quantile: p95, Target: 1500 * time.Millisecond,
			source: WebhookToPipeline,
		},
		{
			Name: "pipeline_start_warm", Description: "first workflow started on an agent that was there",
			Metric: "stratim_pipeline_start_seconds", Selector: `agent="warm"`, Quantile: p95, Target: 5 * time.Second,
			source: PipelineStart, match: labelIs("agent", AgentWarm),
		},
		{
			Name: "pipeline_start_cold", Description: "first workflow started on an agent started for it",
			Metric: "stratim_pipeline_start_seconds", Selector: `agent="cold"`, Quantile: p95, Target: 90 * time.Second,
			source: PipelineStart, match: labelIs("agent", AgentCold),
		},
		{
			Name: "state_to_event", Description: "state change written to a subscriber",
			Metric: "stratim_state_to_event_seconds", Quantile: p95, Target: 200 * time.Millisecond,
			source: StateToEvent,
		},
		{
			Name: "event_to_forge_status", Description: "workflow state taken by the forge",
			Metric: "stratim_event_to_forge_status_seconds", Quantile: p95, Target: 3 * time.Second,
			source: EventToForgeStatus,
		},
		{
			Name: "log_lag", Description: "log line from the agent stored",
			Metric: "stratim_log_lag_seconds", Quantile: p95, Target: time.Second,
			source: LogLag,
		},
		{
			Name: "log_lag_p99", Description: "log line from the agent stored, nearly all of them",
			Metric: "stratim_log_lag_seconds", Quantile: p99, Target: 3 * time.Second,
			source: LogLag,
		},
		{
			Name: "api_read", Description: "API v2 read answered",
			Metric: "stratim_http_request_duration_seconds", Selector: `method="GET",route=~".*/api/v2/.*"`,
			Quantile: p95, Target: 100 * time.Millisecond,
			source: HTTP, match: func(l map[string]string) bool {
				return l["method"] == "GET" && strings.Contains(l["route"], "/api/v2/")
			},
		},
		{
			Name: "agent_learned", Description: "agent waiting told a pipeline ended",
			Metric: "stratim_mcp_verdict_lag_seconds", Quantile: p95, Target: 5 * time.Second,
			source: MCPVerdictLag,
		},
	}
}

// Counter is a count the report tells over its window, beside the
// objectives: how often something an agent minds happened.
type Counter struct {
	Name        string
	Description string
	// Metric is the name of the counter in /metrics, Selector the series of
	// it counted, as a reader would select them; all if empty.
	Metric   string
	Selector string

	source prometheus.Collector
	// match tells the series counted by their labels; all if nil.
	match func(labels map[string]string) bool
}

// Names of the default counters, as a report tells them.
const (
	CounterWaitNoVerdict = "agent_wait_no_verdict"
	CounterMissedEnd     = "agent_missed_end"
	CounterToolCalls     = "agent_tool_calls"
	CounterToolErrors    = "agent_tool_errors"
)

// DefaultCounters are the counts the server reports, those of agents.
func DefaultCounters() []Counter {
	return []Counter{
		{
			Name: CounterWaitNoVerdict, Description: "ci_wait still answered WAIT 10m after its first call",
			Metric: "stratim_mcp_wait_no_verdict_total", source: MCPWaitNoVerdict,
		},
		{
			Name: CounterMissedEnd, Description: "ci_wait answered WAIT about a pipeline that had ended; should be 0",
			Metric: "stratim_mcp_missed_end_total", source: MCPMissedEnd,
		},
		{
			Name: CounterToolCalls, Description: "calls of the tools of MCP",
			Metric: "stratim_mcp_tool_calls_total", source: MCPToolCalls,
		},
		{
			Name: CounterToolErrors, Description: "calls of the tools of MCP that answered an error",
			Metric: "stratim_mcp_tool_calls_total", Selector: `result!="ok"`, source: MCPToolCalls,
			match: func(l map[string]string) bool { return l["result"] != ResultOK },
		},
	}
}

func labelIs(name, value string) func(map[string]string) bool {
	return func(l map[string]string) bool { return l[name] == value }
}

// Report tells how the objectives fared in the window.
type Report struct {
	// Status is StatusBreach if an objective is breached, else StatusOK.
	Status string `json:"status"`
	// WindowSeconds is how far back the report looks: from Window to a
	// minute more, as the counts are kept each minute; less while the server
	// has run less long.
	WindowSeconds float64           `json:"window_s"`
	Objectives    []ObjectiveReport `json:"objectives"`
	// Counters are counts of the same window, which do not make the status.
	Counters []CounterReport `json:"counters,omitempty"`
} //	@name	SLOReport

// CounterReport is how many times something was counted in the window.
type CounterReport struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Metric      string `json:"metric"`
	Selector    string `json:"selector,omitempty"`
	Count       uint64 `json:"count"`
} //	@name	SLOCounter

// Count is the count of the counter of the name in the report, 0 if it has
// none such.
func (r *Report) Count(name string) uint64 {
	for _, c := range r.Counters {
		if c.Name == name {
			return c.Count
		}
	}
	return 0
}

// ObjectiveReport tells how an objective fared in the window.
type ObjectiveReport struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Metric      string `json:"metric"`
	Selector    string `json:"selector,omitempty"`
	// Quantile is the share of the observations, a fraction from 0 to 1,
	// that has to be within the target.
	Quantile      float64 `json:"quantile"`
	TargetSeconds float64 `json:"target_s"`
	// Count is how many observations the window has.
	Count uint64 `json:"count"`
	// WithinTarget is the share of them within the target, a fraction from
	// 0 to 1; the objective
	// holds while it is at least the quantile. None without observations.
	WithinTarget *float64 `json:"within_target,omitempty"`
	// ValueSeconds is the quantile of the observations, estimated from the
	// buckets of the histogram; past its last bucket, the bound of that.
	ValueSeconds *float64 `json:"value_s,omitempty"`
	Status       string   `json:"status"`
} //	@name	SLOObjective

// Tracker keeps the counts of the objectives' histograms and of the
// counters over time, to tell how they fared in the last Window.
type Tracker struct {
	objectives []Objective
	counters   []Counter
	now        func() time.Time

	mu sync.Mutex
	// snaps are the counts kept, oldest first, one every snapshotEvery.
	snaps []snapshot
}

type snapshot struct {
	at      time.Time
	samples []sample
	// counts are the values of the counters, in their order
	counts []float64
}

// sample is the cumulative counts of the buckets of the series an
// objective covers, summed.
type sample struct {
	bounds []float64 // upper bounds, ascending, without +Inf
	counts []uint64  // observations within each bound
	count  uint64    // all observations
}

// NewTracker returns a tracker of the objectives and counters on the clock
// now (time.Now if nil); it keeps the counts of the moment as its first.
func NewTracker(objectives []Objective, counters []Counter, now func() time.Time) *Tracker {
	if now == nil {
		now = time.Now
	}
	t := &Tracker{objectives: objectives, counters: counters, now: now}
	t.Snapshot()
	return t
}

// Run keeps the counts every minute until ctx is done.
func (t *Tracker) Run(ctx context.Context) {
	tick := time.NewTicker(snapshotEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			t.Snapshot()
		}
	}
}

// Snapshot keeps the counts of the moment, dropping those older than the
// window needs.
func (t *Tracker) Snapshot() {
	s := snapshot{at: t.now(), samples: t.read(), counts: t.readCounts()}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.snaps = append(t.snaps, s)
	// the newest one at least Window old is the base of a report
	for len(t.snaps) > 1 && !t.snaps[1].at.After(s.at.Add(-Window)) {
		t.snaps = t.snaps[1:]
	}
}

// Report tells how the objectives fared since the newest counts kept at
// least Window ago, or since the oldest kept.
func (t *Tracker) Report() Report {
	now := t.now()
	current, counts := t.read(), t.readCounts()
	t.mu.Lock()
	base := t.snaps[0]
	for _, s := range t.snaps[1:] {
		if s.at.After(now.Add(-Window)) {
			break
		}
		base = s
	}
	t.mu.Unlock()

	r := Report{
		Status:        StatusOK,
		WindowSeconds: math.Round(max(now.Sub(base.at), 0).Seconds()),
	}
	for i, o := range t.objectives {
		or := report(o, current[i].minus(base.samples[i]))
		if or.Status == StatusBreach {
			r.Status = StatusBreach
		}
		r.Objectives = append(r.Objectives, or)
	}
	for i, c := range t.counters {
		r.Counters = append(r.Counters, CounterReport{
			Name: c.Name, Description: c.Description, Metric: c.Metric, Selector: c.Selector,
			Count: uint64(math.Round(max(counts[i]-base.counts[i], 0))),
		})
	}
	return r
}

func report(o Objective, s sample) ObjectiveReport {
	or := ObjectiveReport{
		Name:          o.Name,
		Description:   o.Description,
		Metric:        o.Metric,
		Selector:      o.Selector,
		Quantile:      o.Quantile,
		TargetSeconds: o.Target.Seconds(),
		Count:         s.count,
		Status:        StatusNoData,
	}
	if s.count == 0 {
		return or
	}
	within := s.within(o.Target.Seconds()) / float64(s.count)
	or.Status = StatusOK
	if within < o.Quantile {
		or.Status = StatusBreach
	}
	// rounded only as told: a share just short of the quantile breaches
	within, value := round(within), round(s.quantile(o.Quantile))
	or.WithinTarget, or.ValueSeconds = &within, &value
	return or
}

// roundTo is the precision of the numbers of a report: more tell nothing
// an estimate can.
const roundTo = 1e4

func round(f float64) float64 { return math.Round(f*roundTo) / roundTo }

// read returns the counts of the objectives' series now, in their order.
func (t *Tracker) read() []sample {
	samples := make([]sample, len(t.objectives))
	for i, o := range t.objectives {
		samples[i] = collect(o.source, o.match)
	}
	return samples
}

// readCounts returns the values of the counters now, in their order.
func (t *Tracker) readCounts() []float64 {
	counts := make([]float64, len(t.counters))
	for i, c := range t.counters {
		counts[i] = count(c.source, c.match)
	}
	return counts
}

// count sums the counters of c whose labels match.
func count(c prometheus.Collector, match func(map[string]string) bool) float64 {
	var sum float64
	for d := range metrics(c, match) {
		sum += d.GetCounter().GetValue()
	}
	return sum
}

// collect sums the histograms of c whose labels match.
func collect(c prometheus.Collector, match func(map[string]string) bool) sample {
	var s sample
	for d := range metrics(c, match) {
		if d.GetHistogram() != nil {
			s.add(d.GetHistogram())
		}
	}
	return s
}

// metrics are the series of c whose labels match; none of a nil c.
func metrics(c prometheus.Collector, match func(map[string]string) bool) iter.Seq[*dto.Metric] {
	return func(yield func(*dto.Metric) bool) {
		if c == nil {
			return
		}
		ch := make(chan prometheus.Metric)
		go func() {
			c.Collect(ch)
			close(ch)
		}()
		// read to the end, so that the collecting goroutine ends
		stopped := false
		for m := range ch {
			if stopped {
				continue
			}
			var d dto.Metric
			if m.Write(&d) != nil {
				continue
			}
			if match != nil {
				labels := make(map[string]string, len(d.GetLabel()))
				for _, l := range d.GetLabel() {
					labels[l.GetName()] = l.GetValue()
				}
				if !match(labels) {
					continue
				}
			}
			stopped = !yield(&d)
		}
	}
}

func (s *sample) add(h *dto.Histogram) {
	buckets := h.GetBucket()
	if s.bounds == nil {
		for _, b := range buckets {
			if !math.IsInf(b.GetUpperBound(), 1) {
				s.bounds = append(s.bounds, b.GetUpperBound())
			}
		}
		s.counts = make([]uint64, len(s.bounds))
	}
	for i, b := range buckets {
		if i < len(s.counts) {
			s.counts[i] += b.GetCumulativeCount()
		}
	}
	s.count += h.GetSampleCount()
}

// minus is the observations of s that base has not: those made since.
func (s sample) minus(base sample) sample {
	d := sample{bounds: s.bounds, counts: make([]uint64, len(s.counts)), count: s.count - min(base.count, s.count)}
	for i, c := range s.counts {
		if i < len(base.counts) {
			c -= min(base.counts[i], c)
		}
		d.counts[i] = c
	}
	return d
}

// within estimates how many observations are at most x: exact if x is the
// bound of a bucket, else as if a bucket's were spread evenly in it.
func (s sample) within(x float64) float64 {
	lower, below := 0.0, uint64(0)
	for i, upper := range s.bounds {
		if x <= upper {
			if x <= lower {
				return float64(below)
			}
			return float64(below) + float64(s.counts[i]-below)*(x-lower)/(upper-lower)
		}
		lower, below = upper, s.counts[i]
	}
	// beyond the last bound: those past it are not told apart
	return float64(below)
}

// quantile estimates the q-quantile of the observations as Prometheus'
// histogram_quantile does: spread evenly in their bucket, and the last
// bound for one past it.
func (s sample) quantile(q float64) float64 {
	rank := q * float64(s.count)
	lower, below := 0.0, uint64(0)
	for i, upper := range s.bounds {
		if float64(s.counts[i]) >= rank {
			if s.counts[i] == below {
				return upper
			}
			return lower + (upper-lower)*(rank-float64(below))/float64(s.counts[i]-below)
		}
		lower, below = upper, s.counts[i]
	}
	return lower
}
