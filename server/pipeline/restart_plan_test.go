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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const planConfig = `
matrix:
  ARCH: [amd64, arm64]
skip_clone: true
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x], volumes: ['/s.sock:/s.sock']}
  - {name: test, image: i, commands: [x]}
  - {name: logs, image: i, commands: [x], on_finish: true}
`

// planned is a pipeline of planConfig: test failed on amd64, build on arm64.
type planned struct {
	store    store.Store
	repo     *model.Repo
	pipeline *model.Pipeline
	rows     []*model.Workflow
	// files are what a restart fetches, those it ran with if nil.
	files []*forge_types.FileMeta
	// secretsErr and repoErr are what the service of the secrets and the forge fail with.
	secretsErr, repoErr error
	// as changes the workflows before they are stored.
	as func(*model.Workflow)
}

func newPlanned(t *testing.T, more ...*forge_types.FileMeta) *planned {
	t.Helper()
	return newPlannedAs(t, func(*model.Workflow) {}, planConfig, more...)
}

func newPlannedAs(t *testing.T, as func(*model.Workflow), pkg string, more ...*forge_types.FileMeta) *planned {
	t.Helper()
	s := newMigratedStore(t)
	p := &planned{store: s, as: as, repo: &model.Repo{UserID: 1, FullName: "o/r", Owner: "o", Name: "r", Trusted: model.TrustedConfiguration{Volumes: true}}}
	require.NoError(t, s.CreateRepo(p.repo))
	p.pipeline = &model.Pipeline{RepoID: p.repo.ID, Event: model.EventPush, Status: model.StatusFailure}
	require.NoError(t, s.CreatePipeline(p.pipeline))
	var configs []*model.Config
	for _, f := range append([]*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(pkg)}}, more...) {
		config, err := findOrPersistPipelineConfig(s, p.pipeline, f)
		require.NoError(t, err)
		configs = append(configs, config)
	}
	require.NoError(t, linkPipelineConfigs(s, configs, p.pipeline.ID))
	p.add(t, "pkg", "amd64", "success", "success", "failure", "success")
	p.add(t, "pkg", "arm64", "failure", "skipped", "skipped", "success")
	return p
}

// add stores a workflow that failed, with its steps.
func (p *planned) add(t *testing.T, name, arch string, states ...model.StatusValue) *model.Workflow {
	t.Helper()
	w := &model.Workflow{
		PipelineID: p.pipeline.ID, PID: 100 * (len(p.rows) + 1), Name: name, State: model.StatusFailure, AgentID: 1, Backend: "docker",
		WorkspaceKey: "wp_" + arch,
	}
	if arch != "" {
		w.Environ = map[string]string{"ARCH": arch}
	}
	for i, state := range states {
		step := &model.Step{
			PipelineID: p.pipeline.ID, PID: w.PID + i + 1, PPID: w.PID, Name: []string{"build", "smoke", "test", "logs"}[i], UUID: fmt.Sprint(w.PID, i),
			State: state, Finalizer: i == 3, Type: model.StepTypeCommands,
		}
		if state != model.StatusSkipped {
			step.Started, step.Finished = 100, 100+int64(i+1)*10
		}
		w.Children = append(w.Children, step)
	}
	p.as(w)
	require.NoError(t, p.store.WorkflowsCreate([]*model.Workflow{w}))
	p.rows = append(p.rows, w)
	return w
}

func (p *planned) plan(t *testing.T, wishes StepWishes) (*RestartPlan, error) {
	t.Helper()
	github := forge_mocks.NewMockForge(t)
	github.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil).Maybe()
	github.On("Name").Return("github").Maybe()
	github.On("Repo", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, p.repoErr).Maybe()
	github.On("URL").Return("https://github.com").Maybe()
	manager := manager_mocks.NewMockManager(t)
	was := server.Config.Services.Manager
	server.Config.Services.Manager = manager
	t.Cleanup(func() { server.Config.Services.Manager = was })
	secrets := secret_service_mocks.NewMockService(t)
	secrets.On("SecretListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, p.secretsErr).Maybe()
	registries := registry_service_mocks.NewMockService(t)
	registries.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	configs := config_service_mocks.NewMockService(t)
	configs.On("Fetch", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, true).
		Return(func(_ context.Context, _ forge.Forge, _ *model.User, _ *model.Repo, _ *model.Pipeline, old []*forge_types.FileMeta, _ bool) ([]*forge_types.FileMeta, error) {
			if p.files != nil {
				return p.files, nil
			}
			return old, nil
		}).Maybe()
	manager.On("ForgeFromRepo", mock.Anything).Return(github, nil).Maybe()
	manager.On("SecretServiceFromRepo", mock.Anything).Return(secrets).Maybe()
	manager.On("RegistryServiceFromRepo", mock.Anything).Return(registries).Maybe()
	manager.On("ConfigServiceFromRepo", mock.Anything).Return(configs).Maybe()
	manager.On("EnvironmentService").Return(nil).Maybe()

	return p.planned(t, wishes)
}

// planned is plan once the services are there.
func (p *planned) planned(t *testing.T, wishes StepWishes) (*RestartPlan, error) {
	t.Helper()
	before, err := p.store.GetPipelineList(p.repo, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	plan, planErr := PlanRestartFailed(t.Context(), p.store, p.pipeline, &model.User{ID: 1}, p.repo, wishes)
	if planErr == nil {
		for _, w := range plan.Workflows { // it is compiled as planned
			for _, d := range w.Steps {
				_, staged := w.Stages[d.StepRef]
				assert.Equal(t, d.Action == continuation.Run, staged, "%s/%s", w.Name, d.Name)
			}
		}
	}
	after, err := p.store.GetPipelineList(p.repo, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a plan changes nothing")
	return plan, planErr
}

// toldPlan is a line per workflow: its variant, where it goes on, and what becomes
// of its steps.
func toldPlan(plan *RestartPlan) []string {
	var lines []string
	for _, w := range plan.Workflows {
		line := strings.TrimSpace(w.Name + " " + w.Environ["ARCH"])
		if w.Whole != nil {
			line += " whole: " + strings.TrimSpace(string(w.Whole.Code)+" "+w.Whole.Of)
		} else {
			line += " from " + w.From
		}
		for _, s := range w.Steps {
			line += fmt.Sprintf(" · %s %s", s.Name, s.Code)
		}
		lines = append(lines, line)
	}
	return lines
}

const wholeSteps = " · build whole · smoke whole · test whole · logs whole"

func TestPlanRestartFailed(t *testing.T) {
	arm := "pkg arm64 from build · build failed · smoke not_run · test not_run · logs finalizer"

	t.Run("each variant by itself", func(t *testing.T) {
		p := newPlanned(t)
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		assert.Equal(t, []string{"pkg amd64 from smoke · build passed · smoke outside · test failed · logs finalizer", arm}, toldPlan(plan))
		assert.Equal(t, p.pipeline.ID, plan.From.ID)
		w := plan.Workflows[0]
		assert.Equal(t, &WorkflowRun{WorkflowID: p.rows[0].ID, PipelineNumber: p.pipeline.Number, State: model.StatusFailure}, w.Ran)
		assert.Equal(t, "it mounts /s.sock of the machine, and test comes after it", w.Steps[1].Why)
		assert.Equal(t, p.rows[0].Children[0].ID, w.Steps[0].Ran.StepID)
		assert.Equal(t, "pkg(ARCH=amd64)/smoke", w.Refs[1])
		stage := func(name string, n int, kind compiler.StepKind) compiler.StepRef {
			return compiler.StepRef{Kind: kind, Name: name, N: n}
		}
		build, smoke := stage("build", 0, compiler.StepKindStep), stage("smoke", 0, compiler.StepKindStep)
		test, logs := stage("test", 0, compiler.StepKindStep), stage("logs", 0, compiler.StepKindFinalizer)
		assert.Equal(t, map[compiler.StepRef]int{smoke: 0, test: 1, logs: 2}, w.Stages)
		assert.Equal(t, map[compiler.StepRef]int{build: 0, smoke: 1, test: 2, logs: 3}, w.WholeStages)
	})

	t.Run("a wish", func(t *testing.T) {
		p := newPlanned(t)
		plan, err := p.plan(t, StepWishes{Credit: []string{"smoke"}})
		require.NoError(t, err)
		assert.Equal(t, []string{"pkg amd64 from test · build passed · smoke said · test failed · logs finalizer", arm}, toldPlan(plan))

		plan, err = p.planned(t, StepWishes{Credit: []string{"smoke"}, Run: []string{"pkg/build"}})
		require.NoError(t, err)
		assert.Equal(t, "pkg amd64 from test · build asked · smoke said · test failed · logs finalizer", toldPlan(plan)[0])
		assert.Equal(t, "this request runs it", plan.Workflows[0].Steps[0].Why)

		// what names a step closer goes before what names more
		plan, err = p.planned(t, StepWishes{Credit: []string{"pkg/smoke"}, Run: []string{"smoke"}})
		require.NoError(t, err)
		assert.Contains(t, toldPlan(plan)[0], "smoke said")
	})

	t.Run("a wish for one variant", func(t *testing.T) {
		p := newPlanned(t)
		steps, err := p.store.StepListFromWorkflowFind(p.rows[1])
		require.NoError(t, err)
		for i, state := range []model.StatusValue{"success", "success", "failure"} {
			steps[i].State, steps[i].Started, steps[i].Finished = state, 100, 110
			require.NoError(t, p.store.StepUpdate(steps[i]))
		}
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		ref := plan.Workflows[1].Refs[1]
		assert.Equal(t, "pkg(ARCH=arm64)/smoke", ref)
		plan, err = p.planned(t, StepWishes{Credit: []string{ref}})
		require.NoError(t, err)
		assert.Contains(t, toldPlan(plan)[0], "smoke outside")
		assert.Contains(t, toldPlan(plan)[1], "smoke said")
	})

	t.Run("a wish no step can have", func(t *testing.T) {
		p := newPlanned(t)
		_, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		for want, wishes := range map[string]StepWishes{
			"credit: no step nope in the workflows to run":                       {Credit: []string{"nope"}},
			"run: no step other/build in the workflows to run":                   {Run: []string{"other/build"}},
			"credit: test did not pass: only a step that passed can be credited": {Credit: []string{"test"}},
			"credit: smoke is to run as well":                                    {Credit: []string{"smoke"}, Run: []string{"smoke"}},
			"run: logs is a finalizer: it always runs":                           {Run: []string{"logs"}},
		} {
			_, err := p.planned(t, wishes)
			require.ErrorIs(t, err, &ErrBadRequest{})
			assert.EqualError(t, err, want)
		}
	})

	t.Run("a config that does not run now", func(t *testing.T) {
		p := newPlanned(t)
		p.repo.Trusted.Volumes = false
		_, err := p.plan(t, StepWishes{})
		require.ErrorIs(t, err, &ErrConflict{})
		assert.EqualError(t, err, "the config of the pipeline does not run now: Insufficient trust level to use `volumes`")

		p.files = []*forge_types.FileMeta{planFile("pkg", "when: {event: tag}")}
		_, err = p.plan(t, StepWishes{})
		require.ErrorIs(t, err, &ErrConflict{})
		assert.EqualError(t, err, "none of the failed workflows is part of the pipeline config anymore")
	})

	t.Run("workflows beside it", func(t *testing.T) {
		p := newPlanned(t, planFile("passed", ""), planFile("deploy", "depends_on: [pkg]"), planFile("after", "depends_on: [passed]"), planFile("fresh", ""))
		passed := p.passed(t, p.add(t, "passed", "", model.StatusSuccess))
		p.passed(t, p.add(t, "deploy", "", model.StatusSuccess))
		p.add(t, "after", "", model.StatusFailure)
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{
			"after from build · build failed", "deploy whole: after pkg · build whole", "fresh whole: new · build whole",
			"pkg amd64 from smoke · build passed · smoke outside · test failed · logs finalizer", arm,
		}, toldPlan(plan))
		require.Len(t, plan.Reused, 1)
		assert.Equal(t, passed.ID, plan.Reused[0].WorkflowID)
	})

	t.Run("nothing to restart", func(t *testing.T) {
		p := newPlanned(t)
		for _, w := range p.rows {
			p.passed(t, w)
		}
		p.pipeline.Status = model.StatusSuccess
		require.NoError(t, p.store.UpdatePipeline(p.pipeline))
		_, err := p.plan(t, StepWishes{})
		require.ErrorIs(t, err, &ErrBadRequest{})
	})

	t.Run("it went on from a step before", func(t *testing.T) {
		p := newPlanned(t)
		w := p.rows[0]
		w.ReusedSteps = []*model.ReusedStep{{Kind: "step", Name: "build", StepID: 4711, PipelineNumber: 3, State: model.StatusSuccess, Started: 1, Finished: 2}}
		require.NoError(t, p.store.WorkflowUpdate(w))
		// its own row of build is not of it
		steps, err := p.store.StepListFromWorkflowFind(w)
		require.NoError(t, err)
		steps[0].Name = "other"
		require.NoError(t, p.store.StepUpdate(steps[0]))
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		build := plan.Workflows[0].Steps[0]
		assert.Equal(t, []any{continuation.Passed, int64(4711), int64(3)}, []any{build.Code, build.Ran.StepID, build.Ran.PipelineNumber})
	})
}

func planFile(name, more string) *forge_types.FileMeta {
	return &forge_types.FileMeta{Name: ".woodpecker/" + name + ".yaml", Data: []byte("skip_clone: true\nsteps: [{name: build, image: i, commands: [x]}]\n" + more)}
}

func (p *planned) passed(t *testing.T, w *model.Workflow) *model.Workflow {
	t.Helper()
	w.State = model.StatusSuccess
	require.NoError(t, p.store.WorkflowUpdate(w))
	return w
}

// What is not known for sure to be as it was runs from the start.
func TestPlanRunsWhole(t *testing.T) {
	whole := func(why string) string { return "pkg amd64 whole: " + why + wholeSteps }
	const goesOn = "pkg amd64 from smoke · build passed · smoke outside · test failed · logs finalizer"
	on := func(backend string) func(*model.Workflow) {
		return func(w *model.Workflow) { w.Backend = backend }
	}
	for name, tt := range map[string]struct {
		as    func(*model.Workflow)
		files []*forge_types.FileMeta
		want  string
	}{
		"other bytes under the name":    {files: []*forge_types.FileMeta{{Name: "pkg", Data: []byte(planConfig + "\n# changed")}}, want: whole("config_changed")},
		"the same under the whole path": {files: []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(planConfig)}}, want: goesOn},
		"on the machine":                {as: on("local"), want: whole("workspace_not_kept")},
		"on Kubernetes":                 {as: on("kubernetes"), want: whole("workspace_not_kept")},
		"nobody knows where":            {as: on(""), want: whole("workspace_not_kept")},
		"it had no agent":               {as: func(w *model.Workflow) { w.AgentID, w.Backend = 0, "" }, want: whole("not_run")},
	} {
		t.Run(name, func(t *testing.T) {
			as := tt.as
			if as == nil {
				as = func(*model.Workflow) {}
			}
			p := newPlannedAs(t, as, planConfig)
			p.files = tt.files
			plan, err := p.plan(t, StepWishes{})
			require.NoError(t, err)
			assert.Equal(t, tt.want, toldPlan(plan)[0])
			if plan.Workflows[0].Whole != nil {
				plan, err = p.planned(t, StepWishes{Credit: []string{"build"}})
				require.NoError(t, err)
				require.NotEmpty(t, plan.Workflows[0].Mind, "a credit that does nothing is told")
				assert.Equal(t, continuation.NoteCreditIgnored, plan.Workflows[0].Mind[0].Code)
			}
		})
	}
}

// restartedAs adds a restart of the pipeline, which ended, with a config and
// variables of its own.
func (p *planned) restartedAs(t *testing.T, config string, restart *model.Pipeline) {
	t.Helper()
	restart.RepoID, restart.Event, restart.PartialRestart, restart.Parent = p.repo.ID, model.EventPush, true, p.pipeline.Number
	require.NoError(t, p.store.CreatePipeline(restart))
	stored, err := findOrPersistPipelineConfig(p.store, restart, &forge_types.FileMeta{Name: ".woodpecker/pkg.yaml", Data: []byte(config)})
	require.NoError(t, err)
	require.NoError(t, linkPipelineConfigs(p.store, []*model.Config{stored}, restart.ID))
	p.pipeline = restart
}

// tookOver is the workflow as a restart has it that did not run it again.
func tookOver(w *model.Workflow, number int64) *model.ReusedWorkflow {
	return &model.ReusedWorkflow{Name: w.Name, Environ: w.Environ, PipelineNumber: number, WorkflowID: w.ID, State: w.State}
}

// A workflow is compared with the pipeline it ran in, not with the newest restart.
func TestPlanOfAWorkflowTakenOver(t *testing.T) {
	t.Run("another config in the restart", func(t *testing.T) {
		p := newPlanned(t)
		first := p.rows[0]
		const other = planConfig + "\n# the restart's"
		p.restartedAs(t, other, &model.Pipeline{Status: model.StatusFailure, ReusedWorkflows: []*model.ReusedWorkflow{tookOver(first, p.pipeline.Number)}})
		p.add(t, "pkg", "arm64", "success", "success", "failure", "success")
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		assert.Equal(t, []string{
			"pkg amd64 whole: config_changed" + wholeSteps, "pkg arm64 from smoke · build passed · smoke outside · test failed · logs finalizer",
		}, toldPlan(plan))
	})

	t.Run("other variables in the restart", func(t *testing.T) {
		p := newPlanned(t)
		asked := p.pipeline
		p.restartedAs(t, planConfig, &model.Pipeline{
			Status: model.StatusFailure, AdditionalVariables: map[string]string{"SANITIZER": "address", "B": "1"},
			ReusedWorkflows: []*model.ReusedWorkflow{tookOver(p.rows[0], asked.Number)},
		})
		won, err := p.store.WorkflowsSupersede(map[int64]int64{p.rows[1].ID: 0}, p.pipeline.Number)
		require.NoError(t, err)
		require.True(t, won)
		p.add(t, "pkg", "arm64", "success", "success", "failure", "success")
		p.pipeline = asked
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		require.NotEqual(t, asked.ID, plan.From.ID)
		assert.Equal(t, []string{
			"pkg amd64 from smoke · build passed · smoke outside · test failed · logs finalizer", "pkg arm64 whole: variables_changed B, SANITIZER" + wholeSteps,
		}, toldPlan(plan))
	})

	t.Run("its pipeline was deleted", func(t *testing.T) {
		p := newPlanned(t)
		gone := *p.rows[0]
		gone.ID = 4711
		p.restartedAs(t, planConfig, &model.Pipeline{Status: model.StatusFailure, ReusedWorkflows: []*model.ReusedWorkflow{tookOver(&gone, 1)}})
		p.add(t, "pkg", "arm64", "failure")
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		assert.Equal(t, "pkg amd64 whole: run_gone"+wholeSteps, toldPlan(plan)[0])
	})

	t.Run("what it depends on ran again since", func(t *testing.T) {
		p := newPlanned(t)
		awaits := tookOver(p.rows[0], p.pipeline.Number)
		awaits.AwaitsRerun = true
		p.restartedAs(t, planConfig, &model.Pipeline{Status: model.StatusFailure, ReusedWorkflows: []*model.ReusedWorkflow{awaits}})
		p.add(t, "pkg", "arm64", "failure")
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		assert.Equal(t, "pkg amd64 whole: awaits_rerun"+wholeSteps, toldPlan(plan)[0])
	})
}

// The config is read a second time once it is known what runs again, and may have
// other steps then: which of those passed is not known.
func TestPlanOfAConfigThatChangesWithTheRestart(t *testing.T) {
	const cond = `, when: {evaluate: 'CI_PIPELINE_REUSED_WORKFLOWS %s ""'}}`
	step := func(name, when string) string {
		if when == "" {
			when = "}"
		} else {
			when = fmt.Sprintf(cond, when)
		}
		return "  - {name: " + name + ", image: i, commands: [x]" + when + "\n"
	}
	const head = "skip_clone: true\nsteps:\n"
	for name, tt := range map[string]struct {
		config, want string
		ran          []compiler.StepRef
		states       []model.StatusValue
	}{
		"a step of two of one name goes": {
			config: head + step("test", "==") + step("test", "") + step("last", ""), ran: []compiler.StepRef{{Name: "test"}, {Name: "test", N: 1}, {Name: "last"}}, states: []model.StatusValue{"success", "failure", "skipped"},
			want: "dup whole: steps_changed · test whole · last whole",
		},
		"one comes": {
			config: head + step("test", "!=") + step("test", "") + step("last", ""), ran: []compiler.StepRef{{Name: "test", N: 1}, {Name: "last"}}, states: []model.StatusValue{"failure", "skipped"},
			want: "dup whole: steps_changed · test whole · test whole · last whole",
		},
		"as many go as come": {
			config: head + step("a", "==") + step("b", "!=") + step("last", ""), ran: []compiler.StepRef{{Name: "a"}, {Name: "last"}}, states: []model.StatusValue{"failure", "skipped"},
			want: "dup whole: steps_changed · b whole · last whole",
		},
		"one that passed goes": {
			config: head + step("a", "==") + step("last", ""), ran: []compiler.StepRef{{Name: "a"}, {Name: "last"}}, states: []model.StatusValue{"success", "failure"},
			want: "dup whole: steps_changed · last whole",
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlannedAs(t, func(w *model.Workflow) {
				if w.Name == "dup" {
					named(w, tt.ran...)
				}
			}, planConfig, planFile("ok", ""), &forge_types.FileMeta{Name: ".woodpecker/dup.yaml", Data: []byte(tt.config)})
			p.passed(t, p.add(t, "ok", "", model.StatusSuccess))
			p.add(t, "dup", "", tt.states...)
			plan, err := p.plan(t, StepWishes{})
			require.NoError(t, err)
			assert.Contains(t, toldPlan(plan), tt.want)
			assert.Contains(t, toldPlan(plan)[len(plan.Workflows)-1]+toldPlan(plan)[1], "build passed", "the others go on")
		})
	}
}

// The items to run work in the volumes their runs before left, of the attempt that
// was the last, and have a network of their own.
func TestPlanGoesOnInTheVolume(t *testing.T) {
	for name, tt := range map[string]struct {
		as   func(*model.Workflow)
		want string
	}{
		"of the first attempt":  {as: func(*model.Workflow) {}, want: "wp_amd64"},
		"of the second":         {as: func(w *model.Workflow) { w.Attempt = 2 }, want: "wp_amd64-2"},
		"of a run before that":  {as: func(w *model.Workflow) { w.WorkspaceKept, w.Attempt = true, 2 }, want: "wp_amd64"},
		"none, as it runs anew": {as: func(w *model.Workflow) { w.Backend = "kubernetes" }},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlannedAs(t, tt.as, planConfig)
			_, err := p.plan(t, StepWishes{}) // has the services set
			require.NoError(t, err)
			source, err := findRestartSource(p.store, p.repo, p.pipeline)
			require.NoError(t, err)
			forge, err := restartForge(p.repo, p.pipeline)
			require.NoError(t, err)
			order := &restartOrder{forge: forge, store: p.store, user: &model.User{ID: 1}, repo: p.repo, asked: p.pipeline, source: source, bySteps: true}
			made, err := order.prepare(t.Context())
			require.NoError(t, err)
			restart, parseErr, err := order.plan(t.Context(), made)
			require.False(t, pipeline_errors.HasBlockingErrors(parseErr))
			require.NoError(t, err)
			config := restart.items[0].Config
			assert.Equal(t, tt.want != "", config.VolumeKept)
			if tt.want != "" {
				assert.Equal(t, tt.want, config.Volume)
				assert.Len(t, config.Stages, 3)
			}
			assert.NotContains(t, config.Network, "amd64")
			assert.Contains(t, config.Stages[0].Steps[0].Volumes, config.Volume+":/woodpecker")

			row := workflowsFromPipelineBuilder(&model.Pipeline{ID: 9}, restart.items[:1])[0]
			row.Attempt = 1
			assert.Equal(t, config.Volume, row.Volume())
			row.Attempt = 2 // of the restart: it goes on in what is kept, or has its own
			assert.Equal(t, tt.want == "", row.Volume() == config.Volume+"-2")
		})
	}
}

// The plan reads the config as the pipeline it goes on from does.
func TestPlanHasTheNumberOfItsSource(t *testing.T) {
	config := strings.Replace(planConfig, "  - {name: build,", `  - {name: first, image: i, commands: [x], when: {evaluate: 'CI_PIPELINE_NUMBER == "1"'}}
  - {name: build,`, 1)
	p := newPlannedAs(t, func(*model.Workflow) {}, config)
	require.EqualValues(t, 1, p.pipeline.Number)
	plan, err := p.plan(t, StepWishes{})
	require.NoError(t, err)
	assert.Contains(t, toldPlan(plan)[0], "first new")
}

// A restart that may be running already is refused by the plan too.
func TestPlanRefusesWhatARestartDoes(t *testing.T) {
	source := &restartSource{pipeline: &model.Pipeline{ID: 1, Status: model.StatusFailure}, unplaced: &model.Pipeline{ID: 5, Number: 7}}
	err := source.refusal(source.pipeline)
	require.ErrorIs(t, err, &ErrConflict{})
	assert.ErrorContains(t, err, "pipeline 5 #7 runs and may be a restart of this one")
}

// named gives the steps of the workflow the names, each with its place in the config.
func named(w *model.Workflow, steps ...compiler.StepRef) {
	for i, step := range w.Children {
		step.Name, step.N = steps[i].Name, steps[i].N
	}
}

// Of two steps of one name the when of each selects one or both, another in the
// restart than before: the one that ran is told by its place in the config.
func TestPlanOfOneNameTwice(t *testing.T) {
	const step = "  - {name: %s, image: i, commands: [x]%s}\n"
	when := func(cond string) string { return ", when: {evaluate: '" + cond + "'}" }
	config := func(first, second string) string {
		return "skip_clone: true\nsteps:\n" + fmt.Sprintf(step, "test", first) + fmt.Sprintf(step, "test", second) + fmt.Sprintf(step, "last", "")
	}
	for name, tt := range map[string]struct {
		config string
		ran    []compiler.StepRef
		states []model.StatusValue
		want   string
	}{
		"the first was for the first run alone, and passed": {
			config: config(when(`CI_PIPELINE_RERUNS == ""`), ""),
			ran:    []compiler.StepRef{{Name: "test"}, {Name: "test", N: 1}, {Name: "last"}},
			states: []model.StatusValue{"success", "failure", "skipped"},
			want:   "dup from test · test failed · last not_run",
		},
		"the first is for a restart alone": {
			config: config(when(`CI_PIPELINE_RERUNS != ""`), ""),
			ran:    []compiler.StepRef{{Name: "test", N: 1}, {Name: "last"}},
			states: []model.StatusValue{"success", "failure"},
			want:   "dup from test · test new · test after · last failed",
		},
		"one of them for each": {
			config: config(when(`CI_PIPELINE_RERUNS == ""`), when(`CI_PIPELINE_RERUNS != ""`)),
			ran:    []compiler.StepRef{{Name: "test"}, {Name: "last"}},
			states: []model.StatusValue{"success", "failure"},
			want:   "dup from test · test new · last failed",
		},
		"one of them once a workflow is taken over": {
			config: config(when(`CI_PIPELINE_REUSED_WORKFLOWS == ""`), when(`CI_PIPELINE_REUSED_WORKFLOWS != ""`)),
			ran:    []compiler.StepRef{{Name: "test"}, {Name: "last"}},
			states: []model.StatusValue{"success", "failure"},
			want:   "dup whole: steps_changed · test whole · last whole",
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlannedAs(t, func(w *model.Workflow) {
				if w.Name == "dup" {
					named(w, tt.ran...)
				}
			}, planConfig, planFile("ok", ""), &forge_types.FileMeta{Name: ".woodpecker/dup.yaml", Data: []byte(tt.config)})
			p.passed(t, p.add(t, "ok", "", model.StatusSuccess))
			p.add(t, "dup", "", tt.states...)
			plan, err := p.plan(t, StepWishes{})
			require.NoError(t, err)
			assert.Contains(t, toldPlan(plan), tt.want)
		})
	}
}

// A workflow the config has only once it is known what runs again is one that others
// depend on as well.
func TestPlanAfterAWorkflowThatComesLate(t *testing.T) {
	late := planFile("fetch", `when: {evaluate: 'CI_PIPELINE_REUSED_WORKFLOWS != ""'}`)
	use := &forge_types.FileMeta{Name: ".woodpecker/use.yaml", Data: []byte(`
skip_clone: true
depends_on: [{name: fetch, optional: true}]
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x]}
`)}
	p := newPlanned(t, planFile("ok", ""), late, use)
	p.passed(t, p.add(t, "ok", "", model.StatusSuccess))
	p.add(t, "use", "", model.StatusSuccess, model.StatusFailure)
	plan, err := p.plan(t, StepWishes{})
	require.NoError(t, err)
	assert.Subset(t, toldPlan(plan), []string{"fetch whole: new · build whole", "use whole: after fetch · build whole · smoke whole"})
	assert.Contains(t, toldPlan(plan)[0]+toldPlan(plan)[1]+toldPlan(plan)[2]+toldPlan(plan)[3], "pkg amd64 from smoke", "the others go on")

	t.Run("one that failed before, and comes late, goes on too", func(t *testing.T) {
		p := newPlanned(t, planFile("ok", ""), &forge_types.FileMeta{Name: ".woodpecker/later.yaml", Data: []byte(`
when: {evaluate: 'CI_PIPELINE_REUSED_WORKFLOWS != ""'}
skip_clone: true
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x]}
`)})
		p.passed(t, p.add(t, "ok", "", model.StatusSuccess))
		p.add(t, "later", "", model.StatusSuccess, model.StatusFailure)
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		assert.Contains(t, toldPlan(plan), "later from smoke · build passed · smoke failed")
		for _, w := range plan.Workflows {
			if w.Name == "later" {
				assert.Len(t, w.Stages, 1, "it is compiled as planned")
			}
		}
	})
}

// A workflow that goes on from a step, and ended before an agent took it, goes on
// from there still.
func TestPlanOfOneThatNeverStarted(t *testing.T) {
	p := newPlannedAs(t, func(w *model.Workflow) {
		if w.Environ["ARCH"] != "amd64" {
			return
		}
		w.AgentID, w.WorkspaceKept, w.State = 0, true, model.StatusCanceled
		for _, s := range w.Children[:2] {
			w.ReusedSteps = append(w.ReusedSteps, &model.ReusedStep{Kind: "step", Name: s.Name, StepID: 47, PipelineNumber: 3, State: model.StatusSuccess, Started: 1, Finished: 2})
		}
		w.Children = w.Children[2:]
		for _, s := range w.Children {
			s.State, s.Started, s.Finished = model.StatusCanceled, 0, 0
		}
	}, strings.Replace(planConfig, "volumes: ['/s.sock:/s.sock']", "", 1))
	plan, err := p.plan(t, StepWishes{})
	require.NoError(t, err)
	assert.Contains(t, toldPlan(plan)[0], "build passed")
	assert.Contains(t, toldPlan(plan)[0], "test not_run")
}

// The place of a step among those of its name is stored with it.
func TestWorkflowStepsHaveTheirPlace(t *testing.T) {
	workflow, err := yaml.ParseString("{skip_clone: true, steps: [{name: test, image: i, commands: [x], when: {event: tag}}, {name: test, image: i, commands: [x]}]}")
	require.NoError(t, err)
	config, err := compiler.New().Compile(workflow)
	require.NoError(t, err)
	item := &builder.Item{Workflow: &builder.Workflow{PID: 1}, Config: config}
	assert.Equal(t, 1, workflowsFromPipelineBuilder(&model.Pipeline{}, []*builder.Item{item})[0].Children[0].N)
}

// A step that passed runs again if a step to run, of its workflow or of one that
// runs after it, has files of it as input that are not kept.
func TestPlanOfFilesThatAreGone(t *testing.T) {
	const build = "{name: build, image: i, commands: [x], outputs: {packages: out}}"
	brought := "skip_clone: true\nsteps:\n  - " + build + "\n  - {name: smoke, image: i, commands: [x], inputs: [{step: build, output: packages, path: in}]}\n"
	made := "skip_clone: true\nsteps:\n  - " + build + "\n  - {name: smoke, image: i, commands: [x]}\n"
	use := func(more string) *forge_types.FileMeta {
		return &forge_types.FileMeta{Name: ".woodpecker/use.yaml", Data: []byte("skip_clone: true\ndepends_on: [lib]\n" + more + `
steps:
  - {name: build, image: i, commands: [x], inputs: [{workflow: lib, step: build, output: packages}]}
`)}
	}
	late := use(`when: {evaluate: 'CI_PIPELINE_REUSED_WORKFLOWS != ""'}`)
	kept := model.StepOutput{State: model.OutputKept, Expires: time.Now().Add(time.Hour).Unix()}
	expired := model.StepOutput{State: model.OutputKept, Expires: 1}
	sent := model.StepOutput{State: model.OutputPending}
	for name, tt := range map[string]struct {
		config string
		use    *forge_types.FileMeta
		output *model.StepOutput
		// credited: build was, by the workflow that failed, of a run whose step is
		// there or not.
		credited, deleted bool
		// fresh: the workflow ended right now.
		fresh bool
		want  string
	}{
		"on its way":                {config: brought, output: &sent, fresh: true, want: "lib from smoke · build passed · smoke failed"},
		"never sent":                {config: brought, output: &sent, want: "lib from build · build files_gone · smoke failed"},
		"kept":                      {config: brought, output: &kept, want: "lib from smoke · build passed · smoke failed"},
		"expired":                   {config: brought, output: &expired, want: "lib from build · build files_gone · smoke failed"},
		"not told of":               {config: brought, want: "lib from build · build files_gone · smoke failed"},
		"credited before":           {config: brought, output: &kept, credited: true, want: "lib from smoke · build passed · smoke failed"},
		"credited before, and gone": {config: brought, credited: true, deleted: true, want: "lib from build · build files_gone · smoke failed"},
		"needed by nobody":          {config: made, output: &expired, want: "lib from smoke · build passed · smoke failed"},
		"of another workflow":       {config: made, use: use(""), output: &expired, want: "lib from build · build files_gone · smoke failed"},
		"kept for another":          {config: made, use: use(""), output: &kept, want: "lib from smoke · build passed · smoke failed"},
		"of one that comes late":    {config: made, use: late, output: &expired, want: "lib from build · build files_gone · smoke failed"},
	} {
		t.Run(name, func(t *testing.T) {
			files := []*forge_types.FileMeta{planFile("ok", ""), {Name: ".woodpecker/lib.yaml", Data: []byte(tt.config)}}
			if tt.use != nil {
				files = append(files, tt.use)
			}
			var first *model.Workflow
			p := newPlannedAs(t, func(w *model.Workflow) {
				if w.Name == "lib" && tt.fresh {
					w.Finished = time.Now().Unix()
				}
				if w.Name != "lib" || !tt.credited {
					return
				}
				of := &model.ReusedStep{Kind: "step", Name: "build", StepID: 999, PipelineNumber: 1, State: model.StatusSuccess}
				if !tt.deleted {
					of.StepID = first.Children[0].ID
				}
				w.ReusedSteps, w.Children = []*model.ReusedStep{of}, w.Children[1:]
			}, planConfig, files...)
			p.passed(t, p.add(t, "ok", "", model.StatusSuccess))
			if tt.credited {
				first = p.add(t, "earlier", "", model.StatusSuccess)
				p.passed(t, first)
			}
			lib := p.add(t, "lib", "", model.StatusSuccess, model.StatusFailure)
			if tt.output != nil {
				o := *tt.output
				o.Name, o.PipelineID, o.StepID, o.Attempt = "packages", p.pipeline.ID, lib.Children[0].ID, 1
				if tt.credited {
					o.StepID = first.Children[0].ID
				}
				require.NoError(t, p.store.OutputsDeclare([]*model.StepOutput{&o}))
			}
			plan, err := p.plan(t, StepWishes{})
			require.NoError(t, err)
			assert.Contains(t, toldPlan(plan), tt.want)
		})
	}
}

// A step to run whose input is of a workflow that is taken over fails before it
// starts if the files are gone: the plan tells it.
func TestPlanNotesFilesOfAWorkflowTakenOver(t *testing.T) {
	lib := &forge_types.FileMeta{Name: ".woodpecker/lib.yaml", Data: []byte("skip_clone: true\nsteps: [{name: build, image: i, commands: [x], outputs: {packages: out}}]\n")}
	use := &forge_types.FileMeta{Name: ".woodpecker/use.yaml", Data: []byte(`
skip_clone: true
depends_on: [lib]
steps:
  - {name: build, image: i, commands: [x], inputs: [{workflow: lib, step: build, output: packages}]}
  - {name: smoke, image: i, commands: [x], inputs: [{workflow: lib, step: build, output: packages}]}
`)}
	const again = ": restart the whole pipeline to make it again"
	for name, tt := range map[string]struct {
		output *model.StepOutput
		as     func(*model.ReusedWorkflow, *model.Workflow)
		want   string
	}{
		"kept":                     {output: &model.StepOutput{State: model.OutputKept, Expires: time.Now().Add(time.Hour).Unix()}},
		"expired":                  {output: &model.StepOutput{State: model.OutputKept, Expires: 1}, want: "its files expired on 1970-01-01 00:00 UTC"},
		"not told of":              {want: "the server was not told of it"},
		"it still runs elsewhere":  {as: func(_ *model.ReusedWorkflow, row *model.Workflow) { row.State = model.StatusRunning }},
		"the step was not started": {as: func(_ *model.ReusedWorkflow, row *model.Workflow) { row.Children[0].State = model.StatusSkipped }, want: "the step did not run"},
		"its pipeline is deleted":  {as: func(r *model.ReusedWorkflow, _ *model.Workflow) { r.WorkflowID = 999 }, want: "pipeline #1 that made it was deleted"},
		"it did not run":           {as: func(r *model.ReusedWorkflow, _ *model.Workflow) { r.WorkflowID = 0 }, want: "the workflow did not run"},
	} {
		t.Run(name, func(t *testing.T) {
			taken := &model.ReusedWorkflow{Name: "lib", PipelineNumber: 1, State: model.StatusSuccess}
			var row *model.Workflow
			p := newPlannedAs(t, func(w *model.Workflow) {
				if w.Name == "lib" {
					row, w.State = w, model.StatusSuccess
					if tt.as != nil {
						tt.as(taken, w)
					}
				}
			}, planConfig, lib, use)
			id := p.add(t, "lib", "", model.StatusSuccess).ID
			if taken.WorkflowID == 0 && tt.want != "the workflow did not run" {
				taken.WorkflowID = id
			}
			if tt.output != nil {
				o := *tt.output
				o.Name, o.PipelineID, o.StepID, o.Attempt = "packages", p.pipeline.ID, row.Children[0].ID, 1
				require.NoError(t, p.store.OutputsDeclare([]*model.StepOutput{&o}))
			}
			failed := p.add(t, "use", "", model.StatusSuccess, model.StatusFailure)
			steps := newStepsPlanner(&restartOrder{store: p.store})
			workflow, err := yaml.ParseBytes(use.Data)
			require.NoError(t, err)
			config, err := compiler.New(compiler.WithWorkspaceFromURL("/woodpecker", "https://git.example/o/r"),
				compiler.WithSteps(func(ref compiler.StepRef) bool { return ref.Name == "smoke" })).Compile(workflow)
			require.NoError(t, err)
			planned := &PlannedWorkflow{Name: failed.Name, Workflow: new(continuation.Workflow)}
			item := &builder.Item{Workflow: &builder.Workflow{Name: "use"}, Config: config}
			require.NoError(t, steps.noteGone([]*builder.Item{item}, []*PlannedWorkflow{planned}, []*model.ReusedWorkflow{taken}))
			var texts []string
			for _, note := range planned.Mind {
				assert.Equal(t, continuation.NoteFilesGone, note.Code)
				texts = append(texts, note.Text)
			}
			if tt.want == "" {
				assert.Empty(t, texts)
				return
			}
			assert.Equal(t, []string{"step smoke needs packages of lib/build, which is taken over: " + tt.want + again}, texts, "not for build, which is credited")
		})
	}

	t.Run("in the plan", func(t *testing.T) {
		p := newPlanned(t, lib, use)
		p.passed(t, p.add(t, "lib", "", model.StatusSuccess))
		p.add(t, "use", "", model.StatusSuccess, model.StatusFailure)
		plan, err := p.plan(t, StepWishes{})
		require.NoError(t, err)
		for _, w := range plan.Workflows {
			if w.Name == "use" {
				require.Len(t, w.Mind, 1)
				assert.Equal(t, continuation.NoteFilesGone, w.Mind[0].Code)
			}
		}
	})
}

// An outage is no fault of the config: it is told as it is, to be tried again.
func TestPlanDuringAnOutage(t *testing.T) {
	p := newPlanned(t)
	p.secretsErr = context.DeadlineExceeded
	_, err := p.plan(t, StepWishes{})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, &ErrConflict{})
	assert.NotErrorIs(t, err, &ErrBadRequest{})

	for name, tt := range map[string]struct {
		err      error
		conflict bool
	}{
		"the forge is away":  {err: errors.New("no route"), conflict: false},
		"it has no such one": {err: forge_types.ErrRepoNotFound, conflict: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlannedAs(t, func(*model.Workflow) {}, "checkout: [{repo: o/other, path: other}]\n"+planConfig)
			p.repoErr = tt.err
			_, err := p.plan(t, StepWishes{})
			require.ErrorContains(t, err, "o/other")
			assert.Equal(t, tt.conflict, errors.Is(err, &ErrConflict{}), err)
		})
	}
}
