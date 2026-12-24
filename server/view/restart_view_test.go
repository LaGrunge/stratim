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

package view

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// How a workflow runs again, in a line, and where each credited step ran.
func TestRestartView(t *testing.T) {
	step := func(id, number int64, state model.StatusValue) *model.ReusedStep {
		return &model.ReusedStep{Kind: "step", Name: "s", StepID: id, PipelineNumber: number, State: state}
	}
	for _, tt := range []struct {
		name string
		w    model.Workflow
		text string
		gone []bool
	}{
		{"on from a step", model.Workflow{
			Restart:     &model.WorkflowRestart{FromStep: "mtr"},
			ReusedSteps: []*model.ReusedStep{step(1, 4310, "success"), step(2, 4310, "failure"), step(3, 4308, "success"), step(4, 4310, "skipped")},
		}, "goes on from mtr, 3 steps not run again (#4308, #4310)", []bool{false, true, true}},
		{"one step", model.Workflow{
			Restart: &model.WorkflowRestart{FromStep: "b"}, ReusedSteps: []*model.ReusedStep{step(1, 7, "success")},
		}, "goes on from b, 1 step not run again (#7)", []bool{false}},
		{"nothing passed", model.Workflow{Restart: &model.WorkflowRestart{FromStep: "a"}}, "goes on from a", nil},
		{"asked steps, files gone and a note", model.Workflow{
			Restart: &model.WorkflowRestart{
				FromStep: "mtr",
				Again:    []model.StepAgain{{Step: "smoke", Reason: "asked"}, {Step: "build", Reason: "files_gone", Why: "mtr needs its output packages: its files expired"}, {Step: "lint", Reason: "asked"}},
				Mind:     []model.RestartNote{{Code: "checkout_only", Text: "db starts anew"}, {Code: "files_gone", Step: "mtr", Text: "step mtr needs packages of lib/build: gone"}},
			},
			ReusedSteps: []*model.ReusedStep{step(1, 7, "success")},
		}, "goes on from mtr, smoke, lint run too, 1 step not run again (#7); build runs again: mtr needs its output packages: its files expired; step mtr needs packages of lib/build: gone", []bool{false}},
		{"many asked", model.Workflow{Restart: &model.WorkflowRestart{
			FromStep: "z", Again: []model.StepAgain{{Step: "a", Reason: "asked"}, {Step: "b", Reason: "asked"}, {Step: "c", Reason: "asked"}, {Step: "d", Reason: "asked"}},
		}}, "goes on from z, a, b, c and 1 more run too", nil},
		{"only finalizers", model.Workflow{
			Restart: new(model.WorkflowRestart), ReusedSteps: []*model.ReusedStep{step(1, 7, "success")},
		}, "runs only the steps that always run, 1 step not run again (#7)", []bool{false}},
		{
			"whole",
			model.Workflow{Restart: &model.WorkflowRestart{WholeReason: "undeclared", Whole: "step a names no inputs"}},
			"from the start: step a names no inputs", nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// 1 has its log, that of 2 was deleted, 3 is gone with its pipeline
			v := newRestartView(&tt.w, map[int64]*model.Step{1: {}, 2: {LogDeleted: true}})
			assert.Equal(t, tt.text, v.Text)
			var gone []bool
			for _, c := range v.Credited {
				gone = append(gone, c.LogGone)
			}
			assert.Equal(t, tt.gone, gone)
		})
	}
	assert.Nil(t, newRestartView(new(model.Workflow), nil), "not run again")
}
