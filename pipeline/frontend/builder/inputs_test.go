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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
)

// inputsBuilder builds the workflows, pairs of a name and a config.
func inputsBuilder(workflows ...string) *PipelineBuilder {
	m := &testMetadata{pipelineEvent: "push", branch: "main"}
	b := &PipelineBuilder{GetWorkflowMetadata: m.GetWorkflowMetadata, RepoTrusted: &metadata.TrustedConfiguration{}, CompilerOptions: []compiler.Option{compiler.WithWorkspace("/w", "a")}}
	for i := 0; i < len(workflows); i += 2 {
		b.Yamls = append(b.Yamls, &YamlFile{Name: ".woodpecker/" + workflows[i] + ".yaml", Data: []byte("skip_clone: true\n" + workflows[i+1])})
	}
	return b
}

func buildInputs(t *testing.T, workflows ...string) (map[string]*Item, error) {
	t.Helper()
	items, err := inputsBuilder(workflows...).Build()
	if pipeline_errors.HasBlockingErrors(err) {
		return nil, err
	}
	of := make(map[string]*Item)
	for _, item := range items {
		of[item.Workflow.Name+item.Workflow.Environ["arch"]] = item
	}
	return of, nil
}

const (
	pkgWorkflow  = "steps: [{ name: build, image: a, commands: [x], outputs: { p: a/p } }]\n"
	testWorkflow = "steps: [{ name: test, image: a, commands: [x], inputs: [{ workflow: pkg, step: build, output: p }] }]\n"
)

// TestInputsDependOn: a workflow depends on those its steps have inputs of, though
// it does not say so.
func TestInputsDependOn(t *testing.T) {
	t.Parallel()
	items, err := buildInputs(t, "pkg", pkgWorkflow, "test", testWorkflow, "both", "depends_on: [{ name: pkg, optional: true }]\n"+testWorkflow)
	require.NoError(t, err)
	require.Len(t, items, 3)
	assert.Equal(t, constraint.DependsOn{{Name: "pkg", Implied: true}}, items["test"].DependsOn)
	assert.Equal(t, constraint.DependsOn{{Name: "pkg", Optional: true}}, items["both"].DependsOn, "as it says itself")
	assert.Empty(t, items["pkg"].DependsOn)

	// a step that does not run needs none
	items, err = buildInputs(t, "pkg", "when: { event: tag }\n"+pkgWorkflow, "test", `
steps:
  - { name: unit, image: a, commands: [x] }
  - { name: test, image: a, commands: [x], inputs: [{ workflow: pkg, step: build, output: p }], when: { event: tag } }
`)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Empty(t, items["test"].DependsOn)

	// one of a workflow that does not run does not run either, as with depends_on
	items, err = buildInputs(t, "pkg", "when: { event: tag }\n"+pkgWorkflow, "test", testWorkflow, "lint", pkgWorkflow)
	require.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Contains(t, items, "lint")
}

// TestInputsOptional: a workflow does without the files of what does not run, but not
// with a name nothing has.
func TestInputsOptional(t *testing.T) {
	t.Parallel()
	test := strings.Replace(testWorkflow, "output: p", "output: p, optional: true", 1)
	items, err := buildInputs(t, "pkg", pkgWorkflow, "test", test)
	require.NoError(t, err)
	assert.Equal(t, constraint.DependsOn{{Name: "pkg", Implied: true, Optional: true}}, items["test"].DependsOn)

	items, err = buildInputs(t, "pkg", "when: { event: tag }\n"+pkgWorkflow, "test", test)
	require.NoError(t, err)
	assert.Contains(t, items, "test", "it runs though that workflow does not")

	items, err = buildInputs(t, "pkg", "when: { event: tag }\n"+pkgWorkflow, "test", strings.TrimSuffix(testWorkflow, "]\n")+", { name: more"+strings.SplitN(test, "name: test", 2)[1])
	require.NoError(t, err)
	assert.NotContains(t, items, "test", "another step of it needs them")

	left := "steps: [{ name: lint, image: a, commands: [x] }, { name: build, image: a, commands: [x], when: { event: tag }, outputs: { p: a/p } }]\n"
	_, err = buildInputs(t, "pkg", left, "test", test)
	assert.NoError(t, err)
	_, err = buildInputs(t, "pkg", left, "test", testWorkflow)
	assert.ErrorContains(t, err, "the step does not run: its conditions")
	_, err = buildInputs(t, "pkg", pkgWorkflow, "test", strings.Replace(test, "step: build", "step: make", 1))
	assert.ErrorContains(t, err, "it has no such step")
	_, err = buildInputs(t, "pkg", left, "test", strings.Replace(test, "output: p", "output: q", 1))
	assert.ErrorContains(t, err, "the step has no such output", "of one left out too")
}

// TestInputsOptionalOfAVariant: one of a matrix that does not run leaves no files, and
// one the matrix does not have is an error.
func TestInputsOptionalOfAVariant(t *testing.T) {
	t.Parallel()
	pkg := "matrix: { arch: [arm, amd] }\nwhen: { evaluate: 'arch == \"amd\"' }\n" + pkgWorkflow
	test := func(arch, more string) string {
		return "matrix: { arch: [" + arch + "] }\n" + strings.Replace(testWorkflow, "output: p", "output: p"+more, 1)
	}
	items, err := buildInputs(t, "pkg", pkg, "test", test("arm", ", optional: true"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"arch": "arm"}, items["testarm"].Config.Stages[0].Steps[0].Inputs[0].Environ, "that which does not run")
	_, err = buildInputs(t, "pkg", pkg, "test", test("arm", ""))
	assert.ErrorContains(t, err, "of its matrix has the variables of this workflow")
	_, err = buildInputs(t, "pkg", pkg, "test", test("mips", ", optional: true"))
	assert.ErrorContains(t, err, "of its matrix has the variables of this workflow")
}

// TestInputsOfAStepLeftOut: a step the config has run, but that is not compiled, as
// it ran before, has its outputs all the same.
func TestInputsOfAStepLeftOut(t *testing.T) {
	t.Parallel()
	items, err := buildInputs(t, "pkg", "steps: [{ name: build, image: a, commands: [x], outputs: { p: a/p } }, { name: lint, image: a, commands: [x] }, { name: old, image: a, commands: [x], when: { event: tag } }]\n", "test", testWorkflow)
	require.NoError(t, err)
	pkg := items["pkg"]
	assert.Equal(t, []SelectedStep{{Name: "build", Outputs: []string{"p"}}, {Name: "lint"}}, pkg.Steps)
	pkg.Config.Stages = pkg.Config.Stages[1:] // without build
	assert.NoError(t, resolveInputs([]*Item{pkg, items["test"]}, nil))
}

// TestInputWorkflowsAsCompiled: what a workflow that is not compiled depends on is
// what it does compiled, whatever variables its conditions have.
func TestInputWorkflowsAsCompiled(t *testing.T) {
	t.Parallel()
	for _, evaluate := range []string{
		`CI_COMMIT_BRANCH == "main"`, `CI_COMMIT_BRANCH == "other"`, `GLOBAL == "g"`, `GLOBAL == "x"`, `arch == "arm"`, `arch == "amd"`, `MORE == "m"`, `NONE == ""`,
	} {
		b := inputsBuilder("pkg", pkgWorkflow, "test", "matrix: { arch: [arm] }\nsteps: [{ name: unit, image: a, commands: [x] }, { name: test, image: a, commands: [x], when: { evaluate: '"+evaluate+"' }, inputs: [{ workflow: pkg, step: build, output: p }] }]\n")
		b.Envs, b.AdditionalEnvs = map[string]string{"GLOBAL": "g"}, map[string]string{"MORE": "m"}
		all, err := b.Build()
		require.False(t, pipeline_errors.HasBlockingErrors(err), "%s: %v", evaluate, err)
		b.SelectedWorkflow = "test"
		read, err := b.Build() // reads what the test workflow depends on alone
		require.False(t, pipeline_errors.HasBlockingErrors(err), "%s: %v", evaluate, err)
		needs := 0
		for _, item := range all {
			needs += len(item.DependsOn)
		}
		assert.Len(t, read, 1+needs, evaluate)
	}
}

func TestInputsCycle(t *testing.T) {
	t.Parallel()
	back := func(more, name string) string {
		return more + "steps: [{ name: build, image: a, commands: [x], outputs: { p: a/p }, inputs: [{ workflow: " + name + ", step: build, output: p }] }]\n"
	}
	_, err := buildInputs(t, "pkg", back("", "test"), "test", back("", "pkg"))
	assert.ErrorContains(t, err, "workflows wait for each other, by depends_on or inputs, and none can start: pkg -> test -> pkg")
	_, err = buildInputs(t, "pkg", "depends_on: [mid]\n"+pkgWorkflow, "mid", "depends_on: [test]\n"+pkgWorkflow, "test", back("", "pkg"))
	assert.ErrorContains(t, err, "mid -> test -> pkg -> mid")
	_, err = buildInputs(t, "a", "depends_on: [b]\n"+pkgWorkflow, "b", "depends_on: [a]\n"+pkgWorkflow)
	assert.ErrorContains(t, err, "a -> b -> a")
	_, err = buildInputs(t, "pkg", pkgWorkflow, "a", back("", "pkg"), "b", back("depends_on: [a]\n", "pkg"))
	assert.NoError(t, err)
}

func TestInputsSelected(t *testing.T) {
	t.Parallel()
	b := inputsBuilder("pkg", pkgWorkflow, "test", testWorkflow, "tagged", `
steps:
  - { name: unit, image: a, commands: [x] }
  - { name: test, image: a, commands: [x], inputs: [{ workflow: pkg, step: build, output: p }], when: { event: tag } }
`)
	for selected, want := range map[string]int{"test": 2, "tagged": 1} {
		b.SelectedWorkflow = selected
		items, err := b.Build()
		require.False(t, pipeline_errors.HasBlockingErrors(err), "%v", err)
		assert.Len(t, items, want, selected)
	}
	b.SelectedWorkflow, b.ListOnly = "", true
	items, err := b.Build()
	require.False(t, pipeline_errors.HasBlockingErrors(err), "%v", err)
	require.Len(t, items, 3)
	for _, item := range items {
		if item.Workflow.Name == "test" {
			assert.Equal(t, []string{"pkg"}, item.DependsOn.Names())
		}
	}
}

func TestInputsOfMatrix(t *testing.T) {
	t.Parallel()
	items, err := buildInputs(t,
		"pkg", "matrix: { arch: [arm, amd] }\n"+pkgWorkflow,
		"test", "matrix: { arch: [amd, arm], db: [x] }\n"+testWorkflow,
	)
	require.NoError(t, err)
	require.Len(t, items, 4)
	for _, arch := range []string{"arm", "amd"} {
		assert.Equal(t, map[string]string{"arch": arch}, stepsByName([]*Item{items["test"+arch]})["test"].Inputs[0].Environ)
	}

	for want, workflows := range map[string][2]string{
		"more than one of its matrix has the variables of this workflow": {"matrix: { arch: [arm, amd] }\n" + pkgWorkflow, testWorkflow},
		"none of the 2 of its matrix has the variables of this workflow": {"matrix: { arch: [arm, amd] }\n" + pkgWorkflow, "matrix: { arch: [risc] }\n" + testWorkflow},
		"it has no such step":                        {"steps: [{ name: make, image: a, commands: [x] }]\n", testWorkflow},
		"the step has no such output":                {"steps: [{ name: build, image: a, commands: [x], outputs: { q: a/p } }]\n", testWorkflow},
		"more than one step has the name":            {"steps: [{ name: build, image: a, commands: [x], outputs: { p: a/p } }, { name: build, image: a, commands: [x] }]\n", testWorkflow},
		"the workflow does not run in this pipeline": {"when: { event: tag }\n" + pkgWorkflow, "depends_on: [{ name: pkg, optional: true }]\n" + testWorkflow},
	} {
		_, err := buildInputs(t, "pkg", workflows[0], "test", workflows[1])
		assert.ErrorContains(t, err, "workflow 'test': step 'test': input 'build/p' of workflow 'pkg': "+want)
	}
	_, err = buildInputs(t, "other", pkgWorkflow, "test", testWorkflow)
	assert.ErrorContains(t, err, "workflow 'test': a step has an input of workflow 'pkg', and there is no such workflow")
	_, err = buildInputs(t, "pkg", testWorkflow)
	assert.ErrorContains(t, err, "is of this workflow: leave `workflow` out")
}

// A step left out for want of inputs is told of: its conditions do not show it.
func TestInputsOfEachStepWarn(t *testing.T) {
	t.Parallel()
	items, err := inputsBuilder("pkg", `
steps:
  - { name: lint, image: a, commands: [x] }
  - { name: build, image: a, commands: [x], outputs: { p: a/p }, when: { event: tag } }
  - { name: sum, image: a, commands: [x], inputs: ['*/p'] }
`).Build()
	require.Len(t, items, 1)
	require.False(t, pipeline_errors.HasBlockingErrors(err))
	assert.ErrorContains(t, err, "workflow 'pkg': step 'sum' does not run: it has the input '*/p'")
	assert.Len(t, items[0].Steps, 1)
	assert.Len(t, items[0].LeftOut, 2)

	items, err = inputsBuilder("pkg", `
steps:
  - { name: build, image: a, commands: [x], outputs: { p: a/p }, when: { event: tag } }
  - { name: sum, image: a, commands: [x], inputs: ['*/p'] }
`).Build()
	assert.Empty(t, items)
	assert.ErrorContains(t, err, "step 'sum' does not run", "nothing else tells why there is no workflow")
}

// A jsonnet config is read another way than YAML: the steps have the same inputs.
func TestInputsOfWorkflowJsonnet(t *testing.T) {
	t.Parallel()
	b := inputsBuilder()
	b.Yamls = []*YamlFile{{Name: ".woodpecker/w.jsonnet", Data: []byte(`{
  skip_clone: true,
  inputs: ['prepare/d'],
  steps: [
    { name: 'prepare', image: 'a', commands: ['x'], outputs: { d: 'd' } },
    { name: 'test', image: 'a', commands: ['x'] },
    { name: 'sum', image: 'a', commands: ['x'], inputs: ['*/d'] },
  ],
}`)}}
	items, err := b.Build()
	require.False(t, pipeline_errors.HasBlockingErrors(err), "%v", err)
	require.Len(t, items, 1)
	require.Len(t, items[0].Config.Stages, 3)
	for _, stage := range items[0].Config.Stages {
		step := stage.Steps[0]
		assert.True(t, step.InputsDeclared, step.Name)
		if step.Name == "prepare" {
			assert.Empty(t, step.Inputs)
			continue
		}
		require.Len(t, step.Inputs, 1, step.Name)
		assert.Equal(t, "prepare", step.Inputs[0].Step)
		assert.Equal(t, step.Name == "test", step.Inputs[0].Default)
	}
}
