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

//go:build test

package setup

import (
	"sync"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// FaultyStore is a store whose writes fail when told, as a database that
// goes away for a while.
type FaultyStore struct {
	store.Store

	mu         sync.Mutex
	finishErr  error
	finishFail int
	// finishFailed counts the writes of a workflow's end failed so far.
	finishFailed int
	// finishBreaks has the next one panic once it is written.
	finishBreaks bool

	cancelLost  error
	stepEndErr  error
	stepEndFail int
	skipErr     error
}

func (f *FaultyStore) failStepSkip(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.skipErr = err
}

func (f *FaultyStore) failStepEnd(n int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stepEndFail, f.stepEndErr = n, err
}

func (f *FaultyStore) loseCancel(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelLost = err
}

// PipelineCancel writes the cancel; its answer is lost once, when told.
func (f *FaultyStore) PipelineCancel(pipeline *model.Pipeline) (bool, error) {
	won, err := f.Store.PipelineCancel(pipeline)
	f.mu.Lock()
	defer f.mu.Unlock()
	if lost := f.cancelLost; lost != nil {
		f.cancelLost = nil
		return false, lost
	}
	return won, err
}

func (f *FaultyStore) StepReport(step *model.Step, from model.StatusValue) (bool, error) {
	f.mu.Lock()
	if err := f.skipErr; err != nil && step.State == model.StatusSkipped {
		f.skipErr = nil
		f.mu.Unlock()
		return false, err
	}
	if f.stepEndFail > 0 && step.State.IsDone() {
		f.stepEndFail--
		err := f.stepEndErr
		f.mu.Unlock()
		return false, err
	}
	f.mu.Unlock()
	return f.Store.StepReport(step, from)
}

func (f *FaultyStore) failWorkflowFinish(n int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finishFail, f.finishErr = n, err
}

func (f *FaultyStore) breakAfterWorkflowFinish() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finishBreaks = true
}

func (f *FaultyStore) workflowFinishFailed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.finishFailed
}

func (f *FaultyStore) WorkflowFinish(workflow *model.Workflow) (bool, error) {
	f.mu.Lock()
	if f.finishFail > 0 {
		f.finishFail--
		f.finishFailed++
		err := f.finishErr
		f.mu.Unlock()
		return false, err
	}
	breaks := f.finishBreaks
	f.finishBreaks = false
	f.mu.Unlock()
	won, err := f.Store.WorkflowFinish(workflow)
	if breaks {
		panic("after the end of a workflow was written") //nolint:forbidigo
	}
	return won, err
}
