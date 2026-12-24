// Copyright 2025 Woodpecker Authors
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
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/matrix"
)

func SanitizePath(path string) string {
	return jsonnet.WorkflowName(path)
}

// filterMissingDependencies drops items with missing required deps and
// drops missing optional deps from items that survive. Loops until stable
// so a transitive removal doesn't kill an optional consumer.
func filterMissingDependencies(items []*Item) []*Item {
	for {
		kept := make([]*Item, 0, len(items))
		changed := false
		for _, item := range items {
			var resolved constraint.DependsOn
			missingRequired := false
			for _, dep := range item.DependsOn {
				if ContainsItemWithName(dep.Name, items) {
					resolved = append(resolved, dep)
					continue
				}
				if dep.Optional {
					changed = true
					continue
				}
				missingRequired = true
				break
			}
			if missingRequired {
				changed = true
				continue
			}
			item.DependsOn = resolved
			kept = append(kept, item)
		}
		items = kept
		if !changed {
			break
		}
	}
	return items
}

// selectYamls returns the file of the named workflow and, transitively, the
// files of the workflows it hard depends on.
func (b *PipelineBuilder) selectYamls(state *buildState, name string) ([]*YamlFile, error) {
	byName := make(map[string]*YamlFile, len(b.Yamls))
	for _, y := range b.Yamls {
		byName[SanitizePath(y.Name)] = y
	}
	if _, ok := byName[name]; !ok {
		return nil, nil
	}

	wanted := map[string]struct{}{name: {}}
	queue := []string{name}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		dependencies, err := b.workflowDependencies(state.source(byName[current]))
		if err != nil {
			return nil, err
		}
		// read again when built: a closure of many big files is not kept
		state.done(byName[current], current)
		for _, dep := range dependencies {
			if dep.Optional {
				continue
			}
			if _, ok := byName[dep.Name]; !ok {
				continue
			}
			if _, ok := wanted[dep.Name]; !ok {
				wanted[dep.Name] = struct{}{}
				queue = append(queue, dep.Name)
			}
		}
	}

	kept := make([]*YamlFile, 0, len(wanted))
	for _, y := range b.Yamls {
		if _, ok := wanted[SanitizePath(y.Name)]; ok {
			kept = append(kept, y)
		}
	}
	return kept, nil
}

// workflowDependencies resolves hard and optional dependencies for every matrix
// axis using the same variable substitution as a workflow build.
func (b *PipelineBuilder) workflowDependencies(src *workflowSource) (constraint.DependsOn, error) {
	axes, err := src.matrix()
	if err != nil {
		return nil, err
	}
	if len(axes) == 0 {
		axes = append(axes, matrix.Axis{})
	}

	var dependencies constraint.DependsOn
	for _, axis := range axes {
		workflow := &Workflow{Name: SanitizePath(src.file.Name), Environ: axis}
		workflowMetadata := b.GetWorkflowMetadata(workflow)
		config, err := b.parseWorkflow(src, axis, workflowMetadata)
		if err != nil {
			return nil, err
		}
		parsed := config.parsed
		dependencies = append(dependencies, dependOnInputs(parsed.DependsOn, inputWorkflows(parsed, workflowMetadata, config.environ, false), false)...)
	}
	return dependencies, nil
}

func ContainsItemWithName(name string, items []*Item) bool {
	for _, item := range items {
		if name == item.Workflow.Name {
			return true
		}
	}
	return false
}
