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

package ran

import (
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Run is a step as it ran, or was credited then.
type Run struct {
	compiler.StepRef
	model.ReusedStep
	// Credited: it ran in a run before, and passed there for the one it is told of.
	Credited bool
	// Ignored: its failure does not fail its workflow. Not told of one stopped, or
	// that may have been.
	Ignored bool
}

// Creditable tells whether it ended so that it need not run again: it passed, or
// its failure is ignored. One that could not start, or was stopped before its end,
// has not told how it goes.
func (r *Run) Creditable() bool {
	return r.State == model.StatusSuccess || r.Ignored && (r.State == model.StatusFailure || r.State == model.StatusTimeout)
}

// Runs are the steps of a workflow, which ran in the pipeline of the number,
// those it credited itself among them, by what names them.
func Runs(workflow *model.Workflow, number int64, steps []*model.Step) map[compiler.StepRef]Run {
	runs := make(map[compiler.StepRef]Run, len(steps)+len(workflow.ReusedSteps))
	// a step has one state for its own time that was up and for that of its
	// workflow: only of one that ended by itself is it known to be its own
	byItself := workflow.State == model.StatusFailure && workflow.Error == ""
	for _, r := range workflow.ReusedSteps {
		ref := compiler.StepRef{Kind: compiler.StepKind(r.Kind), Name: r.Name, N: r.N}
		runs[ref] = Run{StepRef: ref, ReusedStep: *r, Credited: true, Ignored: r.State.IsFailure()}
	}
	for _, s := range steps {
		ref := compiler.StepRef{Kind: kindOf(s), Name: s.Name, N: s.N}
		runs[ref] = Run{
			StepRef: ref,
			ReusedStep: model.ReusedStep{
				Kind: string(ref.Kind), Name: ref.Name, N: ref.N,
				StepID: s.ID, PipelineNumber: number, State: s.State, Started: s.Started, Finished: s.Finished, Commit: workflow.BuiltCommit,
			},
			Ignored: s.Failure == model.FailureIgnore && (s.State != model.StatusTimeout || byItself),
		}
	}
	return runs
}

func kindOf(s *model.Step) compiler.StepKind {
	switch {
	case s.Finalizer:
		return compiler.StepKindFinalizer
	case s.Type == model.StepTypeClone:
		return compiler.StepKindClone
	case s.Type == model.StepTypeService:
		return compiler.StepKindService
	}
	return compiler.StepKindStep
}
