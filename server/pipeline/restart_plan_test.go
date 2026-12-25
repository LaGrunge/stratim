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
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

const planConfig = `
matrix:
  ARCH: [amd64, arm64]
skip_clone: true
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x], volumes: ['/s.sock:/s.sock']}
  - {name: test, image: i, commands: [x], inputs: []}
  - {name: logs, image: i, commands: [x], on_finish: true, inputs: []}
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
	// secrets is the service of the secrets, one that has none if nil.
	secrets secret.Service
	// configErr is what the service of the config fails with; asked is called by each.
	configErr error
	asked     func(service string)
	turn      Turn
	// other is the repo the forge gives.
	other *model.Repo
	// as changes the workflows before they are stored.
	as func(*model.Workflow)
}

func newPlanned(t *testing.T, more ...*forge_types.FileMeta) *planned {
	t.Helper()
	return newPlannedAs(t, func(*model.Workflow) {}, planConfig, more...)
}

func newPlannedAs(t *testing.T, as func(*model.Workflow), pkg string, more ...*forge_types.FileMeta) *planned {
	t.Helper()
	p := storePlanned(t, as, pkg, more...)
	p.add(t, "pkg", "amd64", "success", "success", "failure", "success")
	p.add(t, "pkg", "arm64", "failure", "skipped", "skipped", "success")
	return p
}

// newPlannedWith has one workflow, pkg, whose steps ended in the states.
func newPlannedWith(t *testing.T, as func(*model.Workflow), pkg string, states ...model.StatusValue) *planned {
	t.Helper()
	p := storePlanned(t, as, pkg)
	p.add(t, "pkg", "", states...)
	return p
}

func storePlanned(t *testing.T, as func(*model.Workflow), pkg string, more ...*forge_types.FileMeta) *planned {
	t.Helper()
	s := newMigratedStore(t)
	p := &planned{store: s, as: as, repo: &model.Repo{UserID: 1, IsActive: true, FullName: "o/r", Owner: "o", Name: "r"}}
	require.NoError(t, s.CreateRepo(p.repo))
	storetest.SetSettings(t, s, p.repo, model.TrustedVolumes.Patch(true))
	// one of another repo, so that no id is the number
	other := &model.Repo{UserID: 1, FullName: "o/other-ids", Owner: "o", Name: "other-ids", ForgeRemoteID: "other-ids"}
	require.NoError(t, s.CreateRepo(other))
	require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: other.ID, Event: model.EventPush, Status: model.StatusSuccess}))
	p.pipeline = &model.Pipeline{RepoID: p.repo.ID, Event: model.EventPush, Status: model.StatusFailure}
	require.NoError(t, s.CreatePipeline(p.pipeline))
	require.NotEqual(t, p.pipeline.ID, p.pipeline.Number)
	var configs []*model.Config
	for _, f := range append([]*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(pkg)}}, more...) {
		config, err := findOrPersistPipelineConfig(s, p.pipeline, f)
		require.NoError(t, err)
		configs = append(configs, config)
	}
	require.NoError(t, linkPipelineConfigs(s, configs, p.pipeline.ID))
	return p
}

// add stores a workflow that failed, with its steps.
func (p *planned) add(t *testing.T, name, arch string, states ...model.StatusValue) *model.Workflow {
	t.Helper()
	w := &model.Workflow{
		PipelineID: p.pipeline.ID, PID: 100 * (len(p.rows) + 1), Name: name, State: model.StatusFailure, AgentID: 1,
		BuiltCommit: strings.Repeat("a", 40),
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
	p.services(t)
	return p.planned(t, wishes)
}

// order is a restart of the pipeline as it is made, and the pipeline it makes.
func (p *planned) order(t *testing.T) (*restartOrder, *model.Pipeline) {
	t.Helper()
	forge, err := restartForge(p.repo, p.pipeline)
	require.NoError(t, err)
	source, err := findRestartSource(p.store, p.repo, p.pipeline)
	require.NoError(t, err)
	is, err := store.SettingsOf(p.store, p.repo)
	require.NoError(t, err)
	order := &restartOrder{is: is, forge: forge, store: p.store, user: &model.User{ID: 1}, repo: p.repo, asked: p.pipeline, source: source}
	made, err := order.prepare(t.Context())
	require.NoError(t, err)
	return order, made
}

// services are those a restart asks.
func (p *planned) services(t *testing.T) {
	t.Helper()
	ask := func(service string) func(mock.Arguments) {
		return func(mock.Arguments) {
			if p.asked != nil {
				p.asked(service)
			}
		}
	}
	github := forge_mocks.NewMockForge(t)
	github.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil).Maybe()
	github.On("Name").Return("github").Maybe()
	github.On("Repo", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(ask("forge")).Return(p.other, p.repoErr).Maybe()
	github.On("BranchHead", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(ask("forge")).Return(&model.Commit{SHA: "new"}, nil).Maybe()
	github.On("URL").Return("https://github.com").Maybe()
	manager := manager_mocks.NewMockManager(t)
	plugins := server.Config.Pipeline.TrustedClonePlugins
	server.Config.Pipeline.TrustedClonePlugins = []string{"docker.io/woodpeckerci/plugin-git"}
	t.Cleanup(func() { server.Config.Pipeline.TrustedClonePlugins = plugins })
	was := server.Config.Services.Manager
	server.Config.Services.Manager = manager
	t.Cleanup(func() { server.Config.Services.Manager = was })
	secrets := secret_service_mocks.NewMockService(t)
	secrets.On("SecretListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(ask("secrets")).Return(nil, p.secretsErr).Maybe()
	registries := registry_service_mocks.NewMockService(t)
	registries.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(ask("registries")).Return(nil, nil).Maybe()
	configs := config_service_mocks.NewMockService(t)
	configs.On("Fetch", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(func(_ context.Context, _ forge.Forge, _ *model.User, _ *model.Repo, _ string, _ *model.Pipeline, old []*forge_types.FileMeta, _ bool) ([]*forge_types.FileMeta, error) {
			ask("config")(nil)
			if p.configErr != nil {
				return nil, p.configErr
			}
			if p.files != nil {
				return p.files, nil
			}
			return old, nil
		}).Maybe()
	manager.On("ForgeFromRepo", mock.Anything).Return(github, nil).Maybe()
	if p.secrets != nil {
		manager.On("SecretServiceOf", mock.Anything).Return(p.secrets).Maybe()
	}
	manager.On("SecretServiceOf", mock.Anything).Return(secrets).Maybe()
	manager.On("RegistryServiceOf", mock.Anything).Return(registries).Maybe()
	manager.On("ConfigServiceOf", mock.Anything).Return(configs).Maybe()
	manager.On("EnvironmentService").Return(nil).Maybe()
}

// planned is plan once the services are there.
func (p *planned) planned(t *testing.T, wishes StepWishes) (*RestartPlan, error) {
	t.Helper()
	before, err := p.store.GetPipelineList(p.repo, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(t, err)
	plan, planErr := PlanRestartFailed(t.Context(), p.store, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{Run: wishes, Turn: p.turn})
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
			line += " whole: " + strings.TrimSpace(string(w.Whole.Code)+" "+strings.Join(w.Whole.Of, ", "))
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
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		assert.Equal(t, []string{"pkg amd64 from test · build passed · smoke passed · test failed · logs finalizer", arm}, toldPlan(plan))
		assert.Equal(t, p.pipeline.ID, plan.From.ID)
		w := plan.Workflows[0]
		assert.Equal(t, &WorkflowRun{WorkflowID: p.rows[0].ID, PipelineNumber: p.pipeline.Number, State: model.StatusFailure}, w.Ran)
		assert.Equal(t, p.rows[0].Children[0].ID, w.Steps[0].Ran.StepID)
		assert.Equal(t, "pkg(ARCH=amd64)/smoke", w.Refs[1])
		stage := func(name string, n int, kind compiler.StepKind) compiler.StepRef {
			return compiler.StepRef{Kind: kind, Name: name, N: n}
		}
		build, smoke := stage("build", 0, compiler.StepKindStep), stage("smoke", 0, compiler.StepKindStep)
		test, logs := stage("test", 0, compiler.StepKindStep), stage("logs", 0, compiler.StepKindFinalizer)
		assert.Equal(t, map[compiler.StepRef]int{test: 0, logs: 1}, w.Stages)
		assert.Equal(t, map[compiler.StepRef]int{build: 0, smoke: 1, test: 2, logs: 3}, w.WholeStages)
	})

	t.Run("a wish", func(t *testing.T) {
		p := newPlanned(t)
		p.files = nil
		plan, err := p.plan(t, StepWishes{"pkg/build"})
		require.NoError(t, err)
		assert.Equal(t, "pkg amd64 whole: undeclared build"+wholeSteps, toldPlan(plan)[0], "it names no inputs")
		require.Len(t, plan.Workflows[0].Mind, 1)
		assert.Equal(t, []any{continuation.NoteAddInputs, "build", "inputs: []"},
			[]any{plan.Workflows[0].Mind[0].Code, plan.Workflows[0].Mind[0].Step, plan.Workflows[0].Mind[0].Add})
	})

	t.Run("a wish for one variant", func(t *testing.T) {
		p := newPlannedAs(t, func(w *model.Workflow) {
			for i, state := range []model.StatusValue{"success", "success", "failure"} {
				w.Children[i].State, w.Children[i].Started, w.Children[i].Finished = state, 100, 110
			}
		}, strings.ReplaceAll(planConfig, "'/s.sock:/s.sock']}", "'/s.sock:/s.sock'], inputs: []}"))
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		ref := plan.Workflows[1].Refs[1]
		assert.Equal(t, "pkg(ARCH=arm64)/smoke", ref)
		plan, err = p.planned(t, StepWishes{ref})
		require.NoError(t, err)
		assert.Contains(t, toldPlan(plan)[0], "smoke passed")
		assert.Contains(t, toldPlan(plan)[1], "from test · build passed · smoke asked · test failed")
		assert.Equal(t, "this request runs it", plan.Workflows[1].Steps[1].Why)
	})

	t.Run("a wish no step can have", func(t *testing.T) {
		p := newPlanned(t)
		_, err := p.plan(t, nil)
		require.NoError(t, err)
		for want, name := range map[string]string{
			"run: no step other/build in the workflows to run": "other/build",
			"run: logs is a finalizer: it always runs":         "logs",
		} {
			_, err := p.planned(t, StepWishes{name})
			require.ErrorIs(t, err, &ErrBadRequest{})
			assert.EqualError(t, err, want)
		}
	})

	t.Run("a config that does not run now", func(t *testing.T) {
		p := newPlanned(t)
		storetest.SetSettings(t, p.store, p.repo, model.TrustedVolumes.Patch(false))
		_, err := p.plan(t, nil)
		require.ErrorIs(t, err, &ErrConflict{})
		assert.EqualError(t, err, "the config of the pipeline does not run now: Insufficient trust level to use `volumes`")

		p.files = []*forge_types.FileMeta{planFile("pkg", "when: {event: tag}")}
		_, err = p.plan(t, nil)
		require.ErrorIs(t, err, &ErrConflict{})
		assert.EqualError(t, err, "none of the failed workflows is part of the pipeline config anymore")
	})

	t.Run("workflows beside it", func(t *testing.T) {
		p := newPlanned(t, planFile("passed", ""), planFile("deploy", "depends_on: [pkg]"), planFile("after", "depends_on: [passed]"), planFile("fresh", ""))
		passed := p.passed(t, p.add(t, "passed", "", model.StatusSuccess))
		p.passed(t, p.add(t, "deploy", "", model.StatusSuccess))
		p.add(t, "after", "", model.StatusFailure)
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{
			"after from build · build failed", "deploy whole: after pkg · build whole", "fresh whole: new · build whole",
			"pkg amd64 from test · build passed · smoke passed · test failed · logs finalizer", arm,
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
		_, err := p.plan(t, nil)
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
		plan, err := p.plan(t, nil)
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
	const goesOn = "pkg amd64 from test · build passed · smoke passed · test failed · logs finalizer"
	for name, tt := range map[string]struct {
		as    func(*model.Workflow)
		files []*forge_types.FileMeta
		want  string
	}{
		"other bytes under the name":    {files: []*forge_types.FileMeta{{Name: "pkg", Data: []byte(planConfig + "\n# changed")}}, want: whole("config_changed")},
		"the same under the whole path": {files: []*forge_types.FileMeta{{Name: ".woodpecker/pkg.yaml", Data: []byte(planConfig)}}, want: goesOn},
		"it had no agent":               {as: func(w *model.Workflow) { w.AgentID = 0 }, want: whole("not_run")},
	} {
		t.Run(name, func(t *testing.T) {
			as := tt.as
			if as == nil {
				as = func(*model.Workflow) {}
			}
			p := newPlannedAs(t, as, planConfig)
			p.files = tt.files
			plan, err := p.plan(t, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.want, toldPlan(plan)[0])
		})
	}
}

// One file of jsonnet has many workflows: only one that comes out otherwise runs again,
// with what depends on it, not one that only the variables change.
func TestPlanComparesWhatJsonnetMakes(t *testing.T) {
	const config = `
local vars = (import 'stratim.libsonnet').vars;
local step(name, more={}) = { name: name, image: 'i', commands: ['x'] } + more;
{
  lint: { skip_clone: true, steps: [step('lint', if std.objectHas(vars, 'DEBUG') then { environment: { DEBUG: vars.DEBUG } } else {})] },
  unit: { skip_clone: true, steps: [step('unit')] },
  report: { skip_clone: true, depends_on: ['unit'], steps: [step('report')] },
  mtr: { skip_clone: true, steps: [step('build'), step('smoke', { inputs: [] })] },
}`
	for name, tt := range map[string]struct {
		was, is string
		want    []string // what runs, and why if from the start
	}{
		"another comment":        {config, "// a comment\n" + config, []string{"mtr"}},
		"another step in one":    {config, strings.Replace(config, "[step('unit')]", "[step('unit'), step('more')]", 1), []string{"mtr", "report after", "unit config_changed"}},
		"of the one that failed": {config, strings.Replace(config, "step('build')", "step('build', { pull: true })", 1), []string{"mtr config_changed"}},
		"the old does not evaluate": {
			"local x = error 'no'; x", config, []string{"lint config_changed", "mtr config_changed", "report after", "unit config_changed"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := storePlanned(t, func(w *model.Workflow) {
				if w.Name != "mtr" {
					w.State = model.StatusSuccess
				}
			}, "", &forge_types.FileMeta{Name: ".woodpecker.jsonnet", Data: []byte(tt.was)})
			for _, passed := range []string{"lint", "unit", "report"} {
				p.add(t, passed, "", "success")
			}
			p.add(t, "mtr", "", "success", "failure")
			p.files = []*forge_types.FileMeta{{Name: ".woodpecker.jsonnet", Data: []byte(tt.is)}}
			p.services(t)
			order, _ := p.order(t)
			order.envs = map[string]string{"DEBUG": "1"}
			made, err := order.prepare(t.Context())
			require.NoError(t, err)
			planned, parseErr, err := order.plan(t.Context(), made)
			require.NoError(t, err)
			require.False(t, pipeline_errors.HasBlockingErrors(parseErr), "%v", parseErr)
			var runs []string
			for _, w := range planned.workflows {
				if w.Whole != nil && w.Whole.Code != continuation.WholeVariables {
					runs = append(runs, w.Name+" "+string(w.Whole.Code))
				} else {
					runs = append(runs, w.Name)
				}
			}
			slices.Sort(runs)
			assert.Equal(t, tt.want, runs)
		})
	}
}

// The clone of a pull request that merges the target branch may have other code now.
func TestPlanOfAMergedPullRequest(t *testing.T) {
	const config = `
clone: {git: {image: docker.io/woodpeckerci/plugin-git, settings: {merge_pull_request: true}}}
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x]}
  - {name: test, image: i, commands: [x], inputs: []}
`
	cloned := func(w *model.Workflow) {
		w.Children = append(w.Children, &model.Step{
			PipelineID: w.PipelineID, PID: w.PID + 50, PPID: w.PID, Name: "git", UUID: fmt.Sprint(w.PID, "clone"),
			Type: model.StepTypeClone, State: model.StatusSuccess, Started: 90, Finished: 95,
		})
	}
	for event, code := range map[model.WebhookEvent]continuation.WholeCode{model.EventPull: continuation.WholeMerge, model.EventPush: ""} {
		p := newPlannedWith(t, cloned, config, model.StatusSuccess, model.StatusSuccess, model.StatusFailure)
		p.pipeline.Event = event
		require.NoError(t, p.store.UpdatePipeline(p.pipeline))
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		if code == "" {
			assert.Nil(t, plan.Workflows[0].Whole, event)
			continue
		}
		require.NotNil(t, plan.Workflows[0].Whole, event)
		assert.Equal(t, code, plan.Workflows[0].Whole.Code)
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
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		assert.Equal(t, []string{
			"pkg amd64 whole: config_changed" + wholeSteps, "pkg arm64 from test · build passed · smoke passed · test failed · logs finalizer",
		}, toldPlan(plan))
	})

	t.Run("other variables in the restart", func(t *testing.T) {
		p := newPlanned(t)
		asked := p.pipeline
		p.restartedAs(t, planConfig, &model.Pipeline{
			Status: model.StatusFailure, AdditionalVariables: map[string]string{"SANITIZER": "address", "B": "1"},
			ReusedWorkflows: []*model.ReusedWorkflow{tookOver(p.rows[0], asked.Number)},
		})
		restartedBy(t, p.store, p.pipeline.Number, p.rows[1])
		p.add(t, "pkg", "arm64", "success", "success", "failure", "success")
		p.pipeline = asked
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		require.NotEqual(t, asked.ID, plan.From.ID)
		assert.Equal(t, []string{
			"pkg amd64 from test · build passed · smoke passed · test failed · logs finalizer", "pkg arm64 whole: variables_changed B, SANITIZER" + wholeSteps,
		}, toldPlan(plan))
	})

	t.Run("its pipeline was deleted", func(t *testing.T) {
		p := newPlanned(t)
		gone := *p.rows[0]
		gone.ID = 4711
		p.restartedAs(t, planConfig, &model.Pipeline{Status: model.StatusFailure, ReusedWorkflows: []*model.ReusedWorkflow{tookOver(&gone, 1)}})
		p.add(t, "pkg", "arm64", "failure")
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		assert.Equal(t, "pkg amd64 whole: run_gone"+wholeSteps, toldPlan(plan)[0])
	})

	t.Run("what it depends on ran again since", func(t *testing.T) {
		p := newPlanned(t)
		awaits := tookOver(p.rows[0], p.pipeline.Number)
		awaits.AwaitsRerun = true
		p.restartedAs(t, planConfig, &model.Pipeline{Status: model.StatusFailure, ReusedWorkflows: []*model.ReusedWorkflow{awaits}})
		p.add(t, "pkg", "arm64", "failure")
		plan, err := p.plan(t, nil)
		require.NoError(t, err)
		assert.Equal(t, "pkg amd64 whole: awaits_rerun"+wholeSteps, toldPlan(plan)[0])
	})
}

// What passed runs again if the config is another now, but not for variables given for
// what failed: it is told, with their names, and kept with the pipeline.
func TestPlanOfPassedWorkflows(t *testing.T) {
	const lint = "skip_clone: true\nsteps: [{name: lint, image: i, commands: [x]}]"
	passed := func(t *testing.T) *planned {
		t.Helper()
		p := storePlanned(t, func(w *model.Workflow) {
			if w.Name == "lint" {
				w.State = model.StatusSuccess
			}
		}, planConfig, &forge_types.FileMeta{Name: ".woodpecker/lint.yaml", Data: []byte(lint)})
		p.add(t, "pkg", "amd64", "success", "success", "failure", "success")
		p.add(t, "pkg", "arm64", "success", "success", "success", "success").State = model.StatusSuccess
		require.NoError(t, p.store.WorkflowUpdate(p.rows[1]))
		p.add(t, "lint", "", "success")
		return p
	}
	reused := func(plan *RestartPlan) (told []string) {
		for _, r := range plan.Reused {
			told = append(told, strings.Join(strings.Fields(r.Name+" "+r.Environ["ARCH"]+" "+strings.Join(r.OtherVariables, ",")), " "))
		}
		return told
	}

	p := passed(t)
	plan, err := p.plan(t, nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"lint", "pkg arm64"}, reused(plan))
	assert.NotContains(t, strings.Join(plan.Warnings, "\n"), "other variables")

	p = passed(t)
	p.files = []*forge_types.FileMeta{{Name: "pkg", Data: []byte(planConfig)}, {Name: "lint", Data: []byte(lint + "\n# changed")}}
	plan, err = p.plan(t, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"pkg arm64"}, reused(plan), "the config of the other is as it was")
	require.Len(t, plan.Workflows, 2)
	for _, w := range plan.Workflows {
		if w.Name == "lint" {
			assert.Equal(t, continuation.WholeConfig, w.Whole.Code)
		} else {
			assert.Nil(t, w.Whole, "it goes on from its step")
		}
	}

	p = passed(t)
	p.services(t)
	order, _ := p.order(t)
	order.envs = map[string]string{"DEBUG": "secret value", "A": "1"}
	prepared, err := order.prepare(t.Context())
	require.NoError(t, err)
	made, err := order.make(t.Context(), prepared)
	require.NoError(t, err)
	const warned = "ran with other variables than this restart has, and not run again: lint, pkg (A, DEBUG). Restart the whole pipeline to have them run with these"
	assert.Contains(t, made.told().Warnings, warned)
	stored, err := p.store.GetPipeline(made.pipeline.ID)
	require.NoError(t, err)
	require.Len(t, stored.ReusedWorkflows, 2)
	for _, r := range stored.ReusedWorkflows {
		assert.Equal(t, []string{"A", "DEBUG"}, r.OtherVariables)
	}

	// the next has the names too, though the pipeline they passed in is deleted
	stored.Status = model.StatusFailure
	require.NoError(t, p.store.UpdatePipeline(stored))
	made.pipeline.Workflows[0].State = model.StatusFailure
	require.NoError(t, p.store.WorkflowUpdate(made.pipeline.Workflows[0]))
	require.NoError(t, p.store.DeletePipeline(p.pipeline))
	p.pipeline = stored
	plan, err = p.plan(t, nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"lint A,DEBUG", "pkg arm64 A,DEBUG"}, reused(plan))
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
		return "  - {name: " + name + ", image: i, commands: [x], inputs: []" + when + "\n"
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
			plan, err := p.plan(t, nil)
			require.NoError(t, err)
			assert.Contains(t, toldPlan(plan), tt.want)
			assert.Contains(t, toldPlan(plan)[len(plan.Workflows)-1]+toldPlan(plan)[1], "build passed", "the others go on")
		})
	}
}

// The plan reads the config as the pipeline a restart makes does: with its number,
// and the pipeline before it.
func TestPlanHasTheNumberOfTheRestart(t *testing.T) {
	for name, when := range map[string]string{
		"its number":              `CI_PIPELINE_NUMBER == "3"`,
		"the one before it":       `CI_PREV_PIPELINE_NUMBER == "2"`,
		"the one it is made from": `CI_PIPELINE_PARENT == "1"`,
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlanned(t, planFile("late", "when: {evaluate: '"+when+"'}"))
			require.EqualValues(t, 1, p.pipeline.Number)
			require.NoError(t, p.store.CreatePipeline(&model.Pipeline{RepoID: p.repo.ID, Event: model.EventPush, Status: model.StatusSuccess}))
			plan, err := p.plan(t, nil)
			require.NoError(t, err)
			assert.Contains(t, toldPlan(plan), "late whole: new · build whole")
		})
	}
}

// A checkout first resolved by a restart is compared with that of the pipeline before.
func TestPlanComparesACheckout(t *testing.T) {
	p := newPlannedAs(t, func(*model.Workflow) {}, "checkout: [{repo: o/other, path: other}]\n"+planConfig)
	require.NoError(t, p.store.CreatePipeline(&model.Pipeline{
		RepoID: p.repo.ID, Event: model.EventPush, Checkout: []*model.CheckoutRepo{{Repo: "o/other", SHA: "old"}},
	}))
	p.other = &model.Repo{FullName: "o/other", Branch: "main", Clone: "https://github.com/o/other.git"}
	p.services(t)
	was := server.Config.Pipeline.DefaultClonePlugin
	server.Config.Pipeline.DefaultClonePlugin = "clone"
	t.Cleanup(func() { server.Config.Pipeline.DefaultClonePlugin = was })
	order, pipeline := p.order(t)
	require.NoError(t, order.try(t.Context(), pipeline))
	made := order.tried.draft
	require.Len(t, made.Checkout, 1)
	assert.Equal(t, "old", made.Checkout[0].PrevSHA)
	assert.EqualValues(t, 2, made.Checkout[0].PrevNumber)
	assert.True(t, made.Checkout[0].Moved)
}

// A plan nobody waits for any more is not finished.
func TestPlanIsGivenUp(t *testing.T) {
	p := newPlanned(t)
	p.services(t)
	order, made := p.order(t)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	err := order.try(ctx, made)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, &ErrConflict{})
}

// A restart that may be running already is refused by the plan too.
func TestPlanRefusesWhatARestartDoes(t *testing.T) {
	source := &restartSource{pipeline: &model.Pipeline{ID: 1, Status: model.StatusFailure}, unplaced: &model.Pipeline{ID: 5, Number: 7}}
	err := source.refusal(source.pipeline)
	require.ErrorIs(t, err, &ErrConflict{})
	assert.True(t, strings.HasPrefix(err.Error(), "#7 runs and may be a restart of this one"), "the number, not the id: %s", err)
	conflict, _ := errors.AsType[*ErrConflict](err)
	assert.Equal(t, int64(5), conflict.PipelineID)

	source = &restartSource{pipeline: &model.Pipeline{ID: 34, Number: 35, Status: model.StatusRunning}}
	err = source.refusal(&model.Pipeline{ID: 30, Number: 31})
	require.ErrorIs(t, err, &ErrConflict{})
	assert.ErrorContains(t, err, "were restarted in #35 already")
	assert.NotContains(t, err.Error(), "34")
	conflict, _ = errors.AsType[*ErrConflict](err)
	assert.Equal(t, int64(34), conflict.PipelineID)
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
	const step = "  - {name: %s, image: i, commands: [x], inputs: []%s}\n"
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
			plan, err := p.plan(t, nil)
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
  - {name: smoke, image: i, commands: [x], inputs: []}
`)}
	p := newPlanned(t, planFile("ok", ""), late, use)
	p.passed(t, p.add(t, "ok", "", model.StatusSuccess))
	p.add(t, "use", "", model.StatusSuccess, model.StatusFailure)
	plan, err := p.plan(t, nil)
	require.NoError(t, err)
	assert.Subset(t, toldPlan(plan), []string{"fetch whole: new · build whole", "use whole: after fetch · build whole · smoke whole"})
	assert.Contains(t, toldPlan(plan)[0]+toldPlan(plan)[1]+toldPlan(plan)[2]+toldPlan(plan)[3], "pkg amd64 from test", "the others go on")

	t.Run("one that failed before, and comes late, goes on too", func(t *testing.T) {
		p := newPlanned(t, planFile("ok", ""), &forge_types.FileMeta{Name: ".woodpecker/later.yaml", Data: []byte(`
when: {evaluate: 'CI_PIPELINE_REUSED_WORKFLOWS != ""'}
skip_clone: true
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x], inputs: []}
`)})
		p.passed(t, p.add(t, "ok", "", model.StatusSuccess))
		p.add(t, "later", "", model.StatusSuccess, model.StatusFailure)
		plan, err := p.plan(t, nil)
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
		w.AgentID, w.State = 0, model.StatusCanceled
		for _, s := range w.Children[:2] {
			w.ReusedSteps = append(w.ReusedSteps, &model.ReusedStep{Kind: "step", Name: s.Name, StepID: 47, PipelineNumber: 3, State: model.StatusSuccess, Started: 1, Finished: 2})
		}
		w.Children = w.Children[2:]
		for _, s := range w.Children {
			s.State, s.Started, s.Finished = model.StatusCanceled, 0, 0
		}
	}, planConfig)
	plan, err := p.plan(t, nil)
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
	logs := strings.Replace(brought, "output: packages, path: in", "output: packages, optional: true", 1)
	made := "skip_clone: true\nsteps:\n  - " + build + "\n  - {name: smoke, image: i, commands: [x], inputs: []}\n"
	use := func(more string) *forge_types.FileMeta {
		return &forge_types.FileMeta{Name: ".woodpecker/use.yaml", Data: []byte("skip_clone: true\ndepends_on: [lib]\n" + more + `
steps:
  - {name: build, image: i, commands: [x], inputs: [{workflow: lib, step: build, output: packages}]}
`)}
	}
	late := use(`when: {evaluate: 'CI_PIPELINE_REUSED_WORKFLOWS != ""'}`)
	useMay := use("")
	useMay.Data = bytes.Replace(useMay.Data, []byte("output: packages}"), []byte("output: packages, optional: true}"), 1)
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
		fresh      bool
		want, mind string
	}{
		"on its way":                {config: brought, output: &sent, fresh: true, want: "lib from smoke · build passed · smoke failed"},
		"never sent":                {config: brought, output: &sent, want: "lib from build · build files_gone · smoke failed"},
		"kept":                      {config: brought, output: &kept, want: "lib from smoke · build passed · smoke failed"},
		"expired":                   {config: brought, output: &expired, want: "lib from build · build files_gone · smoke failed"},
		"not told of":               {config: brought, want: "lib from build · build files_gone · smoke failed"},
		"credited before":           {config: brought, output: &kept, credited: true, want: "lib from smoke · build passed · smoke failed"},
		"credited before, and gone": {config: brought, credited: true, deleted: true, want: "lib from build · build files_gone · smoke failed"},
		"kept, and optional":        {config: logs, output: &kept, want: "lib from smoke · build passed · smoke failed"},
		"never there, and optional": {config: logs, output: &model.StepOutput{State: model.OutputEmpty}, want: "lib from smoke · build passed · smoke failed"},
		"expired, and optional": {
			config: logs, output: &expired, want: "lib from smoke · build passed · smoke failed",
			mind: "optional_gone step smoke starts without its optional input build/packages: its files expired on 1970-01-01 00:00 UTC",
		},
		"needed by nobody":    {config: made, output: &expired, want: "lib from smoke · build passed · smoke failed"},
		"of another workflow": {config: made, use: use(""), output: &expired, want: "lib from build · build files_gone · smoke failed"},
		"optional of another": {
			config: made, use: useMay, output: &expired, want: "lib from smoke · build passed · smoke failed",
			mind: "optional_gone step build starts without its optional input packages of lib/build, which does not run again: its files expired on 1970-01-01 00:00 UTC: run that step too to make it again",
		},
		"never there for another": {config: made, use: useMay, output: &model.StepOutput{State: model.OutputEmpty}, want: "lib from smoke · build passed · smoke failed"},
		"kept for another":        {config: made, use: use(""), output: &kept, want: "lib from smoke · build passed · smoke failed"},
		"of one that comes late":  {config: made, use: late, output: &expired, want: "lib from build · build files_gone · smoke failed"},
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
			plan, err := p.plan(t, nil)
			require.NoError(t, err)
			assert.Contains(t, toldPlan(plan), tt.want)
			var mind string
			for _, w := range plan.Workflows {
				for _, note := range w.Mind {
					if note.Code == continuation.NoteFilesGone || note.Code == continuation.NoteOptionalGone {
						mind += string(note.Code) + " " + note.Text
					}
				}
			}
			assert.Equal(t, tt.mind, mind)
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
			steps := newStepsPlanner(&restartOrder{store: p.store}, ran.New(p.store))
			workflow, err := yaml.ParseBytes(use.Data)
			require.NoError(t, err)
			config, err := compiler.New(compiler.WithWorkspaceFromURL("/woodpecker", "https://git.example/o/r"),
				compiler.WithSteps(func(ref compiler.StepRef) bool { return ref.Name == "smoke" })).Compile(workflow)
			require.NoError(t, err)
			planned := &PlannedWorkflow{Name: failed.Name, Workflow: new(continuation.Workflow)}
			items := &restartItems{
				items:     []*builder.Item{{Workflow: &builder.Workflow{Name: "use"}, Config: config}},
				workflows: []*PlannedWorkflow{planned},
			}
			_, err = steps.needs(items, []*model.ReusedWorkflow{taken})
			require.NoError(t, err)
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

			// an optional one is noted if there were files once
			for _, stage := range config.Stages {
				stage.Steps[0].Inputs[0].Optional = true
			}
			planned.Mind = nil
			_, err = steps.needs(items, []*model.ReusedWorkflow{taken})
			require.NoError(t, err)
			if name != "expired" && name != "its pipeline is deleted" {
				assert.Empty(t, planned.Mind)
				return
			}
			require.Len(t, planned.Mind, 1)
			assert.Equal(t, continuation.NoteOptionalGone, planned.Mind[0].Code)
			assert.Equal(t, "step smoke starts without its optional input packages of lib/build, which is taken over: "+tt.want+again, planned.Mind[0].Text)
		})
	}

	t.Run("in the plan", func(t *testing.T) {
		p := newPlanned(t, lib, use)
		p.passed(t, p.add(t, "lib", "", model.StatusSuccess))
		p.add(t, "use", "", model.StatusSuccess, model.StatusFailure)
		plan, err := p.plan(t, nil)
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
	_, err := p.plan(t, nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, &ErrConflict{})
	require.NotErrorIs(t, err, &ErrBadRequest{})
	assert.EqualError(t, err, "the service of the secrets did not answer: try again")

	t.Run("the forge limits the calls", func(t *testing.T) {
		p := newPlannedAs(t, func(*model.Workflow) {}, "checkout: [{repo: o/other, path: other}]\n"+planConfig)
		reset := time.Now().Add(20 * time.Minute)
		p.repoErr = &forge_types.RateLimitError{Reset: reset}
		_, err := p.plan(t, nil)
		away, ok := errors.AsType[*ErrUnavailable](err)
		require.True(t, ok, err)
		assert.Equal(t, "o/other: the forge limits the calls until "+reset.UTC().Format(time.RFC3339)+": ask again after it", away.Msg)
		assert.InDelta(t, 20*time.Minute, away.RetryAfter, float64(time.Minute))
	})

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
			_, err := p.plan(t, nil)
			require.ErrorContains(t, err, "o/other")
			assert.Equal(t, tt.conflict, errors.Is(err, &ErrConflict{}), err)
		})
	}
}

// A service that hangs holds up its own plan only: the turn is for the builds alone.
func TestPlanTakesTurnsToBuild(t *testing.T) {
	p := newPlannedAs(t, func(*model.Workflow) {}, "checkout: [{repo: o/other, path: other}]\n"+planConfig)
	p.other = &model.Repo{FullName: "o/other", Branch: "main", Clone: "https://github.com/o/other.git"}
	was := server.Config.Pipeline.DefaultClonePlugin
	server.Config.Pipeline.DefaultClonePlugin = "clone"
	t.Cleanup(func() { server.Config.Pipeline.DefaultClonePlugin = was })
	held, turns := false, 0
	asked := make(map[string]int)
	p.asked = func(service string) {
		assert.False(t, held, "asks the %s in its turn", service)
		asked[service]++
	}
	p.turn = func(context.Context) (func(), error) {
		assert.False(t, held)
		held = true
		turns++
		return func() { held = false }, nil
	}
	_, err := p.plan(t, nil)
	require.NoError(t, err)
	assert.False(t, held)
	assert.GreaterOrEqual(t, turns, 2, "one of each build at least")
	for _, service := range []string{"config", "secrets", "registries", "forge"} {
		assert.Positive(t, asked[service], service)
	}

	busy := errors.New("others are being planned")
	for refused := range turns { // whichever it is
		n := 0
		p.turn = func(context.Context) (func(), error) {
			if n++; n > refused {
				return nil, busy
			}
			return func() {}, nil
		}
		_, err = p.planned(t, nil)
		assert.Equal(t, busy, err, "turn %d", refused)
	}
}

// A plan made of what is stored asks no service of the repo nor its forge, and says so if
// it takes them. What is wrong with the config it does not tell.
func TestPlanOfWhatIsStored(t *testing.T) {
	stored := func(p *planned) (*RestartPlan, error) {
		return PlanRestartFailed(t.Context(), p.store, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{Stored: true})
	}
	p := newPlanned(t)
	want, err := p.plan(t, nil)
	require.NoError(t, err)
	got, err := stored(p)
	require.NoError(t, err)
	assert.Equal(t, toldPlan(want), toldPlan(got))
	assert.Equal(t, want.Key, got.Key)

	p = newPlannedAs(t, func(*model.Workflow) {}, "checkout: [{repo: o/other, path: other}]\n"+planConfig)
	p.other = &model.Repo{FullName: "o/other", Branch: "main", Clone: "https://github.com/o/other.git"}
	p.services(t)
	p.asked = func(service string) { assert.NotEqual(t, "forge", service) }
	_, err = stored(p)
	assert.Equal(t, errOnlyByAsking, err)

	p = newPlannedAs(t, func(*model.Workflow) {}, strings.Replace(planConfig, "inputs: []}", "inputs: [], environment: {T: {from_secret: tok}}}", 1))
	p.services(t)
	_, err = stored(p)
	require.ErrorIs(t, err, &ErrConflict{})
	assert.NotContains(t, err.Error(), "tok")
}

// Configs are compared by what they evaluate to only if the files are others, each in a
// turn of its own. An evaluation that may do another time is not taken for a change.
func TestPlanEvaluatesOtherConfigs(t *testing.T) {
	const config = "{ mtr: { skip_clone: true, steps: [{ name: 'build', image: 'i', commands: ['x'] }] } }"
	file := func(more string) []*forge_types.FileMeta {
		return []*forge_types.FileMeta{{Name: ".woodpecker.jsonnet", Data: []byte(config + more)}}
	}
	p := storePlanned(t, func(*model.Workflow) {}, "", file("")...)
	p.add(t, "mtr", "", "failure")
	p.services(t)
	stored, err := pipelineConfigs(p.store, p.pipeline.ID)
	require.NoError(t, err)
	evaluated, turns, held := 0, 0, false
	var broken error
	was := jsonnet.Default
	t.Cleanup(func() { jsonnet.Default = was })
	evaluates := func() {
		jsonnet.Default = jsonnet.NewRenderer(func(string, map[string]string) (string, error) {
			assert.True(t, held, "in its turn")
			evaluated++
			return `{"mtr": {"steps": [{"name": "build"}]}}`, broken
		}, 1)
	}
	order, _ := p.order(t)
	order.turn = func(context.Context) (func(), error) {
		assert.False(t, held)
		held = true
		turns++
		return func() { held = false }, nil
	}
	compared := func(ctx context.Context, files []*forge_types.FileMeta) (bool, error) {
		evaluates()
		evaluated, turns, order.files = 0, 0, files
		old, err := newStepsPlanner(order, ran.New(p.store)).compared(ctx, order.source.workflows)
		assert.False(t, held)
		return err == nil && old[0].Changed, err
	}

	changed, err := compared(t.Context(), stored)
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Zero(t, evaluated)
	assert.Zero(t, turns)

	changed, err = compared(t.Context(), file(" // a comment"))
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, 2, evaluated)
	assert.Equal(t, 2, turns)

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(nil)
	_, err = compared(ctx, file(" // a comment"))
	assert.Equal(t, context.Canceled, err)
	assert.Zero(t, evaluated)

	broken = errors.New("no")
	changed, err = compared(t.Context(), file(" // a comment"))
	require.NoError(t, err)
	assert.True(t, changed, "it is wrong, and will be")

	broken = fmt.Errorf("%w: busy", jsonnet.ErrUnavailable)
	_, err = compared(t.Context(), file(" // a comment"))
	require.Error(t, err)
	order.source.pipeline = p.pipeline
	away, ok := errors.AsType[*ErrUnavailable](order.try(t.Context(), p.pipeline))
	require.True(t, ok)
	assert.Equal(t, "the config could not be evaluated now: try again", away.Msg)
	assert.Positive(t, away.RetryAfter)

	busy := errors.New("others are being planned")
	order.turn = func(context.Context) (func(), error) { return nil, busy }
	assert.Equal(t, busy, order.try(t.Context(), p.pipeline))
}

// A service may go on without what it did not get in time: that is told as out of
// time, not as a fault of the config.
func TestPlanOutOfTimeInAService(t *testing.T) {
	p := newPlannedAs(t, func(*model.Workflow) {}, strings.Replace(planConfig, "inputs: []}", "inputs: [], environment: {T: {from_secret: tok}}}", 1))
	p.services(t)
	order, made := p.order(t)
	err := order.try(t.Context(), made)
	require.ErrorIs(t, err, &ErrConflict{})
	require.ErrorContains(t, err, "tok")

	ctx, cancel := context.WithCancelCause(t.Context())
	p.asked = func(string) { cancel(nil) }
	assert.Equal(t, context.Canceled, order.try(ctx, made))
}

// What the service of the config answers is not told.
func TestRestartWithoutItsConfig(t *testing.T) {
	p := newPlanned(t)
	p.configErr = errors.New("dial tcp 10.0.0.7:8000: connection refused")
	_, err := p.plan(t, nil)
	away, ok := errors.AsType[*ErrUnavailable](err)
	require.True(t, ok, err)
	assert.Equal(t, "the service of the config did not answer: try again", away.Msg)
	assert.Positive(t, away.RetryAfter)

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(nil)
	_, err = PlanRestartFailed(ctx, p.store, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{})
	assert.Equal(t, context.Canceled, err)
}
