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

//go:build test

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// pushTo stores the user's permission to push to the repo, synced now.
func (env *eventsV2Env) pushTo(t *testing.T, repo *model.Repo) {
	t.Helper()
	require.NoError(t, env.store.PermUpsert(&model.Perm{
		UserID: env.user.ID, RepoID: repo.ID, Pull: true, Push: true, Synced: time.Now().Unix(),
	}))
}

// withCancelScheduler sets a scheduler that has no task of any workflow.
func withCancelScheduler(t *testing.T) {
	t.Helper()
	scheduler := scheduler_mocks.NewMockScheduler(t)
	scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil).Maybe()
	scheduler.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	previous := server.Config.Services.Scheduler
	server.Config.Services.Scheduler = scheduler
	t.Cleanup(func() { server.Config.Services.Scheduler = previous })
}

func cancelPath(p *model.Pipeline) string { return fmt.Sprintf("/api/v2/pipelines/%d/cancel", p.ID) }

func TestCancelV2(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)
	p := env.pipeline(t, env.mine, 1)

	status, body := env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), CancelRequest{Reason: "not needed"})
	require.Equal(t, http.StatusOK, status, string(body))
	var summary view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &summary))
	assert.Equal(t, p.ID, summary.ID)
	assert.Equal(t, string(model.StatusCanceled), summary.Status)

	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusCanceled, stored.Status)
	require.NotNil(t, stored.CancelInfo)
	assert.Equal(t, env.user.Login, stored.CancelInfo.CanceledByUser)

	// the second cancel finds it finished
	status, body = env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, string(body), `"code":"conflict"`)
	assert.Contains(t, string(body), "canceled")
}

func TestCancelV2Finished(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)
	p := env.pipeline(t, env.mine, 1)
	p.Status, p.Finished = model.StatusSuccess, time.Now().Unix()
	require.NoError(t, env.store.UpdatePipeline(p))

	status, body := env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, string(body), "the pipeline is success")
}

func TestCancelV2BotToken(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)
	canceler := env.createBot(t, BotTokenRequest{Name: "canceler", Scopes: []model.BotScope{model.BotScopeRestart}})
	p := env.pipeline(t, env.mine, 1)

	status, body := env.call(t, http.MethodPost, cancelPath(p), botAuth(canceler.Token), CancelRequest{Reason: "superseded"})
	require.Equal(t, http.StatusOK, status, string(body))
	calls, err := env.store.BotTokenCallList(canceler.ID, model.BotTokenCallCursor{}, 1)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, "superseded", calls[0].Reason)
	assert.Equal(t, env.mine.ID, calls[0].RepoID)
	assert.Equal(t, p.ID, calls[0].PipelineID)
}

func TestCancelV2Refused(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	canceler := env.createBot(t, BotTokenRequest{Name: "canceler", Scopes: []model.BotScope{model.BotScopeRestart}})
	reader := env.createBot(t, BotTokenRequest{Name: "reader", Scopes: []model.BotScope{model.BotScopeRead}})
	mine, theirs := env.pipeline(t, env.mine, 1), env.pipeline(t, env.theirs, 1)

	for _, tt := range []struct {
		name   string
		header http.Header
		path   string
		body   any
		status int
		want   string
	}{
		{"without the restart scope", botAuth(reader.Token), cancelPath(mine), nil, http.StatusForbidden, `"code":"missing_scope","message":"missing scope: restart","scope":"restart"`},
		{"an owner who may only pull", botAuth(canceler.Token), cancelPath(mine), nil, http.StatusForbidden, `"code":"forbidden"`},
		{"a user who may only pull", userAuth(t, env.user), cancelPath(mine), nil, http.StatusForbidden, "push access"},
		{"a user who may not pull", userAuth(t, env.user), cancelPath(theirs), nil, http.StatusNotFound, "not found"},
		{"no such pipeline", userAuth(t, env.user), "/api/v2/pipelines/9999/cancel", nil, http.StatusNotFound, ""},
		{"a bad id", userAuth(t, env.user), "/api/v2/pipelines/abc/cancel", nil, http.StatusBadRequest, `"param":"pipeline_id"`},
		{"a long reason", userAuth(t, env.user), cancelPath(mine), CancelRequest{Reason: strings.Repeat("x", 201)}, http.StatusBadRequest, `"param":"reason"`},
		{"no login", nil, cancelPath(mine), nil, http.StatusUnauthorized, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			status, body := env.call(t, http.MethodPost, tt.path, tt.header, tt.body)
			assert.Equal(t, tt.status, status)
			assert.Contains(t, string(body), tt.want)
		})
	}

	stored, err := env.store.GetPipeline(mine.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusPending, stored.Status, "a refused cancel cancels nothing")
}
