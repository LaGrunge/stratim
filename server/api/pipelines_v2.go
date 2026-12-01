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

// PipelinesV2 lists the pipelines of a repo.
//
//	@Summary		List the pipelines of a repo
//	@Description	The pipelines of a repo, newest first, a page at a time: next_cursor asks for the next page. The
//	@Description	filters select the pipelines of a branch, a commit (a sha or its start), a pull request (its number)
//	@Description	or of one of the statuses given. The page is as it was after the event event_id: the events after
//	@Description	it, from /api/v2/events, bring it up to date. With If-None-Match and the ETag of a page that did
//	@Description	not change, 304.
//	@Router			/v2/pipelines [get]
//	@Produce		json
//	@Success		200	{object}	view.PipelinePage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	true	"the id or the full name of the repo"
//	@Param			branch			query	string	false	"the branch"
//	@Param			commit			query	string	false	"a sha or its start, 4 hex digits at least"
//	@Param			pull_request	query	string	false	"the number of a pull request"
//	@Param			status			query	string	false	"statuses, separated by commas"
//	@Param			cursor			query	string	false	"the next_cursor of the page before"
//	@Param			limit			query	int		false	"pipelines on a page, 1 to 100"	default(20)
func PipelinesV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		q := view.PipelineQuery{
			Repo: c.Query("repo"), Branch: c.Query("branch"), Commit: c.Query("commit"),
			PullRequest: c.Query("pull_request"), Cursor: c.Query("cursor"),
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
	c.Header("Cache-Control", "private, no-cache")
	if etag != "" {
		c.Header("ETag", etag)
		if matches(c.GetHeader("If-None-Match"), etag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	data, err := json.Marshal(v)
	if err != nil {
		writeV2Error(c, fmt.Errorf("encode an answer: %w", err))
		return
	}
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
