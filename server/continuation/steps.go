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
// they passed and what they made is still there. When in doubt a step runs.
package continuation

import (
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// Step is a step of the workflow as its config has it.
type Step struct {
	compiler.StepRef
	// Before are the steps, by index, that end before it starts, all of them.
	Before []int
	// Direct are those of Before it names, or the one right before it.
	Direct []int
	// Daemon: a service or detached step, which runs beside the others.
	Daemon bool
	// OnSuccess tells whether it runs when none failed so far.
	OnSuccess bool
	// Inputs are the outputs of other steps of the workflow whose files the server
	// brings it; those it has in the workspace are none, nor are those it starts
	// without.
	Inputs []Output
	// OnFailure tells whether it runs when one did.
	OnFailure bool
	// OnRestart is what its config says of it.
	OnRestart yaml_types.OnRestart

	uses yaml_types.Uses
}

// Output is an output of a step of the workflow, by the name of the step.
type Output struct{ Step, Name string }

// StepsOf are the steps of a compiled workflow, in the order they are staged.
func StepsOf(item *builder.Item) []Step {
	config := item.Config
	var steps []Step
	dag := false
	for _, stage := range config.Stages {
		for _, s := range stage.Steps {
			dag = dag || !stage.Finalizer && len(s.DependsOn) > 0
		}
	}
	byName := make(map[string]int)
	var done []int // the steps of the stages before, clones and services aside
	for _, stage := range config.Stages {
		first := len(steps)
		for _, s := range stage.Steps {
			ref := compiler.RefOf(s, stage.Finalizer)
			kind := ref.Kind
			step := Step{
				StepRef:   ref,
				Daemon:    s.Detached || kind == compiler.StepKindService,
				OnSuccess: s.OnSuccess,
				OnFailure: s.OnFailure,
				uses: yaml_types.Uses{
					// the workspace is what is kept
					Volumes: slices.DeleteFunc(slices.Clone(s.Volumes), func(volume string) bool {
						source, _, _ := yaml_types.ReadVolume(volume)
						return source == config.Volume
					}),
					Network: s.NetworkMode, Privileged: s.Privileged, Devices: s.Devices,
				},
			}
			for _, in := range s.Inputs {
				if in.Workflow == "" && !in.InWorkspace() && !in.Optional {
					step.Inputs = append(step.Inputs, Output{Step: in.Step, Name: in.Output})
				}
			}
			if kind == compiler.StepKindStep {
				if !dag {
					step.Before = slices.Clone(done)
					step.Direct = done[max(len(done)-1, 0):]
				}
				for _, dep := range s.DependsOn {
					if i, ok := byName[dep]; dag && ok {
						step.Direct = append(step.Direct, i)
						step.Before = append(append(step.Before, i), steps[i].Before...)
					}
				}
				slices.Sort(step.Before)
				step.Before = slices.Compact(step.Before)
			}
			steps = append(steps, step)
		}
		for i := first; i < len(steps); i++ {
			if steps[i].Kind == compiler.StepKindStep {
				byName[steps[i].Name] = i
				done = append(done, i)
			}
		}
	}
	return steps
}

// outside tells how the step may have left something the server does not keep,
// "" if it cannot. The daemons are the names of the steps beside it.
func (s *Step) outside(daemons []string) string {
	uses := s.uses
	uses.Beside = daemons
	left := uses.Outside()
	what := list(left.What)
	return map[yaml_types.OutsideCode]string{
		yaml_types.OutsideMachine:    "it mounts " + what + " of the machine",
		yaml_types.OutsideNetwork:    "it uses the network " + what,
		yaml_types.OutsideBeside:     "it may have changed " + what + ", which is started anew",
		yaml_types.OutsideVolume:     "it writes the volume " + what + ", and whether that is still as it left it is not known",
		yaml_types.OutsidePrivileged: "it is privileged, and what it changed on the machine is not known",
		yaml_types.OutsideDevice:     "it uses " + what + " of the machine, and what it changed there is not known",
	}[left.Code]
}

// list tells names as words do: a, b and c.
func list(names []string) string {
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	return strings.Join(names, "")
}
