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

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// resolveInputs finds, for the inputs of the steps that are of other workflows,
// which one of a matrix has them, and checks that it has.
func resolveInputs(items []*Item) error {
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
					if err := resolveInput(items, item, in); err != nil {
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

func resolveInput(items []*Item, item *Item, in *backend_types.Input) error {
	depends := false
	for _, dep := range item.DependsOn {
		depends = depends || dep.Name == in.Workflow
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
	if from == nil {
		return fmt.Errorf("none of the %d of its matrix has the variables of this workflow", named)
	}
	var step *SelectedStep
	for i := range from.Steps {
		if from.Steps[i].Name != in.Step {
			continue
		}
		if step != nil {
			return errors.New("more than one step has the name")
		}
		step = &from.Steps[i]
	}
	if step == nil {
		return errors.New("it has no such step, or its conditions leave it out")
	}
	if !slices.Contains(step.Outputs, in.Output) {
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

// compiledInputWorkflows are the other workflows the steps that run have inputs of.
func compiledInputWorkflows(config *backend_types.Config) (names []string) {
	for _, stage := range config.Stages {
		for _, step := range stage.Steps {
			for _, in := range step.Inputs {
				if in.Workflow != "" {
					names = append(names, in.Workflow)
				}
			}
		}
	}
	return names
}

// inputWorkflows is compiledInputWorkflows of a workflow that is not compiled: of
// its steps that are to run as far as their conditions tell.
func inputWorkflows(workflow *yaml_types.Workflow, meta metadata.Metadata, environ map[string]string, ignoreEvaluate bool) (names []string) {
	for _, step := range workflow.Steps.ContainerList {
		if runs, err := compiler.Selects(step, meta, environ, ignoreEvaluate); err == nil && !runs {
			continue
		}
		for _, in := range step.Inputs {
			if in.Workflow != "" {
				names = append(names, in.Workflow)
			}
		}
	}
	return names
}

// dependOnInputs adds the workflows inputs are of to what a workflow depends on:
// it cannot run before them, and need not say so. One it names itself stays as it
// is.
func dependOnInputs(on constraint.DependsOn, workflows []string, optional bool) constraint.DependsOn {
	on = slices.Clip(on)
	for _, name := range workflows {
		if !slices.ContainsFunc(on, func(d constraint.Dependency) bool { return d.Name == name }) {
			on = append(on, constraint.Dependency{Name: name, Optional: optional, Implied: true})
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
		for _, name := range compiledInputWorkflows(item.Config) {
			if !known[name] {
				return &pipeline_errors.PipelineError{
					Type:    pipeline_errors.PipelineErrorTypeCompiler,
					Message: fmt.Sprintf("workflow '%s': a step has an input of workflow '%s', and there is no such workflow", item.Workflow.Name, name),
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
