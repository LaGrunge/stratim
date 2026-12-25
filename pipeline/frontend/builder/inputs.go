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

package builder

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.uber.org/multierr"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// resolveInputs finds, for the inputs of the steps that are of other workflows,
// which one of a matrix has them, and checks that it has. The variants are all the
// config has, those that do not run too.
func resolveInputs(items []*Item, variants []*Workflow) error {
	for _, item := range items {
		if item.Config == nil {
			continue
		}
		for _, stage := range item.Config.Stages {
			for _, step := range stage.Steps {
				for _, in := range step.Inputs {
					if in.Workflow == "" {
						continue
					}
					if err := resolveInput(items, variants, item, in); err != nil {
						return &pipeline_errors.PipelineError{
							Type: pipeline_errors.PipelineErrorTypeCompiler,
							Message: fmt.Sprintf("workflow '%s': step '%s': input '%s/%s' of workflow '%s': %s",
								item.Workflow.Name, step.Name, in.Step, in.Output, in.Workflow, err),
						}
					}
				}
			}
		}
	}
	return nil
}

func resolveInput(items []*Item, variants []*Workflow, item *Item, in *backend_types.Input) error {
	depends := false
	for _, dep := range item.DependsOn {
		depends = depends || dep.Name == in.Workflow
	}
	if !depends && in.Optional {
		return nil
	}
	if !depends {
		// one its depends_on has as optional is left out if it does not run
		return errors.New("the workflow does not run in this pipeline")
	}
	var from *Item
	named := 0
	for _, other := range items {
		if other.Workflow.Name != in.Workflow {
			continue
		}
		named++
		if !agree(item.Workflow.Environ, other.Workflow.Environ) {
			continue
		}
		if from != nil {
			return errors.New("more than one of its matrix has the variables of this workflow")
		}
		from = other
	}
	if from == nil && in.Optional {
		if i := slices.IndexFunc(variants, func(w *Workflow) bool { return w.Name == in.Workflow && agree(item.Workflow.Environ, w.Environ) }); i >= 0 {
			in.Environ = variants[i].Environ // it does not run
			return nil
		}
	}
	if from == nil {
		return fmt.Errorf("none of the %d of its matrix has the variables of this workflow", named)
	}
	named = 0
	steps := from.Steps
	for _, step := range steps {
		if step.Name == in.Step {
			named++
		}
	}
	if named > 1 {
		return errors.New("more than one step has the name")
	}
	if named == 0 {
		steps = from.LeftOut // of these more than one may have it, each for a when of its own
		if !slices.ContainsFunc(steps, func(s SelectedStep) bool { return s.Name == in.Step }) {
			return errors.New("it has no such step")
		}
		if !in.Optional {
			return errors.New("the step does not run: its conditions, or its own inputs, leave it out")
		}
	}
	if !slices.ContainsFunc(steps, func(s SelectedStep) bool { return s.Name == in.Step && slices.Contains(s.Outputs, in.Output) }) {
		return errors.New("the step has no such output")
	}
	in.Environ = from.Workflow.Environ
	return nil
}

func selectedSteps(selected []*yaml_types.Container) []SelectedStep {
	steps := make([]SelectedStep, len(selected))
	for i, step := range selected {
		steps[i].Name = step.Name
		for _, o := range step.Outputs {
			steps[i].Outputs = append(steps[i].Outputs, o.Name)
		}
	}
	return steps
}

// leftOut are the steps that are not among the selected.
func leftOut(all, selected []*yaml_types.Container) []SelectedStep {
	var left []*yaml_types.Container
	for _, step := range all {
		if !slices.Contains(selected, step) {
			left = append(left, step)
		}
	}
	return selectedSteps(left)
}

// warnUnfed tells of the steps that are left out for want of inputs: their conditions
// do not show it.
func warnUnfed(workflow string, unfed []compiler.Unfed) (warnings error) {
	for _, u := range unfed {
		warnings = multierr.Append(warnings, &pipeline_errors.PipelineError{
			Type:      pipeline_errors.PipelineErrorTypeCompiler,
			IsWarning: true,
			Message: fmt.Sprintf("workflow '%s': step '%s' does not run: it has the input '*/%s', its own or that of the workflow, and no step with that output runs; with `optional: true` it runs without",
				workflow, u.Step, u.Output),
		})
	}
	return warnings
}

// inputWorkflow is a workflow steps have inputs of, optional if that is all they are.
type inputWorkflow struct {
	name     string
	optional bool
}

func addInputWorkflow(all []inputWorkflow, name string, optional bool) []inputWorkflow {
	if name == "" {
		return all
	}
	for i := range all {
		if all[i].name == name {
			all[i].optional = all[i].optional && optional
			return all
		}
	}
	return append(all, inputWorkflow{name, optional})
}

// compiledInputWorkflows are the other workflows the steps that run have inputs of.
func compiledInputWorkflows(config *backend_types.Config) (workflows []inputWorkflow) {
	for _, stage := range config.Stages {
		for _, step := range stage.Steps {
			for _, in := range step.Inputs {
				workflows = addInputWorkflow(workflows, in.Workflow, in.Optional)
			}
		}
	}
	return workflows
}

// inputWorkflows is compiledInputWorkflows of a workflow that is not compiled: of
// its steps that are to run as far as their conditions tell.
func inputWorkflows(workflow *yaml_types.Workflow, meta metadata.Metadata, environ map[string]string, ignoreEvaluate bool) (workflows []inputWorkflow) {
	for _, step := range workflow.Steps.ContainerList {
		if runs, err := compiler.Selects(step, meta, environ, ignoreEvaluate); err == nil && !runs {
			continue
		}
		for _, in := range step.Inputs {
			workflows = addInputWorkflow(workflows, in.Workflow, in.Optional)
		}
	}
	return workflows
}

// dependOnInputs adds the workflows inputs are of to what a workflow depends on:
// it cannot run before them, and need not say so. One it names itself stays as it
// is. With optional all of them are.
func dependOnInputs(on constraint.DependsOn, workflows []inputWorkflow, optional bool) constraint.DependsOn {
	on = slices.Clip(on)
	for _, w := range workflows {
		if !slices.ContainsFunc(on, func(d constraint.Dependency) bool { return d.Name == w.name }) {
			on = append(on, constraint.Dependency{Name: w.name, Optional: optional || w.optional, Implied: true})
		}
	}
	return on
}

// checkCycles tells of workflows none of which could start, as each waits for
// another of them. One with inputs need not say that it waits.
func checkCycles(items []*Item) error {
	on := make(map[string][]string)
	for _, item := range items {
		on[item.Workflow.Name] = append(on[item.Workflow.Name], item.DependsOn.Names()...)
	}
	for _, item := range items {
		for _, dep := range item.DependsOn {
			if way := wayTo(on, dep.Name, item.Workflow.Name, make(map[string]bool)); way != nil {
				return &pipeline_errors.PipelineError{
					Type: pipeline_errors.PipelineErrorTypeCompiler,
					Message: fmt.Sprintf("workflows wait for each other, by depends_on or inputs, and none can start: %s",
						strings.Join(append([]string{item.Workflow.Name}, way...), " -> ")),
				}
			}
		}
	}
	return nil
}

// wayTo are the workflows from one to another by what each depends on, nil if there
// is no way.
func wayTo(on map[string][]string, from, to string, seen map[string]bool) []string {
	if from == to {
		return []string{to}
	}
	seen[from] = true
	for _, next := range on[from] {
		if seen[next] {
			continue
		}
		if way := wayTo(on, next, to, seen); way != nil {
			return append([]string{from}, way...)
		}
	}
	return nil
}

// checkInputWorkflows tells of inputs of workflows the config does not have at all:
// a workflow that depends on one that does not run is left out without a word.
func (b *PipelineBuilder) checkInputWorkflows(items []*Item) error {
	known := make(map[string]bool, len(b.Yamls))
	for _, y := range b.Yamls {
		known[SanitizePath(y.Name)] = true
	}
	for _, item := range items {
		if item.Config == nil {
			continue
		}
		for _, w := range compiledInputWorkflows(item.Config) {
			if !known[w.name] {
				return &pipeline_errors.PipelineError{
					Type:    pipeline_errors.PipelineErrorTypeCompiler,
					Message: fmt.Sprintf("workflow '%s': a step has an input of workflow '%s', and there is no such workflow", item.Workflow.Name, w.name),
				}
			}
		}
	}
	return nil
}

// agree tells that the variables both have are the same in both.
func agree(a, b map[string]string) bool {
	for name, value := range a {
		if other, both := b[name]; both && other != value {
			return false
		}
	}
	return true
}
