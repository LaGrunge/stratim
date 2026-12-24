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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

func TestMedian(t *testing.T) {
	assert.Zero(t, median(nil))
	assert.Equal(t, 2.0, median([]float64{3, 1, 2}))
	assert.Equal(t, 2.5, median([]float64{4, 1, 2, 3}))
}

// TestMannWhitney tells samples apart that do not overlap, not those that
// do, nor samples too small.
func TestMannWhitney(t *testing.T) {
	a := []float64{100, 101, 99, 102, 100, 98, 101, 100, 99, 100}
	slower := []float64{130, 128, 131, 129, 132, 130, 127, 131, 130, 129}
	assert.Less(t, mannWhitney(a, slower), alpha, "apart")
	same := []float64{100, 99, 101, 100, 102, 98, 100, 101, 99, 100}
	assert.Greater(t, mannWhitney(a, same), alpha, "noise")
	assert.Equal(t, 1.0, mannWhitney(a[:3], slower[:3]), "too few to tell")
	assert.Equal(t, 1.0, mannWhitney([]float64{1, 1, 1, 1}, []float64{1, 1, 1, 1}), "all tied")
	// five runs a side, as the UI's: apart is told
	assert.Less(t, mannWhitney(a[:5], slower[:5]), alpha)
}

const benchOut = `goos: linux
BenchmarkBoardKept-32         	 9000000	       136.3 ns/op	       0 B/op	       0 allocs/op
BenchmarkHubFanOut-32        	    3000	    347806 ns/op	   71198 B/op	     203 allocs/op
BenchmarkBoardKept-32         	 9000000	       140.1 ns/op	       0 B/op	       0 allocs/op
PASS
`

func TestReadBench(t *testing.T) {
	runs, order, err := readBench(strings.NewReader(benchOut))
	require.NoError(t, err)
	assert.Equal(t, []string{"BenchmarkBoardKept", "BenchmarkHubFanOut"}, order)
	assert.Equal(t, []float64{136.3, 140.1}, runs["BenchmarkBoardKept"])
	assert.Equal(t, []float64{347806}, runs["BenchmarkHubFanOut"])
}

// TestBenchRegression: 30 % slower and not noise fails; 30 % slower by
// noise, 10 % slower, or new, does not.
func TestBenchRegression(t *testing.T) {
	ten := func(v ...float64) []float64 {
		var out []float64
		for range 2 {
			out = append(out, v...)
		}
		return out
	}
	values := map[string][]float64{
		"BenchmarkA": ten(100, 101, 99, 100, 102),
		"BenchmarkB": ten(100, 101, 99, 100, 102),
		"BenchmarkC": ten(100, 40, 160, 100, 30),
	}
	pr := map[string][]float64{
		"BenchmarkA": ten(130, 131, 129, 130, 132),
		"BenchmarkB": ten(110, 111, 109, 110, 112),
		"BenchmarkC": ten(130, 50, 170, 130, 40),
		"BenchmarkD": ten(1, 1, 1, 1, 1),
	}
	ms := benchMetrics([]measured{{name: baseMain, ratio: maxRatio, values: values}}, pr, []string{"BenchmarkA", "BenchmarkB", "BenchmarkC", "BenchmarkD"})
	require.Len(t, ms, 4)
	assert.True(t, ms[0].Failed(), "A: 30 %% slower")
	assert.False(t, ms[1].Failed(), "B: 10 %% slower")
	assert.False(t, ms[2].Failed(), "C: noise")
	assert.False(t, ms[3].Failed(), "D: new")
	assert.Nil(t, ms[3].Base)
}

// TestUI reads the runs of each side: medians, fps told as the time of a
// frame, the budgets of the pull request's runs.
func TestUI(t *testing.T) {
	dir := t.TempDir()
	write := func(side, run string, lines ...string) {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, side), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, side, run+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	}
	for i, v := range []string{"90", "92", "91", "93", "90"} {
		write("main", string(rune('a'+i)), `{"name":"open","value":`+v+`,"unit":"ms","budget":130}`, `{"name":"scroll-fps","value":60,"unit":"fps","budget":55}`)
	}
	for i, v := range []string{"120", "121", "119", "122", "120"} {
		write("pr", string(rune('a'+i)), `{"name":"open","value":`+v+`,"unit":"ms","budget":130}`, `{"name":"scroll-fps","value":50,"unit":"fps","budget":55}`)
	}
	out := filepath.Join(dir, "out")
	err := runUI([]string{"-main", filepath.Join(dir, "main"), "-pr", filepath.Join(dir, "pr"), "-out", out})
	require.ErrorIs(t, err, errFailed)
	ms, err := readMetrics(out)
	require.NoError(t, err)
	require.Len(t, ms, 2)
	assert.Equal(t, 120.0, ms[0].Value)
	assert.True(t, ms[0].Regressed(), "a third slower than main")
	assert.False(t, ms[0].OverBudget())
	assert.Equal(t, "scroll-frame", ms[1].Name)
	assert.Equal(t, "ms/frame", ms[1].Unit)
	assert.InDelta(t, 20.0, ms[1].Value, 0.01)
	assert.True(t, ms[1].OverBudget(), "under 55 fps")

	// a run without one of the measures: its test failed before it
	write("pr", "f", `{"name":"open","value":120,"unit":"ms","budget":130}`)
	err = runUI([]string{"-pr", filepath.Join(dir, "pr"), "-out", out})
	require.ErrorContains(t, err, "scroll-frame in 1 of 6 runs")
}

// TestUIWithoutBudget: a measure of budget 0 is held to main alone.
func TestUIWithoutBudget(t *testing.T) {
	dir := t.TempDir()
	run := func(pr ...string) (metric.Metric, error) {
		for side, values := range map[string][]string{"main": {"52", "50", "53", "51", "52"}, "pr": pr} {
			require.NoError(t, os.MkdirAll(filepath.Join(dir, side), 0o755))
			for i, v := range values {
				line := `{"name":"scroll-fps","value":` + v + `,"unit":"fps","budget":0}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, side, string(rune('a'+i))+".jsonl"), []byte(line+"\n"), 0o644))
			}
		}
		out := filepath.Join(dir, "out")
		err := runUI([]string{"-as-main", "-main", filepath.Join(dir, "main"), "-pr", filepath.Join(dir, "pr"), "-out", out})
		ms, rerr := readMetrics(out)
		require.NoError(t, rerr)
		require.Len(t, ms, 1)
		return ms[0], err
	}

	m, err := run("50", "51", "49", "52", "50")
	require.NoError(t, err)
	assert.Equal(t, "ok", verdict(m))
	assert.NotContains(t, line(m), "budget")

	m, err = run("38", "37", "39", "38", "36")
	require.ErrorIs(t, err, errFailed)
	assert.True(t, m.Regressed())
	assert.False(t, m.OverBudget())
}

// TestUIAsMain: with -as-main a measure over its budget as main is (the
// CI agent slow that run) passes, told so, and so does one over it by a
// little noise; over it where main is within it fails, and so does a
// regression past main, over budget or not.
func TestUIAsMain(t *testing.T) {
	dir := t.TempDir()
	write := func(side string, values ...string) {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, side), 0o755))
		for i, v := range values {
			line := `{"name":"open","value":` + v + `,"unit":"ms","budget":130}`
			require.NoError(t, os.WriteFile(filepath.Join(dir, side, string(rune('a'+i))+".jsonl"), []byte(line+"\n"), 0o644))
		}
	}
	run := func(main, pr []string) (metric.Metric, error) {
		require.NoError(t, os.RemoveAll(dir))
		write("main", main...)
		write("pr", pr...)
		out := filepath.Join(dir, "out")
		err := runUI([]string{"-as-main", "-main", filepath.Join(dir, "main"), "-pr", filepath.Join(dir, "pr"), "-out", out})
		ms, rerr := readMetrics(out)
		require.NoError(t, rerr)
		require.Len(t, ms, 1)
		return ms[0], err
	}

	slow := []string{"175", "181", "189", "178", "184"}
	m, err := run(slow, []string{"176", "180", "185", "177", "182"})
	require.NoError(t, err, "over budget as main: passes")
	assert.True(t, m.Excused())
	assert.Equal(t, "over budget as main", verdict(m))

	m, err = run([]string{"120", "121", "119", "122", "120"}, []string{"135", "136", "134", "137", "135"})
	require.ErrorIs(t, err, errFailed, "main within the budget, the pull request over it")
	assert.False(t, m.Excused())

	near := []string{"119", "137", "127", "124", "133"}
	m, err = run(near, []string{"128", "141", "135", "122", "138"})
	require.NoError(t, err, "main just within the budget, the pull request over it by noise")
	assert.False(t, m.Significant)
	assert.True(t, m.Excused())
	assert.Equal(t, "over budget, within noise", verdict(m))

	near = []string{"118", "145", "129", "121", "141"}
	_, err = run(near, []string{"119", "146", "141", "120", "144"})
	require.NoError(t, err, "within a tenth of main, 129, and of the budget")
	for name, c := range map[string]struct{ main, pr []string }{
		"over a tenth past the budget": {near, []string{"119", "150", "144", "120", "149"}},
		"far from main":                {[]string{"90", "94", "95", "150", "152"}, []string{"138", "140", "142", "143", "145"}},
		"too few runs of main to tell": {[]string{"124", "125", "126"}, []string{"133", "134", "135", "136", "137"}},
	} {
		m, err = run(c.main, c.pr)
		require.ErrorIs(t, err, errFailed, name)
		assert.False(t, m.Significant, name)
	}
	night := m
	night.Base, night.Value, night.Budget = new(float64), 131, 130
	*night.Base = 129
	night.Spread, night.BaseSpread = &metric.Spread{N: 5}, &metric.Spread{N: 5}
	assert.True(t, night.Excused())
	night.BaseName = "anchor"
	assert.False(t, night.Excused(), "a night tells small steps from noise")

	m, err = run(slow, []string{"230", "235", "228", "240", "232"})
	require.ErrorIs(t, err, errFailed, "a third slower than a slow main")
	assert.True(t, m.Regressed())
}

// TestWithSection puts a section in place of its old self, or in name
// order among the others.
func TestWithSection(t *testing.T) {
	b := withSection("", "server", section("server", nil, "", ""))
	assert.True(t, strings.HasPrefix(b, marker))
	b = withSection(b, "load", section("load", nil, "", ""))
	assert.Less(t, strings.Index(b, "### load"), strings.Index(b, "### server"), "in name order")
	b = withSection(b, "ui", section("ui", nil, "abc", ""))
	b = withSection(b, "server", section("server", nil, "def", "https://ci/p/1"))
	assert.Equal(t, 1, strings.Count(b, "### server"), "replaced")
	assert.Contains(t, b, "[def](https://ci/p/1)")
	assert.Less(t, strings.Index(b, "### server"), strings.Index(b, "### ui"))
}

// TestCommentUpsert makes the speed comment, then puts its sections in it.
func TestCommentUpsert(t *testing.T) {
	var mu sync.Mutex
	var comments []ghComment
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		var in struct {
			Body string `json:"body"`
		}
		switch {
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(append([]ghComment{{ID: 1, Body: "LGTM"}}, comments...))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/7/comments":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&in))
			comments = append(comments, ghComment{ID: 2, Body: in.Body})
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("{}"))
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/o/r/issues/comments/2":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&in))
			comments[0].Body = in.Body
			_, _ = w.Write([]byte("{}"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	gh := &github{api: srv.URL, token: "tok", repo: "o/r", client: srv.Client()}
	require.NoError(t, gh.upsert(t.Context(), "7", "server", section("server", nil, "", "")))
	require.NoError(t, gh.upsert(t.Context(), "7", "load", section("load", nil, "", "")))
	require.Len(t, comments, 1, "one comment")
	assert.Contains(t, comments[0].Body, "### server")
	assert.Contains(t, comments[0].Body, "### load")
}
