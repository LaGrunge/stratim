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
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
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
	// Ran is how it ran before; nil if it did not.
	Ran *ran.Run
}

// Workflow is the plan of a workflow.
type Workflow struct {
	Steps []Decision
	// Whole tells why it runs from the start, nil if it goes on from a step.
	Whole *Whole
	// From is the name of the first step that has to run, "" if only those that
	// run every time do.
	From string
	// Mind are what the plan cannot settle.
	Mind []Note
}

// Whole is why a workflow runs from the start.
type Whole struct {
	Code WholeCode
	// Of are the names of what the reason names: the workflow of WholeAfter, the
	// variables of WholeVariables, the steps of WholeUndeclared.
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
	WholeClone   WholeCode = "clone_failed"
	WholeUnknown WholeCode = "unknown"
)

// Why tells the reason in words, a clause.
func (w *Whole) Why() string {
	of := list(w.Of)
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
)

// Note is what the plan of a workflow cannot settle.
type Note struct {
	Code NoteCode
	// Step is the name of the step it is about.
	Step string
	// Text tells it in words, a sentence.
	Text string
	// Add is what to add to the config of the step, of NoteAddInputs.
	Add string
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
	// Wanted are those other workflows have as inputs, which run after this one,
	// and the name of one of these.
	Wanted map[Output]string
}

// FilesOf are the files of a workflow as it ran in w, of the pipeline with the
// number: of the outputs its steps have as inputs, and of those wanted.
func FilesOf(ran *ran.Steps, w *model.Workflow, number int64, steps []Step, wanted map[Output]string) (Files, error) {
	files := Files{Lack: make(map[Output]string), Gone: make(map[Output]string), Wanted: wanted}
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
//   - what passed is credited, and so is a failure that is ignored;
//   - the clone, services, detached steps and finalizers run in every run;
//   - a step to run on a restart does before those to run: what is after it does
//     not run for that;
//   - what is credited runs all the same, and all after it, if files it left are to
//     be brought to one that runs, and are not kept.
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

	is    []Decision
	pulls []bool   // it runs, and so does all after it
	gone  []string // which of its files are, and why
}

func (p *planner) plan() *Workflow {
	if whole := p.first(); whole != nil {
		return RunWhole(p.steps, p.ran, *whole)
	}
	for p.spread() {
	}
	if w := p.undeclared(); w != nil {
		return w
	}
	p.explain()

	w := &Workflow{Steps: p.is}
	for i, d := range p.is {
		if w.From == "" && p.pulls[i] {
			w.From = d.Name
		}
	}
	w.Mind = p.notes()
	return w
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
	w.Mind = notes
	return w
}

// credits tells whether a step is credited.
func (p *planner) credits() bool {
	return slices.ContainsFunc(p.is, func(d Decision) bool { return d.Action == Credit })
}

// maxEarly are the most outputs named that a step does not come right after.
const maxEarly = 10

// addInputs tells what the step at i may have to name: the outputs of the steps it
// comes right after. A finalizer comes after all of them too, and may do without each.
func (p *planner) addInputs(i int) Note {
	s := &p.steps[i]
	after := slices.Clone(s.Direct)
	if s.Role == RoleFinalizer {
		for j := range p.steps {
			if p.steps[j].Role == RoleStep {
				after = append(after, j)
			}
		}
	}
	var lines, without, twice []string
	for _, j := range after {
		from := &p.steps[j]
		switch {
		case from.Role == RoleDaemon:
		case len(from.Outputs) == 0:
			without = append(without, from.Name)
		case p.ambiguous(i, from.Name):
			if !slices.Contains(twice, from.Name) {
				twice = append(twice, from.Name)
			}
		default:
			for _, output := range from.Outputs {
				lines = append(lines, inputLine(from.Name, output, s.OnFailure || !from.OnSuccess))
			}
		}
	}
	var early []string
	for _, j := range p.furtherBack(i, after) {
		from := &p.steps[j]
		if from.Role == RoleDaemon || len(from.Outputs) == 0 {
			continue
		}
		if p.ambiguous(i, from.Name) {
			if !slices.Contains(twice, from.Name) {
				twice = append(twice, from.Name)
			}
			continue
		}
		for _, output := range from.Outputs {
			early = append(early, from.Name+"/"+output)
		}
	}
	more := max(len(lines)-yaml_types.MaxInputs, 0)
	lines = lines[:len(lines)-more]

	note := Note{Code: NoteAddInputs, Step: s.Name, Add: "inputs: []"}
	note.Text = string(s.Kind) + " " + s.Name + " has to run and names no `inputs`: "
	if len(lines) == 0 {
		note.Text += "if the checkout is all it needs, add `inputs: []`"
	} else {
		note.Add = "inputs:\n  - " + strings.Join(lines, "\n  - ")
		note.Text += "add those of the outputs before it that it needs, or `inputs: []` if the checkout is all"
	}
	if more > 0 {
		note.Text += fmt.Sprintf("; a step has %d inputs at most, and %d outputs are left out here", yaml_types.MaxInputs, more)
	}
	if len(twice) > 0 {
		note.Text += "; more than one step has the name " + list(twice) + ": give each its own to have outputs of it as inputs"
	}
	if s.Role == RoleStep && len(without) > 0 {
		note.Text += "; it comes after " + noOutputs(without)
	}
	if n := len(early) - maxEarly; n > 0 {
		early = append(early[:maxEarly], fmt.Sprintf("%d more", n))
	}
	if len(early) > 0 {
		note.Text += "; further back there are the outputs " + list(early)
	}
	return note
}

// ambiguous tells that an input of the step at i cannot be of a step of the name, as
// more than one it may be of has it.
func (p *planner) ambiguous(i int, name string) bool {
	n := 0
	for j := range p.steps {
		s := &p.steps[j]
		if s.Name == name && s.Role != RoleClone && (s.Kind == compiler.StepKindStep || p.steps[i].Role == RoleFinalizer && s.Role == RoleFinalizer) {
			n++
		}
	}
	return n > 1
}

// furtherBack are the steps before the one at i that are not among those: of a
// finalizer all finalizers, as all other steps are.
func (p *planner) furtherBack(i int, those []int) (back []int) {
	before := p.steps[i].Before
	if p.steps[i].Role == RoleFinalizer {
		before = nil
		for next := slices.Clone(p.steps[i].Direct); len(next) > 0; next = next[1:] {
			before = append(before, next[0])
			next = append(next, p.steps[next[0]].Direct...)
		}
	}
	for _, j := range before {
		if !slices.Contains(those, j) && !slices.Contains(back, j) {
			back = append(back, j)
		}
	}
	slices.Sort(back)
	return back
}

// noOutputs tells of steps that have none.
func noOutputs(names []string) string {
	if len(names) == 1 {
		return names[0] + ", which has no `outputs`"
	}
	return list(names) + ", which have no `outputs`"
}

// plainName is a name of a step that needs no quotes, and is short for an input.
var plainName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_. -]*[A-Za-z0-9]$|^[A-Za-z]$`)

// inputLine is an input as a config has it.
func inputLine(step, output string, optional bool) string {
	plain := plainName.MatchString(step)
	if plain && !optional {
		return step + "/" + output
	}
	if !plain {
		step = strconv.Quote(step)
	}
	line := "{step: " + step + ", output: " + output
	if optional {
		line += ", optional: true"
	}
	return line + "}"
}

// notes are what the plan cannot settle.
func (p *planner) notes() []Note {
	if !p.credits() {
		return nil
	}
	var notes []Note
	for i := range p.steps {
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
				text += ", if any did of " + list(between) + ", which " + last + " comes after"
			}
			notes = append(notes, Note{Code: NoteCheckoutOnly, Step: s.Name, Text: text + "; a step that prepares it runs again with `on_restart: run`"})
		}
	}
	return notes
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
	p.gone = make([]string, len(p.steps))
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
			if !existed || r.State != model.StatusSuccess {
				return &Whole{Code: WholeClone}
			}
			d.Code = Checkout
		case s.Role == RoleDaemon:
			d.Code = Beside
		case s.Role == RoleFinalizer:
			d.Code = Finalizer
			some = some || existed && r.State.IsFailure() && !r.Creditable()
		case !existed:
			d.Code, p.pulls[i] = New, true
		case r.State == model.StatusSuccess:
			d.Action, d.Code = Credit, Passed
		case r.Creditable():
			d.Action, d.Code = Credit, Ignored
		case r.State == model.StatusSkipped && !s.OnSuccess:
			d.Action, d.Code = Skip, When
		case r.Started == 0 && r.State != model.StatusFailure && r.State != model.StatusTimeout && r.State != model.StatusError:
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
	if !some {
		return &Whole{Code: WholeUnknown}
	}
	return nil
}

// spread runs what the steps that run need run, and tells whether that is more.
func (p *planner) spread() (more bool) {
	for i := range p.steps {
		if p.steps[i].Role != RoleStep || p.pulls[i] {
			continue
		}
		d := &p.is[i]
		if slices.ContainsFunc(p.steps[i].Before, func(j int) bool { return p.pulls[j] }) {
			d.Action, d.Code, p.pulls[i], more = Run, After, true, true
			continue
		}
		if of, gone := p.lacks(i); d.Action == Credit && gone != "" {
			d.Action, d.Code, d.Of, p.gone[i], p.pulls[i], more = Run, FilesGone, of, gone, true, true
			continue
		}
		if d.Action == Credit && p.steps[i].OnRestart == yaml_types.OnRestartRun && p.steps[i].OnSuccess && p.needed(i) {
			d.Action, d.Code, more = Run, Asked, true
		}
	}
	return more
}

// lacks tells of files the step at i left that are to be brought to a step that
// runs, or to a workflow, and are not kept: the name of that, and why, "" if there
// are none.
func (p *planner) lacks(i int) (of, why string) {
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
				return p.steps[j].Name, why
			}
		}
	}
	for _, o := range slices.SortedFunc(maps.Keys(p.files.Wanted), func(a, b Output) int { return strings.Compare(a.Name, b.Name) }) {
		if why := lack(o, "the workflow "+p.files.Wanted[o]); why != "" {
			return p.files.Wanted[o], why
		}
	}
	return "", ""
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
			d.Of = p.is[p.causeBefore(i)].Name
			d.Why = "it comes after " + d.Of + ", which runs"
		case FilesGone:
			d.Why = p.gone[i]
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
