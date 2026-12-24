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
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
)

// The plan goes by what the config says of a step.
func TestPlanByTheConfig(t *testing.T) {
	t.Parallel()
	steps := compile(t, `
skip_clone: true
services: [{name: db, image: i}]
steps:
  - {name: build, image: i, commands: [x]}
  - {name: fill, image: i, commands: [x], on_restart: run, inputs: []}
  - {name: test, image: i, commands: [x], inputs: []}
`)
	w := Plan(steps, ranIn(steps, map[string]string{"test": "failure"}), nil, Files{})
	assert.Equal(t, []string{"db run beside", "build credit passed", "fill run asked", "test run failed"}, told(w))
	assert.Equal(t, "`on_restart` of its config runs it", w.Steps[2].Why)
}

// The linter notes each step for which a plan would run the workflow from the start,
// whichever failed, and no other.
func TestLinterNotesWhatThePlanMisses(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string]string{
		"one after another": "{name: a, image: i, commands: [x]}, {name: b, image: i, commands: [x]}, {name: c, image: i, commands: [x]}",
		"all name them":     "{name: a, image: i, commands: [x], inputs: []}, {name: b, image: i, commands: [x], inputs: []}",
		"with depends_on": "{name: a, image: i, commands: [x], depends_on: []}, {name: b, image: i, commands: [x], depends_on: [a]}, " +
			"{name: c, image: i, commands: [x], depends_on: [], inputs: []}",
		"detached steps between": "{name: a, image: i, commands: [x], depends_on: []}, {name: srv, image: i, commands: [x], detach: true, depends_on: [a], when: {status: [success, failure]}}, " +
			"{name: c, image: i, commands: [x], depends_on: [a], inputs: []}, {name: log, image: i, commands: [x], depends_on: [srv], inputs: [], when: {status: [success, failure]}}, " +
			"{name: end, image: i, commands: [x], on_finish: true, depends_on: [srv]}",
		"a detached step":   "{name: a, image: i, commands: [x]}, {name: serve, image: i, commands: [x], detach: true}, {name: b, image: i, commands: [x]}",
		"a finalizer":       "{name: a, image: i, commands: [x]}, {name: b, image: i, commands: [x], inputs: []}, {name: end, image: i, commands: [x], on_finish: true}",
		"one that prepares": "{name: login, image: i, commands: [x], on_restart: run}, {name: a, image: i, commands: [x], inputs: []}, {name: b, image: i, commands: [x], inputs: []}",
		"alone":             "{name: a, image: i, commands: [x]}",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			agrees(t, "skip_clone: true\nsteps: ["+steps+"]\n")
		})
	}
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // the same configs each time
	for range 400 {
		agrees(t, randomConfig(random))
	}
}

// Whatever ran and failed, and however often it was restarted, no step is credited that
// did not pass, or passed without a whole checkout, or on other code than the clone is
// held to, or on files that are made again, or after one that runs again.
func TestCreditsOnlyWhatPassedOnTheCode(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // the same restarts each time
	credited := 0
	for range 2000 {
		config := strings.Replace(randomConfig(random), "skip_clone: true\n", "", 1)
		steps := compile(t, config)
		for i := range steps {
			steps[i].Declared = true
		}
		on := make(map[int64]string) // the commit of the steps that passed on a whole checkout
		want := ""                   // that the clone is held to
		var reused []*model.ReusedStep
		var id int64
		runs := func(compiler.StepRef) bool { return true }
		for number := int64(1); number < 6; number++ {
			commit := []string{aCommit, aCommit, aCommit, strings.Repeat("b", 40), model.BuiltCommitUnknown, ""}[random.IntN(6)]
			cloned := random.IntN(4) > 0 && (want == "" || commit == want)
			var rows []*model.Step
			for i, s := range steps {
				if !runs(s.StepRef) {
					continue
				}
				id++
				row := &model.Step{ID: id, PID: i + 1, Name: s.Name, N: s.N, Started: 1, Finished: 2, State: model.StatusSuccess, Finalizer: s.Kind == compiler.StepKindFinalizer}
				switch {
				case s.Role == RoleClone:
					row.Type = model.StepTypeClone
					if !cloned {
						row.State = model.StatusFailure
					}
				case random.IntN(4) == 0:
					row.State = []model.StatusValue{model.StatusFailure, model.StatusSkipped, model.StatusKilled, model.StatusTimeout}[random.IntN(4)]
				}
				if cloned && row.State == model.StatusSuccess {
					on[id] = commit
				}
				rows = append(rows, row)
			}
			asked := func(ref compiler.StepRef) bool { return int(ref.Name[0])%5 == int(number) }
			w := Plan(steps, ran.Runs(&model.Workflow{State: model.StatusFailure, ReusedSteps: reused, BuiltCommit: commit}, number, rows), asked, Files{})
			reused, want = nil, ""
			for i, d := range w.Steps {
				if d.Action != Credit {
					continue
				}
				credited++
				require.True(t, model.IsFullCommit(on[d.Ran.StepID]), "%s of pipeline %d\n%s", d.Name, number, config)
				require.Contains(t, []string{"", on[d.Ran.StepID]}, want, "%s of pipeline %d\n%s", d.Name, number, config)
				want = on[d.Ran.StepID]
				for _, in := range steps[i].Inputs {
					j := slices.IndexFunc(steps, func(s Step) bool { return s.Name == in.Step })
					require.NotEqual(t, Run, w.Steps[j].Action, "%s takes files of %s\n%s", d.Name, in.Step, config)
				}
				for _, j := range steps[i].Before {
					before := w.Steps[j]
					require.False(t, before.Action == Run && before.Code != Asked && before.Code != Judged && before.Code != Beside, "%s after %s\n%s", d.Name, before.Name, config)
				}
				step := d.Ran.ReusedStep
				reused = append(reused, &step)
			}
			runs = w.Runs
		}
	}
	assert.Greater(t, credited, 1000)
}

// agrees checks that the linter notes the steps that some plan misses the inputs of.
func agrees(t *testing.T, config string) {
	t.Helper()
	compiled := compile(t, config)
	var may []string
	for _, s := range compiled {
		if s.Role == RoleStep || s.Role == RoleFinalizer {
			may = append(may, s.Name)
		}
	}
	missed, add := make(map[string]bool), make(map[string][]string)
	judges := make(map[string][]string)
	for failed := 1; failed < 1<<len(may); failed++ {
		states := make(map[string]string)
		for i, name := range may {
			if failed>>i&1 == 1 {
				states[name] = "failure"
			}
		}
		w := Plan(compiled, ranIn(compiled, states), nil, Files{})
		if w.Whole != nil && w.Whole.Code == WholeUndeclared {
			for _, name := range w.Whole.Of {
				missed[name] = true
			}
			for _, note := range w.Mind {
				if note.Code == NoteJudges {
					judges[note.Step] = sorted(note.Add)
					continue
				}
				add[note.Step] = sorted(note.Add)
			}
		}
	}
	workflow, err := yaml.ParseString(config)
	require.NoError(t, err)
	noted, adds := make(map[string]bool), make(map[string][]string)
	for _, note := range linter.RestartNotes(workflow) {
		switch note.Kind {
		case linter.NoteNoInputs:
			noted[note.Step], adds[note.Step] = true, sorted(note.Add)
		case linter.NoteJudges:
			if want, ok := judges[note.Step]; ok {
				assert.Equal(t, want, sorted(note.Add), config)
				delete(judges, note.Step)
			}
		}
	}
	assert.Empty(t, judges, config)
	assert.Equal(t, missed, noted, config)
	assert.Equal(t, add, adds, config)
}

// sorted are the lines in one order: that of the steps is not the same once compiled.
func sorted(lines string) []string {
	return slices.Sorted(strings.SplitSeq(lines, "\n"))
}

// randomConfig is one of up to six steps, one after another or with dependencies.
func randomConfig(random *rand.Rand) string {
	chance := func(of int) bool { return random.IntN(of) == 0 }
	config := "skip_clone: true\nsteps:\n"
	dag := chance(2)
	var before, made []string
	for i := range 1 + random.IntN(6) {
		name := string(rune('a' + i))
		if chance(6) {
			name = "\"" + name + ":\""
		}
		config += "  - {name: " + name + ", image: i, commands: [x]"
		detached, finalizer := chance(8), chance(6)
		switch {
		case detached:
			config += ", detach: true"
		case finalizer:
			config += ", on_finish: true"
		case chance(4):
			config += ", on_restart: run"
		}
		if finalizer && chance(2) {
			config += ", on_restart: alone"
		}
		if !detached && chance(2) {
			config += ", inputs: ["
			if len(made) > 0 && !finalizer && chance(2) { // which is a dependency
				config += "{step: " + made[random.IntN(len(made))] + ", output: o}"
			}
			config += "]"
		}
		if !detached && chance(3) {
			config += ", outputs: {o: out}"
			if !finalizer {
				made = append(made, name)
			}
		}
		if chance(6) {
			config += ", when: {status: [success, failure]}"
		}
		if finalizer && !detached && len(before) > 0 && chance(3) {
			config += ", depends_on: [" + before[random.IntN(len(before))] + "]"
		}
		if dag && (detached || !finalizer) {
			var deps []string
			for _, b := range before {
				if chance(3) {
					deps = append(deps, b)
				}
			}
			config += ", depends_on: [" + strings.Join(deps, ", ") + "]"
		}
		if detached || !finalizer {
			before = append(before, name)
		}
		config += "}\n"
	}
	return config
}
