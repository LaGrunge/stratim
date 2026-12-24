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
	// Outside: it passed, but may have left something the server does not keep,
	// and the step Of that runs comes after it.
	Outside Code = "outside"
	// FilesGone: it passed, but files it left are needed again and are not kept, by
	// the step Of that runs, or the workflow.
	FilesGone Code = "files_gone"
	// Asked: somebody said that it runs, Decision.By.
	Asked Code = "asked"
	// Beside: it is a service or a detached step.
	Beside Code = "beside"
	// Finalizer: it runs at the end of every run.
	Finalizer Code = "finalizer"
	// FromStart: the workflow runs from the start; Workflow.Whole tells why.
	FromStart Code = "whole"
	// Passed: it passed, and what it made is in the workspace.
	Passed Code = "passed"
	// Ignored: it failed, and its failure is ignored.
	Ignored Code = "ignored"
	// Said: it passed and would run again, but somebody said it need not, By.
	Said Code = "said"
	// When: its when did not have it run, and nothing changed of that.
	When Code = "when"
)

// By is who said what becomes of a step.
type By string

const (
	ByRequest By = "request" // who asks for this restart
	ByConfig  By = "config"  // on_restart of the config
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
	// By is who said so, of Asked and Said.
	By By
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
	// Of is the name of what the reason names: the workflow of WholeAfter, the
	// variables of WholeVariables.
	Of string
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
	// WholeNotKept: its workspace is not kept where it ran.
	WholeNotKept WholeCode = "workspace_not_kept"
	// WholeClone: its clone did not pass, WholeUnknown: no step tells why it did
	// not.
	WholeClone   WholeCode = "clone_failed"
	WholeUnknown WholeCode = "unknown"
)

// Why tells the reason in words, a clause.
func (w *Whole) Why() string {
	return cmp.Or(map[WholeCode]string{
		WholeNew:       "it is new in the config",
		WholeRunGone:   "the pipeline it ran in was deleted",
		WholeNotRun:    "it did not run",
		WholeConfig:    "its config is not the one it ran with",
		WholeVariables: "the variables " + w.Of + " of the pipeline are not as they were when it ran",
		WholeSteps:     "its config has other steps for it in a restart",
		WholeAfter:     "it depends on the workflow " + w.Of + ", which runs again",
		WholeAwaits:    "a workflow it depends on ran again since",
		WholeNotKept:   "its workspace is not kept where it ran",
		WholeClone:     "its clone did not pass",
		WholeUnknown:   "none of its steps failed: why it did is not known",
	}[w.Code], string(w.Code))
}

// NoteCode is what a note tells of, for a program.
type NoteCode string

const (
	// NoteMark: the step ran after another failed, and is credited.
	NoteMark NoteCode = "ran_on_failure"
	// NoteWorkspace: the step or finalizer ran after another failed, and may have
	// changed the workspace.
	NoteWorkspace NoteCode = "workspace_touched"
	// NoteFinalizerNeeds: the step is credited, and a finalizer may need what it
	// left outside.
	NoteFinalizerNeeds NoteCode = "finalizer_needs"
	// NoteFilesGone: the step needs files of a workflow that is taken over, and
	// they are not there.
	NoteFilesGone NoteCode = "files_gone"
	// NoteCreditIgnored: a request credits the step, but the workflow runs from
	// the start.
	NoteCreditIgnored NoteCode = "credit_ignored"
)

// Note is what the plan of a workflow cannot settle.
type Note struct {
	Code NoteCode
	// Step is the name of the step it is about.
	Step string
	// Text tells it in words, a sentence.
	Text string
}

// Runs tells whether the step runs, for compiler.WithSteps.
func (w *Workflow) Runs(ref compiler.StepRef) bool {
	i := slices.IndexFunc(w.Steps, func(d Decision) bool { return d.StepRef == ref })
	return i < 0 || w.Steps[i].Action == Run
}

// Says tells what somebody said of a step, "" for nothing.
type Says func(ref compiler.StepRef) (yaml_types.OnRestart, By)

// Files tell of the outputs of the steps of a workflow.
type Files struct {
	// Lack tells why there are no files of those that have none.
	Lack map[Output]string
	// Wanted are those other workflows have as inputs, which run after this one,
	// and the name of one of these.
	Wanted map[Output]string
}

// RunWhole is the plan of a workflow that runs from the start.
func RunWhole(steps []Step, before map[compiler.StepRef]ran.Run, whole Whole) *Workflow {
	w, why := &Workflow{Whole: &whole}, whole.Why()
	for i := range steps {
		d := Decision{StepRef: steps[i].StepRef, Action: Run, Code: FromStart, Why: why, OnlyOnFailure: !steps[i].OnSuccess && !steps[i].Daemon}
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
//   - what passed is credited, but one that may have left something outside of
//     what is kept, and has a step to run after it: that runs, and all after it;
//   - services and detached steps start anew, and finalizers run;
//   - a step to run on a restart does before those to run: what is after it does
//     not run for that;
//   - what passed runs all the same, and all after it, if files it left are to be
//     brought to one that runs, and are not kept.
func Plan(steps []Step, before map[compiler.StepRef]ran.Run, says Says, files Files) *Workflow {
	p := &planner{steps: steps, ran: before, says: says, files: files}
	return p.plan()
}

type planner struct {
	steps []Step
	ran   map[compiler.StepRef]ran.Run
	says  Says
	files Files

	daemons []string
	is      []Decision
	pulls   []bool // it runs, and so does all after it
	outside []string
	gone    []string // which of its files are, and why
}

func (p *planner) plan() *Workflow {
	for _, s := range p.steps {
		if s.Daemon {
			p.daemons = append(p.daemons, s.Name)
		}
	}
	if whole := p.first(); whole != nil {
		return RunWhole(p.steps, p.ran, *whole)
	}
	for p.spread() {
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

// notes are what the plan cannot settle.
func (p *planner) notes() []Note {
	var notes []Note
	note := func(code NoteCode, step, text string) {
		notes = append(notes, Note{Code: code, Step: step, Text: text})
	}
	first, failedAt := -1, int64(0) // the first that failed, and when
	var finalizers []string
	credited := false
	for i, d := range p.is {
		if d.Code == Failed && d.Ran.Finished > 0 && (first < 0 || d.Ran.Finished < failedAt) {
			first, failedAt = i, d.Ran.Finished
		}
		if d.Kind == compiler.StepKindFinalizer {
			finalizers = append(finalizers, d.Name)
		}
		credited = credited || d.Action == Credit
	}
	for i, d := range p.is {
		if d.Ran == nil || d.Ran.Started == 0 || p.steps[i].Daemon || d.Kind == compiler.StepKindClone {
			continue
		}
		late := d.Kind == compiler.StepKindFinalizer || d.OnlyOnFailure || first >= 0 && i != first && d.Ran.Started >= failedAt
		if late && credited {
			when := "after another failed"
			if d.Kind == compiler.StepKindFinalizer {
				when = "at the end"
			}
			note(NoteWorkspace, d.Name, string(d.Kind)+" "+d.Name+" ran "+when+": what it removed from the workspace is gone")
		}
		if late && d.Action == Credit {
			note(NoteMark, d.Name, "step "+d.Name+" ran after another failed: what it left outside the workspace is still there")
		}
		if d.Action == Credit && d.Code != Said && p.outside[i] != "" && len(finalizers) > 0 {
			note(NoteFinalizerNeeds, d.Name, "step "+d.Name+" is credited, though "+p.outside[i]+": see that "+list(finalizers)+", which runs at the end, does without what it left there")
		}
	}
	return notes
}

// first decides on each step by itself; it tells why the workflow has to run
// from the start, nil if it need not.
func (p *planner) first() *Whole {
	p.is = make([]Decision, len(p.steps))
	p.pulls = make([]bool, len(p.steps))
	p.outside = make([]string, len(p.steps))
	p.gone = make([]string, len(p.steps))
	some := false // one to run explains that the workflow did not pass
	for i := range p.steps {
		s := &p.steps[i]
		d := Decision{StepRef: s.StepRef, Action: Run, OnlyOnFailure: !s.OnSuccess && !s.Daemon}
		r, existed := p.ran[s.StepRef]
		if existed {
			d.Ran = &r
		}
		switch {
		case s.Kind == compiler.StepKindClone:
			if !existed || r.State != model.StatusSuccess {
				return &Whole{Code: WholeClone}
			}
			d.Action, d.Code = Credit, Passed
		case s.Daemon:
			d.Code = Beside
		case s.Kind == compiler.StepKindFinalizer:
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
		p.outside[i] = s.outside(p.daemons)
		p.is[i] = d
		if d.Action != Run && s.Kind == compiler.StepKindStep {
			if on, by := p.said(i); on == yaml_types.OnRestartRun && by != ByConfig {
				p.ask(i, by)
			}
		}
	}
	if !some {
		return &Whole{Code: WholeUnknown}
	}
	return nil
}

// said is what holds for the step: what somebody said, else its config.
func (p *planner) said(i int) (yaml_types.OnRestart, By) {
	if p.says != nil {
		if on, by := p.says(p.steps[i].StepRef); on != "" {
			return on, by
		}
	}
	return p.steps[i].OnRestart, ByConfig
}

func (p *planner) ask(i int, by By) {
	p.is[i].Action, p.is[i].Code, p.is[i].By = Run, Asked, by
}

// spread runs what the steps that run need run, and tells whether that is more.
func (p *planner) spread() (more bool) {
	for i := range p.steps {
		if p.steps[i].Kind != compiler.StepKindStep || p.steps[i].Daemon || p.pulls[i] {
			continue
		}
		d := &p.is[i]
		if slices.ContainsFunc(p.steps[i].Before, func(j int) bool { return p.pulls[j] }) {
			d.Action, d.Code, d.By, p.pulls[i], more = Run, After, "", true, true
			continue
		}
		if of, gone := p.lacks(i); d.Action == Credit && gone != "" {
			d.Action, d.Code, d.Of, d.By, p.gone[i], p.pulls[i], more = Run, FilesGone, of, "", gone, true, true
			continue
		}
		if d.Action != Credit || !p.steps[i].OnSuccess || p.neededBy(i) < 0 {
			continue
		}
		switch on, by := p.said(i); {
		case on == yaml_types.OnRestartRun:
			p.ask(i, by)
			more = true
		case p.outside[i] == "":
		case on == yaml_types.OnRestartReuse:
			d.Code, d.By = Said, by
		default:
			d.Action, d.Code, p.pulls[i], more = Run, Outside, true, true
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

// neededBy is a step to run that comes after the one at i, -1 if none does. One
// that failed is told before others.
func (p *planner) neededBy(i int) int {
	found := -1
	for j := range p.steps {
		if p.is[j].Action != Run || !slices.Contains(p.steps[j].Before, i) {
			continue
		}
		if p.is[j].Code.mustRun() {
			return j
		}
		if found < 0 {
			found = j
		}
	}
	return found
}

// explain tells the reasons in words, once all is decided.
func (p *planner) explain() {
	for i := range p.is {
		if p.outsideToo(i) {
			p.is[i].Code = Outside
		}
	}
	for i := range p.is {
		d := &p.is[i]
		needed := ""
		if j := p.neededBy(i); j >= 0 {
			needed = p.is[j].Name
		}
		switch d.Code {
		case After:
			d.Of = p.is[p.causeBefore(i)].Name
			d.Why = "it comes after " + d.Of + ", which runs"
			if on, by := p.said(i); by != ByConfig && on == yaml_types.OnRestartReuse {
				d.Why += ", so it cannot be credited"
			}
		case FilesGone:
			d.Why = p.gone[i]
			if on, by := p.said(i); by != ByConfig && on == yaml_types.OnRestartReuse {
				d.Why += ", so it cannot be credited"
			}
		case Outside:
			d.Of, d.Why = needed, p.outside[i]+", and "+needed+" comes after it"
		case Said:
			d.Of, d.Why = needed, p.outside[i]+", but "+d.By.words()+" credits it"
		case Asked:
			d.Why = d.By.words() + " runs it"
		default:
			d.Why = p.why(d)
		}
		if d.OnlyOnFailure && d.Action == Run {
			d.Why += "; only if a step fails again"
		}
	}
}

// outsideToo tells a step that runs after another, but would run by itself if that
// were credited: then that is what to tell of it. Not if what is before it has to
// run whatever is said.
func (p *planner) outsideToo(i int) bool {
	if p.is[i].Code != After || p.outside[i] == "" || p.is[i].Ran == nil || p.is[i].Ran.State != model.StatusSuccess || p.is[i].OnlyOnFailure {
		return false
	}
	if on, _ := p.said(i); on == yaml_types.OnRestartReuse {
		return false
	}
	return p.neededBy(i) >= 0 && !slices.ContainsFunc(p.steps[i].Before, func(j int) bool { return p.pulls[j] && p.is[j].Code.mustRun() })
}

// mustRun tells the reasons a step runs for whatever is said of it.
func (c Code) mustRun() bool { return c == Failed || c == NotRun || c == New || c == FilesGone }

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
	case Ignored:
		return "it failed, which its config ignores"
	case When:
		return "it runs only after a failure, and did not run"
	}
	if d.Kind == compiler.StepKindClone {
		return "it passed, and what it cloned is in the workspace"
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

func (b By) words() string {
	return cmp.Or(map[By]string{
		ByRequest: "this request", ByConfig: "`on_restart` of its config",
	}[b], string(b))
}
