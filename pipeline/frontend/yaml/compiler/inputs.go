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
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
)

// orderByInputs has each of the steps run after those of its workflow it has
// inputs of: by a dependency if any of them has one. If none has, they run in
// their order, which a dependency would end, so it only checks that. Those
// before run before all of the steps. The stepNames are all steps of the config,
// the finalizers those of them that run after the steps.
func orderByInputs(steps, before []*dagCompilerStep, stepNames, finalizers map[string]struct{}) error {
	isDAG := newDAGCompiler(steps).isDAG()
	for i, step := range steps {
		for _, in := range step.step.Inputs {
			named := func(s *dagCompilerStep) bool { return s.name == in.Step }
			if in.Workflow != "" {
				continue
			}
			if countOf(steps, named)+countOf(before, named) > 1 {
				return &ErrStepInputAmbiguous{name: step.name, from: in.Step}
			}
			if slices.ContainsFunc(before, named) {
				continue
			}
			if _, isFinalizer := finalizers[in.Step]; isFinalizer {
				return &ErrStepDependsOnFinalizer{name: step.name, dep: in.Step}
			}
			at := slices.IndexFunc(steps, named)
			switch _, inConfig := stepNames[in.Step]; {
			case at < 0 && inConfig && in.Optional:
				// it does without
			case at < 0 && inConfig:
				return &ErrStepFilteredDependency{name: step.name, dep: in.Step}
			case at < 0:
				return &ErrStepMissingDependency{name: step.name, dep: in.Step}
			case isDAG:
				step.dependsOn = dependOn(step.dependsOn, in.Step)
			case at >= i:
				return &ErrStepInputOrder{name: step.name, from: in.Step}
			}
		}
	}
	return nil
}

func countOf(steps []*dagCompilerStep, is func(*dagCompilerStep) bool) (n int) {
	for _, s := range steps {
		if is(s) {
			n++
		}
	}
	return n
}

// dependOn is the dependencies with that on the step, which has to be there.
func dependOn(on constraint.DependsOn, name string) constraint.DependsOn {
	for i := range on {
		if on[i].Name == name {
			on = slices.Clone(on)
			on[i].Optional = false
			return on
		}
	}
	return append(slices.Clip(on), constraint.Dependency{Name: name, Implied: true})
}
