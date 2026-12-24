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

package common

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// A workflow that went on from the steps of a run before tells from where, and of which.
func TestStatusDescriptionOfOneThatWentOn(t *testing.T) {
	credited := func(n int, numbers ...int64) (steps []*model.ReusedStep) {
		for i := range n {
			steps = append(steps, &model.ReusedStep{State: model.StatusSuccess, PipelineNumber: numbers[i%len(numbers)]})
		}
		return append(steps, &model.ReusedStep{State: model.StatusSkipped, PipelineNumber: 1})
	}
	from := func(step string, starts int) *model.WorkflowRestart {
		return &model.WorkflowRestart{FromStep: step, Starts: slices.Repeat([]string{step}, starts)}
	}
	failed := []*model.Step{
		{Name: "lint", State: model.StatusFailure, Failure: model.FailureIgnore},
		{Name: "mtr", State: model.StatusFailure, Failure: model.FailureFail},
		{Name: "report", State: model.StatusFailure},
	}
	for _, tt := range []struct {
		name string
		w    model.Workflow
		want string
	}{
		{"passed", model.Workflow{State: "success", Restart: from("mtr", 1), ReusedSteps: credited(13, 4631)}, "Passed from mtr on, 13 steps not run again (#4631)"},
		{"passed from more", model.Workflow{State: "success", Restart: from("mtr", 2), ReusedSteps: credited(13, 4631)}, "Passed from 2 steps on, 13 steps not run again (#4631)"},
		{"one step", model.Workflow{State: "success", Restart: from("mtr", 1), ReusedSteps: credited(1, 4631)}, "Passed from mtr on, 1 step not run again (#4631)"},
		{"only finalizers", model.Workflow{State: "success", Restart: from("", 0), ReusedSteps: credited(2, 4631)}, "Passed, 2 steps not run again (#4631)"},
		{"of more runs", model.Workflow{State: "success", Restart: from("mtr", 1), ReusedSteps: credited(4, 4631, 4640)}, "Passed from mtr on, 4 steps not run again (#4631, #4640)"},
		{"of many runs", model.Workflow{State: "success", Restart: from("mtr", 1), ReusedSteps: credited(4, 1, 2, 3, 4)}, "Passed from mtr on, 4 steps not run again (4 runs)"},
		{"failed again", model.Workflow{State: "failure", Restart: from("mtr", 1), ReusedSteps: credited(13, 4631), Children: failed}, "Failed at mtr, 13 steps not run again (#4631)"},
		{"failed, where is not known", model.Workflow{State: "failure", Restart: from("mtr", 1), ReusedSteps: credited(13, 4631)}, "Failed, 13 steps not run again (#4631)"},
		{"runs", model.Workflow{State: "running", Restart: from("mtr", 1), ReusedSteps: credited(13, 4631)}, "Pipeline is running"},
		{"a note of a step is first", model.Workflow{State: "success", StatusNote: "all 900 passed", Restart: from("mtr", 1), ReusedSteps: credited(13, 4631)}, "all 900 passed"},
		{"from the start", model.Workflow{State: "success", Restart: &model.WorkflowRestart{WholeReason: "undeclared"}}, "Pipeline was successful"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, StatusDescription(&tt.w, 140))
		})
	}
	long := model.Workflow{State: "success", Restart: from(strings.Repeat("ё", 300), 1), ReusedSteps: credited(13, 4631)}
	got := StatusDescription(&long, 140)
	assert.LessOrEqual(t, utf8.RuneCountInString(got), 140)
	assert.Contains(t, got, "… on, 13 steps not run again (#4631)")
	assert.Equal(t, "Pipeline was successful", StatusDescription(&long, 0))
}

func TestStatusDescription(t *testing.T) {
	long := strings.Repeat("ё", 200)
	tests := []struct {
		name  string
		state model.StatusValue
		note  string
		limit int
		want  string
	}{
		{name: "no note", state: model.StatusFailure, limit: 140, want: "Pipeline failed"},
		{name: "blank note", state: model.StatusFailure, note: " \n\t", limit: 140, want: "Pipeline failed"},
		{name: "forge shows no notes", state: model.StatusSuccess, note: "3 tests failed", want: "Pipeline was successful"},
		{name: "note", state: model.StatusFailure, note: "3 tests failed", limit: 140, want: "3 tests failed"},
		{name: "note on one line", state: model.StatusFailure, note: "3 tests failed\n  since abc123 ", limit: 140, want: "3 tests failed since abc123"},
		{name: "note as long as the limit", state: model.StatusFailure, note: strings.Repeat("ё", 140), limit: 140, want: strings.Repeat("ё", 140)},
		{name: "note cut", state: model.StatusFailure, note: long, limit: 140, want: strings.Repeat("ё", 139) + "…"},
		{name: "note cut to one", state: model.StatusFailure, note: "ab", limit: 1, want: "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StatusDescription(&model.Workflow{State: tt.state, StatusNote: tt.note}, tt.limit)
			assert.Equal(t, tt.want, got)
			if tt.limit > 0 {
				assert.LessOrEqual(t, utf8.RuneCountInString(got), max(tt.limit, len("Pipeline was successful")))
			}
		})
	}
}
