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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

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
// (key=value lines the scripts write). The commit measured is required
// (CI_COMMIT_SHA); a number or time the pipeline tells that does not parse
// is an error, one it does not tell is left out (the time: now).
func nightIdentity(l baseList, dir string, getenv func(string) string, now time.Time) (identity, error) {
	id := identity{repo: getenv("CI_REPO"), cron: l.cron, machine: getenv("CI_MACHINE"), at: now, commit: getenv("CI_COMMIT_SHA")}
	if !sha.MatchString(id.commit) {
		return identity{}, fmt.Errorf("the commit measured: CI_COMMIT_SHA %q is not a whole commit", id.commit)
	}
	if v := getenv("CI_PIPELINE_NUMBER"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return identity{}, fmt.Errorf("CI_PIPELINE_NUMBER %q is not the number of a pipeline", v)
		}
		id.pipeline = n
	}
	if v := getenv("CI_PIPELINE_CREATED"); v != "" {
		created, err := strconv.ParseInt(v, 10, 64)
		if err != nil || created <= 0 {
			return identity{}, fmt.Errorf("CI_PIPELINE_CREATED %q is not a Unix time", v)
		}
		id.at = time.Unix(created, 0)
	}
	params, err := readParams(filepath.Join(dir, "params"))
	if err != nil {
		return identity{}, err
	}
	id.params = params
	return id, nil
}

// readParams reads key=value lines, a value left empty left out; none
// without the file. A line that is not key=value is an error.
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
	for n := 1; sc.Scan(); n++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		k, v, ok := strings.Cut(text, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%s:%d: %q is not key=value", path, n, text)
		}
		if v != "" {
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
				V:    metric.PointVersion,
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
