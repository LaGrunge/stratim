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
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// maxInputs are the most inputs an answer tells.
const maxInputs = 6

// inputLines tell why a workflow waits that no agent is able to take, and what
// the steps have as input:
//
//	waiting: mtr: no agent with inputs: ...
//	inputs of mtr/test: packages sha256:c41d5e6f7a8b from #27 pkg/build
//	inputs of mtr/test: packages of pkg/build failed: its files expired on ...
//	inputs of mtr/test: packages of pkg/build: the step waits for its files, ...
//
// Those that failed are the first.
func inputLines(sum *view.PipelineSummary) []string {
	var lines []string
	steps := make(map[int64]string)
	for i := range sum.Workflows {
		w := &sum.Workflows[i]
		if w.Waiting != nil && len(lines) < maxAgentWorkflows {
			lines = append(lines, fmt.Sprintf("waiting: %s: %s", nameOf(w.Name, w.Variant), w.Waiting.Message))
		}
		for _, s := range w.Steps {
			steps[s.ID] = oneLine(w.Name) + "/" + oneLine(s.Name)
		}
	}
	for i := range sum.Inputs {
		if i == maxInputs {
			lines = append(lines, fmt.Sprintf("and %d more inputs", len(sum.Inputs)-i))
			break
		}
		in := &sum.Inputs[i]
		line := fmt.Sprintf("inputs of %s: %s", steps[in.StepID], in.Name)
		from := oneLine(in.From.Workflow) + "/" + oneLine(in.From.Step)
		switch in.State {
		case string(model.InputFailed):
			line += fmt.Sprintf(" of %s failed: %s", from, oneLine(in.Reason))
		case string(model.InputAbsent):
			line += fmt.Sprintf(" of %s is not there, and optional: %s", from, oneLine(in.Reason))
		case string(model.InputWaiting):
			line += fmt.Sprintf(" of %s: the step waits for its files, which are still sent", from)
		default:
			line += fmt.Sprintf(" sha256:%s from #%d %s", short(in.SHA256), in.From.PipelineNumber, from)
			if in.State == string(model.InputPending) {
				line += ", not there yet"
			}
		}
		lines = append(lines, strings.TrimSpace(line))
	}
	return lines
}
