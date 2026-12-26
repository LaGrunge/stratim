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
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/docker"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// The testdata responses have the shape of a real API response (pipeline 27
// of this repository, personal fields cleared) with the synthetic workflows'
// names and times; the synthetic-check workflow itself is still running in
// them, as it is when the step reads its own pipeline.
const budgetsFile = "../../.woodpecker/synthetic/budgets.json"

func budgets(t *testing.T) Budgets {
	t.Helper()
	b, err := LoadBudgets(budgetsFile)
	require.NoError(t, err)
	return b
}

func saved(t *testing.T, name string) *woodpecker.Pipeline {
	t.Helper()
	p, err := fileSource("testdata/" + name + ".json")()
	require.NoError(t, err)
	return p
}

func failedChecks(results []Result) map[string]string {
	out := make(map[string]string)
	for _, r := range results {
		if !r.OK {
			out[r.Check] = r.Value
		}
	}
	return out
}

func TestCheckSavedResponses(t *testing.T) {
	for name, want := range map[string]map[string]string{
		"pass": {},
		"sequential": {
			"overlap [synthetic-parallel-a synthetic-parallel-b]": "ran one after another",
		},
		"slow_and_failed": {
			"synthetic-logs time":   "900s",
			"synthetic-tests state": "failure",
		},
		"stuck": {
			"queue wait":           "700s",
			"pipeline":             "not finished",
			"synthetic-logs":       "not finished: running",
			"synthetic-tests":      "did not run: pending",
			"synthetic-parallel-b": "missing",
			"synthetic-stall":      "missing",
			"overlap [synthetic-parallel-a synthetic-parallel-b]": "synthetic-parallel-b did not run",
			"synthetic-timeout":                  "missing",
			"synthetic-timeout/hang state":       "missing",
			"synthetic-timeout/hang ended after": "missing",
			"synthetic-timeout/after":            "missing",
			"synthetic-timeout/report":           "missing",
		},
		// the step that runs into its timeout ended 71s after it started,
		// one second over its timeout and the kill's margin
		"timeout_late": {"synthetic-timeout/hang ended after": "71s"},
		// it failed by itself, long before its timeout, as if it had none
		"timeout_wrong_state": {
			"synthetic-timeout/hang state":       "failure",
			"synthetic-timeout/hang ended after": "2s",
		},
		// no finalizer ran after it
		"timeout_no_finalizer": {"synthetic-timeout/report": "missing"},
	} {
		t.Run(name, func(t *testing.T) {
			results := Check(saved(t, name), budgets(t))
			assert.Equal(t, want, failedChecks(results))
			assert.Equal(t, len(want) > 0, Failed(results))
		})
	}
}

// tiny builds a pipeline created at 0 with the given workflows.
func tiny(workflows ...*woodpecker.Workflow) *woodpecker.Pipeline {
	return &woodpecker.Pipeline{Number: 1, Workflows: workflows}
}

func wf(name, state string, started, stopped int64) *woodpecker.Workflow {
	return &woodpecker.Workflow{Name: name, State: state, Started: started, Stopped: stopped}
}

var tinyBudgets = Budgets{
	MaxQueueWaitSeconds: 10,
	MaxPipelineSeconds:  100,
	Workflows: map[string]WorkflowBudget{
		"a": {State: "success", MaxSeconds: 50},
		"b": {State: "success", MaxSeconds: 50},
	},
	Overlapping: [][]string{{"a", "b"}},
}

func TestCheckBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b *woodpecker.Workflow
		want map[string]string
	}{
		{"exactly on every budget", wf("a", "success", 10, 60), wf("b", "success", 50, 100), make(map[string]string)},
		{"queue wait one over", wf("a", "success", 11, 60), wf("b", "success", 50, 100), map[string]string{"queue wait": "11s"}},
		{"pipeline one over", wf("a", "success", 10, 60), wf("b", "success", 51, 101), map[string]string{"pipeline": "101s"}},
		{"workflow one over", wf("a", "success", 10, 61), wf("b", "success", 50, 100), map[string]string{"a time": "51s"}},
		{"overlap of one second", wf("a", "success", 10, 51), wf("b", "success", 50, 90), make(map[string]string)},
		{"one ends as the other starts", wf("a", "success", 10, 50), wf("b", "success", 50, 90), map[string]string{
			"overlap [a b]": "ran one after another",
		}},
		{"identical runs", wf("a", "success", 10, 50), wf("b", "success", 10, 50), make(map[string]string)},
		{"killed before it started", wf("a", "killed", 0, 40), wf("b", "success", 10, 50), map[string]string{
			"a": "did not run: killed", "overlap [a b]": "a did not run",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, failedChecks(Check(tiny(tc.a, tc.b), tinyBudgets)))
		})
	}
}

func TestCheckNoWorkflows(t *testing.T) {
	assert.Equal(t, map[string]string{
		"queue wait": "nothing started", "pipeline": "not finished",
		"a": "missing", "b": "missing", "overlap [a b]": "a did not run",
	}, failedChecks(Check(tiny(), tinyBudgets)))
}

func TestLoadBudgetsRejects(t *testing.T) {
	for name, content := range map[string]string{
		"unknown field":    `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_second":5}}}`,
		"zero budget":      `{"max_queue_wait_seconds":0,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}}}`,
		"no workflows":     `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1}`,
		"no state":         `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"max_seconds":5}}}`,
		"group of one":     `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},"overlapping":[["a"]]}`,
		"unknown in group": `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},"overlapping":[["a","z"]]}`,
		"log of unknown":   `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},"logs":[{"workflow":"z","step":"s","lines":1}]}`,
		"log of no step":   `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},"logs":[{"workflow":"a","lines":1}]}`,
		"log of no lines":  `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},"logs":[{"workflow":"a","step":"s"}]}`,
		"timeout of unknown": `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},` +
			`"timeouts":[{"workflow":"z","step":"s","timeout_seconds":1,"max_kill_seconds":1,"after":"n","finalizer":"f","pipeline_status":"success"}]}`,
		"timeout of no finalizer": `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},` +
			`"timeouts":[{"workflow":"a","step":"s","timeout_seconds":1,"max_kill_seconds":1,"after":"n","pipeline_status":"success"}]}`,
		"timeout of no kill margin": `{"max_queue_wait_seconds":1,"max_pipeline_seconds":1,"workflows":{"a":{"state":"success","max_seconds":5}},` +
			`"timeouts":[{"workflow":"a","step":"s","timeout_seconds":1,"after":"n","finalizer":"f","pipeline_status":"success"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "budgets.json")
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			_, err := LoadBudgets(path)
			assert.Error(t, err)
		})
	}
}

func TestRunReplaysSavedResponse(t *testing.T) {
	var out bytes.Buffer
	failed, err := runMain(budgetsFile, "testdata/slow_and_failed.json", nil, &out)
	require.NoError(t, err)
	assert.True(t, failed)
	assert.Contains(t, out.String(), "pipeline #100")
	assert.Regexp(t, `synthetic-logs time\s+900s\s+600s\s+OVER`, out.String())
	assert.Contains(t, out.String(), "logs, objectives and stalls not checked: no API")
}

func TestExitCode(t *testing.T) {
	assert.Equal(t, 0, exitCode(false, nil))
	assert.Equal(t, 1, exitCode(true, nil))
	assert.Equal(t, 2, exitCode(false, assert.AnError))
	assert.Equal(t, 2, exitCode(true, assert.AnError), "an error wins over a broken budget")
}

func TestAPIConfigFromEnv(t *testing.T) {
	_, err := apiConfigFromEnv(func(string) string { return "" })
	assert.EqualError(t, err, "missing STRATIM_API_URL, STRATIM_API_TOKEN, CI_REPO_ID, CI_PIPELINE_NUMBER")

	env := map[string]string{"STRATIM_API_URL": "http://x", "STRATIM_API_TOKEN": "t", "CI_REPO_ID": "7", "CI_PIPELINE_NUMBER": "x"}
	_, err = apiConfigFromEnv(func(k string) string { return env[k] })
	assert.ErrorContains(t, err, "CI_PIPELINE_NUMBER")

	env["CI_PIPELINE_NUMBER"] = "100"
	cfg, err := apiConfigFromEnv(func(k string) string { return env[k] })
	require.NoError(t, err)
	assert.Equal(t, apiConfig{URL: "http://x", Token: "t", Repo: 7, Number: 100}, cfg)
}

func TestAPISource(t *testing.T) {
	pass, err := os.ReadFile("testdata/pass.json")
	require.NoError(t, err)
	responses := map[string]func(http.ResponseWriter){
		"/api/repos/7/pipelines/100": func(w http.ResponseWriter) { _, _ = w.Write(pass) },
		"/api/repos/7/pipelines/101": func(w http.ResponseWriter) { _, _ = w.Write([]byte("{not json")) },
		"/api/repos/7/pipelines/102": func(w http.ResponseWriter) { http.Error(w, "boom", http.StatusInternalServerError) },
		"/api/repos/7/pipelines/103": func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"number":103,"workflows":[]}`)) },
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		respond, ok := responses[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		respond(w)
	}))
	defer server.Close()
	get := func(token string, number int64) (*woodpecker.Pipeline, error) {
		return apiSource(apiConfig{URL: server.URL + "/", Token: token, Repo: 7, Number: number})()
	}

	p, err := get("secret", 100)
	require.NoError(t, err)
	assert.Equal(t, int64(100), p.Number)
	assert.Len(t, p.Workflows, 7)
	assert.False(t, Failed(Check(p, budgets(t))), "the saved passing run passes through the API too")

	for number, want := range map[int64]string{101: "invalid character", 102: "boom", 104: "404"} {
		_, err := get("secret", number)
		assert.ErrorContainsf(t, err, want, "pipeline %d", number)
	}
	_, err = get("wrong", 100)
	assert.ErrorContains(t, err, "forbidden")

	empty, err := get("secret", 103)
	require.NoError(t, err)
	assert.True(t, Failed(Check(empty, budgets(t))), "a pipeline without workflows breaks every budget")
}

// TestSyntheticWorkflowsMatchBudgets keeps the budgets and the synthetic
// workflows of .woodpecker/synthetic.jsonnet together, as the server renders
// them.
func TestSyntheticWorkflowsMatchBudgets(t *testing.T) {
	var configs []*jsonnet.File
	for _, pattern := range []string{"*.jsonnet", "*.libsonnet"} {
		matches, err := filepath.Glob(filepath.Join("../../.woodpecker", pattern))
		require.NoError(t, err)
		for _, m := range matches {
			data, err := os.ReadFile(m)
			require.NoError(t, err)
			configs = append(configs, &jsonnet.File{Name: ".woodpecker/" + filepath.Base(m), Data: data})
		}
	}
	rendered, err := jsonnet.Expand(configs)
	require.NoError(t, err)

	workflows := make(map[string]*yaml_types.Workflow)
	raw := make(map[string]string)
	var names []string
	for _, f := range rendered {
		name := jsonnet.WorkflowName(f.Name)
		if !strings.HasPrefix(name, "synthetic-") {
			continue
		}
		w, err := yaml.ParseBytes(f.Data)
		require.NoError(t, err, name)
		workflows[name], raw[name] = w, string(f.Data)
		if name != "synthetic-check" {
			names = append(names, name)
		}
	}
	require.Contains(t, workflows, "synthetic-check")

	var budgeted []string
	for name := range budgets(t).Workflows {
		budgeted = append(budgeted, name)
	}
	assert.ElementsMatch(t, names, budgeted, "budgets.json against the synthetic workflows")
	var deps []string
	for _, d := range workflows["synthetic-check"].DependsOn {
		deps = append(deps, d.Name)
	}
	assert.ElementsMatch(t, names, deps, "synthetic-check depends on every other")
	// its cron runs it and what it depends on: all of them
	require.Contains(t, workflows["synthetic-check"].Crons, "nightly", "synthetic-check declares the nightly cron")
	assert.Equal(t, "0 3 * * *", workflows["synthetic-check"].Crons["nightly"].Schedule)

	for name, w := range workflows {
		var cron, manual bool
		for _, c := range w.When.Constraints {
			cron = cron || (slices.Contains(c.Event, "cron") && slices.Equal(c.Cron.Include, []string{"synthetic-check/nightly"}))
			manual = manual || (slices.Contains(c.Event, "manual") && c.Evaluate == `TASK == "synthetic"`)
		}
		assert.Truef(t, cron, "%s runs on the synthetic cron", name)
		assert.Truef(t, manual, "%s runs on a manual TASK=synthetic", name)
	}

	assert.Equal(t, raw["synthetic-parallel-a"], raw["synthetic-parallel-b"], "the parallel workflows must stay identical")

	for _, l := range budgets(t).Logs {
		w, ok := workflows[l.Workflow]
		require.Truef(t, ok, "log budget of unknown workflow %s", l.Workflow)
		var found bool
		for _, step := range w.Steps.ContainerList {
			if step.Name == l.Step {
				found = true
				assert.Equalf(t, fmt.Sprint(l.Lines), fmt.Sprint(step.Environment["LINES"]), "%s writes the %d lines its log budget expects", l.Workflow, l.Lines)
			}
		}
		assert.Truef(t, found, "%s has the step %s", l.Workflow, l.Step)
	}

	require.NotEmpty(t, budgets(t).Timeouts)
	for _, b := range budgets(t).Timeouts {
		w, ok := workflows[b.Workflow]
		require.Truef(t, ok, "timeout budget of unknown workflow %s", b.Workflow)
		steps := make(map[string]*yaml_types.Container)
		var order []string
		for _, step := range w.Steps.ContainerList {
			steps[step.Name] = step
			order = append(order, step.Name)
		}
		require.Containsf(t, steps, b.Step, "%s has the step %s", b.Workflow, b.Step)
		require.Containsf(t, steps, b.After, "%s has the step %s", b.Workflow, b.After)
		require.Containsf(t, steps, b.Finalizer, "%s has the step %s", b.Workflow, b.Finalizer)
		hang, after, final := steps[b.Step], steps[b.After], steps[b.Finalizer]
		assert.Equal(t, time.Duration(b.TimeoutSeconds)*time.Second, time.Duration(hang.Timeout), "the step's timeout is the budget's")
		assert.Equal(t, "ignore", hang.Failure, "its timeout must not fail the workflow, or the pipeline")
		assert.False(t, hang.OnFinish || after.OnFinish, "only the finalizer is one")
		assert.True(t, final.OnFinish, "the finalizer is one")
		assert.Less(t, slices.Index(order, b.Step), slices.Index(order, b.After), "the after step comes after it")
		assert.Empty(t, after.DependsOn, "the after step runs after it, without depending on it")
		assert.Empty(t, final.When.Constraints, "the finalizer runs whatever the outcome")
		// the kill budget counts on the docker backend's stop grace
		assert.Equal(t, map[string]string{"backend": "docker", "platform": "linux/amd64", "size": "small"}, w.Labels, "%s runs on docker agents", b.Workflow)
	}

	// it must not take an agent the parallel pair needs at once
	var timeoutDeps []string
	for _, d := range workflows["synthetic-timeout"].DependsOn {
		timeoutDeps = append(timeoutDeps, d.Name)
	}
	assert.ElementsMatch(t, budgets(t).Overlapping[0], timeoutDeps, "synthetic-timeout waits for the parallel pair")
}

// TestKillBudgetCoversStopGrace: the step that runs into its timeout ignores
// SIGTERM, so the docker backend kills it only after its stop grace; the
// kill budget must hold that grace and the time to start, kill and report.
func TestKillBudgetCoversStopGrace(t *testing.T) {
	const headroom = 10 // seconds: the pull, the kill, the report
	var grace int64
	for _, f := range docker.Flags {
		if f, ok := f.(*cli.Int64Flag); ok && f.Name == "backend-docker-stop-timeout" {
			grace = f.Value
		}
	}
	require.Positive(t, grace, "the docker backend's default stop timeout")
	for _, b := range budgets(t).Timeouts {
		assert.GreaterOrEqualf(t, b.MaxKillSeconds, grace+headroom,
			"%s/%s: max_kill_seconds against the %ds stop grace", b.Workflow, b.Step, grace)
	}
}

func TestCheckObjectives(t *testing.T) {
	ok, within := 47.5, .96
	breached, short := 9.0, .8
	r := &sli.Report{WindowSeconds: 3600, Objectives: []sli.ObjectiveReport{
		{Name: "pipeline_start_cold", Quantile: .95, TargetSeconds: 90, Count: 25, ValueSeconds: &ok, WithinTarget: &within, Status: sli.StatusOK},
		{Name: "pipeline_start_warm", Quantile: .95, TargetSeconds: 5, Count: 10, ValueSeconds: &breached, WithinTarget: &short, Status: sli.StatusBreach},
		{Name: "webhook_ack", Quantile: .95, TargetSeconds: .2, Status: sli.StatusNoData},
		{Name: "log_lag", Quantile: .95, TargetSeconds: 1, Count: 4, ValueSeconds: &breached, WithinTarget: &short, Status: sli.StatusBreach},
	}}
	results := CheckObjectives(r, []string{"pipeline_start_cold", "pipeline_start_warm", "webhook_ack", "log_lag", "gone"})
	assert.Equal(t, []Result{
		{Check: "objective pipeline_start_cold", Value: "47.5s, 96.0% of 25 within", Budget: "p95 ≤ 90s", OK: true},
		{Check: "objective pipeline_start_warm", Value: "9s, 80.0% of 10 within", Budget: "p95 ≤ 5s", OK: false},
		{Check: "objective webhook_ack", Value: "no data in 3600s", Budget: "p95 ≤ 0.2s", OK: true},
		{Check: "objective log_lag", Value: "9s, 80.0% of 4 within (too few to judge: 5 needed)", Budget: "p95 ≤ 1s", OK: true},
		{Check: "objective gone", Value: "unknown to the server", Budget: "-", OK: false},
	}, results)
}

func TestAPISLOSource(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		body    string
		wantErr string
	}{
		"read":     {status: http.StatusOK, body: `{"status":"ok","window_s":60,"objectives":[{"name":"x","status":"ok"}]}`},
		"refused":  {status: http.StatusUnauthorized, wantErr: "401"},
		"not JSON": {status: http.StatusOK, body: "<html>", wantErr: "get the objectives"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/api/v2/health/slo", r.URL.Path)
				assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			r, err := apiSLOSource(apiConfig{URL: srv.URL + "/", Token: "tok"})()
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "x", r.Objectives[0].Name)
		})
	}
}
