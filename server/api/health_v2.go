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

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// SLOReportV2
//
//	@Summary		How the server's objectives fared
//	@Description	For each objective of the server, the observations of its SLI in the last hour, up to a minute more (less while the server has run less long): how many, the share within the target, and the quantile of the objective, estimated from the histogram's buckets. An objective holds while its share within the target is at least its quantile; status is breach if one does not, no_data for one without observations. Counters tell how many times something agents mind happened in the same window (chains of ci_wait calls still answered WAIT 10 minutes after their first, ends a wait missed, calls of the MCP tools and their errors, but of a client that went away); they do not make the status.
//	@Router			/v2/health/slo [get]
//	@Produce		json
//	@Success		200	{object}	sli.Report
//	@Failure		401	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Health
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func SLOReportV2(tracker *sli.Tracker) gin.HandlerFunc {
	return func(c *gin.Context) {
		if tracker == nil {
			abortV2f(c, view.Unavailable, "the objectives are not tracked")
			return
		}
		c.JSON(http.StatusOK, tracker.Report())
	}
}
