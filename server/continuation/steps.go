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

// Package continuation decides what a failed workflow does over when it goes on
// from the step that failed: which of its steps run, and which are credited, as
// they passed. Those that run start with the checkout and the files they name.
package continuation

import (
	"slices"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
)

// Role is what a step is to the plan of a restart.
type Role string

const (
	// RoleClone: the clone of the workflow or of one of its checkouts.
	RoleClone Role = "clone"
	// RoleDaemon: a service or detached step, which runs beside the others.
	RoleDaemon Role = "daemon"
	// RoleStep: one that others wait for.
	RoleStep Role = "step"
	// RoleFinalizer: it runs at the end of every run.
	RoleFinalizer Role = "finalizer"
)

func roleOf(kind compiler.StepKind, checkout, detached bool) Role {
	switch {
	case kind == compiler.StepKindClone || checkout:
		return RoleClone
	case kind == compiler.StepKindService || detached:
		return RoleDaemon
	case kind == compiler.StepKindFinalizer:
		return RoleFinalizer
	default:
		return RoleStep
	}
}

// mergesTarget tells whether a clone checks out the pull request merged with its target
// branch as that is when it runs, as the setting of the git plugin has it do: the commit
// it leaves is another each time.
func mergesTarget(env map[string]string) bool {
	merges, err := strconv.ParseBool(env["PLUGIN_MERGE_PULL_REQUEST"])
	return err == nil && merges && strings.HasPrefix(env["CI_PIPELINE_EVENT"], "pull_request")
}

// Step is a step of the workflow as its config has it.
type Step struct {
	compiler.StepRef
	Role Role
	// Before are the steps, by index, that end before it starts, all of them. Of a
	// finalizer they are not told: all steps do, whatever becomes of them.
	Before []int
	// Direct are those of Before it names, or the one right before it. Of a finalizer
	// they are other finalizers.
	Direct []int
	// Judges are the steps whose work it may look at on the machine, by index, as it runs
	// whether they passed or not: those it depends on, or without dependencies all before
	// it. One whose files it is brought is not among them. Of a finalizer those it names, or
	// all with JudgesAll.
	Judges []int
	// JudgesAll tells of a finalizer that it may look at what any step left there: it
	// names none, and is brought no files.
	JudgesAll bool
	// OnSuccess tells whether it runs when none failed so far.
	OnSuccess bool
	// Declared tells that its config names its inputs, be it none.
	Declared bool
	// Inputs are the outputs of other steps of the workflow it cannot start without.
	Inputs []Output
	// Optional are those it can.
	Optional []Output
	// Named are the steps of these whose files its own config names: what it has of its
	// workflow tells nothing of what it is for.
	Named []string
	// Outputs are the names of its own; NoOutputs tells that its config says there are none.
	Outputs   []string
	NoOutputs bool
	// OnFailure tells whether it runs when one did.
	OnFailure bool
	// Merges tells of a clone that it merges the target branch as that is by then, so the
	// next run may have other code.
	Merges bool
	// Unknown tells of a clone that is not one by the settings of a clone plugin the
	// server knows: what it does with the files is its own, whatever commit it leaves.
	Unknown bool
	// Machine tells that it can leave something on its machine: it is privileged, or has
	// a socket of it.
	Machine bool
	// OnRestart is what its config says of it.
	OnRestart yaml_types.OnRestart
}

// takes tells whether its own config names files of the step of the name.
func (s *Step) takes(name string) bool { return slices.Contains(s.Named, name) }

// Output is an output of a step of the workflow, by the name of the step.
type Output struct{ Step, Name string }

// StepsOf are the steps of a workflow compiled whole, in the order they are staged,
// given the images of the clone plugins the server knows.
func StepsOf(item *builder.Item, clonePlugins ...string) []Step {
	config := item.Config
	var steps []Step
	dag := make(map[bool]bool) // of the finalizers, and of the others
	for _, stage := range config.Stages {
		for _, s := range stage.Steps {
			dag[stage.Finalizer] = dag[stage.Finalizer] || len(s.DependsOn) > 0
		}
	}
	byName, finalizers := make(map[string]int), make(map[string]int)
	var done, last []int // of the stages before, those others wait for, and finalizers
	for _, stage := range config.Stages {
		first := len(steps)
		for _, s := range stage.Steps {
			ref := compiler.RefOf(s, stage.Finalizer)
			step := Step{
				StepRef:   ref,
				Role:      roleOf(ref.Kind, s.Checkout, s.Detached),
				OnSuccess: s.OnSuccess,
				OnFailure: s.OnFailure,
				OnRestart: yaml_types.OnRestart(s.OnRestart),
				Declared:  s.InputsDeclared,
				NoOutputs: s.NoOutputs,
			}
			step.Machine = s.Privileged || slices.ContainsFunc(s.Volumes, func(v string) bool {
				source, _, _ := strings.Cut(v, ":")
				return strings.HasSuffix(source, ".sock")
			})
			step.Merges = step.Role == RoleClone && mergesTarget(s.Environment)
			step.Unknown = ref.Kind == compiler.StepKindClone && !s.Checkout &&
				(len(s.Commands) > 0 || len(s.Entrypoint) > 0 || !utils.MatchImageDynamic(s.Image, clonePlugins...))
			for _, o := range s.Outputs {
				step.Outputs = append(step.Outputs, o.Name)
			}
			for _, in := range s.Inputs {
				o := Output{Step: in.Step, Name: in.Output}
				if in.Workflow == "" && !in.Default {
					step.Named = append(step.Named, in.Step)
				}
				switch {
				case in.Workflow != "":
				case in.Optional:
					step.Optional = append(step.Optional, o)
				default:
					step.Inputs = append(step.Inputs, o)
				}
			}
			if ref.Kind == compiler.StepKindStep && step.Role != RoleClone {
				if !dag[false] {
					step.Before = slices.Clone(done)
					step.Direct = done[max(len(done)-1, 0):]
				}
				for _, dep := range s.DependsOn {
					if i, ok := byName[dep]; dag[false] && ok {
						step.Direct = append(step.Direct, i)
						step.Before = append(append(step.Before, i), steps[i].Before...)
					}
				}
				slices.Sort(step.Before)
				step.Before = slices.Compact(step.Before)
				if step.Role == RoleStep && step.OnSuccess && step.OnFailure && step.OnRestart != yaml_types.OnRestartAlone {
					judges := step.Before
					if dag[false] {
						judges = step.Direct
					}
					for _, i := range judges {
						if steps[i].Role == RoleStep && !step.takes(steps[i].Name) {
							step.Judges = append(step.Judges, i)
						}
					}
				}
			}
			if step.Role == RoleFinalizer {
				if step.OnRestart != yaml_types.OnRestartAlone {
					step.JudgesAll = len(s.Finishes)+len(step.Named) == 0
					for i := range steps {
						if step.JudgesAll && steps[i].Role == RoleStep {
							step.Judges = append(step.Judges, i)
						}
					}
					for _, dep := range s.Finishes {
						if i, ok := byName[dep]; ok && steps[i].Role == RoleStep && !step.takes(dep) {
							step.Judges = append(step.Judges, i)
						}
					}
				}
				if !dag[true] {
					step.Direct = last[max(len(last)-1, 0):]
				}
				for _, dep := range s.DependsOn {
					if i, ok := finalizers[dep]; ok {
						step.Direct = append(step.Direct, i)
					}
				}
			}
			steps = append(steps, step)
		}
		for i := first; i < len(steps); i++ {
			if steps[i].Kind == compiler.StepKindStep && steps[i].Role != RoleClone {
				byName[steps[i].Name] = i
			}
			switch steps[i].Role {
			case RoleStep:
				done = append(done, i)
			case RoleFinalizer:
				finalizers[steps[i].Name] = i
				last = append(last, i)
			}
		}
	}
	return steps
}
