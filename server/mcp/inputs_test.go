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

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func TestInputLines(t *testing.T) {
	sum := &view.PipelineSummary{
		Workflows: []view.WorkflowView{{Name: "mtr", Waiting: &view.Waiting{Reason: view.WaitingNoCapableAgent, Message: "no agent with inputs"}, Steps: []view.StepView{{ID: 1, Name: "test"}}}},
		Inputs: []view.StepInput{
			{StepID: 1, Name: "packages", State: "delivered", SHA256: "c41d5e6f7a8b9c0d1e2f", From: view.InputFrom{PipelineNumber: 27, Workflow: "pkg", Step: "build"}},
			{StepID: 1, Name: "packages", State: "pending", SHA256: "c41d5e6f7a8b9c0d1e2f", From: view.InputFrom{PipelineNumber: 27, Workflow: "pkg", Step: "build"}},
			{StepID: 1, Name: "cores", State: "waiting", From: view.InputFrom{PipelineNumber: 27, Workflow: "pkg", Step: "build"}},
			{StepID: 1, Name: "logs", State: "failed", Reason: "its files expired", From: view.InputFrom{Workflow: "pkg", Step: "build"}},
			{StepID: 1, Name: "cores", State: "absent", Reason: "the step did not run", From: view.InputFrom{Workflow: "pkg", Step: "test"}},
		},
	}
	assert.Equal(t, []string{
		"waiting: mtr: no agent with inputs",
		"inputs of mtr/test: packages sha256:" + short("c41d5e6f7a8b9c0d1e2f") + " from #27 pkg/build",
		"inputs of mtr/test: packages sha256:" + short("c41d5e6f7a8b9c0d1e2f") + " from #27 pkg/build, not there yet",
		"inputs of mtr/test: cores of pkg/build: the step waits for its files, which are still sent",
		"inputs of mtr/test: logs of pkg/build failed: its files expired",
		"inputs of mtr/test: cores of pkg/test is not there, and optional: the step did not run",
	}, inputLines(sum))
	for range maxInputs {
		sum.Inputs = append(sum.Inputs, sum.Inputs[0])
	}
	lines := inputLines(sum)
	assert.Len(t, lines, maxInputs+2)
	assert.Equal(t, "and 5 more inputs", lines[len(lines)-1])
	assert.Empty(t, inputLines(&view.PipelineSummary{}))
}
