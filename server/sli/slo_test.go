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
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSampleQuantileAndWithin(t *testing.T) {
	// 2 in (0,1], 4 in (1,2], 4 in (2,5]
	s := sample{bounds: []float64{1, 2, 5}, counts: []uint64{2, 6, 10}, count: 10}

	assert.InDelta(t, 1.75, s.quantile(.5), 1e-9)
	assert.InDelta(t, 4.625, s.quantile(.95), 1e-9)
	assert.InDelta(t, 0.5, s.quantile(.1), 1e-9)

	assert.InDelta(t, 6, s.within(2), 1e-9, "a bound: exact")
	assert.InDelta(t, 4, s.within(1.5), 1e-9, "inside a bucket: spread evenly")
	assert.InDelta(t, 10, s.within(10), 1e-9)

	// two more past the last bound
	s.count = 12
	assert.InDelta(t, 5, s.quantile(.99), 1e-9, "past the last bucket: its bound")
	assert.InDelta(t, 10, s.within(10), 1e-9, "the ones past the last bound are not told apart")
}

func TestSampleMinus(t *testing.T) {
	s := sample{bounds: []float64{1, 2}, counts: []uint64{3, 7}, count: 9}
	base := sample{bounds: []float64{1, 2}, counts: []uint64{1, 2}, count: 2}
	d := s.minus(base)
	assert.Equal(t, []uint64{2, 5}, d.counts)
	assert.Equal(t, uint64(7), d.count)

	// a base of nothing observed yet
	assert.Equal(t, s.counts, s.minus(sample{}).counts)
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func observe(h prometheus.Observer, d ...float64) {
	for _, v := range d {
		h.Observe(v)
	}
}

func testObjectives() (prometheus.Histogram, *prometheus.HistogramVec, []Objective) {
	ack := prometheus.NewHistogram(prometheus.HistogramOpts{Name: "ack", Buckets: []float64{.1, .2, .5}})
	start := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "start", Buckets: []float64{1, 5, 10}}, []string{"agent"})
	return ack, start, []Objective{
		{Name: "ack", Metric: "ack", Quantile: .9, Target: 200 * time.Millisecond, source: ack},
		{
			Name: "warm", Metric: "start", Selector: `agent="warm"`, Quantile: .5, Target: 5 * time.Second,
			source: start, match: labelIs("agent", AgentWarm),
		},
	}
}

func TestTrackerReport(t *testing.T) {
	ack, start, objectives := testObjectives()
	observe(ack, 5) // before the tracker: not in its reports
	c := &clock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	tracker := NewTracker(objectives, nil, c.now)

	r := tracker.Report()
	assert.Equal(t, StatusOK, r.Status, "nothing observed breaches nothing")
	require.Len(t, r.Objectives, 2)
	assert.Equal(t, StatusNoData, r.Objectives[0].Status)
	assert.Nil(t, r.Objectives[0].WithinTarget)

	c.advance(30 * time.Second)
	observe(ack, .05, .05, .05, .05, .05, .05, .05, .05, .15, .4)
	observe(start.WithLabelValues(AgentWarm), 2, 3, 7)
	observe(start.WithLabelValues(AgentCold), 60, 60, 60) // not selected

	r = tracker.Report()
	assert.Equal(t, StatusOK, r.Status)
	assert.InDelta(t, 30, r.WindowSeconds, 1e-9, "the server ran half a minute")
	a := r.Objectives[0]
	assert.Equal(t, uint64(10), a.Count)
	assert.InDelta(t, .9, *a.WithinTarget, 1e-9)
	assert.Equal(t, StatusOK, a.Status, "90% within 200ms holds a 90% objective")
	w := r.Objectives[1]
	assert.Equal(t, uint64(3), w.Count, "the cold ones are not counted")
	assert.InDelta(t, .6667, *w.WithinTarget, 1e-9)
	assert.InDelta(t, 4, *w.ValueSeconds, 1e-9) // rank 1.5 of 3: 1 + 4*1.5/2 in (1,5], which holds 2
	assert.Equal(t, StatusOK, w.Status)

	observe(ack, .3, .3)
	r = tracker.Report()
	assert.Equal(t, StatusBreach, r.Objectives[0].Status, "75% within 200ms breaches 90%")
	assert.Equal(t, StatusBreach, r.Status)
}

// The counters are told by how much they grew in the window, all their
// series or those selected summed; they do not make the status.
func TestTrackerCounters(t *testing.T) {
	missed := prometheus.NewCounter(prometheus.CounterOpts{Name: "missed"})
	calls := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "calls"}, []string{"result"})
	counters := []Counter{
		{Name: "missed", Metric: "missed", source: missed},
		{Name: "calls", Metric: "calls", source: calls},
		{Name: "errors", Metric: "calls", Selector: `result!="ok"`, source: calls, match: func(l map[string]string) bool { return l["result"] != ResultOK }},
	}
	missed.Inc() // before the tracker: not in its reports
	c := &clock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	tracker := NewTracker(nil, counters, c.now)

	r := tracker.Report()
	require.Len(t, r.Counters, 3)
	for _, cr := range r.Counters {
		assert.Zero(t, cr.Count, cr.Name)
	}

	missed.Add(2)
	calls.WithLabelValues(ResultOK).Add(5)
	calls.WithLabelValues("not_found").Inc()
	calls.WithLabelValues("timeout").Inc()
	r = tracker.Report()
	assert.Equal(t, StatusOK, r.Status, "counters do not breach")
	assert.Equal(t, uint64(2), r.Count("missed"))
	assert.Equal(t, uint64(7), r.Count("calls"))
	assert.Equal(t, uint64(2), r.Count("errors"))
	assert.Equal(t, `result!="ok"`, r.Counters[2].Selector)
	assert.Zero(t, r.Count("none"))

	// out of the window an hour later
	for range 61 {
		c.advance(time.Minute)
		tracker.Snapshot()
	}
	calls.WithLabelValues(ResultOK).Inc()
	r = tracker.Report()
	assert.Zero(t, r.Count("missed"))
	assert.Equal(t, uint64(1), r.Count("calls"))
}

func TestDefaultCountersNameTheirSource(t *testing.T) {
	for _, c := range DefaultCounters() {
		assert.Equal(t, c.Metric, fqName(c.source), c.Name)
	}
}

func TestReportBreachJustShortOfTheQuantile(t *testing.T) {
	o := Objective{Name: "x", Quantile: .95, Target: time.Second}
	// 19000 of 20001 within the target: 0.94995, told as 0.95
	s := sample{bounds: []float64{1, 2}, counts: []uint64{19000, 20001}, count: 20001}
	r := report(o, s)
	assert.Equal(t, StatusBreach, r.Status)
	assert.InDelta(t, .95, *r.WithinTarget, 1e-9)
}

func TestTrackerWindow(t *testing.T) {
	ack, _, objectives := testObjectives()
	c := &clock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	tracker := NewTracker(objectives[:1], nil, c.now)

	observe(ack, .4, .4) // in the first minute
	for range 60 {
		c.advance(time.Minute)
		tracker.Snapshot()
	}
	observe(ack, .05)
	r := tracker.Report()
	assert.InDelta(t, 3600, r.WindowSeconds, 1e-9)
	assert.Equal(t, uint64(3), r.Objectives[0].Count, "an hour ago is in the window still")

	c.advance(time.Minute)
	tracker.Snapshot()
	r = tracker.Report()
	assert.InDelta(t, 3600, r.WindowSeconds, 1e-9)
	assert.Equal(t, uint64(1), r.Objectives[0].Count, "older than an hour: out of the window")
	assert.Equal(t, StatusOK, r.Objectives[0].Status)

	// between snapshots the window looks back to the newest one an hour old
	c.advance(30 * time.Second)
	r = tracker.Report()
	assert.InDelta(t, 3630, r.WindowSeconds, 1e-9)
	assert.LessOrEqual(t, len(tracker.snaps), 62, "old counts are dropped")
}

func TestDefaultObjectivesTargetsAreBounds(t *testing.T) {
	// the share within a target is exact only when it is a bucket's bound
	for _, o := range DefaultObjectives() {
		bounds := collectBounds(t, o)
		assert.Contains(t, bounds, o.Target.Seconds(), o.Name)
	}
}

func collectBounds(t *testing.T, o Objective) []float64 {
	t.Helper()
	// a series is made for each label value the objectives select
	if vec, ok := o.source.(*prometheus.HistogramVec); ok {
		labels := prometheus.Labels{}
		switch vec {
		case PipelineStart:
			labels["agent"] = AgentWarm
		case HTTP:
			labels["method"], labels["route"], labels["code"] = "GET", "/api/v2/x", "2xx"
		}
		_, err := vec.GetMetricWith(labels)
		require.NoError(t, err, o.Name)
	}
	return collect(o.source, nil).bounds
}

func TestRegister(t *testing.T) {
	r := prometheus.NewRegistry()
	require.NoError(t, Register(r))
	require.NoError(t, Register(r), "registered already: left as it is")
	require.NoError(t, Register(prometheus.NewRegistry()), "a second registry")
}

func TestTotals(t *testing.T) {
	h := prometheus.NewHistogram(prometheus.HistogramOpts{Name: "h"})
	observe(h, 1, 2)
	count, sum := Totals(h)
	assert.Equal(t, uint64(2), count)
	assert.InDelta(t, 3, sum, 1e-9)
	count, _ = Totals(nil)
	assert.Zero(t, count)
}

func TestObjectivesNameTheirSource(t *testing.T) {
	for _, o := range DefaultObjectives() {
		assert.Equal(t, o.Metric, fqName(o.source), o.Name)
	}
}

func TestNames(t *testing.T) {
	names := Names()
	assert.Len(t, names, len(collectors))
	assert.Contains(t, names, "stratim_webhook_ack_seconds")
	assert.Contains(t, names, "stratim_db_query_duration_seconds")
	assert.NotContains(t, names, "")
}
