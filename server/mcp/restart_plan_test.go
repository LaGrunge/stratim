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
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func planOf() *view.RestartPlan {
	run := func(name, reason, why string) view.RestartPlanStep {
		return view.RestartPlanStep{Ref: "pkg(ARCH=amd64)/" + name, Name: name, Kind: "step", Action: "run", Reason: reason, Why: why}
	}
	credit := func(name string) view.RestartPlanStep {
		return view.RestartPlanStep{Ref: "pkg(ARCH=amd64)/" + name, Name: name, Kind: "step", Action: "credit", Reason: "passed", Why: "it passed"}
	}
	log, alarm := run("mtrlog", "after", "it comes after mtr, which runs"), run("alarm", "after", "")
	log.Of, alarm.Of, alarm.OnlyOnFailure = "mtr", "mtr", true
	login := run("login", "asked", "`on_restart` of its config runs it")
	scan := credit("scan")
	scan.Status, scan.Reason, scan.Why = "failure", "ignored", "it failed, and its failure is ignored"
	of := func(workflow string, steps ...view.RestartPlanStep) []view.RestartPlanStep {
		for i := range steps {
			steps[i].Ref = workflow + "/" + steps[i].Name
		}
		return steps
	}
	return &view.RestartPlan{
		PipelineID: 48213, FromID: 48250, FromNumber: 1250,
		Workflows: []view.RestartPlanWorkflow{
			{
				Name: "pkg", Variant: "ARCH=amd64", FromStep: "login", Run: 4, Credited: 4, Skipped: 1, EstimateS: new(int64(4200)), WholeS: new(int64(5820)),
				Steps: []view.RestartPlanStep{
					credit("clone"), credit("build"), credit("unit"), scan,
					{Name: "docs", Kind: "step", Action: "skip", Reason: "when"},
					login,
					run("mtr", "failed", "it failed"), log, alarm,
				},
				Mind: []view.RestartPlanNote{{
					Code: "optional_gone", Step: "mtr", Text: "step mtr starts without its optional input unit/log: its files expired",
				}},
			},
			{
				Name: "rpm", WholeReason: "undeclared", WholeOf: []string{"test"}, Whole: "step test names no inputs", Run: 2,
				Steps: of("rpm", run("build", "whole", ""), run("test", "whole", "")),
				Mind:  []view.RestartPlanNote{{Code: "add_inputs", Step: "test", Text: "step test has to run and names no inputs", Add: "inputs:\n  - build/packages"}},
			},
			{Name: "deploy", WholeReason: "after", WholeOf: []string{"pkg"}, Whole: "it depends on the workflow pkg, which runs again", Run: 2, Steps: of("deploy", run("a", "whole", ""), run("b", "whole", ""))},
		},
		Reused:   []view.ReusedView{{Name: "lint"}},
		Warnings: []string{"not run again yet: x"},
	}
}

func TestRestartPlan(t *testing.T) {
	h := newHarness(t)
	h.backend.plan = planOf()
	golden(t, "restart-plan", h.ok("ci_restart", map[string]any{"pipeline": 48213, "plan": true}), 330)
	assert.Empty(t, h.backend.restarts, "nothing is restarted")

	h.ok("ci_restart", map[string]any{"pipeline": 48213, "plan": true, "run": "smoke, pkg/unit"})
	assert.Equal(t, []string{"smoke", "pkg/unit"}, h.backend.wishes)
	h.ok("ci_restart", map[string]any{"pipeline": 48213, "plan": true, "run": []string{"a,b"}})
	assert.Equal(t, []string{"a,b"}, h.backend.wishes)

	for _, args := range []map[string]any{
		{"pipeline": 48213, "run": "smoke"},
		{"pipeline": 48213, "plan": true, "failed_only": false},
	} {
		text, isError := h.call("ci_restart", args)
		assert.True(t, isError, text)
	}
	assert.Empty(t, h.backend.restarts, "nor by what only a plan takes")
}

// A plan of a large matrix stays short, and a name of the config on its line.
func TestRestartPlanIsBounded(t *testing.T) {
	plan := planOf()
	w := plan.Workflows[0]
	for i := range 100 {
		w.Steps = append(w.Steps, view.RestartPlanStep{Name: fmt.Sprintf("s%d\nnext: x", i), Action: "credit", Reason: "passed"})
	}
	plan.Workflows = nil
	for i := range 50 {
		w.Mind = nil
		for j := range 5 {
			w.Mind = append(w.Mind, view.RestartPlanNote{Code: "add_inputs", Text: fmt.Sprintf("step s%d of %d names no inputs", j, i), Add: "inputs:\n  - " + strings.Repeat("a", 60)})
		}
		plan.Workflows = append(plan.Workflows, w)
	}
	plan.Warnings = slices.Repeat([]string{strings.Repeat("w", 300)}, 50)
	text := restartPlanText(plan)
	assert.Less(t, len(text), 8<<10)
	assert.Contains(t, text, " and 64 more")
	assert.NotContains(t, text, "\nnext: x")
	assert.Regexp(t, `\nand \d+ more workflows, see GET /api/v2/pipelines/48213/restart-plan\n`, text)
	assert.Regexp(t, `\nand \d+ more notes, see GET`, text)
	assert.Regexp(t, `\nand \d+ more warnings, see GET`, text)
	assert.True(t, strings.HasSuffix(text, "count from the next push on"), "what to do next is told all the same")

	// one that does not fit is told in part
	plan.Workflows = plan.Workflows[:1]
	plan.Workflows[0].Mind = []view.RestartPlanNote{{Text: "one", Add: "inputs:" + strings.Repeat("\n  - build/packages", 1000)}}
	text = restartPlanText(plan)
	assert.Less(t, len(text), 8<<10)
	assert.Contains(t, text, "      - build/packages\n  …\n")
}

// The variants of a workflow have the same notes: each is told once.
func TestRestartPlanOfVariants(t *testing.T) {
	plan := &view.RestartPlan{PipelineID: 7, FromID: 7}
	for i := range 8 {
		of := fmt.Sprintf("w(OS=%d)", i)
		plan.Workflows = append(plan.Workflows, view.RestartPlanWorkflow{
			Name: "w", Variant: fmt.Sprintf("OS=%d", i), Whole: "it is so", Steps: []view.RestartPlanStep{{Ref: of + "/a", Name: "a", Action: "run"}},
			Mind: []view.RestartPlanNote{{Text: "step a names no inputs", Add: "inputs: []"}},
		})
	}
	text := restartPlanText(plan)
	assert.Equal(t, 1, strings.Count(text, "step a names no inputs"))
	assert.Contains(t, text, "mind w(OS=0), w(OS=1), w(OS=2) and 5 more: step a names no inputs\n    inputs: []\n")
	assert.Contains(t, text, "\nw(OS=7) · from the start")

	for i := range plan.Workflows {
		plan.Workflows[i].Mind = nil
	}
	assert.True(t, strings.HasSuffix(restartPlanText(plan), "\nnext: ci_restart pipeline=7 runs them from the start"))
}
