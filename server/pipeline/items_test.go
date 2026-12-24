// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pipeline

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types" //nolint:depguard // needed to construct builder.Item.Config in tests; will be resolved when backend-specific fields move to BackendOptions (see enrichPipelineItemSteps TODO)
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestSetPipelineStepsOnPipeline(t *testing.T) {
	t.Parallel()

	pipeline := &model.Pipeline{
		ID:    1,
		Event: model.EventPush,
	}

	pipelineItems := []*builder.Item{{
		Workflow: &builder.Workflow{
			ID:  1,
			PID: 1,
		},
		Config: &backend_types.Config{
			Stages: []*backend_types.Stage{
				{
					Steps: []*backend_types.Step{
						{
							Name: "clone",
						},
					},
				},
				{
					Steps: []*backend_types.Step{
						{
							Name: "step",
						},
					},
				},
			},
		},
	}}

	s := store_mocks.NewMockStore(t)
	s.On("WorkflowsCreate", mock.Anything).Return(nil)

	pipeline, err := saveWorkflowsFromPipelineBuilder(s, pipeline, pipelineItems, false)
	require.NoError(t, err)
	if len(pipeline.Workflows) != 1 {
		t.Fatal("Should generate three in total")
	}
	if pipeline.Workflows[0].PipelineID != 1 {
		t.Fatal("Should set workflow's pipeline ID")
	}
	if pipeline.Workflows[0].Children[0].PPID != 1 {
		t.Fatal("Should set step PPID")
	}
}

func TestSaveWorkflowsReplaceExisting(t *testing.T) {
	t.Parallel()

	pipeline := &model.Pipeline{
		ID:    1,
		Event: model.EventPush,
		// a gated pipeline already carries persisted workflows on approval
		Workflows: []*model.Workflow{{ID: 99, PID: 1}},
	}

	pipelineItems := []*builder.Item{{
		Workflow: &builder.Workflow{ID: 1, PID: 1},
		Config: &backend_types.Config{
			Stages: []*backend_types.Stage{
				{Steps: []*backend_types.Step{{Name: "clone"}}},
			},
		},
	}}

	s := store_mocks.NewMockStore(t)
	s.On("WorkflowsReplace", mock.Anything, mock.Anything).Return(nil)

	pipeline, err := saveWorkflowsFromPipelineBuilder(s, pipeline, pipelineItems, true)
	require.NoError(t, err)
	assert.Len(t, pipeline.Workflows, 1)
	assert.Equal(t, int64(1), pipeline.Workflows[0].PipelineID)
}

func TestSaveWorkflowsRejectsExistingWithoutReplace(t *testing.T) {
	t.Parallel()

	pipeline := &model.Pipeline{
		ID:        1,
		Event:     model.EventPush,
		Workflows: []*model.Workflow{{ID: 99, PID: 1}},
	}

	s := store_mocks.NewMockStore(t)

	_, err := saveWorkflowsFromPipelineBuilder(s, pipeline, nil, false)
	require.Error(t, err)
}

// Create, Approve and Restart all use the returned pipeline before they check
// err, so a failure to persist the workflows must not return a nil pipeline.
func TestCreatePipelineItemsKeepsPipelineOnSaveError(t *testing.T) {
	pipeline := &model.Pipeline{ID: 1, Event: model.EventPush}
	repo := &model.Repo{ID: 1}
	yamls := []*forge_types.FileMeta{{
		Name: "woodpecker.yml",
		Data: []byte("steps:\n  - name: test\n    image: alpine\n"),
	}}

	forge := forge_mocks.NewMockForge(t)
	forge.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil)
	forge.On("Name").Return("github")
	forge.On("URL").Return("https://github.com")

	store := store_mocks.NewMockStore(t)
	store.On("GetPipelineLastBefore", mock.Anything, mock.Anything, mock.Anything).Return(&model.Pipeline{}, nil)
	store.On("WorkflowsCreate", mock.Anything).Return(errors.New("database is locked"))

	mockManager := manager_mocks.NewMockManager(t)
	server.Config.Services.Manager = mockManager
	secretService := secret_service_mocks.NewMockService(t)
	secretService.On("SecretListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	mockManager.On("SecretServiceFromRepo", mock.Anything).Return(secretService, nil)
	registryService := registry_service_mocks.NewMockService(t)
	registryService.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	mockManager.On("RegistryServiceFromRepo", mock.Anything).Return(registryService, nil)
	mockManager.On("EnvironmentService").Return(nil, nil)

	got, items, parseErr, err := createPipelineItems(t.Context(), forge, store, pipeline, &model.User{ID: 1}, repo, yamls, nil, false)
	assert.ErrorContains(t, err, "database is locked")
	assert.False(t, pipeline_errors.HasBlockingErrors(parseErr))
	assert.Nil(t, items)
	assert.Same(t, pipeline, got)
}

func TestParsePipeline(t *testing.T) {
	t.Parallel()

	pipeline := &model.Pipeline{
		ID:    1,
		Event: model.EventPush,
		AdditionalVariables: map[string]string{
			"ADDITIONAL": "value",
		},
	}

	user := &model.User{
		ID: 1,
	}

	repo := &model.Repo{
		ID: 1,
	}

	yamls := []*forge_types.FileMeta{
		{
			Name: "woodpecker.yml",
			Data: []byte(`
when:
  - event: push

steps:
  - name: test
    image: alpine
    environment:
      HELLO:
        from_secret: hello
    commands:
      - echo "hello world"
`),
		},
	}

	envs := map[string]string{
		"FOO": "bar",
	}

	forge := forge_mocks.NewMockForge(t)
	forge.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{
		Login:    "user",
		Password: "password",
	}, nil)
	forge.On("Name").Return("github")
	forge.On("URL").Return("https://github.com")

	store := store_mocks.NewMockStore(t)
	store.On("GetPipelineLastBefore", mock.Anything, mock.Anything, pipeline.Number).Return(&model.Pipeline{}, nil)

	mockManager := manager_mocks.NewMockManager(t)
	server.Config.Services.Manager = mockManager

	secretService := secret_service_mocks.NewMockService(t)
	secretService.On("SecretListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Secret{
		{
			Name:  "hello",
			Value: "secret world",
		},
	}, nil)
	mockManager.On("SecretServiceFromRepo", mock.Anything).Return(secretService, nil)

	registryService := registry_service_mocks.NewMockService(t)
	registryService.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Registry{
		{
			Address:  "docker.io",
			Username: "user",
			Password: "password",
		},
	}, nil)
	mockManager.On("RegistryServiceFromRepo", mock.Anything).Return(registryService, nil)

	mockManager.On("EnvironmentService").Return(nil, nil)

	pipelineItems, err := parsePipeline(t.Context(), forge, store, pipeline, user, repo, yamls, envs)
	assert.NoError(t, err)

	assert.Len(t, pipelineItems, 1)
	assert.Equal(t, "test", pipelineItems[0].Config.Stages[0].Steps[0].Name)
	assert.Equal(t, "alpine", pipelineItems[0].Config.Stages[0].Steps[0].Image)
	step := pipelineItems[0].Config.Stages[0].Steps[0]
	assert.Equal(t, []string{`echo "hello world"`}, step.Commands)
	assert.Equal(t, "value", step.Environment["ADDITIONAL"])
	assert.Equal(t, "bar", step.Environment["FOO"])
	assert.Equal(t, "secret world", step.Environment["HELLO"])
}

// A panic while building the pipeline must not crash the server. The panic is
// injected through the forge mock, so the test does not depend on a parser bug.
func TestParsePipelineRecoversPanic(t *testing.T) {
	pipeline := &model.Pipeline{ID: 1, Event: model.EventPush}
	repo := &model.Repo{ID: 1}

	forge := forge_mocks.NewMockForge(t)
	forge.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil)
	// Name is first called by GetWorkflowMetadata inside PipelineBuilder.Build.
	forge.On("Name").Panic("injected test panic")

	store := store_mocks.NewMockStore(t)
	store.On("GetPipelineLastBefore", mock.Anything, mock.Anything, mock.Anything).Return(&model.Pipeline{}, nil)

	mockManager := manager_mocks.NewMockManager(t)
	server.Config.Services.Manager = mockManager
	secretService := secret_service_mocks.NewMockService(t)
	secretService.On("SecretListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	mockManager.On("SecretServiceFromRepo", mock.Anything).Return(secretService, nil)
	registryService := registry_service_mocks.NewMockService(t)
	registryService.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	mockManager.On("RegistryServiceFromRepo", mock.Anything).Return(registryService, nil)
	mockManager.On("EnvironmentService").Return(nil, nil)

	yamls := []*forge_types.FileMeta{{
		Name: "woodpecker.yml",
		Data: []byte("steps:\n  - name: test\n    image: alpine\n"),
	}}

	var items []*builder.Item
	var err error
	require.NotPanics(t, func() {
		items, err = parsePipeline(t.Context(), forge, store, pipeline, &model.User{ID: 1}, repo, yamls, nil)
	})
	assert.Nil(t, items)
	assert.True(t, pipeline_errors.HasBlockingErrors(err))
	assert.ErrorContains(t, err, "injected test panic")
	assert.ErrorContains(t, err, "please report it at https://github.com/woodpecker-ci/woodpecker/issues")
}

// TestStallAfterOfSteps: the stall_after of a step reaches its model in
// seconds, at least one; a detached step or service is never told stalled.
func TestStallAfterOfSteps(t *testing.T) {
	item := &builder.Item{
		Workflow: &builder.Workflow{PID: 1, Name: "test"},
		Config: &backend_types.Config{Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{
			{Name: "own", StallAfter: 90 * time.Second},
			{Name: "short", StallAfter: 10 * time.Millisecond},
			{Name: "default"},
			{Name: "detached", Detached: true, StallAfter: time.Minute},
			{Name: "service", Type: backend_types.StepTypeService, Detached: true},
		}}}},
	}
	workflows := workflowsFromPipelineBuilder(&model.Pipeline{ID: 1}, []*builder.Item{item})
	require.Len(t, workflows, 1)
	got := make(map[string]int64)
	for _, s := range workflows[0].Children {
		got[s.Name] = s.StallAfter
	}
	assert.Equal(t, map[string]int64{
		"own": 90, "short": 1, "default": 0, "detached": model.StallNever, "service": model.StallNever,
	}, got)
}

// Clones that leave a commit which does not tell the code are unknown from
// the start; the steps of a checkout are none of them.
func TestWorkflowBuiltCommitAtStart(t *testing.T) {
	const (
		clone = backend_types.StepTypeClone
		other = backend_types.StepTypeCommands
	)
	step := func(stepType backend_types.StepType, env ...string) *backend_types.Step {
		s := &backend_types.Step{Type: stepType, Environment: make(map[string]string)}
		for i := 0; i < len(env); i += 2 {
			s.Environment[env[i]] = env[i+1]
		}
		return s
	}
	for name, c := range map[string]struct {
		steps []*backend_types.Step
		want  string
	}{
		"skip_clone":             {[]*backend_types.Step{step(other)}, ""},
		"a clone":                {[]*backend_types.Step{step(clone), step(other)}, ""},
		"checkouts and a clone":  {[]*backend_types.Step{step(other), step(other), step(clone)}, ""},
		"two clones":             {[]*backend_types.Step{step(clone), step(clone)}, model.BuiltCommitUnknown},
		"submodule":              {[]*backend_types.Step{step(clone, "PLUGIN_SUBMODULE_UPDATE_REMOTE", "true")}, model.BuiltCommitUnknown},
		"submodules":             {[]*backend_types.Step{step(clone, "PLUGIN_SUBMODULES_UPDATE_REMOTE", "1")}, model.BuiltCommitUnknown},
		"submodule, off":         {[]*backend_types.Step{step(clone, "PLUGIN_SUBMODULE_UPDATE_REMOTE", "false")}, ""},
		"submodule, not a clone": {[]*backend_types.Step{step(clone), step(other, "PLUGIN_SUBMODULE_UPDATE_REMOTE", "true")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			// each in a stage of its own, as clones are
			config := &backend_types.Config{}
			for _, s := range c.steps {
				config.Stages = append(config.Stages, &backend_types.Stage{Steps: []*backend_types.Step{s}})
			}
			workflows := workflowsFromPipelineBuilder(&model.Pipeline{}, []*builder.Item{{Workflow: &builder.Workflow{PID: 1}, Config: config}})
			require.Len(t, workflows, 1)
			assert.Equal(t, c.want, workflows[0].BuiltCommit)
		})
	}
}

// Only a workflow with files to be brought requires that of its agent.
func TestRequiredCapabilities(t *testing.T) {
	item := func(inputs ...*backend_types.Input) *builder.Item {
		return &builder.Item{
			Workflow: &builder.Workflow{PID: 1, Name: "test"},
			Config:   &backend_types.Config{Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{{Name: "a"}, {Name: "b", Inputs: inputs}}}}},
		}
	}
	here := &backend_types.Input{Step: "a", Output: "p"}
	workflows := workflowsFromPipelineBuilder(&model.Pipeline{ID: 1}, []*builder.Item{
		item(), item(here), item(here, &backend_types.Input{Step: "a", Output: "p", Workflow: "pkg"}), item(&backend_types.Input{Step: "a", Output: "p", Path: "."}),
	})
	var got [][]string
	for _, w := range workflows {
		got = append(got, w.Requires)
	}
	assert.Equal(t, [][]string{nil, nil, {"inputs"}, {"inputs"}}, got)
}
