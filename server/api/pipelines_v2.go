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
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// PipelinesV2 lists the pipelines of a repo, or of several.
//
//	@Summary		List the pipelines of repos
//	@Description	The pipelines of a repo, or of several repos merged, newest first, a page at a time: next_cursor
//	@Description	asks for the next page. The filters select the pipelines of a branch, a commit (a sha or its start),
//	@Description	a pull request (its number), of one of the statuses or events given, of an author (a login), made by
//	@Description	a cron (its name), or the pipeline with a number of the one repo given. Every repo given must be one the user can read, else
//	@Description	404. The page is as it was after the event event_id: the events after it, from /api/v2/events, bring
//	@Description	it up to date. With If-None-Match and the ETag of a page that did not change, 304.
//	@Router			/v2/pipelines [get]
//	@Produce		json
//	@Success		200	{object}	view.PipelinePage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	true	"the ids or the full names of the repos, 20 at most; may repeat or be separated by commas"
//	@Param			number			query	int		false	"the number of a pipeline, of the one repo given"
//	@Param			branch			query	string	false	"the branch, by its whole name, as the forge tells it: of a pull request, the one it goes into on GitHub, Gitea and Forgejo"
//	@Param			branch_contains	query	string	false	"a part of the name of a branch, whatever its case: the pull requests from the branches with it, and the pipelines of them that are not of a pull request"
//	@Param			commit			query	string	false	"a sha or its start, 4 hex digits at least"
//	@Param			pull_request	query	string	false	"the number of a pull request"
//	@Param			status			query	string	false	"statuses, separated by commas"
//	@Param			event			query	string	false	"events: push, pull_request, pull_request_closed, pull_request_metadata, tag, release, deployment, cron or manual; may repeat or be separated by commas"
//	@Param			cron			query	string	false	"the name of the cron that made the pipelines, e.g. perf-bench/nightly, matched whole; its case counts as the database's collation tells: MariaDB and MySQL ignore it, Postgres and SQLite do not"
//	@Param			author			query	string	false	"the login of the author, matched whole; its case counts as the database's collation tells: MariaDB and MySQL ignore it, Postgres and SQLite do not"
//	@Param			cursor			query	string	false	"the next_cursor of the page before"
//	@Param			limit			query	int		false	"pipelines on a page, 1 to 100"	default(20)
func PipelinesV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		q := view.PipelineQuery{
			Repos: queryList(c, "repo"), Branch: c.Query("branch"), Commit: c.Query("commit"),
			PullRequest: c.Query("pull_request"), Events: queryList(c, "event"), Author: c.Query("author"),
			Number: c.Query("number"), Cron: c.Query("cron"), Cursor: c.Query("cursor"),
			BranchContains: strings.TrimSpace(c.Query("branch_contains")),
		}
		for _, value := range c.QueryArray("status") {
			for status := range strings.SplitSeq(value, ",") {
				if status = strings.TrimSpace(status); status != "" {
					q.Statuses = append(q.Statuses, status)
				}
			}
		}
		if s := c.Query("limit"); s != "" {
			limit, err := strconv.Atoi(s)
			if err != nil || limit <= 0 {
				abortV2f(c, view.Invalid, "limit: want 1 to %d", view.MaxLimit)
				return
			}
			q.Limit = limit
		}
		page, err := views.Pipelines(v2Access(c), q)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.Header(EventIDHeader, strconv.FormatInt(page.EventID, 10))
		writeTagged(c, page, page.ETag())
	}
}

// PipelineV2 tells of a pipeline with its workflows and their steps.
//
//	@Summary		Get the summary of a pipeline
//	@Description	The pipeline with its workflows and their steps, as it was after the event event_id: the events
//	@Description	after it, from /api/v2/events, bring it up to date. With If-None-Match and the ETag of a summary
//	@Description	that did not change, 304.
//	@Router			/v2/pipelines/{pipeline_id} [get]
//	@Produce		json
//	@Success		200	{object}	view.PipelineSummary
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
func PipelineV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
		if err != nil || id <= 0 {
			abortV2f(c, view.Invalid, "pipeline_id: want a pipeline id")
			return
		}
		summary, err := views.Pipeline(v2Access(c), id)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.Header(EventIDHeader, strconv.FormatInt(summary.EventID, 10))
		writeTagged(c, summary, summary.ETag())
	}
}

// EventIDHeader tells the event_id of a page or summary, also with a 304:
// the client goes on from it, not from the one of what it has, which may be
// older than the events kept.
const EventIDHeader = "X-Stratim-Event-ID"

// writeTagged answers v as JSON with its ETag, or 304 to a client that has
// it already. A client asks again before it uses what it has.
func writeTagged(c *gin.Context, v any, etag string) {
	if has(c, etag) {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		writeV2Error(c, fmt.Errorf("encode an answer: %w", err))
		return
	}
	writeJSON(c, data)
}

// has answers 304 to a client that has the answer with the ETag already.
func has(c *gin.Context, etag string) bool {
	c.Header("Cache-Control", "private, no-cache")
	if etag == "" {
		return false
	}
	c.Header("ETag", etag)
	if !matches(c.GetHeader("If-None-Match"), etag) {
		return false
	}
	c.Status(http.StatusNotModified)
	return true
}

func writeJSON(c *gin.Context, data []byte) {
	c.Data(http.StatusOK, "application/json; charset=utf-8", data)
}

// matches tells whether an If-None-Match header names the ETag: one of its
// tags, compared weakly, or *.
func matches(header, etag string) bool {
	etag = strings.TrimPrefix(etag, "W/")
	for tag := range strings.SplitSeq(header, ",") {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if tag == etag || tag == "*" {
			return true
		}
	}
	return false
}
