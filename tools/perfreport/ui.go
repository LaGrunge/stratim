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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

// budgetLine is a line web-next's page tests write to BUDGETS_OUT: a
// measure and the most the test lets it be (the least, for fps).
type budgetLine struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`
	Budget float64 `json:"budget"`
}

// uiRuns are the values of each measure of the runs of a side, and the
// budgets told with them.
type uiRuns struct {
	values  map[string][]float64
	budgets map[string]float64
	units   map[string]string
	order   []string
	// runs is how many runs there are, the files read
	runs int
}

// readUI reads the *.jsonl files of dir, one a run. A missing dir has none:
// main before it wrote them.
func readUI(dir string) (*uiRuns, error) {
	r := &uiRuns{values: make(map[string][]float64), budgets: make(map[string]float64), units: make(map[string]string)}
	if dir == "" {
		return r, nil
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		if err := r.read(path); err != nil {
			return nil, err
		}
	}
	r.runs = len(paths)
	return r, nil
}

func (r *uiRuns) read(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l budgetLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		l = lowerIsBetter(l)
		if _, ok := r.values[l.Name]; !ok {
			r.order = append(r.order, l.Name)
		}
		r.values[l.Name] = append(r.values[l.Name], l.Value)
		r.budgets[l.Name], r.units[l.Name] = l.Budget, l.Unit
	}
	return sc.Err()
}

// lowerIsBetter tells frames a second as the time of a frame (x-fps as
// x-frame), as every measure is lower the better.
func lowerIsBetter(l budgetLine) budgetLine {
	if l.Unit != "fps" {
		return l
	}
	inv := func(v float64) float64 {
		if v <= 0 {
			return 0
		}
		return float64(time.Second/time.Millisecond) / v
	}
	return budgetLine{Name: strings.TrimSuffix(l.Name, "-fps") + "-frame", Value: inv(l.Value), Unit: "ms/frame", Budget: inv(l.Budget)}
}

func runUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	mainDir := fs.String("main", "", "the runs of main (missing: no base)")
	prDir := fs.String("pr", "", "the runs of the pull request")
	runs := fs.String("runs", "", "instead of -main and -pr: the directory of the runs, pr/ and <base>/ of each base it lists in bases")
	out := fs.String("out", "", "the directory of the measures")
	asMain := fs.Bool("as-main", false, "a measure over its budget fails only if its base's is within it (machines of varying speed, as CI agents)")
	parse(fs, args)
	if *runs != "" {
		*prDir = filepath.Join(*runs, "pr")
	}
	if *prDir == "" || *out == "" {
		return errors.New("ui needs -pr or -runs, and -out")
	}
	read := func(dir string) (map[string][]float64, error) {
		r, err := readUI(dir)
		if err != nil {
			return nil, err
		}
		return r.values, nil
	}
	var bases []measured
	var err error
	if *runs != "" {
		bases, err = readBases(*runs, func(name string) string { return filepath.Join(*runs, name) }, read)
	} else {
		var values map[string][]float64
		values, err = read(*mainDir)
		bases = []measured{{name: baseMain, ratio: maxRatio, values: values}}
	}
	if err != nil {
		return err
	}
	pr, err := readUI(*prDir)
	if err != nil {
		return err
	}
	if len(pr.order) == 0 {
		return fmt.Errorf("no measure in %s", *prDir)
	}
	ms := make([]metric.Metric, 0, len(pr.order)*len(bases))
	var missing []string
	for _, name := range pr.order {
		for _, m := range against("ui", name, name, pr.units[name], pr.budgets[name], bases, pr.values[name]) {
			m.AsMain = *asMain
			fmt.Println(line(m))
			ms = append(ms, m)
		}
		if n := len(pr.values[name]); n < pr.runs {
			missing = append(missing, fmt.Sprintf("%s in %d of %d runs", name, pr.runs-n, pr.runs))
		}
	}
	err = write(*out, "ui", ms)
	if len(missing) > 0 {
		// a test that failed before it measured: its page broke
		err = errors.Join(err, fmt.Errorf("measures missing: %s", strings.Join(missing, ", ")))
	}
	return err
}
