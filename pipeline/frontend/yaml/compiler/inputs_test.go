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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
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
	var here []bool
	for _, in := range inputs {
		here = append(here, in.InWorkspace())
	}
	assert.Equal(t, []bool{true, false, false, false}, here)

	assert.True(t, stepByName(t, config, "test").InputsDeclared)
	assert.False(t, stepByName(t, config, "build").InputsDeclared)

	config, err = compileString(t, `{ skip_clone: true, steps: [{ name: checkout-only, image: a, commands: [x], inputs: [] }] }`)
	require.NoError(t, err)
	assert.True(t, stepByName(t, config, "checkout-only").InputsDeclared, "it says that it needs no files of others")
	assert.Empty(t, stepByName(t, config, "checkout-only").Inputs)

	_, err = compileString(t, `{ skip_clone: true, workspace: { base: /w, path: a }, steps: [{ name: build, image: a, commands: [x], inputs: [{ workflow: w, step: a, output: b, path: /etc }] }] }`)
	assert.ErrorContains(t, err, `path "/etc" is not in the workspace`)
}
