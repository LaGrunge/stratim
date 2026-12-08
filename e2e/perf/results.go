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

//go:build test && perf

package perf

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

// OutEnv names the directory the measures are written to, one JSON file a
// test, for the report in the pull request.
const OutEnv = "PERF_OUT"

// results are the measures of a test, checked against their budgets and
// written to OutEnv when it ends.
type results struct {
	t       *testing.T
	group   string
	mu      sync.Mutex
	metrics []metric.Metric
}

func newResults(t *testing.T, group string) *results {
	t.Helper()
	r := &results{t: t, group: group}
	t.Cleanup(r.write)
	return r
}

// add records a measure; over its budget, the test fails. A budget of 0 is
// none: the measure is only told.
func (r *results) add(name string, value float64, unit string, budget float64) {
	r.t.Helper()
	m := metric.Metric{Group: r.group, Name: name, Value: value, Unit: unit, Budget: budget}
	r.mu.Lock()
	r.metrics = append(r.metrics, m)
	r.mu.Unlock()
	r.t.Logf("PERF %s %.1f%s (budget %.0f%s)", name, value, unit, budget, unit)
	if budget > 0 {
		assert.LessOrEqual(r.t, value, budget, "%s over its budget", name)
	}
}

// ms records a duration in milliseconds.
func (r *results) ms(name string, d, budget time.Duration) {
	r.t.Helper()
	r.add(name, float64(d)/float64(time.Millisecond), "ms", float64(budget)/float64(time.Millisecond))
}

func (r *results) write() {
	dir := outDir(r.t)
	if dir == "" {
		return
	}
	require.NoError(r.t, os.MkdirAll(dir, 0o755))
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := json.MarshalIndent(metric.File{Metrics: r.metrics}, "", "  ")
	require.NoError(r.t, err)
	require.NoError(r.t, os.WriteFile(filepath.Join(dir, r.group+".json"), data, 0o600))
}

// percentile is the p-th percentile (0 < p ≤ 1) of the durations, by
// nearest rank; 0 of none.
func percentile(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	i := int(math.Ceil(float64(len(s))*p)) - 1
	return s[min(max(i, 0), len(s)-1)]
}

// outDir is the directory of OutEnv, none if unset; a relative one is of
// the module's root, as the scripts and CI give it, not of the package's
// directory go test runs in.
func outDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv(OutEnv)
	if dir == "" || filepath.IsAbs(dir) {
		return dir
	}
	root, err := filepath.Abs(".")
	require.NoError(t, err)
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return filepath.Join(root, dir)
		}
		parent := filepath.Dir(root)
		require.NotEqual(t, root, parent, "no go.mod above the package")
		root = parent
	}
}
