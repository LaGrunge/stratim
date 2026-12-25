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
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// approvals is a server with pipelines of forks that wait for an approval.
type approvals struct {
	*eventsV2Env
	forge     *forgeOfPulls
	scheduler *scheduler_mocks.MockScheduler
	// secretsAway is why the service of the secrets does not answer, if it does not
	secretsAway error
}

// heldCommit is what the pipelines of approvals.held are of.
const heldCommit = "0a1b2c3d4e5f60718293a4b5c6d7e8f901234567"

// forgeOfPulls is a forge that tells the head of its pull requests.
type forgeOfPulls struct {
	*forge_mocks.MockForge
	head  string
	err   error
	mu    sync.Mutex // of what is told of who asked, at once with others
	asked int
	// as is who asked last
	as *model.User
}

func (f *forgeOfPulls) PullHead(ctx context.Context, u *model.User, _ *model.Repo, _ int64, _ model.WebhookEvent) (string, error) {
	f.mu.Lock()
	f.asked++
	f.as = u
	f.mu.Unlock()
	if _, limited := ctx.Deadline(); !limited {
		return "", errors.New("asked without a limit")
	}
	return f.head, f.err
}

func (*forgeOfPulls) CommitURL(repo *model.Repo, sha string) string {
	return repo.ForgeURL + "/commit/" + sha
}

func (*forgeOfPulls) PullURL(repo *model.Repo, number int64) string {
	return fmt.Sprintf("%s/pull/%d", repo.ForgeURL, number)
}

func (*forgeOfPulls) CompareURL(repo *model.Repo, from, to string) string {
	return repo.ForgeURL + "/compare/" + from + "..." + to
}

func newApprovals(t *testing.T) *approvals {
	t.Helper()
	env := &approvals{eventsV2Env: newEventsV2Env(t), forge: &forgeOfPulls{MockForge: forge_mocks.NewMockForge(t), head: heldCommit}}
	env.pushTo(t, env.mine)
	org, err := env.store.OrgFindByName(env.user.Login, env.mine.ForgeID)
	require.NoError(t, err)
	env.mine.OrgID = org.ID
	storetest.SetPlace(t, env.store, env.mine)
	storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventPull}))
	require.NoError(t, env.store.UpdateRepo(env.mine))

	env.forge.On("Netrc", mock.Anything, mock.Anything).Return(new(model.Netrc), nil).Maybe()
	env.forge.On("Name").Return("github").Maybe()
	env.forge.On("URL").Return("https://github.example.test").Maybe()
	env.views.ForgeOf = func(*model.Repo) (forge.Forge, error) { return env.forge, nil }
	manager := manager_mocks.NewMockManager(t)
	manager.On("ForgeFromRepo", mock.Anything).Return(env.forge, nil).Maybe()
	secrets := secret_service_mocks.NewMockService(t)
	secrets.EXPECT().SecretListPipeline(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *model.Repo, _ *model.Pipeline, _ *model.Netrc) ([]*model.Secret, error) {
			return nil, env.secretsAway
		}).Maybe()
	manager.On("SecretServiceOf", mock.Anything).Return(secrets).Maybe()
	registries := registry_service_mocks.NewMockService(t)
	registries.On("RegistryListPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	manager.On("RegistryServiceOf", mock.Anything).Return(registries).Maybe()
	manager.On("ForgeFromUser", mock.Anything).Return(env.forge, nil).Maybe()
	configs := config_service_mocks.NewMockService(t)
	configs.EXPECT().Fetch(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, true).
		RunAndReturn(func(_ context.Context, _ forge.Forge, _ *model.User, _ *model.Repo, _ string, _ *model.Pipeline, stored []*forge_types.FileMeta, _ bool) ([]*forge_types.FileMeta, error) {
			return stored, nil
		}).Maybe()
	manager.On("ConfigServiceOf", mock.Anything).Return(configs).Maybe()
	manager.On("EnvironmentService").Return(nil).Maybe()
	server.Config.Services.Manager = manager // newEventsV2Env puts back the one before

	scheduler := scheduler_mocks.NewMockScheduler(t)
	scheduler.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	scheduler.EXPECT().StartPipeline(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil).Maybe()
	env.scheduler = scheduler
	previous := server.Config.Services.Scheduler
	server.Config.Services.Scheduler = scheduler
	t.Cleanup(func() { server.Config.Services.Scheduler = previous })
	return env
}

const heldConfig = "when:\n  - event: [pull_request, push]\nskip_clone: true\nsteps:\n  - name: test\n    image: alpine\n    commands: [make]\n"

// held is a pipeline of a pull request from a fork that waits for an approval.
func (env *approvals) held(t *testing.T, number int64, config string) *model.Pipeline {
	t.Helper()
	p := &model.Pipeline{
		RepoID: env.mine.ID, Number: number, Event: model.EventPull, FromFork: true, Author: "anna", Branch: "main", Ref: "refs/pull/7/head", Refspec: "fix:main", Commit: heldCommit,
		Status: model.StatusBlocked, Approval: &model.PipelineApproval{RequiredFor: model.RequireApprovalForks, Level: model.SettingsRepo},
	}
	require.NoError(t, env.store.CreatePipeline(p))
	stored, err := env.store.ConfigPersist(&model.Config{RepoID: env.mine.ID, Name: ".woodpecker.yaml", Data: []byte(config)})
	require.NoError(t, err)
	require.NoError(t, env.store.PipelineConfigCreate(&model.PipelineConfig{ConfigID: stored.ID, PipelineID: p.ID}))
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{{
		PipelineID: p.ID, PID: 1, Name: "held", State: model.StatusBlocked,
		Children: []*model.Step{{UUID: fmt.Sprintf("held-%d", p.ID), PipelineID: p.ID, PID: 2, PPID: 1, Name: "test", State: model.StatusBlocked}},
	}}))
	return p
}

func (env *approvals) decide(t *testing.T, p *model.Pipeline, what string) (int, string) {
	t.Helper()
	status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/%s", p.ID, what), userAuth(t, env.user), nil)
	return status, string(body)
}

func (env *approvals) summary(t *testing.T, p *model.Pipeline) view.PipelineSummary {
	t.Helper()
	status, body := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d", p.ID), userAuth(t, env.user), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	return summaryOf(t, string(body))
}

func summaryOf(t *testing.T, body string) (s view.PipelineSummary) {
	t.Helper()
	require.NoError(t, json.Unmarshal([]byte(body), &s), body)
	return s
}

// notStarted asserts that nothing was given to the agents.
func (env *approvals) notStarted(t *testing.T) {
	t.Helper()
	env.scheduler.AssertNotCalled(t, "StartPipeline", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func (env *approvals) stays(t *testing.T, p *model.Pipeline) {
	t.Helper()
	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusBlocked, stored.Status)
	assert.Empty(t, stored.Reviewer)
	tree, err := env.store.WorkflowGetTree(stored)
	require.NoError(t, err)
	require.Len(t, tree, 1)
	assert.Equal(t, "held", tree[0].Name)
	assert.Equal(t, model.StatusBlocked, tree[0].State)
}

func TestApproveV2(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)

	// why it waits, as it was when it was made
	storetest.SetSettings(t, env.store, env.mine, model.ApprovalRequiredFor.Patch(model.RequireApprovalNone))
	require.NoError(t, env.store.UpdateRepo(env.mine))
	waits := env.summary(t, p)
	assert.Equal(t, &view.ApprovalView{
		RequiredFor: "forks", Level: "repo", SetBy: "me/mine", Reason: "It comes from a fork, and pipelines from forks wait.", ChangesURL: "/compare/main..." + heldCommit,
	}, waits.Approval)
	assert.True(t, waits.Rights.Push)
	assert.Equal(t, perm.Fresh, waits.Rights.State)

	status, body := env.decide(t, p, "approve")
	require.Equal(t, http.StatusOK, status, body)
	approved := summaryOf(t, body)
	assert.Equal(t, "pending", approved.Status)
	assert.Equal(t, "me", approved.Approval.By)
	assert.NotEmpty(t, approved.Approval.At)
	require.Len(t, approved.Workflows, 1)
	assert.Equal(t, "woodpecker", approved.Workflows[0].Name, "built anew")
	assert.Equal(t, "pending", approved.Workflows[0].Status)

	// pressed twice
	status, body = env.decide(t, p, "approve")
	assert.Equal(t, http.StatusOK, status, body)
	status, body = env.decide(t, p, "decline")
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, body, "me approved it already")
}

func TestDeclineV2(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)

	status, body := env.decide(t, p, "decline")
	require.Equal(t, http.StatusOK, status, body)
	declined := summaryOf(t, body)
	assert.Equal(t, "declined", declined.Status)
	assert.Equal(t, "me", declined.Approval.By)
	assert.Equal(t, "declined", declined.Workflows[0].Status)
	assert.Equal(t, "declined", declined.Workflows[0].Steps[0].Status)

	status, body = env.decide(t, p, "decline")
	assert.Equal(t, http.StatusOK, status, body)
	status, body = env.decide(t, p, "approve")
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, body, "me declined it already")
}

// What became of a pipeline in the meantime is told.
func TestApproveV2TooLate(t *testing.T) {
	env := newApprovals(t)
	for i, tt := range []struct {
		name   string
		become func(*model.Pipeline)
		want   string
	}{
		{"approved", func(p *model.Pipeline) { p.Status, p.Reviewer = model.StatusRunning, "bert" }, "bert approved it already"},
		{"declined", func(p *model.Pipeline) { p.Status, p.Reviewer = model.StatusDeclined, "bert" }, "bert declined it already"},
		{"canceled", func(p *model.Pipeline) {
			p.Status, p.CancelInfo = model.StatusCanceled, &model.CancelInfo{CanceledByUser: "carl"}
		}, "carl canceled it"},
		{"approved, then canceled", func(p *model.Pipeline) {
			p.Status, p.Reviewer, p.CancelInfo = model.StatusKilled, "me", &model.CancelInfo{CanceledByUser: "carl"}
		}, "carl canceled it"},
		{"superseded", func(p *model.Pipeline) {
			p.Status, p.CancelInfo = model.StatusCanceled, &model.CancelInfo{SupersededBy: 77}
		}, "#77 took its place"},
		{"never held", func(p *model.Pipeline) { p.Status = model.StatusSuccess }, "it is success"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := env.held(t, int64(i+1), heldConfig)
			tt.become(p)
			require.NoError(t, env.store.UpdatePipeline(p))
			for _, what := range []string{"approve", "decline"} {
				status, body := env.decide(t, p, what)
				assert.Equal(t, http.StatusConflict, status, body)
				assert.Contains(t, body, tt.want)
			}
		})
	}
}

// One read as blocked, and decided before it is written, is not written over.
func TestApproveV2LosesTheClaim(t *testing.T) {
	for _, what := range []string{"approve", "decline"} {
		t.Run(what, func(t *testing.T) {
			env := newApprovals(t)
			p := env.held(t, 1, heldConfig)
			env.wrap = func(s store.Store) store.Store { return declinesFirst{s} }
			status, body := env.decide(t, p, what)
			assert.Equal(t, http.StatusConflict, status, body)
			assert.Contains(t, body, "bert declined it already")
		})
	}
}

// declinesFirst is a store in which somebody else declines a pipeline right
// before it is decided.
type declinesFirst struct{ store.Store }

func (s declinesFirst) byBert(p *model.Pipeline) error {
	other := *p
	other.Status, other.Reviewer = model.StatusDeclined, "bert"
	_, err := s.Store.PipelineDecline(&other)
	return err
}

func (s declinesFirst) PipelineApprove(p *model.Pipeline, w []*model.Workflow) (bool, error) {
	if err := s.byBert(p); err != nil {
		return false, err
	}
	return s.Store.PipelineApprove(p, w)
}

func (s declinesFirst) PipelineDecline(p *model.Pipeline) (bool, error) {
	if err := s.byBert(p); err != nil {
		return false, err
	}
	return s.Store.PipelineDecline(p)
}

func TestApproveV2AtOnce(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			status, body := env.decide(t, p, "approve")
			assert.Equal(t, http.StatusOK, status, body)
		})
	}
	all.Wait()
	assert.Len(t, env.summary(t, p).Workflows, 1)
}

// An older pipeline of a pull request is not run in place of the newer one.
func TestApproveV2Superseded(t *testing.T) {
	env := newApprovals(t)
	older, newer := env.held(t, 1, heldConfig), env.held(t, 2, heldConfig)
	status, body := env.decide(t, older, "approve")
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, body, "#2 is newer and takes its place")
	assert.EqualValues(t, 2, env.summary(t, older).Approval.NewerPipeline)
	assert.Zero(t, env.summary(t, newer).Approval.NewerPipeline)
	env.notStarted(t)
	env.stays(t, older)

	status, body = env.decide(t, newer, "approve")
	require.Equal(t, http.StatusOK, status, body)
	status, body = env.decide(t, older, "approve")
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, body, "#2 took its place")
	assert.Zero(t, env.summary(t, older).Approval.NewerPipeline, "it does not wait")

	// both, where the repository keeps the older ones
	storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{}))
	require.NoError(t, env.store.UpdateRepo(env.mine))
	older = env.held(t, 3, heldConfig)
	env.held(t, 4, heldConfig)
	status, body = env.decide(t, older, "approve")
	assert.Equal(t, http.StatusOK, status, body)
}

// What cannot be asked now leaves the pipeline as it is.
func TestApproveV2Away(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)
	env.secretsAway = errors.New("connection refused")
	status, body := env.decide(t, p, "approve")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Contains(t, body, `"code":"unavailable"`)
	assert.Contains(t, body, `"retryable":true,"retry_after_s":10`)
	env.stays(t, p)

	env.secretsAway = nil
	status, body = env.decide(t, p, "approve")
	assert.Equal(t, http.StatusOK, status, body)
}

// A config that does not run ends the pipeline, whose errors tell why; one that
// selects nothing leaves it.
func TestApproveV2Config(t *testing.T) {
	env := newApprovals(t)
	broken := env.held(t, 1, "steps:\n  - name: test\n    image: []\n")
	status, body := env.decide(t, broken, "approve")
	require.Equal(t, http.StatusOK, status, body)
	ended := summaryOf(t, body)
	assert.Equal(t, "error", ended.Status)
	assert.NotEmpty(t, ended.Error)
	assert.Equal(t, "me", ended.Approval.By)

	none := env.held(t, 2, "when:\n  - event: tag\nsteps:\n  - name: test\n    image: alpine\n    commands: [make]\n")
	status, body = env.decide(t, none, "approve")
	assert.Equal(t, http.StatusConflict, status, body)
	assert.Contains(t, body, "selects none of its workflows")
	env.stays(t, none)
}

func TestApproveV2Refused(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)
	env.perm(t, env.mine, true) // no push
	theirs := env.pipeline(t, env.theirs, 1)
	bot := env.createBot(t, BotTokenRequest{Name: "bot", Scopes: []model.BotScope{model.BotScopeRestart}})

	for _, what := range []string{"approve", "decline"} {
		status, body := env.decide(t, p, what)
		assert.Equal(t, http.StatusForbidden, status)
		assert.Contains(t, body, "needs push access to the repo")
		status, body = env.decide(t, theirs, what)
		assert.Equal(t, http.StatusNotFound, status)
		assert.NotContains(t, body, "theirs")
		_, unknown := env.decide(t, &model.Pipeline{ID: 9999}, what)
		assert.Equal(t, unknown, body, "as of one that is not there")
		status, _ = env.decide(t, &model.Pipeline{ID: -1}, what)
		assert.Equal(t, http.StatusBadRequest, status)

		path := fmt.Sprintf("/api/v2/pipelines/%d/%s", p.ID, what)
		status, _ = env.call(t, http.MethodPost, path, botAuth(bot.Token), nil)
		assert.Equal(t, http.StatusForbidden, status, "a bot token")
		status, _ = env.call(t, http.MethodPost, path, nil, nil)
		assert.Equal(t, http.StatusUnauthorized, status)
	}
	env.stays(t, p)
	assert.False(t, env.summary(t, p).Rights.Push)
}

// Whether they may approve is asked of the forge as the page is read, beside it.
func TestApproveV2Rights(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)
	old := time.Now().Add(-2 * perm.SyncInterval).Unix()
	require.NoError(t, env.store.PermPrune(env.user.ID, nil, 1<<40))
	require.NoError(t, env.store.UpdateUserCols(&model.User{ID: env.user.ID}, "perms_synced")) // told long ago
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Synced: old}))

	// the forge is away
	env.forge.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("502")).Once()
	status, body := env.decide(t, p, "approve")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Contains(t, body, "its forge does not tell now whether you have it")
	env.stays(t, p)

	repo := *env.mine
	repo.Perm = &model.Perm{Pull: true, Push: true}
	env.forge.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(&repo, nil).Once()
	rights := env.summary(t, p).Rights
	assert.Equal(t, perm.Stale, rights.State)
	assert.False(t, rights.Push)
	env.renewals.Wait()
	rights = env.summary(t, p).Rights
	assert.Equal(t, perm.Fresh, rights.State)
	assert.True(t, rights.Push)
}

// A restart of a pipeline that nobody approved does not run it: it is held anew, for
// the reason the first was; with a bot token it is not made. One approved once runs.
func TestRestartV2OfUnapproved(t *testing.T) {
	restart := func(t *testing.T, env *approvals, p *model.Pipeline, as http.Header, failedOnly bool) (int, string) {
		t.Helper()
		status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/restart", p.ID), as, RestartRequest{FailedOnly: failedOnly})
		return status, string(body)
	}
	for name, ends := range map[string]string{"declined": "decline", "canceled while it waited": "cancel"} {
		for _, failedOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, failed only %t", name, failedOnly), func(t *testing.T) {
				env := newApprovals(t)
				p := env.held(t, 1, heldConfig)
				status, body := env.decide(t, p, ends)
				require.Equal(t, http.StatusOK, status, body)
				storetest.SetSettings(t, env.store, env.mine, model.ApprovalRequiredFor.Patch(model.RequireApprovalNone)) // not what counts: the first was held
				require.NoError(t, env.store.UpdateRepo(env.mine))

				bot := env.createBot(t, BotTokenRequest{Name: "bot", Scopes: []model.BotScope{model.BotScopeRestart}})
				status, body = restart(t, env, p, botAuth(bot.Token), failedOnly)
				assert.Equal(t, http.StatusForbidden, status, body)
				assert.Contains(t, body, "a bot token cannot restart a pipeline that nobody approved. It comes from a fork")
				count, err := env.store.GetPipelineCount()
				require.NoError(t, err)
				assert.EqualValues(t, 1, count)

				status, body = restart(t, env, p, userAuth(t, env.user), failedOnly)
				require.Equal(t, http.StatusCreated, status, body)
				anew := summaryOf(t, body)
				assert.Equal(t, "blocked", anew.Status)
				assert.Equal(t, "forks", anew.Approval.RequiredFor)
				assert.Empty(t, anew.Approval.By)
				require.Len(t, anew.Workflows, 1)
				assert.Equal(t, "blocked", anew.Workflows[0].Status)
				env.notStarted(t)

				status, body = env.decide(t, &model.Pipeline{ID: anew.ID}, "approve")
				require.Equal(t, http.StatusOK, status, body)
				assert.Equal(t, "pending", summaryOf(t, body).Status)
				env.scheduler.AssertNumberOfCalls(t, "StartPipeline", 1)
			})
		}
	}

	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)
	bot := env.createBot(t, BotTokenRequest{Name: "bot", Scopes: []model.BotScope{model.BotScopeRestart}})
	status, body := restart(t, env, p, userAuth(t, env.user), false)
	assert.Equal(t, http.StatusBadRequest, status, body)
	assert.Contains(t, body, "blocked")
	status, body = env.decide(t, p, "approve")
	require.Equal(t, http.StatusOK, status, body)
	status, body = env.decide(t, p, "cancel")
	require.Equal(t, http.StatusOK, status, body)
	status, body = restart(t, env, p, botAuth(bot.Token), false)
	require.Equal(t, http.StatusCreated, status, body)
	assert.Equal(t, "pending", summaryOf(t, body).Status)
	assert.Nil(t, summaryOf(t, body).Approval)
}

// What is approved is a commit: once another is the newest of the pull request, as
// the forge tells it at the press, the pipeline cannot be approved, whether that one
// made a pipeline or not.
func TestApproveV2OfTheHeadOnly(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)

	env.forge.head = "ffffffff4e5f60718293a4b5c6d7e8f901234567"
	status, body := env.decide(t, p, "approve")
	assert.Equal(t, http.StatusConflict, status, body)
	assert.Contains(t, body, "pull request #7 has a newer commit, fffffff: this pipeline is of 0a1b2c3")
	assert.Equal(t, 1, env.forge.asked)
	env.stays(t, p)

	env.forge.err = errors.New("connection refused")
	status, body = env.decide(t, p, "approve")
	assert.Equal(t, http.StatusServiceUnavailable, status, body)
	assert.Contains(t, body, `"retryable":true,"retry_after_s":10`)
	assert.NotContains(t, body, "refused")
	env.stays(t, p)

	env.forge.err = forge_types.ErrPullRequestNotFound
	status, body = env.decide(t, p, "approve")
	assert.Equal(t, http.StatusConflict, status, body)
	assert.Contains(t, body, "is not there any more")
	env.stays(t, p)

	asked := env.forge.asked
	status, body = env.decide(t, p, "decline")
	assert.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, asked, env.forge.asked, "a decline needs no forge")

	env.forge.head, env.forge.err = heldCommit, nil
	q := env.held(t, 2, heldConfig)
	status, body = env.decide(t, q, "approve")
	assert.Equal(t, http.StatusOK, status, body)
}

// So it is of every event of a pull request, and what is not known is not taken for
// the head: a pipeline whose pull request or commit is not known is declined only.
func TestApproveV2OfTheHeadOfEachEvent(t *testing.T) {
	for _, event := range []model.WebhookEvent{model.EventPull, model.EventPullClosed, model.EventPullMetadata, model.EventDeploy} {
		t.Run(string(event), func(t *testing.T) {
			env := newApprovals(t)
			storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{}))
			require.NoError(t, env.store.UpdateRepo(env.mine))
			config := strings.Replace(heldConfig, "[pull_request, push]", "["+string(event)+"]", 1)
			held := func(number int64, change func(p *model.Pipeline)) *model.Pipeline {
				p := env.held(t, number, config)
				p.Event = event
				change(p)
				require.NoError(t, env.store.UpdatePipeline(p))
				return p
			}
			refused := func(p *model.Pipeline, status int, why string) {
				t.Helper()
				got, body := env.decide(t, p, "approve")
				assert.Equal(t, status, got, body)
				assert.Contains(t, body, why)
				env.stays(t, p)
			}
			p := held(1, func(*model.Pipeline) {})

			env.forge.head = ""
			refused(p, http.StatusServiceUnavailable, "the forge did not tell the head of the pull request: try again")
			env.forge.err = forge_types.ErrPullHeadUntold
			refused(p, http.StatusConflict, "the forge does not tell the newest commit of a pull request")
			env.forge.err, env.forge.head = nil, "ffffffff4e5f60718293a4b5c6d7e8f901234567"
			refused(p, http.StatusConflict, "pull request #7 has a newer commit")

			env.forge.head = heldCommit
			asked := env.forge.asked
			refused(held(2, func(p *model.Pipeline) { p.PullRequest, p.Ref = "", "refs/heads/main" }), http.StatusConflict, "it can only be declined")
			refused(held(3, func(p *model.Pipeline) { p.Commit = "" }), http.StatusConflict, "it can only be declined")
			assert.Equal(t, asked, env.forge.asked)
			env.notStarted(t)

			// the ref of a merged one may be of the base
			ofBase := held(4, func(p *model.Pipeline) { p.PullRequest, p.Ref = "7", "refs/heads/main" })
			for _, q := range []*model.Pipeline{p, ofBase} {
				status, body := env.decide(t, q, "approve")
				assert.Equal(t, http.StatusOK, status, body)
			}
			assert.Equal(t, asked+2, env.forge.asked)
		})
	}
}

// A restart of an older commit has a newer number, and takes no place of the head: that
// can be approved, and the restart says why it cannot.
func TestApproveV2BesideARestart(t *testing.T) {
	env := newApprovals(t)
	old := env.held(t, 1, heldConfig)
	const oldCommit = "ffffffff4e5f60718293a4b5c6d7e8f901234567"
	old.Commit = oldCommit
	require.NoError(t, env.store.UpdatePipeline(old))
	status, body := env.decide(t, old, "decline")
	require.Equal(t, http.StatusOK, status, body)
	code, plan := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/restart-plan", old.ID), userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusConflict, code, string(plan))
	assert.Contains(t, string(plan), "nobody approved #1, so nothing of it ran")
	head := env.held(t, 2, heldConfig)
	status, body = env.decide(t, old, "restart")
	require.Equal(t, http.StatusCreated, status, body)
	restarted, err := env.store.GetPipelineNumber(env.mine, 3)
	require.NoError(t, err)
	require.Equal(t, model.StatusBlocked, restarted.Status)
	require.Equal(t, oldCommit, restarted.Commit)

	assert.Zero(t, env.summary(t, head).Approval.NewerPipeline)
	status, body = env.decide(t, restarted, "approve")
	assert.Equal(t, http.StatusConflict, status, body)
	assert.Contains(t, body, "only one of the newest commit can be approved")

	first, err := env.store.GetPipeline(old.ID)
	require.NoError(t, err)
	_, _, err = env.store.PullApply(env.mine, 7, 0, func(pull *model.Pull) bool {
		pull.State, pull.HeadSHA, pull.ForgeUpdatedAt = model.PullOpen, heldCommit, first.Created+1
		return true
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, heldCommit, env.summary(t, restarted).Approval.NewerCommit)

	status, body = env.decide(t, head, "approve")
	assert.Equal(t, http.StatusOK, status, body)
}

// The changes shown are those of the commit that will run, and the server tells of a
// newer one when it knows of it.
func TestApprovalV2Changes(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)
	repo, err := env.store.GetRepo(p.RepoID)
	require.NoError(t, err)
	assert.Equal(t, repo.ForgeURL+"/compare/main..."+heldCommit, env.summary(t, p).Approval.ChangesURL)
	assert.Empty(t, env.summary(t, p).Approval.NewerCommit, "no pull request is stored")

	told := func(updated int64) {
		_, _, err := env.store.PullApply(repo, 7, 0, func(pull *model.Pull) bool {
			pull.State, pull.HeadSHA, pull.ForgeUpdatedAt = model.PullOpen, "ffffffff", updated
			return true
		}, nil)
		require.NoError(t, err)
	}
	told(p.Created - 5)
	assert.Empty(t, env.summary(t, p).Approval.NewerCommit, "read before the pipeline was made")

	told(p.Created + 5)
	assert.Equal(t, "ffffffff", env.summary(t, p).Approval.NewerCommit)
	assert.Zero(t, env.forge.asked, "nothing is asked to show it")

	for _, event := range []model.WebhookEvent{model.EventPullClosed, model.EventPullMetadata, model.EventPull} {
		p.Event = event
		require.NoError(t, env.store.UpdatePipeline(p))
		assert.Equal(t, "ffffffff", env.summary(t, p).Approval.NewerCommit, event)
	}

	env.forge.head = heldCommit
	status, body := env.decide(t, p, "approve")
	require.Equal(t, http.StatusOK, status, body)
	assert.Empty(t, env.summary(t, p).Approval.NewerCommit, "it does not wait")
}

// One that cannot start after its approval ends, with the reason.
func TestApproveV2CannotStart(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig)
	scheduler := scheduler_mocks.NewMockScheduler(t)
	scheduler.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	scheduler.EXPECT().StartPipeline(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(errors.New("the queue is full")).Once()
	scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil).Maybe()
	server.Config.Services.Scheduler = scheduler // newApprovals puts back the one before

	status, body := env.decide(t, p, "approve")
	require.Equal(t, http.StatusOK, status, body)
	ended := summaryOf(t, body)
	assert.Equal(t, "error", ended.Status)
	assert.Contains(t, ended.Error, "the queue is full")
	assert.Equal(t, "me", ended.Approval.By)
	stored, err := env.store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusError, stored.Status)
	assert.Equal(t, "me", stored.Reviewer)
	tree, err := env.store.WorkflowGetTree(stored)
	require.NoError(t, err)
	for _, w := range tree {
		assert.Equal(t, model.StatusError, w.State)
	}
}

// A newer one that was canceled takes no place.
func TestApproveV2NewerCanceled(t *testing.T) {
	env := newApprovals(t)
	older, newer := env.held(t, 1, heldConfig), env.held(t, 2, heldConfig)
	status, body := env.decide(t, newer, "cancel")
	require.Equal(t, http.StatusOK, status, body)
	assert.Zero(t, env.summary(t, older).Approval.NewerPipeline)
	status, body = env.decide(t, older, "approve")
	assert.Equal(t, http.StatusOK, status, body)
	env.scheduler.AssertNumberOfCalls(t, "StartPipeline", 1)
}

// bert may push to the repo, and does not own it.
func (env *approvals) bert(t *testing.T) *model.User {
	t.Helper()
	bert := &model.User{Login: "bert", ForgeID: env.user.ForgeID, ForgeRemoteID: "77", Hash: "bert"}
	require.NoError(t, env.store.CreateUser(bert))
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: bert.ID, RepoID: env.mine.ID, Pull: true, Push: true, Synced: time.Now().Unix()}))
	return bert
}

// Whoever approves, the forge is asked as the owner of the repo, as for any pipeline
// of it, and all who look are told.
func TestApproveV2AsTheOwner(t *testing.T) {
	env := newApprovals(t)
	bert := env.bert(t)
	p, q := env.held(t, 1, heldConfig), env.held(t, 2, heldConfig)
	storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{}))
	require.NoError(t, env.store.UpdateRepo(env.mine))

	status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/approve", p.ID), userAuth(t, bert), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	assert.Equal(t, "bert", summaryOf(t, string(body)).Approval.By)
	require.NotNil(t, env.forge.as)
	assert.Equal(t, env.user.ID, env.forge.as.ID)
	env.forge.AssertCalled(t, "Netrc", mock.MatchedBy(func(u *model.User) bool { return u.ID == env.user.ID }), mock.Anything)
	env.forge.AssertNotCalled(t, "Netrc", mock.MatchedBy(func(u *model.User) bool { return u.ID == bert.ID }), mock.Anything)

	of := func(p *model.Pipeline, status model.StatusValue) any {
		return mock.MatchedBy(func(told *model.Pipeline) bool { return told.ID == p.ID && told.Status == status })
	}
	env.scheduler.AssertCalled(t, "PublishPipelineEvent", mock.Anything, mock.Anything, of(p, model.StatusPending))
	status, body = env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/decline", q.ID), userAuth(t, bert), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	env.scheduler.AssertCalled(t, "PublishPipelineEvent", mock.Anything, mock.Anything, of(q, model.StatusDeclined))
}

// Approved by another than the owner, it ends the older one that runs, as any newer one
// does, and the forge is asked as the owner there too.
func TestApproveV2EndsTheOlder(t *testing.T) {
	env := newApprovals(t)
	bert := env.bert(t)
	older := env.held(t, 1, heldConfig)
	status, body := env.decide(t, older, "approve")
	require.Equal(t, http.StatusOK, status, body)
	newer := env.held(t, 2, heldConfig)
	status, answer := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/approve", newer.ID), userAuth(t, bert), nil)
	require.Equal(t, http.StatusOK, status, string(answer))

	stored, err := env.store.GetPipeline(older.ID)
	require.NoError(t, err)
	require.NotNil(t, stored.CancelInfo)
	assert.EqualValues(t, 2, stored.CancelInfo.SupersededBy)
	assert.Empty(t, stored.CancelInfo.CanceledByUser)
	for _, call := range env.forge.Calls {
		for _, arg := range call.Arguments {
			if u, ok := arg.(*model.User); ok {
				assert.Equal(t, env.user.ID, u.ID, call.Method)
			}
		}
	}
}

// A push that waits is of no pull request: its commit is shown, no head is asked
// for, and approved its config says which crons there are.
func TestApproveV2Push(t *testing.T) {
	env := newApprovals(t)
	p := env.held(t, 1, heldConfig+"crons: {nightly: {schedule: '@daily'}}\n")
	repo, err := env.store.GetRepo(env.mine.ID)
	require.NoError(t, err)
	repo.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(repo))
	p.Event, p.FromFork, p.Ref, p.Refspec, p.PullRequest = model.EventPush, false, "refs/heads/main", "", ""
	p.Approval = &model.PipelineApproval{RequiredFor: model.RequireApprovalAllEvents, Level: model.SettingsRepo}
	require.NoError(t, env.store.UpdatePipeline(p))
	crons := func() []*model.Cron {
		list, err := env.store.CronList(repo, &model.ListOptionsWithAll{All: true})
		require.NoError(t, err)
		return list
	}
	assert.Equal(t, "/commit/"+heldCommit, env.summary(t, p).Approval.ChangesURL)
	assert.Empty(t, crons())

	owner := mock.MatchedBy(func(u *model.User) bool { return u.ID == env.user.ID })
	env.forge.EXPECT().BranchHead(mock.Anything, owner, mock.Anything, "main").Return(&model.Commit{SHA: heldCommit}, nil)
	status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/pipelines/%d/approve", p.ID), userAuth(t, env.bert(t)), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	assert.Zero(t, env.forge.asked)
	if assert.Len(t, crons(), 1) {
		assert.Equal(t, "woodpecker/nightly", crons()[0].Name)
	}
}

// The pipelines to approve of all the repos the user may push to, that waiting
// longest first, read at once.
func TestApprovalsV2(t *testing.T) {
	env := newApprovals(t)
	queries := datastore.CountQueries(t, env.store)
	list := func(query string) (l view.ApprovalList) {
		status, body := env.call(t, http.MethodGet, "/api/v2/approvals"+query, userAuth(t, env.user), nil)
		require.Equal(t, http.StatusOK, status, string(body))
		require.NoError(t, json.Unmarshal(body, &l), string(body))
		return l
	}
	numbers := func(l view.ApprovalList) (of []string) {
		for _, p := range l.Items {
			of = append(of, fmt.Sprintf("%s#%d", p.Repo, p.Number))
		}
		return of
	}
	assert.Equal(t, view.ApprovalList{Items: []view.PipelineView{}, Asking: []string{}, EventID: list("").EventID}, list(""))

	older := env.held(t, 1, heldConfig)
	newer := env.held(t, 2, heldConfig)
	told := list("")
	assert.Equal(t, []string{"me/mine#2"}, numbers(told), "the newer took the place of the older")
	assert.Equal(t, 1, told.Total)
	assert.Equal(t, "forks", told.Items[0].Approval.RequiredFor)
	assert.NotEmpty(t, told.Items[0].CreatedAt)
	storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{}))
	assert.Equal(t, []string{"me/mine#1", "me/mine#2"}, numbers(list("")))

	// one repo more costs no read more
	hold := func(repo *model.Repo, number int64) {
		require.NoError(t, env.store.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Number: number, Event: model.EventPush, Status: model.StatusBlocked, Approval: older.Approval}))
	}
	queries.Take()
	list("")
	one := len(queries.Take())
	for i := range 5 {
		repo := &model.Repo{
			UserID: env.user.ID, ForgeID: env.mine.ForgeID, OrgID: env.mine.OrgID, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint("more", i)),
			Owner: "me", Name: fmt.Sprint("more", i), FullName: fmt.Sprint("me/more", i), IsActive: true, ForgeVisibility: model.VisibilityPrivate,
		}
		require.NoError(t, env.store.CreateRepo(repo))
		env.pushTo(t, repo)
		hold(repo, 1)
	}
	queries.Take()
	assert.Len(t, list("").Items, 7)
	assert.Len(t, queries.Take(), one)
	assert.Equal(t, []string{"me/more0#1"}, numbers(list("?repo=me/more0")))

	// nothing of a repo they may only read, nor of one they may not see
	env.perm(t, env.open, true)
	hold(env.open, 7)
	hold(env.theirs, 7)
	assert.Len(t, list("").Items, 7)
	open := list("?repo=" + env.open.FullName)
	assert.Empty(t, open.Items)
	assert.Empty(t, open.Asking)
	status, body := env.call(t, http.MethodGet, "/api/v2/approvals?repo="+env.theirs.FullName, userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusNotFound, status, string(body))

	// of one decided nothing is left
	for _, p := range []*model.Pipeline{older, newer} {
		status, body := env.decide(t, p, "decline")
		require.Equal(t, http.StatusOK, status, body)
	}
	assert.Empty(t, list("?repo=me/mine").Items)

	bot := env.createBot(t, BotTokenRequest{Name: "bot", Scopes: []model.BotScope{model.BotScopeRestart}})
	status, _ = env.call(t, http.MethodGet, "/api/v2/approvals", botAuth(bot.Token), nil)
	assert.Equal(t, http.StatusForbidden, status)
	status, _ = env.call(t, http.MethodGet, "/api/v2/approvals", nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}

// Where the server does not know now whether the user may push, it says so, asks the
// forge, and knows then.
func TestApprovalsV2Asking(t *testing.T) {
	env := newApprovals(t)
	list := func() (l view.ApprovalList) {
		status, body := env.call(t, http.MethodGet, "/api/v2/approvals?repo=me/mine", userAuth(t, env.user), nil)
		require.Equal(t, http.StatusOK, status, string(body))
		require.NoError(t, json.Unmarshal(body, &l), string(body))
		return l
	}
	old := time.Now().Add(-2 * perm.SyncInterval).Unix()
	require.NoError(t, env.store.PermPrune(env.user.ID, nil, 1<<40))
	require.NoError(t, env.store.UpdateUserCols(&model.User{ID: env.user.ID}, "perms_synced"))
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Synced: old}))
	repo := *env.mine
	repo.Perm = &model.Perm{Pull: true, Push: true}
	env.forge.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(&repo, nil)

	env.held(t, 1, heldConfig)
	told := list()
	assert.Empty(t, told.Items)
	assert.Equal(t, []string{"me/mine"}, told.Asking)
	env.renewals.Wait()
	told = list()
	assert.Len(t, told.Items, 1)
	assert.Empty(t, told.Asking)
}

// told are the pipelines the user is to approve, and how many reads they took.
func (env *approvals) told(t *testing.T, queries *datastore.QueryCounter) (l view.ApprovalList, reads int) {
	t.Helper()
	queries.Take()
	status, body := env.call(t, http.MethodGet, "/api/v2/approvals", userAuth(t, env.user), nil)
	require.Equal(t, http.StatusOK, status, string(body))
	require.NoError(t, json.Unmarshal(body, &l), string(body))
	return l, len(queries.Take())
}

// headIs has the server know the newest commit of the pull request, since at.
func (env *approvals) headIs(t *testing.T, commit string, at int64) {
	t.Helper()
	_, _, err := env.store.PullApply(env.mine, 7, 0, func(pull *model.Pull) bool {
		pull.State, pull.HeadSHA, pull.ForgeUpdatedAt = model.PullOpen, commit, at
		return true
	}, nil)
	require.NoError(t, err)
}

// laterMade is a store whose pipeline with the number was made so many seconds later.
type laterMade struct {
	store.Store
	number, by int64
}

func (s laterMade) PipelinesActive(repoIDs ...int64) ([]*model.Pipeline, error) {
	active, err := s.Store.PipelinesActive(repoIDs...)
	for _, p := range active {
		if p.Number == s.number {
			p.Created += s.by
		}
	}
	return active, err
}

// Only what can be approved is listed: once there is a newer commit no pipeline of an
// older one is, also when that of the newer was declined, or it made none.
func TestApprovalsV2OfTheHeadOnly(t *testing.T) {
	commits := []string{"aaaaaaaa4e5f60718293a4b5c6d7e8f901234567", "bbbbbbbb4e5f60718293a4b5c6d7e8f901234567", heldCommit}
	env := newApprovals(t)
	queries := datastore.CountQueries(t, env.store)
	var made []*model.Pipeline
	for i, commit := range commits {
		p := env.held(t, int64(i+1), heldConfig)
		p.Commit = commit
		require.NoError(t, env.store.UpdatePipeline(p))
		made = append(made, p)
	}
	env.headIs(t, commits[2], made[2].Created+1)
	list, _ := env.told(t, queries)
	require.Len(t, list.Items, 1)
	assert.EqualValues(t, 3, list.Items[0].Number)

	status, body := env.decide(t, made[2], "decline")
	require.Equal(t, http.StatusOK, status, body)
	list, _ = env.told(t, queries)
	assert.Empty(t, list.Items, "the older ones are of older commits")
	assert.Zero(t, list.Total)

	// a restart of an older commit is as old as that, whenever it was made
	restarted := env.held(t, 4, heldConfig)
	restarted.Commit, restarted.FirstNumber = commits[0], 1
	require.NoError(t, env.store.UpdatePipeline(restarted))
	env.wrap = func(s store.Store) store.Store { return laterMade{s, 4, 100} }
	restarted.Created += 100
	list, _ = env.told(t, queries)
	assert.Empty(t, list.Items)

	// the newest of its pull request, until a commit comes that makes no pipeline
	env.headIs(t, commits[0], restarted.Created+1)
	list, _ = env.told(t, queries)
	require.Len(t, list.Items, 1)
	assert.EqualValues(t, 4, list.Items[0].Number)
	env.headIs(t, "cccccccc4e5f60718293a4b5c6d7e8f901234567", restarted.Created+2)
	list, _ = env.told(t, queries)
	assert.Empty(t, list.Items)
	assert.Zero(t, list.Total)

	// nor is the user's right to approve them asked for
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Synced: 1}))
	list, _ = env.told(t, queries)
	assert.Empty(t, list.Asking)
}

// However many repos the user has, all that waits is listed, by as many reads.
func TestApprovalsV2OfManyRepos(t *testing.T) {
	const repos = 1000
	env := newApprovals(t)
	queries := datastore.CountQueries(t, env.store)
	oldest := env.held(t, 1, heldConfig)
	list, one := env.told(t, queries)
	require.Len(t, list.Items, 1)
	for i := range repos {
		name := fmt.Sprint("many", i)
		repo := &model.Repo{
			UserID: env.user.ID, ForgeID: env.mine.ForgeID, OrgID: env.mine.OrgID, ForgeRemoteID: model.ForgeRemoteID(name),
			Owner: "me", Name: name, FullName: "me/" + name, IsActive: true, ForgeVisibility: model.VisibilityPrivate,
		}
		require.NoError(t, env.store.CreateRepo(repo))
		env.pushTo(t, repo)
		p := *oldest
		p.ID, p.RepoID, p.Created, p.Ref = 0, repo.ID, 0, fmt.Sprintf("refs/pull/%d/head", i+1)
		require.NoError(t, env.store.CreatePipeline(&p))
	}
	list, many := env.told(t, queries)
	assert.Equal(t, repos+1, list.Total)
	assert.Len(t, list.Items, 100)
	assert.Equal(t, "me/mine", list.Items[0].Repo, "the longest first, of the repo whose last pipeline is the oldest")
	other := list
	other.EventID++
	assert.Equal(t, list.ETag(), other.ETag(), "an event of something else changes nothing of it")
	other.Total++
	assert.NotEqual(t, list.ETag(), other.ETag())
	assert.LessOrEqual(t, many-one, 4, "the rights and the pull requests of some hundred repos are one read")
}

// Of the repos of others that have pipelines that wait nothing is told, not that there
// are any, and nothing of one that is not active.
func TestApprovalsV2OfTheirReposOnly(t *testing.T) {
	env := newApprovals(t)
	queries := datastore.CountQueries(t, env.store)
	p := env.held(t, 1, heldConfig)
	for _, repo := range []*model.Repo{env.theirs, env.open} {
		held := *p
		held.ID, held.RepoID = 0, repo.ID
		require.NoError(t, env.store.CreatePipeline(&held))
	}
	only := func(numbers int) {
		t.Helper()
		list, _ := env.told(t, queries)
		assert.Len(t, list.Items, numbers)
		assert.Empty(t, list.Asking)
	}
	only(1)
	// a right that is to be asked for again, and was none to read
	require.NoError(t, env.store.PermPrune(env.user.ID, nil, 1<<40))
	require.NoError(t, env.store.UpdateUserCols(&model.User{ID: env.user.ID}, "perms_synced"))
	env.pushTo(t, env.mine)
	old := time.Now().Add(-2 * perm.SyncInterval).Unix()
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.theirs.ID, Synced: old}))
	only(1)

	env.mine.IsActive = false
	require.NoError(t, env.store.UpdateRepo(env.mine))
	only(0)
}

// TestApproveUnsettledV2: a pipeline of a repo a person is to settle first is not approved,
// and tells why; it can be declined and canceled.
func TestApproveUnsettledV2(t *testing.T) {
	env := newApprovals(t)
	p, other := env.held(t, 1, heldConfig), env.held(t, 2, heldConfig)
	unsettled := model.ForgeCheck{State: model.ForgeUnsettled, Reason: "settle it"}
	require.NoError(t, env.store.RepoForgeChecked(env.mine.ID, unsettled, nil))
	for _, held := range []*model.Pipeline{p, other} {
		status, body := env.decide(t, held, "approve")
		assert.Equal(t, http.StatusConflict, status, body)
		assert.Contains(t, body, "settle it")
		env.stays(t, held)
	}
	env.notStarted(t)
	assert.Zero(t, env.forge.asked)
	status, body := env.decide(t, p, "decline")
	assert.Equal(t, http.StatusOK, status, body)
	status, body = env.decide(t, other, "cancel")
	assert.Equal(t, http.StatusOK, status, body)
}
