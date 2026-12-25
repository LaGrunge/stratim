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

package compiler

import (
	"maps"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// Selects tells whether the config has a step of a workflow run: what its
// conditions tell. With ignoreEvaluate those that need all variables are taken
// to be met.
func Selects(step *yaml_types.Container, meta metadata.Metadata, env map[string]string, ignoreEvaluate bool) (bool, error) {
	if ignoreEvaluate {
		return step.When.MatchIgnoringEvaluate(meta, false, env)
	}
	return step.When.Match(meta, false, env)
}

// Selection are the steps of a workflow the config has run, services and clones not
// among them.
type Selection struct {
	Steps []*yaml_types.Container
	// Unfed are those left out though their conditions are met.
	Unfed []Unfed
}

// Unfed is a step that has an input of each step with an output, when none of these
// steps runs.
type Unfed struct {
	Step, Output string
}

// Selected are the steps Compile compiles.
func (c *Compiler) Selected(conf *yaml_types.Workflow) (*Selection, error) {
	env := c.whenEnv()
	selected := new(Selection)
	for _, step := range conf.Steps.ContainerList {
		if c.local && !step.When.IsLocal() {
			continue
		}
		runs, err := Selects(step, c.metadata, env, false)
		if err != nil {
			return nil, err
		}
		if runs {
			selected.Steps = append(selected.Steps, step)
		}
	}
	if !slices.ContainsFunc(selected.Steps, func(step *yaml_types.Container) bool {
		return slices.ContainsFunc(step.Inputs, (*yaml_types.Input).OfEachStep)
	}) {
		return selected, nil
	}
	// one left out may be all another has inputs of
	all := yaml_types.OffersOf(conf.Steps.ContainerList)
	for more := true; more; {
		more = false
		offers := yaml_types.OffersOf(selected.Steps)
		var fed []*yaml_types.Container
		for _, step := range selected.Steps {
			output, err := wants(step, offers, all)
			if err != nil {
				return nil, err
			}
			if output == "" {
				fed = append(fed, step)
				continue
			}
			selected.Unfed = append(selected.Unfed, Unfed{Step: step.Name, Output: output})
			more = true
		}
		selected.Steps = fed
	}
	return selected, nil
}

// wants is the output the step needs of each step that has it, if none that runs
// does. One that makes such an output itself does without that of its workflow.
func wants(step *yaml_types.Container, offers, all yaml_types.Offers) (string, error) {
	for _, in := range step.Inputs {
		if !in.OfEachStep() || offers.ToOthers(step.Name, in.Output) || in.Default && slices.Contains(all[in.Output], step.Name) {
			continue
		}
		if !all.ToOthers(step.Name, in.Output) {
			return "", &ErrStepInputOfNone{name: step.Name, output: in.Output}
		}
		if !in.Optional {
			return in.Output, nil
		}
	}
	return "", nil
}

// whenEnv are the variables the conditions of the config see.
func (c *Compiler) whenEnv() map[string]string {
	env := make(map[string]string)
	maps.Copy(env, c.env)
	maps.Copy(env, c.nonPluginEnv)
	return env
}
