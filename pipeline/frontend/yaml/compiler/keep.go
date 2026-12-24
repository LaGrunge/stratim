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
	"cmp"
	"slices"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
)

// StepKind tells apart the steps of a workflow that may have the same name.
type StepKind string

const (
	StepKindClone     StepKind = "clone"
	StepKindService   StepKind = "service"
	StepKindStep      StepKind = "step" // checkouts too
	StepKindFinalizer StepKind = "finalizer"
)

// StepRef names a step of a workflow: the Nth, from 0, of its kind and name in the
// config. Those whose when leaves them out count too, so that a step has the same
// ref in each run of a config. Only steps without depends_on may share a name.
type StepRef struct {
	Kind StepKind
	Name string
	N    int
}

// KindOf is the kind of a compiled step, finalizer telling that its stage is one.
func KindOf(step *backend_types.Step, finalizer bool) StepKind {
	switch {
	case finalizer:
		return StepKindFinalizer
	case step.Type == backend_types.StepTypeClone:
		return StepKindClone
	case step.Type == backend_types.StepTypeService:
		return StepKindService
	}
	return StepKindStep
}

// RefOf is the ref of a compiled step.
func RefOf(step *backend_types.Step, finalizer bool) StepRef {
	return StepRef{Kind: KindOf(step, finalizer), Name: step.Name, N: step.N}
}

// WithSteps compiles only the steps runs takes, of those the config selects. The
// others count as done: what depends on one waits for what that one depends on.
func WithSteps(runs func(StepRef) bool) Option {
	return func(compiler *Compiler) {
		compiler.runs = runs
	}
}

// WithKeptVolume has the steps work in the volume an earlier run of the workflow
// left, not in one of their own; "" for one of their own.
func WithKeptVolume(name string) Option {
	return func(compiler *Compiler) {
		compiler.keptVolume = name
	}
}

func (c *Compiler) volume() string {
	return cmp.Or(c.keptVolume, c.prefix+"_default")
}

func (c *Compiler) runsOf(finalizers bool) func(*backend_types.Step) bool {
	if c.runs == nil {
		return nil
	}
	return func(step *backend_types.Step) bool { return c.runs(RefOf(step, finalizers)) }
}

// places count the steps of a config by kind and name.
type places map[StepRef]int

// next is the N of the next step of the kind and name.
func (p places) next(kind StepKind, name string) int {
	ref := StepRef{Kind: kind, Name: name}
	p[ref]++
	return p[ref] - 1
}

// keptStages are the stages with the steps that run alone, in their order.
func keptStages(stages []*backend_types.Stage, runs func(StepRef) bool) []*backend_types.Stage {
	for _, stage := range stages {
		stage.Steps = slices.DeleteFunc(stage.Steps, func(step *backend_types.Step) bool {
			return !runs(RefOf(step, stage.Finalizer))
		})
	}
	return slices.DeleteFunc(stages, func(stage *backend_types.Stage) bool { return len(stage.Steps) == 0 })
}

// compileKept stages the steps that run alone, after compile found all of them
// to stage. They are staged as all were: by their dependencies if isDAG, or one by
// one.
func (c dagCompiler) compileKept(isDAG bool, runs func(*backend_types.Step) bool) ([]*backend_types.Stage, error) {
	var kept []*dagCompilerStep
	left := make(map[string]*dagCompilerStep) // out, by name
	for _, s := range c.steps {
		if runs(s.step) {
			kept = append(kept, s)
		} else {
			left[s.name] = s
		}
	}
	if !isDAG {
		return dagCompiler{steps: kept}.compileSequence()
	}
	steps := make(map[string]*dagCompilerStep, len(kept))
	for _, s := range kept {
		s.dependsOn = throughLeft(s.dependsOn, left)
		steps[s.name] = s
	}
	return convertDAGToStages(steps)
}

// throughLeft replaces the dependencies on steps left out by those of these.
func throughLeft(deps constraint.DependsOn, left map[string]*dagCompilerStep) constraint.DependsOn {
	is := make(constraint.DependsOn, 0, len(deps))
	seen := make(map[string]struct{})
	for queue := slices.Clone(deps); len(queue) > 0; queue = queue[1:] {
		dep := queue[0]
		if _, ok := seen[dep.Name]; ok {
			continue
		}
		seen[dep.Name] = struct{}{}
		if s, ok := left[dep.Name]; ok {
			queue = append(queue, s.dependsOn...)
		} else {
			is = append(is, dep)
		}
	}
	return is
}
