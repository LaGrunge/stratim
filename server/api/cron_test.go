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

//go:build test

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// cronFixture seeds one repo + user into the store. It is created once per
// top-level test and shared across subtests; subtests use unique cron names so
// the per-repo unique constraint never collides.
func cronFixture(t *testing.T, s store.Store) (*model.Repo, *model.User) {
	t.Helper()
	user := &model.User{Login: "owner", ForgeRemoteID: "u1"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{
		UserID:        user.ID,
		ForgeRemoteID: "r1",
		Owner:         "owner",
		Name:          "repo",
		FullName:      "owner/repo",
		IsActive:      true,
	}
	require.NoError(t, s.CreateRepo(repo))
	return repo, user
}

// seedCron inserts a cron directly into the store for read/update/delete tests.
func seedCron(t *testing.T, s store.Store, repoID int64, name string) *model.Cron {
	t.Helper()
	cron := &model.Cron{
		RepoID:   repoID,
		Name:     name,
		Schedule: "@every 1h",
		Timezone: "UTC",
		Branch:   "main",
		Enabled:  true,
	}
	require.NoError(t, s.CronCreate(cron, model.ChangedBy{}))
	return cron
}

// cronForgeManager installs a mock manager returning a fresh mock forge and
// returns the forge so tests can add expectations (e.g. BranchHead).
func cronForgeManager(t *testing.T) *forge_mocks.MockForge {
	t.Helper()
	mgr := manager_mocks.NewMockManager(t)
	forge := forge_mocks.NewMockForge(t)
	mgr.On("ForgeFromRepo", mock.Anything).Return(forge, nil).Maybe() // only a branch is looked for
	server.Config.Services.Manager = mgr
	return forge
}

// TestCronsChanged: how the crons of a repo are broken is judged again once one is
// made, changed or deleted by the API.
func TestCronsChanged(t *testing.T) {
	s := newTestStore(t)
	first, user := cronFixture(t, s)
	repos := map[string]*model.Repo{"changed": first, "deleted": nil, "made": nil}
	crons := make(map[string]*model.Cron)
	for name, repo := range repos {
		if repo == nil {
			repo = &model.Repo{UserID: user.ID, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "owner", Name: name, FullName: "owner/" + name, IsActive: true}
			require.NoError(t, s.CreateRepo(repo))
			repos[name] = repo
		}
		require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Event: model.EventCron, Cron: name, Branch: "main", Status: model.StatusFailure}))
		if name != "made" {
			crons[name] = seedCron(t, s, repo.ID, name)
		}
	}
	runner, err := jobs.New(s, jobs.Options{})
	require.NoError(t, err)
	reader := pulls.New(s, noForge, pulls.NewWriter(s, noForge, nil, nil))
	require.NoError(t, reader.Register(runner, nil))
	was := server.Config.Services.Pulls
	server.Config.Services.Pulls = reader
	t.Cleanup(func() { server.Config.Services.Pulls = was })
	broken := func(names ...string) func() bool {
		return func() bool {
			var found []string
			for name, repo := range repos {
				breaks, err := s.MainBreaks(repo.ID)
				assert.NoError(t, err)
				if len(breaks) > 0 {
					found = append(found, name)
				}
			}
			slices.Sort(found)
			return slices.Equal(names, found)
		}
	}
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { reader.Run(ctx) })
	defer func() { stop(nil); wg.Wait() }()
	require.Eventually(t, broken("changed", "deleted"), 5*time.Second, 5*time.Millisecond)

	cronForgeManager(t).On("BranchHead", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(&model.Commit{SHA: "c"}, nil).Maybe()
	call := func(handler gin.HandlerFunc, method, name, id string, body any) {
		t.Helper()
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repos[name], &model.Perm{})(tc)
		withParam("cron", id)(tc)
		withRequest(method, body)(tc)
		handler(tc.Ctx)
		require.Less(t, tc.Recorder.Code, 300, tc.Recorder.Body.String())
	}
	off := false
	call(PatchCron, http.MethodPatch, "changed", strItoa(crons["changed"].ID), &model.CronPatch{Enabled: &off})
	call(DeleteCron, http.MethodDelete, "deleted", strItoa(crons["deleted"].ID), nil)
	call(PostCron, http.MethodPost, "made", "", &model.Cron{Name: "made", Schedule: "@daily", Branch: "main", Enabled: true})
	require.Eventually(t, broken("made"), 20*time.Second, 5*time.Millisecond)
}

func TestGetCron(t *testing.T) {
	s := newTestStore(t)
	repo, _ := cronFixture(t, s)

	t.Run("happy path returns cron", func(t *testing.T) {
		cron := seedCron(t, s, repo.ID, "nightly")
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", strItoa(cron.ID))(tc)

		GetCron(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got model.Cron
		tc.decodeJSON(t, &got)
		assert.Equal(t, cron.ID, got.ID)
		assert.Equal(t, "nightly", got.Name)
	})

	t.Run("invalid id returns bad request", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "not-a-number")(tc)

		GetCron(tc.Ctx)

		assert.Equal(t, http.StatusBadRequest, tc.Recorder.Code)
	})

	t.Run("missing cron returns not found", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "9999")(tc)

		GetCron(tc.Ctx)

		assert.Equal(t, http.StatusNotFound, tc.Recorder.Code)
	})
}

func TestGetCronList(t *testing.T) {
	s := newTestStore(t)
	repo, _ := cronFixture(t, s)

	t.Run("empty repo returns empty list", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)

		GetCronList(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got []*model.Cron
		tc.decodeJSON(t, &got)
		assert.Empty(t, got)
	})

	t.Run("returns all crons for repo", func(t *testing.T) {
		seedCron(t, s, repo.ID, "list-a")
		seedCron(t, s, repo.ID, "list-b")
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)

		GetCronList(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got []*model.Cron
		tc.decodeJSON(t, &got)
		assert.Len(t, got, 2)
	})
}

func TestDeleteCron(t *testing.T) {
	s := newTestStore(t)
	repo, _ := cronFixture(t, s)

	t.Run("happy path deletes", func(t *testing.T) {
		cron := seedCron(t, s, repo.ID, "del")
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", strItoa(cron.ID))(tc)

		DeleteCron(tc.Ctx)

		assert.Equal(t, http.StatusNoContent, tc.Ctx.Writer.Status())
		_, err := s.CronFind(repo, cron.ID)
		assert.Error(t, err)
	})

	t.Run("invalid id returns bad request", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "abc")(tc)

		DeleteCron(tc.Ctx)

		assert.Equal(t, http.StatusBadRequest, tc.Recorder.Code)
	})

	t.Run("missing cron returns not found", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "9999")(tc)

		DeleteCron(tc.Ctx)

		assert.Equal(t, http.StatusNotFound, tc.Recorder.Code)
	})
}

func TestPostCron(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)

	t.Run("happy path creates cron", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRequest(http.MethodPost, &model.Cron{Name: "build", Schedule: "@every 1h"})(tc)

		PostCron(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got model.Cron
		tc.decodeJSON(t, &got)
		assert.Equal(t, "build", got.Name)
		assert.Equal(t, "UTC", got.Timezone) // defaulted
		assert.Positive(t, got.NextExec)
	})

	t.Run("missing enabled defaults to true", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRequest(http.MethodPost, map[string]any{"name": "no-enabled", "schedule": "@every 1h"})(tc)

		PostCron(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got model.Cron
		tc.decodeJSON(t, &got)
		assert.True(t, got.Enabled)
	})

	t.Run("explicit enabled false is kept", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRequest(http.MethodPost, map[string]any{"name": "disabled", "schedule": "@every 1h", "enabled": false})(tc)

		PostCron(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got model.Cron
		tc.decodeJSON(t, &got)
		assert.False(t, got.Enabled)
	})

	t.Run("validation fails on empty name", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRequest(http.MethodPost, &model.Cron{Schedule: "@every 1h"})(tc)

		PostCron(tc.Ctx)

		assert.Equal(t, http.StatusUnprocessableEntity, tc.Recorder.Code)
	})

	t.Run("malformed body returns bad request", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRawBody(http.MethodPost, "application/json", []byte("{not json"))(tc)

		PostCron(tc.Ctx)

		assert.Equal(t, http.StatusBadRequest, tc.Recorder.Code)
	})

	t.Run("unparseable schedule fails validation", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRequest(http.MethodPost, &model.Cron{Name: "x", Schedule: "totally-invalid"})(tc)

		PostCron(tc.Ctx)

		assert.Equal(t, http.StatusUnprocessableEntity, tc.Recorder.Code)
	})

	t.Run("branch checked on forge when set", func(t *testing.T) {
		forge := cronForgeManager(t)
		forge.On("BranchHead", mock.Anything, user, mock.Anything, "feature").
			Return(&model.Commit{SHA: "abc"}, nil)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRequest(http.MethodPost, &model.Cron{Name: "br", Schedule: "@every 1h", Branch: "feature"})(tc)

		PostCron(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		forge.AssertCalled(t, "BranchHead", mock.Anything, user, mock.Anything, "feature")
	})

	t.Run("duplicate cron returns conflict", func(t *testing.T) {
		seedCron(t, s, repo.ID, "dup")
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withRequest(http.MethodPost, &model.Cron{Name: "dup", Schedule: "@every 1h"})(tc)

		PostCron(tc.Ctx)

		assert.Equal(t, http.StatusConflict, tc.Recorder.Code)
	})
}

func TestRunCron(t *testing.T) {
	s := newTestStore(t)
	repo, _ := cronFixture(t, s)

	t.Run("invalid id returns bad request", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "abc")(tc)

		RunCron(NewIdempotencyKeys())(tc.Ctx)

		assert.Equal(t, http.StatusBadRequest, tc.Recorder.Code)
	})

	t.Run("missing cron returns not found", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "9999")(tc)

		RunCron(NewIdempotencyKeys())(tc.Ctx)

		assert.Equal(t, http.StatusNotFound, tc.Recorder.Code)
	})

	t.Run("a repo to be settled first returns why", func(t *testing.T) {
		cron := seedCron(t, s, repo.ID, "run-unsettled")
		cronForgeManager(t) // it is not asked
		require.NoError(t, s.RepoForgeChecked(repo.ID, model.ForgeCheck{State: model.ForgeUnsettled, Reason: "settle it"}, nil))
		unsettled, err := s.GetRepo(repo.ID)
		require.NoError(t, err)

		tc := newTestContext(t, s)
		withRepo(unsettled, &model.Perm{})(tc)
		withParam("cron", strItoa(cron.ID))(tc)
		RunCron(NewIdempotencyKeys())(tc.Ctx)
		assert.Equal(t, http.StatusConflict, tc.Recorder.Code)
		assert.Equal(t, "settle it", tc.Recorder.Body.String())

		tc = newTestContext(t, s)
		withRepo(unsettled, &model.Perm{})(tc)
		withUser(&model.User{Login: "u"})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"branch":"main"}`))
		CreatePipeline(NewIdempotencyKeys())(tc.Ctx)
		assert.Equal(t, http.StatusConflict, tc.Recorder.Code)
		assert.Equal(t, "settle it", tc.Recorder.Body.String())
		require.NoError(t, s.RepoForgeChecked(repo.ID, model.ForgeCheck{}, nil))
	})

	t.Run("pipeline creation failure returns internal error", func(t *testing.T) {
		cron := seedCron(t, s, repo.ID, "run-fail")
		// CreatePipeline resolves repo+user from the store, then asks the forge
		// for the branch head. Make that fail so RunCron hits its 500 branch
		// without exercising the full pipeline.Create machinery.
		forge := cronForgeManager(t)
		forge.On("BranchHead", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(nil, assert.AnError)

		tc := newTestContext(t, s)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", strItoa(cron.ID))(tc)

		RunCron(NewIdempotencyKeys())(tc.Ctx)

		assert.Equal(t, http.StatusInternalServerError, tc.Recorder.Code)
		assert.Contains(t, tc.Recorder.Body.String(), `Error creating pipeline for cron "run-fail". `)
	})
}

// The run asked for again with the key of the first makes no second pipeline, also when
// the first could not be started.
func TestRunCronOnce(t *testing.T) {
	for _, startErr := range []error{nil, errors.New("the queue is closed")} {
		env := newRunEnv(t)
		env.startErr = startErr
		env.scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		env.configs = map[string]string{"nightly": runCron}
		cron := seedCron(t, env.store, env.mine.ID, "nightly")
		other := seedCron(t, env.store, env.mine.ID, "other")
		keys := NewIdempotencyKeys()
		from := env.store
		run := func(id int64, key string) *httptest.ResponseRecorder {
			t.Helper()
			tc := newTestContext(t, from)
			withUser(env.user)(tc)
			withRepo(env.mine, &model.Perm{Push: true})(tc)
			withParam("cron", strItoa(id))(tc)
			withRequest(http.MethodPost, nil)(tc)
			tc.Ctx.Request.Header.Set(IdempotencyKeyHeader, key)
			tc.Ctx.Set(pipeline.WorkflowEndKey, pipeline.WorkflowEnd{Store: env.store, Publisher: env.scheduler})
			RunCron(keys)(tc.Ctx)
			return tc.Recorder
		}
		made := func(rec *httptest.ResponseRecorder) (p model.Pipeline) {
			t.Helper()
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
			return p
		}
		first := run(cron.ID, "k1")
		p := made(first)
		assert.Empty(t, first.Header().Get("Idempotent-Replayed"))
		assert.Equal(t, model.EventCron, p.Event)
		assert.Equal(t, startErr != nil, p.Status.IsDone(), p.Status)
		again := run(cron.ID, "k1")
		assert.Equal(t, p.ID, made(again).ID)
		assert.Equal(t, "true", again.Header().Get("Idempotent-Replayed"))
		assert.Equal(t, 1, env.started)
		keys = NewIdempotencyKeys() // as of a server just started
		assert.Equal(t, p.ID, made(run(cron.ID, "k1")).ID)
		assert.Equal(t, 1, env.started)

		from = unreadStore{env.store}
		assert.Equal(t, http.StatusGatewayTimeout, run(cron.ID, "k1").Code, "it is made, but cannot be read")
		from = env.store

		assert.NotEqual(t, p.ID, made(run(cron.ID, "k2")).ID)
		assert.NotEqual(t, made(run(cron.ID, "")).ID, made(run(cron.ID, "")).ID)
		assert.Equal(t, http.StatusConflict, run(other.ID, "k1").Code, "the key is of another cron")
		assert.Equal(t, http.StatusBadRequest, run(cron.ID, strings.Repeat("k", idempotencyKeyMaxLen+1)).Code)
	}
}

func TestPatchCron(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)

	t.Run("happy path updates name and schedule", func(t *testing.T) {
		cron := seedCron(t, s, repo.ID, "orig")
		cronForgeManager(t)

		newName := "renamed"
		newSchedule := "@every 2h"
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", strItoa(cron.ID))(tc)
		withRequest(http.MethodPatch, &model.CronPatch{Name: &newName, Schedule: &newSchedule})(tc)

		PatchCron(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got model.Cron
		tc.decodeJSON(t, &got)
		assert.Equal(t, "renamed", got.Name)
		assert.Equal(t, "@every 2h", got.Schedule)
	})

	t.Run("invalid id returns bad request", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "nope")(tc)
		withRequest(http.MethodPatch, &model.CronPatch{})(tc)

		PatchCron(tc.Ctx)

		assert.Equal(t, http.StatusBadRequest, tc.Recorder.Code)
	})

	t.Run("missing cron returns not found", func(t *testing.T) {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", "9999")(tc)
		withRequest(http.MethodPatch, &model.CronPatch{})(tc)

		PatchCron(tc.Ctx)

		assert.Equal(t, http.StatusNotFound, tc.Recorder.Code)
	})

	t.Run("what the patch leaves as it was keeps the next run and the one owed", func(t *testing.T) {
		cronForgeManager(t)
		cron := seedCron(t, s, repo.ID, "owes")
		was, err := s.CronFind(repo, cron.ID)
		require.NoError(t, err)
		owe := func() bool {
			was, err := s.CronFind(repo, cron.ID)
			require.NoError(t, err)
			owing := *was
			owing.NextExec, owing.DueAt, owing.RetryAt, owing.RetryUntil = 5000, 4000, 4100, 9000
			set, err := s.CronSetRun(was, &owing)
			require.NoError(t, err)
			return set
		}
		require.True(t, owe())
		patch := func(in *model.CronPatch) *model.Cron {
			tc := newTestContext(t, s)
			withUser(user)(tc)
			withRepo(repo, &model.Perm{})(tc)
			withParam("cron", strItoa(cron.ID))(tc)
			withRequest(http.MethodPatch, in)(tc)
			PatchCron(tc.Ctx)
			require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())
			got, err := s.CronFind(repo, cron.ID)
			require.NoError(t, err)
			return got
		}

		got := patch(&model.CronPatch{Schedule: &was.Schedule, Enabled: &was.Enabled, Variables: map[string]*string{"A": new("1")}})
		assert.EqualValues(t, []int64{5000, 4000}, []int64{got.NextExec, got.DueAt})
		assert.Equal(t, map[string]string{"A": "1"}, got.Variables)

		got = patch(&model.CronPatch{Name: new("another")})
		assert.EqualValues(t, []int64{5000, 0}, []int64{got.NextExec, got.DueAt}, "its pipeline would not be found")

		// a timezone, the same and another
		assert.True(t, owe())
		got = patch(&model.CronPatch{Timezone: new("UTC")})
		assert.EqualValues(t, []int64{5000, 4000}, []int64{got.NextExec, got.DueAt})
		got = patch(&model.CronPatch{Timezone: new("Europe/Berlin")})
		assert.Zero(t, got.DueAt)
		assert.Greater(t, got.NextExec, time.Now().Unix())

		assert.True(t, owe())
		got = patch(&model.CronPatch{Schedule: new("@every 3h")})
		assert.Zero(t, got.DueAt)
		assert.Greater(t, got.NextExec, time.Now().Unix())

		got = patch(&model.CronPatch{Enabled: new(false)})
		assert.False(t, got.Enabled)
		got = patch(&model.CronPatch{Enabled: new(true)})
		assert.True(t, got.Enabled)
		assert.Greater(t, got.NextExec, time.Now().Unix())
	})

	t.Run("branch checked on forge when patched", func(t *testing.T) {
		cron := seedCron(t, s, repo.ID, "brpatch")
		forge := cronForgeManager(t)
		forge.On("BranchHead", mock.Anything, user, mock.Anything, "develop").
			Return(&model.Commit{SHA: "abc"}, nil)

		branch := "develop"
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", strItoa(cron.ID))(tc)
		withRequest(http.MethodPatch, &model.CronPatch{Branch: &branch})(tc)

		PatchCron(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		var got model.Cron
		tc.decodeJSON(t, &got)
		assert.Equal(t, "develop", got.Branch)
	})
}

// TestManagedCron: a cron of the config can be enabled and disabled, not
// changed otherwise nor deleted: the config is where it is.
func TestManagedCron(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)
	cron := &model.Cron{RepoID: repo.ID, Name: "test/nightly", Schedule: "@daily", Timezone: "UTC", Enabled: true, Workflow: "test", Managed: true}
	require.NoError(t, s.CronCreate(cron, model.ChangedBy{}))

	patch := func(in *model.CronPatch) *testContext {
		cronForgeManager(t)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{})(tc)
		withParam("cron", strItoa(cron.ID))(tc)
		withRequest(http.MethodPatch, in)(tc)
		PatchCron(tc.Ctx)
		return tc
	}

	disabled := false
	tc := patch(&model.CronPatch{Enabled: &disabled})
	require.Equal(t, http.StatusOK, tc.Recorder.Code)
	var got model.Cron
	tc.decodeJSON(t, &got)
	assert.False(t, got.Enabled)

	name, schedule, timezone, branch := "renamed", "@hourly", "Europe/Berlin", "dev"
	for _, in := range []*model.CronPatch{
		{Name: &name},
		{Schedule: &schedule},
		{Timezone: &timezone},
		{Branch: &branch},
		{Variables: map[string]*string{"A": new("1")}},
		{Enabled: &disabled, Schedule: &schedule},
	} {
		tc = patch(in)
		assert.Equal(t, http.StatusConflict, tc.Recorder.Code, "%+v", in)
	}

	// a patch of nothing saves nothing: not the next run it read
	require.NoError(t, s.CronUpdate(repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error {
		c.Enabled, c.NextExec, c.Rescheduled = true, 42, true
		return nil
	}))
	tc = patch(&model.CronPatch{})
	require.Equal(t, http.StatusOK, tc.Recorder.Code)
	saved, err := s.CronFind(repo, cron.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 42, saved.NextExec)

	// enabled again, it runs next in the future
	enabled := true
	require.Equal(t, http.StatusOK, patch(&model.CronPatch{Enabled: &disabled}).Recorder.Code)
	tc = patch(&model.CronPatch{Enabled: &enabled})
	require.Equal(t, http.StatusOK, tc.Recorder.Code)
	tc.decodeJSON(t, &got)
	assert.True(t, got.Enabled)
	assert.Greater(t, got.NextExec, time.Now().Unix())

	tc = newTestContext(t, s)
	withRepo(repo, &model.Perm{})(tc)
	withParam("cron", strItoa(cron.ID))(tc)
	DeleteCron(tc.Ctx)
	assert.Equal(t, http.StatusConflict, tc.Recorder.Code)
	_, err = s.CronFind(repo, cron.ID)
	assert.NoError(t, err, "still there")
}

// TestCronNameWithSlash: names with / are kept for crons of the config.
func TestCronNameWithSlash(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)
	cronForgeManager(t)
	tc := newTestContext(t, s)
	withUser(user)(tc)
	withRepo(repo, &model.Perm{})(tc)
	withRequest(http.MethodPost, &model.Cron{Name: "test/nightly", Schedule: "@daily"})(tc)
	PostCron(tc.Ctx)
	assert.Equal(t, http.StatusUnprocessableEntity, tc.Recorder.Code)

	cron := seedCron(t, s, repo.ID, "plain")
	name := "a/b"
	tc = newTestContext(t, s)
	withUser(user)(tc)
	withRepo(repo, &model.Perm{})(tc)
	withParam("cron", strItoa(cron.ID))(tc)
	withRequest(http.MethodPatch, &model.CronPatch{Name: &name})(tc)
	PatchCron(tc.Ctx)
	assert.Equal(t, http.StatusUnprocessableEntity, tc.Recorder.Code)

	// one named so before the rule can still be disabled, and keep its name
	cron.Name = "old/name"
	require.NoError(t, s.CronUpdate(repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
	disabled := false
	tc = newTestContext(t, s)
	withUser(user)(tc)
	withRepo(repo, &model.Perm{})(tc)
	withParam("cron", strItoa(cron.ID))(tc)
	withRequest(http.MethodPatch, &model.CronPatch{Name: &cron.Name, Enabled: &disabled})(tc)
	PatchCron(tc.Ctx)
	assert.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())
	saved, err := s.CronFind(repo, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, "old/name", saved.Name)
	assert.False(t, saved.Enabled)

	// but not take another name with /
	other := "old/other"
	tc = newTestContext(t, s)
	withUser(user)(tc)
	withRepo(repo, &model.Perm{})(tc)
	withParam("cron", strItoa(cron.ID))(tc)
	withRequest(http.MethodPatch, &model.CronPatch{Name: &other})(tc)
	PatchCron(tc.Ctx)
	assert.Equal(t, http.StatusUnprocessableEntity, tc.Recorder.Code)
}
