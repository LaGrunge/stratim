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

// StatsV2 tells what the pipelines of repos took.
//
//	@Summary		Get what the pipelines of repos took, by days
//	@Description	The time on agents of the repos given, or of the user's repos (20 at most), by whole UTC days up to
//	@Description	yesterday: in all, by workflow, event and architecture, and the pull requests that took most; how long
//	@Description	pushes and pull requests waited for their outcome; the red pushes to the default branch; and what the
//	@Description	pipelines a newer one canceled took. Every repo given must be one the user can read, else 404. A
//	@Description	pipeline counts once it ended, on the day it was created. The lists by day and by week, and the sums,
//	@Description	are of all the days asked for; p50_s, p90_s, max_s, week_runs, count and of are of the last 7 days
//	@Description	alone, and those named prev of the 7 days before. While the pipelines from before the server counted
//	@Description	them still are counted (counting), the numbers of weeks and those named prev are null for a week not
//	@Description	all of which is counted; the others are not null for that, but of what is counted so far: those of
//	@Description	the last 7 days are of all of them once counted_since is no later than the first. Medians and
//	@Description	percentiles are within 1 %, or a second. With If-None-Match and the ETag of a report that did not
//	@Description	change, 304.
//	@Router			/v2/stats [get]
//	@Produce		json
//	@Success		200	{object}	view.StatsReport
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Statistics
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	false	"the ids or the full names of the repos, 20 at most; may repeat or be separated by commas"
//	@Param			days			query	int		false	"the days, whole weeks, 14 to 84"	default(28)
func StatsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		days, ok := statsDays(c)
		if !ok {
			return
		}
		report, err := views.Stats(v2Access(c), queryList(c, "repo"), days)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		writeTagged(c, report, report.ETag())
	}
}

// StatsStepsV2 tells what the steps of a workflow took.
//
//	@Summary		Get what the steps of a workflow took, by days
//	@Description	The steps of a workflow of a repo the user can read, those that took most first, by whole UTC days
//	@Description	up to yesterday; none for a workflow that did not run. With If-None-Match and the ETag of an answer
//	@Description	that did not change, 304.
//	@Router			/v2/stats/steps [get]
//	@Produce		json
//	@Success		200	{object}	view.StatsSteps
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Statistics
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	true	"the id or the full name of the repo"
//	@Param			workflow		query	string	true	"the name of the workflow"
//	@Param			days			query	int		false	"the days, whole weeks, 14 to 84"	default(28)
func StatsStepsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		days, ok := statsDays(c)
		if !ok {
			return
		}
		steps, err := views.StatsSteps(v2Access(c), c.Query("repo"), c.Query("workflow"), days)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		writeTagged(c, steps, steps.ETag())
	}
}

// statsDays is the days asked for, 0 for none; false once it answered that
// they are no number of days.
func statsDays(c *gin.Context) (int, bool) {
	s := c.Query("days")
	if s == "" {
		return 0, true
	}
	days, err := strconv.Atoi(s)
	if err != nil || days <= 0 {
		abortV2f(c, view.Invalid, "days: want 14 to %d, whole weeks", view.MaxStatsDays)
		return 0, false
	}
	return days, true
}
