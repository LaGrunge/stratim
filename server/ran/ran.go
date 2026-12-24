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
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Store has the steps of workflows.
type Store interface {
	StepListFromWorkflowFind(workflow *model.Workflow) ([]*model.Step, error)
	StepGet(stepID int64) (*model.Step, error)
	OutputsOfStep(stepID int64) ([]*model.StepOutput, error)
}

// Step is a step as it ran, in the pipeline with its PipelineID and that Number.
type Step struct {
	*model.Step
	PipelineNumber int64
}

// DeletedError is a step a workflow credited, whose pipeline was deleted since.
type DeletedError struct{ PipelineNumber int64 }

func (e *DeletedError) Error() string {
	return fmt.Sprintf("pipeline #%d that made it was deleted", e.PipelineNumber)
}

// Steps tells of steps, reading those of a workflow once.
type Steps struct {
	store Store
	of    map[int64]map[compiler.StepRef]Run // by the workflow
	rows  map[int64]*model.Step              // by the step; nil for one deleted
}

// New makes one for a while: what changes after it read it, it does not tell.
func New(store Store) *Steps {
	return &Steps{store: store, of: make(map[int64]map[compiler.StepRef]Run), rows: make(map[int64]*model.Step)}
}

// Of are the Runs of a workflow, which is of the pipeline with the number.
func (s *Steps) Of(w *model.Workflow, number int64) (map[compiler.StepRef]Run, error) {
	if runs, read := s.of[w.ID]; read {
		return runs, nil
	}
	steps, err := s.store.StepListFromWorkflowFind(w)
	if err != nil {
		return nil, err
	}
	for _, step := range steps {
		s.rows[step.ID] = step
	}
	s.of[w.ID] = Runs(w, number, steps)
	return s.of[w.ID], nil
}

// Find gives the step of the name of a workflow, which is of the pipeline with the
// number, as it ran, there or in the one it was credited from; nil if it has none,
// a *DeletedError if that is gone. Clones and services are none, and a step goes
// before a finalizer.
func (s *Steps) Find(w *model.Workflow, number int64, name string) (*Step, error) {
	runs, err := s.Of(w, number)
	if err != nil {
		return nil, err
	}
	var named []Run
	for ref, run := range runs {
		if ref.Name == name && (ref.Kind == compiler.StepKindStep || ref.Kind == compiler.StepKindFinalizer) {
			named = append(named, run)
		}
	}
	if len(named) == 0 {
		return nil, nil //nolint:nilnil // see above
	}
	run := slices.MinFunc(named, func(a, b Run) int {
		if a.StepRef.Kind != b.StepRef.Kind {
			return cmp.Compare(rank(a), rank(b))
		}
		return cmp.Compare(a.StepRef.N, b.StepRef.N)
	})
	row, read := s.rows[run.StepID]
	if !read {
		row, err = s.store.StepGet(run.StepID)
		if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			return nil, err
		}
		if err != nil {
			row = nil
		}
		s.rows[run.StepID] = row
	}
	if row == nil {
		return nil, &DeletedError{PipelineNumber: run.PipelineNumber}
	}
	return &Step{Step: row, PipelineNumber: run.PipelineNumber}, nil
}

func rank(r Run) int {
	if r.StepRef.Kind == compiler.StepKindFinalizer {
		return 1
	}
	return 0
}

// Kept is the output of a step of the workflow, which is of the pipeline with the
// number, nil if there are no files of it. The step is found as Find does.
func (s *Steps) Kept(w *model.Workflow, number int64, name, output string) (*model.StepOutput, error) {
	_, o, err := s.output(w, number, name, output)
	if _, gone := errors.AsType[*DeletedError](err); gone || err == nil && (o == nil || o.State != model.OutputKept || o.Expires <= time.Now().Unix()) {
		return nil, nil //nolint:nilnil // see above
	}
	return o, err
}

// output finds an output, nil if the server was not told of it, and its step, nil if
// that did not run.
func (s *Steps) output(w *model.Workflow, number int64, name, output string) (*Step, *model.StepOutput, error) {
	step, err := s.Find(w, number, name)
	if err != nil || step == nil || step.State == model.StatusSkipped || step.State == model.StatusCanceled {
		return nil, nil, err
	}
	outputs, err := s.store.OutputsOfStep(step.ID)
	return step, model.OutputOf(outputs, output, step.Attempt), err
}

// Lack is what became of the files of an output.
type Lack struct {
	// Why there are none, "" if there are, or if the step did not run.
	Why string
	// Ran tells that the step did, Had that there may have been files once.
	Ran, Had bool
	// Expired is when they did, 0 if that is not why.
	Expired int64
}

// Lack tells of the files of an output of a step of the workflow, which is of the
// pipeline with the number. The step is found as Find does.
func (s *Steps) Lack(w *model.Workflow, number int64, name, output string) (Lack, error) {
	step, o, err := s.output(w, number, name, output)
	if gone, ok := errors.AsType[*DeletedError](err); ok {
		return Lack{Why: gone.Error(), Ran: true, Had: true}, nil
	}
	if err != nil || step == nil {
		return Lack{}, err
	}
	why := o.Lack(max(step.Finished, w.Finished), time.Now().Unix())
	lack := Lack{Why: why, Ran: true, Had: o != nil && o.State == model.OutputKept}
	if lack.Had && why != "" {
		lack.Expired = o.Expires
	}
	return lack, nil
}
