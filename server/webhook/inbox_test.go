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

package webhook

import (
	"context"
	"errors"
	"net/http"
	"strconv"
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
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// clock is a clock a test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type fixture struct {
	store store.Store
	repo  *model.Repo
	user  *model.User
	forge *forge_mocks.MockForge
	clock *clock
	inbox *Inbox
}

// newFixture is an inbox on a store with an active repo of a mock forge.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	s := datastore.NewTestStore(t)
	// made by an admin: its ID on the forge is not known
	user := &model.User{ForgeID: 1, ForgeRemoteID: "0", Login: "owner", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "10", Owner: "owner", Name: "repo", FullName: "owner/repo", OrgID: user.OrgID,
		IsActive: true, UserID: user.ID, WebhookSecret: "secret",
	}
	require.NoError(t, s.CreateRepo(repo))

	f := forge_mocks.NewMockForge(t)
	m := manager_mocks.NewMockManager(t)
	m.On("ForgeFromRepo", mock.Anything).Return(f, nil).Maybe()
	orig := server.Config.Services.Manager
	server.Config.Services.Manager = m
	t.Cleanup(func() { server.Config.Services.Manager = orig })

	// the real time: the store sets the creation of pipelines from it
	c := &clock{now: time.Now().Truncate(time.Second)}
	return &fixture{
		store: s, repo: repo, user: user, forge: f, clock: c,
		inbox: New(s, pipeline.WorkflowEnd{Store: s}, Options{Now: c.Now}),
	}
}

// receive keeps a webhook of the repo with the delivery ID.
func (fx *fixture) receive(t *testing.T, guid string) *model.WebhookDelivery {
	t.Helper()
	header := http.Header{}
	header.Set("X-GitHub-Delivery", guid)
	header.Set("X-GitHub-Event", "push")
	created, err := fx.inbox.Receive(fx.repo, header, []byte(`{"n":1}`))
	require.NoError(t, err)
	require.True(t, created)
	return fx.delivery(t, guid)
}

func (fx *fixture) delivery(t *testing.T, guid string) *model.WebhookDelivery {
	t.Helper()
	for _, d := range fx.deliveries(t) {
		if d.GUID == guid {
			return d
		}
	}
	t.Fatalf("delivery %s not kept", guid)
	return nil
}

// deliveries are all the deliveries kept, by ID.
func (fx *fixture) deliveries(t *testing.T) []*model.WebhookDelivery {
	t.Helper()
	var all []*model.WebhookDelivery
	for id := int64(1); ; id++ {
		d, err := fx.store.WebhookDeliveryGet(id)
		if errors.Is(err, store_types.ErrRecordNotExist) {
			return all
		}
		require.NoError(t, err)
		all = append(all, d)
	}
}

// run dispatches the deliveries due and waits for them.
func (fx *fixture) run(t *testing.T) {
	t.Helper()
	fx.inbox.dispatch(t.Context(), t.Context())
	fx.inbox.wg.Wait()
}

// skipped is a pipeline its commit message skips: Create filters it before
// any forge call.
func skipped() *model.Pipeline {
	return &model.Pipeline{Event: model.EventPush, Branch: "main", Message: "[CI SKIP] docs"}
}

func TestReceiveKeepsTheRequest(t *testing.T) {
	fx := newFixture(t)
	header := http.Header{}
	header.Set("X-Gitea-Delivery", "g-1")
	header.Set("X-Gitea-Event", "push")
	header.Set("Authorization", "Bearer token")
	created, err := fx.inbox.Receive(fx.repo, header, []byte(`{"ref":"main"}`))
	require.NoError(t, err)
	assert.True(t, created)

	d := fx.delivery(t, "g-1")
	assert.Equal(t, "push", d.Event)
	assert.Equal(t, model.DeliveryPending, d.State)
	assert.Equal(t, fx.clock.Now().Unix(), d.NextTry)
	assert.NotContains(t, d.Header, "Authorization")
	body, err := gunzipped(d.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ref":"main"}`, string(body))

	// a forge that gives no delivery ID: kept every time
	for range 2 {
		created, err := fx.inbox.Receive(fx.repo, http.Header{}, []byte(`{}`))
		require.NoError(t, err)
		assert.True(t, created)
	}
	assert.Len(t, fx.deliveries(t), 3)

	_, err = fx.inbox.Receive(fx.repo, http.Header{}, make([]byte, MaxBodyBytes+1))
	assert.ErrorIs(t, err, ErrTooLarge)
}

func TestProcessRetriesUntilTheForgeParses(t *testing.T) {
	fx := newFixture(t)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(nil, nil, errors.New("forge unavailable")).Once()
	fx.receive(t, "g-1")

	fx.run(t)
	d := fx.delivery(t, "g-1")
	assert.Equal(t, model.DeliveryPending, d.State)
	assert.Equal(t, 1, d.Attempts)
	assert.Equal(t, fx.clock.Now().Add(firstRetryDelay).Unix(), d.NextTry)
	assert.Contains(t, d.Error, "forge unavailable")

	// not due yet
	fx.run(t)
	assert.Equal(t, 1, fx.delivery(t, "g-1").Attempts)

	fx.clock.Add(firstRetryDelay)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *http.Request) (*model.Repo, *model.Pipeline, error) {
		assert.Equal(t, "push", r.Header.Get("X-GitHub-Event"), "the request as kept")
		return fx.repo, skipped(), nil
	}).Once()
	fx.run(t)
	d = fx.delivery(t, "g-1")
	assert.Equal(t, model.DeliveryIgnored, d.State, "a skipped commit runs nothing")
	assert.Equal(t, 2, d.Attempts)
}

func TestProcessGivesUp(t *testing.T) {
	fx := newFixture(t)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(nil, nil, errors.New("forge unavailable"))
	fx.receive(t, "g-1")
	for range 30 {
		fx.run(t)
		fx.clock.Add(maxRetryDelay)
	}
	d := fx.delivery(t, "g-1")
	assert.Equal(t, model.DeliveryFailed, d.State)
	assert.Less(t, d.Attempts, 5, "a webhook that does not parse is given up after 10 minutes")
	assert.Greater(t, d.Attempts, 1)
}

// A failure after the forge parsed it is tried for an hour.
func TestProcessGivesUpAfterAnHour(t *testing.T) {
	fx := newFixture(t)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(fx.repo, skipped(), nil)
	fx.receive(t, "g-1")
	// the owner gone: a failure before the pipeline is stored
	fx.repo.UserID = 999
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	for range 30 {
		fx.run(t)
		fx.clock.Add(maxRetryDelay)
	}
	d := fx.delivery(t, "g-1")
	assert.Equal(t, model.DeliveryFailed, d.State)
	assert.Less(t, d.Attempts, 30)
	assert.Greater(t, d.Attempts, 10, "tried for an hour")
}

func TestProcessSettles(t *testing.T) {
	fx := newFixture(t)
	other := &model.Repo{ForgeRemoteID: "other", FullName: "owner/other"}
	pull := &model.Pipeline{Event: model.EventPull, Branch: "main"}
	cases := []struct {
		name  string
		repo  *model.Repo
		p     *model.Pipeline
		err   error
		state model.WebhookDeliveryState
	}{
		{name: "ignored event", err: &types.ErrIgnoreEvent{Event: "star"}, state: model.DeliveryIgnored},
		{name: "no pipeline", repo: fx.repo, state: model.DeliveryIgnored},
		{name: "no repo", p: skipped(), state: model.DeliveryFailed},
		{name: "another repo", repo: other, p: skipped(), state: model.DeliveryFailed},
		{name: "skipped", repo: fx.repo, p: skipped(), state: model.DeliveryIgnored},
		{name: "pulls disabled", repo: fx.repo, p: pull, state: model.DeliveryIgnored},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storetest.SetSettings(t, fx.store, fx.repo, model.AcceptPulls.Patch(tc.p != pull))
			fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(tc.repo, tc.p, tc.err).Once()
			fx.receive(t, tc.name)
			fx.run(t)
			d := fx.delivery(t, tc.name)
			assert.Equal(t, tc.state, d.State, d.Error)
			assert.Equal(t, 1, d.Attempts)
		})
	}
}

// TestProcessTellsPullChanges: a webhook of a pull request of the repo
// tells that its open pull requests may have changed, whatever comes of it;
// a push, or a webhook of another repo, does not.
func TestProcessTellsPullChanges(t *testing.T) {
	fx := newFixture(t)
	told := new(toldPulls)
	fx.inbox.pulls = told
	other := &model.Repo{ForgeRemoteID: "other", FullName: "owner/other"}
	closed := &model.Pipeline{Event: model.EventPullClosed, Branch: "main", Ref: "refs/pull/412/head", PullUpdatedAt: 70}
	storetest.SetSettings(t, fx.store, fx.repo, model.AcceptPulls.Patch(false))
	for _, tc := range []struct {
		guid string
		repo *model.Repo
		p    *model.Pipeline
	}{
		{"push", fx.repo, skipped()},
		{"another repo", other, closed},
		{"closed", fx.repo, closed},
	} {
		fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(tc.repo, tc.p, nil).Once()
		fx.receive(t, tc.guid)
		fx.run(t)
	}
	assert.Equal(t, []model.PullAsk{{RepoID: fx.repo.ID, Number: 412, Closed: true, UpdatedAt: 70}}, told.asks, "the closed pull request only, though pull requests are disabled")
}

// toldPulls keeps what webhooks tell of the pull requests.
type toldPulls struct {
	asks   []model.PullAsk
	hooks  []*types.PullRequestHook
	pushes []string
}

func (p *toldPulls) Changed(ask model.PullAsk) { p.asks = append(p.asks, ask) }

func (p *toldPulls) Hooked(_ *model.Repo, hook *types.PullRequestHook) {
	p.hooks = append(p.hooks, hook)
}

func (p *toldPulls) BasePushed(_ *model.Repo, branch string) { p.pushes = append(p.pushes, branch) }

// hookerForge is a forge whose webhooks tell what changed of a pull request.
type hookerForge struct {
	*forge_mocks.MockForge
	*forge_mocks.MockPullRequestHooker
}

// TestProcessPullHook: what a webhook tells of a pull request is taken before
// anything else comes of it, also of one that makes no pipeline; one that
// cannot be told is asked for, and its pipeline made still.
func TestProcessPullHook(t *testing.T) {
	fx := newFixture(t)
	told := new(toldPulls)
	fx.inbox.pulls = told
	hooker := forge_mocks.NewMockPullRequestHooker(t)
	m := manager_mocks.NewMockManager(t)
	m.On("ForgeFromRepo", mock.Anything).Return(hookerForge{fx.forge, hooker}, nil)
	server.Config.Services.Manager = m // the fixture puts back the one before
	storetest.SetSettings(t, fx.store, fx.repo, model.AcceptPulls.Patch(false))
	changed := &types.PullRequestHook{Number: 412, Pull: &types.PullRequest{State: model.PullOpen}}
	of := &model.Pipeline{Event: model.EventPullClosed, Branch: "main", Ref: "refs/pull/412/head", PullUpdatedAt: 70}

	hooker.EXPECT().PullRequestHook(mock.Anything).Return(changed, nil).Once()
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(nil, nil, &types.ErrIgnoreEvent{Event: "pull_request", Reason: "labeled"}).Once()
	fx.receive(t, "labeled")
	fx.run(t)
	assert.Equal(t, []*types.PullRequestHook{changed}, told.hooks)

	hooker.EXPECT().PullRequestHook(mock.Anything).Return(changed, nil).Once()
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(fx.repo, of, nil).Once()
	fx.receive(t, "closed")
	fx.run(t)
	assert.Len(t, told.hooks, 2)
	assert.Empty(t, told.asks, "told already")

	hooker.EXPECT().PullRequestHook(mock.Anything).Return(nil, errors.New("not JSON")).Once()
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(fx.repo, of, nil).Once()
	fx.receive(t, "failed")
	fx.run(t)
	assert.Len(t, told.hooks, 2)
	assert.Len(t, told.asks, 1)

	hooker.EXPECT().PullRequestHook(mock.Anything).Return(nil, nil).Once()
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(fx.repo, skipped(), nil).Once()
	fx.receive(t, "push")
	fx.run(t)
	assert.Equal(t, []string{skipped().Branch}, told.pushes)
}

type deletedForge struct {
	*forge_mocks.MockForge
	*forge_mocks.MockBranchDeletedHooker
}

// TestProcessBranchDeleted: which secrets the config of a branch asks for is forgotten
// with it, though the webhook makes no pipeline.
func TestProcessBranchDeleted(t *testing.T) {
	fx := newFixture(t)
	hooker := forge_mocks.NewMockBranchDeletedHooker(t)
	m := manager_mocks.NewMockManager(t)
	m.On("ForgeFromRepo", mock.Anything).Return(deletedForge{fx.forge, hooker}, nil)
	server.Config.Services.Manager = m // the fixture puts back the one before
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(nil, nil, nil)
	now := fx.clock.Now().Unix()
	for branch, created := range map[string]int64{"gone": now - 1, "stays": now - 1, "again": now + 1} {
		require.NoError(t, fx.store.SecretAsksPut(fx.repo, &model.SecretAsks{Branch: branch, PipelineID: 1, Created: created}))
	}
	for _, tt := range []struct {
		of     model.ForgeRemoteID
		branch string
	}{{"10", "gone"}, {"10", "again"}, {"other", "stays"}, {"", ""}} {
		hooker.EXPECT().BranchDeletedHook(mock.Anything).Return(tt.of, tt.branch, nil).Once()
		fx.receive(t, "d-"+tt.branch)
		fx.run(t)
	}
	asks, err := fx.store.SecretAsks(fx.repo)
	require.NoError(t, err)
	var kept []string
	for _, a := range asks {
		kept = append(kept, a.Branch)
	}
	assert.ElementsMatch(t, []string{"stays", "again"}, kept)
}

func TestProcessInactiveRepo(t *testing.T) {
	fx := newFixture(t)
	fx.receive(t, "g-1")
	fx.repo.IsActive = false
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	fx.run(t)
	assert.Equal(t, model.DeliveryIgnored, fx.delivery(t, "g-1").State, "the forge not asked")
}

// TestProcessChangedMeanwhile: what becomes of the repo while its webhook is read stays,
// and one that was turned off makes no pipeline.
func TestProcessChangedMeanwhile(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*testing.T, *fixture, *model.Repo)
		why    string
	}{
		"turned off": {func(t *testing.T, fx *fixture, repo *model.Repo) {
			repo.IsActive, repo.UserID = false, 0
			require.NoError(t, fx.store.UpdateRepo(repo))
		}, "the repo is not active"},
		"deleted": {func(t *testing.T, fx *fixture, repo *model.Repo) { require.NoError(t, fx.store.DeleteRepo(repo)) }, "the repo was deleted"},
		"of another now": {func(t *testing.T, fx *fixture, repo *model.Repo) {
			repo.ForgeRemoteID, repo.Branch = "11", "trunk"
			require.NoError(t, fx.store.UpdateRepo(repo))
		}, "the webhook is of another repo than owner/repo, its token's"},
		"connected again": {func(t *testing.T, fx *fixture, repo *model.Repo) {
			repo.WebhookSecret = "newer"
			require.NoError(t, fx.store.UpdateRepo(repo))
		}, pipeline.ErrFiltered.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			d := fx.receive(t, "g")
			hooked := *fx.repo
			hooked.Branch = "trunk"
			var changed model.Repo
			fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *http.Request) (*model.Repo, *model.Pipeline, error) {
				repo, err := fx.store.GetRepo(fx.repo.ID)
				require.NoError(t, err)
				test.change(t, fx, repo)
				changed = *repo
				return &hooked, skipped(), nil
			}).Once()
			if name == "connected again" {
				fx.forge.EXPECT().Repo(mock.Anything, mock.Anything, fx.repo.ForgeRemoteID, "owner", "repo").Return(&hooked, nil).Once()
			}
			res := fx.inbox.process(t.Context(), d)
			assert.EqualError(t, res.err, test.why)
			assert.False(t, res.retry)
			assert.Zero(t, res.pipeline)
			is, err := fx.store.GetRepo(fx.repo.ID)
			if name == "deleted" {
				require.ErrorIs(t, err, store_types.ErrRecordNotExist)
				return
			}
			require.NoError(t, err)
			if name == "connected again" {
				changed.Branch = "trunk"
			}
			assert.Equal(t, []any{changed.IsActive, changed.UserID, changed.WebhookSecret, changed.Branch}, []any{is.IsActive, is.UserID, is.WebhookSecret, is.Branch})
		})
	}
}

// A server that stopped after it stored the pipeline of a delivery: the
// next does not make another, the one left half made ends in error.
func TestProcessAfterAStop(t *testing.T) {
	fx := newFixture(t)
	told := &endedJobs{}
	fx.inbox.end.Jobs = told
	half := &model.Pipeline{RepoID: fx.repo.ID, Status: model.StatusCreated, Event: model.EventPush}
	require.NoError(t, fx.store.CreatePipeline(half))
	require.NoError(t, fx.store.WorkflowsCreate([]*model.Workflow{{PipelineID: half.ID, PID: 1, Name: "build", State: model.StatusPending}}))
	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil)
	sched.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
	orig := server.Config.Services.Scheduler
	server.Config.Services.Scheduler, fx.inbox.end.Publisher = sched, sched
	defer func() { server.Config.Services.Scheduler = orig }()
	d := fx.receive(t, "g-1")

	// claimed by the server that stopped, its claim expired
	claimed, err := fx.store.WebhookDeliveryClaim(d, fx.clock.Now().Add(claimFor).Unix(), fx.clock.Now().Unix())
	require.NoError(t, err)
	require.True(t, claimed)
	d.PipelineID = half.ID
	held, err := fx.store.WebhookDeliveryUpdate(d)
	require.NoError(t, err)
	require.True(t, held)
	fx.run(t)
	assert.Equal(t, model.DeliveryProcessing, fx.delivery(t, "g-1").State, "claimed until it expires")

	fx.clock.Add(claimFor)
	fx.run(t)
	d = fx.delivery(t, "g-1")
	assert.Equal(t, model.DeliveryDone, d.State)
	assert.Equal(t, half.ID, d.PipelineID)
	assert.Equal(t, 2, d.Attempts)
	p, err := fx.store.GetPipeline(half.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusError, p.Status)
	assert.Equal(t, []int64{half.ID}, told.pipelines, "its jobs are queued")
	workflows, err := fx.store.WorkflowGetTree(p)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	assert.Equal(t, model.StatusError, workflows[0].State, "a restart of the failed ones runs it")
}

// brokenConfigs cannot store a config.
type brokenConfigs struct{ store.Store }

func (brokenConfigs) ConfigPersist(*model.Config) (*model.Config, error) {
	return nil, errors.New("no room")
}

// A pipeline whose creation failed ends in error, though its tasks were stored: they
// are deleted.
func TestProcessCreateFails(t *testing.T) {
	fx := newFixture(t)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(fx.repo, &model.Pipeline{Event: model.EventPush, Branch: "main", Ref: "refs/heads/main"}, nil)
	configs := config_service_mocks.NewMockService(t)
	configs.EXPECT().Fetch(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ forge.Forge, _ *model.User, _ *model.Repo, _ string, p *model.Pipeline, _ []*types.FileMeta, _ bool) ([]*types.FileMeta, error) {
			w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "build", State: model.StatusPending}
			require.NoError(t, fx.store.WorkflowsCreate([]*model.Workflow{w}))
			require.NoError(t, fx.store.TaskInsert(&model.Task{ID: strconv.FormatInt(w.ID, 10), PipelineID: p.ID}))
			return []*types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte("steps: []")}}, nil
		},
	)
	manager, ok := server.Config.Services.Manager.(*manager_mocks.MockManager)
	require.True(t, ok)
	manager.EXPECT().ConfigServiceOf(mock.Anything).Return(configs)
	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil)
	sched.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil)
	orig := server.Config.Services.Scheduler
	server.Config.Services.Scheduler, fx.inbox.end.Publisher = sched, sched
	defer func() { server.Config.Services.Scheduler = orig }()
	fx.inbox.store = brokenConfigs{fx.store}

	fx.receive(t, "g-1")
	fx.run(t)
	d := fx.delivery(t, "g-1")
	assert.Equal(t, model.DeliveryFailed, d.State)
	p, err := fx.store.GetPipeline(d.PipelineID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusError, p.Status)
	workflows, err := fx.store.WorkflowGetTree(p)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	assert.Equal(t, model.StatusError, workflows[0].State)
	tasks, err := fx.store.TaskList()
	require.NoError(t, err)
	assert.Empty(t, tasks)
}

// endedJobs are the pipelines told to have ended.
type endedJobs struct{ pipelines []int64 }

func (j *endedJobs) Ended(pipelineID int64) error {
	j.pipelines = append(j.pipelines, pipelineID)
	return nil
}

func (*endedJobs) WorkflowEnded(int64, int64) error { return nil }

// One delivery of a repo at a time, in order; other repos meanwhile.
func TestDispatchOnePerRepo(t *testing.T) {
	fx := newFixture(t)
	second := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "20", Owner: "owner", Name: "second", FullName: "owner/second",
		IsActive: true, UserID: fx.user.ID, WebhookSecret: "secret",
	}
	require.NoError(t, fx.store.CreateRepo(second))

	release := make(chan struct{})
	var mu sync.Mutex
	var order []string
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *http.Request) (*model.Repo, *model.Pipeline, error) {
		mu.Lock()
		order = append(order, r.Header.Get("X-GitHub-Delivery"))
		mu.Unlock()
		<-release
		return nil, nil, &types.ErrIgnoreEvent{}
	})
	fx.receive(t, "a-1")
	fx.receive(t, "a-2")
	repo := fx.repo
	fx.repo = second
	fx.receive(t, "b-1")
	fx.repo = repo

	fx.inbox.dispatch(t.Context(), t.Context())
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(order) == 2
	}, 5*time.Second, 10*time.Millisecond)
	mu.Lock()
	assert.ElementsMatch(t, []string{"a-1", "b-1"}, order, "a-2 waits for a-1")
	mu.Unlock()
	assert.Equal(t, model.DeliveryPending, fx.delivery(t, "a-2").State)
	close(release)
	fx.inbox.wg.Wait()
	fx.run(t)
	mu.Lock()
	require.Len(t, order, 3)
	assert.Equal(t, "a-2", order[2], "after a-1")
	mu.Unlock()
	for _, guid := range []string{"a-1", "a-2", "b-1"} {
		assert.Equal(t, model.DeliveryIgnored, fx.delivery(t, guid).State)
	}
}

func TestRunStopsAfterWhatItProcesses(t *testing.T) {
	fx := newFixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *http.Request) (*model.Repo, *model.Pipeline, error) {
		close(started)
		<-release
		assert.NoError(t, ctx.Err(), "not stopped with the server")
		return nil, nil, &types.ErrIgnoreEvent{}
	}).Once()
	fx.receive(t, "g-1")

	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		fx.inbox.Run(ctx)
		close(done)
	}()
	<-started
	cancel(nil)
	select {
	case <-done:
		t.Fatal("Run returned before the delivery it processes")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-done
	assert.Equal(t, model.DeliveryIgnored, fx.delivery(t, "g-1").State)
}

func TestPurge(t *testing.T) {
	fx := newFixture(t)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(nil, nil, &types.ErrIgnoreEvent{}).Once()
	fx.receive(t, "g-1")
	fx.run(t)
	fx.receive(t, "g-2") // pending: kept

	fx.clock.Add(keepSettled + time.Second)
	fx.inbox.purge()
	known, err := fx.store.WebhookDeliveriesKnown(fx.repo.ForgeID, fx.repo.ID, []string{"g-1", "g-2"})
	require.NoError(t, err)
	assert.Equal(t, []string{"g-2"}, known)
}

func TestRetryDelay(t *testing.T) {
	assert.Equal(t, firstRetryDelay, retryDelay(1))
	assert.Equal(t, 2*firstRetryDelay, retryDelay(2))
	assert.Equal(t, maxRetryDelay, retryDelay(10))
	assert.Equal(t, maxRetryDelay, retryDelay(1000))
}

func TestReceiveHeaders(t *testing.T) {
	fx := newFixture(t)
	// Bitbucket's hook UUID is the webhook's, the same every time: not a
	// delivery's ID
	for _, body := range []string{`{"n":1}`, `{"n":2}`} {
		header := http.Header{}
		header.Set("X-Hook-UUID", "the-webhook")
		header.Set("X-Gitlab-Token", "the-token")
		created, err := fx.inbox.Receive(fx.repo, header, []byte(body))
		require.NoError(t, err)
		assert.True(t, created, "every delivery kept")
	}
	for _, d := range fx.deliveries(t) {
		assert.NotContains(t, d.Header, "X-Gitlab-Token", "the webhook's token is not kept")
	}

	// IDs longer than the column are kept hashed, still deduplicated
	long := strings.Repeat("y", maxGUIDLen+1)
	for i, want := range []bool{true, false} {
		header := http.Header{}
		header.Set("X-GitHub-Delivery", long)
		header.Set("X-GitHub-Event", strings.Repeat("e", maxEventLen+5))
		created, err := fx.inbox.Receive(fx.repo, header, []byte(`{}`))
		require.NoError(t, err)
		assert.Equal(t, want, created, i)
	}
	all := fx.deliveries(t)
	last := all[len(all)-1]
	assert.True(t, strings.HasPrefix(last.GUID, "sha256:"))
	assert.LessOrEqual(t, len(last.GUID), maxGUIDLen)
	assert.Len(t, last.Event, maxEventLen)

	header := http.Header{}
	header.Set("X-GitHub-Delivery", strings.Repeat("z", maxGUIDLen))
	created, err := fx.inbox.Receive(fx.repo, header, []byte(`{}`))
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, strings.Repeat("z", maxGUIDLen), fx.delivery(t, strings.Repeat("z", maxGUIDLen)).GUID, "as long as the column: kept as it is")
}

// A delivery waiting to be tried again holds back the next of its repo:
// made in order, an older push's pipeline does not cancel a newer one's.
func TestProcessInOrderWhileOneWaits(t *testing.T) {
	fx := newFixture(t)
	var order []string
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *http.Request) (*model.Repo, *model.Pipeline, error) {
		guid := r.Header.Get("X-GitHub-Delivery")
		order = append(order, guid)
		if guid == "a-1" && len(order) == 1 {
			return nil, nil, errors.New("forge unavailable")
		}
		return nil, nil, &types.ErrIgnoreEvent{}
	})
	fx.receive(t, "a-1")
	fx.run(t)
	require.Equal(t, model.DeliveryPending, fx.delivery(t, "a-1").State)

	fx.receive(t, "a-2")
	fx.run(t)
	assert.Equal(t, []string{"a-1"}, order, "a-2 waits for a-1")
	assert.Equal(t, model.DeliveryPending, fx.delivery(t, "a-2").State)

	fx.clock.Add(firstRetryDelay)
	fx.run(t)
	fx.run(t)
	assert.Equal(t, []string{"a-1", "a-1", "a-2"}, order)
}

// A delivery asked again late is not made into a pipeline once a later
// one of its branch was made meanwhile.
func TestProcessLateDelivery(t *testing.T) {
	fx := newFixture(t)
	push := func() *model.Pipeline {
		return &model.Pipeline{Event: model.EventPush, Branch: "main", Ref: "refs/heads/main", Message: "[CI SKIP] x"}
	}
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *http.Request) (*model.Repo, *model.Pipeline, error) {
		return fx.repo, push(), nil
	})
	sent := fx.clock.Now()
	fx.clock.Add(10 * time.Minute)
	// a pipeline of main made after it was sent
	later := &model.Pipeline{RepoID: fx.repo.ID, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess}
	require.NoError(t, fx.store.CreatePipeline(later))

	fx.inbox.ExpectLate(fx.repo, "late", sent)
	d := fx.receive(t, "late")
	assert.Equal(t, sent.Unix(), d.Sent)
	fx.run(t)
	d = fx.delivery(t, "late")
	assert.Equal(t, model.DeliveryIgnored, d.State)
	assert.Contains(t, d.Error, "came late")

	// one of another branch is made
	fx.inbox.ExpectLate(fx.repo, "late-dev", sent)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Unset()
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *http.Request) (*model.Repo, *model.Pipeline, error) {
		p := push()
		p.Branch, p.Ref = "dev", "refs/heads/dev"
		return fx.repo, p, nil
	})
	fx.receive(t, "late-dev")
	fx.run(t)
	d = fx.delivery(t, "late-dev")
	assert.NotContains(t, d.Error, "came late", "skipped for its commit message, not for coming late")
}

func TestRunStopsWhatItProcessesAfterAWhile(t *testing.T) {
	fx := newFixture(t)
	fx.inbox.drain = 50 * time.Millisecond
	started := make(chan struct{})
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *http.Request) (*model.Repo, *model.Pipeline, error) {
		close(started)
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}).Once()
	fx.receive(t, "g-1")
	fx.receive(t, "other")

	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		fx.inbox.Run(ctx)
		close(done)
	}()
	<-started
	cancel(nil)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop what it processed")
	}
	d := fx.delivery(t, "g-1")
	assert.Equal(t, model.DeliveryPending, d.State, "tried again by the next server")
	assert.Equal(t, model.DeliveryPending, fx.delivery(t, "other").State, "nothing claimed once stopping")
	assert.Zero(t, fx.delivery(t, "other").Attempts)

	// stopped: dispatch claims nothing
	fx.inbox.dispatch(ctx, t.Context())
	assert.Zero(t, fx.delivery(t, "other").Attempts)
}

func TestTimeToPipeline(t *testing.T) {
	fx := newFixture(t)
	fx.clock.Add(250 * time.Millisecond)
	d := fx.receive(t, "timed")
	count, sum := sli.Totals(sli.WebhookToPipeline)

	// an attempt that made no pipeline is not timed, nor forgotten
	fx.clock.Add(time.Second)
	d.State = model.DeliveryPending
	fx.inbox.timed(d, result{retry: true}, fx.clock.Now())
	after, _ := sli.Totals(sli.WebhookToPipeline)
	assert.Equal(t, count, after)

	fx.clock.Add(500 * time.Millisecond)
	d.State = model.DeliveryDone
	fx.inbox.timed(d, result{state: model.DeliveryDone, pipeline: 1, queued: true}, fx.clock.Now())
	after, afterSum := sli.Totals(sli.WebhookToPipeline)
	assert.Equal(t, count+1, after)
	assert.InDelta(t, 1.5, afterSum-sum, 1e-9, "from its arrival, to the millisecond")
	assert.Empty(t, fx.inbox.arrived, "settled: forgotten")

	// one received before the start counts from its second
	before := &model.WebhookDelivery{ID: 99, Received: fx.clock.Now().Add(-3 * time.Second).Unix(), State: model.DeliveryDone}
	fx.inbox.timed(before, result{queued: true}, fx.clock.Now())
	_, lastSum := sli.Totals(sli.WebhookToPipeline)
	assert.InDelta(t, 3.75, lastSum-afterSum, 1e-9)
}

func TestSettledDeliveryForgotten(t *testing.T) {
	fx := newFixture(t)
	fx.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(fx.repo, skipped(), nil).Once()
	fx.receive(t, "skip")
	require.Len(t, fx.inbox.arrived, 1)
	fx.run(t)
	assert.Equal(t, model.DeliveryIgnored, fx.delivery(t, "skip").State)
	assert.Empty(t, fx.inbox.arrived)
}

func TestPurgeForgetsOldArrivals(t *testing.T) {
	fx := newFixture(t)
	fx.inbox.arrived[41] = fx.clock.Now()
	fx.inbox.arrived[42] = fx.clock.Now().Add(-giveUpAfter - time.Second)
	fx.inbox.purge()
	assert.Contains(t, fx.inbox.arrived, int64(41))
	assert.NotContains(t, fx.inbox.arrived, int64(42), "settled before its arrival was noted: forgotten after all")
}
