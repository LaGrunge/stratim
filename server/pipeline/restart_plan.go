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

package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// keepsWorkspace are the backends whose workspace is a volume that can be kept;
// dummy, that of tests, needs none.
var keepsWorkspace = []string{"docker", "dummy"}

// StepWishes are the steps of failed workflows a request credits, though they may
// have left something outside of what is kept, and those it runs, though they
// passed. Each is named by its ref (continuation.Refs), or for all it fits as
// workflow/step or by its name alone.
type StepWishes struct {
	Credit []string
	Run    []string
}

// RestartPlan is what a restart of the failed workflows of a pipeline does.
type RestartPlan struct {
	// Asked is the pipeline asked for, From the one it goes on from: the newest
	// restart of the failed workflows, itself if there is none.
	Asked, From *model.Pipeline
	Workflows   []*PlannedWorkflow
	Reused      []*model.ReusedWorkflow
	// Warnings are what the config or the plan warns of, in words.
	Warnings []string
}

// PlannedWorkflow is one that runs, whole or from a step.
type PlannedWorkflow struct {
	*continuation.Workflow
	Name    string
	Environ map[string]string
	// Ran is where it ran before, nil if it did not.
	Ran *WorkflowRun
	// Refs name its steps in a request, see continuation.Refs.
	Refs []string
	// Daemons tell of each step whether it runs beside the others, waited for by
	// none.
	Daemons []bool
	// Stages are those of the steps as it runs, WholeStages as it runs from the
	// start; a step it does not run is in none.
	Stages, WholeStages map[compiler.StepRef]int

	steps  []continuation.Step
	whole  *builder.Item
	before map[compiler.StepRef]ran.Run // how its steps ran
	row    *model.Workflow              // where; nil if it is not known
	wanted map[continuation.Output]string
	// volume is the one its run before left.
	volume string
	// compiled are its steps as the config that runs has them, those not to run
	// too.
	compiled map[compiler.StepRef]struct{}
}

// WorkflowRun is a workflow as it ran before.
type WorkflowRun struct {
	WorkflowID     int64
	PipelineNumber int64
	State          model.StatusValue
}

// PlanRestartFailed tells what a restart of the failed workflows of the pipeline
// does step by step, and changes nothing.
func PlanRestartFailed(ctx context.Context, store store.Store, asked *model.Pipeline, user *model.User, repo *model.Repo, wishes StepWishes) (*RestartPlan, error) {
	forge, err := restartForge(repo, asked)
	if err != nil {
		return nil, err
	}
	source, err := findRestartSource(store, repo, asked)
	if err != nil {
		return nil, err
	}
	order := &restartOrder{
		forge: forge, store: store, user: user, repo: repo, asked: asked,
		source: source, bySteps: true, wishes: wishes,
	}
	made, err := order.prepare(ctx)
	if err != nil {
		return nil, err
	}
	draft, planned, err := order.try(ctx, made)
	if err != nil {
		return nil, err
	}
	plan := &RestartPlan{Asked: asked, From: source.pipeline, Reused: draft.ReusedWorkflows, Workflows: planned.workflows}
	for _, w := range draft.Errors { // that some await a rerun of their own
		plan.Warnings = append(plan.Warnings, w.Message)
	}
	return plan, nil
}

// otherVariables are the names of those that are not the same in both.
func otherVariables(a, b map[string]string) []string {
	names := make(map[string]struct{})
	for _, vars := range []map[string]string{a, b} {
		for name := range vars {
			x, inA := a[name]
			y, inB := b[name]
			if x != y || inA != inB {
				names[name] = struct{}{}
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// sameFiles tells whether the configs are the same, in whatever order. The name of
// a file is that of its workflow: a stored one has lost the rest of its path.
func sameFiles(a, b []*forge_types.FileMeta) bool {
	byName := func(files []*forge_types.FileMeta) []*forge_types.FileMeta {
		return slices.SortedFunc(slices.Values(files), func(x, y *forge_types.FileMeta) int {
			return strings.Compare(builder.SanitizePath(x.Name), builder.SanitizePath(y.Name))
		})
	}
	return slices.EqualFunc(byName(a), byName(b), func(x, y *forge_types.FileMeta) bool {
		return builder.SanitizePath(x.Name) == builder.SanitizePath(y.Name) && bytes.Equal(x.Data, y.Data)
	})
}

// errReadRuns is a failure to read how the workflows ran.
type errReadRuns struct{ cause error }

func (e *errReadRuns) Error() string {
	return "read how the workflows to restart ran: " + e.cause.Error()
}

func (e *errReadRuns) Unwrap() error { return e.cause }

// stepsPlanner decides step by step what the workflows of a restart run.
type stepsPlanner struct {
	order   *restartOrder
	planned map[string]*PlannedWorkflow // by workflowKey
	// ranWith are the pipelines the workflows ran in, by id: why a workflow of it
	// cannot go on, if it cannot.
	ranWith map[int64]*continuation.Whole
	ran     *ran.Steps
}

func newStepsPlanner(order *restartOrder) *stepsPlanner {
	return &stepsPlanner{order: order, planned: make(map[string]*PlannedWorkflow), ranWith: make(map[int64]*continuation.Whole), ran: ran.New(order.store)}
}

// settle plans the workflows to run, given as they are compiled now. One it has not
// planned yet is compiled whole; one it has may not be able to go on any more, as
// the others that run or its steps are not those of the time before. It tells
// whether the items are as planned; else they are to be compiled again. That ends:
// each time a workflow is new to it, or one less goes on from a step.
func (p *stepsPlanner) settle(items []*builder.Item) (settled bool, _ error) {
	old := make(map[string]ranWorkflow, len(p.order.source.workflows))
	var ids []int64
	for _, wf := range p.order.source.workflows {
		old[wf.key()] = wf
		if wf.ID != 0 {
			ids = append(ids, wf.ID)
		}
	}
	rows, err := p.order.store.WorkflowsByID(ids...)
	if err != nil {
		return false, &errReadRuns{err}
	}
	runs := make(map[string]struct{}, len(items))
	for _, item := range items {
		runs[item.Workflow.Name] = struct{}{}
	}
	wanted := wantedBy(items)
	settled = true
	for _, item := range items {
		key := workflowKey(item.Workflow.Name, item.Workflow.Environ)
		w, known := p.planned[key]
		if !known {
			w = newPlannedWorkflow(item)
			if err := p.workflow(w, old[key], rows[old[key].ID], runs, wanted[key]); err != nil {
				return false, &errReadRuns{err}
			}
			p.planned[key] = w
			settled = settled && w.Whole != nil
			continue
		}
		if w.Whole != nil {
			continue
		}
		if why := w.cannotGoOn(item, runs); why != nil {
			w.Workflow, settled = continuation.RunWhole(w.steps, w.before, *why), false
			continue
		}
		had := w.Workflow
		if err := p.bySteps(w, wanted[key]); err != nil {
			return false, &errReadRuns{err}
		}
		settled = settled && !slices.ContainsFunc(w.steps, func(s continuation.Step) bool { return had.Runs(s.StepRef) != w.Runs(s.StepRef) })
	}
	return settled, nil
}

// wantedBy are the outputs the items have as inputs of others, by the workflowKey of
// those, with the name of the workflow that has them.
func wantedBy(items []*builder.Item) map[string]map[continuation.Output]string {
	wanted := make(map[string]map[continuation.Output]string)
	for _, item := range items {
		for _, stage := range item.Config.Stages {
			for _, step := range stage.Steps {
				for _, in := range step.Inputs {
					if in.Workflow == "" || in.Optional {
						continue
					}
					key := workflowKey(in.Workflow, in.Environ)
					if wanted[key] == nil {
						wanted[key] = make(map[continuation.Output]string)
					}
					wanted[key][continuation.Output{Step: in.Step, Name: in.Output}] = item.Workflow.Name
				}
			}
		}
	}
	return wanted
}

// bySteps plans what of a workflow runs; wanted are the outputs others wait for.
// Those it was planned with stay, so that no plan runs less than the one before.
func (p *stepsPlanner) bySteps(w *PlannedWorkflow, wanted map[continuation.Output]string) error {
	files := continuation.Files{Lack: make(map[continuation.Output]string), Wanted: make(map[continuation.Output]string)}
	maps.Copy(files.Wanted, wanted)
	maps.Copy(files.Wanted, w.wanted)
	w.wanted = files.Wanted
	needed := maps.Clone(files.Wanted)
	for _, s := range w.steps {
		for _, in := range s.Inputs {
			needed[in] = s.Name
		}
	}
	for o := range needed {
		why, err := p.lack(w, o)
		if err != nil {
			return err
		}
		files.Lack[o] = why
	}
	w.Workflow = continuation.Plan(w.steps, w.before, p.order.wishes.of(w), files)
	return nil
}

// lack tells why the files of an output of the workflow are not there, as it ran;
// "" if they are, or if the step did not run.
func (p *stepsPlanner) lack(w *PlannedWorkflow, o continuation.Output) (string, error) {
	why, _, err := p.lackOf(w.row, w.Ran.PipelineNumber, o)
	return why, err
}

// lackOf is lack of a workflow in row, which is of the pipeline with the number, and
// tells whether the step ran there.
func (p *stepsPlanner) lackOf(row *model.Workflow, number int64, o continuation.Output) (why string, existed bool, _ error) {
	step, err := p.ran.Find(row, number, o.Step)
	if gone, ok := errors.AsType[*ran.DeletedError](err); ok {
		return gone.Error(), true, nil
	}
	if err != nil || step == nil || step.State == model.StatusSkipped || step.State == model.StatusCanceled {
		return "", false, err
	}
	outputs, err := p.order.store.OutputsOfStep(step.ID)
	if err != nil {
		return "", true, err
	}
	return model.OutputOf(outputs, o.Name, step.Attempt).Lack(max(step.Finished, row.Finished), time.Now().Unix()), true, nil
}

// noteGone notes the steps to run whose input is of a workflow that is taken over,
// and is not there: such a step fails before it starts. Of a workflow that still
// runs elsewhere nothing is known yet.
func (p *stepsPlanner) noteGone(items []*builder.Item, planned []*PlannedWorkflow, reused []*model.ReusedWorkflow) error {
	taken := make(map[string]*model.ReusedWorkflow, len(reused))
	var ids []int64
	for _, r := range reused {
		taken[workflowKey(r.Name, r.Environ)] = r
		if r.WorkflowID != 0 {
			ids = append(ids, r.WorkflowID)
		}
	}
	rows, err := p.order.store.WorkflowsByID(ids...)
	if err != nil {
		return &errReadRuns{err}
	}
	for i, item := range items {
		for _, stage := range item.Config.Stages {
			for _, step := range stage.Steps {
				for _, in := range step.Inputs {
					from := taken[workflowKey(in.Workflow, in.Environ)]
					if in.Workflow == "" || in.Optional || from == nil {
						continue
					}
					why, err := p.lackOfTaken(from, rows[from.WorkflowID], continuation.Output{Step: in.Step, Name: in.Output})
					if err != nil {
						return &errReadRuns{err}
					}
					if why == "" {
						continue
					}
					planned[i].Mind = append(planned[i].Mind, continuation.Note{
						Code: continuation.NoteFilesGone, Step: step.Name,
						Text: fmt.Sprintf("step %s needs %s of %s/%s, which is taken over: %s: restart the whole pipeline to make it again",
							step.Name, in.Output, in.Workflow, in.Step, why),
					})
				}
			}
		}
	}
	return nil
}

// lackOfTaken is lack of a workflow that is taken over; row is nil if it is gone.
func (p *stepsPlanner) lackOfTaken(from *model.ReusedWorkflow, row *model.Workflow, o continuation.Output) (string, error) {
	switch {
	case from.WorkflowID == 0:
		return "the workflow did not run", nil
	case row == nil:
		return (&ran.DeletedError{PipelineNumber: from.PipelineNumber}).Error(), nil
	case row.Running():
		return "", nil
	}
	why, existed, err := p.lackOf(row, from.PipelineNumber, o)
	if err == nil && !existed {
		return "the step did not run", nil
	}
	return why, err
}

// cannotGoOn tells why the workflow, planned to go on from a step, has to run from
// the start by the item compiled of it; runs are the names of all that run again.
func (w *PlannedWorkflow) cannotGoOn(item *builder.Item, runs map[string]struct{}) *continuation.Whole {
	if why := runsAfter(item, runs); why != nil {
		return why
	}
	planned := make(map[compiler.StepRef]struct{}, len(w.steps))
	for _, s := range w.steps {
		planned[s.StepRef] = struct{}{}
	}
	if !maps.Equal(planned, w.compiled) {
		return &continuation.Whole{Code: continuation.WholeSteps}
	}
	return nil
}

// runsAfter tells that the item depends on one of those that run again.
func runsAfter(item *builder.Item, runs map[string]struct{}) *continuation.Whole {
	for _, name := range item.DependsOn.Names() {
		if _, ok := runs[name]; ok {
			return &continuation.Whole{Code: continuation.WholeAfter, Of: name}
		}
	}
	return nil
}

func newPlannedWorkflow(item *builder.Item) *PlannedWorkflow {
	w := &PlannedWorkflow{Name: item.Workflow.Name, Environ: item.Workflow.Environ, whole: item, steps: continuation.StepsOf(item)}
	w.Refs = continuation.Refs(w.Name, w.Environ, w.steps)
	for _, s := range w.steps {
		w.Daemons = append(w.Daemons, s.Daemon)
	}
	return w
}

// workflow plans one that ran as before, in row; runs are the names of all that
// run again, wanted the outputs others of them have as inputs.
func (p *stepsPlanner) workflow(w *PlannedWorkflow, before ranWorkflow, row *model.Workflow, runs map[string]struct{}, wanted map[continuation.Output]string) error {
	whole := func(why continuation.Whole) error {
		w.Workflow = continuation.RunWhole(w.steps, w.before, why)
		return nil
	}
	if before.ID == 0 {
		return whole(continuation.Whole{Code: continuation.WholeNew})
	}
	w.Ran = &WorkflowRun{WorkflowID: before.ID, PipelineNumber: before.PipelineNumber, State: before.State}
	if row == nil {
		return whole(continuation.Whole{Code: continuation.WholeRunGone})
	}
	var err error
	if w.before, err = p.ran.Of(row, before.PipelineNumber); err != nil {
		return err
	}
	w.row = row
	w.volume = row.Volume()
	if row.AgentID == 0 && len(row.ReusedSteps) == 0 {
		return whole(continuation.Whole{Code: continuation.WholeNotRun})
	}
	if before.AwaitsRerun {
		return whole(continuation.Whole{Code: continuation.WholeAwaits})
	}
	if why := runsAfter(w.whole, runs); why != nil {
		return whole(*why)
	}
	differs, err := p.differs(row.PipelineID)
	if err != nil {
		return err
	}
	if differs != nil {
		return whole(*differs)
	}
	if !slices.Contains(keepsWorkspace, row.Backend) {
		return whole(continuation.Whole{Code: continuation.WholeNotKept})
	}
	return p.bySteps(w, wanted)
}

// differs tells how what the pipeline with the id ran with is not what the
// restart runs with, nil if it is.
func (p *stepsPlanner) differs(pipelineID int64) (*continuation.Whole, error) {
	if why, known := p.ranWith[pipelineID]; known {
		return why, nil
	}
	ranIn, err := p.order.store.GetPipeline(pipelineID)
	if err != nil {
		return nil, err
	}
	files, err := pipelineConfigs(p.order.store, pipelineID)
	if err != nil {
		return nil, err
	}
	var why *continuation.Whole
	switch {
	case !sameFiles(files, p.order.files):
		why = &continuation.Whole{Code: continuation.WholeConfig}
	default:
		if names := otherVariables(ranIn.AdditionalVariables, p.order.variables); len(names) > 0 {
			why = &continuation.Whole{Code: continuation.WholeVariables, Of: strings.Join(names, ", ")}
		}
	}
	p.ranWith[pipelineID] = why
	return why, nil
}

// goesOn is how a workflow goes on, see builder.PipelineBuilder.
func (p *stepsPlanner) goesOn(workflow *builder.Workflow) *builder.GoesOn {
	w := p.planned[workflowKey(workflow.Name, workflow.Environ)]
	if w == nil || w.Whole != nil {
		return nil
	}
	w.compiled = make(map[compiler.StepRef]struct{}, len(w.steps))
	return &builder.GoesOn{Volume: w.volume, Runs: func(ref compiler.StepRef) bool {
		w.compiled[ref] = struct{}{}
		return w.Runs(ref)
	}}
}

// told is the plan of a workflow, with the stages of the item to run.
func (p *stepsPlanner) told(item *builder.Item) *PlannedWorkflow {
	w := p.planned[workflowKey(item.Workflow.Name, item.Workflow.Environ)]
	if w.Whole != nil {
		// as it runs: the config may have other steps once it is known what runs again
		now := newPlannedWorkflow(item)
		now.Ran, now.before = w.Ran, w.before
		now.Workflow = continuation.RunWhole(now.steps, now.before, *w.Whole)
		w = now
	}
	w.WholeStages, w.Stages = stagesOf(w.whole), stagesOf(item)
	return w
}

// stagesOf gives the stage of each step of a compiled workflow.
func stagesOf(item *builder.Item) map[compiler.StepRef]int {
	stages := make(map[compiler.StepRef]int)
	for i, stage := range item.Config.Stages {
		for _, s := range stage.Steps {
			stages[compiler.RefOf(s, stage.Finalizer)] = i
		}
	}
	return stages
}

// of are the wishes for the steps of the workflow.
func (s StepWishes) of(w *PlannedWorkflow) continuation.Says {
	refs := make(map[compiler.StepRef]string, len(w.steps))
	for i := range w.steps {
		refs[w.steps[i].StepRef] = w.Refs[i]
	}
	return func(ref compiler.StepRef) (yaml_types.OnRestart, continuation.By) {
		// what names it closer is told before what does not
		for _, name := range []string{refs[ref], w.Name + "/" + ref.Name, ref.Name} {
			switch {
			case slices.Contains(s.Run, name):
				return yaml_types.OnRestartRun, continuation.ByRequest
			case slices.Contains(s.Credit, name):
				return yaml_types.OnRestartReuse, continuation.ByRequest
			}
		}
		return "", ""
	}
}

// check refuses what names no step of the workflows, or none that can be so, and
// notes where a credit has no effect.
func (s StepWishes) check(workflows []*PlannedWorkflow) error {
	named := func(param, name string) (steps []*continuation.Decision, _ error) {
		var always *continuation.Decision
		for _, w := range workflows {
			for i := range w.Steps {
				d := &w.Steps[i]
				switch {
				case w.Refs[i] != name && d.Name != name && w.Name+"/"+d.Name != name:
				case d.Kind != compiler.StepKindStep:
					always = d
				default:
					steps = append(steps, d)
					if param == "credit" && w.Whole != nil {
						w.Mind = append(w.Mind, continuation.Note{
							Code: continuation.NoteCreditIgnored, Step: d.Name,
							Text: "step " + d.Name + " cannot be credited: the workflow runs from the start",
						})
					}
				}
			}
		}
		switch {
		case len(steps) > 0:
			return steps, nil
		case always != nil && always.Kind == compiler.StepKindClone:
			return nil, &ErrBadRequest{Msg: fmt.Sprintf("%s: %s is a clone: it runs with the first step alone", param, name)}
		case always != nil:
			return nil, &ErrBadRequest{Msg: fmt.Sprintf("%s: %s is a %s: it always runs", param, name, always.Kind)}
		}
		return nil, &ErrBadRequest{Msg: fmt.Sprintf("%s: no step %s in the workflows to run", param, name)}
	}
	for _, name := range s.Credit {
		steps, err := named("credit", name)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(steps, func(d *continuation.Decision) bool { return d.Ran != nil && d.Ran.Creditable() }) {
			return &ErrBadRequest{Msg: fmt.Sprintf("credit: %s did not pass: only a step that passed can be credited", name)}
		}
	}
	for _, name := range s.Run {
		if _, err := named("run", name); err != nil {
			return err
		}
	}
	return nil
}
