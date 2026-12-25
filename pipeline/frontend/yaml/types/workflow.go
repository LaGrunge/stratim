// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package types

import (
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types/base"
)

type (
	// Workflow defines a workflow configuration.
	Workflow struct {
		When        constraint.When      `yaml:"when,omitempty"`
		Workspace   Workspace            `yaml:"workspace,omitempty"`
		Clone       ContainerList        `yaml:"clone,omitempty"`
		Steps       ContainerList        `yaml:"steps,omitempty"`
		Services    ContainerList        `yaml:"services,omitempty"`
		Labels      map[string]string    `yaml:"labels,omitempty"`
		DependsOn   constraint.DependsOn `yaml:"depends_on,omitempty"`
		Concurrency Concurrency          `yaml:"concurrency,omitempty"`
		SkipClone   bool                 `yaml:"skip_clone,omitempty"`
		// Inputs are those of each step that names none, see GiveInputs.
		Inputs Inputs `yaml:"inputs,omitempty"`
		// Checkout are the other repositories the workflow builds with, of
		// revisions the server resolves when the pipeline is created.
		Checkout []Checkout `yaml:"checkout,omitempty"`
		// Priority orders the workflow among the queued workflows of its
		// repository: a higher one is handed to an agent before a lower one,
		// from MinPriority to MaxPriority; 0 if left out.
		Priority int `yaml:"priority,omitempty"`
		// Timeout ends the workflow when it runs longer, in place of the
		// repository's timeout, which is also its ceiling.
		Timeout base.Timeout `yaml:"timeout,omitempty"`
		// Crons are the schedules that run this workflow, by name.
		Crons map[string]Cron `yaml:"crons,omitempty"`
		// Deprecated: use when.status. TODO remove in next major.
		RunsOn []string `yaml:"runs_on,omitempty"`
	}

	// Workspace defines a pipeline workspace.
	Workspace struct {
		Base string
		Path string
	}
)

const (
	// MinPriority is the lowest priority a workflow may set.
	MinPriority = -10
	// MaxPriority is the highest priority a workflow may set.
	MaxPriority = 10
)

// GiveInputs gives the inputs of the workflow to the steps that name none, but for
// their own outputs. A step that runs after a failure does without those the failure
// left out. A detached step can have none.
func (w *Workflow) GiveInputs() {
	if len(w.Inputs) == 0 {
		return
	}
	for _, step := range w.Steps.ContainerList {
		if step.Inputs != nil || step.Detached {
			continue
		}
		_, afterFailure := step.RunsOn()
		step.Inputs = make(Inputs, 0, len(w.Inputs))
		for _, in := range w.Inputs {
			if in.Workflow == "" && in.Step == step.Name {
				continue
			}
			one := *in
			one.Default = true
			one.Optional = in.Optional || afterFailure
			step.Inputs = append(step.Inputs, &one)
		}
	}
}

// RunsOn tells whether a step runs after a success, and after a failure, whatever else
// its when has.
func (c *Container) RunsOn() (success, failure bool) {
	if c.When.IsEmpty() {
		return true, c.OnFinish
	}
	for _, when := range c.When.Constraints {
		success = success || len(when.Status) == 0 || slices.Contains(when.Status, pipeline.StatusSuccess)
		failure = failure || len(when.Status) == 0 && c.OnFinish || slices.Contains(when.Status, pipeline.StatusFailure)
	}
	return success, failure
}
