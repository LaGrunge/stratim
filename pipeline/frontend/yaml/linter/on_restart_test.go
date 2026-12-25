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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
)

// What keeps a restart from going on from a step is noted once for each.
func TestRestartNotes(t *testing.T) {
	t.Parallel()
	many := "{"
	for i := range 12 {
		many += fmt.Sprintf("o%d: out/%d, ", i, i)
	}
	tests := map[string]struct {
		config string
		want   []string // the fields
		says   string
	}{
		"one step":                            {config: "steps: {build: {image: a}}"},
		"the first need not, the second does": {config: "steps: {build: {image: a}, test: {image: a}}", want: []string{"steps.test"}, says: "if the checkout is all it needs, add `inputs: []`"},
		"all of them if they wait for others": {
			config: "steps: {build: {image: a, depends_on: []}, test: {image: a, depends_on: [build]}, lint: {image: a, depends_on: []}}", want: []string{"steps.build", "steps.test", "steps.lint"},
		},
		"not the one all others wait for": {
			config: "steps: {build: {image: a, depends_on: []}, test: {image: a, depends_on: [build]}, smoke: {image: a, depends_on: [build]}}", want: []string{"steps.test", "steps.smoke"},
		},
		"outputs further back": {
			config: "steps: {build: {image: a, outputs: {packages: out}}, smoke: {image: a, inputs: [build/packages], outputs: {logs: l}}, test: {image: a}}",
			want:   []string{"steps.test"}, says: "further back there are the outputs build/packages\ninputs:\n  - smoke/logs",
		},
		"not those of a step beside": {
			config: "steps: {build: {image: a, depends_on: [], inputs: [], outputs: {packages: out}}, smoke: {image: a, inputs: [], depends_on: [], outputs: {logs: l}}, test: {image: a, depends_on: [smoke]}}",
			want:   []string{"steps.test"}, says: "if the checkout is all\ninputs:\n  - smoke/logs",
		},
		"many outputs": {
			config: "steps: {build: {image: a, outputs: " + many + "}}, test: {image: a}}", want: []string{"steps.test"}, says: "- build/o11",
		},
		"a finalizer": {
			config: "steps: {build: {image: a, outputs: {packages: out}}, log: {image: a, on_finish: true, inputs: [], outputs: {l: l}}, publish: {image: a, on_finish: true}}",
			want:   []string{"steps.log", "steps.publish"},
		},
		"a finalizer without inputs": {
			config: "steps: {build: {image: a, outputs: {packages: out}}, log: {image: a, on_finish: true, inputs: [], on_restart: alone, outputs: {l: l}}, publish: {image: a, on_finish: true}}",
			want:   []string{"steps.publish", "steps.publish"}, says: "- {step: log, output: l, optional: true}\n  - {step: build, output: packages, optional: true}",
		},
		"services and detached steps have no inputs": {
			config: "{services: [{name: db, image: a}], steps: {build: {image: a}, serve: {image: a, detach: true}}}",
		},
		"after a step without outputs": {
			config: "steps: {smoke: {image: a}, test: {image: a, inputs: []}}", want: []string{"steps.test"}, says: "comes after smoke without `outputs`",
		},
		"after one the linter warns of": {
			config: "steps: {sign: {image: a, inputs: []}, check: {image: a, inputs: []}, publish: {image: a}}", want: []string{"steps.publish"},
		},
		"after one that leaves nothing": {config: "steps: {lint: {image: a, inputs: [], outputs: {}}, test: {image: a, inputs: []}}"},
		"after one that leaves nothing, without inputs": {
			config: "steps: {lint: {image: a, outputs: {}}, test: {image: a}}", want: []string{"steps.test"}, says: "if the checkout is all it needs, add `inputs: []`\n",
		},
		"one that runs after a failure too": {
			config: "steps: {build: {image: a, inputs: [], outputs: {p: a}}, mtr: {image: a, inputs: [build/p], outputs: {l: l}}, log: {image: a, when: {status: [success, failure]}, inputs: []}}",
			want:   []string{"steps.log"}, says: "a restart runs it together with build and mtr",
		},
		"with dependencies those it names": {
			config: "steps: {build: {image: a, depends_on: [], inputs: [], outputs: {p: a}}, mtr: {image: a, depends_on: [build], inputs: [build/p], outputs: {l: l}}, log: {image: a, depends_on: [mtr], when: {status: [success, failure]}, inputs: []}}",
			want:   []string{"steps.log"}, says: "a restart runs it together with mtr, and with them what",
		},
		"one that runs after a failure too and is brought the files": {
			config: "steps: {mtr: {image: a, inputs: [], outputs: {l: l}}, log: {image: a, when: {status: [success, failure]}, inputs: [mtr/l]}}",
		},
		"one that needs nothing of the others": {
			config: "steps: {mtr: {image: a, inputs: [], outputs: {l: l}}, tell: {image: a, when: {status: [success, failure]}, inputs: [], on_restart: alone}}",
		},
		"after one that prepares": {config: "steps: {login: {image: a, on_restart: run, inputs: []}, test: {image: a, inputs: []}}"},
		"the first, if it prepares": {
			config: "steps: {login: {image: a, on_restart: run}, build: {image: a, inputs: [], outputs: {p: a}}, test: {image: a, inputs: [build/p]}}", want: []string{"steps.login"}, says: "add `inputs: []`",
		},
		"the first, if nothing is credited then": {config: "steps: {login: {image: a, on_restart: run}, test: {image: a, inputs: []}}"},
		"after one with outputs":                 {config: "steps: {build: {image: a, outputs: {p: a}}, test: {image: a, inputs: [build/p]}}"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			workflow, err := yaml.ParseString(tt.config)
			require.NoError(t, err)
			var fields []string
			for _, note := range RestartNotes(workflow) {
				fields = append(fields, "steps."+note.Step)
				assert.Contains(t, note.Message+"\n"+note.Add, tt.says)
			}
			assert.Equal(t, tt.want, fields)
		})
	}
}

// An input of each step is one of all these: the notes and warnings see that.
func TestRestartNotesOfEachStep(t *testing.T) {
	const when = "when: { event: push }\n"
	judge := func(inputs string) []RestartNote {
		workflow, err := yaml.ParseString(when + "steps: { a: { image: a, commands: x, inputs: [], outputs: { p: a } }, b: { image: a, commands: x, inputs: [], outputs: { p: b } }, " +
			"sum: { image: a, commands: x, when: { status: [ success, failure ] }, inputs: [ " + inputs + " ] } }")
		require.NoError(t, err)
		return RestartNotes(workflow)
	}
	assert.Equal(t, judge("a/p, b/p"), judge("'*/p'"))
	assert.NotEqual(t, judge("a/p"), judge("'*/p'"))
}
