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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/file"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/webhook"
)

func TestPostUser(t *testing.T) {
	s := newTestStore(t)
	before := server.Config.Permissions.Admins
	t.Cleanup(func() { server.Config.Permissions.Admins = before })
	server.Config.Permissions.Admins = permissions.NewAdmins(nil)

	t.Run("missing forge_id falls back to the default forge", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRequest(http.MethodPost, &model.User{Login: "carol"})(tc)

		PostUser(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())

		created := new(model.User)
		tc.decodeJSON(t, created)
		assert.EqualValues(t, defaultForgeID, created.ForgeID, "user must never be created with forge id 0")

		// the user's org must be forge-scoped as well
		org, err := s.OrgGet(created.OrgID)
		require.NoError(t, err)
		assert.EqualValues(t, defaultForgeID, org.ForgeID, "org must never be created with forge id 0")
	})

	t.Run("explicit forge_id is kept", func(t *testing.T) {
		tc := newTestContext(t, s)
		withRequest(http.MethodPost, &model.User{Login: "dave", ForgeID: 2})(tc)

		PostUser(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())

		created := new(model.User)
		tc.decodeJSON(t, created)
		assert.EqualValues(t, 2, created.ForgeID)
	})

	t.Run("several wait for their first sign in, an admin too; one is there once", func(t *testing.T) {
		post := func(user *model.User) *testContext {
			tc := newTestContext(t, s)
			withRequest(http.MethodPost, user)(tc)
			PostUser(tc.Ctx)
			return tc
		}
		require.Equal(t, http.StatusOK, post(&model.User{Login: "heidi", Admin: true}).Recorder.Code)
		require.Equal(t, http.StatusOK, post(&model.User{Login: "ivan"}).Recorder.Code)
		assert.Equal(t, http.StatusConflict, post(&model.User{Login: "ivan"}).Recorder.Code)

		// a change of one is not of another without an ID too
		tc := newTestContext(t, s)
		withRequest(http.MethodPatch, &model.User{Login: "ivan", ForgeID: defaultForgeID, ForgeRemoteID: "0", Admin: true})(tc)
		withParam("login", "ivan")(tc)
		PatchUser(tc.Ctx)
		require.Equal(t, http.StatusOK, tc.Recorder.Code)
		for _, login := range []string{"heidi", "ivan"} {
			is, err := s.GetUserByLogin(defaultForgeID, login)
			require.NoError(t, err)
			assert.True(t, is.Admin, login)
		}
	})
}

func TestPatchUser(t *testing.T) {
	s := newTestStore(t)

	admins := server.Config.Permissions.Admins
	t.Cleanup(func() { server.Config.Permissions.Admins = admins })

	patch := func(t *testing.T, login string, in map[string]any) {
		t.Helper()
		tc := newTestContext(t, s)
		withRequest(http.MethodPatch, in)(tc)
		withParam("login", login)(tc)

		PatchUser(tc.Ctx)

		require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())
	}

	require.NoError(t, s.CreateUser(&model.User{Login: "root", ForgeID: defaultForgeID, ForgeRemoteID: "1", Hash: "root", Admin: true}))

	t.Run("revoking a listed admin stops admin at sign in but keeps them listed", func(t *testing.T) {
		server.Config.Permissions.Admins = permissions.NewAdmins([]string{"Erin"})
		require.NoError(t, s.CreateUser(&model.User{Login: "erin", ForgeID: defaultForgeID, ForgeRemoteID: "5", Hash: "erin", Admin: true}))

		patch(t, "erin", map[string]any{"forge_remote_id": "5", "admin": false})

		// the next sign in must not grant admin again
		assert.False(t, server.Config.Permissions.Admins.IsAdmin(&model.User{Login: "erin", ForgeID: defaultForgeID, ForgeRemoteID: "5"}))
		stored, err := s.GetUserByLogin(defaultForgeID, "erin")
		require.NoError(t, err)
		assert.False(t, stored.Admin)

		// the user list must still show that the user is in WOODPECKER_ADMIN
		tc := newTestContext(t, s)
		GetUsers(tc.Ctx)
		require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())
		var users []*model.User
		tc.decodeJSON(t, &users)
		require.NotEmpty(t, users)
		for _, u := range users {
			if u.Login == "erin" {
				assert.True(t, u.AdminEnv)
				assert.False(t, u.Admin)
				assert.True(t, u.AdminRevoked)
			}
		}
	})

	t.Run("a listed user who never signed in is not shown as revoked", func(t *testing.T) {
		server.Config.Permissions.Admins = permissions.NewAdmins([]string{"grace"})
		require.NoError(t, s.CreateUser(&model.User{Login: "grace", ForgeID: defaultForgeID, ForgeRemoteID: "7", Hash: "grace"}))

		tc := newTestContext(t, s)
		GetUsers(tc.Ctx)
		require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())
		var users []*model.User
		tc.decodeJSON(t, &users)
		found := false
		for _, u := range users {
			if u.Login == "grace" {
				found = true
				assert.True(t, u.AdminEnv)
				assert.False(t, u.Admin)
				assert.False(t, u.AdminRevoked, "grace gets admin at the first sign in")
			}
		}
		assert.True(t, found)
	})

	t.Run("keeping admin leaves the admin list alone", func(t *testing.T) {
		server.Config.Permissions.Admins = permissions.NewAdmins([]string{"frank"})
		require.NoError(t, s.CreateUser(&model.User{Login: "frank", ForgeID: defaultForgeID, ForgeRemoteID: "6", Hash: "frank", Admin: true}))

		patch(t, "frank", map[string]any{"forge_remote_id": "6", "admin": true})

		assert.True(t, server.Config.Permissions.Admins.IsAdmin(&model.User{Login: "frank"}))
	})

	t.Run("only what is given is written", func(t *testing.T) {
		was := &model.User{Login: "nina", ForgeID: defaultForgeID, ForgeRemoteID: "8", Hash: "nina", Email: "n@example.com", Avatar: "a.png"}
		require.NoError(t, s.CreateUser(was))
		is := func() *model.User {
			user, err := s.GetUser(was.ID)
			require.NoError(t, err)
			return user
		}
		patch(t, "nina", map[string]any{"admin": true})
		was.Admin = true
		assert.Equal(t, was, is())
		patch(t, "nina", map[string]any{"email": ""})
		was.Email = ""
		assert.Equal(t, was, is())
		patch(t, "nina", nil)
		assert.Equal(t, was, is())
	})
}

// TestUserOfAnotherID: a user whose ID is given is found by that alone, though another has
// the login.
func TestUserOfAnotherID(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.CreateUser(&model.User{Login: "ann", ForgeID: defaultForgeID, ForgeRemoteID: "1", Hash: "ann"}))
	was, err := s.GetUserByLogin(defaultForgeID, "ann")
	require.NoError(t, err)
	for name, call := range map[string]struct {
		method, query string
		body          any
		handler       func(*gin.Context)
	}{
		"change": {http.MethodPatch, "", map[string]any{"forge_remote_id": "2", "admin": true}, PatchUser},
		"get":    {http.MethodGet, "forge_remote_id=2", nil, GetUser},
		"delete": {http.MethodDelete, "forge_remote_id=2", nil, DeleteUser},
		"token":  {http.MethodDelete, "forge_remote_id=2", nil, DeleteUserToken},
		"forge":  {http.MethodPatch, "", map[string]any{"forge_id": 2, "admin": true}, PatchUser},
	} {
		tc := newTestContext(t, s)
		withRequest(call.method, call.body)(tc)
		tc.Ctx.Request.URL.RawQuery = call.query
		withParam("login", "ann")(tc)
		call.handler(tc.Ctx)
		assert.Equal(t, http.StatusNotFound, tc.Ctx.Writer.Status(), name)
		is, err := s.GetUserByLogin(defaultForgeID, "ann")
		require.NoError(t, err, name)
		assert.Equal(t, was, is, name)
	}
}

// TestLastAdmin: the only admin of the server stays one, and stays; one whom the
// configuration names counts once they are an admin here.
func TestLastAdmin(t *testing.T) {
	s := newTestStore(t)
	admins := server.Config.Permissions.Admins
	t.Cleanup(func() { server.Config.Permissions.Admins = admins })
	server.Config.Permissions.Admins = permissions.NewAdmins([]string{"root", "later"})
	for i, login := range []string{"root", "later", "bob"} {
		require.NoError(t, s.CreateUser(&model.User{Login: login, ForgeID: defaultForgeID, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint(i + 1)), Hash: login, Admin: login == "root"}))
	}
	patch := func(login string, admin bool) *testContext {
		tc := newTestContext(t, s)
		withRequest(http.MethodPatch, map[string]any{"admin": admin})(tc)
		withParam("login", login)(tc)
		PatchUser(tc.Ctx)
		return tc
	}
	remove := func(login string) *testContext {
		tc := newTestContext(t, s)
		withRequest(http.MethodDelete, nil)(tc)
		withParam("login", login)(tc)
		DeleteUser(tc.Ctx)
		tc.Ctx.Writer.WriteHeaderNow()
		return tc
	}
	// one who was added does not count until they sign in
	require.NoError(t, s.CreateUser(&model.User{Login: "added", ForgeID: defaultForgeID, Hash: "added", Admin: true}))
	for _, tc := range []*testContext{patch("root", false), remove("root")} {
		assert.Equal(t, http.StatusConflict, tc.Recorder.Code)
		assert.Contains(t, tc.Recorder.Body.String(), "root is the only admin who has signed in")
	}
	root, err := s.GetUserByLogin(defaultForgeID, "root")
	require.NoError(t, err)
	assert.True(t, root.Admin)
	assert.True(t, server.Config.Permissions.Admins.IsAdmin(root), "nothing is revoked")

	assert.Equal(t, http.StatusNoContent, remove("added").Recorder.Code, "nor are they kept")
	require.Equal(t, http.StatusOK, patch("bob", true).Recorder.Code)
	require.Equal(t, http.StatusOK, patch("root", false).Recorder.Code)
	assert.True(t, server.Config.Permissions.Admins.IsRevoked(root))
	assert.Equal(t, http.StatusConflict, patch("bob", false).Recorder.Code)
	assert.Equal(t, http.StatusNoContent, remove("root").Recorder.Code)
	assert.Equal(t, http.StatusConflict, remove("bob").Recorder.Code)
}

// TestDeleteWithLogs: with an organization, and with a user it is of alone, go the logs of
// its repos and the work of its agents; what is of others stays.
func TestDeleteWithLogs(t *testing.T) {
	for name, ofUser := range map[string]bool{"an organization": false, "a user": true} {
		t.Run(name, func(t *testing.T) {
			s, dir := newTestStore(t), t.TempDir()
			logs, err := file.NewLogStore(dir)
			require.NoError(t, err)
			services := server.Config.Services
			t.Cleanup(func() { server.Config.Services = services })
			server.Config.Services.LogStore = logs
			agents := scheduler_mocks.NewMockScheduler(t)
			server.Config.Services.Scheduler = agents

			ann := &model.User{Login: "ann", ForgeID: 1, ForgeRemoteID: "7", Hash: "ann"}
			require.NoError(t, s.CreateUser(ann))
			other := &model.Org{Name: "other", ForgeID: 1}
			require.NoError(t, s.OrgCreate(other))
			var kept, gone []*model.Step
			for i, org := range []int64{ann.OrgID, ann.OrgID, other.ID} {
				name := fmt.Sprint("r", i)
				repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name, OrgID: org, UserID: ann.ID, IsActive: i != 1}
				require.NoError(t, s.CreateRepo(repo))
				step := &model.Step{PID: 1, Name: "build"}
				require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Number: 1, Status: model.StatusSuccess}, step))
				require.NoError(t, logs.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Line: 1, Data: []byte("said")}}))
				if org == other.ID {
					kept = append(kept, step)
				} else {
					gone = append(gone, step)
				}
			}
			for _, org := range []int64{ann.OrgID, other.ID, model.IDNotSet} {
				agent := &model.Agent{Name: "a", OrgID: org, Token: fmt.Sprint("t", org)}
				require.NoError(t, s.AgentCreate(agent))
				if org == ann.OrgID {
					agents.EXPECT().KickAgentWorkers(agent.ID).Once()
				}
			}

			remove := func() (int, string) {
				tc := newTestContext(t, s)
				withRequest(http.MethodDelete, nil)(tc)
				if ofUser {
					withParam("login", "ann")(tc)
					DeleteUser(tc.Ctx)
				} else {
					org, err := s.OrgGet(ann.OrgID)
					require.NoError(t, err)
					tc.Ctx.Set("org", org)
					DeleteOrg(tc.Ctx)
				}
				return tc.Ctx.Writer.Status(), tc.Recorder.Body.String()
			}
			active := func() (active []bool) {
				repos, err := s.OrgRepoList(&model.Org{ID: ann.OrgID}, &model.ListOptionsWithAll{All: true})
				require.NoError(t, err)
				for _, repo := range repos {
					active = append(active, repo.IsActive)
				}
				return active
			}

			// nothing is touched while one of its pipelines is not over
			repos, err := s.OrgRepoList(&model.Org{ID: ann.OrgID}, &model.ListOptionsWithAll{All: true})
			require.NoError(t, err)
			runs := &model.Pipeline{RepoID: repos[1].ID, Number: 2, Status: model.StatusRunning}
			require.NoError(t, s.CreatePipeline(runs))
			code, says := remove()
			assert.Equal(t, http.StatusConflict, code)
			assert.Equal(t, "1 pipeline has not finished: cancel it first, or wait for it", says)
			assert.Equal(t, []bool{true, false}, active())
			for _, step := range gone {
				assert.NotEmpty(t, filesOf(t, dir, step))
			}
			runs.Status = model.StatusSuccess
			require.NoError(t, s.UpdatePipeline(runs))

			// what fails halfway is told, and goes on once more
			server.Config.Services.LogStore = logsStay{logs}
			code, says = remove()
			assert.Equal(t, http.StatusInternalServerError, code)
			whose, again := "Its", "it"
			if ofUser {
				whose, again = "Their", "the user"
			}
			assert.Equal(t, whose+" repositories are turned off, and deleted only in part: the store of the logs failed. Delete "+again+" once more.", says)
			assert.Equal(t, []bool{false, false}, active())
			server.Config.Services.LogStore = logs
			code, says = remove()
			require.Equal(t, http.StatusNoContent, code, says)

			_, err = s.OrgGet(ann.OrgID)
			require.ErrorIs(t, err, types.ErrRecordNotExist)
			for _, step := range gone {
				assert.Empty(t, filesOf(t, dir, step))
			}
			for _, step := range kept {
				assert.NotEmpty(t, filesOf(t, dir, step))
			}
			left, err := s.AgentList(&model.ListOptionsWithAll{All: true})
			require.NoError(t, err)
			assert.Len(t, left, 2)
		})
	}
}

// storeMeanwhile has something happen once the repos of an organization were listed.
type storeMeanwhile struct {
	store.Store
	happens func()
}

func (s *storeMeanwhile) OrgRepoList(org *model.Org, p *model.ListOptionsWithAll) ([]*model.Repo, error) {
	repos, err := s.Store.OrgRepoList(org, p)
	if happens := s.happens; happens != nil {
		s.happens = nil
		happens()
	}
	return repos, err
}

// TestDeleteOrgWhileItsReposMove: a repo that is of another organization by the time it is
// held stays with its logs; one that came meanwhile leaves all as it is.
func TestDeleteOrgWhileItsReposMove(t *testing.T) {
	services := server.Config.Services
	t.Cleanup(func() { server.Config.Services = services })
	s, dir := newTestStore(t), t.TempDir()
	logs, err := file.NewLogStore(dir)
	require.NoError(t, err)
	server.Config.Services.LogStore = logs
	from, to := &model.Org{Name: "from", ForgeID: 1}, &model.Org{Name: "to", ForgeID: 1}
	require.NoError(t, s.OrgCreate(from))
	require.NoError(t, s.OrgCreate(to))
	add := func(name string) (*model.Repo, *model.Step) {
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "from", Name: name, FullName: "from/" + name, OrgID: from.ID, IsActive: true}
		require.NoError(t, s.CreateRepo(repo))
		step := &model.Step{PID: 1, Name: "build"}
		require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Number: 1, Status: model.StatusSuccess}, step))
		require.NoError(t, logs.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Line: 1, Data: []byte("said")}}))
		return repo, step
	}
	stays, staysLog := add("stays")
	moves, movesLog := add("moves")
	remove := func(happens func()) (int, string) {
		tc := newTestContext(t, &storeMeanwhile{Store: s, happens: happens})
		withRequest(http.MethodDelete, nil)(tc)
		tc.Ctx.Set("org", from)
		DeleteOrg(tc.Ctx)
		return tc.Ctx.Writer.Status(), tc.Recorder.Body.String()
	}
	is := func(repo *model.Repo) *model.Repo {
		now, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		return now
	}

	var came *model.Repo
	code, says := remove(func() { came, _ = add("came") })
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "The repositories changed meanwhile: try again.", says)
	for _, repo := range []*model.Repo{stays, moves, came} {
		assert.True(t, is(repo).IsActive)
	}
	assert.NotEmpty(t, filesOf(t, dir, staysLog))

	code, says = remove(func() {
		require.NoError(t, s.RepoMove(moves.ID, model.RepoPlace{Owner: "to", Name: "moves", FullName: "to/moves", OrgID: to.ID}, model.ChangedBy{}))
	})
	require.Equal(t, http.StatusNoContent, code, says)
	assert.True(t, is(moves).IsActive)
	assert.NotEmpty(t, filesOf(t, dir, movesLog))
	assert.Empty(t, filesOf(t, dir, staysLog))
	for _, repo := range []*model.Repo{stays, came} {
		_, err := s.GetRepo(repo.ID)
		require.ErrorIs(t, err, types.ErrRecordNotExist)
	}
	// none is held any more
	for _, repo := range []*model.Repo{stays, moves, came} {
		webhook.LockRepo(repo.ID)()
	}
}

// storeDeletes has something happen as the organization, or the user, is deleted.
type storeDeletes struct {
	store.Store
	happens func()
	err     error
}

func (s *storeDeletes) OrgDelete(id int64, repoIDs []int64) error {
	if s.err != nil {
		return s.err
	}
	s.happens()
	return s.Store.OrgDelete(id, repoIDs)
}

func (s *storeDeletes) DeleteUser(*model.User, []int64) error { return s.err }

// TestDeleteOrgWhileARepoComesLate: one that comes once the repos of the organization were
// looked at stays with its logs, and so does the organization.
func TestDeleteOrgWhileARepoComesLate(t *testing.T) {
	for name, holds := range map[string]bool{"of none": false, "of some": true} {
		t.Run(name, func(t *testing.T) {
			services := server.Config.Services
			t.Cleanup(func() { server.Config.Services = services })
			s, dir := newTestStore(t), t.TempDir()
			logs, err := file.NewLogStore(dir)
			require.NoError(t, err)
			server.Config.Services.LogStore = logs
			from, to := &model.Org{Name: "from", ForgeID: 1}, &model.Org{Name: "to", ForgeID: 1}
			require.NoError(t, s.OrgCreate(from))
			require.NoError(t, s.OrgCreate(to))
			add := func(name string, org *model.Org) *model.Repo {
				repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: org.Name, Name: name, FullName: org.Name + "/" + name, OrgID: org.ID, IsActive: true}
				require.NoError(t, s.CreateRepo(repo))
				return repo
			}
			comes := add("comes", from)
			step := &model.Step{PID: 1, Name: "build"}
			require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: comes.ID, Number: 1, Status: model.StatusSuccess}, step))
			require.NoError(t, logs.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Line: 1, Data: []byte("said")}}))
			if holds {
				add("held", to)
			}

			tc := newTestContext(t, &storeDeletes{Store: s, happens: func() {
				require.NoError(t, s.RepoMove(comes.ID, model.RepoPlace{Owner: "to", Name: "comes", FullName: "to/comes", OrgID: to.ID}, model.ChangedBy{}))
			}})
			withRequest(http.MethodDelete, nil)(tc)
			tc.Ctx.Set("org", to)
			DeleteOrg(tc.Ctx)
			code, says := http.StatusConflict, "The repositories changed meanwhile: try again."
			if holds {
				code, says = http.StatusInternalServerError, "Its repositories are turned off, and deleted only in part: another repository came meanwhile. Delete it once more."
			}
			assert.Equal(t, code, tc.Ctx.Writer.Status())
			assert.Equal(t, says, tc.Recorder.Body.String())
			_, err = s.OrgGet(to.ID)
			require.NoError(t, err)
			is, err := s.GetRepo(comes.ID)
			require.NoError(t, err)
			assert.Equal(t, []any{true, to.ID}, []any{is.IsActive, is.OrgID})
			assert.NotEmpty(t, filesOf(t, dir, step))
		})
	}
}

// TestDeleteOrgWhileTheDatabaseFails: that the repos are turned off is told, unless there
// are none.
func TestDeleteOrgWhileTheDatabaseFails(t *testing.T) {
	s := newTestStore(t)
	org := &model.Org{Name: "acme", ForgeID: 1}
	require.NoError(t, s.OrgCreate(org))
	deletes := func() (int, string) {
		tc := newTestContext(t, &storeDeletes{Store: s, err: errors.New("gone away")})
		withRequest(http.MethodDelete, nil)(tc)
		tc.Ctx.Set("org", org)
		DeleteOrg(tc.Ctx)
		return tc.Ctx.Writer.Status(), tc.Recorder.Body.String()
	}
	code, says := deletes()
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.NotContains(t, says, "turned off")

	repo := &model.Repo{ForgeID: 1, ForgeRemoteID: "r", Owner: "acme", Name: "r", FullName: "acme/r", OrgID: org.ID, IsActive: true}
	require.NoError(t, s.CreateRepo(repo))
	code, says = deletes()
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.Equal(t, "Its repositories are turned off, and deleted only in part: the database failed. Delete it once more.", says)
	is, err := s.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.False(t, is.IsActive)
}

// TestLastAdminOnceReposAreOff: that the repos are turned off is told, not only why the user
// stays.
func TestLastAdminOnceReposAreOff(t *testing.T) {
	s := newTestStore(t)
	for i, login := range []string{"ann", "bob"} {
		require.NoError(t, s.CreateUser(&model.User{Login: login, ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint(i + 1)), Hash: login, Admin: true}))
	}
	ann, err := s.GetUserByLogin(1, "ann")
	require.NoError(t, err)
	require.NoError(t, s.OrgSetRemoteID(ann.OrgID, ann.ForgeRemoteID))
	require.NoError(t, s.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: "r", Owner: "ann", Name: "r", FullName: "ann/r", OrgID: ann.OrgID, IsActive: true}))
	tc := newTestContext(t, &storeDeletes{Store: s, err: types.ErrLastAdmin})
	withRequest(http.MethodDelete, nil)(tc)
	withParam("login", "ann")(tc)
	DeleteUser(tc.Ctx)
	assert.Equal(t, http.StatusInternalServerError, tc.Ctx.Writer.Status())
	assert.Equal(t, "Their repositories are turned off, and deleted only in part: no other admin has signed in. Delete the user once more.", tc.Recorder.Body.String())
}

// storeBegins has a pipeline begin as a repo is turned off.
type storeBegins struct {
	store.Store
	begins func()
}

func (s *storeBegins) UpdateRepo(repo *model.Repo) error {
	if begins := s.begins; begins != nil {
		s.begins = nil
		begins()
	}
	return s.Store.UpdateRepo(repo)
}

// TestDeleteOrgWhileAPipelineBegins: its repos are on again.
func TestDeleteOrgWhileAPipelineBegins(t *testing.T) {
	s := newTestStore(t)
	org := &model.Org{Name: "o", ForgeID: 1}
	require.NoError(t, s.OrgCreate(org))
	var repos []*model.Repo
	for i, name := range []string{"on", "off"} {
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name, OrgID: org.ID, IsActive: i == 0}
		require.NoError(t, s.CreateRepo(repo))
		repos = append(repos, repo)
	}
	tc := newTestContext(t, &storeBegins{Store: s, begins: func() {
		require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: repos[0].ID, Number: 1, Status: model.StatusRunning}))
	}})
	withRequest(http.MethodDelete, nil)(tc)
	tc.Ctx.Set("org", org)
	DeleteOrg(tc.Ctx)
	assert.Equal(t, http.StatusConflict, tc.Ctx.Writer.Status())
	assert.Contains(t, tc.Recorder.Body.String(), "1 pipeline has not finished")
	for i, repo := range repos {
		now, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		assert.Equal(t, i == 0, now.IsActive)
	}
}

// logsStay is a store of logs that deletes none.
type logsStay struct{ service_log.Service }

func (logsStay) LogDelete(context.Context, *model.Step) error { return errors.New("away") }

// filesOf are the files of the log of the step.
func filesOf(t *testing.T, dir string, step *model.Step) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, fmt.Sprintf("%d.*", step.ID)))
	require.NoError(t, err)
	return files
}

// TestDeleteUserOfARepoTurnedOff: a repo they had turned on, and that is off, neither counts
// as theirs nor names them once they are deleted, and another user turns it on.
func TestDeleteUserOfARepoTurnedOff(t *testing.T) {
	s := newTestStore(t)
	config := server.Config
	t.Cleanup(func() { server.Config = config })
	ann := &model.User{Login: "ann", ForgeID: 1, ForgeRemoteID: "1", Hash: "ann"}
	bob := &model.User{Login: "bob", ForgeID: 1, ForgeRemoteID: "2", Hash: "bob"}
	require.NoError(t, s.CreateUser(ann))
	require.NoError(t, s.CreateUser(bob))
	acme := &model.Org{Name: "acme", ForgeID: 1}
	require.NoError(t, s.OrgCreate(acme))
	add := func(name string) *model.Repo {
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "acme", Name: name, FullName: "acme/" + name, OrgID: acme.ID, UserID: ann.ID, IsActive: true}
		require.NoError(t, s.CreateRepo(repo))
		return repo
	}
	is := func(repo *model.Repo) *model.Repo {
		now, err := s.GetRepo(repo.ID)
		require.NoError(t, err)
		return now
	}
	on, off := add("on"), add("off")
	f := moveRepoForge(t)
	f.EXPECT().Deactivate(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	tc := newTestContext(t, s)
	withUser(ann)(tc)
	withRepo(is(off), &model.Perm{Admin: true})(tc)
	withRequest(http.MethodDelete, nil)(tc)
	DeleteRepo(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Ctx.Writer.Status())
	require.Equal(t, ann.ID, is(off).UserID)
	acting, err := s.ReposActingAs(ann.ID)
	require.NoError(t, err)
	require.Len(t, acting, 1)
	assert.Equal(t, on.ID, acting[0].ID)
	counts, err := s.RepoCountsByUser()
	require.NoError(t, err)
	assert.Equal(t, 1, counts[ann.ID].Active)

	tc = newTestContext(t, s)
	withRequest(http.MethodDelete, nil)(tc)
	withParam("login", "ann")(tc)
	DeleteUser(tc.Ctx)
	require.Equal(t, http.StatusNoContent, tc.Ctx.Writer.Status(), tc.Recorder.Body.String())
	assert.Zero(t, is(off).UserID)

	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil)
	server.Config.Services.Manager = manager
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(nil)
	f.EXPECT().Repo(mock.Anything, mock.Anything, off.ForgeRemoteID, "", "").Return(&model.Repo{
		ForgeRemoteID: off.ForgeRemoteID, Owner: "acme", Name: "off", FullName: "acme/off", Perm: &model.Perm{Admin: true},
	}, nil)
	f.EXPECT().Org(mock.Anything, mock.Anything, "acme").Return(&model.Org{Name: "acme"}, nil).Maybe()
	f.EXPECT().Activate(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	tc = newTestContext(t, s)
	withUser(bob)(tc)
	tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/repos?forge_remote_id=off", nil)
	PostRepo(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Ctx.Writer.Status(), tc.Recorder.Body.String())
	assert.Equal(t, []any{true, bob.ID}, []any{is(off).IsActive, is(off).UserID})
}
