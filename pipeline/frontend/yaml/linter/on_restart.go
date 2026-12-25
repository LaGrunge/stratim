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
	case c.OnFinish && c.OnRestart == types.OnRestartRun:
		return newLinterError("`on_restart: run` does nothing for an `on_finish` step: it always runs", config.File, field, true)
	case c.OnRestart == types.OnRestartAlone && !runsAfterBoth(c):
		return newLinterError("`on_restart: alone` is for a step that runs after a success and a failure, or an `on_finish` step: it does nothing for others", config.File, field, true)
	}
	return lintOnRestartValue(config, c.OnRestart, field)
}

func lintOnRestartValue(config *WorkflowConfig, value types.OnRestart, field string) error {
	if value.Valid() {
		return nil
	}
	return newLinterError(fmt.Sprintf("`on_restart` must be %s or %s, not %q", types.OnRestartRun, types.OnRestartAlone, string(value)), config.File, field, false)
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
	// NoteJudges: the step runs after a failure too, so that steps that passed run again
	// with it if it did not pass itself. Nothing may be wrong with that.
	NoteJudges
)

// RestartNote tells of a step what a restart of its failed workflow makes of it, and
// is no fault of the config.
type RestartNote struct {
	Kind    NoteKind
	Step    string
	Message string
	// Add is what to add to the config of the step, of NoteNoInputs and NoteJudges: lines of YAML.
	Add string
}

// RestartNotes tell of what keeps a restart of the failed workflow from going on
// from a step: those that name no inputs, those that come after a step without
// outputs, whose files are not there then, and those that have others run again.
func RestartNotes(workflow *types.Workflow) []RestartNote {
	var notes []RestartNote
	steps := withInputs(workflow.Steps.ContainerList)
	before := stepsBefore(steps)
	dag := hasDependencies(steps)
	missed := missedSteps(steps, before)
	of := inputSteps(steps, before)
	unseen := unseenBy(steps, before) // the linter warns of these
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
			if judged, all := judgedBy(steps, before, dag, i); len(judged) > 0 {
				notes = append(notes, judgesNote(steps, i, judged, all, inputs.Suggest(of, i).Add+"\non_restart: "+string(types.OnRestartAlone)))
			}
			continue
		}
		if judged, all := judgedBy(steps, before, dag, i); len(judged) > 0 {
			notes = append(notes, judgesNote(steps, i, judged, all, "on_restart: "+string(types.OnRestartAlone)))
		}
		if c.OnFinish {
			continue
		}
		var without []string
		for _, j := range directlyBefore(steps, i, dag) {
			if !steps[j].Detached && steps[j].Outputs == nil && unseen[j] == nil && steps[j].OnRestart != types.OnRestartRun {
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

// judgesNote tells what a restart runs with the step at i, and what to add if it need not.
func judgesNote(steps []*types.Container, i int, judged []int, all bool, add string) RestartNote {
	so := "the whole workflow runs from the start, unless its `depends_on` names those it looks at"
	if !all {
		var names []string
		for _, j := range judged {
			names = append(names, steps[j].Name)
		}
		so = "a restart runs it together with " + inputs.List(names) + ", and with them what takes their files"
	}
	return RestartNote{
		Kind: NoteJudges, Step: steps[i].Name, Add: add,
		Message: "may look at what steps before it left on the machine, as it runs whether they passed or not: if it does not pass itself, " + so +
			"; if it needs nothing of that, as one that notifies or cleans up, add `on_restart: alone`",
	}
}

// inputSteps are the steps as inputs.Suggest takes them.
func inputSteps(steps []*types.Container, before [][]int) []inputs.Step {
	of := make([]inputs.Step, len(steps))
	dag := hasDependencies(steps)
	order := slices.ContainsFunc(steps, func(c *types.Container) bool { // a step they name puts them in none
		return c.OnFinish && slices.ContainsFunc(steps, func(other *types.Container) bool { return other.OnFinish && dependsOn(c, other.Name) })
	})
	last := -1 // the finalizer before
	for i, c := range steps {
		of[i] = inputs.Step{Name: c.Name, Kind: inputs.KindStep}
		of[i].OnSuccess, of[i].OnFailure = runsOn(c)
		of[i].NoOutputs = c.Outputs.None()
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

// runsAfterBoth tells whether a step runs whether those before it passed or not.
func runsAfterBoth(c *types.Container) bool {
	success, failure := runsOn(c)
	return c.OnFinish || success && failure
}

// judgedBy are the steps whose work the one at i may look at on the machine, all of them
// if it is a finalizer that names none. See continuation.Step.Judges.
func judgedBy(steps []*types.Container, before [][]int, dag bool, i int) (judged []int, all bool) {
	c := steps[i]
	if c.Detached || c.OnRestart == types.OnRestartAlone || !runsAfterBoth(c) {
		return nil, false
	}
	takes := func(name string) bool {
		return slices.ContainsFunc(c.Inputs, func(in *types.Input) bool { return in.Workflow == "" && (name == "" || in.Step == name) })
	}
	of := before[i]
	if c.OnFinish {
		named := slices.DeleteFunc(slices.Clone(of), func(j int) bool { return steps[j].OnFinish || !dependsOn(c, steps[j].Name) })
		names := slices.ContainsFunc(steps, func(s *types.Container) bool { return !s.OnFinish && dependsOn(c, s.Name) })
		switch {
		case names:
			of = named
		case takes(""):
			return nil, false
		default:
			all = true
		}
	} else if dag {
		of = directlyBefore(steps, i, dag)
	}
	for _, j := range of {
		if s := steps[j]; !s.Detached && !s.OnFinish && !takes(s.Name) {
			judged = append(judged, j)
		}
	}
	return judged, all
}

// takesOf tells whether the step takes files of one that runs.
func takesOf(c *types.Container, steps []*types.Container, runs []bool) bool {
	for i, s := range steps {
		if runs[i] && slices.ContainsFunc(c.Inputs, func(in *types.Input) bool { return in.Workflow == "" && in.Step == s.Name }) {
			return true
		}
	}
	return false
}

// missedSteps are the steps that run in some restart while another is credited: they miss what they need if they name no
// inputs. It is enough to look at each step failing alone, as the more fail, the less
// is credited. See continuation.Plan, which decides what runs.
func missedSteps(steps []*types.Container, before [][]int) []bool {
	missed := make([]bool, len(steps))
	dag := hasDependencies(steps)
	finalizers := slices.ContainsFunc(steps, func(c *types.Container) bool { return c.OnFinish })
	for failed, c := range steps {
		if _, all := judgedBy(steps, before, dag, failed); c.Detached || all { // all run then
			continue
		}
		// judges are those that have what they look at run too, pulls are those whose steps after them run too, not only those that take their
		// files; a finalizer that fails has no step run again
		runs, pulls, judges := make([]bool, len(steps)), make([]bool, len(steps)), make([]bool, len(steps))
		judges[failed] = true
		for i, c := range steps {
			pulls[i] = i == failed && !c.OnFinish
			runs[i] = c.OnFinish || pulls[i] || !c.Detached && c.OnRestart == types.OnRestartRun && finalizers
		}
		for more := true; more; {
			more = false
			for i, c := range steps {
				if judges[i] {
					judged, _ := judgedBy(steps, before, dag, i)
					for _, j := range judged {
						if !judges[j] {
							runs[j], judges[j], more = true, true, true
						}
					}
				}
				if c.OnFinish {
					continue
				}
				after := slices.ContainsFunc(before[i], func(j int) bool { return pulls[j] }) || takesOf(c, steps, runs)
				if !c.Detached && !pulls[i] && after {
					runs[i], pulls[i], more = true, true, true
				}
				if !runs[i] && !c.Detached { // which always starts
					continue
				}
				for _, j := range before[i] {
					if !runs[j] && steps[j].OnRestart == types.OnRestartRun {
						runs[j], more = true, true
					}
				}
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
