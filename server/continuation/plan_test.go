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
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	go_yaml "go.yaml.in/yaml/v4"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/inputs"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
)

func compile(t *testing.T, config string) []Step {
	t.Helper()
	workflow, err := yaml.ParseString(config)
	require.NoError(t, err)
	compiled, err := compiler.New(compiler.WithPrefix("wp"), compiler.WithWorkspaceFromURL("/woodpecker", "https://git.example/o/r")).Compile(workflow)
	require.NoError(t, err)
	return StepsOf(&builder.Item{Config: compiled}, "docker.io/woodpeckerci/plugin-git")
}

// The rows of the steps as they ran, by the states of their names: a tilde after
// one tells that its failure is ignored, an exclamation mark that it did not start.
func rows(steps []Step, states map[string]string) []*model.Step {
	var list []*model.Step
	for i, s := range steps {
		state, ok := states[s.Name]
		if !ok {
			state = "success"
		}
		if state == "" {
			continue // no row
		}
		row := &model.Step{ID: int64(100 + i), PID: i + 1, Name: s.Name, N: s.N, Started: 1, Finished: 2, Finalizer: s.Kind == compiler.StepKindFinalizer}
		switch s.Kind {
		case compiler.StepKindClone:
			row.Type = model.StepTypeClone
		case compiler.StepKindService:
			row.Type = model.StepTypeService
		}
		if strings.HasSuffix(state, "~") {
			row.Failure = model.FailureIgnore
		}
		if strings.HasSuffix(state, "!") {
			row.Started = 0
		}
		row.State = model.StatusValue(strings.TrimRight(state, "~!"))
		if row.State == model.StatusSkipped {
			row.Started = 0
		}
		list = append(list, row)
	}
	return list
}

// ranIn is how the steps ran, as rows has them, in a workflow that failed.
func ranIn(steps []Step, states map[string]string) map[compiler.StepRef]ran.Run {
	return ran.Runs(&model.Workflow{State: model.StatusFailure, BuiltCommit: aCommit}, 7, rows(steps, states))
}

// aCommit is the one the clones of the tests leave.
var aCommit = strings.Repeat("a", 40)

func told(w *Workflow) []string {
	var is []string
	for _, d := range w.Steps {
		line := fmt.Sprintf("%s %s %s", d.Name, d.Action, d.Code)
		if d.Of != "" {
			line += " " + d.Of
		}
		if d.OnlyOnFailure {
			line += " ?"
		}
		is = append(is, line)
	}
	return is
}

// asks for the steps by name.
func asks(names ...string) Asks {
	return func(ref compiler.StepRef) bool { return slices.Contains(names, ref.Name) }
}

const (
	// The packages of a build, in two steps, where they were and elsewhere.
	brought = `
steps:
  lint: {image: a, commands: [x], depends_on: []}
  build: {image: a, commands: [x], depends_on: [], outputs: {packages: out}}
  docs: {image: a, commands: [x], depends_on: [], inputs: [{step: build, output: packages}]}
  test: {image: a, commands: [x], depends_on: [], inputs: [{step: build, output: packages, path: in}]}
`
	// A build, its tests one after another, each with its logs.
	building = `
steps:
  submodules: {image: a, commands: [x], depends_on: []}
  build: {image: a, commands: [x], depends_on: [submodules]}
  pkg: {image: a, commands: [x], depends_on: [build]}
  publish: {image: s3, settings: {a: b}, depends_on: [pkg]}
  unit: {image: a, commands: [x], depends_on: [build]}
  smoke: {image: a, commands: [x], depends_on: [publish]}
  smokelog: {image: a, commands: [x], depends_on: [smoke], when: {status: [success, failure]}}
  mtr: {image: a, commands: [x], depends_on: [smoke]}
  mtrlog: {image: a, commands: [x], depends_on: [mtr], when: {status: [success, failure]}}
  alarm: {image: a, commands: [x], depends_on: [mtr], when: {status: failure}}
`
	finalized = "skip_clone: true\nsteps: [{name: a, image: i, commands: [x]}, {name: clean, image: i, commands: [x], on_finish: true}]"
	// The same after two steps.
	finalizedAfter = "skip_clone: true\nsteps: [{name: a, image: i, commands: [x]}, {name: b, image: i, commands: [x], outputs: {r: o}}, {name: clean, image: i, commands: [x], on_finish: true}]"
	// What looks at the machine after a failure too, and what does not.
	collected = `
skip_clone: true
steps:
  - {name: a, image: i, commands: [x]}
  - {name: b, image: i, commands: [x]}
  - {name: log, image: i, commands: [x], when: {status: [success, failure]}}
  - {name: tell, image: i, commands: [x], when: {status: [success, failure]}, on_restart: alone}
`
	published = `
skip_clone: true
steps:
  a: {image: i, commands: [x], depends_on: []}
  b: {image: i, commands: [x], depends_on: [a]}
  log: {image: i, commands: [x], depends_on: [b], when: {status: [success, failure]}, outputs: {l: o}}
  publish: {image: i, commands: [x], depends_on: [log], when: {status: [success, failure]}, inputs: [log/l]}
`
	oneByOne = `
skip_clone: true
steps:
  - {name: a, image: i, commands: [x]}
  - {name: b, image: i, commands: [x]}
  - {name: c, image: i, commands: [x]}
`
	oneByOneCloned = "steps: [{name: a, image: i, commands: [x]}, {name: b, image: i, commands: [x]}, {name: c, image: i, commands: [x]}]"
)

func TestPlan(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		config string
		states map[string]string
		// credited are the steps that passed in a run before.
		credited []string
		asks     Asks
		// prepare are the steps with on_restart: run.
		prepare []string
		// silent are those that do not name their inputs, all others do.
		silent []string
		want   []string
		from   string
		whole  string
		mind   []string
		files  Files
	}{
		"files of a credited step are gone that a step to run has as input": {
			config: brought, states: map[string]string{"test": "failure"}, from: "build",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"clone run clone", "lint credit passed", "build run files_gone test", "docs run after build", "test run failed"},
		},
		"nor are files kept of a failure that is ignored": {
			config: brought, states: map[string]string{"test": "failure", "build": "failure~"}, from: "build",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "it is not kept after the outcome the step had"}},
			want:  []string{"clone run clone", "lint credit passed", "build run files_gone test", "docs run after build", "test run failed"},
		},
		"a finalizer has them as input": {
			config: "skip_clone: true\nsteps: [{name: build, image: i, commands: [x], outputs: {packages: out}}, {name: test, image: i, commands: [x]}, {name: publish, image: i, commands: [x], on_finish: true, inputs: [build/packages]}]",
			states: map[string]string{"test": "failure"}, from: "build",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"build run files_gone publish", "test run failed", "publish run finalizer"},
		},
		"one that runs for its files needs those of another": {
			config: "skip_clone: true\nsteps: [{name: build, image: i, commands: [x], depends_on: [], outputs: {p: out}}, {name: pack, image: i, commands: [x], depends_on: [], inputs: [build/p], outputs: {q: out}}, {name: test, image: i, commands: [x], depends_on: [], inputs: [pack/q]}]",
			states: map[string]string{"test": "failure"}, from: "build",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "p"}: "its files expired", {Step: "pack", Name: "q"}: "its files expired"}},
			want:  []string{"build run files_gone pack", "pack run files_gone test", "test run failed"},
		},
		"by a path of its own": {
			config: "skip_clone: true\nsteps: [{name: build, image: i, commands: [x], outputs: {packages: out}}, {name: test, image: i, commands: [x], inputs: [{step: build, output: packages, path: in}]}]",
			states: map[string]string{"test": "failure"}, from: "build",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"build run files_gone test", "test run failed"},
		},
		"an optional one has no step run again": {
			config: "skip_clone: true\nsteps: [{name: build, image: i, commands: [x], outputs: {packages: out}}, {name: test, image: i, commands: [x], inputs: [{step: build, output: packages, path: in, optional: true}]}]",
			states: map[string]string{"test": "failure"}, from: "test",
			files: Files{Gone: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"build credit passed", "test run failed"},
			mind:  []string{"optional_gone test"},
		},
		"what took a file, if there was one, runs after what makes it": {
			config: `
skip_clone: true
steps:
  build: {image: i, commands: [x], depends_on: [], outputs: {packages: out}}
  test: {image: i, commands: [x], depends_on: [], when: {status: [success, failure]}, inputs: [{step: build, output: packages, path: in, optional: true}]}
`,
			states: map[string]string{"build": "failure"}, from: "build",
			want: []string{"build run failed", "test run after build"},
		},
		"those of another output are not needed": {
			config: brought, states: map[string]string{"test": "failure"}, from: "test",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "logs"}: "its files expired"}},
			want:  []string{"clone run clone", "lint credit passed", "build credit passed", "docs credit passed", "test run failed"},
		},
		"nor are they by a step that is credited": {
			config: brought, states: map[string]string{"lint": "failure"}, from: "lint",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"clone run clone", "lint run failed", "build credit passed", "docs credit passed", "test credit passed"},
		},
		"a step is brought them though they are of its workflow, and go where they were": {
			config: brought, states: map[string]string{"docs": "failure"}, from: "build",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"clone run clone", "lint credit passed", "build run files_gone docs", "docs run failed", "test run after build"},
		},
		"another workflow has them as input": {
			config: brought, states: map[string]string{"lint": "failure"}, from: "lint",
			files: Files{
				Lack:   map[Output]string{{Step: "build", Name: "packages"}: "its files expired"},
				Wanted: map[Output]string{{Step: "build", Name: "packages"}: "deploy", {Step: "lint", Name: "report"}: "deploy"},
			},
			want: []string{"clone run clone", "lint run failed", "build run files_gone deploy", "docs run after build", "test run after build"},
		},
		"a late test failed": {
			config: building, states: map[string]string{"mtr": "failure"}, from: "mtr",
			// what passed need not name anything
			silent: []string{"submodules", "build", "pkg", "publish", "unit", "smoke", "smokelog"},
			want: []string{
				"clone run clone", "submodules credit passed", "build credit passed", "pkg credit passed", "unit credit passed",
				"publish credit passed", "smoke credit passed", "smokelog credit passed", "mtr run failed", "mtrlog run after mtr", "alarm run after mtr ?",
			},
		},
		"a late test failed, and does not tell what it needs": {
			config: building, states: map[string]string{"mtr": "failure"}, from: "clone",
			silent: []string{"build", "mtr", "alarm"}, whole: "undeclared mtr and alarm", mind: []string{"add_inputs mtr", "add_inputs alarm"},
			want: []string{
				"clone run whole", "submodules run whole", "build run whole", "pkg run whole", "unit run whole",
				"publish run whole", "smoke run whole", "smokelog run whole", "mtr run whole", "mtrlog run whole", "alarm run whole ?",
			},
		},
		"nothing is credited that it could miss": {
			config: oneByOne, states: map[string]string{"a": "failure", "b": "skipped", "c": "skipped"}, from: "a",
			silent: []string{"a", "b", "c"},
			want:   []string{"a run failed", "b run not_run", "c run not_run"},
		},
		"a test beside the others failed": {
			config: building, states: map[string]string{"unit": "timeout", "smoke": "skipped", "smokelog": "skipped", "mtr": "canceled!", "mtrlog": "skipped", "alarm": "skipped"},
			from: "unit",
			want: []string{
				"clone run clone", "submodules credit passed", "build credit passed", "pkg credit passed", "unit run failed",
				"publish credit passed", "smoke run not_run", "smokelog run not_run", "mtr run not_run", "mtrlog run not_run", "alarm run after mtr ?",
			},
		},
		"without depends_on, all below": {
			config: oneByOne, states: map[string]string{"b": "failure", "c": "skipped"}, from: "b",
			want: []string{"a credit passed", "b run failed", "c run not_run"},
		},
		"a failure ignored is no reason, nor in doubt when it could not start": {
			config: oneByOne, states: map[string]string{"a": "failure~", "b": "error~", "c": "failure"}, from: "b",
			want: []string{"a credit ignored", "b run failed", "c run failed"},
		},
		"one that runs beside": {
			config: `
skip_clone: true
services: [{name: db, image: i}]
steps:
  - {name: serve, image: i, detach: true}
  - {name: fill, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
`,
			states: map[string]string{"test": "failure", "db": "killed", "serve": "killed"}, from: "test",
			silent: []string{"db", "serve", "fill"},
			want:   []string{"db run beside", "serve run beside", "fill credit passed", "test run failed"},
			mind:   []string{"checkout_only db", "checkout_only serve"},
		},
		"the config prepares the service again": {
			config: `
skip_clone: true
services: [{name: db, image: i}]
steps:
  - {name: build, image: i, commands: [x]}
  - {name: fill, image: i, commands: [x]}
  - {name: lint, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
`,
			prepare: []string{"fill"}, states: map[string]string{"test": "failure"}, from: "test",
			want: []string{"db run beside", "build credit passed", "fill run asked", "lint credit passed", "test run failed"},
			mind: []string{"checkout_only db"},
		},
		"what prepares names its inputs too": {
			config: oneByOne, prepare: []string{"a"}, silent: []string{"a"}, states: map[string]string{"c": "failure"}, from: "a",
			whole: "undeclared a", mind: []string{"add_inputs a"},
			want: []string{"a run whole", "b run whole", "c run whole"},
		},
		"a finalizer alone failed": {
			config: finalized, states: map[string]string{"clean": "failure"}, from: "a",
			whole: "finalizer_failed clean", mind: []string{"judges clean"},
			want: []string{"a run whole", "clean run whole"},
		},
		"a finalizer failed beside a test": {
			config: finalizedAfter, states: map[string]string{"b": "failure", "clean": "timeout"}, from: "a",
			whole: "finalizer_failed clean", mind: []string{"judges clean"},
			want: []string{"a run whole", "b run whole", "clean run whole"},
		},
		"a finalizer was stopped before it started": {
			config: finalizedAfter, states: map[string]string{"b": "killed", "clean": "canceled!"}, from: "a",
			whole: "finalizer_failed clean", mind: []string{"judges clean"},
			want: []string{"a run whole", "b run whole", "clean run whole"},
		},
		"a finalizer passed": {
			config: finalizedAfter, states: map[string]string{"b": "failure"}, from: "b",
			want: []string{"a credit passed", "b run failed", "clean run finalizer"},
		},
		"the failure of a finalizer is ignored": {
			config: finalizedAfter, states: map[string]string{"b": "failure", "clean": "failure~"}, from: "b",
			want: []string{"a credit passed", "b run failed", "clean run finalizer"},
		},
		"a finalizer failed that needs nothing of the steps": {
			config: strings.Replace(finalizedAfter, "on_finish: true", "on_finish: true, on_restart: alone", 1), states: map[string]string{"clean": "failure"},
			want: []string{"a credit passed", "b credit passed", "clean run finalizer"},
		},
		"a finalizer failed that names the step it looks at": {
			config: strings.Replace(finalizedAfter, "on_finish: true", "on_finish: true, depends_on: [b]", 1), states: map[string]string{"clean": "failure"},
			from: "b", mind: []string{"judges clean"},
			want: []string{"a credit passed", "b run judged clean", "clean run finalizer"},
		},
		"it was stopped, as that step was": {
			config: strings.Replace(finalizedAfter, "on_finish: true", "on_finish: true, depends_on: [b]", 1), states: map[string]string{"b": "killed", "clean": "canceled!"},
			from: "b",
			want: []string{"a credit passed", "b run failed", "clean run finalizer"},
		},
		"a finalizer failed that is brought their files": {
			config: strings.Replace(finalizedAfter, "on_finish: true", "on_finish: true, inputs: [{step: b, output: r, optional: true}]", 1), states: map[string]string{"clean": "failure"},
			want: []string{"a credit passed", "b credit passed", "clean run finalizer"},
		},
		"the step that collects the logs failed": {
			config: building, states: map[string]string{"mtrlog": "failure"}, from: "mtr", mind: []string{"judges mtrlog"},
			want: []string{
				"clone run clone", "submodules credit passed", "build credit passed", "pkg credit passed", "unit credit passed",
				"publish credit passed", "smoke credit passed", "smokelog credit passed", "mtr run judged mtrlog", "mtrlog run failed", "alarm credit passed ?",
			},
		},
		"it was canceled before it started": {
			config: building, states: map[string]string{"mtrlog": "canceled!"}, from: "mtr", mind: []string{"judges mtrlog"},
			want: []string{
				"clone run clone", "submodules credit passed", "build credit passed", "pkg credit passed", "unit credit passed",
				"publish credit passed", "smoke credit passed", "smokelog credit passed", "mtr run judged mtrlog", "mtrlog run not_run", "alarm credit passed ?",
			},
		},
		"it failed beside its test": {
			config: building, states: map[string]string{"mtr": "failure", "mtrlog": "failure"}, from: "mtr",
			want: []string{
				"clone run clone", "submodules credit passed", "build credit passed", "pkg credit passed", "unit credit passed",
				"publish credit passed", "smoke credit passed", "smokelog credit passed", "mtr run failed", "mtrlog run failed", "alarm run after mtr ?",
			},
		},
		"the failure of the logs is ignored": {
			config: building, states: map[string]string{"unit": "failure", "mtrlog": "failure~"}, from: "unit",
			want: []string{
				"clone run clone", "submodules credit passed", "build credit passed", "pkg credit passed", "unit run failed",
				"publish credit passed", "smoke credit passed", "smokelog credit passed", "mtr credit passed", "mtrlog credit ignored", "alarm credit passed ?",
			},
		},
		"without dependencies it may look at all before it": {
			config: collected, states: map[string]string{"log": "failure"}, from: "a", mind: []string{"judges log"},
			want: []string{"a run judged log", "b run judged log", "log run failed", "tell run after log"},
		},
		"it is asked for": {
			config: collected, states: map[string]string{"tell": "failure"}, asks: asks("log"), from: "a", mind: []string{"judges log"},
			want: []string{"a run judged log", "b run judged log", "log run asked", "tell run failed"},
		},
		"one that needs nothing of the others runs alone": {
			config: collected, states: map[string]string{"tell": "failure"}, from: "tell",
			want: []string{"a credit passed", "b credit passed", "log credit passed", "tell run failed"},
		},
		"one that publishes what it is brought": {
			config: published, states: map[string]string{"publish": "failure"}, from: "publish",
			want: []string{"a credit passed", "b credit passed", "log credit passed", "publish run failed"},
		},
		"the files it is to be brought are gone, with the machine they were on": {
			config: published, states: map[string]string{"publish": "failure"}, from: "b",
			files: Files{Lack: map[Output]string{{Step: "log", Name: "l"}: "its files expired"}}, mind: []string{"judges log"},
			want: []string{"a credit passed", "b run judged log", "log run files_gone publish", "publish run failed"},
		},
		"a service it looks at starts in every run": {
			config: `
skip_clone: true
steps:
  a: {image: i, commands: [x], depends_on: []}
  srv: {image: i, commands: [x], detach: true, depends_on: [a], when: {status: [success, failure]}}
  log: {image: i, commands: [x], depends_on: [srv], when: {status: [success, failure]}}
`,
			states: map[string]string{"log": "failure"}, from: "log", mind: []string{"checkout_only srv"},
			want: []string{"a credit passed", "srv run beside", "log run failed"},
		},
		"one after another that look at the machine": {
			config: `
skip_clone: true
steps:
  a: {image: i, commands: [x], depends_on: []}
  log: {image: i, commands: [x], depends_on: [a], when: {status: [success, failure]}}
  check: {image: i, commands: [x], depends_on: [log], when: {status: [success, failure]}}
`,
			states: map[string]string{"check": "failure"}, from: "a", mind: []string{"judges log", "judges check"},
			want: []string{"a run judged log", "log run judged check", "check run failed"},
		},
		"a finalizer names its inputs too": {
			config: strings.Replace(finalizedAfter, "on_finish: true", "on_finish: true, on_restart: alone", 1), states: map[string]string{"clean": "failure"}, silent: []string{"clean"}, from: "a",
			whole: "undeclared clean", mind: []string{"add_inputs clean"},
			want: []string{"a run whole", "b run whole", "clean run whole"},
		},
		"what it may look at does not tell what it needs": {
			config: published, states: map[string]string{"log": "failure"}, silent: []string{"b"}, from: "a",
			whole: "undeclared b", mind: []string{"add_inputs b", "judges log"},
			want: []string{"a run whole", "b run whole", "log run whole", "publish run whole"},
		},
		"one that runs only after a failure does not look at the others": {
			config: `
skip_clone: true
steps:
  a: {image: i, commands: [x], depends_on: []}
  b: {image: i, commands: [x], depends_on: []}
  alarm: {image: i, commands: [x], depends_on: [a, b], when: {status: failure}}
  log: {image: i, commands: [x], depends_on: [b], when: {status: [success, failure]}}
`,
			states: map[string]string{"a": "failure", "alarm": "failure"}, from: "a",
			want: []string{"a run failed", "b credit passed", "alarm run failed ?", "log credit passed"},
		},
		"what did not run as nothing failed does not for the logs": {
			config: `
skip_clone: true
steps:
  a: {image: i, commands: [x], depends_on: []}
  alarm: {image: i, commands: [x], depends_on: [a], when: {status: failure}}
  log: {image: i, commands: [x], depends_on: [alarm], when: {status: [success, failure]}}
`,
			states: map[string]string{"alarm": "skipped", "log": "failure"}, from: "log",
			want: []string{"a credit passed", "alarm skip when ?", "log run failed"},
		},
		"a finalizer was left out": {
			config: strings.Replace(finalizedAfter, "on_finish: true", "on_finish: true, when: {status: success}", 1),
			states: map[string]string{"b": "failure", "clean": "skipped"}, from: "b",
			want: []string{"a credit passed", "b run failed", "clean run finalizer"},
		},
		"no step failed, nor its finalizer": {
			config: finalized, whole: "unknown", from: "a",
			want: []string{"a run whole", "clean run whole"},
		},
		"no step failed, but its service was stopped": {
			config: "skip_clone: true\nservices: [{name: db, image: i}]\nsteps: [{name: a, image: i, commands: [x]}]",
			states: map[string]string{"db": "killed"}, whole: "unknown", from: "a",
			want: []string{"db run whole", "a run whole"},
		},
		"no step failed": {
			config: oneByOne, whole: "unknown", from: "a",
			want: []string{"a run whole", "b run whole", "c run whole"},
		},
		"an ignored failure of its own time": {
			config: oneByOne, states: map[string]string{"a": "timeout~", "b": "failure"}, from: "b",
			want: []string{"a credit ignored", "b run failed", "c run after b"},
		},
		"only a finalizer has a dependency": {
			config: `
skip_clone: true
steps:
  - {name: a, image: i, commands: [x]}
  - {name: b, image: i, commands: [x]}
  - {name: logs, image: i, commands: [x], on_finish: true}
  - {name: clean, image: i, commands: [x], on_finish: true, depends_on: [logs]}
`,
			states: map[string]string{"a": "failure", "b": "success"}, from: "a",
			want: []string{"a run failed", "b run after a", "logs run finalizer", "clean run finalizer"},
		},
		"asked to run, but after one that failed": {
			config: oneByOne, states: map[string]string{"a": "failure"}, from: "a",
			asks: asks("b"),
			want: []string{"a run failed", "b run after a", "c run after b"},
		},
		"one only for a failure is not run for what comes after": {
			config: `
skip_clone: true
steps:
  test: {image: i, commands: [x], depends_on: []}
  other: {image: i, commands: [x], depends_on: []}
  mark: {image: i, commands: [x], depends_on: [other], when: {status: failure}}
  last: {image: i, commands: [x], depends_on: [mark, test], when: {status: [success, failure]}}
`,
			states: map[string]string{"test": "failure"}, from: "test",
			want: []string{"test run failed", "other credit passed", "mark credit passed ?", "last run after test"},
		},
		"the clone failed": {
			config: "steps: [{name: a, image: i, commands: [x]}]", states: map[string]string{"clone": "failure", "a": "skipped"},
			whole: "clone_failed", from: "clone",
			want: []string{"clone run whole", "a run whole"},
		},
		"the clone failed of a restart, whose steps passed before": {
			config: oneByOneCloned, states: map[string]string{"clone": "failure", "b": "skipped", "c": "skipped"}, from: "b",
			credited: []string{"a"},
			want:     []string{"clone run clone", "a credit passed", "b run not_run", "c run not_run"},
		},
		"the clone alone failed": {
			config: oneByOneCloned, states: map[string]string{"clone": "failure"}, credited: []string{"a", "b", "c"},
			want: []string{"clone run clone", "a credit passed", "b credit passed", "c credit passed"},
		},
		"what ran after a clone that failed had no checkout": {
			config: oneByOneCloned, states: map[string]string{"clone": "failure", "b": "failure~", "c": "skipped"}, credited: []string{"a"}, from: "b",
			want: []string{"clone run clone", "a credit passed", "b run clone_failed", "c run not_run"},
		},
		"nothing but that passed": {
			config: oneByOneCloned, states: map[string]string{"clone": "killed", "a": "success", "b": "skipped", "c": "skipped"}, from: "clone",
			whole: "clone_failed", want: []string{"clone run whole", "a run whole", "b run whole", "c run whole"},
		},
		"a new step": {
			config: oneByOne, states: map[string]string{"b": "", "c": "failure"}, from: "b",
			want: []string{"a credit passed", "b run new", "c run failed"},
		},
		"one asked for does not have those after it run": {
			config: oneByOne, states: map[string]string{"c": "failure"}, from: "c",
			asks: asks("a"),
			want: []string{"a run asked", "b credit passed", "c run failed"},
		},
		"what takes the files of one asked for runs on the new ones, and what is after it": {
			config: brought, states: map[string]string{"docs": "failure"}, from: "docs", asks: asks("build"),
			want: []string{"clone run clone", "lint credit passed", "build run asked", "docs run failed", "test run after build"},
		},
		"two that prepare, one after the other": {
			config: oneByOne, prepare: []string{"a", "b"}, states: map[string]string{"c": "failure"}, from: "c",
			want: []string{"a run asked", "b run asked", "c run failed"},
		},
		"the config asks for it only before one that runs": {
			config: `
skip_clone: true
steps:
  login: {image: i, commands: [x], depends_on: []}
  other: {image: i, commands: [x], depends_on: []}
  build: {image: i, commands: [x], depends_on: [login]}
  test: {image: i, commands: [x], depends_on: [build]}
`,
			prepare: []string{"login", "other"},
			states:  map[string]string{"test": "failure"}, from: "test",
			want: []string{"login run asked", "other credit passed", "build credit passed", "test run failed"},
		},
		"a mark of the failure stays": {
			config: `
skip_clone: true
steps:
  test: {image: i, commands: [x], depends_on: []}
  other: {image: i, commands: [x], depends_on: []}
  mark: {image: i, commands: [x], depends_on: [other], when: {status: failure}}
  more: {image: i, commands: [x], depends_on: [other], when: {status: failure}}
`,
			states: map[string]string{"test": "failure", "more": "skipped"}, from: "test",
			want: []string{"test run failed", "other credit passed", "mark credit passed ?", "more skip when ?"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			steps := compile(t, tt.config)
			for i := range steps {
				if slices.Contains(tt.prepare, steps[i].Name) {
					steps[i].OnRestart = yaml_types.OnRestartRun
				}
				steps[i].Declared = !slices.Contains(tt.silent, steps[i].Name)
			}
			before := ranIn(steps, tt.states)
			for ref, r := range before {
				r.Credited = slices.Contains(tt.credited, ref.Name)
				before[ref] = r
			}
			w := Plan(steps, before, tt.asks, tt.files)
			assert.Equal(t, tt.want, told(w))
			assert.Equal(t, tt.from, w.From)
			whole := ""
			if w.Whole != nil {
				whole = strings.TrimSpace(string(w.Whole.Code) + " " + inputs.List(w.Whole.Of))
			}
			assert.Equal(t, tt.whole, whole)
			var mind []string
			for _, n := range w.Mind {
				assert.Contains(t, n.Text, n.Step)
				mind = append(mind, string(n.Code)+" "+n.Step)
			}
			assert.Equal(t, tt.mind, mind)
			for _, d := range w.Steps {
				assert.NotEmpty(t, d.Why, d.Name)
				assert.Equal(t, d.Action == Run, w.Runs(d.StepRef), d.Name)
			}
		})
	}
}

// What to add is told of each step that has to run and does not name its inputs.
func TestAddInputs(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
steps:
  build: {image: i, commands: [x], depends_on: [], outputs: {packages: out, logs: log}}
  "a:b": {image: i, commands: [x], depends_on: [], outputs: {report: r}}
  smoke: {image: i, commands: [x], depends_on: [build]}
  unit: {image: i, commands: [x], depends_on: [build, "a:b", smoke]}
  mtr: {image: i, commands: [x], depends_on: [smoke]}
  mtrlog: {image: i, commands: [x], depends_on: [build], when: {status: [success, failure]}}
  told: {image: i, commands: [x], depends_on: [smoke], inputs: []}
  first: {image: i, commands: [x], depends_on: []}
  clean: {image: i, commands: [x], on_finish: true}
`)
	w := Plan(steps, ranIn(steps, map[string]string{"unit": "failure", "mtr": "failure", "mtrlog": "failure", "told": "failure", "first": "failure"}), nil, Files{})
	require.NotNil(t, w.Whole)
	assert.Equal(t, "no `inputs` tell what build, first, mtrlog, unit, mtr and clean would need of the steps that passed", w.Whole.Why())
	add, text := make(map[string]string), make(map[string]string)
	for _, note := range w.Mind {
		if note.Code == NoteJudges {
			assert.Equal(t, "mtrlog", note.Step)
			continue
		}
		assert.Equal(t, NoteAddInputs, note.Code)
		add[note.Step], text[note.Step] = note.Add, note.Text
	}
	assert.Equal(t, map[string]string{
		"build":  "inputs: []", // mtrlog may look at what it left
		"first":  "inputs: []",
		"mtr":    "inputs: []",
		"unit":   "inputs:\n  - build/packages\n  - build/logs\n  - {step: \"a:b\", output: report}",
		"mtrlog": "inputs:\n  - {step: build, output: packages, optional: true}\n  - {step: build, output: logs, optional: true}",
		"clean":  "inputs:\n  - {step: build, output: packages, optional: true}\n  - {step: build, output: logs, optional: true}\n  - {step: \"a:b\", output: report, optional: true}",
	}, add)
	assert.Equal(t, "step mtr has to run and names no `inputs`: if the checkout is all it needs, add `inputs: []`; it comes after smoke, which has no `outputs`; further back there are the outputs build/packages and build/logs", text["mtr"])
	assert.Equal(t, "step unit has to run and names no `inputs`: add those of the outputs before it that it needs, or `inputs: []` if the checkout is all; it comes after smoke, which has no `outputs`", text["unit"])
	assert.Equal(t, "step first has to run and names no `inputs`: if the checkout is all it needs, add `inputs: []`", text["first"])
	for name, lines := range add {
		var step yaml_types.Container
		require.NoError(t, go_yaml.Unmarshal([]byte(lines), &step), name)
		assert.NotNil(t, step.Inputs, name)
		assert.NoError(t, step.Inputs.CheckAll(), name)
	}
}

// The clones of the checkouts run in every run, as the one of the workflow does.
func TestPlanOfCheckouts(t *testing.T) {
	t.Parallel()
	workflow, err := yaml.ParseString("checkout: [{repo: o/lib, path: lib}]\nsteps: [{name: build, image: i, commands: [x]}, {name: test, image: i, commands: [x], inputs: []}]")
	require.NoError(t, err)
	compiled, err := compiler.New(compiler.WithWorkspaceFromURL("/woodpecker", "https://git.example/o/r"), compiler.WithDefaultClonePlugin("clone"),
		compiler.WithEnviron(map[string]string{"CI_CHECKOUT_LIB_SHA": "abc", "CI_CHECKOUT_LIB_REMOTE": "https://git.example/o/lib"})).Compile(workflow)
	require.NoError(t, err)
	steps := StepsOf(&builder.Item{Config: compiled}, "clone")
	require.Len(t, steps, 4)
	checkout := steps[0].Name
	w := Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
	assert.Equal(t, []string{checkout + " run clone", "clone run clone", "build credit passed", "test run failed"}, told(w))
	w = Plan(steps, ranIn(steps, map[string]string{checkout: "failure", "clone": "skipped", "build": "skipped", "test": "skipped"}), nil, Files{})
	assert.Equal(t, WholeClone, w.Whole.Code)
}

// A workflow that went on from a step, and failed again, goes on as if all ran in
// it: what it did not run is where it ran first.
func TestPlanAgain(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
steps:
  - {name: build, image: i, commands: [x]}
  - {name: lint, image: i, commands: [x], failure: ignore}
  - {name: test, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
  - {name: last, image: i, commands: [x], inputs: []}
`)
	reused := func(name string, n int, id int64, state model.StatusValue) *model.ReusedStep {
		return &model.ReusedStep{Kind: "step", Name: name, N: n, StepID: id, PipelineNumber: 7, State: state, Started: 1, Finished: 2}
	}
	again := &model.Workflow{State: model.StatusFailure, ReusedSteps: []*model.ReusedStep{
		reused("build", 0, 1, model.StatusSuccess), reused("lint", 0, 2, model.StatusFailure), reused("test", 0, 3, model.StatusSuccess),
	}}
	// its rows, as the store may give them
	w := Plan(steps, ran.Runs(again, 9, []*model.Step{
		{ID: 12, PID: 3, Name: "last", State: model.StatusFailure, Started: 1},
		{ID: 11, PID: 2, Name: "test", N: 1, State: model.StatusSuccess, Started: 1},
	}), nil, Files{})
	require.Equal(t, []string{"build credit passed", "lint credit ignored", "test credit passed", "test credit passed", "last run failed"}, told(w))
	var where []string
	for _, d := range w.Steps {
		where = append(where, fmt.Sprintf("%s/%d in %d as %d", d.Name, d.N, d.Ran.PipelineNumber, d.Ran.StepID))
	}
	assert.Equal(t, []string{"build/0 in 7 as 1", "lint/0 in 7 as 2", "test/0 in 7 as 3", "test/1 in 9 as 11", "last/0 in 9 as 12"}, where)
}

// An ignored failure is one of a step that ended by itself: a step stopped with
// its workflow, whose time was up, left a part of what it makes.
func TestIgnoredTimeout(t *testing.T) {
	t.Parallel()
	steps := compile(t, oneByOne)
	for i := range steps {
		steps[i].Declared = true
	}
	list := rows(steps, map[string]string{"b": "timeout~", "c": "skipped"})
	for want, workflow := range map[string]*model.Workflow{
		"b run failed":     {State: model.StatusTimeout},
		"b credit ignored": {State: model.StatusFailure},
	} {
		assert.Equal(t, []string{"a credit passed", want, "c run not_run"}, told(Plan(steps, ran.Runs(workflow, 7, list), nil, Files{}))[:3])
	}
	lost := &model.Workflow{State: model.StatusFailure, Error: "its agent was lost"}
	assert.Equal(t, "b run failed", told(Plan(steps, ran.Runs(lost, 7, list), nil, Files{}))[1])
	unknown := compiler.StepRef{Kind: compiler.StepKindStep, Name: "never heard of"}
	assert.True(t, Plan(steps, ran.Runs(lost, 7, list), nil, Files{}).Runs(unknown), "what the plan does not know runs")
}

// A clone that merges the target branch has other code each time it moved. Of what is
// no pull request there is nothing to merge.
func TestPlanOfACloneThatMerges(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		event, merge string
		whole        bool
	}{
		"a pull request":           {event: "pull_request", merge: "true", whole: true},
		"another event of one":     {event: "pull_request_metadata", merge: "true", whole: true},
		"a push":                   {event: "push", merge: "true"},
		"one that does not merge":  {event: "pull_request", merge: "false"},
		"it does not say anything": {event: "pull_request"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			settings := ""
			if tt.merge != "" {
				settings = ", settings: {merge_pull_request: " + tt.merge + "}"
			}
			steps := compile(t, `
clone: {git: {image: docker.io/woodpeckerci/plugin-git`+settings+`, environment: {CI_PIPELINE_EVENT: `+tt.event+`}}}
steps:
  - {name: build, image: i, commands: [x]}
  - {name: test, image: i, commands: [x], inputs: []}
`)
			w := Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
			if tt.whole {
				require.NotNil(t, w.Whole)
				assert.Equal(t, WholeMerge, w.Whole.Code)
				return
			}
			assert.Nil(t, w.Whole)
			assert.Equal(t, Credit, w.Steps[1].Action)
		})
	}
}

// What a credited step left on its machine is not on the next: it is told if a step that
// runs after it has the machine too.
func TestPlanNotesWhatIsOnTheMachine(t *testing.T) {
	t.Parallel()
	const socket = "volumes: ['/var/run/docker.sock:/var/run/docker.sock']"
	for name, tt := range map[string]struct {
		build, more, run string
		want             string
	}{
		"a socket":             {socket, "inputs: []", socket, "on_restart: run"},
		"privileged":           {"privileged: true", "inputs: []", socket, "on_restart: run"},
		"it names no inputs":   {socket, "", socket, "inputs: []\non_restart: run"},
		"it runs again":        {socket, "inputs: [], on_restart: run", socket, ""},
		"only it has one":      {socket, "inputs: []", "", ""},
		"only the next has it": {"volumes: ['/cache:/cache']", "inputs: []", socket, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			step := func(name string, more ...string) string {
				s := "  - {name: " + name + ", image: i, commands: [x]"
				for _, m := range more {
					if m != "" {
						s += ", " + m
					}
				}
				return s + "}\n"
			}
			steps := compile(t, "skip_clone: true\nsteps:\n"+step("build", tt.build, tt.more)+step("smoke", tt.run, "inputs: []"))
			w := Plan(steps, ranIn(steps, map[string]string{"smoke": "failure"}), nil, Files{})
			require.Nil(t, w.Whole)
			if tt.want == "" {
				assert.Empty(t, w.Mind)
				return
			}
			require.Len(t, w.Mind, 1)
			assert.Equal(t, NoteMachineState, w.Mind[0].Code)
			assert.Equal(t, "build", w.Mind[0].Step)
			assert.Equal(t, tt.want, w.Mind[0].Add)
			assert.Contains(t, w.Mind[0].Text, "step build does not run again, and step smoke runs after it")
		})
	}
}

// The commit tells the code only of a clone by the settings of a plugin the server knows.
func TestPlanOfACloneOfItsOwn(t *testing.T) {
	t.Parallel()
	for clone, whole := range map[string]bool{
		"image: docker.io/woodpeckerci/plugin-git, settings: {depth: 1}":      false,
		"image: docker.io/woodpeckerci/plugin-git, commands: [git clone x .]": true,
		"image: docker.io/woodpeckerci/plugin-git, entrypoint: [sh, -c, ls]":  true,
		"image: example.org/clone, settings: {depth: 1}":                      true,
	} {
		steps := compile(t, `
clone: {git: {`+clone+`}}
steps:
  - {name: build, image: i, commands: [x]}
  - {name: test, image: i, commands: [x], inputs: []}
`)
		w := Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
		if whole {
			require.NotNil(t, w.Whole, clone)
			assert.Equal(t, WholeCheckout, w.Whole.Code)
			assert.Contains(t, w.Whole.Why(), "clone by the settings of the clone plugin")
			continue
		}
		assert.Nil(t, w.Whole, clone)
	}
}

// What passed is credited only if it is known to have run on the commit the clone has,
// which may be that of a run before.
func TestPlanOfOtherCode(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x], inputs: []}
  - {name: test, image: i, commands: [x], inputs: []}
`)
	other := strings.Repeat("b", 40)
	of := map[string]model.StatusValue{"clone": "success", "build": "", "smoke": "success", "test": "failure"}
	for name, tt := range map[string]struct {
		before, now string // the commit of build, taken over, and of the last run
		clone       model.StatusValue
		want        *Whole
	}{
		"the same":                          {before: aCommit, now: aCommit},
		"another in the run before":         {before: other, now: aCommit, want: &Whole{Code: WholeChanged, Of: []string{other, aCommit}}},
		"not known then":                    {before: "unknown", now: aCommit, want: &Whole{Code: WholeCheckout}},
		"not told then":                     {now: aCommit, want: &Whole{Code: WholeCheckout}},
		"not known now":                     {before: aCommit, now: "unknown", want: &Whole{Code: WholeCheckout}},
		"the clone failed as it is another": {before: aCommit, now: other, clone: "failure", want: &Whole{Code: WholeChanged, Of: []string{aCommit, other}}},
		"the clone failed otherwise":        {before: aCommit, clone: "failure"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			states := make(map[string]string)
			for step, state := range of {
				states[step] = string(state)
			}
			if tt.clone != "" {
				states["clone"], states["smoke"], states["test"] = string(tt.clone), "skipped", "skipped"
			}
			row := &model.Workflow{State: model.StatusFailure, BuiltCommit: tt.now, ReusedSteps: []*model.ReusedStep{
				{Kind: "step", Name: "build", StepID: 9, PipelineNumber: 1, State: model.StatusSuccess, Commit: tt.before},
			}}
			w := Plan(steps, ran.Runs(row, 2, rows(steps, states)), nil, Files{})
			assert.Equal(t, tt.want, w.Whole)
			if w.Whole == nil {
				assert.Equal(t, Credit, w.Steps[1].Action)
			}
		})
	}
	// without a clone there is no code to be another
	bare := compile(t, "skip_clone: true\nsteps: [{name: a, image: i, commands: [x]}, {name: b, image: i, commands: [x], inputs: []}]")
	w := Plan(bare, ran.Runs(&model.Workflow{State: model.StatusFailure}, 7, rows(bare, map[string]string{"b": "failure"})), nil, Files{})
	assert.Equal(t, []string{"a credit passed", "b run failed"}, told(w))
}

func TestRefs(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
services: [{name: db, image: i}]
steps:
  - {name: build, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
  - {name: 'a/b#1', image: i, commands: [x]}
  - {name: clean, image: i, commands: [x], on_finish: true}
`)
	assert.Equal(t, []string{"pkg/db@service", "pkg/build", "pkg/test#1", "pkg/test#2", "pkg/a%2Fb%231", "pkg/clean@finalizer"}, Refs("pkg", nil, steps))
	assert.Equal(t, "pkg(ARCH=amd64;OS=a%2Cb)/build", Refs("pkg", map[string]string{"OS": "a,b", "ARCH": "amd64"}, steps[1:2])[0])
}

func TestWhy(t *testing.T) {
	t.Parallel()
	for _, code := range []WholeCode{
		WholeNew, WholeRunGone, WholeNotRun, WholeConfig, WholeVariables, WholeSteps, WholeAfter, WholeAwaits, WholeUndeclared, WholeClone, WholeMerge, WholeCheckout, WholeChanged, WholeFinalizer, WholeAsked, WholeUnknown,
	} {
		why := (&Whole{Code: code, Of: []string{"SANITIZER"}}).Why()
		assert.NotEqual(t, string(code), why)
		assert.Equal(t, code == WholeAfter || code == WholeVariables || code == WholeUndeclared || code == WholeChanged || code == WholeFinalizer, strings.Contains(why, "SANITIZER"), code)
	}
}

// Of a detached step nothing is waited for, so none has to name its files.
func TestAddInputsNotOfDaemons(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
steps:
  - {name: build, image: i, commands: [x], outputs: {packages: out}}
  - {name: server, image: i, commands: [x], detach: true}
  - {name: test, image: i, commands: [x]}
`)
	w := Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
	require.Equal(t, &Whole{Code: WholeUndeclared, Of: []string{"test"}}, w.Whole)
	require.Len(t, w.Mind, 1)
	assert.Equal(t, "inputs:\n  - build/packages", w.Mind[0].Add)
	assert.NotContains(t, w.Mind[0].Text, "server")
	assert.Empty(t, w.Mind[0].Without)

	steps[slices.IndexFunc(steps, func(s Step) bool { return s.Name == "build" })].Outputs = nil
	w = Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
	require.Len(t, w.Mind, 1)
	assert.Equal(t, []string{"build"}, w.Mind[0].Without, "it does not tell what it leaves")
}

// A plan tells how many steps it goes on from side by side, and of one that runs for
// its files which they are, and when their time was over.
func TestPlanStartsAndGone(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
steps:
  - {name: build, image: i, commands: [x], depends_on: [], inputs: [], outputs: {packages: out}}
  - {name: unit, image: i, commands: [x], depends_on: [build], inputs: []}
  - {name: mtr, image: i, commands: [x], depends_on: [build], inputs: []}
  - {name: smoke, image: i, commands: [x], depends_on: [build], inputs: [build/packages]}
  - {name: report, image: i, commands: [x], depends_on: [unit, mtr], inputs: []}
`)
	w := Plan(steps, ranIn(steps, map[string]string{"unit": "failure", "mtr": "failure"}), nil, Files{})
	require.Nil(t, w.Whole)
	assert.Equal(t, "unit", w.From)
	assert.Equal(t, []string{"unit", "mtr"}, w.Starts)

	packages := Output{Step: "build", Name: "packages"}
	w = Plan(steps, ranIn(steps, map[string]string{"smoke": "failure"}), nil, Files{Lack: map[Output]string{packages: "its files expired"}, Expired: map[Output]int64{packages: 77}})
	require.Nil(t, w.Whole)
	assert.Equal(t, "build", w.From)
	assert.Equal(t, []string{"build"}, w.Starts)
	assert.Equal(t, &GoneOutput{Name: "packages", Expired: 77}, w.Steps[0].Gone)
	assert.Nil(t, w.Steps[3].Gone)
}

// Nothing after a finalizer that signs out needs the step that signs in, but it does.
func TestPlanPreparesForFinalizers(t *testing.T) {
	t.Parallel()
	const config = `
skip_clone: true
steps:
  login: {image: i, commands: [x], depends_on: [], inputs: []}
  build: {image: i, commands: [x], depends_on: [login], inputs: []}
  test: {image: i, commands: [x], depends_on: [], inputs: []}
`
	for more, want := range map[string][]string{
		"": {"login credit passed", "test run failed", "build credit passed"},
		"  logout: {image: i, commands: [x], on_finish: true, inputs: []}\n": {"login run asked", "test run failed", "build credit passed", "logout run finalizer"},
	} {
		steps := compile(t, config+more)
		steps[0].OnRestart = yaml_types.OnRestartRun
		assert.Equal(t, want, told(Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})))
	}
}

// What a credited step put into a service is lost with it.
func TestPlanNotesOfDaemons(t *testing.T) {
	t.Parallel()
	const config = `
skip_clone: true
services: {db: {image: i}}
steps:
  build: {image: i, commands: [x], depends_on: []}
  serve: {image: i, commands: [x], depends_on: [build], detach: true}
  seed: {image: i, commands: [x], depends_on: [serve]}
  lint: {image: i, commands: [x], depends_on: []}
  test: {image: i, commands: [x], depends_on: [seed], inputs: []}
`
	const lost = " starts anew with the checkout alone: files and data that steps which do not run again made for it are not there"
	steps := compile(t, config)
	w := Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
	require.Nil(t, w.Whole)
	texts := make(map[string]string)
	for _, note := range w.Mind {
		if note.Code == NoteCheckoutOnly {
			texts[note.Step] = note.Text
		}
	}
	assert.Equal(t, map[string]string{
		"db":    "service db" + lost + ", if any did of build and seed, which test comes after; a step that prepares it runs again with `on_restart: run`",
		"serve": "detached step serve" + lost + ", if any did of seed, which test comes after; a step that prepares it runs again with `on_restart: run`",
	}, texts)

	for i := range steps {
		steps[i].Declared = true
	}
	w = Plan(steps, ranIn(steps, map[string]string{"build": "failure", "serve": "skipped", "seed": "skipped", "test": "skipped"}), nil, Files{})
	require.Len(t, w.Mind, 2)
	assert.Equal(t, "service db"+lost+"; a step that prepares it runs again with `on_restart: run`", w.Mind[0].Text, "lint alone is credited")
}

// pasted is the config with what the notes have to add, as it is compiled then.
func pasted(t *testing.T, config string, notes []Note) []Step {
	t.Helper()
	var doc map[string]any
	require.NoError(t, go_yaml.Unmarshal([]byte(config), &doc))
	steps, _ := doc["steps"].([]any)
	for _, note := range notes {
		var add map[string]any
		require.NoError(t, go_yaml.Unmarshal([]byte(note.Add), &add), note.Add)
		for _, s := range steps {
			if step, _ := s.(map[string]any); step["name"] == note.Step {
				step["inputs"] = add["inputs"]
			}
		}
	}
	raw, err := go_yaml.Marshal(doc)
	require.NoError(t, err)
	workflow, err := yaml.ParseString(string(raw))
	require.NoError(t, err)
	err = linter.New().Lint([]*linter.WorkflowConfig{{File: "w", RawConfig: string(raw), Workflow: workflow}})
	require.False(t, pipeline_errors.HasBlockingErrors(err), "%v", err)
	return compile(t, string(raw))
}

// What is to be added can be, as it is, and the workflow goes on then.
func TestAddedInputsAreTaken(t *testing.T) {
	t.Parallel()
	many := "outputs: {"
	for i := range 30 {
		many += fmt.Sprintf("o%d: out/%d, ", i, i)
	}
	for name, tt := range map[string]struct {
		config string
		add    map[string]string
		text   string
	}{
		"of a finalizer first": {
			config: `
  - {name: build, image: i, commands: [x], outputs: {packages: out}}
  - {name: test, image: i, commands: [x], inputs: []}
  - {name: log, image: i, commands: [x], on_finish: true, inputs: [], outputs: {report: r}}
  - {name: publish, image: i, commands: [x], on_finish: true}
`,
			add: map[string]string{"publish": "inputs:\n  - {step: log, output: report, optional: true}\n  - {step: build, output: packages, optional: true}"},
		},
		"of the finalizer it depends on": {
			config: `
  - {name: build, image: i, commands: [x]}
  - {name: test, image: i, commands: [x], inputs: []}
  - {name: log, image: i, commands: [x], on_finish: true, inputs: [], outputs: {report: r}}
  - {name: other, image: i, commands: [x], on_finish: true, inputs: [], outputs: {report: r}}
  - {name: publish, image: i, commands: [x], on_finish: true, depends_on: [log]}
`,
			add: map[string]string{"publish": "inputs:\n  - {step: log, output: report, optional: true}"},
		},
		"two of a name": {
			config: `
  - {name: build, image: i, commands: [x], outputs: {p: a}}
  - {name: pack, image: i, commands: [x], outputs: {p: b}}
  - {name: pack, image: j, commands: [x], outputs: {p: c}}
  - {name: test, image: i, commands: [x], inputs: []}
  - {name: publish, image: i, commands: [x], on_finish: true}
`,
			add:  map[string]string{"publish": "inputs:\n  - {step: build, output: p, optional: true}"},
			text: "; more than one step has the name pack: give each its own to have outputs of it as inputs",
		},
		"of one that runs after a failure alone": {
			config: `
  - {name: build, image: i, commands: [x], depends_on: []}
  - {name: trace, image: i, commands: [x], depends_on: [build], when: {status: failure}, outputs: {t: a}}
  - {name: test, image: i, commands: [x], depends_on: [trace]}
`,
			add: map[string]string{"test": "inputs:\n  - {step: trace, output: t, optional: true}"},
		},
		"further back": {
			config: `
  - {name: build, image: i, commands: [x], outputs: {p: a}}
  - {name: smoke, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
`,
			add:  map[string]string{"test": "inputs: []"},
			text: "; it comes after smoke, which has no `outputs`; further back there are the outputs build/p",
		},
		"after one that leaves nothing": {
			config: `
  - {name: build, image: i, commands: [x], outputs: {p: a}}
  - {name: lint, image: i, commands: [x], outputs: {}}
  - {name: test, image: i, commands: [x]}
`,
			add:  map[string]string{"test": "inputs: []"},
			text: "add `inputs: []`; further back there are the outputs build/p",
		},
		"further back too": {
			config: `
  - {name: build, image: i, commands: [x], outputs: {packages: a}}
  - {name: smoke, image: i, commands: [x], outputs: {logs: b}}
  - {name: test, image: i, commands: [x]}
`,
			add:  map[string]string{"test": "inputs:\n  - smoke/logs"},
			text: "; further back there are the outputs build/packages",
		},
		"of all finalizers before": {
			config: `
  - {name: build, image: i, commands: [x]}
  - {name: test, image: i, commands: [x], inputs: []}
  - {name: log1, image: i, commands: [x], on_finish: true, inputs: [], outputs: {a: r}}
  - {name: log2, image: i, commands: [x], on_finish: true, inputs: [], outputs: {b: r}}
  - {name: publish, image: i, commands: [x], on_finish: true}
`,
			add:  map[string]string{"publish": "inputs:\n  - {step: log2, output: b, optional: true}"},
			text: "; further back there are the outputs log1/a",
		},
		"two of a name further back": {
			config: `
  - {name: pack, image: i, commands: [x], outputs: {p: b}}
  - {name: pack, image: j, commands: [x], outputs: {p: c}}
  - {name: smoke, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
`,
			add:  map[string]string{"test": "inputs: []"},
			text: "; more than one step has the name pack: give each its own to have outputs of it as inputs",
		},
		"too many": {
			config: "\n  - {name: a, image: i, commands: [x], depends_on: [], " + many + "}}\n  - {name: b, image: i, commands: [x], depends_on: [], " + many +
				"}}\n  - {name: test, image: i, commands: [x], depends_on: [a, b]}\n",
			text: "; a step has 50 inputs at most, and 10 outputs are left out here",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			config := "skip_clone: true\nsteps:" + tt.config
			states := map[string]string{"test": "failure"}
			steps := compile(t, config)
			w := Plan(steps, ranIn(steps, states), nil, Files{})
			require.NotNil(t, w.Whole)
			assert.Equal(t, WholeUndeclared, w.Whole.Code)
			add, text := make(map[string]string), ""
			w.Mind = slices.DeleteFunc(w.Mind, func(n Note) bool { return n.Code != NoteAddInputs })
			for _, note := range w.Mind {
				add[note.Step] = note.Add
				text += note.Text
			}
			if tt.add != nil {
				assert.Equal(t, tt.add, add)
			}
			assert.Contains(t, text, tt.text)
			workflow, err := yaml.ParseString(config) // the linter proposes the same
			require.NoError(t, err)
			for _, note := range linter.RestartNotes(workflow) {
				if lines, has := add[note.Step]; has && note.Kind == linter.NoteNoInputs {
					assert.Equal(t, sorted(lines), sorted(note.Add), note.Step)
				}
			}
			steps = pasted(t, config, w.Mind)
			assert.Nil(t, Plan(steps, ranIn(steps, states), nil, Files{}).Whole)
		})
	}
}

// A step that looks at the machine is told of what it does not find there: a chain of
// tests in one container, of which it names the last.
func TestPlanTellsWhatIsNotOnTheMachine(t *testing.T) {
	t.Parallel()
	const socket = "volumes: ['/var/run/docker.sock:/var/run/docker.sock'], inputs: []"
	steps := compile(t, `
skip_clone: true
steps:
  build: {image: i, commands: [x], depends_on: [], inputs: []}
  one: {image: i, commands: [x], depends_on: [build], `+socket+`}
  two: {image: i, commands: [x], depends_on: [one], `+socket+`}
  log: {image: i, commands: [x], depends_on: [two], when: {status: [success, failure]}, `+socket+`}
`)
	for _, states := range []map[string]string{{"log": "failure"}, {"two": "failure", "log": "failure"}} {
		w := Plan(steps, ranIn(steps, states), nil, Files{})
		require.Nil(t, w.Whole)
		i := slices.IndexFunc(w.Mind, func(n Note) bool { return n.Code == NoteJudges })
		require.GreaterOrEqual(t, i, 0)
		assert.Contains(t, w.Mind[i].Text, "it finds nothing of one there")
		assert.NotContains(t, w.Mind[i].Text, "build")
		assert.Equal(t, "on_restart: alone", w.Mind[i].Add)
	}
	// it passed: what it found is told, and nothing is to be minded
	w := Plan(steps, ranIn(steps, map[string]string{"two": "failure"}), nil, Files{})
	assert.False(t, slices.ContainsFunc(w.Mind, func(n Note) bool { return n.Code == NoteJudges }))
}

// A finalizer that was stopped before it started, in a run that went on from another, would
// have found nothing of the steps credited there: only what ran beside it runs again.
func TestPlanOfAStoppedFinalizer(t *testing.T) {
	t.Parallel()
	steps := compile(t, finalizedAfter)
	for i := range steps {
		steps[i].Declared = true
	}
	before := func(credited ...string) map[compiler.StepRef]ran.Run {
		runs := ranIn(steps, map[string]string{"clean": "canceled!"})
		for ref, run := range runs {
			run.Credited = slices.Contains(credited, ref.Name)
			runs[ref] = run
		}
		return runs
	}
	w := Plan(steps, before("a"), nil, Files{})
	require.Nil(t, w.Whole)
	assert.Equal(t, []string{"a credit passed", "b run judged clean", "clean run finalizer"}, told(w))
	require.Len(t, w.Mind, 1)
	assert.Contains(t, w.Mind[0].Text, "finalizer clean did not run, and may look at what the steps before it left on the machine: a restart runs b again with it")

	w = Plan(steps, before("a", "b"), nil, Files{})
	require.Nil(t, w.Whole)
	assert.Equal(t, []string{"a credit passed", "b credit passed", "clean run finalizer"}, told(w))
	assert.Empty(t, w.Mind)
}

// The notes tell of all that runs again for a step that looks at the machine.
func TestJudgesTold(t *testing.T) {
	t.Parallel()
	both := "when: {status: [success, failure]}"
	plan := func(config string, states map[string]string, asked Asks) *Workflow {
		t.Helper()
		steps := compile(t, "skip_clone: true\nsteps:\n"+config)
		for i := range steps {
			steps[i].Declared = true
		}
		w := Plan(steps, ranIn(steps, states), asked, Files{})
		require.Nil(t, w.Whole)
		require.Len(t, w.Mind, 1)
		return w
	}

	w := plan(`
  test: {image: i, commands: [x], depends_on: [], outputs: {r: o}}
  log: {image: i, commands: [x], depends_on: [test], `+both+`}
  deploy: {image: i, commands: [x], depends_on: [], inputs: [test/r]}
  after: {image: i, commands: [x], depends_on: [deploy]}
`, map[string]string{"log": "failure"}, nil)
	assert.Contains(t, w.Mind[0].Text, "a restart runs test again with it, and so deploy")

	w = plan(`
  a: {image: i, commands: [x], depends_on: []}
  b: {image: i, commands: [x], depends_on: []}
  log: {image: i, commands: [x], depends_on: [a, b], `+both+`}
`, map[string]string{"a": "failure"}, asks("log"))
	assert.Equal(t, []string{"a run failed", "b run judged log", "log run after a"}, told(w))
	assert.Contains(t, w.Mind[0].Text, "a restart runs b again with it")

	w = plan(`
  b: {image: i, commands: [x], depends_on: []}
  log: {image: i, commands: [x], depends_on: [b], `+both+`}
`, map[string]string{"b": "failure~", "log": "failure"}, nil)
	assert.Equal(t, "it failed, which its config ignores, but log runs again, which may look at what it left on the machine", w.Steps[0].Why)
}

// A step that ran and failed in a restart looked at a machine the credited ones had not run
// on: they run again with it, else it fails in each. One stopped before it started did not.
func TestPlanOfLogsThatFailedInARestart(t *testing.T) {
	t.Parallel()
	steps := compile(t, collected)
	for i := range steps {
		steps[i].Declared = true
	}
	plan := func(log string) []string {
		runs := ranIn(steps, map[string]string{"log": log, "tell": "canceled!"})
		for ref, run := range runs {
			run.Credited = ref.Name == "b"
			runs[ref] = run
		}
		return told(Plan(steps, runs, nil, Files{}))
	}
	assert.Contains(t, plan("failure"), "b run judged log")
	assert.Contains(t, plan("canceled!"), "b credit passed")
}

// The plan tells what has more run than did not pass, also if that runs all.
func TestPlanTellsOfOneThatNeedsNothing(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
steps:
  build: {image: i, commands: [x], depends_on: [], inputs: []}
  test: {image: i, commands: [x], depends_on: [build]}
  notify: {image: i, commands: [x], depends_on: [test], inputs: [], when: {status: [success, failure]}}
`)
	w := Plan(steps, ranIn(steps, map[string]string{"notify": "failure"}), nil, Files{})
	require.NotNil(t, w.Whole)
	require.Len(t, w.Mind, 2)
	assert.Equal(t, "test", w.Mind[0].Step)
	assert.Equal(t, []any{NoteJudges, "notify", "on_restart: alone"}, []any{w.Mind[1].Code, w.Mind[1].Step, w.Mind[1].Add})
	assert.Contains(t, w.Mind[1].Text, "a restart runs test again with it")
	assert.Contains(t, w.Mind[1].Text, "`on_restart: alone` lets it run without them")

	// two that look at the same are both told, and nothing is missing as all runs
	steps = compile(t, `
skip_clone: true
steps:
  a: {image: i, commands: [x], depends_on: [], inputs: [], privileged: true}
  test: {image: i, commands: [x], depends_on: [a]}
  one: {image: i, commands: [x], depends_on: [test], inputs: [], when: {status: [success, failure]}}
  two: {image: i, commands: [x], depends_on: [test], inputs: [], when: {status: [success, failure]}}
`)
	w = Plan(steps, ranIn(steps, map[string]string{"one": "failure", "two": "failure"}), nil, Files{})
	require.NotNil(t, w.Whole)
	var of []string
	for _, note := range w.Mind {
		of = append(of, string(note.Code)+" "+note.Step)
		assert.NotContains(t, note.Text, "it finds nothing of")
	}
	assert.Equal(t, []string{"add_inputs test", "judges one", "judges two"}, of)
}

// What a step has of its workflow tells nothing of what it is for: a finalizer that
// names no inputs may look at what any step left on the machine.
func TestJudgesWithInputsOfTheWorkflow(t *testing.T) {
	const steps = `
  - { name: a, image: a, commands: [x], outputs: { p: p } }
  - { name: t, image: a, commands: [x], outputs: {} }
  - { name: logs, image: a, commands: [x], on_finish: true%s }
`
	last := func(config string) Step {
		of := compile(t, "skip_clone: true\n"+config)
		return of[len(of)-1]
	}
	given := last("inputs: [a/p]\nsteps:" + fmt.Sprintf(steps, ""))
	assert.True(t, given.JudgesAll)
	assert.Len(t, given.Judges, 2)
	assert.Equal(t, []Output{{"a", "p"}}, given.Optional)
	named := last("steps:" + fmt.Sprintf(steps, ", inputs: [a/p]"))
	assert.False(t, named.JudgesAll)
	assert.Empty(t, named.Judges)
}
