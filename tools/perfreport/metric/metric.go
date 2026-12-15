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
	// BaseName is the base compared with, left out for main, the base of a
	// pull request: weekly or anchor at night, each a measure of its own.
	// BaseCommit is the base's commit, when known.
	BaseName   string `json:"base_name,omitempty"`
	BaseCommit string `json:"base_commit,omitempty"`
	// AsMain excuses a measure over its budget whose base is over it too, or
	// unknown: where the speed of the machine varies, as CI agents', the
	// budget fails only what main keeps within it, and Regressed the rest.
	AsMain bool `json:"as_main,omitempty"`
}

// OverBudget tells whether the measure is over its budget.
func (m Metric) OverBudget() bool { return m.Budget > 0 && m.Value > m.Budget }

// Regressed tells whether the measure grew past MaxRatio of its base, and
// not by noise.
func (m Metric) Regressed() bool {
	return m.Base != nil && m.MaxRatio > 0 && *m.Base > 0 && m.Significant && m.Value > *m.Base*m.MaxRatio
}

// Excused tells whether the measure is over its budget as main is, or as
// main may be, and AsMain lets it.
func (m Metric) Excused() bool {
	return m.AsMain && m.OverBudget() && (m.Base == nil || *m.Base > m.Budget)
}

// Failed tells whether the measure fails the build.
func (m Metric) Failed() bool { return (m.OverBudget() && !m.Excused()) || m.Regressed() }

// Point is a measure of a night as its series keeps it: the value of this
// commit and what each base measured in the same run.
type Point struct {
	// At is when the night measured it, RFC 3339 in UTC.
	At     string  `json:"at"`
	Commit string  `json:"commit,omitempty"`
	Group  string  `json:"group"`
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`
	Budget float64 `json:"budget,omitempty"`
	// Bases are the bases the night compared it with, by name.
	Bases map[string]PointBase `json:"bases,omitempty"`
}

// PointBase is a base's measure in a Point.
type PointBase struct {
	Commit      string  `json:"commit,omitempty"`
	Value       float64 `json:"value"`
	MaxRatio    float64 `json:"max_ratio"`
	Significant bool    `json:"significant"`
	// Regressed tells the measure is past the gate of the base: the line
	// says regressed, not a word a log is read as failing on.
	Regressed bool `json:"regressed"`
}
