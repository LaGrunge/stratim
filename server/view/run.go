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
	"slices"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
)

// BranchList are the branches of a repo a pipeline can be started on.
type BranchList struct {
	// Items are their names, the default branch first, the others as the forge
	// orders them.
	Items []string `json:"items"`
	// More: the repo has more of them. One not listed can be asked for too.
	More bool `json:"more,omitempty"`
} //	@name	BranchList

// RunPreview is what a pipeline started by hand would run.
type RunPreview struct {
	Branch string `json:"branch"`
	// Commit is the newest one of the branch, which would run.
	Commit    string `json:"commit"`
	CommitURL string `json:"commit_url,omitempty"`
	// Workflow is the one picked, "" for all.
	Workflow string `json:"workflow,omitempty"`
	// Starts: a start now would run something.
	Starts bool `json:"starts"`
	// NoConfig: the commit has no config.
	NoConfig bool `json:"no_config,omitempty"`
	// Workflows are all of the config, in its order; none if it cannot be read.
	Workflows []RunWorkflow `json:"workflows"`
	// Params are the parameters of the workflows that can run by hand, or of the
	// one picked and those it needs, in the order they are declared.
	Params []RunParam `json:"params"`
	// Cancels are the numbers of the pipelines it would cancel.
	Cancels []int64 `json:"cancels,omitempty"`
	// Targets are those of the deployments of the repo before, of a deployment: the
	// newest first, a few.
	Targets []string `json:"targets,omitempty"`
	// Errors keep it from starting, but for the warnings.
	Errors      []PipelineErrorView `json:"errors,omitempty"`
	ErrorsTotal int                 `json:"errors_total,omitempty"`
} //	@name	RunPreview

// The states of a workflow of a RunPreview.
const (
	RunStateRuns      = "runs"
	RunStateNotPicked = "not_picked"
	RunStateLeftOut   = "left_out"
	RunStateUnread    = "unread"
)

// RunWorkflow is a workflow of the config of a RunPreview.
type RunWorkflow struct {
	Name string `json:"name"`
	// State is runs, not_picked (it could, but another one is picked), left_out
	// or unread (its file has an error).
	State string `enums:"runs,not_picked,left_out,unread" json:"state"`
	// Count is how many of a matrix run; 1 without one.
	Count int `json:"count,omitempty"`
	// After are the workflows it waits for, or would.
	After []string `json:"after,omitempty"`
	// Why it is left out.
	Why *RunLeftOut `json:"why,omitempty"`
} //	@name	RunWorkflow

// RunLeftOut is why a workflow does not run.
type RunLeftOut struct {
	// Kind is event (it runs on others), branch or cron (on others), evaluate (its
	// expression is false), needs (it needs a workflow that does not run) or
	// other; more may come.
	Kind string `json:"kind"`
	// Want are the events, branches or crons it runs on, the expressions one of which
	// has to be true, or the workflows it needs.
	Want []string `json:"want,omitempty"`
	// Except are the branches or crons it does not run on.
	Except []string `json:"except,omitempty"`
} //	@name	RunLeftOut

// RunParam is a parameter a pipeline started by hand can set.
type RunParam struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Default holds when none is given; "" when there is none, or when the
	// workflows differ in it.
	Default string `json:"default"`
	// Defaults are those of each workflow, when they differ.
	Defaults []RunParamDefault `json:"defaults,omitempty"`
	// Options are the values allowed, if not any.
	Options []string `json:"options,omitempty"`
	// Required: a value has to be given, for the default is not allowed.
	Required bool `json:"required,omitempty"`
	// Workflows are those that take it.
	Workflows []string `json:"workflows"`
} //	@name	RunParam

// RunParamDefault is the default of a parameter in one workflow.
type RunParamDefault struct {
	Workflow string `json:"workflow"`
	Default  string `json:"default"`
} //	@name	RunParamDefault

// NewRunPreview tells what runs, by the items, of the workflows of a config,
// the outlines; workflow is the one picked, or "".
func NewRunPreview(workflow string, items []*builder.Item, outlines []*builder.Outline, errs []*pipeline_errors.PipelineError) *RunPreview {
	p := &RunPreview{Workflow: workflow, Workflows: make([]RunWorkflow, 0, len(outlines)), Params: []RunParam{}}
	p.Errors, p.ErrorsTotal = pipelineErrors(errs)
	p.Starts = p.ErrorsTotal == 0 && len(items) > 0

	byName := make(map[string]*builder.Outline, len(outlines))
	for _, o := range outlines {
		byName[o.Name] = o
	}
	needed := neededBy(workflow, byName)
	for _, o := range outlines {
		picked := workflow == "" || needed[o.Name]
		p.Workflows = append(p.Workflows, p.workflow(o, items, byName, picked))
		// one that evaluate leaves out may run once a parameter is set
		canRun := o.Unmet == nil || o.Unmet.Kind == constraint.UnmetEvaluate
		if canRun && picked {
			p.addParams(o)
		}
	}
	for i := range p.Params {
		p.Params[i].settle()
	}
	return p
}

func (p *RunPreview) workflow(o *builder.Outline, items []*builder.Item, byName map[string]*builder.Outline, picked bool) RunWorkflow {
	w := RunWorkflow{Name: o.Name, State: RunStateRuns, After: o.DependsOn}
	for _, item := range items {
		if item.Workflow.Name == o.Name {
			w.After = item.DependsOn.Names()
			w.Count++
		}
	}
	if w.Count > 0 {
		return w
	}
	if o.Err != nil {
		w.State = RunStateUnread
		return w
	}
	w.Why = whyLeftOut(o, byName)
	switch {
	case w.Why != nil:
		w.State = RunStateLeftOut
	case !picked, p.ErrorsTotal == 0 && p.Workflow != "":
		// the one picked is left out, and does not take it along
		w.State = RunStateNotPicked
	case p.ErrorsTotal == 0:
		w.State, w.Why = RunStateLeftOut, &RunLeftOut{Kind: string(constraint.UnmetOther)}
	default:
		// it would run, were the config in order
	}
	return w
}

// neededBy are the workflow and those it cannot run without.
func neededBy(workflow string, byName map[string]*builder.Outline) map[string]bool {
	needed := make(map[string]bool)
	var add func(name string)
	add = func(name string) {
		o, ok := byName[name]
		if !ok || needed[name] {
			return
		}
		needed[name] = true
		for _, dep := range o.DependsOn {
			add(dep)
		}
	}
	add(workflow)
	return needed
}

// whyLeftOut is why the workflow does not run by hand; nil if it could.
func whyLeftOut(o *builder.Outline, byName map[string]*builder.Outline) *RunLeftOut {
	if o.Unmet != nil {
		return &RunLeftOut{Kind: string(o.Unmet.Kind), Want: o.Unmet.Want, Except: o.Unmet.Except}
	}
	var missing []string
	for _, dep := range o.DependsOn {
		needed := neededBy(dep, byName)
		out := len(needed) == 0
		for name := range needed {
			out = out || byName[name].Unmet != nil
		}
		if out {
			missing = append(missing, dep)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return &RunLeftOut{Kind: "needs", Want: missing}
}

// addParams adds the parameters of a workflow: one that others have too is
// theirs together, for a run gives it one value.
func (p *RunPreview) addParams(o *builder.Outline) {
	for _, d := range o.Params {
		i := slices.IndexFunc(p.Params, func(have RunParam) bool { return have.Name == d.Name })
		if i < 0 {
			i = len(p.Params)
			p.Params = append(p.Params, RunParam{Name: d.Name, Options: d.Options})
		}
		have := &p.Params[i]
		if have.Description == "" {
			have.Description = d.Description
		}
		switch {
		case have.Options == nil:
			have.Options = d.Options
		case d.Options != nil:
			// allowed is what all of them allow
			have.Options = slices.DeleteFunc(slices.Clone(have.Options), func(option string) bool {
				return !slices.Contains(d.Options, option)
			})
		}
		have.Workflows = append(have.Workflows, o.Name)
		have.Defaults = append(have.Defaults, RunParamDefault{Workflow: o.Name, Default: d.Default})
		if d.Options != nil && !slices.Contains(d.Options, d.Default) {
			have.Required = true
		}
	}
}

// settle tells the default once if the workflows have the same.
func (p *RunParam) settle() {
	first := p.Defaults[0].Default
	if !slices.ContainsFunc(p.Defaults, func(d RunParamDefault) bool { return d.Default != first }) {
		p.Default, p.Defaults = first, nil
	}
}
