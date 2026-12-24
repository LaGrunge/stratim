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

// Package ran tells which step of a workflow really ran, and in which pipeline:
// what it left, as its log and its outputs, is there. All who need that ask here.
package ran

import (
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Store has the steps of workflows.
type Store interface {
	StepListFromWorkflowFind(workflow *model.Workflow) ([]*model.Step, error)
}

// Step is a step as it ran, in the pipeline with its PipelineID and that Number.
type Step struct {
	*model.Step
	PipelineNumber int64
}

// Steps tells of steps, reading those of a workflow once.
type Steps struct {
	store Store
	of    map[int64][]*model.Step
}

// New makes one for a while: what changes after it read it, it does not tell.
func New(store Store) *Steps {
	return &Steps{store: store, of: make(map[int64][]*model.Step)}
}

// Find gives the step of the name of a workflow, which is of the pipeline with the
// number, as it ran; nil if it has none. Clones and services are none.
func (s *Steps) Find(w *model.Workflow, number int64, name string) (*Step, error) {
	steps, read := s.of[w.ID]
	if !read {
		var err error
		if steps, err = s.store.StepListFromWorkflowFind(w); err != nil {
			return nil, err
		}
		s.of[w.ID] = steps
	}
	for _, step := range steps {
		if step.Name == name && step.Type != model.StepTypeClone && step.Type != model.StepTypeService {
			return &Step{Step: step, PipelineNumber: number}, nil
		}
	}
	return nil, nil //nolint:nilnil // see above
}
