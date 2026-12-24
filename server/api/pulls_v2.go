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
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// PullsV2 lists the open pull requests of repos with the CI of their heads.
//
//	@Summary		List the open pull requests with their CI
//	@Description	The open pull requests of the repos given, or of the user's repos (20 at most), as the server keeps
//	@Description	them, read from their forges in the background, each with the newest pipeline on its head commit and
//	@Description	the bucket its CI puts it in: fix_ci, rerun_ci, approve, running or green. Sorted by bucket, then the
//	@Description	longest waiting first. Of each it is told what it waits for and since when, and who has the move (group,
//	@Description	waiting_since, mover_role, movers), as judged when it, its review or its CI last changed. author keeps those
//	@Description	of one forge login, person those a login has to do with: the author, who has the move, owes a review or
//	@Description	awaits an answer; who may approve pipelines is not known by login. Both in any case of the letters,
//	@Description	and also as @login. number keeps those with one of the numbers; the counts are of all. A repo whose pull
//	@Description	requests were not read yet, or not for a while, is told in errors. With If-None-Match and the ETag of
//	@Description	a list that did not change, 304: synced_at alone does not change it.
//	@Router			/v2/pulls [get]
//	@Produce		json
//	@Success		200	{object}	view.PullList
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pull requests
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	false	"the ids or the full names of the repos, 20 at most; may repeat or be separated by commas"
//	@Param			author			query	string	false	"the forge login of an author"
//	@Param			person			query	string	false	"the forge login of who is the author, has the move, owes a review or awaits an answer"
//	@Param			number			query	string	false	"the numbers of the pull requests to list, 100 at most; may repeat or be separated by commas"
func PullsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		query := view.PullQuery{Repos: queryList(c, "repo"), Author: c.Query("author"), Person: c.Query("person")}
		for _, s := range queryList(c, "number") {
			number, err := strconv.ParseInt(s, 10, 64)
			if err != nil || number <= 0 {
				abortV2f(c, view.Invalid, "number: want the numbers of pull requests")
				return
			}
			query.Numbers = append(query.Numbers, number)
		}
		list, err := views.Pulls(c.Request.Context(), v2Access(c), query)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		data, etag, err := list.Encode()
		if err != nil {
			writeV2Error(c, fmt.Errorf("encode the pull requests: %w", err))
			return
		}
		c.Header(EventIDHeader, strconv.FormatInt(list.EventID, 10))
		if !has(c, etag) {
			writeJSON(c, data)
		}
	}
}

// PullV2 tells of a pull request with its pipelines across its commits.
//
//	@Summary		Get a pull request with its checks across its commits
//	@Description	A pull request with its newest 60 pipelines grouped by commit, the oldest commit first and the head
//	@Description	last, each pipeline with its workflows. state is open, closed or merged as the forge last told,
//	@Description	unknown when only its pipelines tell of it; 404 when neither does. With If-None-Match and the ETag of
//	@Description	an answer that did not change, 304: synced_at alone does not change it. The owner may hold slashes,
//	@Description	as GitLab's groups do.
//	@Router			/v2/pulls/{owner}/{name}/{number} [get]
//	@Produce		json
//	@Success		200	{object}	view.PullDetail
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pull requests
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			owner			path	string	true	"the owner of the repo"
//	@Param			name			path	string	true	"the name of the repo"
//	@Param			number			path	int		true	"the number of the pull request"
func PullV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		repo, number, ok := splitPullPath(c.Param("path"))
		if !ok {
			writeV2Error(c, view.Errorf(view.NotFound, "no pull request at this path: give the owner, the name and the number"))
			return
		}
		detail, err := views.Pull(c.Request.Context(), v2Access(c), repo, number)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.Header(EventIDHeader, strconv.FormatInt(detail.EventID, 10))
		writeTagged(c, detail, detail.ETag())
	}
}

// PeopleV2 lists who takes part in the pull requests of repos.
//
//	@Summary		List who takes part in the pull requests
//	@Description	Who worked on a pull request of the repos given, or of the user's repos (20 at most), as its author,
//	@Description	was asked for a review or gave one in the last 90 days, by login, each once; no bots and no teams. Not told is how
//	@Description	much or when. A repo whose pull requests were not all read yet is told in errors: history_reading
//	@Description	while those that ended are. With If-None-Match and the ETag of a list that did not change, 304:
//	@Description	since alone does not change it.
//	@Router			/v2/people [get]
//	@Produce		json
//	@Success		200	{object}	view.PeopleList
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pull requests
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	false	"the ids or the full names of the repos, 20 at most; may repeat or be separated by commas"
func PeopleV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, err := views.People(v2Access(c), queryList(c, "repo"))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		writeTagged(c, list, list.ETag())
	}
}

// HeadsV2 lists the default branches and crons of repos with their runs.
//
//	@Summary		List the default branches and crons with their last runs
//	@Description	One row for the default branch of each repo given, or of the user's repos (20 at most), and one for
//	@Description	each of their crons, with their last 30 runs, the oldest first: the pushes to the branch, or
//	@Description	the runs of the cron, without those a newer push stopped. state is that of the newest run that
//	@Description	ended green or red, running while the newest runs or waits, with waiting_since while it waits for an
//	@Description	agent. A cron that is off has disabled and the state none. The red rows come first, then the crons that
//	@Description	did not start, then the running, those off last. A red one has how it is broken: since which run, who is to repair it, confirmed once an earlier run since the last
//	@Description	green one failed the same step, and the pushes since then. A restart is as old as the run it restarts,
//	@Description	only newer than that one: that of an old push tells nothing of what is on the branch now.
//	@Description	With If-None-Match and the ETag of a list that did not change, 304.
//	@Router			/v2/heads [get]
//	@Produce		json
//	@Success		200	{object}	view.HeadList
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	false	"the ids or the full names of the repos, 20 at most; may repeat or be separated by commas"
func HeadsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, err := views.Heads(v2Access(c), queryList(c, "repo"))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.Header(EventIDHeader, strconv.FormatInt(list.EventID, 10))
		writeTagged(c, list, list.ETag())
	}
}

// splitPullPath splits {owner}/{name}/{number}, the owner perhaps with
// slashes of its own, into the repo's full name and the number.
func splitPullPath(path string) (repo, number string, ok bool) {
	path = strings.Trim(path, "/")
	i := strings.LastIndexByte(path, '/')
	if i < 0 {
		return "", "", false
	}
	repo, number = path[:i], path[i+1:]
	if !strings.Contains(repo, "/") || strings.HasPrefix(repo, "/") || strings.Contains(repo, "//") {
		return "", "", false
	}
	return repo, number, true
}
