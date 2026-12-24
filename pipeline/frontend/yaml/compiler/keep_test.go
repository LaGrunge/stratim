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
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
)

func compileKept(t *testing.T, config string, refs ...StepRef) (*backend_types.Config, error) {
	t.Helper()
	workflow, err := yaml.ParseString(config)
	require.NoError(t, err)
	return New(WithPrefix("test"), WithSteps(func(ref StepRef) bool {
		return slices.Contains(refs, ref)
	})).Compile(workflow)
}

func step(name string) StepRef { return StepRef{Kind: StepKindStep, Name: name} }

func TestCompileWithSteps(t *testing.T) {
	t.Parallel()
	const dag = `
skip_clone: true
steps:
  login: {image: a, commands: [x], depends_on: []}
  build: {image: a, commands: [x], depends_on: [login]}
  pkg: {image: a, commands: [x], depends_on: [build]}
  unit: {image: a, commands: [x], depends_on: [build]}
  mtr: {image: a, commands: [x], depends_on: [pkg]}
  report: {image: a, commands: [x], depends_on: [mtr, unit]}
`
	tests := map[string]struct {
		config string
		runs   []StepRef
		want   [][]string
		deps   map[string][]string
	}{
		"side by side though no dependency is left": {
			config: dag, runs: []StepRef{step("mtr"), step("unit")},
			want: [][]string{{"unit", "mtr"}}, deps: map[string][]string{"mtr": nil, "unit": nil},
		},
		"after what a step left out waits for": {
			config: dag, runs: []StepRef{step("login"), step("mtr"), step("report")},
			want: [][]string{{"login"}, {"mtr"}, {"report"}},
			deps: map[string][]string{"mtr": {"login"}, "report": {"mtr", "login"}},
		},
		"side by side though none depends on another": {
			config: `
skip_clone: true
steps:
  a: {image: a, commands: [x], depends_on: []}
  b: {image: a, commands: [x], depends_on: []}
  c: {image: a, commands: [x], depends_on: []}
`,
			runs: []StepRef{step("a"), step("c")}, want: [][]string{{"a", "c"}},
		},
		"none": {config: dag, want: nil},
		"one by one without depends_on, and the second of a name": {
			config: `
skip_clone: true
steps:
  - {name: build, image: a, commands: [x]}
  - {name: test, image: a, commands: [x]}
  - {name: test, image: a, commands: [x]}
  - {name: last, image: a, commands: [x]}
`,
			runs: []StepRef{{Kind: StepKindStep, Name: "test", N: 1}, step("last")},
			want: [][]string{{"test"}, {"last"}},
		},
		"each kind by itself": {
			config: `
services:
  - {name: db, image: a}
  - {name: more, image: a}
steps:
  - {name: db, image: a, commands: [x]}
  - {name: clone, image: a, commands: [x], on_finish: true}
  - {name: test, image: a, commands: [x]}
`,
			runs: []StepRef{{Kind: StepKindService, Name: "db"}, step("test"), {Kind: StepKindFinalizer, Name: "clone"}},
			want: [][]string{{"db"}, {"test"}, {"clone"}},
		},
		"the clone alone": {
			config: "steps: [{name: test, image: a, commands: [x]}]",
			runs:   []StepRef{{Kind: StepKindClone, Name: "clone"}},
			want:   [][]string{{"clone"}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			config, err := compileKept(t, tt.config, tt.runs...)
			require.NoError(t, err)
			assert.Equal(t, tt.want, stageNames(config))
			for name, deps := range tt.deps {
				assert.Equal(t, deps, stepByName(t, config, name).DependsOn, name)
			}
		})
	}
}

// What does not compile whole does not compile in part.
func TestCompileWithStepsChecksAll(t *testing.T) {
	t.Parallel()
	_, err := compileKept(t, `
skip_clone: true
steps:
  build: {image: a, commands: [x], depends_on: [gone]}
  test: {image: a, commands: [x], depends_on: []}
`, step("test"))
	require.ErrorContains(t, err, "gone")
}

// The steps work in the volume kept, and have a network of their own.
func TestCompileWithKeptVolume(t *testing.T) {
	t.Parallel()
	workflow, err := yaml.ParseString("skip_clone: true\nsteps: [{name: build, image: a, commands: [x]}]")
	require.NoError(t, err)
	for kept, want := range map[string]string{"": "test_default", "wp_x_default-2": "wp_x_default-2"} {
		config, err := New(WithPrefix("test"), WithKeptVolume(kept)).Compile(workflow)
		require.NoError(t, err)
		assert.Equal(t, want, config.Volume)
		assert.Equal(t, kept != "", config.VolumeKept)
		assert.Equal(t, "test_default", config.Network)
		assert.Equal(t, want+":", config.Stages[0].Steps[0].Volumes[0])
	}
}

// The place of a step among those of its name counts those its when leaves out.
func TestCompilePlaces(t *testing.T) {
	t.Parallel()
	const no = `, when: {evaluate: 'false'}`
	workflow, err := yaml.ParseString(`
clone: [{name: git, image: a` + no + `}, {name: git, image: a}]
services: [{name: db, image: a` + no + `}, {name: db, image: a}]
steps:
  - {name: test, image: a, commands: [x]` + no + `}
  - {name: test, image: a, commands: [x], on_finish: true}
  - {name: test, image: a, commands: [x]}
  - {name: test, image: a, commands: [x]` + no + `}
  - {name: test, image: a, commands: [x]}
`)
	require.NoError(t, err)
	config, err := New(WithPrefix("test"), WithSteps(func(ref StepRef) bool { return ref.N != 3 })).Compile(workflow)
	require.NoError(t, err)
	var refs []StepRef
	for _, stage := range config.Stages {
		for _, s := range stage.Steps {
			refs = append(refs, RefOf(s, stage.Finalizer))
		}
	}
	assert.Equal(t, []StepRef{{StepKindClone, "git", 1}, {StepKindService, "db", 1}, {StepKindStep, "test", 1}, {StepKindFinalizer, "test", 0}}, refs)
}
