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

package linter_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter"
)

// The server names a config by its workflow, the command line by its file: an input
// of the workflow itself is found by both.
func TestInputOfTheWorkflowItself(t *testing.T) {
	const config = "steps: { build: { image: a, commands: x, outputs: { p: a/p } }, test: { image: a, commands: x, inputs: [ { workflow: pkg, step: build, output: p } ] } }"
	for file, own := range map[string]bool{"pkg": true, "pkg.yaml": true, "pkg.yml": true, ".pkg.yaml": true, "other.yaml": false} {
		workflow, err := yaml.ParseString(config)
		require.NoError(t, err)
		err = linter.New().Lint([]*linter.WorkflowConfig{{File: file, RawConfig: config, Workflow: workflow}})
		if own {
			assert.ErrorContains(t, err, "is of this workflow", file)
		} else if err != nil {
			assert.NotContains(t, err.Error(), "is of this workflow", file)
		}
	}
}

// A step in a folder of its own whose files a later one may count on is told of once.
func TestStepNobodySees(t *testing.T) {
	const build = "build: { image: a, commands: x, outputs: { p: a/p } }"
	for name, c := range map[string]struct{ steps, says string }{
		"signed for nobody":       {build + ", sign: { image: a, commands: x, inputs: [ build/p ] }, publish: { image: a, commands: x }, more: { image: a, commands: x }", "nor does `publish` after it"},
		"not the one right after": {build + ", sign: { image: a, commands: x, inputs: [ build/p ] }, test: { image: a, commands: x, inputs: [] , outputs: { l: l } }, publish: { image: a, commands: x }", "nor does `publish` after it"},
		"of the checkout alone":   {"sign: { image: a, commands: x, inputs: [] }, publish: { image: a, commands: x }", "nor does `publish` after it"},
		"for a finalizer":         {build + ", sign: { image: a, commands: x, inputs: [ build/p ] }, log: { image: a, commands: x, on_finish: true }", "nor does `log` after it"},
		"by depends_on":           {build + ", sign: { image: a, commands: x, inputs: [ build/p ] }, test: { image: a, commands: x, depends_on: [ sign ] }", "nor does `test` after it"},
		"it has outputs":          {build + ", sign: { image: a, commands: x, inputs: [ build/p ], outputs: { s: s } }, publish: { image: a, commands: x }", ""},
		"it leaves nothing":       {build + ", sign: { image: a, commands: x, inputs: [ build/p ], outputs: {} }, publish: { image: a, commands: x }", ""},
		"the last":                {build + ", sign: { image: a, commands: x, inputs: [ build/p ] }", ""},
		"the others name theirs":  {build + ", sign: { image: a, commands: x, inputs: [ build/p ] }, publish: { image: a, commands: x, inputs: [ build/p ] }", ""},
		"beside it":               {build + ", sign: { image: a, commands: x, inputs: [ build/p ] }, test: { image: a, commands: x, depends_on: [ build ] }", ""},
	} {
		t.Run(name, func(t *testing.T) {
			config := "steps: { " + c.steps + " }"
			workflow, err := yaml.ParseString(config)
			require.NoError(t, err)
			err = linter.New().Lint([]*linter.WorkflowConfig{{File: "a", RawConfig: config, Workflow: workflow}})
			assert.False(t, pipeline_errors.HasBlockingErrors(err), err)
			var says []string
			for _, e := range pipeline_errors.GetPipelineErrors(err) {
				if strings.Contains(e.Message, "no other step sees") {
					says = append(says, e.Message)
				}
			}
			if c.says == "" {
				assert.Empty(t, says)
				return
			}
			require.Len(t, says, 1)
			by := strings.Split(c.says, "`")[1]
			assert.Contains(t, says[0], "what `sign` writes no other step sees, "+c.says+": name in its `outputs` what others need, and that in the `inputs` of `"+by+"`; if it leaves nothing for others, write `outputs: {}`")
		})
	}
}

// TestStepTakesTheFilesBefore: who names the outputs of a step, but not the inputs of the
// one after it, has that take the files the step was to replace.
func TestStepTakesTheFilesBefore(t *testing.T) {
	const (
		build   = "build: { image: a, commands: x, outputs: { p: dist/a.deb } }, "
		sign    = "sign: { image: a, commands: x, inputs: [ build/p ], outputs: { s: ./dist/a.deb } }"
		publish = ", publish: { image: a, commands: x }"
		says    = "`publish` names no `inputs`, so its `./dist/a.deb` is the one of `build`, not that of `sign`: name `sign/s` in its `inputs`"
	)
	for name, c := range map[string]struct {
		steps string
		says  []string
	}{
		"the unsigned one":                  {build + sign + publish, []string{says}},
		"each that takes it":                {build + sign + publish + ", more: { image: a, commands: x }", []string{"`publish` and 1 more name no `inputs`, so their `./dist/a.deb` is the one of `build`, not that of `sign`: name `sign/s` in their `inputs`"}},
		"it names the input":                {build + sign + ", publish: { image: a, commands: x, inputs: [ sign/s ] }", nil},
		"at another path":                   {build + strings.Replace(sign, "./dist", "signed", 1) + publish, nil},
		"not after it":                      {build + sign + ", publish: { image: a, commands: x, depends_on: [ build ] }", nil},
		"build has a folder of its own too": {strings.Replace(build, "commands: x", "commands: x, inputs: []", 1) + sign + publish, nil},
		"both share it":                     {build + strings.Replace(sign, "inputs: [ build/p ], ", "", 1) + publish, nil},
		"one left out":                      {build + strings.Replace(sign, "./dist/a.deb", "[ signed, '!dist/a.deb' ]", 1) + publish, nil},
	} {
		t.Run(name, func(t *testing.T) {
			config := "steps: { " + c.steps + " }"
			workflow, err := yaml.ParseString(config)
			require.NoError(t, err)
			err = linter.New().Lint([]*linter.WorkflowConfig{{File: "a", RawConfig: config, Workflow: workflow}})
			assert.False(t, pipeline_errors.HasBlockingErrors(err), err)
			var says []string
			for _, e := range pipeline_errors.GetPipelineErrors(err) {
				if strings.Contains(e.Message, "no `inputs`, so") {
					says = append(says, e.Message)
				}
			}
			assert.Equal(t, c.says, says)
		})
	}
}

// TestInputsOfNothing: a list left out does not say that the step needs nothing.
func TestInputsOfNothing(t *testing.T) {
	const config = "steps: { test: { image: a, commands: x, inputs: } }"
	workflow, err := yaml.ParseString(config)
	require.NoError(t, err)
	assert.Nil(t, workflow.Steps.ContainerList[0].Inputs)
	err = linter.New().Lint([]*linter.WorkflowConfig{{File: "a", RawConfig: config, Workflow: workflow}})
	assert.ErrorContains(t, err, "write `inputs: []` if the checkout is all it needs")
	assert.False(t, pipeline_errors.HasBlockingErrors(err))
}

func TestInputsOfEachAndOfTheWorkflow(t *testing.T) {
	const build = "build: { image: a, commands: x, outputs: { p: a/p } }"
	const when = "when: { event: push }\n"
	for name, c := range map[string]struct{ config, says string }{
		"each step":              {"steps: { " + build + ", sum: { image: a, commands: x, inputs: [ '*/p' ] } }", ""},
		"each, of none":          {"steps: { " + build + ", sum: { image: a, commands: x, inputs: [ '*/q' ] } }", "no other step has such an output"},
		"each, of itself":        {"steps: { build: { image: a, commands: x, outputs: { p: a/p }, inputs: [ '*/p' ] } }", "no other step has such an output"},
		"each, of a workflow":    {"steps: { " + build + ", sum: { image: a, commands: x, inputs: [ { workflow: w, step: '*', output: p } ] } }", "given by its name"},
		"some":                   {"steps: { " + build + ", sum: { image: a, commands: x, inputs: [ 'bu*/p' ] } }", "only `*` alone"},
		"of the workflow":        {"inputs: [ build/p ]\nsteps: { " + build + ", test: { image: a, commands: x } }", ""},
		"of the workflow, each":  {"inputs: [ '*/p' ]\nsteps: { " + build + ", test: { image: a, commands: x } }", ""},
		"of the workflow, empty": {"inputs: []\nsteps: { " + build + " }", "name at least one"},
		"of the workflow, wrong": {"inputs: [ build/q ]\nsteps: { " + build + ", test: { image: a, commands: x }, more: { image: a, commands: x } }", "the step has no such output"},
		"nobody sees":            {"inputs: [ '*/p' ]\nsteps: { " + build + ", test: { image: a, commands: x }, last: { image: a, commands: x } }", ""},
	} {
		t.Run(name, func(t *testing.T) {
			workflow, err := yaml.ParseString(when + c.config)
			require.NoError(t, err)
			err = linter.New().Lint([]*linter.WorkflowConfig{{File: "w.yaml", RawConfig: when + c.config, Workflow: workflow}})
			if c.says == "" {
				assert.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, c.says)
			assert.Equal(t, 1, strings.Count(err.Error(), c.says), "it is told once")
		})
	}
}
