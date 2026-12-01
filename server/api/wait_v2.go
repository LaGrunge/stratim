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
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// WaitSummaryHeader carries the summary of the pipeline of a wait that
	// timed out.
	WaitSummaryHeader = "X-Stratim-Summary"
	// A wait takes at most waitMaxTimeout.
	waitMaxTimeout = 25 * time.Minute
)

// A wait takes waitDefaultTimeout without a timeout given: less than the
// minute a proxy commonly lets a request be idle.
var waitDefaultTimeout = 50 * time.Second

// WaitPipelineV2 waits until a condition of a pipeline is met.
//
//	@Summary		Wait for a condition of a pipeline
//	@Description	Long-polls until the pipeline finished, failed, or one of its steps finished, at most the timeout.
//	@Description	200 tells the condition is met, or that it can no longer be (met false, e.g. a pipeline that finished
//	@Description	without failing); 204 that the timeout passed first or the server stops, with the summary of the
//	@Description	pipeline in the X-Stratim-Summary header. See the documentation of /api/v2/events.
//	@Router			/v2/pipelines/{pipeline_id}/wait [get]
//	@Produce		json
//	@Success		200	{object}	view.WaitResult
//	@Success		204
//	@Tags			Events
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
//	@Param			until			query	string	false	"finished, failed, or step:<name> (or step:<workflow>/<step>)"						default(finished)
//	@Param			timeout			query	string	false	"how long to wait at most: seconds or a duration such as 90s or 10m, at most 25m"	default(50s)
func WaitPipelineV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := waitPipeline(c, views); err != nil {
			if code, msg, ok := v2Error(err); ok {
				c.String(code, msg)
				return
			}
			if errors.Is(err, view.ErrNoEvents) {
				c.String(http.StatusServiceUnavailable, err.Error())
				return
			}
			_ = c.AbortWithError(http.StatusInternalServerError, err)
		}
	}
}

func waitPipeline(c *gin.Context, views *view.Service) error {
	id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
	if err != nil || id <= 0 {
		return badRequest("pipeline_id: want a pipeline id")
	}
	until, err := events.ParseUntil(c.Query("until"))
	if err != nil {
		return badRequest("%v", err)
	}
	timeout, err := parseWaitTimeout(c.Query("timeout"))
	if err != nil {
		return err
	}
	access := view.NewAccess(store.FromContext(c), session.PrincipalOf(c))
	out, err := views.Wait(c.Request.Context(), access, id, view.WaitOptions{
		Until: until, Timeout: timeout, Stopping: middleware.StoppingOf(c),
	})
	if err != nil {
		return err
	}
	if out.ClientGone {
		return nil
	}

	c.Header("Cache-Control", "no-store")
	extendWriteDeadline(http.NewResponseController(c.Writer))
	if out.Result == nil {
		if out.Summary != "" {
			c.Header(WaitSummaryHeader, out.Summary)
		}
		c.Status(http.StatusNoContent)
		return nil
	}
	data, err := json.Marshal(out.Result)
	if err != nil {
		return fmt.Errorf("encode the result of a wait: %w", err)
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", data)
	if out.Trigger != nil {
		out.Trigger.Delivered(time.Now())
	}
	return nil
}

// parseWaitTimeout reads a timeout: seconds, or a duration such as 90s.
func parseWaitTimeout(s string) (time.Duration, error) {
	if s == "" {
		return waitDefaultTimeout, nil
	}
	timeout, err := time.ParseDuration(s)
	if err != nil {
		seconds, intErr := strconv.ParseInt(s, 10, 64)
		if intErr != nil {
			return 0, badRequest("timeout: want seconds or a duration such as 90s")
		}
		if seconds <= 0 || seconds > int64(waitMaxTimeout/time.Second) {
			return 0, badRequest("timeout: want more than 0 and at most %s", waitMaxTimeout)
		}
		timeout = time.Duration(seconds) * time.Second
	}
	if timeout <= 0 || timeout > waitMaxTimeout {
		return 0, badRequest("timeout: want more than 0 and at most %s", waitMaxTimeout)
	}
	return timeout, nil
}
