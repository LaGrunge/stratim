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

package linter

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"go.uber.org/multierr"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// lintInputs checks the inputs: of steps. Of those of another workflow it is
// not known here what steps it has: the build of the pipeline checks that.
func lintInputs(config *WorkflowConfig, c *types.Container, area string) error {
	if c.Inputs == nil || slices.ContainsFunc(c.Inputs, func(in *types.Input) bool { return in.Default }) {
		return nil // those of the workflow are checked once
	}
	field := fmt.Sprintf("%s.%s.inputs", area, c.Name)
	fail := func(format string, args ...any) error {
		return newLinterError(fmt.Sprintf(format, args...), config.File, field, false)
	}
	if area != "steps" {
		return fail("`inputs` is only allowed on steps")
	}
	if c.Detached {
		return fail("A detached step cannot have `inputs`")
	}
	return lintEachInput(config, c, c.Inputs, fail)
}

// lintEachInput checks inputs of a step, or of the workflow for a step without a name.
func lintEachInput(config *WorkflowConfig, c *types.Container, all types.Inputs, fail func(format string, args ...any) error) (linterErr error) {
	if err := all.CheckAll(); err != nil {
		return fail("%s", err)
	}
	root, dir := workspaceOf(config.Workflow)
	for _, in := range all {
		_, err := in.Resolve(root, dir)
		if err == nil {
			err = lintInputFrom(config, c, in)
		}
		if err != nil {
			linterErr = multierr.Append(linterErr, fail("%s", err))
		}
	}
	return linterErr
}

// lintWorkflowInputs checks the inputs of the workflow, which steps have that name none.
func lintWorkflowInputs(config *WorkflowConfig) error {
	all := config.Workflow.Inputs
	if all == nil {
		return nil
	}
	fail := func(format string, args ...any) error {
		return newLinterError(fmt.Sprintf(format, args...), config.File, "inputs", false)
	}
	if len(all) == 0 {
		return fail("the `inputs` of a workflow name at least one: a step that needs only what was cloned has `inputs: []` itself")
	}
	return lintEachInput(config, new(types.Container), all, fail)
}

// withInputs are the steps with an input of each step as one of all it may be of: more
// than run, so it is for the compiler to tell of too many.
func withInputs(steps []*types.Container) []*types.Container {
	ofEach := func(c *types.Container) bool { return slices.ContainsFunc(c.Inputs, (*types.Input).OfEachStep) }
	if !slices.ContainsFunc(steps, ofEach) {
		return steps
	}
	offers := types.OffersOf(steps)
	steps = slices.Clone(steps)
	for i, c := range steps {
		if ofEach(c) {
			with := *c
			with.Inputs = c.Inputs.Expand(c.Name, offers)
			steps[i] = &with
		}
	}
	return steps
}

// lintUnseen warns of a step whose files a step after it does not get: one that names
// inputs works in a folder of its own, and a step without inputs finds only what others of
// those left in the workspace. It warns if the first has no outputs, unless its config says
// there are none, and if it has one at the path another step before left its own files at:
// the step after it takes those.
func lintUnseen(config *WorkflowConfig) (linterErr error) {
	steps := withInputs(config.Workflow.Steps.ContainerList)
	if !slices.ContainsFunc(steps, func(c *types.Container) bool { return c.Inputs != nil }) {
		return nil
	}
	before := stepsBefore(steps)
	warn := func(field, format string, args ...any) {
		linterErr = multierr.Append(linterErr, newLinterError(fmt.Sprintf(format, args...), config.File, field, true))
	}
	unseen, twice := unseenBy(steps, before), replaced(steps, before)
	for i, c := range steps {
		if after := unseen[i]; after != nil {
			warn(fmt.Sprintf("steps.%s.outputs", c.Name),
				"what `%s` writes no other step sees, nor does `%s` after it: name in its `outputs` what others need, and that in the `inputs` of `%s`; if it leaves nothing for others, write `outputs: {}`",
				c.Name, after.Name, after.Name)
			continue
		}
		if twice[i] == nil {
			continue
		}
		var takes []*types.Container
		for j, after := range steps {
			if after.Inputs == nil && !after.Detached && slices.Contains(before[j], i) {
				takes = append(takes, after)
			}
		}
		if len(takes) == 0 {
			continue
		}
		who, their := fmt.Sprintf("`%s` names", takes[0].Name), "its"
		if more := len(takes) - 1; more > 0 {
			who, their = fmt.Sprintf("`%s` and %d more name", takes[0].Name, more), "their"
		}
		warn(fmt.Sprintf("steps.%s.inputs", takes[0].Name),
			"%s no `inputs`, so %s `%s` is the one of `%s`, not that of `%s`: name `%s/%s` in %s `inputs`",
			who, their, cut(twice[i].path), twice[i].from, c.Name, c.Name, twice[i].output, their)
	}
	return linterErr
}

// unseenBy are, for each step that names inputs and does not tell of outputs, the first
// step after it that names no inputs, which may count on its files.
func unseenBy(steps []*types.Container, before [][]int) []*types.Container {
	unseen := make([]*types.Container, len(steps))
	for i, c := range steps {
		if c.Inputs == nil || c.Detached || c.Outputs != nil {
			continue
		}
		for j, after := range steps {
			if after.Inputs == nil && slices.Contains(before[j], i) {
				unseen[i] = after
				break
			}
		}
	}
	return unseen
}

// replacing is an output of a step in a folder of its own at a path that a step before it,
// from, left files at in the workspace.
type replacing struct{ output, path, from string }

// replaced finds, for each step, the first such output.
func replaced(steps []*types.Container, before [][]int) []*replacing {
	shared := make(map[string][]int) // the steps that leave files at a path
	for i, c := range steps {
		if c.Inputs == nil {
			eachPath(c, func(_, _, at string) bool {
				if of := shared[at]; len(of) == 0 || of[len(of)-1] != i {
					shared[at] = append(of, i)
				}
				return true
			})
		}
	}
	twice := make([]*replacing, len(steps))
	for i, c := range steps {
		if c.Inputs == nil || c.Detached || len(before[i]) == 0 {
			continue
		}
		earlier := make([]bool, len(steps))
		for _, j := range before[i] {
			earlier[j] = true
		}
		eachPath(c, func(output, path, at string) bool {
			for _, j := range slices.Backward(shared[at]) {
				if earlier[j] {
					twice[i] = &replacing{output: output, path: path, from: steps[j].Name}
					return false
				}
			}
			return true
		})
	}
	return twice
}

// maxToldPath are the most bytes of a path a warning has.
const maxToldPath = 200

func cut(path string) string {
	if len(path) <= maxToldPath {
		return path
	}
	return strings.ToValidUTF8(path[:maxToldPath], "") + "..."
}

// eachPath calls back with the paths of the outputs of a step, as they are and cleaned,
// until that tells false. Outputs that are refused have none.
func eachPath(c *types.Container, do func(output, path, at string) bool) {
	for _, o := range c.Outputs {
		if o.Check() != nil {
			continue
		}
		for _, glob := range o.Path {
			if !strings.HasPrefix(glob, "!") && !do(o.Name, glob, path.Clean(glob)) {
				return
			}
		}
	}
}

// workflowName is the name of the workflow of a config: the server gives that as the
// file, the command line the name of the file. See jsonnet.WorkflowName.
func workflowName(file string) string {
	return strings.TrimPrefix(strings.TrimSuffix(strings.TrimSuffix(path.Base(file), ".yml"), ".yaml"), ".")
}

// lintInputFrom tells what is wrong with where an input is from.
func lintInputFrom(config *WorkflowConfig, c *types.Container, in *types.Input) error {
	if in.Workflow != "" {
		if in.Workflow == workflowName(config.File) {
			return fmt.Errorf("input %q is of this workflow: leave `workflow` out", in)
		}
		return nil // the builder knows the others
	}
	if in.OfEachStep() {
		if slices.ContainsFunc(config.Workflow.Steps.ContainerList, func(step *types.Container) bool {
			return step.Name != c.Name && !step.OnFinish && !step.Detached &&
				slices.ContainsFunc(step.Outputs, func(o *types.Output) bool { return o.Name == in.Output })
		}) {
			return nil
		}
		return fmt.Errorf("input %q: no other step has such an output", in)
	}
	if in.Step == c.Name {
		return fmt.Errorf("input %q is of the step itself", in)
	}
	// several may have the name if one of them runs: the compiler knows which
	err := fmt.Errorf("input %q: there is no such step", in)
	if strings.Contains(in.Step, types.EachStep) {
		err = fmt.Errorf("input %q: there is no such step, and only `*` alone is every step with the output", in)
	}
	for _, step := range config.Workflow.Steps.ContainerList {
		switch {
		case step.Name != in.Step:
		case step.OnFinish && !c.OnFinish:
			err = fmt.Errorf("input %q: an `on_finish` step runs after all other steps", in)
		case !slices.ContainsFunc(step.Outputs, func(o *types.Output) bool { return o.Name == in.Output }):
			err = fmt.Errorf("input %q: the step has no such output", in)
		default:
			return nil
		}
	}
	return err
}
