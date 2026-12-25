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

package compiler

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// TestInputsOrder: a step runs after those its inputs are of. With depends_on in the
// config an input is one; without, the order of the steps has to have it so.
func TestInputsOrder(t *testing.T) {
	config, err := compileString(t, `
skip_clone: true
workspace: { base: /w, path: a }
steps:
  - { name: test, image: a, commands: [x], inputs: [build/p] }
  - { name: build, image: a, commands: [x], outputs: { p: a/p }, depends_on: [] }
  - { name: lint, image: a, commands: [x], depends_on: [] }
  - { name: twice, image: a, commands: [x], inputs: [build/p, { step: build, output: p, path: q }], depends_on: [{ name: build, optional: true }] }
  - { name: may, image: a, commands: [x], inputs: [{ step: build, output: p, optional: true }] }
  - { name: logs, image: a, commands: [x], on_finish: true, inputs: [build/p] }
`)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"build", "lint"}, {"test", "twice", "may"}, {"logs"}}, stageNames(config))
	assert.Equal(t, []string{"build"}, stepByName(t, config, "may").DependsOn, "it waits for one that runs")
	assert.Equal(t, []string{"build"}, stepByName(t, config, "test").DependsOn)
	assert.Equal(t, []string{"build"}, stepByName(t, config, "twice").DependsOn)

	config, err = compileString(t, `
skip_clone: true
workspace: { base: /w, path: a }
steps:
  - { name: build, image: a, commands: [x], outputs: { p: a/p } }
  - { name: test, image: a, commands: [x], inputs: [build/p] }
`)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"build"}, {"test"}}, stageNames(config))

	// two steps of the name, of which one runs
	_, err = compileString(t, `
skip_clone: true
workspace: { base: /w, path: a }
steps:
  - { name: build, image: a, commands: [x], outputs: { p: a/p }, when: { event: tag } }
  - { name: build, image: b, commands: [x], outputs: { p: a/p } }
  - { name: test, image: a, commands: [x], inputs: [build/p] }
`)
	require.NoError(t, err)

	// an optional one of a step that is left out is not waited for
	config, err = compileString(t, `
skip_clone: true
steps:
  - { name: build, image: a, commands: [x], outputs: { p: a/p }, when: { event: tag } }
  - { name: test, image: a, commands: [x], inputs: [{ step: build, output: p, optional: true }] }
  - { name: logs, image: a, commands: [x], on_finish: true, inputs: [{ step: build, output: p, optional: true }] }
`)
	require.NoError(t, err)
	assert.True(t, stepByName(t, config, "test").Inputs[0].Optional)
	assert.True(t, stepByName(t, config, "logs").Inputs[0].Optional)

	for steps, want := range map[string]error{
		`[{ name: build, image: a, commands: [x], outputs: { p: a/p } }, { name: build, image: b, commands: [x] }, { name: test, image: a, commands: [x], inputs: [build/p] }]`: new(ErrStepInputAmbiguous),
		`[{ name: test, image: a, commands: [x], inputs: [build/p] }, { name: build, image: a, commands: [x], outputs: { p: a/p } }]`:                                           new(ErrStepInputOrder),
		`[{ name: test, image: a, commands: [x], inputs: [{ step: build, output: p, optional: true }] }, { name: build, image: a, commands: [x], outputs: { p: a/p } }]`:        new(ErrStepInputOrder),
		`[{ name: test, image: a, commands: [x], inputs: [build/p] }]`:                                                                                                          new(ErrStepMissingDependency),
		`[{ name: build, image: a, commands: [x], outputs: { p: a/p }, when: { event: tag } }, { name: test, image: a, commands: [x], inputs: [build/p] }]`:                     new(ErrStepFilteredDependency),
		`[{ name: logs, image: a, commands: [x], on_finish: true, outputs: { p: a/p } }, { name: test, image: a, commands: [x], inputs: [logs/p] }]`:                            new(ErrStepDependsOnFinalizer),
		`[{ name: test, image: a, commands: [x], inputs: [build/p], depends_on: [] }, { name: build, image: a, commands: [x], outputs: { p: a/p }, depends_on: [test] }]`:       new(ErrStepDependencyCycle),
	} {
		_, err := compileString(t, "skip_clone: true\nworkspace: { base: /w, path: a }\nsteps: "+steps)
		assert.IsType(t, want, err, steps)
	}
}

func TestInputsCompiled(t *testing.T) {
	config, err := compileString(t, `
skip_clone: true
workspace: { base: /w, path: src/a }
steps:
  - { name: build, image: a, commands: [x], outputs: { p: a/p } }
  - name: test
    image: a
    commands: [x]
    inputs: [build/p, { step: build, output: p, path: pkg }, { step: build, output: p, path: /w }, { workflow: other, step: s, output: o }]
`)
	require.NoError(t, err)
	inputs := stepByName(t, config, "test").Inputs
	assert.Equal(t, []*backend_types.Input{
		{Step: "build", Output: "p", Dir: "src/a"},
		{Step: "build", Output: "p", Path: "src/a/pkg", Dir: "src/a"},
		{Step: "build", Output: "p", Path: ".", Dir: "src/a"},
		{Step: "s", Output: "o", Workflow: "other", Dir: "src/a"},
	}, inputs)

	assert.True(t, stepByName(t, config, "test").InputsDeclared)
	assert.False(t, stepByName(t, config, "build").InputsDeclared)

	config, err = compileString(t, `{ skip_clone: true, steps: [{ name: checkout-only, image: a, commands: [x], inputs: [] }] }`)
	require.NoError(t, err)
	assert.True(t, stepByName(t, config, "checkout-only").InputsDeclared, "it says that it needs no files of others")
	assert.Empty(t, stepByName(t, config, "checkout-only").Inputs)

	_, err = compileString(t, `{ skip_clone: true, workspace: { base: /w, path: a }, steps: [{ name: build, image: a, commands: [x], inputs: [{ workflow: w, step: a, output: b, path: /etc }] }] }`)
	assert.ErrorContains(t, err, `path "/etc" is not in the workspace`)
}

func inputsOf(step *backend_types.Step) (names []string) {
	for _, in := range step.Inputs {
		name := in.Step + "/" + in.Output
		if in.Path != "" {
			name += ">" + in.Path
		}
		if in.Optional {
			name += "?"
		}
		names = append(names, name)
	}
	return names
}

// TestInputsOfEachStep: */<output> is of every other step that runs and has the output.
func TestInputsOfEachStep(t *testing.T) {
	config, err := compileString(t, `
skip_clone: true
workspace: { base: /w, path: a }
steps:
  - { name: sum, image: a, commands: [x], inputs: ['*/p', { step: c, output: p, path: q }], outputs: { p: s } }
  - { name: b, image: a, commands: [x], outputs: { p: b }, depends_on: [] }
  - { name: c, image: a, commands: [x], outputs: { p: c, o: o } }
  - { name: other, image: a, commands: [x], outputs: { o: o } }
  - { name: off, image: a, commands: [x], outputs: { p: d }, when: { event: tag } }
  - { name: last, image: a, commands: [x], outputs: { p: l }, on_finish: true }
  - { name: logs, image: a, commands: [x], inputs: [{ step: '*', output: o, optional: true }], on_finish: true }
`)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"b", "c", "other"}, {"sum"}, {"last"}, {"logs"}}, stageNames(config))
	assert.Equal(t, []string{"b/p", "c/p>a/q"}, inputsOf(stepByName(t, config, "sum")), "one it names is as named")
	assert.Equal(t, []string{"b", "c"}, stepByName(t, config, "sum").DependsOn)
	assert.Equal(t, []string{"c/o?", "other/o?"}, inputsOf(stepByName(t, config, "logs")))
}

// A step that wants files of each step does not run if none of these does, nor does one
// that wants its own then.
func TestInputsOfEachStepUnfed(t *testing.T) {
	const steps = `
skip_clone: true
steps:
  - { name: lint, image: a, commands: [x] }
  - { name: b, image: a, commands: [x], outputs: { p: b }, when: { event: tag } }
  - { name: sum, image: a, commands: [x], inputs: ['*/p'], outputs: { s: s } }
  - { name: sign, image: a, commands: [x], inputs: ['*/s'] }
  - { name: may, image: a, commands: [x], inputs: [{ step: '*', output: p, optional: true }] }
`
	config, err := compileString(t, steps)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"lint"}, {"may"}}, stageNames(config))
	may := stepByName(t, config, "may")
	assert.Empty(t, may.Inputs)
	assert.True(t, may.InputsDeclared, "in a folder of its own all the same")

	workflow, err := yaml.ParseString(steps)
	require.NoError(t, err)
	selected, err := New().Selected(workflow)
	require.NoError(t, err)
	assert.Equal(t, []Unfed{{Step: "sum", Output: "p"}, {Step: "sign", Output: "s"}}, selected.Unfed)

	_, err = compileString(t, steps+"  - { name: after, image: a, commands: [x], depends_on: [sum] }\n")
	assert.EqualError(t, err, "step 'after' depends on step 'sum', which is left out: it has the input '*/p', and no step with that output runs")
}

// TestInputsOfWorkflow: a step that names none has those of the workflow.
func TestInputsOfWorkflow(t *testing.T) {
	config, err := compileString(t, `
skip_clone: true
workspace: { base: /w, path: a }
inputs: [prepare/deps]
steps:
  - { name: prepare, image: a, commands: [x], outputs: { deps: d }, depends_on: [] }
  - { name: test, image: a, commands: [x], outputs: { r: r } }
  - { name: lint, image: a, commands: [x], inputs: [] }
  - { name: own, image: a, commands: [x], inputs: [test/r] }
  - { name: srv, image: a, commands: [x], detach: true }
  - { name: tell, image: a, commands: [x], when: { status: [success, failure] } }
  - { name: logs, image: a, commands: [x], on_finish: true }
`)
	require.NoError(t, err)
	for name, want := range map[string][]string{
		"prepare": nil, "test": {"prepare/deps"}, "lint": nil, "own": {"test/r"}, "srv": nil, "tell": {"prepare/deps?"}, "logs": {"prepare/deps?"},
	} {
		step := stepByName(t, config, name)
		assert.Equal(t, want, inputsOf(step), name)
		assert.Equal(t, name != "srv", step.InputsDeclared, name)
	}

	// the one that makes the only output of a name runs
	config, err = compileString(t, `
skip_clone: true
workspace: { base: /w, path: a }
inputs: ['*/deps']
steps:
  - { name: prepare, image: a, commands: [x], outputs: { deps: d } }
  - { name: test, image: a, commands: [x] }
`)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"prepare"}, {"test"}}, stageNames(config))
	assert.Equal(t, []string{"prepare/deps"}, inputsOf(stepByName(t, config, "test")))
}

// An error of an input the step does not show tells where it is from.
func TestInputsExplained(t *testing.T) {
	const out = "image: a, commands: [x], outputs: { p: p }"
	for name, c := range map[string]struct{ config, says string }{
		"a cycle by those of the workflow": {"inputs: [a/p, b/p]\nsteps: [{ name: a, " + out + ", depends_on: [] }, { name: b, " + out + " }]", "names no inputs, so it has '"},
		"a cycle by each step":             {"steps: [{ name: a, " + out + ", depends_on: [], inputs: ['*/p'] }, { name: b, " + out + ", inputs: ['*/p'] }]", "'*/p' of step '"},
		"one after it, of the workflow":    {"inputs: [b/p]\nsteps: [{ name: a, image: a, commands: [x] }, { name: b, " + out + " }]", "step 'a' names no inputs, so it has 'b/p' of the workflow"},
		"one after it, of each step":       {"steps: [{ name: a, image: a, commands: [x], inputs: ['*/p'] }, { name: b, " + out + " }]", "'*/p' of step 'a' is of every step"},
		"one that does not run":            {"inputs: [b/p]\nsteps: [{ name: b, " + out + ", when: { event: tag } }, { name: a, image: a, commands: [x] }]", "step 'a' names no inputs, so it has 'b/p' of the workflow"},
		"of no step":                       {"steps: [{ name: a, " + out + ", inputs: ['*/p'] }]", "no other step has such an output"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := compileString(t, "skip_clone: true\nworkspace: { base: /w, path: a }\n"+c.config)
			assert.ErrorContains(t, err, c.says)
		})
	}

	var many strings.Builder
	many.WriteString("skip_clone: true\nworkspace: { base: /w, path: a }\nsteps:\n")
	for i := range yaml_types.MaxInputs + 1 {
		fmt.Fprintf(&many, "  - { name: s%d, %s }\n", i, out)
	}
	_, err := compileString(t, many.String()+"  - { name: sum, image: a, commands: [x], inputs: ['*/p'] }\n")
	assert.ErrorContains(t, err, "more than 50 inputs")
}

// Of the workflow: one that makes the output runs without, another does not run.
func TestInputsOfWorkflowUnfed(t *testing.T) {
	workflow, err := yaml.ParseString(`
inputs: ['*/p']
steps:
  - { name: a, image: a, commands: [x], outputs: { p: a }, when: { event: tag } }
  - { name: test, image: a, commands: [x] }
  - { name: logs, image: a, commands: [x], on_finish: true }
`)
	require.NoError(t, err)
	selected, err := New().Selected(workflow)
	require.NoError(t, err)
	assert.Equal(t, []Unfed{{Step: "test", Output: "p"}}, selected.Unfed)
	require.Len(t, selected.Steps, 1)
	assert.Equal(t, "logs", selected.Steps[0].Name)
}

// Steps of one name, of which one runs, are one; those beyond the most are refused.
func TestInputsOfEachStepNamedTwice(t *testing.T) {
	config, err := compileString(t, `
skip_clone: true
workspace: { base: /w, path: a }
steps:
  - { name: b, image: a, commands: [x], outputs: { p: b }, when: { event: tag } }
  - { name: b, image: b, commands: [x], outputs: { p: b } }
  - { name: sum, image: a, commands: [x], inputs: ['*/p'] }
`)
	require.NoError(t, err)
	assert.Equal(t, []string{"b/p"}, inputsOf(stepByName(t, config, "sum")))
}

// Many steps, each with the output of each: such a config is refused in no time.
func TestInputsOfEachOfMany(t *testing.T) {
	var many strings.Builder
	many.WriteString("skip_clone: true\nworkspace: { base: /w, path: a }\nsteps:\n")
	for i := range 3000 {
		fmt.Fprintf(&many, "  - { name: s%d, image: a, commands: [x], outputs: { p: p }, inputs: ['*/p'] }\n", i)
	}
	workflow, err := yaml.ParseString(many.String())
	require.NoError(t, err)
	began := time.Now()
	_, err = New(WithPrefix("test")).Compile(workflow)
	require.ErrorContains(t, err, "more than 50 inputs")
	assert.Less(t, time.Since(began), 5*time.Second)
}
