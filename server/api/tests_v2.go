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

	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// PipelineTestsV2 tells the tests of a pipeline, as the logs of its steps
// told them.
//
//	@Summary		Get the tests of a pipeline
//	@Description	The tests each step ran, counted, and those that failed or were flaky, in the order of the steps
//	@Description	and of their logs. The logs are read shortly after each step ends; a step not read yet, or that
//	@Description	ran no tests, has none. status=all, or a list of failed, flaky, skipped and disabled, asks for
//	@Description	other results; tests that passed are only counted, and not even that where passed_unlisted: the log
//	@Description	of go test without -v lists only the tests that failed, and the counts are of those.
//	@Router			/v2/pipelines/{pipeline_id}/tests [get]
//	@Produce		json
//	@Success		200	{object}	view.TestsPage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
//	@Param			status			query	string	false	"failed,flaky by default; all, or a list of failed, flaky, skipped and disabled"
//	@Param			limit			query	int		false	"the most results, 100 by default, 1000 at most"
func PipelineTestsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
		if err != nil || id <= 0 {
			abortV2f(c, view.Invalid, "pipeline_id: want a pipeline id")
			return
		}
		testsV2(c, views, view.TestsQuery{PipelineID: id})
	}
}

// StepTestsV2 tells the tests of a step, as its log told them.
//
//	@Summary		Get the tests of a step
//	@Description	The tests the step ran, counted, and those that failed or were flaky, as GET
//	@Description	/v2/pipelines/{pipeline_id}/tests tells them for each step.
//	@Router			/v2/steps/{step_id}/tests [get]
//	@Produce		json
//	@Success		200	{object}	view.TestsPage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the id of the step"
//	@Param			status			query	string	false	"failed,flaky by default; all, or a list of failed, flaky, skipped and disabled"
//	@Param			limit			query	int		false	"the most results, 100 by default, 1000 at most"
func StepTestsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := stepIDParam(c)
		if !ok {
			return
		}
		testsV2(c, views, view.TestsQuery{StepID: id})
	}
}

func testsV2(c *gin.Context, views *view.Service, q view.TestsQuery) {
	var err error
	if q.Statuses, err = view.ParseTestStatuses(c.Query("status")); err != nil {
		writeV2Error(c, err)
		return
	}
	if s := c.Query("limit"); s != "" {
		if q.Limit, err = strconv.Atoi(s); err != nil || q.Limit <= 0 {
			abortV2f(c, view.Invalid, "limit: want a number above 0")
			return
		}
	}
	page, err := views.Tests(v2Access(c), q)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	session.SetBotAuditResolved(c, q.StepID, page.PipelineID, page.RepoID)
	writeTagged(c, page, view.ETagOf(page))
}

// StepTestHistoryV2 tells the history of a test of a step.
//
//	@Summary		Get the history of a test
//	@Description	The runs of the test of the name in the steps of the repo named as the step and its workflow, of
//	@Description	the framework (the step's first by default), up to the step, the newest first. A run is failed when a
//	@Description	subtest of the test failed, and unknown when the log does not tell whether the test ran: it lists only
//	@Description	the tests that failed, the package of the test failed whole, or the test is not among those it lists.
//	@Router			/v2/steps/{step_id}/tests/history [get]
//	@Produce		json
//	@Success		200	{object}	view.TestHistoryPage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the id of the step"
//	@Param			name			query	string	true	"the test, as the tests of the step name it"
//	@Param			framework		query	string	false	"the framework that ran the test, as its result gives it"
//	@Param			limit			query	int		false	"the most runs, 20 by default, 100 at most"
func StepTestHistoryV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := stepIDParam(c)
		if !ok {
			return
		}
		limit := 0
		if s := c.Query("limit"); s != "" {
			var err error
			if limit, err = strconv.Atoi(s); err != nil || limit <= 0 {
				abortV2f(c, view.Invalid, "limit: want a number above 0")
				return
			}
		}
		page, err := views.TestHistory(v2Access(c), id, c.Query("name"), c.Query("framework"), limit)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		session.SetBotAuditResolved(c, id, page.PipelineID, page.RepoID)
		writeTagged(c, page, view.ETagOf(page))
	}
}
