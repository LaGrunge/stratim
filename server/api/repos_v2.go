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
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// ReposV2 lists the repos of the user.
//
//	@Summary		List the repos of the user
//	@Description	The active repos the user has a permission on, as their forge told it, and may read; with a bot
//	@Description	token restricted to repos, only those. The repo of the newest pipeline comes first, the repos
//	@Description	without a pipeline last, by name. With repo, those named instead, in that order, also one that is
//	@Description	turned off: 404 if the user may not read one of them. Each tells what the user may do there, and how
//	@Description	far that is known: the forge is not waited for. One that is named tells who may push how it stands
//	@Description	with its forge, and whose access the server uses there, as the server last found it. The rights on a
//	@Description	repo that is named are asked of the forge beside the answer when they are not fresh, for a later request.
//	@Description	With If-None-Match and the ETag of a list that did not change, 304.
//	@Router			/v2/repos [get]
//	@Produce		json
//	@Success		200	{object}	view.RepoList
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	false	"the ids or the full names of the repos, 20 at most; may repeat or be separated by commas"
//	@Param			limit			query	int		false	"repos at most, 1 to 200, without repo"	default(50)
func ReposV2(views *view.Service, renewals *session.Renewals) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := 0
		if s := c.Query("limit"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n <= 0 {
				abortV2f(c, view.Invalid, "limit: want 1 to %d", view.MaxRepoLimit)
				return
			}
			limit = n
		}
		refs := queryList(c, "repo")
		if _, given := c.GetQuery("repo"); given && len(refs) == 0 {
			abortV2f(c, view.Invalid, "repo: give the id or the full name of a repo")
			return
		}
		access := v2Access(c)
		list, err := views.Repos(access, refs, limit)
		if view.IsNotFound(err) {
			// the user may have been given access since they logged in: the answer is as
			// of a repo there is not, a later one has what the forge tells. Not with a
			// bot token
			if session.Bot(c) != nil {
				writeV2Error(c, err)
				return
			}
			if ids, err := access.Unread(refs); err != nil {
				log.Error().Err(err).Msg("cannot look up the repos whose rights to renew")
			} else {
				renewals.Repos(c, ids...)
			}
		}
		if err != nil {
			writeV2Error(c, err)
			return
		}
		if len(refs) > 0 {
			var due []int64
			for _, repo := range list.Items {
				if repo.Rights.State != perm.Fresh {
					due = append(due, repo.ID)
				}
			}
			renewals.Repos(c, due...)
		}
		writeTagged(c, list, list.ETag())
	}
}

// RepoStatesV2 tells how the repos are, each in a few words and numbers.
//
//	@Summary		Tell whether repos are green
//	@Description	One item for each repo given, or for the user's repos as /v2/repos lists them, 50 at most: whether its
//	@Description	default branch is green, whether its crons are and started, and how many pull requests are open and red.
//	@Description	Answered from what the server keeps after each event, with no request to a forge. The pull requests of a
//	@Description	repo that are not known have no numbers; errors tells why, as the list of pull requests does. With
//	@Description	If-None-Match and the ETag of a list that did not change, 304.
//	@Router			/v2/repos/state [get]
//	@Produce		json
//	@Success		200	{object}	view.RepoStateList
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	false	"the ids or the full names of the repos, 50 at most; may repeat or be separated by commas"
func RepoStatesV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, err := views.RepoStates(v2Access(c), queryList(c, "repo"))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.Header(EventIDHeader, strconv.FormatInt(list.EventID, 10))
		writeTagged(c, list, list.ETag())
	}
}

// RepoContentsV2 counts what a deletion of a repo takes with it.
//
//	@Summary		Tell what is lost with a repo
//	@Description	How many pipelines there are of the repo, and how many secrets, registries and crons were made in it: they
//	@Description	are deleted with it. Also which pipelines have not finished: it is not turned off nor deleted before. Needs admin access to the repo.
//	@Router			/v2/repos/{repo_id}/contents [get]
//	@Produce		json
//	@Success		200	{object}	view.RepoContents
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
func RepoContentsV2(c *gin.Context) {
	access := v2Access(c)
	repo, err := access.FindRepo(c.Param("repo_id"))
	if err != nil {
		writeV2Error(c, err)
		return
	}
	perm, err := session.PrincipalOf(c).Perm(c, access.Store(), session.RepoForge(repo), repo, time.Now())
	if err != nil {
		writeV2Error(c, err)
		return
	}
	if !perm.Admin {
		abortV2f(c, view.Forbidden, "only an admin of the repo is told what is lost with it")
		return
	}
	has, err := access.Store().RepoContents(repo.ID)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	left, err := access.Store().PipelinesUnfinished(repo.ID)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	unfinished := make([]view.UnfinishedPipeline, 0, len(left))
	for _, pl := range left {
		unfinished = append(unfinished, view.UnfinishedPipeline{
			ID: pl.ID, Number: pl.Number, Canceled: pl.Status == model.StatusKilled || pl.Status == model.StatusCanceled,
		})
	}
	c.JSON(http.StatusOK, view.RepoContents{
		Pipelines: has.Pipelines, Secrets: has.Secrets, Registries: has.Registries, Crons: has.Crons, Unfinished: unfinished,
	})
}
