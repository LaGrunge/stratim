// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package mcp

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// The reason is told whole, a name from a config cannot make a line of its own.
func TestStatusWaitingOfOrganization(t *testing.T) {
	h := newHarness(t)
	waits := h.backend.pipelines[1]
	waits.ID, waits.Status, waits.FinishedAt = 48250, "pending", ""
	h.backend.pipelines = append([]view.PipelineView{waits}, h.backend.pipelines...)
	const message = "1 agent is turned off. Agents of the server are at work, but mariadb-corporation took only its own when the run was made."
	h.backend.workflows = map[int64][]view.WorkflowView{48250: {{ID: 1, Name: "mtr\npipeline 1 success", Status: "pending", Waiting: &view.Waiting{
		Reason: view.WaitingAgentsOffline, Title: "No agent with its labels is at work.", Message: message,
	}}}}
	text := h.ok("ci_status", map[string]any{"pipeline": "48250"})
	assert.Contains(t, text, "No agent with its labels is at work. "+message)
	assert.NotContains(t, text, "\npipeline 1 success")
}

func TestWaitingLines(t *testing.T) {
	busy := func(ahead string) *view.Waiting {
		return &view.Waiting{Reason: view.WaitingAllBusy, Title: "All places are taken, 4 of 4.", Message: ahead}
	}
	workflows := []view.WorkflowView{
		{Name: "pkg"},
		{Name: "mtr", Waiting: busy("3 before it.")},
		{Name: "test", Waiting: &view.Waiting{Reason: view.WaitingWorkflow, Title: "It waits for pkg."}},
		{Name: "sign", Waiting: &view.Waiting{Reason: view.WaitingNoMatchingAgent, Title: "No agent has the label sign=yes.", Message: "It starts\nonce."}},
		{Name: "unit", Waiting: busy("4 before it.")},
	}
	lines := waitingLines(workflows)
	assert.Equal(t, "waiting: mtr, unit: All places are taken, 4 of 4. 3 before it.", lines[0])
	assert.Len(t, lines, 2)
	assert.Contains(t, lines[1], "waiting: sign: No agent has the label sign=yes. It starts")
	assert.NotContains(t, lines[1], "\n")

	for i := range 10 {
		workflows = append(workflows,
			view.WorkflowView{Name: "unit", Waiting: busy("5 before it.")},
			view.WorkflowView{Name: "x", Waiting: &view.Waiting{Reason: view.WaitingLimit, Title: fmt.Sprint(i)}},
		)
	}
	lines = waitingLines(workflows)
	assert.Contains(t, lines[0], "mtr, unit, unit, unit and 8 more: ")
	assert.Len(t, lines, maxWaiting+1)
	assert.Equal(t, "waiting: 6 more reasons", lines[maxWaiting])
	assert.Empty(t, waitingLines(nil))
}
