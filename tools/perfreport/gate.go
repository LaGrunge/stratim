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
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

// sides are the list of bases and their runs: of the directory runs,
// else of main, its runs read from mainPath, its commit unknown; none
// without mainPath or runs there.
func sides(runs, mainPath string, path func(string) string, read func(string) (map[string][]float64, error)) (baseList, []measured, error) {
	if runs != "" {
		return readBases(runs, path, read)
	}
	if mainPath == "" {
		return baseList{}, nil, nil
	}
	values, err := read(mainPath)
	if err != nil || len(values) == 0 {
		return baseList{}, nil, err
	}
	b, _ := newBase(baseMain, "")
	return baseList{bases: []base{b}}, []measured{{base: b, values: values}}, nil
}

// readBases reads the list of bases in dir/bases and the runs of each, at
// path(name), with read. A base that measured nothing is an error: its
// runs are lost, and the night would pass unmeasured. A base of the night
// not measured is told, with why.
func readBases(dir string, path func(name string) string, read func(string) (map[string][]float64, error)) (baseList, []measured, error) {
	l, err := readBaseList(filepath.Join(dir, "bases"))
	if err != nil {
		return baseList{}, nil, err
	}
	for _, name := range []string{baseWeekly, baseAnchor} {
		if why, ok := l.absent[name]; ok {
			fmt.Printf("warning: no %s base: %s; the night compares with the others only\n", name, why)
		}
	}
	bs := make([]measured, 0, len(l.bases))
	for _, b := range l.bases {
		values, err := read(path(b.name))
		if err != nil {
			return baseList{}, nil, err
		}
		if len(values) == 0 {
			return baseList{}, nil, fmt.Errorf("%s measured nothing: no runs in %s", baseLabel(metric.Metric{BaseName: b.name, BaseCommit: b.commit}), path(b.name))
		}
		bs = append(bs, measured{base: b, values: values})
	}
	return l, bs, nil
}

// tellMissing tells the measures a base has no runs of, a line each: a
// benchmark or page test the base does not have yet. Without a base,
// nothing.
func tellMissing(ms []metric.Metric) {
	for _, m := range ms {
		if m.Base == nil && m.BaseName != "" {
			fmt.Printf("warning: %s: %s has no such measure\n", m.Name, baseLabel(m))
		}
	}
}

// failures tells the measures that fail, a line each that names the
// measure and the base, as the cause of the step's failure; nil if none.
func failures(ms []metric.Metric) error {
	var errs []error
	overBudget := make(map[string]bool)
	for _, m := range ms {
		if m.Regressed() {
			errs = append(errs, fmt.Errorf("%s failed: %s %% slower than %s, %s against %s, more than the %s %% allowed",
				m.Name, drift(m.Value / *m.Base), baseLabel(m), num(m.Value, m.Unit), num(*m.Base, m.Unit), allowed(m.MaxRatio)))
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

// drift is how much slower a ratio past the gate is, in per cent to a
// tenth, rounded up: past the gate, it reads more than the gate does. The
// error of the float is rounded off first, so that an exact tenth (1.3)
// reads as it is (30.0), not a tenth more.
//
//nolint:mnd // per cent, a tenth, the error of a float
func drift(ratio float64) string {
	return strconv.FormatFloat(math.Ceil(math.Round((ratio-1)*1e6)/1e3)/10, 'f', 1, 64)
}

// allowed is how much slower a gate lets a measure be, in per cent to a
// tenth.
func allowed(maxRatio float64) string {
	return strconv.FormatFloat((maxRatio-1)*100, 'f', 1, 64)
}

// baseLabel names the base of a measure: main, or the weekly base or the
// anchor with its commit.
func baseLabel(m metric.Metric) string {
	s := baseWord(m)
	if c := m.BaseCommit; c != "" && m.BaseName != baseMain {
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
