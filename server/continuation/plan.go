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

package continuation

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/inputs"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
)

// Action is what becomes of a step.
type Action string

const (
	Run    Action = "run"
	Credit Action = "credit"
	// Skip: it did not run before, nothing asks for it now.
	Skip Action = "skip"
)

// Code is why, for a program; Decision.Why tells it in words.
type Code string

const (
	// Failed: it did not pass: it failed, timed out, was killed or canceled.
	Failed Code = "failed"
	// NotRun: it did not run, as something stopped the workflow before it.
	NotRun Code = "not_run"
	// New: it is not among the steps that ran.
	New Code = "new"
	// After: it comes after a step that runs, Decision.Of.
	After Code = "after"
	// FilesGone: it need not run again, but files it left are needed and are not
	// kept, by the step Of that runs, or the workflow.
	FilesGone Code = "files_gone"
	// Judged: it passed, but the step Of, which runs after a failure too, runs again, and
	// may look at what it left on the machine.
	Judged Code = "judged"
	// Asked: this request, or its config for a step that runs after it, has it run.
	Asked Code = "asked"
	// Beside: it is a service or a detached step.
	Beside Code = "beside"
	// Finalizer: it runs at the end of every run.
	Finalizer Code = "finalizer"
	// Checkout: it is the clone of the workflow or of a checkout, with which every
	// run starts.
	Checkout Code = "clone"
	// FromStart: the workflow runs from the start; Workflow.Whole tells why.
	FromStart Code = "whole"
	// Passed: it passed.
	Passed Code = "passed"
	// NoClone: it ran in a run whose clone did not pass, with no checkout or a part of it.
	NoClone Code = "clone_failed"
	// Ignored: it failed, and its failure is ignored.
	Ignored Code = "ignored"
	// When: its when did not have it run, and nothing changed of that.
	When Code = "when"
)

// Decision is what becomes of a step, and why.
type Decision struct {
	compiler.StepRef
	Action Action
	Code   Code
	// Why tells the reason in words, a clause: "it failed".
	Why string
	// Of is the name of the other step the reason names.
	Of string
	// OnlyOnFailure: it runs only if a step before it fails again.
	OnlyOnFailure bool
	// Gone is the output it runs for, of FilesGone, nil of any other.
	Gone *GoneOutput
	// Ran is how it ran before; nil if it did not.
	Ran *ran.Run
}

// GoneOutput is an output a step left, without files now.
type GoneOutput struct {
	Name string
	// Expired is when its files did, 0 if that is not why there are none.
	Expired int64
}

// Workflow is the plan of a workflow.
type Workflow struct {
	Steps []Decision
	// Whole tells why it runs from the start, nil if it goes on from a step.
	Whole *Whole
	// From is the name of the first step that has to run, not of one asked for, "" if
	// only those that run every time do.
	From string
	// Starts are the names of all it goes on from, side by side: none of these comes
	// after another that has to run.
	Starts []string
	// Mind are what the plan cannot settle.
	Mind []Note
}

// Whole is why a workflow runs from the start.
type Whole struct {
	Code WholeCode
	// Of are the names of what the reason names: the workflow of WholeAfter, the
	// variables of WholeVariables, the steps of WholeUndeclared and WholeFinalizer, the commits of WholeChanged.
	Of []string
}

// WholeCode is why a workflow runs from the start, for a program; Whole.Why
// tells it in words.
type WholeCode string

const (
	// WholeNew: the config had no such workflow before.
	WholeNew WholeCode = "new"
	// WholeRunGone: the pipeline it ran in was deleted.
	WholeRunGone WholeCode = "run_gone"
	WholeNotRun  WholeCode = "not_run"
	// WholeConfig: its config is not the one it ran with, WholeVariables: the
	// variables of the pipeline are not, WholeSteps: once it is known what runs
	// again, the config has other steps for it.
	WholeConfig    WholeCode = "config_changed"
	WholeVariables WholeCode = "variables_changed"
	WholeSteps     WholeCode = "steps_changed"
	// WholeAfter: it depends on a workflow that runs again, Whole.Of, WholeAwaits:
	// on one that ran again since.
	WholeAfter  WholeCode = "after"
	WholeAwaits WholeCode = "awaits_rerun"
	// WholeUndeclared: steps that have to run, Whole.Of, do not name their inputs:
	// what they need of those that passed is not known.
	WholeUndeclared WholeCode = "undeclared"
	// WholeClone: a clone of it did not pass, WholeUnknown: no step tells why it did
	// not.
	WholeClone WholeCode = "clone_failed"
	// WholeMerge: its clone merges the target branch as that is when it runs: what
	// passed may have run on other code.
	WholeMerge WholeCode = "merges_target"
	// WholeCheckout: it is not known which commit its clone checked out, WholeChanged:
	// that is another now, Whole.Of are the two.
	WholeCheckout WholeCode = "checkout_unknown"
	WholeChanged  WholeCode = "checkout_changed"
	// WholeFinalizer: finalizers of it did not pass, Whole.Of, which may look at what any
	// step left on the machine.
	WholeFinalizer WholeCode = "finalizer_failed"
	// WholeAsked: the request has it run from the start.
	WholeAsked   WholeCode = "asked"
	WholeUnknown WholeCode = "unknown"
)

// Why tells the reason in words, a clause.
func (w *Whole) Why() string {
	of := inputs.List(w.Of)
	return cmp.Or(map[WholeCode]string{
		WholeNew:        "it is new in the config",
		WholeRunGone:    "the pipeline it ran in was deleted",
		WholeNotRun:     "it did not run",
		WholeConfig:     "its config is not the one it ran with",
		WholeVariables:  "the variables " + of + " of the pipeline are not as they were when it ran",
		WholeSteps:      "its config has other steps for it in a restart",
		WholeAfter:      "it depends on the workflow " + of + ", which runs again",
		WholeAwaits:     "a workflow it depends on ran again since",
		WholeUndeclared: "no `inputs` tell what " + of + " would need of the steps that passed",
		WholeClone:      "a clone of it did not pass",
		WholeMerge:      "its clone merges the target branch as it is by then, so what passed may have run on other code",
		WholeCheckout:   "which code its clone checked out is not known, so what passed may have run on other code: clone by the settings of the clone plugin of the server, or name other repositories and their revisions in `checkout`",
		WholeChanged:    "its clone checks out other code now, the commits are " + of,
		WholeFinalizer:  of + " did not run or did not pass, and may look at what the steps left on the machine",
		WholeAsked:      "this request runs it from the start",
		WholeUnknown:    "none of its steps failed: why it did is not known",
	}[w.Code], string(w.Code))
}

// NoteCode is what a note tells of, for a program.
type NoteCode string

const (
	// NoteFilesGone: the step needs files of a workflow that is taken over, and
	// they are not there.
	NoteFilesGone NoteCode = "files_gone"
	// NoteOptionalGone: the step starts without the files of an optional input, which
	// were there once.
	NoteOptionalGone NoteCode = "optional_gone"
	// NoteAddInputs: the step has to run and names no inputs, Note.Add are those it
	// may need.
	NoteAddInputs NoteCode = "add_inputs"
	// NoteCheckoutOnly: the service or detached step starts anew with the checkout,
	// without what steps that are credited left beside it.
	NoteCheckoutOnly NoteCode = "checkout_only"
	// NoteMachineState: the step is credited and may have left something on its machine,
	// as an image, that a step which runs takes for that of now. Note.Add has it run.
	NoteMachineState NoteCode = "machine_state"
	// NoteJudges: the step runs again for itself, and may look at what steps before it left
	// on the machine: these run again with it, or it does not find it. Note.Add has it run
	// alone.
	NoteJudges NoteCode = "judges"
)

// Note is what the plan of a workflow cannot settle.
type Note struct {
	Code NoteCode
	// Step is the name of the step it is about.
	Step string
	// Text tells it in words, a sentence.
	Text string
	// Add is what to add to the config of the step, of NoteAddInputs, NoteMachineState and NoteJudges.
	Add string
	// Without are the steps before it that do not tell what they leave for it, of
	// NoteAddInputs: one it needs files of has to name outputs first.
	Without []string
}

// Runs tells whether the step runs, for compiler.WithSteps.
func (w *Workflow) Runs(ref compiler.StepRef) bool {
	i := slices.IndexFunc(w.Steps, func(d Decision) bool { return d.StepRef == ref })
	return i < 0 || w.Steps[i].Action == Run
}

// Credits tells whether a step of the name, not a finalizer, is credited.
func (w *Workflow) Credits(name string) bool {
	return slices.ContainsFunc(w.Steps, func(d Decision) bool {
		return d.Kind == compiler.StepKindStep && d.Name == name && d.Action == Credit
	})
}

// Asks tells whether a request has the step run.
type Asks func(ref compiler.StepRef) bool

// Files tell of the outputs of the steps of a workflow.
type Files struct {
	// Lack tells why there are no files of those that have none.
	Lack map[Output]string
	// Gone tells why there are none any more of those that had some.
	Gone map[Output]string
	// Expired tells when those did that are gone for that.
	Expired map[Output]int64
	// Wanted are those other workflows have as inputs, which run after this one,
	// and the name of one of these.
	Wanted map[Output]string
}

// FilesOf are the files of a workflow as it ran in w, of the pipeline with the
// number: of the outputs its steps have as inputs, and of those wanted.
func FilesOf(ran *ran.Steps, w *model.Workflow, number int64, steps []Step, wanted map[Output]string) (Files, error) {
	files := Files{Lack: make(map[Output]string), Gone: make(map[Output]string), Expired: make(map[Output]int64), Wanted: wanted}
	needed := slices.Collect(maps.Keys(wanted))
	for _, s := range steps {
		needed = append(append(needed, s.Inputs...), s.Optional...)
	}
	for _, o := range needed {
		lack, err := ran.Lack(w, number, o.Step, o.Name)
		if err != nil {
			return Files{}, err
		}
		files.Lack[o] = lack.Why
		if lack.Had && lack.Why != "" {
			files.Gone[o] = lack.Why
			files.Expired[o] = lack.Expired
		}
	}
	return files, nil
}

// RunWhole is the plan of a workflow that runs from the start.
func RunWhole(steps []Step, before map[compiler.StepRef]ran.Run, whole Whole) *Workflow {
	w, why := &Workflow{Whole: &whole}, whole.Why()
	for i := range steps {
		d := Decision{StepRef: steps[i].StepRef, Action: Run, Code: FromStart, Why: why, OnlyOnFailure: !steps[i].OnSuccess && steps[i].Role != RoleDaemon}
		if r, ok := before[d.StepRef]; ok {
			d.Ran = &r
		}
		w.Steps = append(w.Steps, d)
		if w.From == "" && steps[i].Kind != compiler.StepKindService {
			w.From = d.Name
		}
	}
	return w
}

// Plan decides what becomes of each step of a workflow that did not pass:
//   - what failed or did not run runs, and all after it;
//   - what passed is credited, and so is a failure that is ignored, but for what ran after
//     a clone that did not pass;
//   - the clone, services, detached steps and finalizers run in every run;
//   - a step to run on a restart does before those to run: what is after it does
//     not run for that, but for what takes its files;
//   - what is credited runs all the same, and all after it, if files it left are to
//     be brought to one that runs, and are not kept;
//   - what passed runs all the same if a step after it runs again for itself that runs
//     after a failure too, and may look at what it left on the machine, as one that
//     collects its logs; the others after it do not run for that. If a finalizer did not
//     pass that names no step, that may be all, and the workflow runs from the start.
//
// The steps that run start with the checkout and their inputs, on whatever machine.
// So each of them has to name its inputs once one before is credited; else the
// workflow runs from the start. Services and detached steps have none.
func Plan(steps []Step, before map[compiler.StepRef]ran.Run, asks Asks, files Files) *Workflow {
	p := &planner{steps: steps, ran: before, asks: asks, files: files}
	return p.plan()
}

type planner struct {
	steps []Step
	ran   map[compiler.StepRef]ran.Run
	asks  Asks
	files Files

	is     []Decision
	pulls  []bool   // it runs, and so does all after it
	judged []bool   // it runs with one after it that may look at what it left
	raises []bool   // those run with it
	gone   []string // which of its files are, and why

	cloneFailed bool
}

func (p *planner) plan() *Workflow {
	if whole := p.first(); whole != nil {
		return RunWhole(p.steps, p.ran, *whole)
	}
	for p.spread() {
	}
	if p.cloneFailed && !p.credits() {
		return RunWhole(p.steps, p.ran, Whole{Code: WholeClone})
	}
	if p.credits() && slices.ContainsFunc(p.steps, func(s Step) bool { return s.Merges }) {
		return RunWhole(p.steps, p.ran, Whole{Code: WholeMerge})
	}
	if whole := p.otherCode(); whole != nil {
		return RunWhole(p.steps, p.ran, *whole)
	}
	if w := p.finalizerFailed(); w != nil {
		return w
	}
	if w := p.undeclared(); w != nil {
		return w
	}
	p.explain()

	w := &Workflow{Steps: p.is}
	has := func(i int) bool { return p.pulls[i] || p.judged[i] }
	for i, d := range p.is {
		if !has(i) {
			continue
		}
		w.From = cmp.Or(w.From, d.Name)
		if !slices.ContainsFunc(p.steps[i].Before, has) {
			w.Starts = append(w.Starts, d.Name)
		}
	}
	w.Mind = p.notes()
	return w
}

// otherCode tells why what is credited may not have run on the code the clone has now,
// nil if it did. All that a restart has not cloned itself is of one commit, which its
// clone is held to.
func (p *planner) otherCode() *Whole {
	if p.credits() && slices.ContainsFunc(p.steps, func(s Step) bool { return s.Unknown }) {
		return &Whole{Code: WholeCheckout}
	}
	cloned, commit := false, ""
	for i := range p.is {
		if d := &p.is[i]; p.steps[i].Kind == compiler.StepKindClone {
			cloned = true
			if d.Ran != nil {
				commit = d.Ran.Commit // of the last run, "" if its clone left none
			}
		}
	}
	if !cloned {
		return nil
	}
	for i := range p.is {
		if p.is[i].Action != Credit {
			continue
		}
		of := p.is[i].Ran.Commit
		switch {
		case !model.IsFullCommit(of) || commit != "" && !model.IsFullCommit(commit):
			return &Whole{Code: WholeCheckout}
		case commit != "" && commit != of:
			return &Whole{Code: WholeChanged, Of: []string{of, commit}}
		}
		commit = of
	}
	return nil
}

// undeclared is the plan from the start if steps that have to run do not name their
// inputs, nil if all do, or if nothing they could miss is credited.
func (p *planner) undeclared() *Workflow {
	if !p.credits() {
		return nil
	}
	var names []string
	var notes []Note
	for i, d := range p.is {
		s := &p.steps[i]
		if d.Action != Run || s.Role == RoleDaemon || s.Role == RoleClone || s.Declared {
			continue
		}
		names = append(names, d.Name)
		notes = append(notes, p.addInputs(i))
	}
	if len(names) == 0 {
		return nil
	}
	w := RunWhole(p.steps, p.ran, Whole{Code: WholeUndeclared, Of: names})
	for i := range p.steps {
		if note := p.judgesTold(i, true); note != nil && p.raises[i] {
			notes = append(notes, *note) // without it fewer had to run
		}
	}
	w.Mind = notes
	return w
}

// finalizerFailed is the plan from the start if a finalizer did not pass that may look at
// what the steps left on the machine, nil if none did, or if nothing is credited.
func (p *planner) finalizerFailed() *Workflow {
	if !p.credits() {
		return nil
	}
	var names []string
	var notes []Note
	for i := range p.steps {
		s := &p.steps[i]
		if !s.JudgesAll || !didNotPass(p.is[i].Ran) || !p.judgesAll(i) {
			continue
		}
		names = append(names, s.Name)
		notes = append(notes, p.judgesNote(i, "a restart runs all of them again with it, unless its `depends_on` names those it looks at"))
	}
	if len(names) == 0 {
		return nil
	}
	w := RunWhole(p.steps, p.ran, Whole{Code: WholeFinalizer, Of: names})
	w.Mind = notes
	return w
}

// judgesNote tells how the step at i, which may look at what those before it left, runs
// without them; so is what becomes of these.
func (p *planner) judgesNote(i int, so string) Note {
	s := &p.steps[i]
	add, is := "on_restart: "+string(yaml_types.OnRestartAlone), "has to run again"
	switch r := p.is[i].Ran; {
	case r == nil || p.is[i].Code == FilesGone || p.is[i].Code == Judged || r.Creditable():
	case neverStarted(r):
		is = "did not run"
	default:
		is = "did not pass"
	}
	if !s.Declared { // it cannot run alone without
		add = p.addInputs(i).Add + "\n" + add
	}
	return Note{
		Code: NoteJudges, Step: s.Name, Add: add,
		Text: string(s.Kind) + " " + s.Name + " " + is + ", and may look at what the steps before it left on the machine: " + so +
			". If it needs nothing of that, as one that notifies or cleans up, `on_restart: alone` lets it run without them",
	}
}

// judges are the steps whose work the one at i may look at. One that never started would
// have found nothing of those that ran before, on another machine.
func (p *planner) judges(i int) []int {
	return slices.DeleteFunc(slices.Clone(p.steps[i].Judges), func(j int) bool { return p.neverSaw(i, j) })
}

// judgesAll tells of a finalizer that it may look at all the steps: they run from the
// start then, see finalizerFailed.
func (p *planner) judgesAll(i int) bool {
	s := &p.steps[i]
	return s.JudgesAll && !slices.ContainsFunc(s.Judges, func(j int) bool { return p.neverSaw(i, j) })
}

// neverSaw tells that the step at i was stopped before it started, in a run that had the
// one at j credited.
func (p *planner) neverSaw(i, j int) bool {
	r, of := p.is[i].Ran, p.is[j].Ran
	return !p.judged[i] && r != nil && !r.Creditable() && neverStarted(r) && of != nil && of.Credited
}

// judgesTold notes what becomes of the steps the one at i may look at, nil if there is
// nothing to tell. If the workflow runs whole none is missing.
func (p *planner) judgesTold(i int, whole bool) *Note {
	s := &p.steps[i]
	judges := p.judges(i)
	if len(judges) == 0 || !p.judgesAnew(i) && !p.raises[i] {
		return nil
	}
	var again, left []string
	for _, j := range judges {
		if p.is[j].Code == Judged {
			again = append(again, p.steps[j].Name)
		}
	}
	before := s.Before
	if s.Role == RoleFinalizer { // those before the ones it names
		before = nil
		for _, j := range judges {
			before = append(append(before, j), p.steps[j].Before...)
		}
		slices.Sort(before)
		before = slices.Compact(before)
	}
	for _, j := range before {
		if b := &p.steps[j]; !whole && p.is[j].Action == Credit && b.Machine && !s.takes(b.Name) && !p.neverSaw(i, j) {
			left = append(left, b.Name)
		}
	}
	var so []string
	if len(again) > 0 {
		runs := "a restart runs " + inputs.List(again) + " again with it"
		if take := p.takesOf(again); len(take) > 0 {
			runs += ", and so " + inputs.List(take) + ", for the files, with what comes after"
		}
		so = append(so, runs)
	}
	if len(left) > 0 {
		so = append(so, "it finds nothing of "+inputs.List(left)+" there, not run again: name in its `depends_on` all it looks at")
	}
	if len(so) == 0 {
		return nil
	}
	note := p.judgesNote(i, strings.Join(so, ", and "))
	return &note
}

// takesOf are the steps that passed and run again as they take files of those of the names,
// or of one another.
func (p *planner) takesOf(names []string) (take []string) {
	for i := range p.is {
		d := &p.is[i]
		if d.Code == After && d.Ran != nil && d.Ran.Creditable() && (slices.Contains(names, d.Of) || slices.Contains(take, d.Of)) {
			take = append(take, d.Name)
		}
	}
	return take
}

// credits tells whether a step is credited.
func (p *planner) credits() bool {
	return slices.ContainsFunc(p.is, func(d Decision) bool { return d.Action == Credit })
}

// addInputs tells what the step at i may have to name.
func (p *planner) addInputs(i int) Note {
	s := &p.steps[i]
	lines := inputs.Suggest(inputSteps(p.steps), i)
	return Note{
		Code: NoteAddInputs, Step: s.Name, Add: lines.Add, Without: lines.Without,
		Text: string(s.Kind) + " " + s.Name + " has to run and names no `inputs`: " + lines.Text,
	}
}

func inputSteps(steps []Step) []inputs.Step {
	of := make([]inputs.Step, len(steps))
	for i := range steps {
		s := &steps[i]
		of[i] = inputs.Step{Name: s.Name, Before: s.Before, Direct: s.Direct, Outputs: s.Outputs, NoOutputs: s.NoOutputs, OnSuccess: s.OnSuccess, OnFailure: s.OnFailure}
		switch {
		case s.Role == RoleStep:
			of[i].Kind = inputs.KindStep
		case s.Role == RoleFinalizer:
			of[i].Kind = inputs.KindFinalizer
		case s.Role == RoleDaemon && s.Kind == compiler.StepKindStep:
			of[i].Kind = inputs.KindDetached
		}
	}
	return of
}

// notes are what the plan cannot settle.
func (p *planner) notes() []Note {
	var notes []Note
	credits := p.credits()
	for i := range p.steps {
		if note := p.judgesTold(i, false); note != nil {
			notes = append(notes, *note)
		}
		if !credits {
			continue
		}
		s := &p.steps[i]
		if p.is[i].Action == Run {
			for _, o := range s.Optional {
				if why := p.files.Gone[o]; why != "" && p.credited(o.Step) {
					notes = append(notes, Note{
						Code: NoteOptionalGone, Step: s.Name,
						Text: string(s.Kind) + " " + s.Name + " starts without its optional input " + o.Step + "/" + o.Name + ": " + why,
					})
				}
			}
		}
		if s.Role == RoleDaemon {
			kind := string(s.Kind)
			if s.Kind != compiler.StepKindService {
				kind = "detached step"
			}
			text := kind + " " + s.Name + " starts anew with the checkout alone: files and data that steps which do not run again made for it are not there"
			if between, last := p.creditedAfter(i); len(between) > 0 {
				text += ", if any did of " + inputs.List(between) + ", which " + last + " comes after"
			}
			notes = append(notes, Note{Code: NoteCheckoutOnly, Step: s.Name, Text: text + "; a step that prepares it runs again with `on_restart: run`"})
		}
		if note := p.machineState(i); note != nil {
			notes = append(notes, *note)
		}
	}
	return notes
}

// machineState notes a credited step that had the machine, if one that runs after it has
// that too: what the first left there is not on the machine of the restart, or is of
// another run. Nil if there is none.
func (p *planner) machineState(i int) *Note {
	s := &p.steps[i]
	if p.is[i].Action != Credit || s.Role != RoleStep || !s.Machine || s.OnRestart == yaml_types.OnRestartRun {
		return nil
	}
	for j := range p.steps {
		if r := &p.steps[j]; p.is[j].Action == Run && r.Role == RoleStep && r.Machine && slices.Contains(r.Before, i) {
			add := "on_restart: " + string(yaml_types.OnRestartRun)
			if !s.Declared { // it cannot run alone without
				add = p.addInputs(i).Add + "\n" + add
			}
			return &Note{
				Code: NoteMachineState, Step: s.Name, Add: add,
				Text: "step " + s.Name + " does not run again, and step " + r.Name + " runs after it: both work with the machine itself, by `privileged` or a socket. " +
					"What " + s.Name + " left there, as an image, is missing on another machine, or an older one is there: have it run again if " + r.Name + " takes it",
			}
		}
	}
	return nil
}

// credited tells whether the step of the name is.
func (p *planner) credited(name string) bool {
	return slices.ContainsFunc(p.is, func(d Decision) bool {
		return d.Name == name && d.Kind == compiler.StepKindStep && d.Action == Credit
	})
}

// creditedAfter are the credited steps that come after the service or detached step
// at i and before one that runs, and the first of those: that may count on what they
// did to it.
func (p *planner) creditedAfter(i int) (names []string, runs string) {
	among := make(map[int]bool)
	for j := range p.steps {
		if p.steps[j].Role != RoleStep || p.is[j].Action != Run {
			continue
		}
		for _, k := range p.steps[j].Before {
			if p.is[k].Action == Credit && (p.steps[i].Kind == compiler.StepKindService || slices.Contains(p.steps[k].Before, i)) {
				among[k] = true
				runs = cmp.Or(runs, p.steps[j].Name)
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(among)) {
		names = append(names, p.steps[k].Name)
	}
	return names, runs
}

// first decides on each step by itself; it tells why the workflow has to run
// from the start, nil if it need not.
func (p *planner) first() *Whole {
	p.is = make([]Decision, len(p.steps))
	p.pulls = make([]bool, len(p.steps))
	p.judged, p.raises = make([]bool, len(p.steps)), make([]bool, len(p.steps))
	p.gone = make([]string, len(p.steps))
	for i := range p.steps {
		if p.steps[i].Role == RoleClone {
			r, existed := p.ran[p.steps[i].StepRef]
			p.cloneFailed = p.cloneFailed || !existed || r.State != model.StatusSuccess
		}
	}
	some := false // one to run explains that the workflow did not pass
	for i := range p.steps {
		s := &p.steps[i]
		d := Decision{StepRef: s.StepRef, Action: Run, OnlyOnFailure: !s.OnSuccess && s.Role != RoleDaemon}
		r, existed := p.ran[s.StepRef]
		if existed {
			d.Ran = &r
		}
		switch {
		case s.Role == RoleClone:
			d.Code = Checkout
		case s.Role == RoleDaemon:
			d.Code = Beside
		case s.Role == RoleFinalizer:
			d.Code = Finalizer
			some = some || didNotPass(d.Ran)
		case !existed:
			d.Code, p.pulls[i] = New, true
		case p.cloneFailed && r.Creditable() && !r.Credited:
			d.Code, p.pulls[i] = NoClone, true
		case r.State == model.StatusSuccess:
			d.Action, d.Code = Credit, Passed
		case r.Creditable():
			d.Action, d.Code = Credit, Ignored
		case r.State == model.StatusSkipped && !s.OnSuccess:
			d.Action, d.Code = Skip, When
		case neverStarted(&r):
			d.Code, p.pulls[i] = NotRun, true
		default:
			d.Code, p.pulls[i] = Failed, true
		}
		some = some || p.pulls[i]
		p.is[i] = d
		if d.Action != Run && s.Role == RoleStep {
			if p.asks != nil && p.asks(s.StepRef) {
				p.is[i].Action, p.is[i].Code = Run, Asked
			}
		}
	}
	if !some && !p.cloneFailed {
		return &Whole{Code: WholeUnknown}
	}
	return nil
}

// spread runs what the steps that run need run, and tells whether that is more.
func (p *planner) spread() (more bool) {
	for i := range p.steps {
		if p.judgesAnew(i) && !p.judgesAll(i) {
			for _, j := range p.judges(i) {
				p.raises[i] = p.raises[i] || p.is[j].Code == Judged
				if p.judged[j] || p.is[j].Action == Skip {
					continue
				}
				p.judged[j], more = true, true
				if d := &p.is[j]; d.Action == Credit {
					d.Action, d.Code, d.Of, p.raises[i] = Run, Judged, p.steps[i].Name, true
				}
			}
		}
		if p.steps[i].Role != RoleStep || p.pulls[i] {
			continue
		}
		d := &p.is[i]
		if of := p.madeAnew(i); d.Action != Skip && of != "" {
			d.Action, d.Code, d.Of, p.pulls[i], more = Run, After, of, true, true
			continue
		}
		if slices.ContainsFunc(p.steps[i].Before, func(j int) bool { return p.pulls[j] }) {
			d.Action, d.Code, p.pulls[i], more = Run, After, true, true
			continue
		}
		if d.Action != Credit {
			continue
		}
		if of, output, gone := p.lacks(i); gone != "" {
			d.Action, d.Code, d.Of, p.gone[i], p.pulls[i], more = Run, FilesGone, of, gone, true, true
			d.Gone = &GoneOutput{Name: output.Name, Expired: p.files.Expired[output]}
			continue
		}
		if p.steps[i].OnRestart == yaml_types.OnRestartRun && p.steps[i].OnSuccess && p.needed(i) {
			d.Action, d.Code, more = Run, Asked, true
		}
	}
	return more
}

// judgesAnew tells whether the step at i runs for itself, not as it comes after one that
// does: then what it may look at would be credited, and not be there.
func (p *planner) judgesAnew(i int) bool {
	d := &p.is[i]
	switch {
	case d.Action != Run:
		return false
	case p.judged[i]:
		return true
	case d.Code == Asked:
		return p.asks != nil && p.asks(d.StepRef)
	case d.Code == Finalizer:
		return didNotPass(d.Ran)
	default:
		return d.Code == Failed || d.Code == NotRun || d.Code == FilesGone
	}
}

// didNotPass tells of a finalizer that it was to run and did not pass, be it that it was
// stopped before.
func didNotPass(r *ran.Run) bool {
	return r != nil && r.State != model.StatusSkipped && !r.Creditable()
}

// neverStarted tells of a run of a step that did not pass that it was stopped before.
func neverStarted(r *ran.Run) bool {
	return r.Started == 0 && r.State != model.StatusFailure && r.State != model.StatusTimeout && r.State != model.StatusError
}

// madeAnew is the step that runs and makes an output again the step at i takes, "" if
// none does: with other files it may end otherwise.
func (p *planner) madeAnew(i int) string {
	for _, in := range slices.Concat(p.steps[i].Inputs, p.steps[i].Optional) {
		if slices.ContainsFunc(p.is, func(d Decision) bool { return d.Action == Run && d.Name == in.Step }) {
			return in.Step
		}
	}
	return ""
}

// lacks tells of files the step at i left that are to be brought to a step that
// runs, or to a workflow, and are not kept: the name of that, the output, and why, ""
// if there are none.
func (p *planner) lacks(i int) (of string, output Output, why string) {
	lack := func(o Output, by string) string {
		if o.Step != p.steps[i].Name || p.files.Lack[o] == "" {
			return ""
		}
		return by + " needs its output " + o.Name + ": " + p.files.Lack[o]
	}
	for j := range p.steps {
		if p.is[j].Action != Run {
			continue
		}
		for _, in := range p.steps[j].Inputs {
			if why := lack(in, p.steps[j].Name); why != "" {
				return p.steps[j].Name, in, why
			}
		}
	}
	for _, o := range slices.SortedFunc(maps.Keys(p.files.Wanted), func(a, b Output) int { return strings.Compare(a.Name, b.Name) }) {
		if why := lack(o, "the workflow "+p.files.Wanted[o]); why != "" {
			return p.files.Wanted[o], o, why
		}
	}
	return "", Output{}, ""
}

// needed tells whether a step to run comes after the one at i, as all finalizers do.
func (p *planner) needed(i int) bool {
	for j := range p.steps {
		if p.steps[j].Role == RoleFinalizer {
			return true
		}
		if p.is[j].Action == Run && slices.Contains(p.steps[j].Before, i) {
			return true
		}
	}
	return false
}

// explain tells the reasons in words, once all is decided.
func (p *planner) explain() {
	for i := range p.is {
		d := &p.is[i]
		switch d.Code {
		case After:
			if cause := p.causeBefore(i); cause >= 0 {
				d.Of = p.is[cause].Name
			}
			d.Why = "it comes after " + d.Of + ", which runs"
		case FilesGone:
			d.Why = p.gone[i]
		case Judged:
			did := "it passed"
			if d.Ran.State != model.StatusSuccess {
				did = "it failed, which its config ignores"
			}
			d.Why = did + ", but " + d.Of + " runs again, which may look at what it left on the machine"
		case Asked:
			d.Why = "`on_restart` of its config runs it"
			if p.asks != nil && p.asks(d.StepRef) {
				d.Why = "this request runs it"
			}
		default:
			d.Why = p.why(d)
		}
		if d.OnlyOnFailure && d.Action == Run {
			d.Why += "; only if a step fails again"
		}
	}
}

func (p *planner) why(d *Decision) string {
	switch d.Code {
	case Failed:
		return cmp.Or(map[model.StatusValue]string{
			model.StatusTimeout: "it timed out", model.StatusKilled: "it was killed",
			model.StatusCanceled: "it was canceled", model.StatusError: "it could not run",
			model.StatusFailure: "it failed",
		}[d.Ran.State], "it did not end")
	case NotRun:
		return "it did not run, as the workflow stopped before it"
	case New:
		return "it is new in the config"
	case Beside:
		return "it runs beside the steps, and is started anew"
	case Finalizer:
		return "it is a finalizer, which runs at the end"
	case Checkout:
		return "every run starts with a checkout of its own"
	case NoClone:
		return "it ran without the whole checkout, as a clone did not pass"
	case Ignored:
		return "it failed, which its config ignores"
	case When:
		return "it runs only after a failure, and did not run"
	}
	return "it passed"
}

// causeBefore is a step before the one at i that has it run: one it names, or
// else the last.
func (p *planner) causeBefore(i int) int {
	cause := -1
	for _, j := range p.steps[i].Before {
		if p.pulls[j] {
			cause = j
		}
	}
	for _, j := range p.steps[i].Direct {
		if p.pulls[j] {
			cause = j
		}
	}
	return cause
}
