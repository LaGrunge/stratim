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

package view

import (
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// RestartPlan tells what a restart of the failed workflows of a pipeline has to
// do, step by step: what passed is credited, and does not run again.
type RestartPlan struct {
	PipelineID int64 `json:"pipeline_id"`
	// FromID and FromNumber are the pipeline it goes on from: the newest restart
	// of the failed workflows, the pipeline itself if there is none.
	FromID     int64 `json:"from_id"`
	FromNumber int64 `json:"from_number"`
	// Key names what the plan does: a restart given it as plan_key, and the same run,
	// does that, or nothing if it would do something else by then.
	Key string `json:"key"`
	// Run are the steps asked to run though they passed.
	Run []string `json:"run,omitempty"`
	// FromStart tells that it was asked for with the workflows run from the start. A
	// restart is to be given it as well.
	FromStart bool `json:"from_start,omitempty"`
	// Workflows are those to run, Reused those taken over whole.
	Workflows []RestartPlanWorkflow `json:"workflows"`
	Reused    []ReusedView          `json:"reused,omitempty"`
	// Warnings are what the restart is to be warned of, in words, each once: those of
	// the config only about inputs, outputs and on_restart.
	Warnings []string `json:"warnings,omitempty"`
	// ConfigWarnings are how many others the config has: the page of the pipeline lists
	// them.
	ConfigWarnings int `json:"config_warnings,omitempty"`
	// Next tells what a restart does now, in words: with which config, too, as lines
	// added to it do not count for this pipeline.
	Next string `json:"next"`
} //	@name	RestartPlan

// What Next of a plan tells: the second sentence if a note has lines to add.
const (
	RestartPlanNext = "a restart with this key as plan_key does what the plan tells, with the config the pipeline ran with"
	RestartPlanAdds = "lines added to the config count from the next push on"
)

// RestartPlanWorkflow is the plan of a workflow, of a matrix each by itself.
type RestartPlanWorkflow struct {
	// WorkflowID and PipelineNumber are where it ran, Status is how it ended
	// there; none of one that is new in the config.
	WorkflowID     int64  `json:"workflow_id,omitempty"`
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	Status         string `json:"status,omitempty"`
	Name           string `json:"name"`
	// Variant is that of the workflow, as in WorkflowView.
	Variant string `json:"variant,omitempty"`
	// FromStep is the first step that has to run, but for those that passed and are
	// asked for, which may be before it; none if only those that run every time do, as
	// finalizers.
	FromStep string `json:"from_step,omitempty"`
	// WholeReason is why it runs from the start, absent if it does not have to:
	// new, run_gone, not_run, config_changed, variables_changed, steps_changed,
	// after, awaits_rerun, undeclared, clone_failed, merges_target, checkout_unknown,
	// checkout_changed, asked or unknown. More may come.
	// Whole tells it in words, WholeOf are the names it has: of the workflow, of
	// after, the variables, of variables_changed, or the steps that name no
	// inputs, of undeclared.
	WholeReason string   `json:"whole_reason,omitempty"`
	Whole       string   `json:"whole,omitempty"`
	WholeOf     []string `json:"whole_of,omitempty"`
	// Run, Credited and Skipped count its steps by what becomes of them.
	Run      int               `json:"run"`
	Credited int               `json:"credited"`
	Skipped  int               `json:"skipped,omitempty"`
	Steps    []RestartPlanStep `json:"steps"`
	// EstimateS is about how many seconds the steps that run take, by their
	// medians, and WholeS all of them; absent when that of one is not known.
	EstimateS *int64 `json:"estimate_s,omitempty"`
	WholeS    *int64 `json:"whole_s,omitempty"`
	// Mind are what the plan cannot settle.
	Mind []RestartPlanNote `json:"mind,omitempty"`
} //	@name	RestartPlanWorkflow

// RestartPlanNote is what the plan of a workflow cannot settle.
type RestartPlanNote struct {
	// Code is add_inputs: the step has to run and names no inputs; checkout_only:
	// the service or detached step starts anew, without what credited steps made for
	// it; files_gone: files of an input, of a workflow that is taken over, are not
	// there, and the step will fail; or optional_gone: it starts without those of an
	// optional input, which are not there any more. More may come.
	Code string `json:"code"`
	// Step is the one it is about, Text tells it in a sentence.
	Step string `json:"step,omitempty"`
	Text string `json:"text"`
	// Add is what to add to the config of the step, of add_inputs: lines of YAML
	// with all it may need, of which it is to keep what it does.
	Add string `json:"add,omitempty"`
} //	@name	RestartPlanNote

// RestartPlanStep is what becomes of a step, and why.
type RestartPlanStep struct {
	// Ref names the step in a request, as run: this one alone, of its
	// variant, while its name is that of all of the name.
	Ref  string `json:"ref"`
	Name string `json:"name"`
	// Kind is clone, service, step or finalizer.
	Kind string `json:"kind"`
	// StepID and PipelineNumber are where it ran, with its log, and Status is how
	// it ended there; absent of one that has not run.
	StepID         int64  `json:"step_id,omitempty"`
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	Status         string `json:"status,omitempty"`
	// Action is run, credit, or skip: it did not run before and need not.
	Action string `json:"action"`
	// Reason is why: failed, not_run, new, after, files_gone, asked, beside,
	// finalizer, clone, whole, passed, ignored or when. More may come. Why tells it
	// in words.
	Reason string `json:"reason"`
	Why    string `json:"why"`
	// Of is the step the reason names, of after and files_gone, or the workflow, of
	// files_gone.
	Of string `json:"of,omitempty"`
	// OnlyOnFailure: it runs only if a step before it fails again.
	OnlyOnFailure bool `json:"only_on_failure,omitempty"`
	// EstimateS is about how many seconds it takes, if known.
	EstimateS *int64 `json:"estimate_s,omitempty"`
} //	@name	RestartPlanStep

// StepTiming is when a step of a plan runs, for its estimate.
type StepTiming struct {
	// Stage and WholeStage are the stage it is of when the workflow goes on and
	// when it runs from the start, -1 for none; Daemon is waited for by none.
	Stage, WholeStage int
	Daemon            bool
	// LastS is how long it took when it last passed, -1 if it did not.
	LastS int64
}

// NewReusedView is the view of a workflow a pipeline took over.
func NewReusedView(r *model.ReusedWorkflow) ReusedView {
	return ReusedView{
		WorkflowID: r.WorkflowID, Name: r.Name, Variant: VariantOf(r.Environ), PipelineNumber: r.PipelineNumber,
		Status: string(r.State), AwaitsRerun: r.AwaitsRerun, OtherVariables: r.OtherVariables,
	}
}

// EstimateRestart tells how long the steps of the plan take, by the medians of the
// steps of their workflows in the repo; timings are those of the steps of each
// workflow, in their order.
func (s *Service) EstimateRestart(a *Access, repoID int64, plan *RestartPlan, timings [][]StepTiming) error {
	window, err := statsWindow(a, 0, s.clock())
	if err != nil {
		return err
	}
	medians := make(map[string]map[string]*statsSeries)
	for i := range plan.Workflows {
		w := &plan.Workflows[i]
		series, ok := medians[w.Name]
		if !ok {
			if series, err = stepSeries(a, repoID, w.Name, window); err != nil {
				return err
			}
			medians[w.Name] = series
		}
		for j := range w.Steps {
			step := &w.Steps[j]
			if of := series[step.Name]; of != nil {
				step.EstimateS = of.typical()
			}
			if step.EstimateS == nil && timings[i][j].LastS >= 0 {
				step.EstimateS = new(timings[i][j].LastS)
			}
		}
		w.EstimateS = stagesTake(w.Steps, timings[i], func(t *StepTiming) int { return t.Stage })
		w.WholeS = stagesTake(w.Steps, timings[i], func(t *StepTiming) int { return t.WholeStage })
	}
	return nil
}

// typical is the median of the last week, of the one before if none ran in it.
func (s *statsSeries) typical() *int64 {
	for _, week := range s.weeks {
		if m := quantile(week, median); m != nil {
			return m
		}
	}
	return nil
}

// stagesTake is how long the steps take that are of a stage: stages run one after
// another, the steps of one at once. Not known when that of a step is not.
func stagesTake(steps []RestartPlanStep, timings []StepTiming, stageOf func(*StepTiming) int) *int64 {
	longest := make(map[int]int64)
	for i := range steps {
		stage := stageOf(&timings[i])
		if stage < 0 || timings[i].Daemon || steps[i].OnlyOnFailure {
			continue
		}
		if steps[i].EstimateS == nil {
			return nil
		}
		longest[stage] = max(longest[stage], *steps[i].EstimateS)
	}
	total := int64(0)
	for _, s := range longest {
		total += s
	}
	return &total
}
