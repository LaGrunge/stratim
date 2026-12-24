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

package builder

import (
	"maps"
	"slices"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/matrix"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// Outline is what a workflow of a config says of itself, whether it runs or
// not.
type Outline struct {
	Name string
	// File is where it is written.
	File string
	// Err is why its file cannot be read; nothing else is told then.
	Err error
	// Unmet is why it does not run on what started the pipeline: by its own
	// when, or by those of all its steps. Nil if it can run.
	Unmet *constraint.Unmet
	// DependsOn are the workflows it cannot run without.
	DependsOn []string
	Params    []OutlineParam
	// Crons are the names of crons that its when, or those of its steps, ask
	// for.
	Crons []OutlineCron

	// untriggered is Unmet when what started the pipeline does not matter
	untriggered *constraint.Unmet
}

// OutlineCron is a name of a cron a workflow asks for.
type OutlineCron struct {
	// Name is as it is written: it may be a pattern.
	Name string
	// Steps are those that ask for it; none if the workflow does.
	Steps []string
}

// OutlineParam is a parameter of a workflow, its default and options with
// their variables substituted.
type OutlineParam struct {
	Name        string
	Description string
	Default     string
	Options     []string
}

// Outline reads every workflow of the config, in the order of a build,
// whatever SelectedWorkflow is. A file that cannot be read does not keep the
// others from being told; the error is one of the whole config.
func (b *PipelineBuilder) Outline() ([]*Outline, error) {
	expanded, err := jsonnet.ExpandWith(b.Yamls, b.AdditionalEnvs)
	if err != nil {
		return nil, &pipeline_errors.PipelineError{Type: pipeline_errors.PipelineErrorTypeCompiler, Message: err.Error()}
	}
	b.Yamls = SortYamlFilesByName(expanded)
	outlines := make([]*Outline, 0, len(b.Yamls))
	for _, y := range b.Yamls {
		o := &Outline{Name: SanitizePath(y.Name), File: y.Name}
		if err := b.outline(o, newWorkflowSource(y)); err != nil {
			o = &Outline{Name: o.Name, File: o.File, Err: err}
		}
		outlines = append(outlines, o)
	}
	if b.RunSelected && b.SelectedWorkflow != "" {
		runAnyway(outlines, SanitizePath(b.SelectedWorkflow))
	}
	return outlines, nil
}

// runAnyway has the workflow, and those it depends on, run whatever started the
// pipeline, as a build with RunSelected does.
func runAnyway(outlines []*Outline, name string) {
	seen := make(map[string]bool)
	var run func(name string)
	run = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, o := range outlines {
			if o.Name == name {
				o.Unmet = o.untriggered
				for _, dep := range o.DependsOn {
					run(dep)
				}
			}
		}
	}
	run(name)
}

func (b *PipelineBuilder) outline(o *Outline, src *workflowSource) error {
	axes, err := src.matrix()
	if err != nil {
		return err
	}
	if len(axes) == 0 {
		axes = append(axes, matrix.Axis{})
	}
	declared, err := src.params()
	if err != nil {
		return err
	}
	var unmet, untriggered unmetAxes
	for i, axis := range axes {
		md := b.GetWorkflowMetadata(&Workflow{Name: o.Name, Environ: axis})
		config, err := b.parseWorkflow(src, axis, md)
		if err != nil {
			return err
		}
		if i == 0 {
			// the first of a matrix speaks for all: they declare the same
			o.Params = outlineParams(declared, config, b.environmentVariables(md, axis), src.substitution())
			o.Crons = outlineCrons(config.parsed)
		}
		for _, dep := range config.parsed.DependsOn {
			if !dep.Optional && !slices.Contains(o.DependsOn, dep.Name) {
				o.DependsOn = append(o.DependsOn, dep.Name)
			}
		}
		if err := unmet.add(config.parsed, config.parsed.When, md, config.environ); err != nil {
			return err
		}
		if err := untriggered.add(config.parsed, config.parsed.When.WithoutTrigger(), md, config.environ); err != nil {
			return err
		}
	}
	o.Unmet, o.untriggered = unmet.closest(), untriggered.closest()
	return nil
}

// unmetAxes is why the workflows of a matrix do not run.
type unmetAxes struct {
	runs  bool
	unmet []*constraint.Unmet
}

func (a *unmetAxes) add(parsed *yaml_types.Workflow, when constraint.When, md metadata.Metadata, environ map[string]string) error {
	u, err := unmetOf(parsed, when, md, environ)
	a.runs = a.runs || u == nil
	a.unmet = append(a.unmet, u)
	return err
}

// closest is nil when one of them runs.
func (a *unmetAxes) closest() *constraint.Unmet {
	if a.runs {
		return nil
	}
	return constraint.Closest(a.unmet)
}

func outlineCrons(parsed *yaml_types.Workflow) []OutlineCron {
	var crons []OutlineCron
	for _, name := range parsed.When.Crons() {
		crons = append(crons, OutlineCron{Name: name})
	}
	for _, step := range parsed.Steps.ContainerList {
		for _, name := range step.When.Crons() {
			i := slices.IndexFunc(crons, func(c OutlineCron) bool { return c.Name == name && c.Steps != nil })
			if i < 0 {
				i = len(crons)
				crons = append(crons, OutlineCron{Name: name})
			}
			crons[i].Steps = append(crons[i].Steps, step.Name)
		}
	}
	return crons
}

// unmetOf is why the workflow with the when, or else every step of it, does not run.
func unmetOf(parsed *yaml_types.Workflow, when constraint.When, md metadata.Metadata, environ map[string]string) (*constraint.Unmet, error) {
	if u, err := when.Unmet(md, true, environ); u != nil || err != nil {
		return u, err
	}
	steps := make([]*constraint.Unmet, 0, len(parsed.Steps.ContainerList))
	for _, step := range parsed.Steps.ContainerList {
		u, err := step.When.Unmet(md, false, environ)
		if u == nil || err != nil {
			return nil, err
		}
		steps = append(steps, u)
	}
	return constraint.Closest(steps), nil
}

// outlineParams are the parameters with what holds when none is given. One
// that cannot be substituted is told as written: a build tells the error.
func outlineParams(declared []yaml_types.NamedParam, config *workflowConfig, environ map[string]string, subst metadata.Substitution) []OutlineParam {
	env := maps.Clone(environ)
	value := func(text string) string {
		if v, err := subst.Value(text, env); err == nil {
			return v
		}
		return text
	}
	params := make([]OutlineParam, 0, len(declared))
	for _, d := range declared {
		p := OutlineParam{Name: d.Name, Description: d.Description, Default: value(d.Default)}
		for _, option := range d.Options {
			p.Options = append(p.Options, value(option))
		}
		params = append(params, p)
		// a later one may use the value this run has
		env[d.Name] = config.params[d.Name]
	}
	return params
}
