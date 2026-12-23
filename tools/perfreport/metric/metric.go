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

// Package metric is the format of the speed measures the steps of the perf
// workflow write and the report reads: one JSON file of measures a step.
package metric

// File is what a step writes.
type File struct {
	Metrics []Metric `json:"metrics"`
}

// Metric is one measure. Lower is better for every one of them.
type Metric struct {
	// Group is what measured it: server, load, bench, ui.
	Group string  `json:"group"`
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	// Budget is the most it may be, 0 for none.
	Budget float64 `json:"budget,omitempty"`
	// Base is the same measure of the base branch, when compared with it;
	// MaxRatio how much more than Base it may be (1.2 is +20 %), 0 for no
	// limit. Significant tells the difference is not noise.
	Base        *float64 `json:"base,omitempty"`
	MaxRatio    float64  `json:"max_ratio,omitempty"`
	Significant bool     `json:"significant,omitempty"`
	// BaseName is the base compared with: main, a pull request's, or weekly
	// or anchor, a night's, each a measure of its own. BaseCommit is the
	// base's commit, when known.
	BaseName   string `json:"base_name,omitempty"`
	BaseCommit string `json:"base_commit,omitempty"`
	// Spread is of the runs Value is the median of; BaseSpread of the
	// base's, when compared with it.
	Spread     *Spread `json:"spread,omitempty"`
	BaseSpread *Spread `json:"base_spread,omitempty"`
	// AsMain excuses a measure over its budget whose base is over it too, or
	// has none, or which is over it within the noise: see WithinNoise.
	AsMain bool `json:"as_main,omitempty"`
}

const (
	// How far over its budget, and over main, noise may take a
	// measure.
	noiseRatio = 1.1
	// How many runs of a side the test of noise needs to tell
	// anything.
	noiseRuns = 4
)

// OverBudget tells whether the measure is over its budget.
func (m Metric) OverBudget() bool { return m.Budget > 0 && m.Value > m.Budget }

// Regressed tells whether the measure grew past MaxRatio of its base, and
// not by noise.
func (m Metric) Regressed() bool {
	return m.Base != nil && m.MaxRatio > 0 && *m.Base > 0 && m.Significant && m.Value > *m.Base*m.MaxRatio
}

// WithinNoise tells whether the measure is no further over its budget, and
// over main, than noise takes it. A night's bases do not count: they are what
// tells many small steps from noise.
func (m Metric) WithinNoise() bool {
	return m.Base != nil && (m.BaseName == "" || m.BaseName == "main") && !m.Significant &&
		m.Spread != nil && m.Spread.N >= noiseRuns && m.BaseSpread != nil && m.BaseSpread.N >= noiseRuns &&
		m.Value <= m.Budget*noiseRatio && m.Value <= *m.Base*noiseRatio
}

// Excused tells whether the measure is over its budget as main is, as main
// may be, or within the noise, and AsMain lets it.
func (m Metric) Excused() bool {
	return m.AsMain && m.OverBudget() && (m.Base == nil || *m.Base > m.Budget || m.WithinNoise())
}

// Failed tells whether the measure fails the build.
func (m Metric) Failed() bool { return (m.OverBudget() && !m.Excused()) || m.Regressed() }

// PointVersion is the version of the format of a Point: it grows when the
// meaning of a field changes (not when a field is added), so that a series
// tells old points from new.
const PointVersion = 1

// Spread is how the runs of a measure spread: how many there are and
// their quartiles.
type Spread struct {
	N   int     `json:"n"`
	P25 float64 `json:"p25"`
	P75 float64 `json:"p75"`
}

// Point is a measure of a night as its series keeps it: the value of this
// commit and what each base measured in the same run, with what tells the
// run apart from another (the repo, pipeline, cron and machine) and how it
// ran (Params). A series is of the repo, cron, group and name.
type Point struct {
	// V is the version of the format of the point, PointVersion when it
	// was written.
	V        int    `json:"v"`
	Repo     string `json:"repo,omitempty"`
	Pipeline int64  `json:"pipeline,omitempty"`
	Cron     string `json:"cron,omitempty"`
	// Machine is the agent that ran it, if known.
	Machine string `json:"machine,omitempty"`
	// At is when the night's pipeline was made, RFC 3339 in UTC; when it
	// is not known, when it was measured.
	At string `json:"at"`
	// Commit is the commit measured, whole.
	Commit string  `json:"commit"`
	Group  string  `json:"group"`
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`
	Spread Spread  `json:"spread"`
	Budget float64 `json:"budget,omitempty"`
	// Params are how the runs ran: count or runs, benchtime, scale, ...
	Params map[string]string `json:"params,omitempty"`
	// Bases are the bases the night compared it with, by name; Missing the
	// bases it was not compared with, by name, and why.
	Bases   map[string]PointBase `json:"bases,omitempty"`
	Missing map[string]string    `json:"missing,omitempty"`
}

// PointBase is a base's measure in a Point. Significant and Regressed are
// derived from the values and the gate, kept to tell what the night
// decided; a series may compute them again.
type PointBase struct {
	Commit      string  `json:"commit"`
	Value       float64 `json:"value"`
	Spread      Spread  `json:"spread"`
	MaxRatio    float64 `json:"max_ratio"`
	Significant bool    `json:"significant"`
	// Regressed tells the measure is past the gate of the base: the line
	// says regressed, not a word a log is read as failing on.
	Regressed bool `json:"regressed"`
}
