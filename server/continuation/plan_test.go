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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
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
	return StepsOf(&builder.Item{Config: compiled})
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
	return ran.Runs(&model.Workflow{State: model.StatusFailure}, 7, rows(steps, states))
}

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

// says is a rule by step name.
func says(rules map[string]yaml_types.OnRestart) Says {
	return func(ref compiler.StepRef) (yaml_types.OnRestart, By) { return rules[ref.Name], ByRequest }
}

const (
	socket = "volumes: ['/var/run/docker.sock:/var/run/docker.sock']"

	// The packages of a build, brought to a test and in the workspace of another step.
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
  smoke: {image: a, commands: [x], depends_on: [publish], ` + socket + `}
  smokelog: {image: a, commands: [x], depends_on: [smoke], when: {status: [success, failure]}}
  mtr: {image: a, commands: [x], depends_on: [smoke], ` + socket + `}
  mtrlog: {image: a, commands: [x], depends_on: [mtr], when: {status: [success, failure]}}
  alarm: {image: a, commands: [x], depends_on: [mtr], when: {status: failure}}
`
	finalized = "skip_clone: true\nsteps: [{name: a, image: i, commands: [x]}, {name: clean, image: i, commands: [x], on_finish: true}]"
	oneByOne  = `
skip_clone: true
steps:
  - {name: a, image: i, commands: [x]}
  - {name: b, image: i, commands: [x]}
  - {name: c, image: i, commands: [x]}
`
)

func TestPlan(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		config string
		states map[string]string
		says   Says
		// onRestart is what the config says of its steps.
		onRestart map[string]yaml_types.OnRestart
		want      []string
		from      string
		whole     string
		mind      []string
		files     Files
	}{
		"files of a credited step are gone that a step to run has as input": {
			config: brought, states: map[string]string{"test": "failure"}, from: "build",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"clone credit passed", "lint credit passed", "build run files_gone test", "docs run after build", "test run failed"},
		},
		"and a request to credit it does not help": {
			config: brought, states: map[string]string{"test": "failure"}, from: "build",
			says:  says(map[string]yaml_types.OnRestart{"build": "reuse"}),
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"clone credit passed", "lint credit passed", "build run files_gone test", "docs run after build", "test run failed"},
		},
		"those of another output are not needed": {
			config: brought, states: map[string]string{"test": "failure"}, from: "test",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "logs"}: "its files expired"}},
			want:  []string{"clone credit passed", "lint credit passed", "build credit passed", "docs credit passed", "test run failed"},
		},
		"nor are they by a step that is credited, or has them in the workspace": {
			config: brought, states: map[string]string{"docs": "failure"}, from: "docs",
			files: Files{Lack: map[Output]string{{Step: "build", Name: "packages"}: "its files expired"}},
			want:  []string{"clone credit passed", "lint credit passed", "build credit passed", "docs run failed", "test credit passed"},
		},
		"another workflow has them as input": {
			config: brought, states: map[string]string{"docs": "failure"}, from: "build",
			files: Files{
				Lack:   map[Output]string{{Step: "build", Name: "packages"}: "its files expired"},
				Wanted: map[Output]string{{Step: "build", Name: "packages"}: "deploy", {Step: "lint", Name: "report"}: "deploy"},
			},
			want: []string{"clone credit passed", "lint credit passed", "build run files_gone deploy", "docs run failed", "test run after build"},
		},
		"a late test failed": {
			mind:   []string{"workspace_touched alarm"},
			config: building, states: map[string]string{"mtr": "failure"}, from: "smoke",
			want: []string{
				"clone credit passed", "submodules credit passed", "build credit passed", "pkg credit passed", "unit credit passed",
				"publish credit passed", "smoke run outside mtr", "smokelog run after smoke", "mtr run failed", "mtrlog run after mtr", "alarm run after mtr ?",
			},
		},
		"a late test failed, and the one before it is credited": {
			mind:   []string{"workspace_touched alarm"},
			config: building, states: map[string]string{"mtr": "failure"}, from: "mtr",
			says: says(map[string]yaml_types.OnRestart{"smoke": "reuse"}),
			want: []string{
				"clone credit passed", "submodules credit passed", "build credit passed", "pkg credit passed", "unit credit passed",
				"publish credit passed", "smoke credit said mtr", "smokelog credit passed", "mtr run failed", "mtrlog run after mtr", "alarm run after mtr ?",
			},
		},
		"a test beside the others failed": {
			config: building, states: map[string]string{"unit": "timeout", "smoke": "skipped", "smokelog": "skipped", "mtr": "canceled!", "mtrlog": "skipped", "alarm": "skipped"},
			from: "unit",
			want: []string{
				"clone credit passed", "submodules credit passed", "build credit passed", "pkg credit passed", "unit run failed",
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
  - {name: fill, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
`,
			states: map[string]string{"test": "failure", "db": "killed"}, from: "fill",
			want: []string{"db run beside", "fill run outside test", "test run failed"},
		},
		"the config says that nothing is left there": {
			config: `
skip_clone: true
services: [{name: db, image: i}]
steps:
  - {name: build, image: i, commands: [x]}
  - {name: fill, image: i, commands: [x]}
  - {name: lint, image: i, commands: [x]}
  - {name: test, image: i, commands: [x]}
`,
			onRestart: map[string]yaml_types.OnRestart{"build": "reuse", "fill": "run", "lint": "reuse", "test": "reuse"},
			states:    map[string]string{"test": "failure"}, from: "test",
			want: []string{"db run beside", "build credit said test", "fill run asked", "lint credit said test", "test run failed"},
		},
		"a detached step has those after it credited, not run": {
			config: `
skip_clone: true
steps:
  serve: {image: i, detach: true, depends_on: []}
  build: {image: i, commands: [x], depends_on: []}
  unit: {image: i, commands: [x], depends_on: [serve]}
  test: {image: i, commands: [x], depends_on: [build]}
`,
			states: map[string]string{"test": "failure", "serve": "killed"}, from: "build",
			want: []string{"serve run beside", "build run outside test", "unit credit passed", "test run failed"},
		},
		"each that may have left something is told so": {
			config: `
skip_clone: true
steps:
  - {name: a, image: i, commands: [x], ` + socket + `}
  - {name: plain, image: i, commands: [x]}
  - {name: b, image: i, commands: [x], ` + socket + `}
  - {name: c, image: i, commands: [x]}
`,
			states: map[string]string{"c": "failure"}, from: "a",
			want: []string{"a run outside c", "plain run after a", "b run outside c", "c run failed"},
		},
		"a finalizer alone failed": {
			config: finalized, states: map[string]string{"clean": "failure"},
			want: []string{"a credit passed", "clean run finalizer"},
			mind: []string{"workspace_touched clean"},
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
		"a finalizer may need what a credited step left": {
			config: `
skip_clone: true
steps:
  up: {image: i, commands: [x], depends_on: [], ` + socket + `}
  test: {image: i, commands: [x], depends_on: []}
  report: {image: i, commands: [x], on_finish: true}
`,
			states: map[string]string{"test": "failure", "report": "canceled!"}, from: "test",
			want: []string{"up credit passed", "test run failed", "report run finalizer"},
			mind: []string{"finalizer_needs up"},
		},
		"asked to run, but after one that failed": {
			config: oneByOne, states: map[string]string{"a": "failure"}, from: "a",
			says: says(map[string]yaml_types.OnRestart{"b": "run"}),
			want: []string{"a run failed", "b run after a", "c run after b"},
		},
		"one only for a failure is not run for what comes after": {
			config: `
skip_clone: true
steps:
  test: {image: i, commands: [x], depends_on: []}
  other: {image: i, commands: [x], depends_on: []}
  mark: {image: i, commands: [x], depends_on: [other], when: {status: failure}, ` + socket + `}
  last: {image: i, commands: [x], depends_on: [mark, test], when: {status: [success, failure]}}
`,
			states: map[string]string{"test": "failure"}, from: "test",
			want: []string{"test run failed", "other credit passed", "mark credit passed ?", "last run after test"},
			mind: []string{"workspace_touched mark", "ran_on_failure mark"},
		},
		"the clone failed": {
			config: "steps: [{name: a, image: i, commands: [x]}]", states: map[string]string{"clone": "failure", "a": "skipped"},
			whole: "clone_failed", from: "clone",
			want: []string{"clone run whole", "a run whole"},
		},
		"a new step": {
			config: oneByOne, states: map[string]string{"b": "", "c": "failure"}, from: "b",
			want: []string{"a credit passed", "b run new", "c run failed"},
		},
		"one asked for does not have those after it run": {
			config: oneByOne, states: map[string]string{"c": "failure"}, from: "c",
			says: says(map[string]yaml_types.OnRestart{"a": "run"}),
			want: []string{"a run asked", "b credit passed", "c run failed"},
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
			onRestart: map[string]yaml_types.OnRestart{"login": "run", "other": "run"},
			states:    map[string]string{"test": "failure"}, from: "test",
			want: []string{"login run asked", "other credit passed", "build credit passed", "test run failed"},
		},
		"one credited after one that runs runs": {
			mind:   []string{"workspace_touched alarm"},
			config: building, states: map[string]string{"unit": "failure", "build": "failure"}, from: "build",
			says: says(map[string]yaml_types.OnRestart{"pkg": "reuse"}),
			want: []string{
				"clone credit passed", "submodules credit passed", "build run failed", "pkg run after build", "unit run failed",
				"publish run after pkg", "smoke run after publish", "smokelog run after smoke", "mtr run after smoke", "mtrlog run after mtr", "alarm run after mtr ?",
			},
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
			mind: []string{"workspace_touched mark", "ran_on_failure mark"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			steps := compile(t, tt.config)
			for i := range steps {
				steps[i].OnRestart = tt.onRestart[steps[i].Name]
			}
			w := Plan(steps, ranIn(steps, tt.states), tt.says, tt.files)
			assert.Equal(t, tt.want, told(w))
			assert.Equal(t, tt.from, w.From)
			whole := ""
			if w.Whole != nil {
				whole = string(w.Whole.Code)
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
				assert.Equal(t, d.Code == Asked || d.Code == Said, d.By != "", d.Name)
				assert.Equal(t, d.Action == Run, w.Runs(d.StepRef), d.Name)
			}
		})
	}
}

func TestPlanOutside(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		step string
		why  string // "" for credited
	}{
		"nothing":                 {},
		"a socket":                {step: socket, why: "it mounts /var/run/docker.sock of the machine, and test comes after it"},
		"two directories":         {step: "volumes: ['/a:/a', '/b:/b:ro']", why: "it mounts /a and /b of the machine, and test comes after it"},
		"the network":             {step: "network_mode: host", why: "it uses the network host, and test comes after it"},
		"no network":              {step: "network_mode: none"},
		"a volume nobody watched": {step: "volumes: ['m2:/m2']", why: "it writes the volume m2, and whether that is still as it left it is not known, and test comes after it"},
		"a volume only read":      {step: "volumes: ['m2:/m2:ro']"},
		"privileged":              {step: "privileged: true", why: "it is privileged, and what it changed on the machine is not known, and test comes after it"},
		"a device":                {step: "devices: ['/dev/loop0']", why: "it uses /dev/loop0 of the machine, and what it changed there is not known, and test comes after it"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			more := tt.step
			if more != "" {
				more = ", " + more
			}
			steps := compile(t, "skip_clone: true\nsteps: [{name: build, image: i, commands: [x]"+more+"}, {name: test, image: i, commands: [x]}]")
			w := Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
			if tt.why == "" {
				assert.Equal(t, Credit, w.Steps[0].Action)
				return
			}
			assert.Equal(t, Run, w.Steps[0].Action)
			assert.Equal(t, tt.why, w.Steps[0].Why)
		})
	}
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
  - {name: last, image: i, commands: [x]}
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

// A step for both outcomes that ran after the failure told of that; one that ended
// before did not.
func TestNoteOfAStepAfterAFailure(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
steps:
  test: {image: i, commands: [x], depends_on: []}
  slow: {image: i, commands: [x], depends_on: []}
  report: {image: i, commands: [x], depends_on: [slow], when: {status: [success, failure]}}
  clean: {image: i, commands: [x], depends_on: [test], when: {status: [success, failure]}}
`)
	late := []NoteCode{NoteWorkspace, NoteMark, NoteWorkspace} // report is credited, clean runs again
	for started, want := range map[int64][]NoteCode{49: nil, 50: late, 80: late} {
		list := rows(steps, map[string]string{"test": "failure"})
		for _, row := range list {
			switch row.Name {
			case "test":
				row.Started, row.Finished = 50, 50
			case "report", "clean":
				row.Started = started
			}
		}
		w := Plan(steps, ran.Runs(&model.Workflow{State: model.StatusFailure}, 7, list), nil, Files{})
		var mind []NoteCode
		for _, note := range w.Mind {
			mind = append(mind, note.Code)
		}
		assert.Equal(t, want, mind, started)
	}
}

func TestOutsideToldAfterAsWell(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
steps:
  - {name: a, image: i, commands: [x], `+socket+`}
  - {name: b, image: i, commands: [x], `+socket+`}
  - {name: c, image: i, commands: [x]}
`)
	w := Plan(steps, ranIn(steps, map[string]string{"c": "failure"}), says(map[string]yaml_types.OnRestart{"b": "reuse"}), Files{})
	assert.Equal(t, []string{"a run outside c", "b run after a", "c run failed"}, told(w))
	assert.Equal(t, "it comes after a, which runs, so it cannot be credited", w.Steps[1].Why)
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
		WholeNew, WholeRunGone, WholeNotRun, WholeConfig, WholeVariables, WholeSteps, WholeAfter, WholeAwaits, WholeNotKept, WholeClone, WholeUnknown,
	} {
		why := (&Whole{Code: code, Of: "SANITIZER"}).Why()
		assert.NotEqual(t, string(code), why)
		assert.Equal(t, code == WholeAfter || code == WholeVariables, strings.Contains(why, "SANITIZER"), code)
	}
}
