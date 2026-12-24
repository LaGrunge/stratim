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
	"strconv"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// ReposV2 lists the repos of the user.
//
//	@Summary		List the repos of the user
//	@Description	The active repos the user has a permission on, as their forge told it, and may read; with a bot
//	@Description	token restricted to repos, only those. The repo of the newest pipeline comes first, the repos
//	@Description	without a pipeline last, by name. With If-None-Match and the ETag of a list that did not change, 304.
//	@Router			/v2/repos [get]
//	@Produce		json
//	@Success		200	{object}	view.RepoList
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			limit			query	int		false	"repos at most, 1 to 200"			default(50)
func ReposV2(views *view.Service) gin.HandlerFunc {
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
		list, err := views.Repos(v2Access(c), limit)
		if err != nil {
			writeV2Error(c, err)
			return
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
