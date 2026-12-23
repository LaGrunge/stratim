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
	env := c.whenEnv()
	var selected []*yaml_types.Container
	for _, step := range conf.Steps.ContainerList {
		if c.local && !step.When.IsLocal() {
			continue
		}
		runs, err := Selects(step, c.metadata, env, false)
		if err != nil {
			return nil, err
		}
		if runs {
			selected = append(selected, step)
		}
	}
	return selected, nil
}

// whenEnv are the variables the conditions of the config see.
func (c *Compiler) whenEnv() map[string]string {
	env := make(map[string]string)
	maps.Copy(env, c.env)
	maps.Copy(env, c.nonPluginEnv)
	return env
}
