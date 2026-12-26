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
	"context"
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
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// pushTo stores the user's permission to push to the repo, synced now.
func (env *eventsV2Env) pushTo(t *testing.T, repo *model.Repo) {
	t.Helper()
	require.NoError(t, env.store.PermUpsert(&model.Perm{
		UserID: env.user.ID, RepoID: repo.ID, Pull: true, Push: true, Synced: env.synced(),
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

func TestCancelV2Running(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)
	p := env.running(t, env.mine, 1)

	// no forge: the workflow no agent holds is killed and ended without one
	status, body := env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	var summary view.PipelineSummary
	require.NoError(t, json.Unmarshal(body, &summary))
	assert.Equal(t, string(model.StatusKilled), summary.Status, "it ran")

	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusKilled, stored.Status)
	workflows, err := env.store.WorkflowGetTree(stored)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	assert.Equal(t, model.StatusKilled, workflows[0].State)
	assert.NotZero(t, workflows[0].Finished)
	require.Len(t, workflows[0].Children, 1)
	assert.Equal(t, model.StatusKilled, workflows[0].Children[0].State)
	assert.NotZero(t, workflows[0].Children[0].Finished)
}

// The answer to a cancel tells until when the after of a step goes on, that to a second,
// which stops it, no more.
func TestCancelV2After(t *testing.T) {
	env := newEventsV2Env(t)
	scheduler := scheduler_mocks.NewMockScheduler(t)
	scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, ids []string, _ bool) ([]string, error) { return ids, nil },
	)
	scheduler.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	previous := server.Config.Services.Scheduler
	server.Config.Services.Scheduler = scheduler
	t.Cleanup(func() { server.Config.Services.Scheduler = previous })
	env.pushTo(t, env.mine)
	p := env.running(t, env.mine, 1)
	steps, err := env.store.StepList(p.ID)
	require.NoError(t, err)
	steps[0].AfterTimeout, steps[0].After = 600, &model.StepAfter{CommandsState: model.StatusSuccess, State: model.StatusRunning, Started: time.Now().Unix()}
	require.NoError(t, env.store.StepUpdate(steps[0]))

	for i, told := range []bool{true, false} {
		if i == 1 {
			// one that came after another is not taken for a second
			status, body := env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), nil)
			require.Equal(t, http.StatusConflict, status, string(body))
			scheduler.AssertNumberOfCalls(t, "CancelWorkflows", 1)
		}
		status, body := env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), CancelRequest{Again: i == 1})
		require.Equal(t, http.StatusOK, status, string(body))
		var summary view.PipelineSummary
		require.NoError(t, json.Unmarshal(body, &summary))
		after := summary.Workflows[0].Steps[0].After
		assert.Equal(t, string(model.StatusRunning), after.Status)
		assert.Equal(t, told, after.Until != "", "cancel %d", i+1)
	}
}

func TestCancelV2Blocked(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)
	p := env.pipeline(t, env.mine, 1)
	p.Status = model.StatusBlocked
	require.NoError(t, env.store.UpdatePipeline(p))
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{{
		PipelineID: p.ID, PID: 1, Name: "deploy", State: model.StatusPending,
		Children: []*model.Step{{UUID: fmt.Sprintf("%d-2", p.ID), PipelineID: p.ID, PID: 2, PPID: 1, Name: "ship", State: model.StatusPending}},
	}}))

	status, body := env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusCanceled, stored.Status, "nothing of it ran")
	workflows, err := env.store.WorkflowGetTree(stored)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	assert.NotContains(t, []model.StatusValue{model.StatusPending, model.StatusRunning}, workflows[0].State, "the workflow ended")
	assert.Equal(t, model.StatusCanceled, workflows[0].Children[0].State, "the step")
}

// endsBeforeCancel is a store whose pipeline ends right before a cancel
// claims it, as when it ends between the read and the claim.
type endsBeforeCancel struct{ store.Store }

func (s endsBeforeCancel) PipelineCancel(p *model.Pipeline) (bool, error) {
	ended, err := s.GetPipeline(p.ID)
	if err != nil {
		return false, err
	}
	ended.Status, ended.Finished = model.StatusSuccess, time.Now().Unix()
	if err := s.UpdatePipeline(ended); err != nil {
		return false, err
	}
	return s.Store.PipelineCancel(p)
}

func TestCancelV2LosesTheClaim(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)
	p := env.pipeline(t, env.mine, 1)
	env.wrap = func(s store.Store) store.Store { return endsBeforeCancel{s} }

	status, body := env.call(t, http.MethodPost, cancelPath(p), userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusConflict, status, string(body))
	assert.Contains(t, string(body), "the pipeline is success")
	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSuccess, stored.Status)
	assert.Nil(t, stored.CancelInfo)
}

func TestCanceledOrConflict(t *testing.T) {
	for _, s := range []model.StatusValue{model.StatusKilled, model.StatusCanceled} {
		assert.NoError(t, canceledOrConflict(&model.Pipeline{Status: s}), s)
	}
	for _, s := range []model.StatusValue{model.StatusSuccess, model.StatusFailure, model.StatusError, model.StatusRunning} {
		err := canceledOrConflict(&model.Pipeline{Status: s})
		var verr *view.Error
		require.ErrorAs(t, err, &verr, s)
		assert.Equal(t, view.Conflict, verr.Kind)
		assert.Contains(t, verr.Msg, "the pipeline is "+string(s))
	}
}

// The reason of a call with a bot token is recorded whole up to the limit;
// a longer one is refused and none of it recorded, by a cancel and by a
// restart alike.
func TestWriteV2ReasonLimit(t *testing.T) {
	for _, verb := range []string{"cancel", "restart"} {
		t.Run(verb, func(t *testing.T) {
			env := newEventsV2Env(t)
			withCancelScheduler(t)
			env.pushTo(t, env.mine)
			bot := env.createBot(t, BotTokenRequest{Name: "bot", Scopes: []model.BotScope{model.BotScopeRestart}})
			p := env.pipeline(t, env.mine, 1)
			path := fmt.Sprintf("/api/v2/pipelines/%d/%s", p.ID, verb)
			lastCall := func() *model.BotTokenCall {
				calls, err := env.store.BotTokenCallList(bot.ID, model.BotTokenCallCursor{}, 1)
				require.NoError(t, err)
				require.Len(t, calls, 1)
				return calls[0]
			}

			long := strings.Repeat("ж", cancelReasonMaxLen/2) + "x"
			status, body := env.call(t, http.MethodPost, path, botAuth(bot.Token), map[string]string{"reason": long})
			assert.Equal(t, http.StatusBadRequest, status, string(body))
			assert.Contains(t, string(body), `"param":"reason"`)
			call := lastCall()
			assert.Equal(t, http.StatusBadRequest, call.Status, "a refused call is recorded")
			assert.Empty(t, call.Reason, "without the reason it was refused for")

			if verb == "restart" {
				// a restart needs a config to run: its 200-byte reason is
				// checked by the cancel
				return
			}
			exact := strings.Repeat("ж", cancelReasonMaxLen/2)
			require.Len(t, exact, cancelReasonMaxLen)
			status, body = env.call(t, http.MethodPost, path, botAuth(bot.Token), CancelRequest{Reason: exact})
			require.Equal(t, http.StatusOK, status, string(body))
			call = lastCall()
			assert.Equal(t, http.StatusOK, call.Status)
			assert.Equal(t, exact, call.Reason, "whole")
		})
	}
}

// A session's csrf token is of its user: another user's is refused.
func TestCancelV2CsrfOfAnotherUser(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)
	p := env.pipeline(t, env.mine, 1)
	users, err := env.store.GetUserList(&model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	var other *model.User
	for _, u := range users {
		if u.Login == "other" {
			other = u
		}
	}
	require.NotNil(t, other)
	csrf, err := session.CsrfToken(other)
	require.NoError(t, err)

	status, _ := env.call(t, http.MethodPost, cancelPath(p), sessionAuth(t, env.user, csrf), nil)
	assert.Equal(t, http.StatusUnauthorized, status)
	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusPending, stored.Status, "nothing canceled")

	mine, err := session.CsrfToken(env.user)
	require.NoError(t, err)
	status, body := env.call(t, http.MethodPost, cancelPath(p), sessionAuth(t, env.user, mine), nil)
	assert.Equal(t, http.StatusOK, status, string(body))
}
