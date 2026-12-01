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
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// A wait takes at most WaitMaxTimeout.
const WaitMaxTimeout = 25 * time.Minute

// A wait takes WaitDefaultTimeout without a timeout given: less than the
// minute a proxy commonly lets a request be idle.
var WaitDefaultTimeout = 50 * time.Second

// WaitPipelineV2 waits until a condition of a pipeline is met.
//
//	@Summary		Wait for a condition of a pipeline
//	@Description	Long-polls until the pipeline finished, failed, one of its steps finished, or one stalled (wrote
//	@Description	nothing to its log for longer than its stall_after), at most the timeout. done tells the condition is
//	@Description	met, or that it can no longer be (met false, e.g. a pipeline that finished without failing); a wait not
//	@Description	done, whose reason is timeout or server_stopping, may be asked again. See the documentation of
//	@Description	/api/v2/events.
//	@Router			/v2/pipelines/{pipeline_id}/wait [get]
//	@Produce		json
//	@Success		200	{object}	view.WaitResult
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Events
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
//	@Param			until			query	string	false	"finished, failed, stalled, or step:<name> (or step:<workflow>/<step>)"	default(finished)
//	@Param			timeout_s		query	int		false	"how many seconds to wait at most, at most 1500"						default(50)
func WaitPipelineV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := waitPipeline(c, views); err != nil {
			if errors.Is(err, view.ErrNoEvents) {
				abortV2f(c, view.Unavailable, "%s", err.Error())
				return
			}
			writeV2Error(c, err)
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
	if err := refuseRenamed(c, map[string]string{"timeout": "timeout_s"}); err != nil {
		return err
	}
	timeout, err := parseWaitTimeout(c.Query("timeout_s"))
	if err != nil {
		return err
	}
	access := v2Access(c)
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

// parseWaitTimeout reads a timeout in seconds.
func parseWaitTimeout(s string) (time.Duration, error) {
	if s == "" {
		return WaitDefaultTimeout, nil
	}
	seconds, err := strconv.ParseInt(s, 10, 64)
	if err != nil || seconds <= 0 || seconds > int64(WaitMaxTimeout/time.Second) {
		return 0, badRequest("timeout_s: want seconds, more than 0 and at most %d", int64(WaitMaxTimeout/time.Second))
	}
	return time.Duration(seconds) * time.Second, nil
}
