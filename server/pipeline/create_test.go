// Copyright 2026 Woodpecker Authors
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
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

// TestConfigPersistedBeforeParsing verifies that pipeline configs are persisted
// to the store BEFORE createPipelineItems is called. This ensures that retries
// of failed pipelines can still access the config (fixes #2982).
func TestConfigName(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("ё/", 150)
	for file, want := range map[string]string{
		".woodpecker.yaml": ".woodpecker.yaml", ".woodpecker/build.yaml": ".woodpecker/build.yaml", "ci/all.jsonnet": "ci/all.jsonnet",
		"central-override":              "central-override",
		long + "build.yaml":             strings.Repeat("ё/", 122) + "build.yaml",
		strings.Repeat("ж", 300):        strings.Repeat("ж", 255),
		"a/" + strings.Repeat("b", 255): strings.Repeat("b", 255),
	} {
		got := configName(file)
		assert.Equal(t, want, got)
		assert.LessOrEqual(t, utf8.RuneCountInString(got), 255)
	}
}

// Two files that give a workflow of one name, and have one text, are two configs.
func TestConfigsOfOneWorkflow(t *testing.T) {
	t.Parallel()
	s := datastore.NewTestStore(t)
	of := &model.Pipeline{RepoID: 10}
	ids := make(map[int64]bool)
	for _, file := range []string{".woodpecker/build.yaml", ".woodpecker/build.yml", ".woodpecker/build.yaml"} {
		config, err := findOrPersistPipelineConfig(s, of, &forge_types.FileMeta{Name: file, Data: []byte("steps: []")})
		require.NoError(t, err)
		assert.Equal(t, file, config.Name)
		ids[config.ID] = true
	}
	assert.Len(t, ids, 2)
}

func TestConfigPersistedBeforeParsing(t *testing.T) {
	t.Parallel()

	mockStore := store_mocks.NewMockStore(t)
	storetest.MockSettings(t, mockStore)
	mockStore.On("CronApplyConfig", mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Maybe() // crons of the config, on a push to the default branch

	pipeline := &model.Pipeline{ID: 1, RepoID: 10}
	forgeYamls := []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte("steps:\n  test:\n    image: alpine")},
	}

	persistedConfig := &model.Config{ID: 1, RepoID: 10, Name: ".woodpecker.yaml"}
	mockStore.On("ConfigPersist", &model.Config{
		RepoID: int64(10),
		Name:   ".woodpecker.yaml",
		Data:   forgeYamls[0].Data,
	}).Return(persistedConfig, nil)

	mockStore.On("PipelineConfigCreate", &model.PipelineConfig{
		ConfigID:   int64(1),
		PipelineID: int64(1),
	}).Return(nil)

	// Call the persist and link functions directly to verify they work
	// (the actual Create function requires too many dependencies to mock fully)
	var configs []*model.Config
	for _, forgeYamlConfig := range forgeYamls {
		config, err := findOrPersistPipelineConfig(mockStore, pipeline, forgeYamlConfig)
		assert.NoError(t, err)
		configs = append(configs, config)
	}
	err := linkPipelineConfigs(mockStore, configs, pipeline.ID)
	assert.NoError(t, err)

	mockStore.AssertExpectations(t)
}

// A failure to persist the workflows (e.g. a locked database) must be returned
// as an error. Create runs in a bare goroutine for webhooks and crons, so a
// panic here would crash the whole server.
func TestCreateWorkflowSaveErrorReturnsError(t *testing.T) {
	repo := &model.Repo{ID: 1, UserID: 1, IsActive: true, FullName: "octocat/hello-world"}
	yaml := []byte("when:\n  - event: push\n\nsteps:\n  - name: test\n    image: alpine\n    commands:\n      - echo hi\n")

	mockStore := store_mocks.NewMockStore(t)
	storetest.MockSettings(t, mockStore)
	mockStore.On("CronApplyConfig", mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Maybe() // crons of the config, on a push to the default branch
	mockStore.On("GetUser", int64(1)).Return(&model.User{ID: 1, Login: "octocat"}, nil)
	mockStore.On("CreatePipeline", mock.Anything, mock.Anything).Return(nil)
	mockStore.On("GetPipelineLastBefore", mock.Anything, mock.Anything, mock.Anything).Return(&model.Pipeline{}, nil)
	mockStore.On("ConfigPersist", mock.Anything).Return(&model.Config{ID: 1, RepoID: 1}, nil)
	mockStore.On("PipelineConfigCreate", mock.Anything).Return(nil)
	mockStore.On("WorkflowsCreate", mock.Anything).Return(errors.New("database is locked"))

	mockForge := forge_mocks.NewMockForge(t)
	mockForge.On("Name").Return("github")
	mockForge.On("URL").Return("https://github.com")
	mockForge.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil)

	mockManager := manager_mocks.NewMockManager(t)
	mockManager.On("ForgeFromRepo", mock.Anything).Return(mockForge, nil)

	configService := config_service_mocks.NewMockService(t)
	configService.On("Fetch", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return([]*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: yaml}}, nil)
	mockManager.On("ConfigServiceOf", mock.Anything).Return(configService)

	secretService := secret_service_mocks.NewMockService(t)
	secretService.On("SecretListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Secret{}, nil)
	mockManager.On("SecretServiceOf", mock.Anything).Return(secretService, nil)

	registryService := registry_service_mocks.NewMockService(t)
	registryService.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Registry{}, nil)
	mockManager.On("RegistryServiceOf", mock.Anything).Return(registryService, nil)

	mockManager.On("EnvironmentService").Return(nil, nil)

	server.Config.Services.Manager = mockManager

	var created *model.Pipeline
	var err error
	require.NotPanics(t, func() {
		created, err = Create(t.Context(), mockStore, repo, &model.Pipeline{
			Event: model.EventPush,
			Ref:   "refs/heads/main",
		})
	})

	assert.Nil(t, created)
	assert.ErrorContains(t, err, "database is locked")
}

// TestUnsettledRepo: no pipeline is made of a repo that is turned off or a person is to settle
// first, however it is asked for, and the forge is not asked.
func TestUnsettledRepo(t *testing.T) {
	repo := &model.Repo{ID: 1, IsActive: true, ForgeCheck: model.ForgeCheck{State: model.ForgeUnsettled, Reason: "settle it"}}
	store, old, user := store_mocks.NewMockStore(t), &model.Pipeline{Status: model.StatusFailure}, new(model.User)
	for name, start := range map[string]func() error{
		"create":  func() error { _, err := Create(t.Context(), store, repo, new(model.Pipeline)); return err },
		"restart": func() error { _, err := Restart(t.Context(), store, old, user, repo, nil); return err },
		"restart what failed": func() error {
			_, err := RestartFailed(t.Context(), store, old, user, repo, FailedRestart{})
			return err
		},
		"the plan of it": func() error {
			_, err := PlanRestartFailed(t.Context(), store, old, user, repo, FailedRestart{})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := start()
			require.ErrorIs(t, err, &ErrConflict{})
			assert.EqualError(t, err, "settle it")
			repo.IsActive = false
			defer func() { repo.IsActive = true }()
			err = start()
			require.ErrorIs(t, err, &ErrConflict{})
			assert.EqualError(t, err, "the repo is turned off")
		})
	}
	for _, state := range []model.ForgeState{"", model.ForgeOK, model.ForgeNoAccess, model.ForgeUnchecked} {
		assert.NoError(t, Unsettled(&model.Repo{IsActive: true, ForgeCheck: model.ForgeCheck{State: state, Reason: "-"}}))
	}
}
