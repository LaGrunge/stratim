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

// Selected are the steps of the workflow the config has run, services and clones
// not among them. Compile compiles these.
func (c *Compiler) Selected(conf *yaml_types.Workflow) ([]*yaml_types.Container, error) {
	selected, _, err := c.choose(conf)
	return selected, err
}

// Unfed is a step left out though its conditions are met: it has an input of each
// step with an output, and none of these steps runs.
type Unfed struct {
	Step, Output string
}

// LeftUnfed are the steps the config does not have run for want of inputs.
func (c *Compiler) LeftUnfed(conf *yaml_types.Workflow) ([]Unfed, error) {
	_, unfed, err := c.choose(conf)
	return unfed, err
}

func (c *Compiler) choose(conf *yaml_types.Workflow) (selected []*yaml_types.Container, unfed []Unfed, err error) {
	env := c.whenEnv()
	for _, step := range conf.Steps.ContainerList {
		if c.local && !step.When.IsLocal() {
			continue
		}
		runs, err := Selects(step, c.metadata, env, false)
		if err != nil {
			return nil, nil, err
		}
		if runs {
			selected = append(selected, step)
		}
	}
	// one left out may be all another has inputs of
	for more := true; more; {
		more = false
		for i, step := range selected {
			output, err := wants(step, selected, conf.Steps.ContainerList)
			if err != nil {
				return nil, nil, err
			}
			if output != "" {
				unfed = append(unfed, Unfed{Step: step.Name, Output: output})
				selected = slices.Delete(selected, i, i+1)
				more = true
				break
			}
		}
	}
	return selected, unfed, nil
}

// wants is the output the step needs of each step that has it, if none that runs
// does. What it has of its workflow it does without: it may be the one that makes it.
func wants(step *yaml_types.Container, selected, all []*yaml_types.Container) (string, error) {
	for _, in := range step.Inputs {
		if !in.OfEachStep() || in.Default || in.Matches(step.Name, selected) {
			continue
		}
		if !in.Matches(step.Name, all) {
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
