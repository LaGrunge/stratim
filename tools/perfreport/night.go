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
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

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

// sides are the list of bases and their runs: of the directory runs,
// else of main, its runs read from mainPath, its commit unknown.
func sides(runs, mainPath string, path func(string) string, read func(string) (map[string][]float64, error)) (baseList, []measured, error) {
	if runs != "" {
		return readBases(runs, path, read)
	}
	values, err := read(mainPath)
	if err != nil {
		return baseList{}, nil, err
	}
	b, _ := newBase(baseMain, "")
	return baseList{bases: []base{b}}, []measured{{base: b, values: values}}, nil
}

// report writes the measures to dir/<group>.json, and a night's to its
// series too, the night's identity read from the variables of its pipeline
// and the runs' directory.
func report(dir, group, runs string, l baseList, ms []metric.Metric) error {
	if err := write(dir, group, ms); err != nil {
		return err
	}
	if !l.night {
		return nil
	}
	id, err := nightIdentity(l, runs, os.Getenv, time.Now())
	if err != nil {
		return err
	}
	return writeSeries(os.Stdout, dir, group, id, l, ms)
}

// tellMissing tells the measures a base has no runs of, a line each: a
// benchmark or page test the base does not have yet.
func tellMissing(ms []metric.Metric) {
	for _, m := range ms {
		if m.Base == nil {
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
// tenth, rounded up: past the gate, it reads more than the gate does.
//
//nolint:mnd // per cent, a tenth
func drift(ratio float64) string {
	return strconv.FormatFloat(math.Ceil((ratio-1)*1000)/10, 'f', 1, 64)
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

// identity is what tells a night's run from another, and how it ran: the
// fields of its points but the measure.
type identity struct {
	repo     string
	pipeline int64
	cron     string
	machine  string
	at       time.Time
	commit   string
	params   map[string]string
}

// nightIdentity is the identity of the night of the list from the
// pipeline's variables, and the parameters of its runs from dir/params
// (key=value lines the scripts write). The commit is required: CI_COMMIT_SHA,
// else the tree's HEAD.
func nightIdentity(l baseList, dir string, getenv func(string) string, now time.Time) (identity, error) {
	id := identity{repo: getenv("CI_REPO"), cron: l.cron, machine: getenv("CI_MACHINE"), at: now, commit: getenv("CI_COMMIT_SHA")}
	if n, err := strconv.ParseInt(getenv("CI_PIPELINE_NUMBER"), 10, 64); err == nil {
		id.pipeline = n
	}
	if created, err := strconv.ParseInt(getenv("CI_PIPELINE_CREATED"), 10, 64); err == nil && created > 0 {
		id.at = time.Unix(created, 0)
	}
	if id.commit == "" {
		out, err := exec.Command("git", "rev-parse", "HEAD").Output()
		if err != nil {
			return identity{}, fmt.Errorf("the commit measured: no CI_COMMIT_SHA, and git rev-parse HEAD: %w", err)
		}
		id.commit = strings.TrimSpace(string(out))
	}
	if !sha.MatchString(id.commit) {
		return identity{}, fmt.Errorf("the commit measured: %q is not a whole commit", id.commit)
	}
	params, err := readParams(filepath.Join(dir, "params"))
	if err != nil {
		return identity{}, err
	}
	id.params = params
	return id, nil
}

// readParams reads key=value lines; none without the file.
func readParams(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	params := make(map[string]string)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "="); ok && k != "" && v != "" {
			params[k] = v
		}
	}
	return params, sc.Err()
}

// writeSeries prints the measures of a night as their series will keep
// them, a line "series {...}" a measure, to w, and writes them to
// dir/<group>-series.jsonl.
func writeSeries(w io.Writer, dir, group string, id identity, l baseList, ms []metric.Metric) error {
	var b strings.Builder
	for _, p := range points(id, l, ms) {
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "series %s\n", data)
		b.Write(data)
		b.WriteByte('\n')
	}
	return os.WriteFile(filepath.Join(dir, group+"-series.jsonl"), []byte(b.String()), 0o644)
}

// points are the measures of a night, one a measure with each base it was
// compared with, and the bases it was not, with why.
func points(id identity, l baseList, ms []metric.Metric) []metric.Point {
	var ps []metric.Point
	index := make(map[string]int)
	for _, m := range ms {
		key := m.Group + "\x00" + m.Name
		i, ok := index[key]
		if !ok {
			i = len(ps)
			index[key] = i
			p := metric.Point{
				Repo: id.repo, Pipeline: id.pipeline, Cron: id.cron, Machine: id.machine,
				At: id.at.UTC().Format(time.RFC3339), Commit: id.commit,
				Group: m.Group, Name: m.Name, Value: m.Value, Unit: m.Unit, Budget: m.Budget, Params: id.params,
				Bases: make(map[string]metric.PointBase), Missing: make(map[string]string),
			}
			if m.Spread != nil {
				p.Spread = *m.Spread
			}
			for name, why := range l.absent {
				p.Missing[name] = "no " + name + " base: " + why
			}
			ps = append(ps, p)
		}
		if m.Base == nil {
			ps[i].Missing[m.BaseName] = "the base has no such measure"
			continue
		}
		pb := metric.PointBase{
			Commit: m.BaseCommit, Value: *m.Base, MaxRatio: m.MaxRatio, Significant: m.Significant, Regressed: m.Regressed(),
		}
		if m.BaseSpread != nil {
			pb.Spread = *m.BaseSpread
		}
		ps[i].Bases[m.BaseName] = pb
	}
	for i := range ps {
		if len(ps[i].Missing) == 0 {
			ps[i].Missing = nil
		}
	}
	slices.SortStableFunc(ps, func(a, b metric.Point) int { return strings.Compare(a.Name, b.Name) })
	return ps
}
