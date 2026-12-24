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
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// At most maxWaiting reasons are told, each with maxWaitingNames workflows.
const (
	maxWaiting      = 6
	maxWaitingNames = 4
	// A sentence is made by the server, which cuts the names in it: it is told whole.
	maxWaitingText = 250
)

// waitingLines tell why workflows do not start, those with the same reason in one line:
//
//	waiting: mtr, unit: All places are taken, 4 of 4. 3 workflows of other pipelines come first.
//
// One that waits for others of its pipeline is as its config has it: not told.
func waitingLines(workflows []view.WorkflowView) []string {
	type group struct {
		why   *view.Waiting
		names []string
	}
	var groups []*group
	of := make(map[string]*group)
	for i := range workflows {
		w := &workflows[i]
		if w.Waiting == nil || w.Waiting.Reason == view.WaitingWorkflow {
			continue
		}
		// the first stands before the others
		key := w.Waiting.Title
		if w.Waiting.Reason != view.WaitingAllBusy {
			key += w.Waiting.Message
		}
		g := of[key]
		if g == nil {
			g = &group{why: w.Waiting}
			of[key] = g
			groups = append(groups, g)
		}
		g.names = append(g.names, nameOf(w.Name, w.Variant))
	}
	var lines []string
	for i, g := range groups {
		if i == maxWaiting {
			lines = append(lines, fmt.Sprintf("waiting: %d more reasons", len(groups)-i))
			break
		}
		names := g.names
		more := ""
		if n := len(names) - maxWaitingNames; n > 0 {
			names, more = names[:maxWaitingNames], fmt.Sprintf(" and %d more", n)
		}
		lines = append(lines, fmt.Sprintf("waiting: %s%s: %s %s", strings.Join(names, ", "), more, oneLineTo(g.why.Title, maxWaitingText), oneLineTo(g.why.Message, maxWaitingText)))
	}
	return lines
}
