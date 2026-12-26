// Copyright 2024 Woodpecker Authors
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

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	queue_mocks "go.woodpecker-ci.org/woodpecker/v3/server/queue/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	log_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/log/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/testresults"
)

var fakePipeline = &model.Pipeline{
	ID:     2,
	Number: 2,
	Status: model.StatusSuccess,
}

func TestGetPipelines(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("should get pipelines", func(t *testing.T) {
		pipelines := []*model.Pipeline{fakePipeline}

		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("GetPipelineList", mock.Anything, mock.Anything, mock.Anything).Return(pipelines, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)

		GetPipelines(c)

		mockStore.AssertCalled(t, "GetPipelineList", mock.Anything, mock.Anything, mock.Anything)
		assert.Equal(t, http.StatusOK, c.Writer.Status())
	})

	t.Run("should not parse pipeline filter", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request, _ = http.NewRequest(http.MethodDelete, "/?before=2023-01-16&after=2023-01-15", nil)

		GetPipelines(c)

		assert.Equal(t, http.StatusBadRequest, c.Writer.Status())
	})

	t.Run("should parse pipeline filter", func(t *testing.T) {
		pipelines := []*model.Pipeline{fakePipeline}

		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("GetPipelineList", mock.Anything, mock.Anything, mock.Anything).Return(pipelines, nil)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("store", mockStore)
		c.Request, _ = http.NewRequest(http.MethodDelete, "/?2023-01-16T15:00:00Z&after=2023-01-15T15:00:00Z", nil)

		GetPipelines(c)

		assert.Equal(t, http.StatusOK, c.Writer.Status())
	})

	t.Run("should parse pipeline filter with tz offset", func(t *testing.T) {
		pipelines := []*model.Pipeline{fakePipeline}

		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("GetPipelineList", mock.Anything, mock.Anything, mock.Anything).Return(pipelines, nil)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("store", mockStore)
		c.Request, _ = http.NewRequest(http.MethodDelete, "/?before=2023-01-16T15:00:00%2B01:00&after=2023-01-15T15:00:00%2B01:00", nil)

		GetPipelines(c)

		assert.Equal(t, http.StatusOK, c.Writer.Status())
	})

	t.Run("should filter pipelines by events", func(t *testing.T) {
		pipelines := []*model.Pipeline{fakePipeline}
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("GetPipelineList", mock.Anything, mock.Anything, mock.Anything).Return(pipelines, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Request, _ = http.NewRequest(http.MethodGet, "/?event=push,pull_request", nil)

		GetPipelines(c)

		mockStore.AssertCalled(t, "GetPipelineList", mock.Anything, mock.Anything, &model.PipelineFilter{
			Events: model.WebhookEventList{model.EventPush, model.EventPull},
		})
		assert.Equal(t, http.StatusOK, c.Writer.Status())
	})
}

// deleteLogsWith calls the handler for a pipeline and its steps, and gives the status. The
// steps with lines have one in each attempt; LogDelete of a step gives its error.
func deleteLogsWith(t *testing.T, handler gin.HandlerFunc, pl *model.Pipeline, steps []*model.Step, lines map[int64]bool, deleting, marked map[int64]error) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	mockStore, mockLogStore := store_mocks.NewMockStore(t), log_mocks.NewMockService(t)
	original := server.Config.Services.LogStore
	server.Config.Services.LogStore = mockLogStore
	t.Cleanup(func() { server.Config.Services.LogStore = original })
	mockStore.On("StepList", pl.ID).Return(steps, nil).Maybe()
	mockStore.On("JobsOfKind", testresults.Kind).Return([]*model.Job{{Key: "step:77"}}, nil).Maybe()
	mockStore.On("StepLoad", mock.Anything, int64(77)).Return(nil, assert.AnError).Maybe()
	mockStore.On("WorkflowByStep", mock.Anything).Return(&model.Workflow{ID: 7, Name: "build"}, nil).Maybe()
	mockLogStore.On("LogStreamFrom", mock.Anything, mock.Anything, 0, mock.Anything).Return(
		func(_ context.Context, step *model.Step, _ int, fn func(*model.LogEntry) error) error {
			if !lines[step.ID] {
				return nil
			}
			return fn(new(model.LogEntry))
		},
	).Maybe()
	for id, err := range marked {
		mockStore.On("StepLogDeleted", mock.Anything, mock.MatchedBy(func(s *model.Step) bool { return s.ID == id }), int64(5),
			model.ChangedBy{UserID: 1, Login: "ann"}, mock.Anything).Return(err).Once()
	}
	for _, step := range steps {
		if err, ok := deleting[step.ID]; ok {
			for attempt := 1; attempt <= step.Attempt; attempt++ {
				mockLogStore.On("LogDelete", mock.Anything, atAttempt(&model.Step{ID: step.ID, Attempt: attempt})).Return(err).Once()
			}
		}
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
	c.Set("store", mockStore)
	c.Set("user", &model.User{ID: 1, Login: "ann"})
	c.Set("repo", &model.Repo{ID: 5})
	c.Set("pipeline", pl)
	c.Set("step", steps[0])
	handler(c)
	return c.Writer.Status(), w.Body.String()
}

func TestDeleteStepLogs(t *testing.T) {
	is := func(state model.StatusValue, deleted bool) *model.Step {
		return &model.Step{ID: 3, State: state, Attempt: 2, LogDeleted: deleted}
	}
	for name, tt := range map[string]struct {
		step             *model.Step
		lines            bool
		deleting, marked map[int64]error
		want             int
	}{
		"who is kept, then all attempts go":     {is(model.StatusSuccess, false), true, map[int64]error{3: nil}, map[int64]error{3: nil}, http.StatusNoContent},
		"the log store fails":                   {is(model.StatusFailure, false), true, map[int64]error{3: assert.AnError}, map[int64]error{3: nil}, http.StatusInternalServerError},
		"it is not kept who: nothing goes":      {is(model.StatusFailure, false), true, nil, map[int64]error{3: assert.AnError}, http.StatusInternalServerError},
		"one that runs":                         {is(model.StatusRunning, false), true, nil, nil, http.StatusUnprocessableEntity},
		"one that waits":                        {is(model.StatusPending, false), true, nil, nil, http.StatusUnprocessableEntity},
		"one that runs again since it was read": {is(model.StatusFailure, false), true, nil, map[int64]error{3: types.ErrStepRuns}, http.StatusUnprocessableEntity},
		"no lines: nothing is done":             {is(model.StatusSuccess, false), false, nil, nil, http.StatusNoContent},
		"its tests are not read yet":            {&model.Step{ID: 77, State: model.StatusFailure, Attempt: 1}, true, nil, nil, http.StatusConflict},
		"deleted halfway before: the rest goes": {is(model.StatusSuccess, true), true, map[int64]error{3: nil}, nil, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := deleteLogsWith(t, DeleteStepLogs, &model.Pipeline{ID: 2, Number: 9}, []*model.Step{tt.step}, map[int64]bool{tt.step.ID: tt.lines}, tt.deleting, tt.marked)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDeletePipeline(t *testing.T) {
	gin.SetMode(gin.TestMode)

	steps := []*model.Step{{ID: 3, PipelineID: fakePipeline.ID, Attempt: 1}, {ID: 4, PipelineID: fakePipeline.ID, Attempt: 1}}

	setLogStore := func(t *testing.T) *log_mocks.MockService {
		mockLogStore := log_mocks.NewMockService(t)
		originalLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() {
			server.Config.Services.LogStore = originalLogStore
		})
		return mockLogStore
	}

	t.Run("should delete pipeline", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("StepList", fakePipeline.ID).Return(steps, nil)
		mockStore.On("DeletePipeline", mock.Anything).Return(nil)

		// the logs may live outside the database, so they are deleted through the log store
		mockLogStore := setLogStore(t)
		mockLogStore.On("LogDelete", mock.Anything, atAttempt(steps[0])).Return(nil)
		mockLogStore.On("LogDelete", mock.Anything, atAttempt(steps[1])).Return(nil)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
		c.Set("store", mockStore)
		c.Set("pipeline", fakePipeline)

		DeletePipeline(c)

		mockStore.AssertCalled(t, "DeletePipeline", mock.Anything)
		assert.Equal(t, http.StatusNoContent, c.Writer.Status())
	})

	t.Run("should keep the pipeline if its logs cannot be deleted", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("StepList", fakePipeline.ID).Return(steps, nil)

		mockLogStore := setLogStore(t)
		mockLogStore.On("LogDelete", mock.Anything, atAttempt(steps[0])).Return(assert.AnError)
		mockLogStore.On("LogDelete", mock.Anything, atAttempt(steps[1])).Return(nil)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
		c.Set("store", mockStore)
		c.Set("pipeline", fakePipeline)

		DeletePipeline(c)

		mockStore.AssertNotCalled(t, "DeletePipeline", mock.Anything)
		assert.Equal(t, http.StatusInternalServerError, c.Writer.Status())
	})

	t.Run("should not delete pending", func(t *testing.T) {
		fakePipeline := *fakePipeline
		fakePipeline.Status = model.StatusPending

		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
		c.Set("store", mockStore)
		c.Set("pipeline", &fakePipeline)

		DeletePipeline(c)

		mockStore.AssertNotCalled(t, "DeletePipeline", mock.Anything)
		assert.Equal(t, http.StatusUnprocessableEntity, c.Writer.Status())
	})
}

func TestGetPipelineMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)

	prevPipeline := &model.Pipeline{
		ID:     1,
		Number: 1,
		Status: model.StatusFailure,
	}

	fakeRepo := &model.Repo{ID: 1}

	mockForge := forge_mocks.NewMockForge(t)
	mockForge.On("Name").Return("mock")
	mockForge.On("URL").Return("https://codeberg.org")

	mockManager := manager_mocks.NewMockManager(t)
	mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
	server.Config.Services.Manager = mockManager

	mockStore := store_mocks.NewMockStore(t)
	storetest.MockSettings(t, mockStore)
	mockStore.On("GetPipelineLastBefore", mock.Anything, mock.Anything, int64(2)).Return(prevPipeline, nil)

	t.Run("PipelineMetadata", func(t *testing.T) {
		t.Run("should get pipeline metadata", func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("store", mockStore)
			c.Set("forge", mockForge)
			c.Set("repo", fakeRepo)
			c.Set("pipeline", fakePipeline)

			GetPipelineMetadata(c)

			assert.Equal(t, http.StatusOK, w.Code)

			var response metadata.Metadata
			err := json.Unmarshal(w.Body.Bytes(), &response)
			assert.NoError(t, err)

			assert.Equal(t, int64(1), response.Repo.ID)
			assert.Equal(t, int64(2), response.Curr.Number)
			assert.Equal(t, int64(1), response.Prev.Number)
			assert.Nil(t, response.Curr.Commit.OpenPushes)
		})

		t.Run("tells what its path filters counted", func(t *testing.T) {
			mockStore.On("PushesChanges", int64(1), []int64{1}).Return([]*model.Pipeline{{Number: 1, Message: "m", ChangedFiles: []string{"a.go"}}}, nil)
			mockStore.On("UnrunPushesByID", mock.Anything).Return(nil, nil)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("store", mockStore)
			c.Set("forge", mockForge)
			c.Set("repo", fakeRepo)
			c.Set("pipeline", &model.Pipeline{ID: 2, RepoID: 1, Number: 2, Event: model.EventPush, PathScope: &model.PathScope{Since: []int64{1}}})

			GetPipelineMetadata(c)

			assert.Equal(t, http.StatusOK, w.Code)
			var response metadata.Metadata
			assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			assert.Equal(t, &metadata.OpenPushes{ChangedFiles: []string{"a.go"}, Messages: []string{"m"}}, response.Curr.Commit.OpenPushes)
		})
	})
}

func TestCancelPipeline(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("should cancel running pipeline", func(t *testing.T) {
		runningPipeline := &model.Pipeline{
			ID:     2,
			Number: 2,
			Status: model.StatusRunning,
		}

		fakeRepo := &model.Repo{ID: 1}
		fakeUser := &model.User{Login: "testuser"}

		mockForge := forge_mocks.NewMockForge(t)
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{}, nil)
		mockStore.On("PipelineCancel", mock.Anything).Return(true, nil)

		mockManager := manager_mocks.NewMockManager(t)
		mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
		server.Config.Services.Manager = mockManager
		server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), mockStore, nil, memory.New())

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Set("repo", fakeRepo)
		c.Set("user", fakeUser)
		c.Set("pipeline", runningPipeline)
		// the server's end of workflows, as the middleware sets it
		c.Set(pipeline.WorkflowEndKey, pipeline.WorkflowEnd{Store: mockStore, Publisher: server.Config.Services.Scheduler})

		CancelPipeline(c)

		assert.Equal(t, http.StatusNoContent, c.Writer.Status())
	})
}

// keepsPipeline has the store keep the pipeline that is made, for the answer.
func keepsPipeline(s *store_mocks.MockStore) {
	var kept model.Pipeline
	var workflows []*model.Workflow
	s.On("CreatePipeline", mock.Anything).Run(func(args mock.Arguments) {
		p, _ := args.Get(0).(*model.Pipeline)
		p.ID = 1
		kept = *p
	}).Return(nil)
	s.On("UpdatePipeline", mock.Anything).Run(func(args mock.Arguments) {
		p, _ := args.Get(0).(*model.Pipeline)
		kept = *p
	}).Return(nil).Maybe()
	s.On("WorkflowsCreate", mock.Anything).Run(func(args mock.Arguments) {
		workflows, _ = args.Get(0).([]*model.Workflow)
	}).Return(nil).Maybe()
	s.EXPECT().GetPipeline(int64(1)).RunAndReturn(func(int64) (*model.Pipeline, error) {
		p := kept
		return &p, nil
	}).Maybe()
	s.EXPECT().WorkflowGetTree(mock.Anything).RunAndReturn(func(*model.Pipeline) ([]*model.Workflow, error) {
		return workflows, nil
	}).Maybe()
}

func TestCreatePipeline(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 1. normal: config fetch succeeds (no error, returns config) -> success
	t.Run("normal workflow - config can be read", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockConfigService := config_service_mocks.NewMockService(t)
		mockSecretService := secret_service_mocks.NewMockService(t)
		mockRegistryService := registry_service_mocks.NewMockService(t)

		fakeRepo := &model.Repo{ID: 1, UserID: 1, IsActive: true, FullName: "test/repo"}
		fakeUser := &model.User{ID: 1, Login: "testuser", Email: "test@example.com", Avatar: "avatar.png", Hash: "hash123"}
		fakeCommit := &model.Commit{SHA: "abc123", ForgeURL: "https://example.com/commit/abc123"}

		mockForge := forge_mocks.NewMockForge(t)
		mockForge.On("Name").Return("mock").Maybe()
		mockForge.On("URL").Return("https://example.com").Maybe()
		mockForge.On("BranchHead", mock.Anything, fakeUser, fakeRepo, "main").Return(fakeCommit, nil)
		mockForge.On("Netrc", fakeUser, fakeRepo).Return(&model.Netrc{
			Machine:  "example.com",
			Login:    "testuser",
			Password: "testpass",
		}, nil).Maybe()
		mockForge.On("Status", mock.Anything, fakeUser, fakeRepo, mock.Anything, mock.Anything).Return(nil).Maybe()

		mockSecretService.On("SecretListPipeline", mock.Anything, fakeRepo, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Secret{}, nil).Maybe()
		mockRegistryService.On("RegistryListPipeline", mock.Anything, fakeRepo, mock.Anything, mock.Anything).Return([]*model.Registry{}, nil).Maybe()

		mockManager := manager_mocks.NewMockManager(t)
		mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
		mockManager.On("ConfigServiceOf", mock.Anything).Return(mockConfigService)
		mockManager.On("SecretServiceOf", mock.Anything).Return(mockSecretService).Maybe()
		mockManager.On("RegistryServiceOf", mock.Anything).Return(mockRegistryService).Maybe()
		mockManager.On("EnvironmentService").Return(nil).Maybe()
		server.Config.Services.Manager = mockManager

		mockQueue := queue_mocks.NewMockQueue(t)
		mockQueue.On("Push", mock.Anything, mock.Anything).Return(nil).Maybe()
		mockQueue.On("PushAtOnce", mock.Anything, mock.Anything).Return(nil).Maybe()
		server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), mockStore, mockQueue, memory.New())

		// mimic the valid config data
		configData := []*forge_types.FileMeta{
			{Name: ".woodpecker.yml", Data: []byte("when:\n  event: manual\nsteps:\n  test:\n    image: alpine:latest\n    commands:\n      - echo test")},
		}
		mockConfigService.On("Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, false).Return(configData, nil)

		mockStore.On("GetUser", int64(1)).Return(fakeUser, nil)
		keepsPipeline(mockStore)
		mockStore.On("GetPipelineLastBefore", fakeRepo, "main", mock.Anything).Return(nil, types.ErrRecordNotExist).Maybe()
		mockStore.On("ConfigPersist", mock.Anything).Return(&model.Config{ID: 1}, nil).Maybe()
		mockStore.On("ConfigFindIdentical", mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockStore.On("PipelineConfigCreate", mock.Anything).Return(nil).Maybe()
		mockStore.On("SecretAsksPut", mock.Anything, mock.Anything).Return(nil).Maybe()
		mockStore.On("OrgGet", mock.Anything).Return(&model.Org{}, nil).Maybe()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Set("repo", fakeRepo)
		c.Set("user", fakeUser)

		c.Request, _ = http.NewRequest(http.MethodPost, "", io.NopCloser(bytes.NewBufferString(`{"branch": "main"}`)))
		c.Request.Header.Set("Content-Type", "application/json")

		CreatePipeline(NewIdempotencyKeys())(c)

		// verify the config service was called successfully (no error, returns config)
		mockConfigService.AssertCalled(t, "Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, false)
		mockForge.AssertCalled(t, "BranchHead", mock.Anything, fakeUser, fakeRepo, "main")
		mockStore.AssertCalled(t, "GetUser", int64(1))
		mockStore.AssertCalled(t, "CreatePipeline", mock.Anything)
	})

	// 2. abnormal with oldconfig: config fetch fails but returns config data (error + non-nil config) -> continues with fallback
	t.Run("abnormal workflow - cannot read config but has oldconfig", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockConfigService := config_service_mocks.NewMockService(t)
		mockSecretService := secret_service_mocks.NewMockService(t)
		mockRegistryService := registry_service_mocks.NewMockService(t)

		fakeRepo := &model.Repo{ID: 1, UserID: 1, IsActive: true, FullName: "test/repo"}
		fakeUser := &model.User{ID: 1, Login: "testuser", Email: "test@example.com", Avatar: "avatar.png", Hash: "hash123"}
		fakeCommit := &model.Commit{SHA: "abc123", ForgeURL: "https://example.com/commit/abc123"}

		mockForge := forge_mocks.NewMockForge(t)
		mockForge.On("Name").Return("mock").Maybe()
		mockForge.On("URL").Return("https://example.com").Maybe()
		mockForge.On("BranchHead", mock.Anything, fakeUser, fakeRepo, "main").Return(fakeCommit, nil)
		// mock the netrc for parse config
		mockForge.On("Netrc", fakeUser, fakeRepo).Return(&model.Netrc{
			Machine:  "example.com",
			Login:    "testuser",
			Password: "testpass",
		}, nil).Maybe()

		mockForge.On("Status", mock.Anything, fakeUser, fakeRepo, mock.Anything, mock.Anything).Return(nil).Maybe()
		mockSecretService.On("SecretListPipeline", mock.Anything, fakeRepo, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Secret{}, nil).Maybe()
		mockRegistryService.On("RegistryListPipeline", mock.Anything, fakeRepo, mock.Anything, mock.Anything).Return([]*model.Registry{}, nil).Maybe()

		mockManager := manager_mocks.NewMockManager(t)
		mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
		mockManager.On("ConfigServiceOf", mock.Anything).Return(mockConfigService)
		mockManager.On("SecretServiceOf", mock.Anything).Return(mockSecretService).Maybe()
		mockManager.On("RegistryServiceOf", mock.Anything).Return(mockRegistryService).Maybe()
		mockManager.On("EnvironmentService").Return(nil).Maybe()
		server.Config.Services.Manager = mockManager

		mockQueue := queue_mocks.NewMockQueue(t)
		mockQueue.On("Push", mock.Anything, mock.Anything).Return(nil).Maybe()
		mockQueue.On("PushAtOnce", mock.Anything, mock.Anything).Return(nil).Maybe()
		server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), mockStore, mockQueue, memory.New())

		// mimic the old config data
		oldConfigData := []*forge_types.FileMeta{
			{Name: ".woodpecker.yml", Data: []byte("when:\n  event: manual\nsteps:\n  test:\n    image: alpine:latest\n    commands:\n      - echo test")},
		}
		mockConfigService.On("Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, false).Return(oldConfigData, http.ErrHandlerTimeout)

		mockStore.On("GetUser", int64(1)).Return(fakeUser, nil)
		keepsPipeline(mockStore)
		mockStore.On("GetPipelineLastBefore", fakeRepo, "main", mock.Anything).Return(&model.Pipeline{}, nil).Maybe()
		mockStore.On("ConfigPersist", mock.Anything).Return(&model.Config{ID: 1}, nil).Maybe()
		mockStore.On("ConfigFindIdentical", mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockStore.On("PipelineConfigCreate", mock.Anything).Return(nil).Maybe()
		mockStore.On("OrgGet", mock.Anything).Return(&model.Org{}, nil).Maybe()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Set("repo", fakeRepo)
		c.Set("user", fakeUser)

		c.Request, _ = http.NewRequest(http.MethodPost, "", io.NopCloser(bytes.NewBufferString(`{"branch": "main"}`)))
		c.Request.Header.Set("Content-Type", "application/json")

		CreatePipeline(NewIdempotencyKeys())(c)

		// verify the config service returned error + old config (fallback scenario)
		mockConfigService.AssertCalled(t, "Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, false)
		mockStore.AssertCalled(t, "GetUser", int64(1))
		mockStore.AssertCalled(t, "CreatePipeline", mock.Anything)
	})

	// 3. abnormal without oldconfig: config fetch fails without config data (error + nil config) -> fails immediately
	t.Run("abnormal workflow - cannot read config and no oldconfig", func(t *testing.T) {
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockConfigService := config_service_mocks.NewMockService(t)

		fakeRepo := &model.Repo{ID: 1, UserID: 1, IsActive: true, FullName: "test/repo"}
		fakeUser := &model.User{ID: 1, Login: "testuser", Email: "test@example.com", Avatar: "avatar.png", Hash: "hash123"}
		fakeCommit := &model.Commit{SHA: "abc123", ForgeURL: "https://example.com/commit/abc123"}

		mockForge := forge_mocks.NewMockForge(t)
		mockForge.On("BranchHead", mock.Anything, fakeUser, fakeRepo, "main").Return(fakeCommit, nil)
		mockForge.On("Netrc", fakeUser, fakeRepo).Return(nil, nil).Maybe()
		mockForge.On("Status", mock.Anything, fakeUser, fakeRepo, mock.Anything, mock.Anything).Return(nil).Maybe()

		mockManager := manager_mocks.NewMockManager(t)
		mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
		mockManager.On("ConfigServiceOf", mock.Anything).Return(mockConfigService)
		server.Config.Services.Manager = mockManager
		server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), mockStore, nil, memory.New())

		// return nil config with error
		mockConfigService.On("Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, false).Return(nil, http.ErrHandlerTimeout)

		mockStore.On("GetUser", int64(1)).Return(fakeUser, nil)
		keepsPipeline(mockStore)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Set("repo", fakeRepo)
		c.Set("user", fakeUser)

		c.Request, _ = http.NewRequest(http.MethodPost, "", io.NopCloser(bytes.NewBufferString(`{"branch": "main"}`)))
		c.Request.Header.Set("Content-Type", "application/json")

		CreatePipeline(NewIdempotencyKeys())(c)

		// verify the config service returned error without any config data
		mockConfigService.AssertCalled(t, "Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, false)
		mockStore.AssertCalled(t, "GetUser", int64(1))
		mockStore.AssertCalled(t, "CreatePipeline", mock.Anything)
		mockStore.AssertCalled(t, "UpdatePipeline", mock.Anything)
	})
}

func TestPostPipeline(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// A pipeline that failed before its config was persisted.
	newErroredParent := func() *model.Pipeline {
		return &model.Pipeline{
			ID:      2,
			Number:  2,
			Status:  model.StatusError,
			Event:   model.EventPull,
			Branch:  "main",
			Refspec: "feature:main",
		}
	}

	fakeRepo := &model.Repo{ID: 1, UserID: 1, IsActive: true, FullName: "test/repo"}
	fakeUser := &model.User{ID: 1, Login: "testuser", Email: "test@example.com", Avatar: "avatar.png", Hash: "hash123"}
	// The event must match the parent's, or the workflow is filtered out.
	validConfig := []*forge_types.FileMeta{
		{Name: ".woodpecker.yml", Data: []byte("when:\n  event: pull_request\nsteps:\n  test:\n    image: alpine:latest\n    commands:\n      - echo test")},
	}

	// fetchResult is what the config service serves on the fetch. The store is
	// returned so callers can assert which persist calls ran.
	setupPost := func(t *testing.T, parent *model.Pipeline, fetchResult []*forge_types.FileMeta, target string, sessionUser *model.User) (*httptest.ResponseRecorder, *store_mocks.MockStore) {
		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore, model.AcceptDeployments.Patch(true))
		mockConfigService := config_service_mocks.NewMockService(t)
		mockSecretService := secret_service_mocks.NewMockService(t)
		mockRegistryService := registry_service_mocks.NewMockService(t)

		mockForge := forge_mocks.NewMockForge(t)
		mockForge.On("Name").Return("mock").Maybe()
		mockForge.On("URL").Return("https://example.com").Maybe()
		mockForge.On("Netrc", fakeUser, fakeRepo).Return(&model.Netrc{}, nil).Maybe()
		mockForge.On("Status", mock.Anything, fakeUser, fakeRepo, mock.Anything, mock.Anything).Return(nil).Maybe()

		mockSecretService.On("SecretListPipeline", mock.Anything, fakeRepo, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Secret{}, nil).Maybe()
		mockRegistryService.On("RegistryListPipeline", mock.Anything, fakeRepo, mock.Anything, mock.Anything).Return([]*model.Registry{}, nil).Maybe()

		mockManager := manager_mocks.NewMockManager(t)
		mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
		mockManager.On("ForgeFromUser", fakeUser).Return(mockForge, nil).Maybe()
		mockManager.On("ConfigServiceOf", mock.Anything).Return(mockConfigService)
		mockManager.On("SecretServiceOf", mock.Anything).Return(mockSecretService).Maybe()
		mockManager.On("RegistryServiceOf", mock.Anything).Return(mockRegistryService).Maybe()
		mockManager.On("EnvironmentService").Return(nil).Maybe()
		server.Config.Services.Manager = mockManager

		mockQueue := queue_mocks.NewMockQueue(t)
		mockQueue.On("Push", mock.Anything, mock.Anything).Return(nil).Maybe()
		mockQueue.On("PushAtOnce", mock.Anything, mock.Anything).Return(nil).Maybe()
		server.Config.Services.Scheduler = scheduler.NewScheduler(t.Context(), mockStore, mockQueue, memory.New())

		mockConfigService.On("Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, true).Return(fetchResult, nil)

		mockStore.On("GetUser", int64(1)).Return(fakeUser, nil)
		mockStore.On("ConfigsForPipeline", parent.ID).Return([]*model.Config{}, nil)
		keepsPipeline(mockStore)
		mockStore.On("GetPipelineLastBefore", fakeRepo, "main", mock.Anything).Return(nil, types.ErrRecordNotExist).Maybe()
		mockStore.On("GetActivePipelineList", fakeRepo).Return([]*model.Pipeline{}, nil).Maybe()
		mockStore.On("ConfigPersist", mock.Anything).Return(&model.Config{ID: 1}, nil).Maybe()
		mockStore.On("ConfigFindIdentical", mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		mockStore.On("PipelineConfigCreate", mock.Anything).Return(nil).Maybe()
		mockStore.On("OrgGet", mock.Anything).Return(&model.Org{}, nil).Maybe()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Set("repo", fakeRepo)
		c.Set("user", sessionUser)
		c.Set("pipeline", parent)
		c.Request, _ = http.NewRequest(http.MethodPost, target, nil)

		PostPipeline(NewIdempotencyKeys())(c)
		return w, mockStore
	}

	// Before the fix, Restart guarded on the empty old config rows.
	t.Run("restart of a config-less errored pipeline succeeds when the fetch yields config", func(t *testing.T) {
		w, mockStore := setupPost(t, newErroredParent(), validConfig, "", fakeUser)

		require.Equal(t, http.StatusOK, w.Code)
		var got model.Pipeline
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.NotEqual(t, model.StatusError, got.Status, "restart should not land in error status")
		for _, e := range got.Errors {
			assert.NotEqual(t, "pipeline definition not found", e.Message)
		}
		// The config must be compiled into real work, not just fetched.
		assert.NotEmpty(t, got.Workflows, "restart should produce workflows from the fetched config")
		mockStore.AssertCalled(t, "ConfigPersist", mock.Anything)
		mockStore.AssertCalled(t, "PipelineConfigCreate", mock.Anything)
		mockStore.AssertCalled(t, "WorkflowsCreate", mock.Anything)
	})

	// No old config and an empty fetch is a genuine "not found".
	t.Run("restart still errors when no old config and the fetch is empty", func(t *testing.T) {
		w, _ := setupPost(t, newErroredParent(), []*forge_types.FileMeta{}, "", fakeUser)

		require.Equal(t, http.StatusOK, w.Code)
		var got model.Pipeline
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.Equal(t, model.StatusError, got.Status)
		require.NotEmpty(t, got.Errors)
		assert.Equal(t, "pipeline definition not found", got.Errors[0].Message)
	})

	t.Run("deployment is attributed to the session user, not the original author or repo owner", func(t *testing.T) {
		parent := newErroredParent()
		parent.Status = model.StatusSuccess
		parent.Author, parent.Avatar, parent.Email, parent.Sender = "orig", "orig.png", "orig@example.com", "orig"
		deployer := &model.User{ID: 2, Login: "deployer", Email: "deployer@example.com", Avatar: "deployer.png"}
		deployConfig := []*forge_types.FileMeta{
			{Name: ".woodpecker.yml", Data: []byte("when:\n  event: deployment\nsteps:\n  test:\n    image: alpine:latest\n    commands:\n      - echo test")},
		}

		w, _ := setupPost(t, parent, deployConfig, "?event=deployment&deploy_to=prod", deployer)

		require.Equal(t, http.StatusOK, w.Code)
		var got model.Pipeline
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.Equal(t, model.EventDeploy, got.Event)
		assert.Equal(t, "deployer", got.Author)
		assert.Equal(t, "deployer.png", got.Avatar)
		assert.Equal(t, "deployer@example.com", got.Email)
		assert.Equal(t, "deployer", got.Sender)
	})
}

// A deployment is made only where the repo accepts them, which none does by default, and
// not of a pipeline of a fork, or of one that did not pass.
func TestPostPipelineDeployment(t *testing.T) {
	for _, tt := range []struct {
		settings []model.SettingsPatch
		of       model.Pipeline
		status   int
		want     string
	}{
		{nil, model.Pipeline{Status: model.StatusSuccess}, http.StatusForbidden, ""},
		{[]model.SettingsPatch{model.AcceptDeployments.Patch(false)}, model.Pipeline{Status: model.StatusSuccess}, http.StatusForbidden, ""},
		{[]model.SettingsPatch{model.AcceptDeployments.Patch(true)}, model.Pipeline{Status: model.StatusSuccess, FromFork: true}, http.StatusConflict, "a pipeline of a fork cannot be deployed"},
		{[]model.SettingsPatch{model.AcceptDeployments.Patch(true)}, model.Pipeline{Status: model.StatusFailure}, http.StatusConflict, "#2 did not pass"},
		{[]model.SettingsPatch{model.AcceptDeployments.Patch(true)}, model.Pipeline{Status: model.StatusRunning}, http.StatusConflict, "#2 did not pass"},
	} {
		s := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, s, tt.settings...)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", s)
		c.Set("repo", &model.Repo{ID: 1})
		c.Set("user", &model.User{ID: 1})
		tt.of.ID, tt.of.Number, tt.of.Event = 2, 2, model.EventPull
		c.Set("pipeline", &tt.of)
		c.Request, _ = http.NewRequest(http.MethodPost, "?event=deployment", nil)
		PostPipeline(NewIdempotencyKeys())(c)
		c.Writer.WriteHeaderNow()
		assert.Equal(t, tt.status, w.Code)
		assert.Contains(t, w.Body.String(), tt.want)
	}
}

// What API v2 refuses in a target and a task is refused here too.
func TestPostPipelineDeploymentTexts(t *testing.T) {
	long := strings.Repeat("a", deployTextMaxLen+1)
	for _, tt := range []struct{ name, query, want string }{
		{"a long target", "?event=deployment&deploy_to=" + long, "at most 250 bytes"},
		{"a long task", "?event=deployment&deploy_to=prod&deploy_task=" + long, "at most 250 bytes"},
		{"a NUL in the target", "?event=deployment&deploy_to=pr%00od", "no control or format characters"},
		{"a target read from the right", "?event=deployment&deploy_to=%E2%80%AEprod", "no control or format characters"},
		{"two lines of a task", "?event=deployment&deploy_to=prod&deploy_task=a%0Ab", "no control or format characters"},
		{"the task of a restart", "?deploy_task=a%0Ab", "no control or format characters"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := store_mocks.NewMockStore(t)
			storetest.MockSettings(t, s, model.AcceptDeployments.Patch(true))
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("store", s)
			c.Set("repo", &model.Repo{ID: 1})
			c.Set("user", &model.User{ID: 1})
			c.Set("pipeline", &model.Pipeline{ID: 2, Number: 2, Event: model.EventPush, Status: model.StatusSuccess})
			c.Request, _ = http.NewRequest(http.MethodPost, tt.query, nil)
			PostPipeline(NewIdempotencyKeys())(c)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), tt.want)
		})
	}
}

func TestPostPipelineRestartFailed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fakeRepo := &model.Repo{ID: 1, UserID: 1, IsActive: true, FullName: "test/repo"}
	fakeUser := &model.User{ID: 1, Login: "testuser"}

	post := func(t *testing.T, parent *model.Pipeline, workflows []*model.Workflow) *httptest.ResponseRecorder {
		mockForge := forge_mocks.NewMockForge(t)
		mockManager := manager_mocks.NewMockManager(t)
		mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
		mockManager.On("ForgeFromUser", fakeUser).Return(mockForge, nil).Maybe()
		server.Config.Services.Manager = mockManager

		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore, model.AcceptDeployments.Patch(true))
		mockStore.On("GetUser", int64(1)).Return(fakeUser, nil)
		mockStore.On("WorkflowList", parent).Return(workflows, nil).Maybe()
		mockStore.On("PipelineFind", mock.Anything, mock.Anything).Return(nil, nil).Maybe()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Set("repo", fakeRepo)
		c.Set("user", fakeUser)
		c.Set("pipeline", parent)
		c.Request, _ = http.NewRequest(http.MethodPost, "", nil)

		PostPipelineRestartFailed(NewIdempotencyKeys())(c)
		return w
	}

	t.Run("nothing failed", func(t *testing.T) {
		w := post(t, &model.Pipeline{ID: 2, Number: 2, Status: model.StatusSuccess}, []*model.Workflow{
			{Name: "build", State: model.StatusSuccess},
		})
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "no failed workflows")
	})

	t.Run("still running, none failed", func(t *testing.T) {
		w := post(t, &model.Pipeline{ID: 2, Number: 2, Status: model.StatusRunning}, []*model.Workflow{
			{Name: "build", State: model.StatusSuccess},
			{Name: "test", State: model.StatusRunning},
		})
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "no failed workflows")
	})

	t.Run("a deployment still running", func(t *testing.T) {
		w := post(t, &model.Pipeline{ID: 2, Number: 2, Status: model.StatusRunning, Event: model.EventDeploy}, []*model.Workflow{
			{Name: "build", State: model.StatusFailure},
			{Name: "test", State: model.StatusRunning},
		})
		assert.Equal(t, http.StatusConflict, w.Code)
		assert.Contains(t, w.Body.String(), "once it ended")
	})

	t.Run("blocked", func(t *testing.T) {
		w := post(t, &model.Pipeline{ID: 2, Number: 2, Status: model.StatusBlocked}, nil)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "blocked")
	})

	t.Run("event can't be changed", func(t *testing.T) {
		for _, query := range []string{"event=deployment", "deploy_to=production", "deploy_task=migrate"} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request, _ = http.NewRequest(http.MethodPost, "/?"+query, nil)

			PostPipelineRestartFailed(NewIdempotencyKeys())(c)
			assert.Equal(t, http.StatusBadRequest, w.Code, query)
		}
	})
}

func TestDeletePipelineLogs(t *testing.T) {
	steps := []*model.Step{
		{ID: 3, PipelineID: 2, Attempt: 1, State: model.StatusSuccess},
		{ID: 4, PipelineID: 2, Attempt: 1, State: model.StatusFailure},
		{ID: 5, PipelineID: 2, Attempt: 1, State: model.StatusSkipped},
	}
	for name, tt := range map[string]struct {
		first, second error
		more          []*model.Step
		want          int
		left          string
	}{
		"deletes the logs of every step that has one":        {want: http.StatusNoContent},
		"reports a failed delete and still tries every step": {first: assert.AnError, want: http.StatusInternalServerError},
		"reports a failed delete of the last step":           {second: assert.AnError, want: http.StatusInternalServerError},
		"names those it leaves, and deletes the others": {
			more: []*model.Step{
				{ID: 6, Name: "cleanup", PipelineID: 2, Attempt: 1, State: model.StatusRunning},
				{ID: 77, Name: "mtr", PipelineID: 2, Attempt: 1, State: model.StatusFailure},
			},
			want: http.StatusUnprocessableEntity, left: "cleanup (it has not ended), mtr (its tests are not read yet)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, text := deleteLogsWith(t, DeletePipelineLogs, &model.Pipeline{ID: 2, Status: model.StatusFailure}, append(slices.Clone(steps), tt.more...),
				map[int64]bool{3: true, 4: true, 6: true, 77: true}, map[int64]error{3: tt.first, 4: tt.second}, map[int64]error{3: nil, 4: nil})
			assert.Equal(t, tt.want, got)
			assert.Contains(t, text, tt.left)
		})
	}
}

func TestGetRepoWorkflows(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fakeRepo := &model.Repo{ID: 1, UserID: 1, IsActive: true, FullName: "test/repo", Branch: "develop"}
	fakeUser := &model.User{ID: 1, Login: "testuser"}
	fakeCommit := &model.Commit{SHA: "abc123", ForgeURL: "https://example.com/commit/abc123"}

	configData := []*forge_types.FileMeta{
		{Name: "lint", Data: []byte("steps:\n  - name: lint\n    image: alpine")},
		{Name: "build", Data: []byte("depends_on: [lint]\nsteps:\n  - name: build\n    image: alpine")},
		{Name: "push-only", Data: []byte("when:\n  event: push\nsteps:\n  - name: push\n    image: alpine")},
		{Name: "matrix", Data: []byte("matrix:\n  GO: ['1', '2']\nsteps:\n  - name: test\n    image: golang:${GO}")},
	}
	expectedWorkflows := `[{"name":"build","depends_on":["lint"]},{"name":"lint"},{"name":"matrix"}]`

	// run wires the mocks of a workflow listing, returning the config
	// service's result for the fetch, and serves GET /workflows?branch=branch,
	// without the query parameter for an empty branch.
	run := func(t *testing.T, branch string, configs []*forge_types.FileMeta, fetchErr error) (*httptest.ResponseRecorder, *forge_mocks.MockForge) {
		t.Helper()

		mockForge := forge_mocks.NewMockForge(t)
		mockForge.On("Name").Return("mock").Maybe()
		mockForge.On("URL").Return("https://example.com").Maybe()
		mockForge.On("BranchHead", mock.Anything, fakeUser, fakeRepo, mock.Anything).Return(fakeCommit, nil)

		mockConfigService := config_service_mocks.NewMockService(t)
		mockConfigService.On("Fetch", mock.Anything, mockForge, fakeUser, fakeRepo, "", mock.Anything, mock.Anything, false).Return(configs, fetchErr)

		mockManager := manager_mocks.NewMockManager(t)
		mockManager.On("ForgeFromRepo", fakeRepo).Return(mockForge, nil)
		mockManager.On("ConfigServiceOf", mock.Anything).Return(mockConfigService)
		mockManager.On("EnvironmentService").Return(nil).Maybe()
		server.Config.Services.Manager = mockManager

		mockStore := store_mocks.NewMockStore(t)
		storetest.MockSettings(t, mockStore)
		mockStore.On("GetUser", int64(1)).Return(fakeUser, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("store", mockStore)
		c.Set("repo", fakeRepo)
		c.Set("user", fakeUser)
		url := "/workflows"
		if branch != "" {
			url += "?branch=" + branch
		}
		c.Request, _ = http.NewRequest(http.MethodGet, url, nil)

		GetRepoWorkflows(c)
		c.Writer.WriteHeaderNow()

		return w, mockForge
	}

	t.Run("lists the workflows a manual pipeline would run", func(t *testing.T) {
		w, mockForge := run(t, "main", configData, nil)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, expectedWorkflows, w.Body.String(), "should skip other events and list matrix workflows once")
		mockForge.AssertCalled(t, "BranchHead", mock.Anything, fakeUser, fakeRepo, "main")
	})

	t.Run("defaults to the default branch of the repo", func(t *testing.T) {
		w, mockForge := run(t, "", configData, nil)

		assert.Equal(t, http.StatusOK, w.Code)
		mockForge.AssertCalled(t, "BranchHead", mock.Anything, fakeUser, fakeRepo, "develop")
	})

	t.Run("returns an empty list without config", func(t *testing.T) {
		w, _ := run(t, "main", nil, &forge_types.ErrConfigNotFound{Configs: []string{".woodpecker.yml"}})

		assert.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, `[]`, w.Body.String())
	})

	t.Run("reports an invalid config", func(t *testing.T) {
		w, _ := run(t, "main", []*forge_types.FileMeta{{Name: "broken", Data: []byte("steps: [")}}, nil)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "could not parse pipeline config")
	})

	t.Run("falls back to the old config when fetching fails", func(t *testing.T) {
		w, _ := run(t, "main", configData, http.ErrHandlerTimeout)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, expectedWorkflows, w.Body.String())
	})

	t.Run("fails when fetching fails without old config", func(t *testing.T) {
		w, _ := run(t, "main", nil, http.ErrHandlerTimeout)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
	})

	t.Run("requires push access", func(t *testing.T) {
		// no manager expectations: reaching the handler would fail the test
		server.Config.Services.Manager = manager_mocks.NewMockManager(t)

		r := gin.New()
		r.GET("/workflows", func(c *gin.Context) {
			c.Set("user", fakeUser)
			c.Set("perm", &model.Perm{Pull: true})
		}, session.MustPush, GetRepoWorkflows)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/workflows", nil))

		assert.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestRestartEnvs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost,
		"/?fork=true&event=deploy&deploy_to=prod&deploy_task=migrate&access_token=x&FOO=bar", nil)

	assert.Equal(t, map[string]string{"FOO": "bar"}, restartEnvs(c),
		"the options of the restart endpoints never become pipeline variables")
}

// atAttempt matches the step at its attempt.
func atAttempt(step *model.Step) any {
	return mock.MatchedBy(func(s *model.Step) bool { return s.ID == step.ID && s.Attempt == step.Attempt })
}
