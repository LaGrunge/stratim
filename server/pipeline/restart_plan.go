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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	"go.woodpecker-ci.org/woodpecker/v3/server/restarts"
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
	// Key names the plan: a restart given it does this, or nothing.
	Key string
	// Run are the steps asked to run though they passed.
	Run StepWishes
	// FromStart is that of the request.
	FromStart bool
	// Warnings are what the config or the plan warns of, in words, first that a restart
	// of it passed already.
	Warnings []string
	// PassedIn is the restart of it that passed already, FurtherIn the canceled one that
	// got further than this one starts, as the warnings tell; nil if there is none.
	PassedIn, FurtherIn *model.Pipeline
	// ConfigWarnings are how many others its config has, see aboutRestart.
	ConfigWarnings int
}

// PlannedWorkflow is one that runs, whole or from a step.
type PlannedWorkflow struct {
	*continuation.Workflow
	Name    string
	Environ map[string]string
	// File is the config file it is written in.
	File string
	// DependsOn are the names of the workflows it waits for, of those that run or not.
	DependsOn []string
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
func PlanRestartFailed(ctx context.Context, store store.Store, asked *model.Pipeline, user *model.User, repo *model.Repo, how FailedRestart) (*RestartPlan, error) {
	if how.FromStart && len(how.Run) > 0 {
		return nil, &ErrBadRequest{Msg: errRunFromStart}
	}
	forge, err := restartForge(repo, asked)
	if err != nil {
		return nil, err
	}
	if how.Stored {
		forge = &storedForge{forge: forge}
	}
	if NeverApproved(asked) {
		return nil, errNeverApproved(asked)
	}
	source, err := findRestartSource(store, repo, asked)
	if err != nil {
		return nil, err
	}
	order := &restartOrder{
		forge: forge, store: store, user: user, repo: repo, asked: asked,
		source: source, fromStart: how.FromStart, wishes: how.Run, turn: how.Turn, envs: how.Envs, stored: how.Stored,
	}
	made, err := order.prepare(ctx)
	if err != nil {
		return nil, err
	}
	if err := order.try(ctx, made); err != nil {
		return nil, err
	}
	return order.told(), nil
}

// errNeverApproved refuses a plan of a pipeline that nobody approved, and a restart by one.
func errNeverApproved(asked *model.Pipeline) error {
	return &ErrConflict{Msg: fmt.Sprintf("nobody approved #%d, so nothing of it ran: a restart waits for an approval, and all of it runs then", asked.Number)}
}

// told is the plan that was tried.
func (o *restartOrder) told() *RestartPlan {
	draft := o.tried.draft
	plan := &RestartPlan{
		Asked: o.asked, From: o.source.pipeline, Reused: draft.ReusedWorkflows, Workflows: o.tried.items.workflows, Key: o.planKey(), Run: o.wishes, FromStart: o.fromStart,
	}
	if newest := restarts.Newest(o.source.later); newest != nil && newest.Status == model.StatusSuccess {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("its failed workflows passed in #%d already", newest.Number))
		plan.PassedIn = newest
	}
	if o.tried.further != "" {
		plan.Warnings = append(plan.Warnings, o.tried.further)
		plan.FurtherIn = o.source.canceled()
	}
	for _, w := range draft.Errors {
		switch {
		case !aboutRestart(w):
			plan.ConfigWarnings++
		case !slices.Contains(plan.Warnings, w.Message):
			plan.Warnings = append(plan.Warnings, w.Message)
		}
	}
	return plan
}

// aboutRestart tells whether a warning is of the restart itself, as that some workflows
// await one of their own, or of what its config says for one: the inputs and outputs.
func aboutRestart(w *pipeline_errors.PipelineError) bool {
	if w.Type == pipeline_errors.PipelineErrorTypeGeneric {
		return true
	}
	data := pipeline_errors.GetLinterData(w)
	return data != nil && slices.ContainsFunc(strings.Split(data.Field, "."), func(part string) bool {
		return part == "inputs" || part == "outputs" || part == "on_restart"
	})
}

// further tells of the newest canceled restart, which this one passes over, if steps
// passed there that this one runs: who asks for that one has them credited.
func (o *restartOrder) further(workflows []*PlannedWorkflow) (string, error) {
	canceled := o.source.canceled()
	if canceled == nil || o.fromStart {
		return "", nil
	}
	rows, err := o.store.WorkflowGetTree(canceled)
	if err != nil {
		return "", &errReadRuns{err}
	}
	ran := make(map[string]*model.Workflow, len(rows))
	for _, row := range rows {
		ran[workflowKey(row.Name, row.Environ)] = row
	}
	var passed []string
	for _, w := range workflows {
		row := ran[workflowKey(w.Name, w.Environ)]
		if row == nil {
			continue
		}
		if row.State == model.StatusSuccess {
			passed = append(passed, w.Name)
			continue
		}
		if w.Whole != nil {
			continue
		}
		states := make(map[string]model.StatusValue, len(row.Children))
		cloned := true
		for _, step := range row.Children {
			states[step.Name] = step.State
			cloned = cloned && (step.Type != model.StepTypeClone || step.State == model.StatusSuccess)
		}
		for i, d := range w.Steps {
			if cloned && w.steps[i].Role == continuation.RoleStep && d.Action == continuation.Run && states[d.Name] == model.StatusSuccess &&
				d.Code != continuation.Asked && d.Code != continuation.FilesGone && d.Code != continuation.Judged {
				passed = append(passed, w.Name+"/"+d.Name)
			}
		}
	}
	if len(passed) == 0 {
		return "", nil
	}
	told := strings.Join(passed[:min(len(passed), maxPassedTold)], ", ")
	if more := len(passed) - maxPassedTold; more > 0 {
		told += fmt.Sprintf(" and %d more", more)
	}
	return fmt.Sprintf("#%d, a restart of it, was canceled and got further: %s passed there. Restart #%d instead, not to run that again",
		canceled.Number, told, canceled.Number), nil
}

// maxPassedTold is how many names of what passed in a canceled restart are told.
const maxPassedTold = 5

// planKey names what the plan that was tried does: which steps run, out of which
// pipeline, and after which restarts. That settles which runs are credited and taken
// over too. Not how those that still run stand, nor the words it is told in.
func (o *restartOrder) planKey() string {
	h := sha256.New()
	fmt.Fprintln(h, o.source.pipeline.ID, o.source.lastID())
	for _, w := range o.tried.items.workflows {
		fmt.Fprintln(h, workflowKey(w.Name, w.Environ))
		for _, d := range w.Steps {
			fmt.Fprintf(h, "%q %d %s %s\n", d.Name, d.N, d.Kind, d.Action)
		}
		for _, n := range w.Mind {
			if n.Code == continuation.NoteFilesGone { // the step fails for want of them
				fmt.Fprintf(h, "%s %q\n", n.Code, n.Step)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:planKeyBytes])
}

// planKeyBytes are enough to tell the plans of a pipeline apart.
const planKeyBytes = 8

// restart is how the workflow is run again, as it is kept with it.
func (w *PlannedWorkflow) restart() *model.WorkflowRestart {
	r := &model.WorkflowRestart{FromStep: w.From, Starts: w.Starts}
	if w.Whole != nil {
		r.WholeReason, r.Whole, r.WholeOf = string(w.Whole.Code), w.Whole.Why(), w.Whole.Of
	}
	for _, d := range w.Steps {
		if d.Action == continuation.Run && (d.Code == continuation.Asked || d.Code == continuation.FilesGone || d.Code == continuation.Judged) {
			r.Again = append(r.Again, model.StepAgain{Step: d.Name, Reason: string(d.Code), Why: d.Why})
		}
	}
	for _, n := range w.Mind {
		r.Mind = append(r.Mind, model.RestartNote{Code: string(n.Code), Step: n.Step, Text: n.Text})
	}
	return r
}

// reusedSteps are those the workflow does not run, as they ran before.
func (w *PlannedWorkflow) reusedSteps() []*model.ReusedStep {
	var steps []*model.ReusedStep
	for _, d := range w.Steps {
		if d.Action != continuation.Run && d.Ran != nil {
			step := d.Ran.ReusedStep
			step.Stage = w.WholeStages[d.StepRef]
			steps = append(steps, &step)
		}
	}
	return steps
}

// clonePlugins are the images the server knows as clone plugins: its default and those
// it trusts.
func clonePlugins() []string {
	return append([]string{server.Config.Pipeline.DefaultClonePlugin}, server.Config.Pipeline.TrustedClonePlugins...)
}

// commit is the one the credited steps passed on, all of them, "" if none is credited.
func (w *PlannedWorkflow) commit() string {
	for _, d := range w.Steps {
		if d.Action == continuation.Credit {
			return d.Ran.Commit
		}
	}
	return ""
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

// sameFiles tells whether the configs are the same, in whatever order.
func sameFiles(a, b []*forge_types.FileMeta) bool {
	byName := func(files []*forge_types.FileMeta) []*forge_types.FileMeta {
		return slices.SortedFunc(slices.Values(files), func(x, y *forge_types.FileMeta) int {
			return strings.Compare(configName(x.Name), configName(y.Name))
		})
	}
	return slices.EqualFunc(byName(a), byName(b), func(x, y *forge_types.FileMeta) bool {
		return configName(x.Name) == configName(y.Name) && bytes.Equal(x.Data, y.Data)
	})
}

// workflowConfigs are the configs as they go into the compiler, by the name of the
// workflow: those of jsonnet are what it evaluates to with the variables of the restart,
// one for each workflow of it. None if they do not evaluate; an *errUnavailable if they
// may another time. It waits for its turn, as each build of a config.
func (o *restartOrder) workflowConfigs(ctx context.Context, files []*forge_types.FileMeta) (map[string][]byte, error) {
	if o.turn != nil {
		done, err := o.turn(ctx)
		if err != nil {
			return nil, &errNoTurn{err}
		}
		defer done()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sources := make([]*builder.YamlFile, 0, len(files))
	for _, f := range files {
		sources = append(sources, &builder.YamlFile{Name: f.Name, Data: f.Data})
	}
	expanded, err := jsonnet.ExpandWith(sources, o.variables)
	if jsonnet.IsTransient(err) {
		return nil, &errUnavailable{cause: err, told: "the config could not be evaluated now: try again"}
	}
	configs := make(map[string][]byte, len(expanded)) // not nil: they are known
	for _, f := range expanded {
		configs[builder.SanitizePath(f.Name)] = f.Data
	}
	return configs, nil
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
	// configs are those of the restart, see workflowConfigs; nil until one that ran
	// with other files is compared.
	configs map[string][]byte
	// ranWith are the pipelines the workflows ran in, by id.
	ranWith map[int64]ranWith
	ran     *ran.Steps
}

func newStepsPlanner(order *restartOrder, runs *ran.Steps) *stepsPlanner {
	return &stepsPlanner{
		order: order, planned: make(map[string]*PlannedWorkflow), ran: runs,
		ranWith: make(map[int64]ranWith),
	}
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

// source is the run an input of a step that runs is of, if no step of the restart makes
// it: of a workflow taken over, or of a step credited.
type source struct {
	// taken is nil for a step credited, goesOn for a workflow taken over.
	taken  *model.ReusedWorkflow
	goesOn *PlannedWorkflow
	row    *model.Workflow // nil if it is gone, or did not run
	number int64
}

// needs are the outputs, by id, the steps to run start with that no step of the restart
// makes. It notes the steps whose input is of a workflow that is taken over, and is not
// there: such a step fails before it starts, or starts without an optional one. That may
// also be of a step credited. Of a workflow that still runs elsewhere nothing is known
// yet.
func (p *stepsPlanner) needs(planned *restartItems, reused []*model.ReusedWorkflow) ([]int64, error) {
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
		return nil, err
	}
	var needs []int64
	for i, item := range planned.items {
		for _, stage := range item.Config.Stages {
			for _, step := range stage.Steps {
				for _, in := range step.Inputs {
					key := workflowKey(in.Workflow, in.Environ)
					if in.Workflow == "" {
						key = workflowKey(item.Workflow.Name, item.Workflow.Environ)
					}
					var of source
					if r := taken[key]; r != nil {
						of = source{taken: r, row: rows[r.WorkflowID], number: r.PipelineNumber}
					} else if w := p.planned[key]; w != nil && w.Credits(in.Step) {
						of = source{goesOn: w, row: w.row, number: w.Ran.PipelineNumber}
					} else {
						continue
					}
					if in.Workflow != "" {
						if err := p.noteGone(planned.workflows[i], step.Name, in.Workflow, continuation.Output{Step: in.Step, Name: in.Output}, in.Optional, &of); err != nil {
							return nil, err
						}
					}
					if of.row == nil {
						continue
					}
					output, err := p.ran.Kept(of.row, of.number, in.Step, in.Output)
					if err != nil {
						return nil, err
					}
					if output != nil {
						needs = append(needs, output.ID)
					}
				}
			}
		}
	}
	return needs, nil
}

// noteGone notes that there are no files of an input of a step, the output o of the
// workflow of the name.
func (p *stepsPlanner) noteGone(w *PlannedWorkflow, step, workflow string, o continuation.Output, optional bool, of *source) error {
	if of.taken == nil {
		if !optional {
			return nil // were it not there, that step would run
		}
		return p.noteCredited(w, step, o, of.goesOn)
	}
	lack, err := p.lackOfTaken(of.taken, of.row, o)
	if err != nil || lack.Why == "" || optional && !lack.Had {
		return err
	}
	does, code := "needs", continuation.NoteFilesGone
	if optional {
		does, code = "starts without its optional input", continuation.NoteOptionalGone
	}
	w.Mind = append(w.Mind, continuation.Note{
		Code: code, Step: step,
		Text: fmt.Sprintf("step %s %s %s of %s/%s, which is taken over: %s: restart the whole pipeline to make it again",
			step, does, o.Name, workflow, o.Step, lack.Why),
	})
	return nil
}

// noteCredited notes that a step starts without its optional input o, of a step that
// from credits, as it goes on from a later one. Were it not optional, that would run
// again.
func (p *stepsPlanner) noteCredited(w *PlannedWorkflow, step string, o continuation.Output, from *PlannedWorkflow) error {
	lack, err := p.ran.Lack(from.row, from.Ran.PipelineNumber, o.Step, o.Name)
	if err != nil || lack.Why == "" || !lack.Had {
		return err
	}
	w.Mind = append(w.Mind, continuation.Note{
		Code: continuation.NoteOptionalGone, Step: step,
		Text: fmt.Sprintf("step %s starts without its optional input %s of %s/%s, which does not run again: %s: run that step too to make it again",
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
	w := &PlannedWorkflow{Name: item.Workflow.Name, Environ: item.Workflow.Environ, File: item.Workflow.File, whole: item, steps: continuation.StepsOf(item, clonePlugins()...)}
	w.Refs = continuation.Refs(w.Name, w.Environ, w.steps)
	for _, dep := range item.DependsOn {
		w.DependsOn = append(w.DependsOn, dep.Name)
	}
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
	if p.order.fromStart {
		return whole(continuation.Whole{Code: continuation.WholeAsked})
	}
	if row.AgentID == 0 && len(row.ReusedSteps) == 0 {
		return whole(continuation.Whole{Code: continuation.WholeNotRun})
	}
	if before.AwaitsRerun {
		return whole(continuation.Whole{Code: continuation.WholeAwaits})
	}
	if why := runsAfter(w.whole, runs); why != nil {
		return whole(*why)
	}
	if why := p.differs(row.PipelineID, before.Name).whole(); why != nil {
		return whole(*why)
	}
	return p.bySteps(w, wanted)
}

// ranWith is what a pipeline ran with.
type ranWith struct {
	same bool // its files are those of the restart
	// configs are its own if not, with the variables of the restart: what differs is
	// then the config, not what it makes of them.
	configs   map[string][]byte
	variables []string // the names of those the restart has otherwise
}

// ranOtherwise is how what a workflow ran with is not what the restart runs with.
type ranOtherwise struct {
	config    bool
	variables []string // the names of those that are not the same
}

// whole is why a workflow of the pipeline cannot go on from a step, nil if it can.
func (o ranOtherwise) whole() *continuation.Whole {
	switch {
	case o.config:
		return &continuation.Whole{Code: continuation.WholeConfig}
	case len(o.variables) > 0:
		return &continuation.Whole{Code: continuation.WholeVariables, Of: o.variables}
	}
	return nil
}

// read reads what the pipeline with the id ran with, and evaluates it only if its files
// are others.
func (p *stepsPlanner) read(ctx context.Context, pipelineID int64) error {
	if _, known := p.ranWith[pipelineID]; known {
		return nil
	}
	ranIn, err := p.order.store.GetPipeline(pipelineID)
	if err != nil {
		return &errReadRuns{err}
	}
	files, err := pipelineConfigs(p.order.store, pipelineID)
	if err != nil {
		return &errReadRuns{err}
	}
	with := ranWith{same: sameFiles(files, p.order.files), variables: otherVariables(ranIn.AdditionalVariables, p.order.variables)}
	if !with.same {
		if p.configs == nil {
			if p.configs, err = p.order.workflowConfigs(ctx, p.order.files); err != nil {
				return err
			}
		}
		if with.configs, err = p.order.workflowConfigs(ctx, files); err != nil {
			return err
		}
	}
	p.ranWith[pipelineID] = with
	return nil
}

// differs tells how the workflow of the name ran otherwise in the pipeline with the id,
// which was read, than the restart does. Its config is what goes into the compiler,
// before variables are put in: neither what the server adds nor the settings of the repo
// are compared.
func (p *stepsPlanner) differs(pipelineID int64, name string) ranOtherwise {
	with := p.ranWith[pipelineID]
	was, had := with.configs[name]
	is, has := p.configs[name]
	return ranOtherwise{config: !with.same && (!had || !has || !bytes.Equal(was, is)), variables: with.variables}
}

// compared are the workflows, each with how it ran otherwise than the restart runs. One
// that was deleted is told by the pipeline that took it over.
func (p *stepsPlanner) compared(ctx context.Context, old []ranWorkflow) ([]ranWorkflow, error) {
	old = slices.Clone(old)
	var ids []int64
	for _, wf := range old {
		if wf.ID != 0 {
			ids = append(ids, wf.ID)
		}
	}
	rows, err := p.order.store.WorkflowsByID(ids...)
	if err != nil {
		return nil, &errReadRuns{err}
	}
	for i := range old {
		wf := &old[i]
		if wf.ID == 0 {
			continue // it never ran
		}
		ranIn, known := p.order.source.pipeline.ID, wf.OtherVariables
		if row := rows[wf.ID]; row != nil {
			ranIn, known = row.PipelineID, nil
		}
		if err := p.read(ctx, ranIn); err != nil {
			return nil, err
		}
		how := p.differs(ranIn, wf.Name)
		wf.Changed = how.config
		wf.OtherVariables = slices.Compact(slices.Sorted(slices.Values(slices.Concat(known, how.variables))))
	}
	return old, nil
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
