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

package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// serverAdmin tells whether the user administers the server; the request is answered
// if not.
func serverAdmin(c *gin.Context) bool {
	if session.User(c).Admin {
		return true
	}
	abortV2f(c, view.Forbidden, "only an admin of the server may do that")
	return false
}

func writeOwn(c *gin.Context, is any, err error) {
	if err != nil {
		writeV2Error(c, notFoundOr(err))
		return
	}
	noStore(c)
	c.JSON(http.StatusOK, is)
}

// UsersV2 lists the users of the server.
//
//	@Summary		The users of the server
//	@Description	All users, with who administers the server and why, for how many repos the server uses their access to
//	@Description	the forge, and how many bot tokens they have. For admins of the server, not with a bot token.
//	@Router			/v2/users [get]
//	@Produce		json
//	@Success		200	{object}	view.UserList
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Users
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func UsersV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !serverAdmin(c) {
			return
		}
		list, err := views.Users(v2Access(c), server.Config.Permissions.Admins, server.Config.Permissions.Open)
		writeOwn(c, list, err)
	}
}

// UserContentsV2 tells what hangs on a user.
//
//	@Summary		Tell what hangs on a user
//	@Description	The repos the server uses their access to the forge for: no pipelines start there once the user is
//	@Description	deleted, until it uses that of another. And the organization that is deleted with them, with how much is of
//	@Description	it. For admins of the server, not with a bot token.
//	@Router			/v2/users/{user_id}/contents [get]
//	@Produce		json
//	@Success		200	{object}	view.UserContents
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Users
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			user_id			path	int		true	"the id of the user"
func UserContentsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !serverAdmin(c) {
			return
		}
		if id, ok := settingsID(c, "user_id"); ok {
			is, err := views.UserContents(v2Access(c), id)
			writeOwn(c, is, err)
		}
	}
}

// OrgContentsV2 tells what is lost with an organization.
//
//	@Summary		Tell what is lost with an organization
//	@Description	How many repos it has, with how many pipelines, and how many secrets, registries and agents of its own; and
//	@Description	which pipelines are not over: it is not deleted before they are. For admins of the server, who alone may
//	@Description	delete it; not with a bot token.
//	@Router			/v2/orgs/{org_id}/contents [get]
//	@Produce		json
//	@Success		200	{object}	view.OrgContents
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Organizations
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int		true	"the id of the organization"
func OrgContentsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !serverAdmin(c) {
			return
		}
		id, ok := settingsID(c, "org_id")
		if !ok {
			return
		}
		org, err := store.FromContext(c).OrgGet(id)
		if err != nil {
			writeOwn(c, nil, err)
			return
		}
		is, err := views.OrgContents(v2Access(c), org)
		writeOwn(c, is, err)
	}
}

// ServerOrgsV2 lists the organizations of the server.
//
//	@Summary		The organizations of the server
//	@Description	All organizations but those of users, with how many repos each has here. For admins of the server, not
//	@Description	with a bot token.
//	@Router			/v2/server/orgs [get]
//	@Produce		json
//	@Success		200	{object}	view.ServerOrgList
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Organizations
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func ServerOrgsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !serverAdmin(c) {
			return
		}
		list, err := views.ServerOrgs(v2Access(c))
		writeOwn(c, list, err)
	}
}

// ServerReposV2 lists the repos of the server.
//
//	@Summary		The repos of the server
//	@Description	All repos, those turned off too: how each stands with its forge, as the server last found it, and whose
//	@Description	access to the forge the server uses for it. For admins of the server, not with a bot token.
//	@Router			/v2/server/repos [get]
//	@Produce		json
//	@Success		200	{object}	view.ServerRepoList
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func ServerReposV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !serverAdmin(c) {
			return
		}
		list, err := views.ServerRepos(v2Access(c))
		writeOwn(c, list, err)
	}
}

// ActsAs names the user whose access to the forge the server is to use for a repo.
type ActsAs struct {
	UserID int64 `json:"user_id"`
} //	@name	ActsAs

// RepoActsAsV2 has the server use the access of another user to the forge for a repo.
//
//	@Summary		Hand a repo over to another user
//	@Description	The server uses the access of that user to the forge for the repo from now on: to read its config, to tell
//	@Description	how its pipelines went, and for its webhook. They have signed in here, and administer the repo on the forge,
//	@Description	which is asked: 409 with the reason if not. It is written to the history of the settings of the repo. For
//	@Description	admins of the server, not with a bot token.
//	@Router			/v2/repos/{repo_id}/acts-as [put]
//	@Accept			json
//	@Produce		json
//	@Success		204
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
//	@Param			to				body	ActsAs	true	"the user"
func RepoActsAsV2(c *gin.Context) {
	if !serverAdmin(c) {
		return
	}
	id, ok := settingsID(c, "repo_id")
	if !ok {
		return
	}
	var to ActsAs
	if err := strictBody(c, &to); err != nil {
		writeV2Error(c, err)
		return
	}
	_store := store.FromContext(c)
	repo, err := _store.GetRepo(id)
	if err != nil {
		writeV2Error(c, notFoundOr(err))
		return
	}
	user, err := _store.GetUser(to.UserID)
	if errors.Is(err, types.ErrRecordNotExist) {
		err = view.InvalidError("user_id: there is no such user")
	}
	if err == nil {
		err = handOver(c, repo, user)
	}
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
