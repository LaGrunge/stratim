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

package events

import (
	"fmt"
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

// UntilKind is what a waiter waits for.
type UntilKind string

const (
	// UntilFinished waits for the pipeline to end.
	UntilFinished UntilKind = "finished"
	// UntilFailed waits for the first failure of a step, a workflow or the
	// pipeline whose failure is not ignored: of a workflow it took over too,
	// and not of one another pipeline runs again.
	UntilFailed UntilKind = "failed"
	// UntilStep waits for a step to end.
	UntilStep UntilKind = "step"
	// UntilStalled waits for a step that runs and wrote nothing to its log
	// for longer than its stall_after.
	UntilStalled UntilKind = "stalled"
)

// MaxUntilStepBytes is the longest name of the step of UntilStep.
const MaxUntilStepBytes = 128

// Until is the condition a waiter waits for.
type Until struct {
	Kind UntilKind
	// Step names the step of UntilStep: its name, or "workflow/step".
	Step string
}

// ParseUntil parses a condition: finished, failed, stalled or step:<name>;
// an empty one is finished.
func ParseUntil(s string) (Until, error) {
	switch {
	case s == "" || s == string(UntilFinished):
		return Until{Kind: UntilFinished}, nil
	case s == string(UntilFailed):
		return Until{Kind: UntilFailed}, nil
	case s == string(UntilStalled):
		return Until{Kind: UntilStalled}, nil
	case strings.HasPrefix(s, string(UntilStep)+":"):
		name := strings.TrimPrefix(s, string(UntilStep)+":")
		if strings.TrimSpace(name) == "" {
			return Until{}, fmt.Errorf("until %q: name the step", s)
		}
		if len(name) > MaxUntilStepBytes {
			return Until{}, fmt.Errorf("until: a step name has at most %d bytes", MaxUntilStepBytes)
		}
		return Until{Kind: UntilStep, Step: name}, nil
	default:
		return Until{}, fmt.Errorf("unknown until %q, want finished, failed, stalled or step:<name>", s)
	}
}

func (u Until) String() string {
	if u.Kind == UntilStep {
		return string(UntilStep) + ":" + u.Step
	}
	return string(u.Kind)
}

// Types are the types of the events that may change the condition.
func (u Until) Types() []Type {
	switch u.Kind {
	case UntilFailed:
		return []Type{StepFailed, WorkflowFinished, PipelineFinished}
	case UntilStep:
		return []Type{StepFinished, StepFailed, WorkflowFinished, PipelineFinished}
	case UntilStalled:
		return []Type{StepStalled, PipelineFinished}
	default:
		return []Type{PipelineFinished}
	}
}

// Watch tells, from the pipeline as it was last seen, the events after which
// the condition may have changed and has to be checked again; the others
// can be dropped. The end of the pipeline always may change it.
//
// Of UntilStalled it is a step.stalled.
//
// Of UntilFailed it is a failure that is not ignored, of a workflow it took over
// too, which has another pipeline. Of UntilStep it is the
// end of a step of the name or of a workflow with one, which ends the steps
// of it that were skipped; any end of a step or workflow while the steps of
// the pipeline are not known yet.
func (u Until) Watch(p *model.Pipeline) func(*Event) bool {
	switch u.Kind {
	case UntilFailed:
		takenOver := make(map[int64]bool)
		for _, r := range p.ReusedWorkflows {
			if r != nil && !r.AwaitsRerun && !r.State.IsDone() {
				takenOver[r.WorkflowID] = true
			}
		}
		return func(e *Event) bool {
			if e.PipelineID != p.ID {
				return e.Type == WorkflowFinished && takenOver[e.WorkflowID] && summary.Failed(model.StatusValue(e.Status))
			}
			switch e.Type {
			case StepFailed:
				return !e.Ignored
			case WorkflowFinished:
				return summary.Failed(model.StatusValue(e.Status))
			default:
				return e.Type == PipelineFinished
			}
		}
	case UntilStep:
		steps, workflows := make(map[int64]bool), make(map[int64]bool)
		known := false
		for _, w := range p.Workflows {
			for _, s := range w.Children {
				known = true
				if u.matches(w, s.Name) {
					steps[s.ID], workflows[w.ID] = true, true
				}
			}
		}
		return func(e *Event) bool {
			switch e.Type {
			case StepFinished, StepFailed:
				return !known || steps[e.StepID]
			case WorkflowFinished:
				return !known || workflows[e.WorkflowID]
			default:
				return e.Type == PipelineFinished
			}
		}
	case UntilStalled:
		return func(e *Event) bool { return e.Type == StepStalled || e.Type == PipelineFinished }
	default:
		return func(e *Event) bool { return e.Type == PipelineFinished }
	}
}

// The reasons a wait ends with.
const (
	// ReasonPipelineFinished is the end of the pipeline. Of a condition other
	// than finished it is not met: it can no longer be.
	ReasonPipelineFinished = "pipeline_finished"
	// ReasonPipelineFailed is a pipeline that failed without a step or
	// workflow that did, e.g. on an error of its config.
	ReasonPipelineFailed = "pipeline_failed"
	// ReasonWorkflowFailed is a workflow that failed without a step that
	// did.
	ReasonWorkflowFailed = "workflow_failed"
	// ReasonStepFailed is a step that failed and whose failure is not
	// ignored.
	ReasonStepFailed = "step_failed"
	// ReasonStepFinished is the end of the step waited for, in any state:
	// see Outcome.StepStatus.
	ReasonStepFinished = "step_finished"
	// ReasonNoSuchStep is a pipeline without the step waited for.
	ReasonNoSuchStep = "no_such_step"
	// ReasonStepStalled is a step that runs and wrote nothing to its log
	// for longer than its stall_after.
	ReasonStepStalled = "step_stalled"
)

// Reasons are all reasons a wait ends with, in the order they are
// documented.
var Reasons = []string{
	ReasonPipelineFinished, ReasonPipelineFailed, ReasonWorkflowFailed, ReasonStepFailed,
	ReasonStepFinished, ReasonNoSuchStep, ReasonStepStalled,
}

// UntilKinds are all kinds of conditions, in the order they are
// documented; step takes a name, as step:<name>.
var UntilKinds = []UntilKind{UntilFinished, UntilFailed, UntilStalled, UntilStep}

// Outcome is what a condition is in a pipeline.
type Outcome struct {
	// Done is a wait that ends: the condition is met, or can no longer be.
	Done bool
	// Met is a condition that is met.
	Met bool
	// Reason tells why it is done, one of the Reason constants.
	Reason string
	// StepStatus is, of UntilStep, the status the steps of the name ended
	// with: the one that matters most of them, see stepStatusOrder.
	StepStatus model.StatusValue
}

// Signals are what a pipeline does not show of itself, for Check.
type Signals struct {
	// Stalled is a step of the pipeline that stalled: told stalled by the
	// watchdog of the steps now, or by the step.stalled the waiter was woken
	// by, though the step may have resumed since.
	Stalled bool
	// Restarted are the workflows that did not pass, its own and those it took
	// over, that another pipeline runs again, by id: while the pipeline runs,
	// their failures are not waited for.
	Restarted map[int64]int64
}

// Check tells the condition in the pipeline, with its workflows and their
// steps, and the signals of it. The end of the pipeline comes first.
func (u Until) Check(p *model.Pipeline, s Signals) Outcome {
	switch u.Kind {
	case UntilFailed:
		return checkFailed(p, s.Restarted)
	case UntilStep:
		return u.checkStep(p)
	case UntilStalled:
		switch {
		case p.Status.IsDone():
			return Outcome{Done: true, Reason: ReasonPipelineFinished}
		case s.Stalled:
			return Outcome{Done: true, Met: true, Reason: ReasonStepStalled}
		}
		return Outcome{}
	default:
		if p.Status.IsDone() {
			return Outcome{Done: true, Met: true, Reason: ReasonPipelineFinished}
		}
		return Outcome{}
	}
}

func checkFailed(p *model.Pipeline, restarted map[int64]int64) Outcome {
	counts := func(workflowID int64) bool { return p.Status.IsDone() || restarted[workflowID] == 0 }
	for _, w := range p.Workflows {
		if counts(w.ID) && slices.ContainsFunc(w.Children, summary.StepFailed) {
			return Outcome{Done: true, Met: true, Reason: ReasonStepFailed}
		}
	}
	for _, w := range p.Workflows {
		if counts(w.ID) && summary.Failed(w.State) {
			return Outcome{Done: true, Met: true, Reason: ReasonWorkflowFailed}
		}
	}
	for _, r := range p.ReusedWorkflows {
		if r != nil && !r.AwaitsRerun && counts(r.WorkflowID) && summary.Failed(r.State) {
			return Outcome{Done: true, Met: true, Reason: ReasonWorkflowFailed}
		}
	}
	switch {
	case summary.Failed(p.Status):
		return Outcome{Done: true, Met: true, Reason: ReasonPipelineFailed}
	case p.Status.IsDone():
		return Outcome{Done: true, Reason: ReasonPipelineFinished}
	default:
		return Outcome{}
	}
}

// matches tells whether the step of the workflow is the one named: by its
// name, in any workflow, or by "workflow/step".
func (u Until) matches(w *model.Workflow, step string) bool {
	return step == u.Step || w.Name+"/"+step == u.Step
}

// stepStatusOrder orders the end states of steps by how much they matter:
// the status of steps of one name that ended differently, e.g. in the
// workflows of a matrix, is the first of theirs.
var stepStatusOrder = []model.StatusValue{
	model.StatusError, model.StatusFailure, model.StatusTimeout, model.StatusKilled,
	model.StatusCanceled, model.StatusDeclined, model.StatusSuccess, model.StatusSkipped,
}

// StatusRank is how much the end status of steps, or of pipelines, matters,
// by the order of stepStatusOrder: 0 the most; a status not in it after all
// of them.
func StatusRank(s model.StatusValue) int {
	if i := slices.Index(stepStatusOrder, s); i >= 0 {
		return i
	}
	return len(stepStatusOrder)
}

// checkStep is met once every step of the name has ended: of a matrix, the
// step of each of its workflows. One credited has, in the run it passed in.
func (u Until) checkStep(p *model.Pipeline) Outcome {
	found, running, anySteps := false, false, false
	rank := len(stepStatusOrder)
	for _, w := range p.Workflows {
		for _, s := range w.AllSteps() {
			anySteps = true
			if !u.matches(w, s.Name) {
				continue
			}
			found = true
			if !s.State.IsDone() {
				running = true
			}
			if i := slices.Index(stepStatusOrder, s.State); i >= 0 {
				rank = min(rank, i)
			}
		}
	}
	switch {
	case found && !running:
		return Outcome{Done: true, Met: true, Reason: ReasonStepFinished, StepStatus: stepStatusOrder[rank]}
	case !found && anySteps:
		return Outcome{Done: true, Reason: ReasonNoSuchStep}
	case p.Status.IsDone():
		return Outcome{Done: true, Reason: ReasonPipelineFinished}
	default:
		return Outcome{}
	}
}
