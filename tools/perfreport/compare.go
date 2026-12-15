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
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

// maxRatio is how much slower than main a measure may be: +20 %.
const maxRatio = 1.2

// anchorRatio is how much slower than the anchor a measure may be at
// night: twice the width of maxRatio, as the anchor is up to a month old.
const anchorRatio = 1 + 2*(maxRatio-1)

// alpha is the p-value under which a difference is not noise.
const alpha = 0.05

// The bases a measure is compared with: main on a pull request; at night
// the commit of the last green night a week old or older, and the anchor,
// a commit written in the repository (scripts/perf-anchor).
const (
	baseMain   = "main"
	baseWeekly = "weekly"
	baseAnchor = "anchor"
)

// base is what measures are compared with: its name, its commit when
// known, and how much slower than it a measure may be.
type base struct {
	name, commit string
	ratio        float64
}

// newBase is the base of the name with its gate: the drift of a week is
// gated as a pull request is, the anchor's twice as wide.
func newBase(name, commit string) (base, error) {
	switch name {
	case baseMain, baseWeekly:
		return base{name: name, commit: commit, ratio: maxRatio}, nil
	case baseAnchor:
		return base{name: name, commit: commit, ratio: anchorRatio}, nil
	}
	return base{}, fmt.Errorf("unknown base %q: want main, weekly or anchor", name)
}

// measured is a base and the values its runs measured, by measure.
type measured struct {
	base
	values map[string][]float64
}

// readBases reads the bases scripts/perf-bases.sh listed in dir/bases, a
// line "name commit" each; a line of # is a note, told as it is read. The
// runs of a base are at path(name), read by read.
func readBases(dir string, path func(name string) string, read func(string) (map[string][]float64, error)) ([]measured, error) {
	f, err := os.Open(filepath.Join(dir, "bases"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var bs []measured
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		text := strings.TrimSpace(sc.Text())
		if note, ok := strings.CutPrefix(text, "#"); ok {
			fmt.Println(strings.TrimSpace(note))
			continue
		}
		if text == "" {
			continue
		}
		name, commit, _ := strings.Cut(text, " ")
		b, err := newBase(name, strings.TrimSpace(commit))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
		values, err := read(path(name))
		if err != nil {
			return nil, err
		}
		bs = append(bs, measured{base: b, values: values})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(bs) == 0 {
		return nil, fmt.Errorf("no base in %s", f.Name())
	}
	return bs, nil
}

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

// compared is the measure of the pull request's values, against the
// base's if there are any.
func compared(group, name, unit string, budget float64, b base, values, pr []float64) metric.Metric {
	m := metric.Metric{Group: group, Name: name, Unit: unit, Value: median(pr), Budget: budget, BaseCommit: b.commit}
	if b.name != baseMain {
		m.BaseName = b.name
	}
	if len(values) > 0 {
		v := median(values)
		m.Base, m.MaxRatio = &v, b.ratio
		m.Significant = mannWhitney(values, pr) < alpha
	}
	return m
}

// against are the measures of the pull request's values against each
// base's of the key, in the order of the bases; without bases, one without
// a base.
func against(group, key, name, unit string, budget float64, bases []measured, pr []float64) []metric.Metric {
	if len(bases) == 0 {
		return []metric.Metric{compared(group, name, unit, budget, base{name: baseMain}, nil, pr)}
	}
	ms := make([]metric.Metric, 0, len(bases))
	for _, b := range bases {
		ms = append(ms, compared(group, name, unit, budget, b.base, b.values[key], pr))
	}
	return ms
}

// write writes the measures to dir/<group>.json, and the night's to its
// series too, and tells which failed.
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
	if err := writeSeries(dir, group, ms, time.Now(), os.Getenv("CI_COMMIT_SHA")); err != nil {
		return err
	}
	return failures(ms)
}

// failures tells the measures that fail, a line each that names the
// measure and the base, as the cause of the step's failure; nil if none.
func failures(ms []metric.Metric) error {
	var errs []error
	overBudget := make(map[string]bool)
	for _, m := range ms {
		if m.Regressed() {
			errs = append(errs, fmt.Errorf("%s failed: %.0f %% slower than %s, %s against %s, more than the %.0f %% allowed",
				m.Name, (m.Value / *m.Base - 1)*100, baseLabel(m), num(m.Value, m.Unit), num(*m.Base, m.Unit), (m.MaxRatio-1)*100)) //nolint:mnd // per cent
		}
		// a budget is the same against every base: told once
		if m.OverBudget() && !m.Excused() && !overBudget[m.Name] {
			overBudget[m.Name] = true
			errs = append(errs, fmt.Errorf("%s failed: %s, over its budget of %s", m.Name, num(m.Value, m.Unit), num(m.Budget, m.Unit)))
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.Join(append(errs, errFailed)...)
}

// baseLabel names the base of a measure: main, or the weekly base or the
// anchor with its commit.
func baseLabel(m metric.Metric) string {
	s := baseWord(m)
	if c := m.BaseCommit; c != "" && m.BaseName != "" {
		s += " " + c[:min(len(c), shaLen)]
	}
	return s
}

// baseWord names the base of a measure without its commit.
func baseWord(m metric.Metric) string {
	switch m.BaseName {
	case "", baseMain:
		return baseMain
	case baseAnchor:
		return "the anchor"
	}
	return "the " + m.BaseName + " base"
}

// writeSeries prints the measures of a night as their series will keep
// them, a line "series {...}" a measure, and writes them to
// dir/<group>-series.jsonl. Not a night's (compared with main or nothing):
// nothing.
func writeSeries(dir, group string, ms []metric.Metric, at time.Time, commit string) error {
	ps := points(ms, at, commit)
	if len(ps) == 0 {
		return nil
	}
	var b strings.Builder
	for _, p := range ps {
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		fmt.Printf("series %s\n", data)
		b.Write(data)
		b.WriteByte('\n')
	}
	return os.WriteFile(filepath.Join(dir, group+"-series.jsonl"), []byte(b.String()), 0o644)
}

// points are the measures of a night, one a measure with each base it was
// compared with; none if they are not a night's.
func points(ms []metric.Metric, at time.Time, commit string) []metric.Point {
	var ps []metric.Point
	index := make(map[string]int)
	for _, m := range ms {
		if m.BaseName == "" {
			return nil
		}
		key := m.Group + "\x00" + m.Name
		i, ok := index[key]
		if !ok {
			i = len(ps)
			index[key] = i
			ps = append(ps, metric.Point{
				At: at.UTC().Format(time.RFC3339), Commit: commit, Group: m.Group, Name: m.Name, Value: m.Value, Unit: m.Unit,
				Budget: m.Budget, Bases: make(map[string]metric.PointBase),
			})
		}
		if m.Base != nil {
			ps[i].Bases[m.BaseName] = metric.PointBase{
				Commit: m.BaseCommit, Value: *m.Base, MaxRatio: m.MaxRatio, Significant: m.Significant, Regressed: m.Regressed(),
			}
		}
	}
	return ps
}
