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

package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

// maxRatio is how much slower than main a measure may be: +20 %.
const maxRatio = 1.2

// alpha is the p-value under which a difference is not noise.
const alpha = 0.05

// median of the values; 0 of none.
//
//nolint:mnd // halves
func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	if n := len(s); n%2 == 1 {
		return s[n/2]
	} else {
		return (s[n/2-1] + s[n/2]) / 2
	}
}

// mannWhitney is the two-sided p-value of the Mann-Whitney U test of two
// samples, by the normal approximation with the correction for ties and
// for continuity, as benchstat tells a difference from noise. Samples too
// small to tell (fewer than 4 values each) give 1.
//
//nolint:mnd // the formulas of the test
func mannWhitney(a, b []float64) float64 {
	n1, n2 := float64(len(a)), float64(len(b))
	if len(a) < 4 || len(b) < 4 {
		return 1
	}
	type obs struct {
		v     float64
		first bool
	}
	all := make([]obs, 0, len(a)+len(b))
	for _, v := range a {
		all = append(all, obs{v, true})
	}
	for _, v := range b {
		all = append(all, obs{v, false})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v < all[j].v })
	var r1, ties float64
	for i := 0; i < len(all); {
		j := i
		for j < len(all) && all[j].v == all[i].v {
			j++
		}
		rank := float64(i+j+1) / 2 // the mean of ranks i+1..j
		for k := i; k < j; k++ {
			if all[k].first {
				r1 += rank
			}
		}
		t := float64(j - i)
		ties += t*t*t - t
		i = j
	}
	u := r1 - n1*(n1+1)/2
	mean := n1 * n2 / 2
	n := n1 + n2
	sd := math.Sqrt(n1 * n2 / 12 * ((n + 1) - ties/(n*(n-1))))
	if sd == 0 {
		return 1
	}
	z := (math.Abs(u-mean) - 0.5) / sd
	if z < 0 {
		z = 0
	}
	return math.Erfc(z / math.Sqrt2)
}

// compared is the measure of the pull request's values, against main's if
// there are any.
func compared(group, name, unit string, budget float64, base, pr []float64) metric.Metric {
	m := metric.Metric{Group: group, Name: name, Unit: unit, Value: median(pr), Budget: budget}
	if len(base) > 0 {
		b := median(base)
		m.Base, m.MaxRatio = &b, maxRatio
		m.Significant = mannWhitney(base, pr) < alpha
	}
	return m
}

// write writes the measures to dir/<group>.json, and tells whether one
// failed.
func write(dir, group string, ms []metric.Metric) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(metric.File{Metrics: ms}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, group+".json"), append(data, '\n'), 0o644); err != nil {
		return err
	}
	for _, m := range ms {
		if m.Failed() {
			return errFailed
		}
	}
	return nil
}
