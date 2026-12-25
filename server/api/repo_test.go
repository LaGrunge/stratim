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

package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	log_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/log/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

func TestPostRepoReturnsConflictOnDuplicateRepository(t *testing.T) {
	gin.SetMode(gin.TestMode)

	mockStore := store_mocks.NewMockStore(t)
	mockManager := manager_mocks.NewMockManager(t)
	mockForge := forge_mocks.NewMockForge(t)

	server.Config.Services.Manager = mockManager
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(nil)
	server.Config.Server.WebhookHost = "https://woodpecker.example"

	user := &model.User{ID: 10, ForgeID: 7, Login: "alice"}
	forgeRemoteID := model.ForgeRemoteID("42")

	forgeRepo := &model.Repo{
		ForgeRemoteID: forgeRemoteID,
		Owner:         "acme",
		Name:          "rocket",
		FullName:      "acme/rocket",
		Perm:          &model.Perm{Admin: true},
	}

	mockManager.On("ForgeFromUser", user).Return(mockForge, nil)
	mockStore.On("GetRepoForgeID", user.ForgeID, forgeRemoteID).Return(nil, types.ErrRecordNotExist)
	mockForge.On("Repo", mock.Anything, user, forgeRemoteID, "", "").Return(forgeRepo, nil)
	mockStore.On("RepoFindMany", []int64(nil), []string{"acme/rocket"}).Return([]*model.Repo{{ID: 5}}, nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", mockStore)
	c.Set("user", user)
	c.Request = httptest.NewRequest(http.MethodPost, "/repos?forge_remote_id=42", nil)

	PostRepo(c)

	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "has this name in Stratim")
	mockForge.AssertNotCalled(t, "Activate", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	mockStore.AssertNotCalled(t, "PermUpsert", mock.Anything)
}

func moveRepoForge(t *testing.T) *forge_mocks.MockForge {
	t.Helper()
	mgr := manager_mocks.NewMockManager(t)
	mockForge := forge_mocks.NewMockForge(t)
	mgr.On("ForgeFromRepo", mock.Anything).Return(mockForge, nil)
	server.Config.Services.Manager = mgr
	server.Config.Server.WebhookHost = "https://woodpecker.example"
	return mockForge
}

func TestMoveRepoUpdatesOrg(t *testing.T) {
	s := newTestStore(t)

	seed := func(t *testing.T, forgeID int64, owner, name string) (*model.User, *model.Org, *model.Repo) {
		t.Helper()
		user := &model.User{Login: "alice-" + name, ForgeID: forgeID, ForgeRemoteID: model.ForgeRemoteID("u-" + name), Hash: "userhash-" + name}
		require.NoError(t, s.CreateUser(user))
		oldOrg := &model.Org{Name: owner, ForgeID: forgeID}
		require.NoError(t, s.OrgCreate(oldOrg))
		repo := &model.Repo{
			ForgeID:       forgeID,
			ForgeRemoteID: model.ForgeRemoteID("r-" + name),
			Owner:         owner,
			Name:          name,
			FullName:      owner + "/" + name,
			OrgID:         oldOrg.ID,
			UserID:        user.ID,
			WebhookSecret: "hash-" + name,
			IsActive:      true,
		}
		require.NoError(t, s.CreateRepo(repo))
		return user, oldOrg, repo
	}

	move := func(t *testing.T, user *model.User, repo *model.Repo, to string) (int, string) {
		t.Helper()
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/repos/1/move?to="+to, nil)
		MoveRepo(tc.Ctx)
		return tc.Ctx.Writer.Status(), tc.Recorder.Body.String()
	}

	t.Run("move to unknown owner creates the org and relinks the repo", func(t *testing.T) {
		user, oldOrg, repo := seed(t, 1, "oldcorp", "rocket")
		mockForge := moveRepoForge(t)

		from := &model.Repo{
			ForgeRemoteID: repo.ForgeRemoteID,
			Owner:         "newcorp",
			Name:          "rocket",
			FullName:      "newcorp/rocket",
			Perm:          &model.Perm{Admin: true},
		}
		mockForge.On("Repo", mock.Anything, user, model.ForgeRemoteID(""), "newcorp", "rocket").Return(from, nil)
		mockForge.On("Org", mock.Anything, user, "newcorp").Return(&model.Org{Name: "newcorp"}, nil)
		mockForge.On("Deactivate", mock.Anything, user, mock.Anything, mock.Anything).Return(nil)
		mockForge.On("Activate", mock.Anything, user, mock.Anything, mock.Anything).Return(nil)

		reader := pulls.New(s, nil, nil)
		runner, err := jobs.New(s, jobs.Options{})
		require.NoError(t, err)
		require.NoError(t, reader.Register(runner, nil))
		server.Config.Services.Pulls = reader
		defer func() { server.Config.Services.Pulls = nil }()

		code, body := move(t, user, repo, "newcorp/rocket")
		require.Equal(t, http.StatusNoContent, code, body)
		judged, err := s.JobsOfKind(pulls.JudgeJobKind)
		require.NoError(t, err)
		assert.Len(t, judged, 1, "it inherits the settings of another org")

		stored, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		assert.Equal(t, "newcorp/rocket", stored.FullName)
		assert.NotEqual(t, oldOrg.ID, stored.OrgID, "repo must not stay linked to the old org")

		newOrg, err := s.OrgFindByName("newcorp", repo.ForgeID)
		require.NoError(t, err)
		assert.Equal(t, newOrg.ID, stored.OrgID)
		assert.EqualValues(t, repo.ForgeID, newOrg.ForgeID)
	})

	t.Run("move to known owner links the existing org of the repo's forge", func(t *testing.T) {
		user, oldOrg, repo := seed(t, 1, "oldinc", "probe")
		// same-named org on ANOTHER forge that must not be picked
		require.NoError(t, s.OrgCreate(&model.Org{Name: "newinc", ForgeID: 2}))
		target := &model.Org{Name: "newinc", ForgeID: 1}
		require.NoError(t, s.OrgCreate(target))

		mockForge := moveRepoForge(t)
		from := &model.Repo{
			ForgeRemoteID: repo.ForgeRemoteID,
			Owner:         "newinc",
			Name:          "probe",
			FullName:      "newinc/probe",
			Perm:          &model.Perm{Admin: true},
		}
		// no Org() expectation: forge must not be asked for a known org
		mockForge.On("Repo", mock.Anything, user, model.ForgeRemoteID(""), "newinc", "probe").Return(from, nil)
		mockForge.On("Deactivate", mock.Anything, user, mock.Anything, mock.Anything).Return(nil)
		mockForge.On("Activate", mock.Anything, user, mock.Anything, mock.Anything).Return(nil)

		code, body := move(t, user, repo, "newinc/probe")
		require.Equal(t, http.StatusNoContent, code, body)

		stored, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		assert.Equal(t, target.ID, stored.OrgID)
		assert.NotEqual(t, oldOrg.ID, stored.OrgID)
	})
}

// TestRepoOfAnotherOwner: a repo whose owner on the forge has the name of another one here
// is neither enabled, moved nor repaired.
func TestRepoOfAnotherOwner(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	acme := &model.Org{Name: "acme", ForgeID: 1, ForgeRemoteID: "5"}
	require.NoError(t, s.OrgCreate(acme))
	repo := func(id, name string) *model.Repo {
		repo := &model.Repo{
			ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(id), Owner: "acme", Name: name, FullName: "acme/" + name,
			OrgID: acme.ID, UserID: user.ID, WebhookSecret: "secret",
		}
		require.NoError(t, s.CreateRepo(repo))
		return repo
	}
	active, disabled := repo("10", "active"), repo("11", "disabled")
	active.IsActive = true
	require.NoError(t, s.UpdateRepo(active))

	mockForge := forge_mocks.NewMockForge(t)
	mgr := manager_mocks.NewMockManager(t)
	mgr.On("ForgeFromRepo", mock.Anything).Return(mockForge, nil)
	mgr.On("ForgeFromUser", user).Return(mockForge, nil)
	server.Config.Services.Manager = mgr
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(nil)
	mockForge.EXPECT().Repo(mock.Anything, user, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.User, id model.ForgeRemoteID, _, _ string) (*model.Repo, error) {
			return &model.Repo{ForgeRemoteID: cmp.Or(id, "10"), Owner: "acme", OwnerRemoteID: "6", Name: "r", FullName: "acme/r", Perm: &model.Perm{Admin: true}}, nil
		},
	)

	for name, do := range map[string]struct {
		handler gin.HandlerFunc
		target  string
		repo    *model.Repo
		code    int
	}{
		"enable":       {PostRepo, "/repos?forge_remote_id=12", nil, http.StatusConflict},
		"enable again": {PostRepo, "/repos?forge_remote_id=11", nil, http.StatusConflict},
		"move":         {MoveRepo, "/repos/1/move?to=acme/r", active, http.StatusConflict},
		"repair":       {RepairRepo, "/repos/1/repair", active, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			tc := newTestContext(t, s)
			withUser(user)(tc)
			if do.repo != nil {
				withRepo(do.repo, &model.Perm{Admin: true})(tc)
			}
			tc.Ctx.Request = httptest.NewRequest(http.MethodPost, do.target, nil)
			do.handler(tc.Ctx)
			assert.Equal(t, do.code, tc.Ctx.Writer.Status(), tc.Recorder.Body.String())
			for _, was := range []*model.Repo{active, disabled} {
				is, err := s.GetRepo(was.ID)
				require.NoError(t, err)
				assert.Equal(t, was.IsActive, is.IsActive)
				assert.Equal(t, "secret", is.WebhookSecret)
				assert.NotEqual(t, "r", is.Name)
			}
			_, err := s.GetRepoForgeID(1, "12")
			assert.ErrorIs(t, err, types.ErrRecordNotExist)
		})
	}
}

// TestChownRepoAsItIsNow: a copy read before the repo was turned off or connected again
// takes neither back.
func TestChownRepoAsItIsNow(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash", AccessToken: "token"}
	require.NoError(t, s.CreateUser(user))
	moveRepoForge(t).EXPECT().Repo(mock.Anything, user, model.ForgeRemoteID("10"), "alice", "r").
		Return(&model.Repo{ForgeRemoteID: "10", Perm: &model.Perm{Admin: true}}, nil)
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r",
		OrgID: user.OrgID, UserID: 99, WebhookSecret: "old", IsActive: true,
	}
	require.NoError(t, s.CreateRepo(repo))
	stale := *repo
	repo.IsActive, repo.WebhookSecret = false, "new"
	require.NoError(t, s.UpdateRepo(repo))

	tc := newTestContext(t, s)
	withUser(user)(tc)
	withRepo(&stale, &model.Perm{Admin: true})(tc)
	tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/repos/1/chown", nil)
	ChownRepo(tc.Ctx)
	is, err := s.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []any{false, "new", user.ID}, []any{is.IsActive, is.WebhookSecret, is.UserID})
}

// TestChownRepoAsksTheForge: only who administers the repo on the forge, as it tells them
// by their own access, is the one the server uses; who took it over is in the journal.
func TestChownRepoAsksTheForge(t *testing.T) {
	s := newTestStore(t)
	owner := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash", AccessToken: "token"}
	other := &model.User{Login: "bob", ForgeID: 1, ForgeRemoteID: "2", Hash: "hash-2", AccessToken: "token"}
	require.NoError(t, s.CreateUser(owner))
	require.NoError(t, s.CreateUser(other))
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r",
		OrgID: owner.OrgID, UserID: owner.ID, WebhookSecret: "secret", IsActive: true,
	}
	require.NoError(t, s.CreateRepo(repo))
	told := func(id model.ForgeRemoteID, admin bool) *model.Repo {
		return &model.Repo{ForgeRemoteID: id, Perm: &model.Perm{Pull: true, Push: true, Admin: admin}}
	}
	as := func(change func(*model.User)) *model.User {
		is := *other
		change(&is)
		return &is
	}
	for _, test := range []struct {
		name  string
		user  *model.User
		told  *model.Repo
		fails error
		code  int
		says  string
	}{
		{"never signed in", as(func(u *model.User) { u.AccessToken = "" }), nil, nil, http.StatusConflict, "has not signed in here yet"},
		{"of another forge", as(func(u *model.User) { u.ForgeID = 2 }), nil, nil, http.StatusConflict, "of another forge"},
		{"writes only", other, told("10", false), nil, http.StatusConflict, "bob does not administer alice/r"},
		{"another repo", other, told("11", true), nil, http.StatusConflict, "another repository under the name"},
		{"does not see it", other, nil, forge_types.ErrRepoNotFound, http.StatusConflict, "does not show alice/r to bob"},
		{"refused", other, nil, forge_types.ErrTokenRefused, http.StatusConflict, "sign in here again"},
		{"silent", other, nil, errors.New("bad gateway"), http.StatusInternalServerError, "does not tell now"},
		{"admin", other, told("10", true), nil, http.StatusOK, "alice/r"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.told != nil || test.fails != nil {
				moveRepoForge(t).EXPECT().Repo(mock.Anything, mock.Anything, model.ForgeRemoteID("10"), "alice", "r").Return(test.told, test.fails)
			}
			now, err := s.GetRepo(repo.ID)
			require.NoError(t, err)
			tc := newTestContext(t, s)
			withUser(test.user)(tc)
			withRepo(now, &model.Perm{Admin: true})(tc)
			tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			ChownRepo(tc.Ctx)
			assert.Equal(t, test.code, tc.Ctx.Writer.Status())
			assert.Contains(t, tc.Recorder.Body.String(), test.says)
			is, err := s.GetRepo(repo.ID)
			require.NoError(t, err)
			assert.Equal(t, test.code == http.StatusOK, is.UserID == other.ID)
		})
	}
	perm, err := s.PermFind(other, repo)
	require.NoError(t, err)
	assert.True(t, perm.Admin)
	log, err := s.SettingsLog(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, model.SettingsLogQuery{Keys: []string{model.SectionForge}, Limit: 5})
	require.NoError(t, err)
	require.Len(t, log, 1)
	assert.Equal(t, []string{"bob", `{"acts_as":"alice"}`, `{"acts_as":"bob"}`}, []string{log[0].Login, log[0].Was, log[0].Is})
}

// checkingForge is a forge the server compares the repos with.
type checkingForge struct {
	*forge_mocks.MockForge
	forge.RepoChecker
}

// TestMoveRepoTellsWhatItDid: only the same repo is followed, and one that was followed but
// has no webhook is told as such.
func TestMoveRepoTellsWhatItDid(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r",
		OrgID: user.OrgID, UserID: user.ID, WebhookSecret: "secret", IsActive: true,
	}
	require.NoError(t, s.CreateRepo(repo))
	move := func(id model.ForgeRemoteID, activate error) (int, string, *model.Repo) {
		f := forge_mocks.NewMockForge(t)
		mgr := manager_mocks.NewMockManager(t)
		mgr.EXPECT().ForgeFromRepo(mock.Anything).Return(checkingForge{MockForge: f}, nil)
		server.Config.Services.Manager = mgr
		server.Config.Server.WebhookHost = "https://stratim.example"
		f.EXPECT().Repo(mock.Anything, user, model.ForgeRemoteID(""), "alice", "new").Return(&model.Repo{
			ForgeRemoteID: id, Owner: "alice", OwnerRemoteID: "1", Name: "new", FullName: "alice/new", Perm: &model.Perm{Admin: true},
		}, nil)
		f.EXPECT().Deactivate(mock.Anything, user, mock.Anything, mock.Anything).Return(nil).Maybe()
		f.EXPECT().Activate(mock.Anything, user, mock.Anything, mock.Anything).Return(activate).Maybe()
		now, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(now, &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/?to=alice/new", nil)
		MoveRepo(tc.Ctx)
		now, err = s.GetRepo(repo.ID)
		require.NoError(t, err)
		return tc.Ctx.Writer.Status(), tc.Recorder.Body.String(), now
	}
	code, says, is := move("11", nil)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, says, "alice/new is another repository")
	assert.Equal(t, []any{"alice/r", model.ForgeRemoteID("10")}, []any{is.FullName, is.ForgeRemoteID})

	code, says, is = move("10", forge_types.ErrRepoDenied)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, says, "is called alice/new here now, but it is not connected to the forge. The forge refused the access of alice")
	assert.Equal(t, "alice/new", is.FullName)
	assert.Equal(t, model.ForgeNotFound, is.ForgeCheck.State)

	code, _, is = move("10", nil)
	assert.Equal(t, http.StatusNoContent, code)
	assert.Equal(t, model.ForgeOK, is.ForgeCheck.State)
}

// TestDeletedRepoTellsOfItsWebhook: one that could not be taken off the forge is told.
func TestDeletedRepoTellsOfItsWebhook(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	for fails, left := range map[error]bool{nil: false, forge_types.ErrRepoNotFound: false, forge_types.ErrTokenRefused: true} {
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r", UserID: user.ID, IsActive: true}
		require.NoError(t, s.CreateRepo(repo))
		moveRepoForge(t).EXPECT().Deactivate(mock.Anything, user, mock.Anything, mock.Anything).Return(fails)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodDelete, "/?remove=true", nil)
		DeleteRepo(tc.Ctx)
		assert.Equal(t, http.StatusOK, tc.Ctx.Writer.Status())
		assert.Equal(t, left, strings.Contains(tc.Recorder.Body.String(), `"webhook_left":true`), "%v", fails)
	}
}

// TestRepoWithUnfinishedPipelinesStays: it is neither turned off nor deleted while one of its
// pipelines runs, waits, is held for an approval, or was canceled and is still to stop.
func TestRepoWithUnfinishedPipelinesStays(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r", UserID: user.ID, IsActive: true}
	require.NoError(t, s.CreateRepo(repo))
	ask := func(query string) (int, string) {
		f := moveRepoForge(t) // asked for nothing but, once they are over, to take the webhook off
		f.EXPECT().Deactivate(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		now, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(now, &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodDelete, "/"+query, nil)
		DeleteRepo(tc.Ctx)
		return tc.Ctx.Writer.Status(), tc.Recorder.Body.String()
	}
	var made []*model.Pipeline
	for _, status := range []model.StatusValue{model.StatusRunning, model.StatusPending, model.StatusBlocked} {
		pl := &model.Pipeline{RepoID: repo.ID, Status: status}
		require.NoError(t, s.CreatePipeline(pl))
		made = append(made, pl)
	}
	workflow := &model.Workflow{PipelineID: made[0].ID, PID: 1, State: model.StatusRunning}
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{workflow}))
	for _, says := range []string{
		"3 pipelines have not finished: cancel them first, or wait for them",
		"2 pipelines have not finished: cancel them first, or wait for them",
		"1 pipeline has not finished: cancel it first, or wait for it",
	} {
		for _, query := range []string{"", "?remove=true"} {
			code, told := ask(query)
			assert.Equal(t, http.StatusConflict, code)
			assert.Equal(t, says, told)
		}
		is, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		assert.Equal(t, []any{true, user.ID}, []any{is.IsActive, is.UserID})
		// the one that runs is the last: its agent is still to stop
		last := made[len(made)-1]
		last.Status, last.Finished = model.StatusKilled, 1
		won, err := s.PipelineCancel(last)
		require.NoError(t, err)
		require.True(t, won)
		if len(made) > 1 {
			made = made[:len(made)-1]
		}
		if says[0] == '1' {
			break
		}
	}
	code, _ := ask("")
	assert.Equal(t, http.StatusConflict, code, "canceled, but an agent runs it")
	workflow.State = model.StatusKilled
	require.NoError(t, s.WorkflowUpdate(workflow))
	code, _ = ask("")
	assert.Equal(t, http.StatusOK, code)
	code, _ = ask("?remove=true")
	assert.Equal(t, http.StatusOK, code)
}

// startsMeanwhile is a store that has a pipeline begin right before the repo is written.
type startsMeanwhile struct {
	store.Store
	t *testing.T
}

func (s *startsMeanwhile) UpdateRepo(repo *model.Repo) error {
	if !repo.IsActive {
		require.NoError(s.t, s.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Status: model.StatusPending}))
	}
	return s.Store.UpdateRepo(repo)
}

// TestDisableRepoAsOneStarts: a pipeline that began while the repo was turned off or deleted
// leaves it as it was, connected.
func TestDisableRepoAsOneStarts(t *testing.T) {
	for _, query := range []string{"", "?remove=true"} {
		s := newTestStore(t)
		user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
		require.NoError(t, s.CreateUser(user))
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r", UserID: user.ID, IsActive: true}
		require.NoError(t, s.CreateRepo(repo))
		moveRepoForge(t) // not asked
		tc := newTestContext(t, &startsMeanwhile{s, t})
		withUser(user)(tc)
		withRepo(repo, &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodDelete, "/"+query, nil)
		DeleteRepo(tc.Ctx)
		assert.Equal(t, http.StatusConflict, tc.Ctx.Writer.Status())
		assert.Equal(t, "1 pipeline has not finished: cancel it first, or wait for it", tc.Recorder.Body.String())
		is, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		assert.Equal(t, []any{true, user.ID}, []any{is.IsActive, is.UserID})
	}
}

// TestTurnedOffRepoAsksNoForge: the access of who had turned the repo on is not used for it
// any more, and who connects it again does so with their own.
func TestTurnedOffRepoAsksNoForge(t *testing.T) {
	s := newTestStore(t)
	was := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	now := &model.User{Login: "bob", ForgeID: 1, ForgeRemoteID: "2", Hash: "hash-2"}
	require.NoError(t, s.CreateUser(was))
	require.NoError(t, s.CreateUser(now))
	repo := &model.Repo{ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r", OrgID: was.OrgID, UserID: was.ID}
	require.NoError(t, s.CreateRepo(repo))
	ask := func(handler func(*gin.Context)) int {
		tc := newTestContext(t, s)
		withUser(now)(tc)
		withRepo(repo, &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		handler(tc.Ctx)
		return tc.Ctx.Writer.Status()
	}
	moveRepoForge(t)
	assert.Equal(t, http.StatusNotFound, ask(GetRepoBranches))
	moveRepoForge(t)
	assert.Equal(t, http.StatusNotFound, ask(GetRepoPullRequests))
	f := moveRepoForge(t)
	f.EXPECT().Repo(mock.Anything, mock.MatchedBy(func(u *model.User) bool { return u.ID == now.ID }), repo.ForgeRemoteID, "alice", "r").
		Return(nil, forge_types.ErrTokenRefused)
	assert.NotEqual(t, http.StatusNoContent, ask(RepairRepo))
}

// TestDisableRepoFirstHere: a repo is off here before its webhook is taken away, and on
// again when that fails.
func TestDisableRepoFirstHere(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r",
		OrgID: user.OrgID, UserID: user.ID, WebhookSecret: "secret", IsActive: true,
	}
	require.NoError(t, s.CreateRepo(repo))
	stored := func() *model.Repo {
		is, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		return is
	}
	for _, fails := range []error{errors.New("bad gateway"), nil} {
		moveRepoForge(t).EXPECT().Deactivate(mock.Anything, user, mock.Anything, mock.Anything).
			RunAndReturn(func(context.Context, *model.User, *model.Repo, string) error {
				assert.False(t, stored().IsActive)
				return fails
			})
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(stored(), &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodDelete, "/repos/1", nil)
		DeleteRepo(tc.Ctx)
		assert.Equal(t, fails != nil, stored().IsActive)
		assert.Equal(t, user.ID, stored().UserID, "the last statuses are sent as them")
	}
}

// TestRepoToldWhyTheForgeDidNot: what the forge refuses is told in words, with whose access
// the server used.
func TestRepoToldWhyTheForgeDidNot(t *testing.T) {
	s := newTestStore(t)
	owner := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	other := &model.User{Login: "bob", ForgeID: 1, ForgeRemoteID: "2", Hash: "hash-2"}
	require.NoError(t, s.CreateUser(owner))
	require.NoError(t, s.CreateUser(other))
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r",
		OrgID: owner.OrgID, UserID: owner.ID, WebhookSecret: "secret", IsActive: true,
	}
	require.NoError(t, s.CreateRepo(repo))
	for _, test := range []struct {
		name, target string
		call         func(*gin.Context)
		fails        error
		code         int
		says         string
	}{
		{"repair, gone", "/", RepairRepo, forge_types.ErrRepoNotFound, http.StatusConflict, "does not show it to alice"},
		{"repair, refused", "/", RepairRepo, forge_types.ErrTokenRefused, http.StatusConflict, "the access of alice"},
		{"repair, too many", "/", RepairRepo, forge_types.ErrRateLimited, http.StatusConflict, "Try again later"},
		{"repair, silent", "/", RepairRepo, errors.New("bad gateway"), http.StatusInternalServerError, "did not answer as it should"},
		{"move, gone", "/?to=alice/new", MoveRepo, forge_types.ErrRepoNotFound, http.StatusConflict, "does not show it to bob"},
		{"move, no admin", "/?to=alice/new", MoveRepo, nil, http.StatusForbidden, "administer alice/new"},
		{"move, no name", "/?to=new", MoveRepo, nil, http.StatusBadRequest, "owner/name"},
		{"move, nowhere", "/", MoveRepo, nil, http.StatusBadRequest, "give the owner"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := moveRepoForge(t)
			var told *model.Repo
			if test.fails == nil {
				told = &model.Repo{ForgeRemoteID: "10", Owner: "alice", Name: "new", FullName: "alice/new", Perm: &model.Perm{Push: true}}
			}
			f.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(told, test.fails).Maybe()
			tc := newTestContext(t, s)
			withUser(other)(tc)
			withRepo(repo, &model.Perm{Admin: true})(tc)
			tc.Ctx.Request = httptest.NewRequest(http.MethodPost, test.target, nil)
			test.call(tc.Ctx)
			assert.Equal(t, test.code, tc.Ctx.Writer.Status())
			assert.Contains(t, tc.Recorder.Body.String(), test.says)
		})
	}
}

// TestLockedCallsEnd: the forge is not waited for without end while a repo is locked.
func TestLockedCallsEnd(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "1", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "10", Owner: "alice", Name: "r", FullName: "alice/r",
		OrgID: user.OrgID, UserID: user.ID, WebhookSecret: "secret", IsActive: true,
	}
	require.NoError(t, s.CreateRepo(repo))
	ends := mock.MatchedBy(func(ctx context.Context) bool {
		until, ok := ctx.Deadline()
		return ok && time.Until(until) <= lockedTimeout
	})
	for _, test := range []struct {
		name, target string
		call         func(*gin.Context)
	}{
		{"repair", "/", RepairRepo},
		{"move", "/?to=alice/r", MoveRepo},
		{"turn off", "/", DeleteRepo},
		{"turn on", "/?forge_remote_id=10", PostRepo},
		{"delete", "/?remove=true", DeleteRepo},
	} {
		t.Run(test.name, func(t *testing.T) {
			mgr, f := manager_mocks.NewMockManager(t), forge_mocks.NewMockForge(t)
			mgr.EXPECT().ForgeFromRepo(mock.Anything).Return(f, nil).Maybe()
			mgr.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil).Maybe()
			server.Config.Services.Manager = mgr
			server.Config.Server.WebhookHost = "https://woodpecker.example"
			server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(nil)
			told := *repo
			told.Perm, told.OwnerRemoteID = &model.Perm{Admin: true}, "1"
			f.EXPECT().Repo(ends, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(&told, nil).Maybe()
			f.EXPECT().Activate(ends, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
			f.EXPECT().Deactivate(ends, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
			now, err := s.GetRepo(repo.ID)
			require.NoError(t, err)
			tc := newTestContext(t, s)
			withUser(user)(tc)
			withRepo(now, &model.Perm{Admin: true})(tc)
			tc.Ctx.Request = httptest.NewRequest(http.MethodPost, test.target, nil)
			test.call(tc.Ctx)
			assert.Less(t, tc.Ctx.Writer.Status(), http.StatusBadRequest, tc.Recorder.Body.String())
			assert.NotEmpty(t, f.Calls)
		})
	}
}

func TestDeleteRepoDeletesStoredLogs(t *testing.T) {
	s := newTestStore(t)

	seed := func(t *testing.T, name string) (*model.User, *model.Repo, []*model.Step) {
		t.Helper()
		user := &model.User{Login: "bob-" + name, ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID("u-" + name), Hash: "userhash-" + name}
		require.NoError(t, s.CreateUser(user))
		repo := &model.Repo{
			ForgeID:       1,
			ForgeRemoteID: model.ForgeRemoteID("r-" + name),
			Owner:         "acme",
			Name:          name,
			FullName:      "acme/" + name,
			UserID:        user.ID,
			WebhookSecret: "hash-" + name,
			IsActive:      true,
		}
		require.NoError(t, s.CreateRepo(repo))

		var steps []*model.Step
		for i := range 2 {
			pipelineSteps := []*model.Step{{PID: 1, Name: "build"}, {PID: 2, Name: "test"}}
			require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Number: int64(i + 1), Status: model.StatusSuccess}, pipelineSteps...))
			steps = append(steps, pipelineSteps...)
		}
		return user, repo, steps
	}

	deleteRepo := func(t *testing.T, user *model.User, repo *model.Repo) (int, string) {
		t.Helper()
		mockForge := moveRepoForge(t)
		mockForge.On("Deactivate", mock.Anything, user, mock.Anything, mock.Anything).Return(nil)

		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{Admin: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodDelete, "/repos/1?remove=true", nil)
		DeleteRepo(tc.Ctx)
		return tc.Ctx.Writer.Status(), tc.Recorder.Body.String()
	}

	setLogStore := func(t *testing.T) *log_mocks.MockService {
		t.Helper()
		mockLogStore := log_mocks.NewMockService(t)
		originalLogStore := server.Config.Services.LogStore
		server.Config.Services.LogStore = mockLogStore
		t.Cleanup(func() {
			server.Config.Services.LogStore = originalLogStore
		})
		return mockLogStore
	}

	t.Run("removing a repo deletes the logs of every step", func(t *testing.T) {
		user, repo, steps := seed(t, "rocket")
		mockLogStore := setLogStore(t)
		for _, step := range steps {
			mockLogStore.On("LogDelete", mock.Anything, mock.MatchedBy(func(s *model.Step) bool { return s.ID == step.ID })).Return(nil).Once()
		}

		code, _ := deleteRepo(t, user, repo)
		require.Equal(t, http.StatusOK, code)

		_, err := s.GetRepo(repo.ID)
		assert.ErrorIs(t, err, types.ErrRecordNotExist)
	})

	t.Run("a failed log delete keeps the repo", func(t *testing.T) {
		user, repo, _ := seed(t, "probe")
		mockLogStore := setLogStore(t)
		mockLogStore.On("LogDelete", mock.Anything, mock.Anything).Return(assert.AnError)

		code, says := deleteRepo(t, user, repo)
		assert.Equal(t, http.StatusInternalServerError, code)
		assert.Equal(t, "It is turned off, and deleted only in part: the store of the logs failed. Delete it once more.", says)

		is, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		assert.False(t, is.IsActive)
	})
}

// The crons of a repo owe no run once it is disabled, and enabled again it does
// not run what was due meanwhile.
func TestCronsOfDisabledRepo(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "bob", ForgeID: 1, ForgeRemoteID: "u", Hash: "userhash"}
	require.NoError(t, s.CreateUser(user))
	repo := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "42", Owner: "acme", Name: "rocket", FullName: "acme/rocket", UserID: user.ID, IsActive: true,
	}
	require.NoError(t, s.CreateRepo(repo))
	now := time.Now().Unix()
	overdue := &model.Cron{RepoID: repo.ID, Name: "overdue", Schedule: "@daily", Enabled: true, NextExec: now - 1000, DueAt: 1000, RetryAt: 1100, RetryUntil: 1700}
	ahead := &model.Cron{RepoID: repo.ID, Name: "ahead", Schedule: "@daily", Enabled: true, NextExec: now + 1000}
	require.NoError(t, s.CronCreate(overdue, model.ChangedBy{}))
	require.NoError(t, s.CronCreate(ahead, model.ChangedBy{}))
	read := func(c *model.Cron) *model.Cron {
		got, err := s.CronFind(repo, c.ID)
		require.NoError(t, err)
		return got
	}

	mockForge := moveRepoForge(t)
	mockForge.On("Deactivate", mock.Anything, user, mock.Anything, mock.Anything).Return(nil)
	tc := newTestContext(t, s)
	withUser(user)(tc)
	withRepo(repo, &model.Perm{Admin: true})(tc)
	tc.Ctx.Request = httptest.NewRequest(http.MethodDelete, "/repos/1", nil)
	DeleteRepo(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Ctx.Writer.Status())
	assert.Zero(t, read(overdue).DueAt)
	assert.Equal(t, now-1000, read(overdue).NextExec)

	mgr := manager_mocks.NewMockManager(t)
	mgr.On("ForgeFromUser", user).Return(mockForge, nil)
	server.Config.Services.Manager = mgr
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(nil)
	mockForge.On("Repo", mock.Anything, user, model.ForgeRemoteID("42"), "", "").Return(&model.Repo{
		ForgeRemoteID: "42", Owner: "acme", Name: "rocket", FullName: "acme/rocket", Perm: &model.Perm{Admin: true},
	}, nil)
	mockForge.On("Org", mock.Anything, user, "acme").Return(&model.Org{Name: "acme"}, nil).Maybe()
	mockForge.On("Activate", mock.Anything, user, mock.Anything, mock.Anything).Return(nil)
	tc = newTestContext(t, s)
	withUser(user)(tc)
	tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/repos?forge_remote_id=42", nil)
	PostRepo(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Ctx.Writer.Status(), tc.Recorder.Body.String())
	assert.Greater(t, read(overdue).NextExec, now)
	assert.Equal(t, now+1000, read(ahead).NextExec)
}

func TestRepairRepoRotatesWebhookSecret(t *testing.T) {
	originalManager := server.Config.Services.Manager
	originalHost := server.Config.Server.WebhookHost
	t.Cleanup(func() {
		server.Config.Services.Manager = originalManager
		server.Config.Server.WebhookHost = originalHost
	})

	for _, test := range []struct {
		name          string
		all           bool
		lookupErr     error
		deactivateErr error
		activateErr   error
		remoteID      model.ForgeRemoteID
		owner         string // the new one
	}{
		{name: "single repository"},
		{name: "all repositories", all: true},
		{name: "deactivation fails", deactivateErr: errors.New("forge unavailable")},
		{name: "activation fails", activateErr: errors.New("forge unavailable")},
		{name: "repository lookup fails", lookupErr: errors.New("forge unavailable")},
		{name: "repository ID changes", remoteID: "456"},
		{name: "repository has another owner", owner: "acme"},
		{name: "all repositories, of another owner", owner: "acme", all: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newTestStore(t)
			user := &model.User{Login: "owner", ForgeID: 7}
			require.NoError(t, s.CreateUser(user))
			repo := &model.Repo{
				Owner: "owner", Name: "repo", FullName: "owner/repo", ForgeID: user.ForgeID,
				ForgeRemoteID: "123", WebhookSecret: "old-secret", UserID: user.ID, IsActive: true, OrgID: user.OrgID,
			}
			require.NoError(t, s.CreateRepo(repo))
			acme := &model.Org{Name: "acme", ForgeID: user.ForgeID}
			require.NoError(t, s.OrgCreate(acme))
			from := &model.Repo{
				Owner: repo.Owner, Name: repo.Name, FullName: repo.FullName,
				ForgeRemoteID: repo.ForgeRemoteID, Perm: &model.Perm{Admin: true},
			}
			if test.remoteID.IsValid() {
				from.ForgeRemoteID = test.remoteID
			}
			ofOrg := user.OrgID
			if test.owner != "" {
				from.Owner, from.FullName, ofOrg = test.owner, test.owner+"/repo", acme.ID
			}
			driver := forge_mocks.NewMockForge(t)
			manager := manager_mocks.NewMockManager(t)
			manager.On("ForgeFromRepo", mock.Anything).Return(driver, nil)
			server.Config.Services.Manager = manager
			server.Config.Server.WebhookHost = "https://woodpecker.example"
			// the pull requests of a repo that is another now are read at once
			runner, err := jobs.New(s, jobs.Options{})
			require.NoError(t, err)
			reader := pulls.New(s, noForge, pulls.NewWriter(s, noForge, nil, nil))
			require.NoError(t, reader.Register(runner, nil))
			server.Config.Services.Pulls = reader
			t.Cleanup(func() {
				server.Config.Services.Pulls = nil
				queued, err := s.JobsOfKind(pulls.JobKind)
				require.NoError(t, err)
				if test.remoteID.IsValid() {
					assert.Len(t, queued, 1)
				} else {
					assert.Empty(t, queued)
				}
				judged, err := s.JobsOfKind(pulls.JudgeJobKind)
				require.NoError(t, err)
				if test.owner != "" {
					assert.Len(t, judged, 1, "it inherits the settings of another organization")
				} else {
					assert.Empty(t, judged)
				}
				stored, err := s.GetRepo(repo.ID)
				require.NoError(t, err)
				assert.Equal(t, ofOrg, stored.OrgID)
			})
			driver.On("Repo", mock.Anything, mock.Anything, mock.Anything, mock.Anything, repo.Name).Return(from, test.lookupErr)

			var oldSecret string
			if test.lookupErr == nil {
				driver.EXPECT().Deactivate(mock.Anything, mock.Anything, mock.Anything, server.Config.Server.WebhookHost).
					RunAndReturn(func(_ context.Context, _ *model.User, repairing *model.Repo, _ string) error {
						stored, err := s.GetRepo(repairing.ID)
						require.NoError(t, err)
						assert.NotEqual(t, oldSecret, stored.WebhookSecret, "persist the new secret before replacing the webhook")
						assert.Equal(t, repairing.WebhookSecret, stored.WebhookSecret)
						return test.deactivateErr
					})
				driver.EXPECT().Activate(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					RunAndReturn(func(_ context.Context, _ *model.User, activated *model.Repo, hookURL string) error {
						stored, err := s.GetRepo(activated.ID)
						require.NoError(t, err)
						assert.Equal(t, stored.WebhookSecret, activated.WebhookSecret)
						uri, err := url.Parse(hookURL)
						require.NoError(t, err)
						signed := uri.Query().Get("access_token")
						parsed, err := token.Parse([]token.Type{token.HookToken}, signed, func(*token.Token) (string, error) {
							return stored.WebhookSecret, nil
						})
						require.NoError(t, err)
						assert.Equal(t, string(from.ForgeRemoteID), parsed.Get("repo-forge-remote-id"))
						assert.Equal(t, strconv.FormatInt(repo.ForgeID, 10), parsed.Get("forge-id"))
						_, err = token.Parse([]token.Type{token.HookToken}, signed, func(*token.Token) (string, error) {
							return oldSecret, nil
						})
						assert.Error(t, err, "the new URL must not use the old signing key")
						return test.activateErr
					})
			}

			// Repeat repair so every recreation must revoke the preceding credential.
			for range 2 {
				stored, err := s.GetRepo(repo.ID)
				require.NoError(t, err)
				oldSecret = stored.WebhookSecret
				oldToken := token.New(token.HookToken)
				oldToken.Set("repo-forge-remote-id", string(stored.ForgeRemoteID))
				oldToken.Set("forge-id", strconv.FormatInt(stored.ForgeID, 10))
				oldSigned, err := oldToken.Sign(oldSecret)
				require.NoError(t, err)
				tc := newTestContext(t, s)
				withRepo(stored, &model.Perm{Admin: true})(tc)
				tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/repos/1/repair", nil)
				if test.all {
					RepairAllRepos(tc.Ctx)
				} else {
					RepairRepo(tc.Ctx)
				}

				expectedStatus := http.StatusNoContent
				if test.lookupErr != nil || test.activateErr != nil {
					expectedStatus = http.StatusInternalServerError
				}
				assert.Equal(t, expectedStatus, tc.Ctx.Writer.Status(), tc.Recorder.Body.String())
				stored, err = s.GetRepo(repo.ID)
				require.NoError(t, err)
				_, err = token.Parse([]token.Type{token.HookToken}, oldSigned, func(*token.Token) (string, error) {
					return stored.WebhookSecret, nil
				})
				if test.lookupErr != nil {
					assert.Equal(t, oldSecret, stored.WebhookSecret)
					assert.NoError(t, err, "failed preflight must leave the existing webhook usable")
				} else {
					assert.NotEqual(t, oldSecret, stored.WebhookSecret)
					assert.Error(t, err, "old URLs must remain revoked even when activation fails")
				}
			}
		})
	}
}
