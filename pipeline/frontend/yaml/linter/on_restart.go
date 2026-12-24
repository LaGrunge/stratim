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

package linter

import (
	"fmt"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/inputs"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// lintOnRestart checks the on_restart of a step: only of one that may be
// credited, as services, detached steps, clones and finalizers always do the same.
func lintOnRestart(config *WorkflowConfig, c *types.Container, area string) error {
	if c.OnRestart == "" {
		return nil
	}
	field := fmt.Sprintf("%s.%s.on_restart", area, c.Name)
	switch {
	case area != "steps":
		return newLinterError("`on_restart` is only allowed on steps", config.File, field, false)
	case c.Detached:
		return newLinterError("`on_restart` does nothing for a detached step: it is always started again", config.File, field, true)
	case c.OnFinish:
		return newLinterError("`on_restart` does nothing for an `on_finish` step: it always runs", config.File, field, true)
	}
	return lintOnRestartValue(config, c.OnRestart, field)
}

func lintOnRestartValue(config *WorkflowConfig, value types.OnRestart, field string) error {
	if value.Valid() {
		return nil
	}
	return newLinterError(fmt.Sprintf("`on_restart` must be %s, not %q", types.OnRestartRun, string(value)), config.File, field, false)
}

// NoteKind is what a RestartNote is of.
type NoteKind int

const (
	// NoteNoInputs: the step names no inputs, so the workflow runs from the start if
	// it has to run in a restart.
	NoteNoInputs NoteKind = iota
	// NoteNoOutputs: the step names its inputs, but comes right after a step without
	// outputs, whose files it does not have. Nothing may be wrong with that.
	NoteNoOutputs
)

// RestartNote tells of a step what a restart of its failed workflow makes of it, and
// is no fault of the config.
type RestartNote struct {
	Kind    NoteKind
	Step    string
	Message string
	// Add is what to add to the config of the step, of NoteNoInputs: lines of YAML.
	Add string
}

// RestartNotes tell of what keeps a restart of the failed workflow from going on
// from a step: those that name no inputs, and those that come after a step without
// outputs, whose files are not there then.
func RestartNotes(workflow *types.Workflow) []RestartNote {
	var notes []RestartNote
	steps := workflow.Steps.ContainerList
	before := stepsBefore(steps)
	dag := hasDependencies(steps)
	missed := missedSteps(steps, before)
	of := inputSteps(steps, before)
	for i, c := range steps {
		if c.Detached {
			continue
		}
		if c.Inputs == nil {
			if missed[i] {
				add := inputs.Suggest(of, i)
				notes = append(notes, RestartNote{
					Kind: NoteNoInputs, Step: c.Name, Add: add.Add,
					Message: "names no `inputs`: if it has to run in a restart, the whole workflow runs from the start: " + add.Text,
				})
			}
			continue
		}
		if c.OnFinish {
			continue
		}
		var without []string
		for _, j := range directlyBefore(steps, i, dag) {
			if !steps[j].Detached && len(steps[j].Outputs) == 0 && steps[j].OnRestart != types.OnRestartRun {
				without = append(without, steps[j].Name)
			}
		}
		if len(without) > 0 {
			notes = append(notes, RestartNote{Kind: NoteNoOutputs, Step: c.Name, Message: "comes after " + inputs.List(without) +
				" without `outputs`: if it needs files of that, name them there and in its `inputs`; if it needs what is no file, set `on_restart: run` there"})
		}
	}
	return notes
}

// inputSteps are the steps as inputs.Suggest takes them.
func inputSteps(steps []*types.Container, before [][]int) []inputs.Step {
	of := make([]inputs.Step, len(steps))
	dag := hasDependencies(steps)
	order := slices.ContainsFunc(steps, func(c *types.Container) bool { return c.OnFinish && !c.DependsOn.IsZero() })
	last := -1 // the finalizer before
	for i, c := range steps {
		of[i] = inputs.Step{Name: c.Name, Kind: inputs.KindStep}
		of[i].OnSuccess, of[i].OnFailure = runsOn(c)
		for _, o := range c.Outputs {
			of[i].Outputs = append(of[i].Outputs, o.Name)
		}
		switch {
		case c.Detached:
			of[i].Kind = inputs.KindDetached
		case c.OnFinish:
			of[i].Kind = inputs.KindFinalizer
			for j, other := range steps {
				if other.OnFinish && (order && dependsOn(c, other.Name) || !order && j == last) {
					of[i].Direct = append(of[i].Direct, j)
				}
			}
			last = i
		default:
			of[i].Direct, of[i].Before = directlyBefore(steps, i, dag), before[i]
		}
	}
	return of
}

// runsOn tells whether a step runs after a success, and after a failure, whatever else
// its when has.
func runsOn(c *types.Container) (success, failure bool) {
	if c.When.IsEmpty() {
		return true, c.OnFinish
	}
	for _, when := range c.When.Constraints {
		success = success || len(when.Status) == 0 || slices.Contains(when.Status, pipeline.StatusSuccess)
		failure = failure || len(when.Status) == 0 && c.OnFinish || slices.Contains(when.Status, pipeline.StatusFailure)
	}
	return success, failure
}

func dependsOn(c *types.Container, name string) bool {
	return slices.ContainsFunc(c.DependsOn, func(d constraint.Dependency) bool { return d.Name == name })
}

func hasDependencies(steps []*types.Container) bool {
	return slices.ContainsFunc(steps, func(c *types.Container) bool { return !c.OnFinish && !c.DependsOn.IsZero() })
}

// missedSteps are the steps that run in some restart while another is credited: they miss what they need if they name no
// inputs. It is enough to look at each step failing alone, as the more fail, the less
// is credited. See continuation.Plan, which decides what runs.
func missedSteps(steps []*types.Container, before [][]int) []bool {
	missed := make([]bool, len(steps))
	finalizers := slices.ContainsFunc(steps, func(c *types.Container) bool { return c.OnFinish })
	for failed, c := range steps {
		if c.Detached {
			continue
		}
		runs := make([]bool, len(steps))
		for i, c := range steps {
			// a finalizer that fails has no step run again
			after := i == failed || !steps[failed].OnFinish && slices.Contains(before[i], failed)
			runs[i] = c.OnFinish || !c.Detached && (after || c.OnRestart == types.OnRestartRun && finalizers)
		}
		// what comes before a step comes before those after it: one look is enough
		for i := range steps {
			if steps[i].OnFinish || !runs[i] && !steps[i].Detached { // which always starts
				continue
			}
			for _, j := range before[i] {
				runs[j] = runs[j] || steps[j].OnRestart == types.OnRestartRun
			}
		}
		credits := false
		for i, c := range steps {
			credits = credits || !c.Detached && !runs[i]
		}
		for i := range steps {
			missed[i] = missed[i] || credits && runs[i]
		}
	}
	return missed
}

// directlyBefore are the steps the one at i depends on or, without dependencies,
// the one before it. A detached step may be one it depends on.
func directlyBefore(steps []*types.Container, i int, dag bool) (before []int) {
	if !dag {
		for j := i - 1; j >= 0; j-- {
			if !steps[j].Detached && !steps[j].OnFinish {
				return []int{j}
			}
		}
		return nil
	}
	for j, c := range steps {
		if j == i || c.OnFinish {
			continue
		}
		if dependsOn(steps[i], c.Name) || slices.ContainsFunc(steps[i].Inputs, func(in *types.Input) bool { return in.Workflow == "" && in.Step == c.Name }) {
			before = append(before, j)
		}
	}
	return before
}

// stepsBefore are, for each step, all that end before it starts; of a finalizer the
// finalizers it comes after too.
func stepsBefore(steps []*types.Container) [][]int {
	dag := hasDependencies(steps)
	before := make([][]int, len(steps))
	for i, c := range steps {
		seen := make(map[int]bool)
		if c.OnFinish {
			for j, other := range steps {
				if !other.Detached && (!other.OnFinish || j < i) {
					seen[j] = true
				}
			}
		} else {
			next := directlyBefore(steps, i, dag)
			for len(next) > 0 {
				j := next[0]
				next = next[1:]
				if !seen[j] && j != i {
					seen[j] = true
					next = append(next, directlyBefore(steps, j, dag)...)
				}
			}
		}
		for j := range steps { // through a detached step too, but not that itself
			if seen[j] && !steps[j].Detached {
				before[i] = append(before[i], j)
			}
		}
	}
	return before
}
