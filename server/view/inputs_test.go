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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

type inputRows struct {
	store.Store
	inputs []*model.StepInput
	err    error
	reads  int
}

func (r *inputRows) InputsOfPipeline(int64) ([]*model.StepInput, error) {
	r.reads++
	return r.inputs, r.err
}

func TestSummaryInputs(t *testing.T) {
	some := &model.Pipeline{Workflows: []*model.Workflow{{}, {Requires: []string{"inputs"}}}}
	rows := &inputRows{}
	for range MaxSummaryInputs + 1 {
		rows.inputs = append(rows.inputs, &model.StepInput{
			StepID: 5, Name: "p", State: model.InputDelivered, FromWorkflow: "pkg", FromStep: "build", FromPipeline: 7, FromPipelineID: 70, FromStepID: 3, FromAttempt: 1,
			Files: 2, Size: 9, Digest: "d", TookMS: 4, Path: "src", Created: 1,
		})
	}
	got := summaryInputs(rows, some)
	assert.Len(t, got, MaxSummaryInputs)
	assert.Equal(t, StepInput{
		StepID: 5, Name: "p", State: "delivered", From: InputFrom{PipelineID: 70, PipelineNumber: 7, Workflow: "pkg", StepID: 3, Step: "build", Attempt: 1},
		Path: "src", Count: 2, Size: 9, SHA256: "d", TookMS: 4, Created: TimeAt(1),
	}, got[0])

	rows.inputs = append(rows.inputs, &model.StepInput{Name: "w", State: model.InputWaiting}, &model.StepInput{Name: "f", State: model.InputFailed})
	got = summaryInputs(rows, some)
	assert.Len(t, got, MaxSummaryInputs)
	assert.Equal(t, []string{"f", "w", "p"}, []string{got[0].Name, got[1].Name, got[2].Name}, "why a step does not start is not cut")

	rows.reads = 0
	assert.Empty(t, summaryInputs(rows, &model.Pipeline{Workflows: []*model.Workflow{{}}}))
	assert.Zero(t, rows.reads, "of a pipeline without any")
	rows.err = errors.New("away")
	assert.Empty(t, summaryInputs(rows, some))
}

// Each reason is told once, and not of more than a few.
func TestWhyNot(t *testing.T) {
	var agents []*model.Agent
	for _, why := range []string{"b", "a", "b"} {
		agents = append(agents, &model.Agent{Lacks: map[string]string{"inputs": why}})
	}
	assert.Equal(t, "a; b", whyNot([]string{"inputs"}, agentsPolling(agents)))
	assert.Equal(t, "a; b; one does not tell why", whyNot([]string{"inputs"}, agentsPolling(append(agents, &model.Agent{}))))
	for _, why := range []string{"c", "d", "e"} {
		agents = append(agents, &model.Agent{Lacks: map[string]string{"inputs": why}})
	}
	assert.Equal(t, "a; b; c; 2 more reasons", whyNot([]string{"inputs"}, agentsPolling(agents)))
}
