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
	thisSHA   = "3333333333333333333333333333333333333333"
	nightList = "cron perf-bench/nightly\nweekly " + weeklySHA + "\nanchor " + anchorSHA + "\n"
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

// even are eight runs of v: their median is v exactly, and a side of other
// values is told from them.
func even(v float64) []float64 {
	return []float64{v, v, v, v, v, v, v, v}
}

// benchFile writes runs of BenchmarkBoardKept as go test -bench prints them.
func benchFile(t *testing.T, path string, values []float64) {
	t.Helper()
	var b strings.Builder
	for _, v := range values {
		fmt.Fprintf(&b, "BenchmarkBoardKept-8   \t 1000000\t %g ns/op\t 0 B/op\t 0 allocs/op\n", v)
	}
	require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))
}

// nightEnv is what a night's pipeline tells perfreport.
func nightEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CI_COMMIT_SHA", thisSHA)
	t.Setenv("CI_REPO", "lagrunge/stratim")
	t.Setenv("CI_PIPELINE_NUMBER", "812")
	t.Setenv("CI_PIPELINE_CREATED", "1765773000") // 2025-12-15 04:30 UTC
	t.Setenv("CI_MACHINE", "agent-1")
}

// night runs perfreport bench -runs over the list of bases, the runs of
// each given (nil: none written), as perf-bench.sh leaves them; it returns
// the series written and the error.
func night(t *testing.T, list string, runs map[string][]float64) ([]metric.Point, error) {
	t.Helper()
	nightEnv(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bases"), []byte(list), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "params"), []byte("count=8\nbenchtime=1s\nscale=\n"), 0o644))
	for side, values := range runs {
		if values != nil {
			benchFile(t, filepath.Join(dir, side+".txt"), values)
		}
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

// firstLine is the first line of the error, the step's failure cause.
func firstLine(err error) string {
	first, _, _ := strings.Cut(err.Error(), "\n")
	return first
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

	ps, err := night(t, nightList, map[string][]float64{"pr": noisy(v[3]), "weekly": noisy(v[0]), "anchor": noisy(v[0])})
	require.ErrorIs(t, err, errFailed, "the night of the three merges")
	assert.Equal(t, "BoardKept failed: 21.4 % slower than the weekly base 1111111111, 121 ns/op against 100 ns/op, more than the 20.0 % allowed", firstLine(err))
	assert.NotContains(t, err.Error(), "anchor", "within the anchor's gate")
	require.Len(t, ps, 1, "a point a measure")
	p := ps[0]
	assert.Equal(t, "BoardKept", p.Name)
	assert.Equal(t, thisSHA, p.Commit)
	assert.Equal(t, "lagrunge/stratim", p.Repo)
	assert.Equal(t, int64(812), p.Pipeline)
	assert.Equal(t, "perf-bench/nightly", p.Cron)
	assert.Equal(t, "agent-1", p.Machine)
	assert.Equal(t, "2025-12-15T04:30:00Z", p.At, "when the pipeline was made")
	assert.Equal(t, map[string]string{"count": "8", "benchtime": "1s"}, p.Params, "an empty parameter left out")
	assert.InDelta(t, v[3], p.Value, 1)
	assert.Equal(t, 8, p.Spread.N)
	assert.Less(t, p.Spread.P25, p.Spread.P75)
	assert.True(t, p.Bases[baseWeekly].Regressed)
	assert.Equal(t, weeklySHA, p.Bases[baseWeekly].Commit)
	assert.Equal(t, 8, p.Bases[baseWeekly].Spread.N)
	assert.InDelta(t, maxRatio, p.Bases[baseWeekly].MaxRatio, 1e-9)
	assert.False(t, p.Bases[baseAnchor].Regressed)
	assert.InDelta(t, anchorRatio, p.Bases[baseAnchor].MaxRatio, 1e-9)
	assert.Empty(t, p.Missing)

	// past the anchor's gate too: told against it
	_, err = night(t, nightList, map[string][]float64{"pr": noisy(150), "weekly": noisy(140), "anchor": noisy(100)})
	require.ErrorIs(t, err, errFailed)
	assert.Contains(t, err.Error(), "BoardKept failed: 50.0 % slower than the anchor 2222222222")
	assert.NotContains(t, err.Error(), "weekly", "7 % from the weekly base")

	ps, err = night(t, nightList, map[string][]float64{"pr": noisy(100), "weekly": noisy(100), "anchor": noisy(100)})
	require.NoError(t, err, "main against itself")
	require.Len(t, ps, 1)
	assert.Len(t, ps[0].Bases, 2)
}

// TestNightGateBounds: at the gate a measure passes, just past it fails,
// and the line reads more than the gate.
func TestNightGateBounds(t *testing.T) {
	for _, tt := range []struct {
		weekly, anchor, pr float64
		fails              string
	}{
		{weekly: 100, anchor: 100, pr: 120},
		{weekly: 100, anchor: 100, pr: 120.04, fails: "BoardKept failed: 20.1 % slower than the weekly base 1111111111, 120 ns/op against 100 ns/op, more than the 20.0 % allowed"},
		{weekly: 140, anchor: 100, pr: 140},
		{weekly: 140, anchor: 100, pr: 140.04, fails: "BoardKept failed: 40.1 % slower than the anchor 2222222222, 140 ns/op against 100 ns/op, more than the 40.0 % allowed"},
	} {
		_, err := night(t, nightList, map[string][]float64{"pr": even(tt.pr), "weekly": even(tt.weekly), "anchor": even(tt.anchor)})
		if tt.fails == "" {
			require.NoErrorf(t, err, "%v at the gate", tt.pr)
			continue
		}
		require.ErrorIsf(t, err, errFailed, "%v past the gate", tt.pr)
		assert.Equal(t, tt.fails, firstLine(err))
	}
}

// TestNightNoWeekly: without a green night a week old the night has the
// anchor only, and warns, in the list, the report and the series.
func TestNightNoWeekly(t *testing.T) {
	now := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	none := func(woodpecker.PipelineFindOptions) (*woodpecker.PipelinePage, error) {
		return &woodpecker.PipelinePage{}, nil
	}
	var told bytes.Buffer
	l, err := nightBases(&told, none, "42", "perf-bench/nightly", "main", anchorSHA, "scripts/perf-anchor", now)
	require.NoError(t, err)
	assert.Equal(t, "warning: no weekly base: no green night of perf-bench/nightly on main a week old or older; the night compares with the anchor only\n"+
		"anchor: 2222222222, of scripts/perf-anchor\n", told.String())
	var list bytes.Buffer
	require.NoError(t, l.write(&list))
	assert.Equal(t, "cron perf-bench/nightly\nnone weekly no green night of perf-bench/nightly on main a week old or older\nanchor "+anchorSHA+"\n", list.String())

	ps, err := night(t, list.String(), map[string][]float64{"pr": noisy(110), "anchor": noisy(100)})
	require.NoError(t, err)
	require.Len(t, ps, 1)
	assert.Len(t, ps[0].Bases, 1)
	assert.Contains(t, ps[0].Bases, baseAnchor)
	assert.Equal(t, map[string]string{"weekly": "no weekly base: no green night of perf-bench/nightly on main a week old or older"}, ps[0].Missing)

	// a night without the API fails: the weekly gate is never lost unsaid
	t.Setenv("STRATIM_API_URL", "")
	err = runBases([]string{"-night", "-cron", "perf-bench/nightly", "-anchor", "../../scripts/perf-anchor", "-out", filepath.Join(t.TempDir(), "bases")})
	require.ErrorContains(t, err, "STRATIM_API_URL")
}

// TestNightBaseMissing: a base listed that measured nothing fails the
// night, naming it; a measure a base lacks is told, and kept in the series.
func TestNightBaseMissing(t *testing.T) {
	_, err := night(t, nightList, map[string][]float64{"pr": noisy(100), "anchor": noisy(100)})
	require.ErrorContains(t, err, "the weekly base 1111111111 measured nothing")

	nightEnv(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bases"), []byte(nightList), 0o644))
	benchFile(t, filepath.Join(dir, "anchor.txt"), noisy(100))
	benchFile(t, filepath.Join(dir, "weekly.txt"), noisy(100))
	both := "BenchmarkBoardKept-8 1000 100 ns/op\nBenchmarkNew-8 1000 50 ns/op\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pr.txt"), []byte(strings.Repeat(both, 8)), 0o644))
	out := filepath.Join(dir, "out")
	require.NoError(t, runBench([]string{"-runs", dir, "-out", out}))
	data, err := os.ReadFile(filepath.Join(out, "bench-series.jsonl"))
	require.NoError(t, err)
	assert.Contains(t, string(data), `"missing":{"anchor":"the base has no such measure","weekly":"the base has no such measure"}`)
}

// TestBaseList refuses a list that is not whole.
func TestBaseList(t *testing.T) {
	l, err := parseBaseList(strings.NewReader(nightList))
	require.NoError(t, err)
	assert.True(t, l.night)
	assert.Equal(t, "perf-bench/nightly", l.cron)
	require.Len(t, l.bases, 2)

	l, err = parseBaseList(strings.NewReader("main " + weeklySHA + "\n"))
	require.NoError(t, err)
	assert.False(t, l.night)

	l, err = parseBaseList(strings.NewReader("cron c\nnone anchor gone\nweekly " + weeklySHA + "\n"))
	require.NoError(t, err, "an anchor told why not")
	assert.Equal(t, "gone", l.absent[baseAnchor])

	for list, want := range map[string]string{
		"weekly\n":        "not a whole commit",
		"weekly abc123\n": "not a whole commit",
		"weekly " + weeklySHA + "\nweekly " + anchorSHA:   "the weekly base twice",
		"none weekly gone\nweekly " + weeklySHA:           "the weekly base twice",
		"main " + weeklySHA + "\nanchor " + anchorSHA:     "main, a pull request's base, with a night's",
		"nightly " + weeklySHA:                            `unknown base "nightly"`,
		"none weekly\nanchor " + anchorSHA:                "why?",
		"cron a\ncron b\nanchor " + anchorSHA:             "one cron",
		"cron perf-bench/nightly\nnone weekly no night\n": "no base",
		"none main gone\nanchor " + anchorSHA:             "want weekly or anchor",
		"weekly " + weeklySHA + "\nanchor " + anchorSHA:   "without its cron",
		"cron c\nweekly " + weeklySHA:                     "without its anchor",
		"cron c\nmain " + weeklySHA:                       "a cron with main",
	} {
		_, err := parseBaseList(strings.NewReader(list))
		assert.ErrorContainsf(t, err, want, "%q", list)
	}
}

// TestWeeklyFromAPI reads the green nights from a fake API v2: the newest
// of the cron a week old, past a newer night, a night of another cron the
// server should have left out, and a page boundary.
func TestWeeklyFromAPI(t *testing.T) {
	now := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	night := func(number int64, cron, commit string, at time.Time) woodpecker.PipelineView {
		return woodpecker.PipelineView{Number: number, Trigger: "cron", Status: "success", Branch: "main", Cron: cron, Commit: commit, CreatedAt: at}
	}
	week := now.Add(-7 * 24 * time.Hour).Add(time.Minute) // its cron started a minute late
	var cursors []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		assert.Equal(t, "/api/v2/pipelines", r.URL.Path)
		q := r.URL.Query()
		assert.Equal(t, "42", q.Get("repo"))
		assert.Equal(t, "perf-bench/nightly", q.Get("cron"))
		assert.Equal(t, "main", q.Get("branch"))
		assert.Equal(t, "cron", q.Get("event"))
		assert.Equal(t, "success", q.Get("status"))
		cursors = append(cursors, q.Get("cursor"))
		var page woodpecker.PipelinePage
		switch q.Get("cursor") {
		case "":
			// a night of a day ago, and one of another cron, which the server
			// should not have sent: neither is the base
			page.Items = []woodpecker.PipelineView{
				night(130, "perf-bench/nightly", thisSHA, now.Add(-24*time.Hour)),
				night(129, "synthetic-check/nightly", anchorSHA, week.Add(-time.Hour)),
			}
			page.NextCursor = "129"
		case "129":
			page.Items = []woodpecker.PipelineView{night(120, "perf-bench/nightly", weeklySHA, week), night(110, "perf-bench/nightly", anchorSHA, week.Add(-7*24*time.Hour))}
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer srv.Close()

	env := map[string]string{"STRATIM_API_URL": srv.URL + "/", "STRATIM_API_TOKEN": "tok", "CI_REPO_ID": "42"}
	find, repo, err := apiFinder(func(k string) string { return env[k] })
	require.NoError(t, err)
	var told bytes.Buffer
	l, err := nightBases(&told, find, repo, "perf-bench/nightly", "main", anchorSHA, "scripts/perf-anchor", now)
	require.NoError(t, err)
	assert.Equal(t, []string{"", "129"}, cursors)
	assert.Equal(t, "weekly base: 1111111111, the green night #120 of perf-bench/nightly of 2026-12-08 04:31 UTC\n"+
		"anchor: 2222222222, of scripts/perf-anchor\n", told.String())
	var list bytes.Buffer
	require.NoError(t, l.write(&list))
	assert.Equal(t, nightList, list.String())

	// an API that fails fails the night: not a silent skip
	env["STRATIM_API_URL"] = "http://127.0.0.1:1"
	find, repo, err = apiFinder(func(k string) string { return env[k] })
	require.NoError(t, err)
	_, err = nightBases(&told, find, repo, "perf-bench/nightly", "main", anchorSHA, "scripts/perf-anchor", now)
	require.Error(t, err)

	env["CI_REPO_ID"] = ""
	_, _, err = apiFinder(func(k string) string { return env[k] })
	require.ErrorContains(t, err, "CI_REPO_ID not set")
}

// TestWeeklyPageCap: a search that runs out of pages says so, not that
// there is none.
func TestWeeklyPageCap(t *testing.T) {
	now := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	pages := 0
	recent := func(woodpecker.PipelineFindOptions) (*woodpecker.PipelinePage, error) {
		pages++
		return &woodpecker.PipelinePage{
			Items:      []woodpecker.PipelineView{{Trigger: "cron", Status: "success", Branch: "main", Cron: "c", Commit: thisSHA, CreatedAt: now}},
			NextCursor: "1",
		}, nil
	}
	week, why, err := weekly(recent, "42", "c", "main", now)
	require.NoError(t, err)
	assert.Nil(t, week)
	assert.Equal(t, basesMaxPages, pages)
	assert.Equal(t, "no green night of c on main a week old or older within its newest 1000 green nights", why)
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

// TestDrift: an exact tenth reads as it is; past it, a tenth more.
func TestDrift(t *testing.T) {
	for ratio, want := range map[float64]string{
		130.0 / 100: "30.0", 150.0 / 100: "50.0", 1.2: "20.0", 1.4: "40.0", 120.04 / 100: "20.1", 1.2141: "21.5",
	} {
		assert.Equalf(t, want, drift(ratio), "%v", ratio)
	}
}

// TestQuantile: between the nearest two.
func TestQuantile(t *testing.T) {
	for _, tt := range []struct {
		v    []float64
		q    float64
		want float64
	}{
		{nil, 0.5, 0},
		{[]float64{5}, 0.25, 5},
		{[]float64{1, 2}, 0.25, 1.25},
		{[]float64{8, 1, 2, 3, 4, 5, 6, 7}, 0.25, 2.75},
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8}, 0.75, 6.25},
	} {
		assert.InDeltaf(t, tt.want, quantile(tt.v, tt.q), 1e-12, "%v at %v", tt.v, tt.q)
	}
}

// TestNightIdentity: the commit is required, a number or time that does
// not parse is an error, one not told is left out.
func TestNightIdentity(t *testing.T) {
	now := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	l := baseList{night: true, cron: "c"}
	env := map[string]string{"CI_COMMIT_SHA": thisSHA}
	getenv := func(k string) string { return env[k] }
	id, err := nightIdentity(l, t.TempDir(), getenv, now)
	require.NoError(t, err, "numbers not told")
	assert.Equal(t, now, id.at)
	assert.Zero(t, id.pipeline)

	for k, v := range map[string]string{"CI_PIPELINE_NUMBER": "x", "CI_PIPELINE_CREATED": "x", "CI_COMMIT_SHA": ""} {
		env = map[string]string{"CI_COMMIT_SHA": thisSHA, k: v}
		_, err := nightIdentity(l, t.TempDir(), getenv, now)
		assert.ErrorContainsf(t, err, k, "%s=%q", k, v)
	}
}

// TestReadParams: key=value lines; another line is an error naming it.
func TestReadParams(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "params")
	require.NoError(t, os.WriteFile(path, []byte("count=8\n\nscale=\n"), 0o644))
	params, err := readParams(path)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"count": "8"}, params)
	for _, bad := range []string{"count 8\n", "=8\n"} {
		require.NoError(t, os.WriteFile(path, []byte("count=8\n"+bad), 0o644))
		_, err := readParams(path)
		assert.ErrorContainsf(t, err, "params:2", "%q", bad)
	}
	params, err = readParams(filepath.Join(dir, "none"))
	require.NoError(t, err)
	assert.Nil(t, params)
}

// TestWeeklyCutoff: a night at the cutoff is the base, one a second newer
// is not, and one whose time is not told is not either.
func TestWeeklyCutoff(t *testing.T) {
	now := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	cutoff := now.Add(-weeklyAge)
	at := func(created time.Time) findPipelines {
		return func(woodpecker.PipelineFindOptions) (*woodpecker.PipelinePage, error) {
			return &woodpecker.PipelinePage{Items: []woodpecker.PipelineView{{
				Number: 7, Trigger: "cron", Status: "success", Branch: "main", Cron: "c", Commit: weeklySHA, CreatedAt: created,
			}}}, nil
		}
	}
	week, _, err := weekly(at(cutoff), "42", "c", "main", now)
	require.NoError(t, err)
	require.NotNil(t, week, "at the cutoff")
	for name, created := range map[string]time.Time{"a second newer": cutoff.Add(time.Second), "no time": {}} {
		week, why, err := weekly(at(created), "42", "c", "main", now)
		require.NoError(t, err)
		assert.Nil(t, week, name)
		assert.Equal(t, "no green night of c on main a week old or older", why, name)
	}
}

// TestRunWithoutBase: a pull request's run without -main has no base, and
// tells no measure missing.
func TestRunWithoutBase(t *testing.T) {
	dir := t.TempDir()
	benchFile(t, filepath.Join(dir, "pr.txt"), noisy(100))
	stdout := captureStdout(t, func() {
		require.NoError(t, runBench([]string{"-pr", filepath.Join(dir, "pr.txt"), "-out", filepath.Join(dir, "out")}))
	})
	assert.NotContains(t, stdout, "no such measure")
	ms, err := readMetrics(filepath.Join(dir, "out"))
	require.NoError(t, err)
	require.Len(t, ms, 1)
	assert.Nil(t, ms[0].Base)
	assert.Empty(t, ms[0].BaseName)
}

// TestVerdictKept: a run whose measures cannot be written still tells
// what failed.
func TestVerdictKept(t *testing.T) {
	dir := t.TempDir()
	benchFile(t, filepath.Join(dir, "main.txt"), noisy(100))
	benchFile(t, filepath.Join(dir, "pr.txt"), noisy(150))
	blocked := filepath.Join(dir, "blocked")
	require.NoError(t, os.WriteFile(blocked, nil, 0o644))
	err := runBench([]string{"-main", filepath.Join(dir, "main.txt"), "-pr", filepath.Join(dir, "pr.txt"), "-out", filepath.Join(blocked, "out")})
	require.ErrorIs(t, err, errFailed)
	assert.Contains(t, err.Error(), "BoardKept failed: 50.0 % slower than main")
	assert.Contains(t, err.Error(), "not a directory")
}

// captureStdout is what f prints.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	saved := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		var b bytes.Buffer
		_, _ = b.ReadFrom(r)
		done <- b.String()
	}()
	defer func() { os.Stdout = saved }()
	f()
	w.Close()
	return <-done
}
