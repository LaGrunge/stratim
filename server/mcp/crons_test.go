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

package mcp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func cronHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.defaults = Defaults{Repo: "lagrunge/stratim"}
	h.backend.crons = &view.CronList{Repo: "lagrunge/stratim", DefaultBranch: "main", CanChange: true, Items: []view.CronView{
		{
			ID: 1, Name: "nightly", Enabled: true, Schedule: "0 3 * * *", Timezone: "Europe/Berlin", VariableNames: []string{"SAN", "TIER"},
			Variables: map[string]string{"SAN": "a-value", "TIER": "full"}, NextAt: rfc(-14 * time.Hour),
		},
		{ID: 2, Name: "perf/weekly", Managed: true, File: ".woodpecker/perf.yaml", Schedule: "@weekly", Timezone: "UTC", Branch: "next", Workflow: "perf"},
	}}
	h.backend.cronPreview = &view.CronPreview{
		Next: []string{"2026-12-02T02:00:00Z", "2026-12-03T02:00:00Z"}, Skipped: []string{"2027-03-28 02:30"},
		Run: &view.RunPreview{Branch: "main", Commit: "9f3c2ab0c0ffee0000000000000000000000beef", Starts: true, Workflows: []view.RunWorkflow{
			{Name: "build", State: view.RunStateRuns, Count: 1},
			{Name: "test", State: view.RunStateRuns, Count: 4},
			{Name: "release", State: view.RunStateLeftOut, Why: &view.RunLeftOut{Kind: "event", Want: []string{"tag"}}},
			{Name: "docs", State: view.RunStateNotPicked},
		}},
	}
	return h
}

func TestCrons(t *testing.T) {
	h := cronHarness(t)
	list := h.ok("ci_crons", nil)
	one := h.ok("ci_crons", map[string]any{"cron": "nightly"})
	golden(t, "crons", list+"\n\n"+one, 300)
	assert.NotContains(t, one, "a-value")

	text, isError := h.call("ci_crons", map[string]any{"cron": "gone"})
	assert.True(t, isError)
	assert.Contains(t, text, "no cron gone")
	h.backend.crons.Items = nil
	assert.Equal(t, "lagrunge/stratim has no crons", h.ok("ci_crons", nil))
}

func TestCronSet(t *testing.T) {
	h := cronHarness(t)
	last := func(n int) []cronCall {
		calls := h.backend.cronCalls
		h.backend.cronCalls = nil
		require.Len(t, calls, n)
		return calls
	}

	made := h.ok("ci_cron_set", map[string]any{"cron": "weekly", "schedule": "@weekly", "variables": map[string]any{"TIER": "full", "N": 3}})
	golden(t, "cron-set", made, 200)
	assert.Equal(t, cronCall{"set", 0, &model.CronPatch{
		Name: new("weekly"), Schedule: new("@weekly"), Variables: map[string]*string{"TIER": new("full"), "N": new("3")},
	}}, last(2)[0])

	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "branch": "", "enabled": false}), "changed: nightly")
	assert.Equal(t, cronCall{"set", 1, &model.CronPatch{Branch: new(""), Enabled: new(false)}}, last(2)[0])

	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "workflow": "build", "dry_run": true}), "nothing is changed; it would change cron nightly")
	assert.Equal(t, []cronCall{{"preview", 1, &model.CronPatch{Workflow: new("build")}}}, last(1))

	h.backend.cronPreview.VariablesHidden = true
	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "dry_run": true}), "without the values of its variables")
	last(1)

	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "delete": true, "dry_run": true}), "it would delete nightly")
	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "delete": true}), "deleted: nightly")
	assert.Equal(t, []cronCall{{"delete", 1, nil}}, last(1))

	dry := h.ok("ci_cron_set", map[string]any{"cron": "weekly", "schedule": "@weekly", "dry_run": true})
	assert.Contains(t, dry, "nothing is changed; it would make cron weekly")
	assert.Equal(t, []cronCall{{"preview", 0, &model.CronPatch{Name: new("weekly"), Schedule: new("@weekly")}}}, last(1), "nothing is set")
	assert.Contains(t, dry, "starts beside its last run")

	h.ok("ci_cron_set", map[string]any{"cron": "nightly", "variables": map[string]any{"SAN": nil, "TIER": ""}})
	assert.Equal(t, cronCall{"set", 1, &model.CronPatch{Variables: map[string]*string{"SAN": nil, "TIER": new("")}}}, last(2)[0], "null removes one")

	h.backend.cronPreview.CancelsLast, h.backend.cronPreview.Repeated = true, []string{"2027-10-31 02:30"}
	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "dry_run": true}), "cancels its last run")

	// one that starts nothing meets no last run
	for _, off := range []string{
		h.ok("ci_cron_set", map[string]any{"cron": "nightly", "enabled": false, "dry_run": true}),
		h.ok("ci_cron_set", map[string]any{"cron": "perf/weekly", "dry_run": true}),
		h.ok("ci_crons", map[string]any{"cron": "perf/weekly"}),
	} {
		assert.NotContains(t, off, "last run")
		assert.Contains(t, off, "would start, if turned on, on main 9f3c2ab: build, test x4")
	}
	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "perf/weekly", "enabled": true, "dry_run": true}), "  starts on main")
	h.backend.cronPreview.Run.Starts = false
	assert.NotContains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "dry_run": true}), "last run")
	h.backend.cronPreview.Run.Starts = true
	h.backend.cronCalls = nil

	h.backend.cronPreview.Problems = []view.CronProblem{{Field: "name", Message: "taken", Blocks: true}, {Field: "workflow", Message: "gone"}}
	h.backend.cronPreview.Run.Errors = []view.PipelineErrorView{{Message: "line 3: no such key"}}
	dry = h.ok("ci_cron_set", map[string]any{"cron": "nightly", "dry_run": true})
	last(1)
	for _, want := range []string{
		"problem, it cannot be saved: name: taken", "problem, it can be saved: workflow: gone",
		"twice, as the clocks change: 2027-10-31 02:30", "error: line 3: no such key",
	} {
		assert.Contains(t, dry, want)
	}
	assert.NotContains(t, dry, "last run", "it cannot be saved")

	text, isError := h.call("ci_cron_set", map[string]any{"cron": "weekley", "enabled": false})
	assert.True(t, isError)
	assert.Contains(t, text, "lagrunge/stratim has no cron weekley; to make it, give a schedule; ci_crons lists those there are")

	for name, args := range map[string]map[string]any{
		"no name":              {"schedule": "@daily"},
		"delete and change":    {"cron": "nightly", "delete": true, "enabled": false},
		"delete none":          {"cron": "gone", "delete": true},
		"delete of the config": {"cron": "perf/weekly", "delete": true},
		"rename none":          {"cron": "gone", "name": "new"},
	} {
		_, isError := h.call("ci_cron_set", args)
		assert.True(t, isError, name)
	}
	last(0)

	h.backend.cronPreview = nil
	assert.Contains(t, h.ok("ci_cron_set", map[string]any{"cron": "nightly", "enabled": true}), "what it would start is not known", "it is saved")
}

// Who may restart may not change crons for that: the tool is not offered, and
// calling it tells why.
func TestCronSetRefused(t *testing.T) {
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ci_cron_set","arguments":{"cron":"nightly","enabled":false}}}`
	h := cronHarness(t)
	h.backend.settingsRefused = view.Errorf(view.Forbidden, "a bot token changes no crons")
	assert.NotContains(t, toolNames(t, h), "ci_cron_set")
	assert.Contains(t, toolNames(t, h), "ci_crons")
	assert.Contains(t, toolNames(t, h), "ci_restart")
	a := h.answer(call)
	require.NotNil(t, a.Error)
	assert.Contains(t, a.Error.Message, "a bot token changes no crons")

	h = cronHarness(t)
	h.readOnly = true
	assert.NotContains(t, toolNames(t, h), "ci_cron_set")
	a = h.answer(call)
	require.NotNil(t, a.Error)
	assert.Contains(t, a.Error.Message, "unknown tool")
	assert.Empty(t, h.backend.cronCalls)
}
