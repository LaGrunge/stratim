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
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

func dependsOn(c *types.Container, name string) bool {
	return slices.ContainsFunc(c.DependsOn, func(d constraint.Dependency) bool { return d.Name == name })
}

func hasDependencies(steps []*types.Container) bool {
	return slices.ContainsFunc(steps, func(c *types.Container) bool { return !c.OnFinish && !c.DependsOn.IsZero() })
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
	direct := make([][]int, len(steps))
	for i := range steps {
		direct[i] = directlyBefore(steps, i, dag)
	}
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
			next := slices.Clone(direct[i])
			for len(next) > 0 {
				j := next[0]
				next = next[1:]
				if !seen[j] && j != i {
					seen[j] = true
					next = append(next, direct[j]...)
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
