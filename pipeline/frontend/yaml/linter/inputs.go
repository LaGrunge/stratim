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
	if len(c.Inputs) == 0 {
		return nil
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
	if err := c.Inputs.CheckAll(); err != nil {
		return fail("%s", err)
	}
	root, dir := workspaceOf(config.Workflow)
	var linterErr error
	for _, in := range c.Inputs {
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
	if in.Step == c.Name {
		return fmt.Errorf("input %q is of the step itself", in)
	}
	// several may have the name if one of them runs: the compiler knows which
	err := fmt.Errorf("input %q: there is no such step", in)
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
