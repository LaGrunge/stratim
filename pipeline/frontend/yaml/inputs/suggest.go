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

// Package inputs tells which inputs a step may have to name that names none.
package inputs

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// Kind is what a step is to others that may need files of it.
type Kind int

const (
	// KindNone: no step can name it, as a service or a clone.
	KindNone Kind = iota
	// KindStep: one that others wait for.
	KindStep
	// KindDetached: a step nothing waits for.
	KindDetached
	// KindFinalizer: one that runs after all others.
	KindFinalizer
)

// Step is a step of a workflow.
type Step struct {
	Name string
	Kind Kind
	// Direct are the steps, by index, that it comes right after, Before all it
	// comes after. Of a finalizer Direct are other finalizers, and Before is not told.
	Direct, Before []int
	Outputs        []string
	// NoOutputs tells that its config says it leaves nothing for others.
	NoOutputs bool
	// OnSuccess and OnFailure tell when it runs.
	OnSuccess, OnFailure bool
}

// Suggestion is what to add to the config of a step.
type Suggestion struct {
	// Add are lines of YAML with the outputs of the steps it comes right after, of
	// which it is to keep those it needs.
	Add string
	// Text tells of them, a clause.
	Text string
	// Without are the steps it comes right after that name no outputs, nor that they
	// leave none.
	Without []string
}

// maxEarly are the most outputs named that a step does not come right after.
const maxEarly = 10

// Suggest tells what the step at i may have to name: the outputs of the steps it comes
// right after. A finalizer comes after all of them too, and may do without each.
func Suggest(steps []Step, i int) Suggestion {
	s := &steps[i]
	after := slices.Clone(s.Direct)
	if s.Kind == KindFinalizer {
		for j := range steps {
			if steps[j].Kind == KindStep {
				after = append(after, j)
			}
		}
	}
	var lines, early, without, twice []string
	add := func(j int, each func(from *Step, output string)) {
		from := &steps[j]
		if from.Kind != KindStep && from.Kind != KindFinalizer || len(from.Outputs) == 0 {
			return
		}
		if ambiguous(steps, i, from.Name) {
			if !slices.Contains(twice, from.Name) {
				twice = append(twice, from.Name)
			}
			return
		}
		for _, output := range from.Outputs {
			each(from, output)
		}
	}
	for _, j := range after {
		if from := &steps[j]; from.Kind == KindStep && len(from.Outputs) == 0 && !from.NoOutputs {
			without = append(without, from.Name)
		}
		add(j, func(from *Step, output string) {
			lines = append(lines, line(from.Name, output, s.OnFailure || !from.OnSuccess))
		})
	}
	for _, j := range furtherBack(steps, i, after) {
		add(j, func(from *Step, output string) { early = append(early, from.Name+"/"+output) })
	}
	more := max(len(lines)-types.MaxInputs, 0)
	lines = lines[:len(lines)-more]

	told := Suggestion{Add: "inputs: []", Text: "if the checkout is all it needs, add `inputs: []`"}
	if len(lines) > 0 {
		told.Add = "inputs:\n  - " + strings.Join(lines, "\n  - ")
		told.Text = "add those of the outputs before it that it needs, or `inputs: []` if the checkout is all"
	}
	if more > 0 {
		told.Text += fmt.Sprintf("; a step has %d inputs at most, and %d outputs are left out here", types.MaxInputs, more)
	}
	if len(twice) > 0 {
		told.Text += "; more than one step has the name " + List(twice) + ": give each its own to have outputs of it as inputs"
	}
	if s.Kind == KindStep && len(without) > 0 {
		told.Text += "; it comes after " + noOutputs(without)
		told.Without = without
	}
	if n := len(early) - maxEarly; n > 0 {
		early = append(early[:maxEarly], fmt.Sprintf("%d more", n))
	}
	if len(early) > 0 {
		told.Text += "; further back there are the outputs " + List(early)
	}
	return told
}

// ambiguous tells that an input of the step at i cannot be of a step of the name, as
// more than one it may be of has it.
func ambiguous(steps []Step, i int, name string) bool {
	n := 0
	for _, s := range steps {
		if s.Name == name && (s.Kind == KindStep || s.Kind == KindDetached || steps[i].Kind == KindFinalizer && s.Kind == KindFinalizer) {
			n++
		}
	}
	return n > 1
}

// furtherBack are the steps before the one at i that are not among those: of a
// finalizer all finalizers, as all other steps are.
func furtherBack(steps []Step, i int, those []int) (back []int) {
	before := steps[i].Before
	if steps[i].Kind == KindFinalizer {
		before = nil
		for next := slices.Clone(steps[i].Direct); len(next) > 0; next = next[1:] {
			if !slices.Contains(before, next[0]) {
				before = append(before, next[0])
				next = append(next, steps[next[0]].Direct...)
			}
		}
	}
	for _, j := range before {
		if !slices.Contains(those, j) && !slices.Contains(back, j) {
			back = append(back, j)
		}
	}
	slices.Sort(back)
	return back
}

// noOutputs tells of steps that have none.
func noOutputs(names []string) string {
	if len(names) == 1 {
		return names[0] + ", which has no `outputs`"
	}
	return List(names) + ", which have no `outputs`"
}

// List tells names as words do: a, b and c.
func List(names []string) string {
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	return strings.Join(names, "")
}

// plainName is a name of a step that needs no quotes, and is short for an input.
var plainName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_. -]*[A-Za-z0-9]$|^[A-Za-z]$`)

// line is an input as a config has it.
func line(step, output string, optional bool) string {
	plain := plainName.MatchString(step)
	if plain && !optional {
		return step + "/" + output
	}
	if !plain {
		step = strconv.Quote(step)
	}
	line := "{step: " + step + ", output: " + output
	if optional {
		line += ", optional: true"
	}
	return line + "}"
}
