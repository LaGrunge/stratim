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

package model

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// breakOf judges the runs of a branch, the newest first.
func breakOf(failed FailedSteps, runs ...*Pipeline) *MainBreak {
	red := RedRuns(runs)
	var green *Pipeline
	if len(red) < len(runs) {
		green = runs[len(red)]
	}
	b := NewMainBreak(MainBreakBranch, red, green, failed)
	if b != nil {
		b.Owner = BreakOwner(runs)
	}
	return b
}

func TestMainBreak(t *testing.T) {
	run := func(id int64, status StatusValue, sender string) *Pipeline {
		return &Pipeline{ID: id, Number: id, Created: id * 10, Finished: id*10 + 1, Commit: fmt.Sprint("c", id), Branch: "main", Status: status, Sender: sender}
	}
	red := func(id int64, sender string) *Pipeline { return run(id, StatusFailure, sender) }
	green := func(id int64) *Pipeline { return run(id, StatusSuccess, "zoe") }
	restart := func(p *Pipeline, of int64) *Pipeline {
		p.Parent, p.Commit = of, fmt.Sprint("c", of)
		return p
	}
	is := func(b *MainBreak, confirmed bool, owner string, since, lastGreen int64) {
		t.Helper()
		require.NotNil(t, b)
		assert.Equal(t, []any{confirmed, owner, since}, []any{b.Confirmed, b.Owner, b.Red.Number})
		if lastGreen == 0 {
			assert.Nil(t, b.Green)
			assert.Zero(t, b.GreenAt)
			return
		}
		require.NotNil(t, b.Green)
		assert.Equal(t, []int64{lastGreen, lastGreen * 10}, []int64{b.Green.Number, b.GreenAt})
	}

	assert.Nil(t, breakOf(nil), "no run")
	assert.Nil(t, breakOf(nil, green(6), red(5, "anna")), "green now")
	assert.Nil(t, breakOf(nil, restart(green(6), 5), red(5, "anna"), green(4)), "a flake a restart did away with")

	b := breakOf(FailedSteps{5: {"b": 5, "a": 5}}, red(5, "anna"), green(4))
	is(b, false, "anna", 5, 4)
	assert.Equal(t, []string{"a", "b"}, b.Failed)
	assert.Equal(t, &BreakRun{ID: 5, Number: 5, Commit: "c5", FinishedAt: 51}, b.Red)

	is(breakOf(FailedSteps{5: {"unit": 5}, 6: {"unit": 6}}, restart(red(6, "bert"), 5), red(5, "anna"), green(4)), true, "anna", 5, 4)
	is(breakOf(FailedSteps{5: {"unit": 5}, 6: {"unit": 6, "e2e": 6}, 7: {"e2e": 7, "unit": 7}}, red(7, "carol"), red(6, "bert"), red(5, "anna"), green(4)),
		true, "carol", 5, 4)
	is(breakOf(FailedSteps{5: {"unit": 5}, 6: {"unit": 6}}, red(6, "dep[bot]"), red(5, "anna"), green(4)), true, "anna", 5, 4)
	is(breakOf(FailedSteps{5: {"unit": 5}}, red(5, "dep[bot]"), green(4)), false, "", 5, 4)
	is(breakOf(FailedSteps{8: {"unit": 8}, 9: {"unit": 9}}, red(9, "bert"), run(8, StatusTimeout, "anna")), true, "bert", 8, 0)

	// one that failed only other steps is another break, over by then
	is(breakOf(FailedSteps{203: {"soak": 203}, 204: {"report": 204}, 205: {"report": 205}}, red(205, "a"), red(204, "b"), red(203, "c"), green(202)), true, "a", 204, 202)
	is(breakOf(FailedSteps{5: {"unit": 5}, 6: {"e2e": 6}, 7: {"unit": 7}}, red(7, "a"), red(6, "b"), red(5, "c"), green(4)), true, "a", 7, 4)
	is(breakOf(FailedSteps{5: {"unit": 5}, 7: {"unit": 7}, 6: {"e2e": 6}}, red(7, "a"), red(6, "b"), green(5), red(5, "c")), false, "a", 7, 5)
	// a step that ran once, and whose failure a restart took over
	is(breakOf(FailedSteps{5: {"unit": 5, "soak": 5}, 6: {"soak": 5}}, restart(red(6, "b"), 5), red(5, "a"), green(4)), false, "a", 5, 4)
	is(breakOf(FailedSteps{5: {"unit": 5, "soak": 5}, 6: {"soak": 5, "unit": 6}}, restart(red(6, "b"), 5), red(5, "a"), green(4)), true, "a", 5, 4)

	// a config that is wrong twice is no flake; what failed no step for another reason may be
	wrong := func(id int64) *Pipeline { return run(id, StatusError, "anna") }
	is(breakOf(nil, wrong(6), wrong(5), green(4)), true, "anna", 5, 4)
	is(breakOf(nil, red(6, "anna"), red(5, "anna"), green(4)), false, "anna", 6, 4)
	is(breakOf(FailedSteps{5: {"unit": 5}}, wrong(6), red(5, "anna"), green(4)), false, "anna", 6, 4)

	// a forge may not tell the sender
	told := red(5, "")
	told.Author = "cleo"
	assert.Equal(t, "cleo", breakOf(nil, told).Owner)
}

// TestMainBreakSweep: of every strip of up to 4 runs, a red one is broken, for
// its last pusher to repair, never for who restarted, and confirmed by two at
// least.
func TestMainBreakSweep(t *testing.T) {
	type kind struct {
		status  StatusValue
		restart bool
		step    string
	}
	kinds := []kind{
		{StatusSuccess, false, ""},
		{StatusSuccess, true, ""},
		{StatusFailure, false, "a"},
		{StatusFailure, false, "b"},
		{StatusFailure, true, "a"},
		{StatusFailure, true, "b"},
		{StatusError, false, ""},
	}
	strips := [][]kind{{}}
	seen := 0
	for from, length := 0, 1; length <= 4; length++ {
		to := len(strips)
		for _, s := range strips[from:to] {
			for _, k := range kinds {
				strips = append(strips, append(slices.Clone(s), k))
			}
		}
		from = to
	}
	for _, strip := range strips[1:] {
		runs := make([]*Pipeline, len(strip))
		failed := make(FailedSteps)
		owner, red := "", 0
		for i, k := range strip {
			id := int64(len(strip) - i)
			runs[i] = &Pipeline{ID: id, Number: id, Status: k.status, Sender: fmt.Sprint("push", id)}
			if k.restart {
				runs[i].Parent, runs[i].Sender = 99, "restarter"
			}
			if k.step != "" {
				failed[id] = map[string]int64{k.step: id}
			}
			if k.status != StatusSuccess && red == i {
				red++
				if owner == "" && !k.restart {
					owner = runs[i].Sender
				}
			}
		}
		// red only by restarts: who pushed before them
		if !slices.ContainsFunc(strip[:red], func(k kind) bool { return !k.restart }) {
			if i := slices.IndexFunc(strip, func(k kind) bool { return !k.restart }); i >= 0 {
				owner = runs[i].Sender
			}
		}
		b := breakOf(failed, runs...)
		if red == 0 {
			require.Nil(t, b, "%v", strip)
			continue
		}
		seen++
		require.NotNil(t, b, "%v", strip)
		require.Equal(t, owner, b.Owner, "%v", strip)
		of := len(strip) - int(b.Red.ID) + 1 // the runs of the break
		require.LessOrEqual(t, of, red, "%v", strip)
		require.Equal(t, slices.ContainsFunc(strip[1:max(red, 1)], func(k kind) bool { return k.step == strip[0].step }), b.Confirmed, "%v", strip)
		for i := range of {
			require.Equal(t, strip[0].step, strip[i].step, "%v", strip)
		}
		require.True(t, of == red || strip[of].step != strip[0].step, "%v", strip)
		require.Equal(t, red < len(strip), b.Green != nil, "%v", strip)
	}
	assert.Greater(t, seen, 1000)
}

func TestInOrder(t *testing.T) {
	run := func(number, parent int64) *Pipeline {
		return &Pipeline{ID: number * 10, Number: number, Parent: parent}
	}
	order := func(origins map[int64]int64, runs ...*Pipeline) (numbers []int64, sure int) {
		ordered, sure := InOrder(runs, origins)
		for _, p := range ordered {
			numbers = append(numbers, p.Number)
		}
		return numbers, sure
	}
	numbers, sure := order(nil)
	assert.Empty(t, numbers)
	assert.Zero(t, sure)
	numbers, sure = order(map[int64]int64{90: 6, 80: 6, 70: 2}, run(9, 8), run(8, 6), run(7, 2), run(6, 0), run(5, 0))
	assert.Equal(t, []int64{9, 8, 6, 5, 7}, numbers)
	assert.Equal(t, 4, sure, "4 and 3, not among them, are newer than the restart of 2")
	_, sure = order(map[int64]int64{90: 2, 80: 2}, run(9, 2), run(8, 2))
	assert.Zero(t, sure)
	// 5 restarts an older one, and was stored after 7, which is not among them
	_, sure = order(map[int64]int64{80: 6, 75: 1}, run(8, 6), &Pipeline{ID: 75, Number: 5, Parent: 1})
	assert.Zero(t, sure, "7 is newer than the restart of 6")
}

func TestNewSuspect(t *testing.T) {
	for message, want := range map[string]Suspect{
		"Fix the join (#12)\n\nbody (#13)":                         {Title: "Fix the join (#12)", PullRequest: 12},
		"Merge pull request #7 from anna/x\n\nFix":                 {Title: "Merge pull request #7 from anna/x", PullRequest: 7},
		"Merge branch 'x'\n\nFix\n\nSee merge request grp/proj!34": {Title: "Merge branch 'x'", PullRequest: 34},
		"Fix (#12) and more\nas #13 told":                          {Title: "Fix (#12) and more"},
		"Fix (#99999999999999999999)":                              {Title: "Fix (#99999999999999999999)"},
		"":                                                         {},
		strings.Repeat("ы", 300) + " (#5)":                         {Title: strings.Repeat("ы", 200) + "…", PullRequest: 5},
	} {
		want.PipelineID, want.Number, want.Commit, want.Author, want.CreatedAt = 3, 2, "c", "anna", 9
		assert.Equal(t, &want, NewSuspect(&Pipeline{ID: 3, Number: 2, Commit: "c", Author: "anna", Sender: "bert", Created: 9, Message: message}))
	}
	assert.Equal(t, "bert", NewSuspect(&Pipeline{Sender: "bert"}).Author)
}

func TestMainBreakOwnerFor(t *testing.T) {
	b := &MainBreak{Owner: "bert", Confirmed: true, GreenAt: 60, Failed: []string{"a", "b"}}
	pull := &Pull{HeadCreatedAt: 61}
	assert.Equal(t, "bert", b.OwnerFor(pull, map[string]int64{"a": 1}))
	assert.Empty(t, b.OwnerFor(pull, map[string]int64{"a": 1, "own": 1}))
	assert.Empty(t, b.OwnerFor(pull, nil), "its config may be wrong")
	assert.Empty(t, b.OwnerFor(&Pull{HeadCreatedAt: 60}, map[string]int64{"a": 1}), "before it was green last")
	assert.Empty(t, (*MainBreak)(nil).OwnerFor(pull, map[string]int64{"a": 1}))
	b.Confirmed = false
	assert.Empty(t, b.OwnerFor(pull, map[string]int64{"a": 1}), "the branch may have flaked")
}

func TestFailedStepKey(t *testing.T) {
	a := FailedStep{PipelineID: 1, WorkflowID: 7, Workflow: "w", Environ: map[string]string{"x": "1", "y": "2"}, Step: "s"}
	b := FailedStep{PipelineID: 2, WorkflowID: 8, Workflow: "w", Environ: map[string]string{"y": "2", "x": "1"}, Step: "s"}
	assert.Equal(t, a.Key(), b.Key())
	b.Environ["y"] = "3"
	assert.NotEqual(t, a.Key(), b.Key())
	failed := make(FailedSteps)
	failed.Add(&a)
	failed.Add(&b)
	assert.Equal(t, FailedSteps{1: {a.Key(): 7}, 2: {b.Key(): 8}}, failed)
}
