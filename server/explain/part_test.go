// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package explain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const partsLog = "+ make\na.cc:1:2: error: boom\n+ collect\nb.cc:3:4: error: old\ngone\n"

func afterStep(commands, after model.StatusValue, exit int, says string) *model.Step {
	return &model.Step{
		ID: 1, State: model.StatusFailure, ExitCode: 1, Error: says, Started: 1, Finished: 9,
		After: &model.StepAfter{CommandsState: commands, State: after, Started: 5, ExitCode: exit, Error: says, LogFrom: 2},
	}
}

// The cause of a step with an after is of the part it did not pass for, and in its lines.
func TestExplainAPart(t *testing.T) {
	const success, failure = model.StatusSuccess, model.StatusFailure
	late := afterStep(success, model.StatusTimeout, 0, "after: it had no more time")
	late.After.Started, late.After.LogFrom = 0, 0
	for name, test := range map[string]struct {
		step  *model.Step
		log   string
		part  model.StepPart
		title string
		line  int
	}{
		"the commands failed":       {afterStep(failure, success, 0, ""), partsLog, model.PartCommands, "compile error: a.cc:1: boom", 2},
		"both failed":               {afterStep(failure, failure, 7, ""), partsLog, model.PartCommands, "compile error: a.cc:1: boom", 2},
		"the after failed":          {afterStep(success, failure, 7, "after: exit code 7"), partsLog, model.PartAfter, "after: compile error: b.cc:3: old", 4},
		"it wrote nothing":          {afterStep(success, failure, 7, "after: exit code 7"), "a\na.cc:1:2: error: boom\n", model.PartAfter, "after: exit code 7, the log is empty", 0},
		"it could not start":        {afterStep(success, failure, 0, "after: it could not start: no image"), "a\nb\n", model.PartAfter, "after: it could not start: no image, the log is empty", 0},
		"it had no memory":          {afterStep(success, failure, 137, "after: out of memory"), "a\nb\nc\n", model.PartAfter, "after was killed for running out of memory (OOM)", 3},
		"it was longer than it may": {afterStep(success, model.StatusTimeout, 124, "after ran longer than 1m"), "a\nb\nc\n", model.PartAfter, "after ran into its timeout", 3},
		"it had no time to begin":   {late, partsLog, model.PartAfter, "after ran into its timeout", 0},
	} {
		for _, whole := range []bool{false, true} {
			var logs Logs = newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, test.log)})
			if whole {
				logs = &wholeLogs{fakeLogs: newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, test.log)})}
			}
			r, err := New(logs, Options{}).Explain(t.Context(), test.step)
			require.NoError(t, err)
			assert.Equal(t, test.part, r.Part, name)
			assert.Contains(t, r.Causes[0].Title, test.title, name)
			assert.Equal(t, test.line, r.Causes[0].Line, name)
			assert.Equal(t, len(entries(1, test.log)), r.LineCount, "%s: of the whole log", name)
		}
	}
}

// A window of a part has only its lines, with their numbers in the whole log.
func TestWindowOfAPart(t *testing.T) {
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, partsLog)})
	failed := afterStep(model.StatusSuccess, model.StatusFailure, 7, "")
	plain := &model.Step{ID: 1, State: model.StatusFailure, ExitCode: 1}
	for name, test := range map[string]struct {
		step *model.Step
		q    WindowQuery
		want []int
	}{
		"the commands":                {failed, WindowQuery{From: 1, Part: model.PartCommands}, []int{1, 2}},
		"their end":                   {failed, WindowQuery{From: -1, Part: model.PartCommands}, []int{2}},
		"the after":                   {failed, WindowQuery{From: 1, Part: model.PartAfter}, []int{3, 4, 5}},
		"its end":                     {failed, WindowQuery{From: -2, Part: model.PartAfter}, []int{4, 5}},
		"what matches in it":          {failed, WindowQuery{From: 1, Grep: "error", Part: model.PartAfter}, []int{4}},
		"around its cause":            {failed, WindowQuery{AroundCause: true, Lines: 5, Part: model.PartAfter}, []int{3, 4, 5}},
		"the cause is not in it":      {failed, WindowQuery{AroundCause: true, Lines: 1, Part: model.PartCommands}, []int{2}},
		"without an after, all":       {plain, WindowQuery{From: 1, Part: model.PartCommands}, []int{1, 2, 3, 4, 5}},
		"and nothing of one it lacks": {plain, WindowQuery{From: 1, Part: model.PartAfter}, []int{}},
	} {
		got, err := NewWindows(logs, New(logs, Options{})).Window(t.Context(), test.step, test.q)
		require.NoError(t, err)
		assert.Equal(t, test.want, append([]int{}, numbers(got)...), name)
	}
}
