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
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

// benchLine is a result line of go test -bench: its name without the
// GOMAXPROCS suffix, and its ns/op.
var benchLine = regexp.MustCompile(`^(Benchmark\S+?)(?:-\d+)?\s+\d+\s+([0-9.e+]+) ns/op`)

// readBench reads the ns/op of each benchmark of a go test -bench output,
// every run's, in the order run.
func readBench(r io.Reader) (map[string][]float64, []string, error) {
	runs := make(map[string][]float64)
	var order []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		m := benchLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		v, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			return nil, nil, fmt.Errorf("%q: %w", sc.Text(), err)
		}
		if _, ok := runs[m[1]]; !ok {
			order = append(order, m[1])
		}
		runs[m[1]] = append(runs[m[1]], v)
	}
	return runs, order, sc.Err()
}

func readBenchFile(path string) (map[string][]float64, []string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string][]float64), nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	return readBench(f)
}

// benchMetrics are the medians of the pull request's benchmarks, against
// each base's of the same name: a benchmark a base does not have yet has
// no base there.
func benchMetrics(bases []measured, pr map[string][]float64, order []string) []metric.Metric {
	ms := make([]metric.Metric, 0, len(order)*max(len(bases), 1))
	for _, name := range order {
		ms = append(ms, against("bench", name, strings.TrimPrefix(name, "Benchmark"), "ns/op", 0, bases, pr[name])...)
	}
	return ms
}

func runBench(args []string) error {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	mainPath := fs.String("main", "", "go test -bench output of main (missing: no base)")
	prPath := fs.String("pr", "", "go test -bench output of the pull request")
	runs := fs.String("runs", "", "instead of -main and -pr: the directory of the outputs, pr.txt and <base>.txt of each base it lists in bases")
	out := fs.String("out", "", "the directory of the measures")
	parse(fs, args)
	if *runs != "" {
		*prPath = filepath.Join(*runs, "pr.txt")
	}
	if *prPath == "" || *out == "" {
		return errors.New("bench needs -pr or -runs, and -out")
	}
	read := func(path string) (map[string][]float64, error) {
		values, _, err := readBenchFile(path)
		return values, err
	}
	var bases []measured
	if *runs != "" {
		var err error
		bases, err = readBases(*runs, func(name string) string { return filepath.Join(*runs, name+".txt") }, read)
		if err != nil {
			return err
		}
	} else {
		values, err := read(*mainPath)
		if err != nil {
			return err
		}
		bases = []measured{{name: baseMain, ratio: maxRatio, values: values}}
	}
	pr, order, err := readBenchFile(*prPath)
	if err != nil {
		return err
	}
	if len(order) == 0 {
		return fmt.Errorf("no benchmark in %s", *prPath)
	}
	ms := benchMetrics(bases, pr, order)
	for _, m := range ms {
		fmt.Println(line(m))
	}
	slices.SortStableFunc(ms, func(a, b metric.Metric) int { return strings.Compare(a.Name, b.Name) })
	return write(*out, "bench", ms)
}
