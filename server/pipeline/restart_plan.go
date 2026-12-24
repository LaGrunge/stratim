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
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// StepWishes are the steps of failed workflows a request runs, though they passed.
// Each is named by its ref (continuation.Refs), or for all it fits as workflow/step
// or by its name alone.
type StepWishes []string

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
// does step by step, and changes nothing. Its config is built when it has the turn.
func PlanRestartFailed(ctx context.Context, store store.Store, asked *model.Pipeline, user *model.User, repo *model.Repo, wishes StepWishes, turn Turn) (*RestartPlan, error) {
	forge, err := restartForge(repo, asked)
	if err != nil {
		return nil, err
	}
	if NeverApproved(asked) {
		return nil, &ErrConflict{Msg: fmt.Sprintf("nobody approved #%d, so nothing of it ran: a restart waits for an approval, and all of it runs then", asked.Number)}
	}
	source, err := findRestartSource(store, repo, asked)
	if err != nil {
		return nil, err
	}
	order := &restartOrder{
		forge: forge, store: store, user: user, repo: repo, asked: asked,
		source: source, bySteps: true, wishes: wishes, turn: turn,
	}
	made, err := order.prepare(ctx)
	if err != nil {
		return nil, err
	}
	if err := order.try(ctx, made); err != nil {
		return nil, err
	}
	draft, planned := order.tried.draft, order.tried.items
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
	w.wanted = maps.Clone(w.wanted)
	if w.wanted == nil {
		w.wanted = make(map[continuation.Output]string)
	}
	maps.Copy(w.wanted, wanted)
	files, err := continuation.FilesOf(p.ran, w.row, w.Ran.PipelineNumber, w.steps, w.wanted)
	if err != nil {
		return err
	}
	w.Workflow = continuation.Plan(w.steps, w.before, p.order.wishes.of(w), files)
	return nil
}

// noteGone notes the steps to run whose input is of a workflow that is taken over,
// and is not there: such a step fails before it starts, or starts without an optional
// one. That may also be of a step credited here. Of a workflow that still runs
// elsewhere nothing is known yet.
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
					key := workflowKey(in.Workflow, in.Environ)
					from := taken[key]
					o := continuation.Output{Step: in.Step, Name: in.Output}
					if in.Workflow == "" || from == nil && !in.Optional {
						continue
					}
					if from == nil {
						if err := p.noteCredited(planned[i], step.Name, o, p.planned[key]); err != nil {
							return &errReadRuns{err}
						}
						continue
					}
					lack, err := p.lackOfTaken(from, rows[from.WorkflowID], o)
					if err != nil {
						return &errReadRuns{err}
					}
					if lack.Why == "" || in.Optional && !lack.Had {
						continue
					}
					does, code := "needs", continuation.NoteFilesGone
					if in.Optional {
						does, code = "starts without its optional input", continuation.NoteOptionalGone
					}
					planned[i].Mind = append(planned[i].Mind, continuation.Note{
						Code: code, Step: step.Name,
						Text: fmt.Sprintf("step %s %s %s of %s/%s, which is taken over: %s: restart the whole pipeline to make it again",
							step.Name, does, in.Output, in.Workflow, in.Step, lack.Why),
					})
				}
			}
		}
	}
	return nil
}

// noteCredited notes that a step starts without its optional input o, of a step that
// from credits, as it goes on from a later one. Were it not optional, that would run
// again.
func (p *stepsPlanner) noteCredited(w *PlannedWorkflow, step string, o continuation.Output, from *PlannedWorkflow) error {
	if from == nil || !from.Credits(o.Step) {
		return nil
	}
	lack, err := p.ran.Lack(from.row, from.Ran.PipelineNumber, o.Step, o.Name)
	if err != nil || lack.Why == "" || !lack.Had {
		return err
	}
	w.Mind = append(w.Mind, continuation.Note{
		Code: continuation.NoteOptionalGone, Step: step,
		Text: fmt.Sprintf("step %s starts without its optional input %s of %s/%s, which is credited: %s: run that step too to make it again",
			step, o.Name, from.Name, o.Step, lack.Why),
	})
	return nil
}

// lackOfTaken tells of the files of an output of a workflow taken over; row is nil
// if it is gone.
func (p *stepsPlanner) lackOfTaken(from *model.ReusedWorkflow, row *model.Workflow, o continuation.Output) (ran.Lack, error) {
	switch {
	case from.WorkflowID == 0:
		return ran.Lack{Why: "the workflow did not run"}, nil
	case row == nil:
		return ran.Lack{Why: (&ran.DeletedError{PipelineNumber: from.PipelineNumber}).Error(), Had: true}, nil
	case row.Running():
		return ran.Lack{}, nil
	}
	lack, err := p.ran.Lack(row, from.PipelineNumber, o.Step, o.Name)
	if err == nil && !lack.Ran {
		lack.Why = "the step did not run"
	}
	return lack, err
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
			return &continuation.Whole{Code: continuation.WholeAfter, Of: []string{name}}
		}
	}
	return nil
}

func newPlannedWorkflow(item *builder.Item) *PlannedWorkflow {
	w := &PlannedWorkflow{Name: item.Workflow.Name, Environ: item.Workflow.Environ, whole: item, steps: continuation.StepsOf(item)}
	w.Refs = continuation.Refs(w.Name, w.Environ, w.steps)
	for _, s := range w.steps {
		w.Daemons = append(w.Daemons, s.Role == continuation.RoleDaemon)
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
			why = &continuation.Whole{Code: continuation.WholeVariables, Of: names}
		}
	}
	p.ranWith[pipelineID] = why
	return why, nil
}

// goesOn is how a workflow goes on, see builder.PipelineBuilder.
func (p *stepsPlanner) goesOn(workflow *builder.Workflow) func(compiler.StepRef) bool {
	w := p.planned[workflowKey(workflow.Name, workflow.Environ)]
	if w == nil || w.Whole != nil {
		return nil
	}
	w.compiled = make(map[compiler.StepRef]struct{}, len(w.steps))
	return func(ref compiler.StepRef) bool {
		w.compiled[ref] = struct{}{}
		return w.Runs(ref)
	}
}

// told is the plan of a workflow, with the stages of the item to run.
func (p *stepsPlanner) told(item *builder.Item) *PlannedWorkflow {
	w := p.planned[workflowKey(item.Workflow.Name, item.Workflow.Environ)]
	if w.Whole != nil {
		// as it runs: the config may have other steps once it is known what runs again
		now := newPlannedWorkflow(item)
		now.Ran, now.before = w.Ran, w.before
		now.Workflow = continuation.RunWhole(now.steps, now.before, *w.Whole)
		now.Mind = w.Mind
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

// of tells which steps of the workflow are asked for.
func (s StepWishes) of(w *PlannedWorkflow) continuation.Asks {
	asked := make(map[compiler.StepRef]bool)
	for i, step := range w.steps {
		asked[step.StepRef] = slices.ContainsFunc(s, func(name string) bool { return w.names(i, step.StepRef, name) })
	}
	return func(ref compiler.StepRef) bool { return asked[ref] }
}

// names tells whether the name in a request is that of the step at i.
func (w *PlannedWorkflow) names(i int, step compiler.StepRef, name string) bool {
	return name == w.Refs[i] || name == step.Name || name == w.Name+"/"+step.Name
}

// check refuses what names no step of the workflows, or one that always runs.
func (s StepWishes) check(workflows []*PlannedWorkflow) error {
	for _, name := range s {
		found := false
		always := ""
		for _, w := range workflows {
			for i, d := range w.Steps {
				switch {
				case !w.names(i, d.StepRef, name):
				case w.steps[i].Role == continuation.RoleStep:
					found = true
				case d.Kind != compiler.StepKindStep:
					always = string(d.Kind)
				case w.steps[i].Role == continuation.RoleClone:
					always = "checkout"
				default:
					always = "detached step"
				}
			}
		}
		switch {
		case found:
		case always != "":
			return &ErrBadRequest{Msg: fmt.Sprintf("run: %s is a %s: it always runs", name, always)}
		default:
			return &ErrBadRequest{Msg: fmt.Sprintf("run: no step %s in the workflows to run", name)}
		}
	}
	return nil
}
