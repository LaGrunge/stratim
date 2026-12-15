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
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

const (
	weeklySHA = "1111111111111111111111111111111111111111"
	anchorSHA = "2222222222222222222222222222222222222222"
)

// noisy are eight runs around v, a per cent apart at most, as the turns of
// perf-bench.sh give them.
func noisy(v float64) []float64 {
	out := make([]float64, 0, 8)
	for _, d := range []float64{0, 0.004, -0.003, 0.008, -0.006, 0.002, -0.009, 0.005} {
		out = append(out, v*(1+d))
	}
	return out
}

// benchFile writes runs of BenchmarkBoardKept as go test -bench prints them.
func benchFile(t *testing.T, path string, values []float64) {
	t.Helper()
	var b strings.Builder
	for _, v := range values {
		fmt.Fprintf(&b, "BenchmarkBoardKept-8   \t 1000000\t %.2f ns/op\t 0 B/op\t 0 allocs/op\n", v)
	}
	require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))
}

// night runs perfreport bench -runs over the bases listed, the runs of
// each given, as perf-bench.sh leaves them; it returns the series lines
// written and the error.
func night(t *testing.T, list string, runs map[string][]float64) ([]metric.Point, error) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bases"), []byte(list), 0o644))
	for side, values := range runs {
		benchFile(t, filepath.Join(dir, side+".txt"), values)
	}
	out := filepath.Join(dir, "out")
	err := runBench([]string{"-runs", dir, "-out", out})
	var ps []metric.Point
	if f, ferr := os.Open(filepath.Join(out, "bench-series.jsonl")); ferr == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var p metric.Point
			require.NoError(t, json.Unmarshal(sc.Bytes(), &p))
			ps = append(ps, p)
		}
	}
	return ps, err
}

// TestNightDrift is the synthetic of U4e: three merges, each a third of the
// gate slower. The pull request gate passes each of them, against the main
// it merged into; the night fails against the weekly base of before the
// three, naming the measure and the base, and passes the anchor's twice
// wider gate. Main against itself passes.
func TestNightDrift(t *testing.T) {
	step := 1 + (maxRatio-1)/3
	v := []float64{100}
	for range 3 {
		v = append(v, v[len(v)-1]*step)
	}
	for k := 1; k <= 3; k++ {
		merged := []measured{{name: baseMain, ratio: maxRatio, values: map[string][]float64{"BenchmarkBoardKept": noisy(v[k-1])}}}
		ms := benchMetrics(merged, map[string][]float64{"BenchmarkBoardKept": noisy(v[k])}, []string{"BenchmarkBoardKept"})
		require.Len(t, ms, 1)
		assert.True(t, ms[0].Significant, "merge %d is told from noise", k)
		require.NoErrorf(t, failures(ms), "the pull request gate of merge %d", k)
	}

	list := "weekly " + weeklySHA + "\nanchor " + anchorSHA + "\n"
	ps, err := night(t, list, map[string][]float64{"pr": noisy(v[3]), "weekly": noisy(v[0]), "anchor": noisy(v[0])})
	require.ErrorIs(t, err, errFailed, "the night of the three merges")
	first, _, _ := strings.Cut(err.Error(), "\n")
	assert.Equal(t, "BoardKept failed: 21 % slower than the weekly base 1111111111, 121 ns/op against 100 ns/op, more than the 20 % allowed", first)
	assert.NotContains(t, err.Error(), "anchor", "within the anchor's gate")
	require.Len(t, ps, 1, "a point a measure")
	assert.Equal(t, "BoardKept", ps[0].Name)
	assert.InDelta(t, v[3], ps[0].Value, 1)
	assert.True(t, ps[0].Bases[baseWeekly].Regressed)
	assert.Equal(t, weeklySHA, ps[0].Bases[baseWeekly].Commit)
	assert.InDelta(t, maxRatio, ps[0].Bases[baseWeekly].MaxRatio, 1e-9)
	assert.False(t, ps[0].Bases[baseAnchor].Regressed)
	assert.InDelta(t, anchorRatio, ps[0].Bases[baseAnchor].MaxRatio, 1e-9)

	// past the anchor's gate too: both told
	_, err = night(t, list, map[string][]float64{"pr": noisy(150), "weekly": noisy(140), "anchor": noisy(100)})
	require.ErrorIs(t, err, errFailed)
	assert.Contains(t, err.Error(), "BoardKept failed: 50 % slower than the anchor 2222222222")
	assert.NotContains(t, err.Error(), "weekly", "7 % from the weekly base")

	ps, err = night(t, list, map[string][]float64{"pr": noisy(100), "weekly": noisy(100), "anchor": noisy(100)})
	require.NoError(t, err, "main against itself")
	require.Len(t, ps, 1)
	assert.Len(t, ps[0].Bases, 2)
}

// TestNightNoWeekly: without a green night a week old the night has the
// anchor only, and says so, not a silent skip.
func TestNightNoWeekly(t *testing.T) {
	now := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	recent := func(opt woodpecker.PipelineListOptions) ([]*woodpecker.Pipeline, error) {
		// the API keeps to before: no night is that old
		return nil, nil
	}
	var b bytes.Buffer
	require.NoError(t, bases(&b, recent, "perf-bench/nightly", "main", anchorSHA, "scripts/perf-anchor", now))
	assert.Equal(t, "# no weekly base: no green night of perf-bench/nightly on main a week old or older; compared with the anchor only\n"+
		"# anchor: 2222222222, of scripts/perf-anchor\n"+
		"anchor "+anchorSHA+"\n", b.String())

	b.Reset()
	require.NoError(t, bases(&b, nil, "perf-bench/nightly", "main", anchorSHA, "scripts/perf-anchor", now))
	assert.Contains(t, b.String(), "# no weekly base: STRATIM_API_URL is not set")

	// the list as perf-bench.sh leaves it: the anchor's runs only
	ps, err := night(t, b.String(), map[string][]float64{"pr": noisy(110), "anchor": noisy(100)})
	require.NoError(t, err)
	require.Len(t, ps, 1)
	assert.Len(t, ps[0].Bases, 1)
	assert.Contains(t, ps[0].Bases, baseAnchor)
}

// TestWeeklyFromAPI reads the green nights from a fake Stratim API: the
// newest of the cron, past the nights of other crons on the first page.
func TestWeeklyFromAPI(t *testing.T) {
	now := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	week := now.Add(-7 * 24 * time.Hour).Add(time.Minute) // its cron started a minute late
	night := func(number int64, cron, commit string) woodpecker.Pipeline {
		return woodpecker.Pipeline{Number: number, Event: "cron", Status: "success", Branch: "main", Cron: cron, Commit: commit, Created: week.Unix()}
	}
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		assert.Equal(t, "/api/repos/42/pipelines", r.URL.Path)
		q := r.URL.Query()
		assert.Equal(t, "main", q.Get("branch"))
		assert.Equal(t, "cron", q.Get("event"))
		assert.Equal(t, "success", q.Get("status"))
		before, err := time.Parse(time.RFC3339, q.Get("before"))
		require.NoError(t, err)
		assert.True(t, before.After(week), "the night of a week ago is before it")
		assert.True(t, before.Before(now.Add(-6*24*time.Hour)), "the night of six days ago is not")
		pages = append(pages, q.Get("page"))
		var ps []woodpecker.Pipeline
		if q.Get("page") == "1" {
			for i := range basesPageSize {
				ps = append(ps, night(int64(200-i), "synthetic-check/nightly", weeklySHA))
			}
		} else {
			ps = append(ps, night(120, "perf-bench/nightly", "3333333333333333333333333333333333333333"), night(110, "perf-bench/nightly", weeklySHA))
		}
		_ = json.NewEncoder(w).Encode(ps)
	}))
	defer srv.Close()

	env := map[string]string{"STRATIM_API_URL": srv.URL + "/", "STRATIM_API_TOKEN": "tok", "CI_REPO_ID": "42"}
	list, err := apiLister(func(k string) string { return env[k] })
	require.NoError(t, err)
	var b bytes.Buffer
	require.NoError(t, bases(&b, list, "perf-bench/nightly", "main", anchorSHA, "scripts/perf-anchor", now))
	assert.Equal(t, []string{"1", "2"}, pages)
	assert.Equal(t, "# weekly base: 3333333333, the green night #120 of perf-bench/nightly of 2026-12-08 04:31 UTC\n"+
		"weekly 3333333333333333333333333333333333333333\n"+
		"# anchor: 2222222222, of scripts/perf-anchor\n"+
		"anchor "+anchorSHA+"\n", b.String())

	// an API that fails fails the night: not a silent skip
	env["STRATIM_API_URL"] = "http://127.0.0.1:1"
	list, err = apiLister(func(k string) string { return env[k] })
	require.NoError(t, err)
	require.Error(t, bases(&b, list, "perf-bench/nightly", "main", anchorSHA, "scripts/perf-anchor", now))

	env["CI_REPO_ID"] = ""
	_, err = apiLister(func(k string) string { return env[k] })
	require.Error(t, err)
}

// TestReadAnchor reads the repository's anchor, and refuses a short one.
func TestReadAnchor(t *testing.T) {
	a, err := readAnchor("../../scripts/perf-anchor")
	require.NoError(t, err)
	assert.Regexp(t, sha, a)

	path := filepath.Join(t.TempDir(), "anchor")
	require.NoError(t, os.WriteFile(path, []byte("# the anchor\nabc123\n"), 0o644))
	_, err = readAnchor(path)
	require.ErrorContains(t, err, "not a whole commit")
}

// TestReadBasesUnknown refuses a base the gate has no width for.
func TestReadBasesUnknown(t *testing.T) {
	_, err := night(t, "nightly "+weeklySHA+"\n", map[string][]float64{"pr": noisy(100)})
	require.ErrorContains(t, err, `unknown base "nightly"`)
}
