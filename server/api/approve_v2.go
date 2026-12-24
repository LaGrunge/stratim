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
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// awayRetryAfter is when to ask again for what the forge did not answer.
const awayRetryAfter = 30 * time.Second

// ApprovalsV2 lists the pipelines the user is to approve or decline.
//
//	@Summary		List the pipelines that wait for your approval
//	@Description	The pipelines that wait for an approval in the repos given, or in all of the user's, where the user
//	@Description	may push, that waiting longest first, 100 at most of the total. Those that cannot be approved any more are
//	@Description	left out: a newer pipeline took their place, or a newer commit of the pull request. asking names the repos of which the server does not know now whether the user may push to them: it asks
//	@Description	the forge, so ask again. Not for a bot token.
//	@Router			/v2/approvals [get]
//	@Produce		json
//	@Success		200	{object}	view.ApprovalList
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo			query	string	false	"the ids or the full names of the repos, 20 at most; may repeat or be separated by commas"
func ApprovalsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, err := views.Approvals(v2Access(c), queryList(c, "repo"))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.Header(EventIDHeader, strconv.FormatInt(list.EventID, 10))
		writeTagged(c, list, list.ETag())
	}
}

// ApprovePipelineV2
//
//	@Summary		Approve a pipeline
//	@Description	Lets a blocked pipeline run, and answers with it. Needs push access to the repo; a bot token cannot
//	@Description	approve. Of several requests at once one wins: the others answer 409, which tells what became of the
//	@Description	pipeline, but one by the user who approved it, which answers as the first did. 409 too for one whose
//	@Description	place a newer pipeline took, or whose commit is not the newest of its pull request any more. When the forge cannot be asked what it takes the answer is 503 with
//	@Description	retry_after_s, and the pipeline waits on.
//	@Router			/v2/pipelines/{pipeline_id}/approve [post]
//	@Produce		json
//	@Success		200	{object}	view.PipelineSummary
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
func ApprovePipelineV2(views *view.Service) gin.HandlerFunc {
	return decidePipelineV2(views, "approving", pipeline.Approve)
}

// DeclinePipelineV2
//
//	@Summary		Decline a pipeline
//	@Description	Ends a blocked pipeline, which does not run, and answers with it. Needs push access to the repo; a
//	@Description	bot token cannot decline. Of several requests at once one wins, as when it is approved.
//	@Router			/v2/pipelines/{pipeline_id}/decline [post]
//	@Produce		json
//	@Success		200	{object}	view.PipelineSummary
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
func DeclinePipelineV2(views *view.Service) gin.HandlerFunc {
	return decidePipelineV2(views, "declining", pipeline.Decline)
}

// decide is pipeline.Approve or pipeline.Decline.
type decide func(context.Context, store.Store, *model.Pipeline, *model.User, *model.Repo) (*model.Pipeline, error)

func decidePipelineV2(views *view.Service, doing string, decide decide) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
		if err != nil || id <= 0 {
			writeV2Error(c, badRequest("pipeline_id: want a pipeline id"))
			return
		}
		pl, repo, err := pipelineForPush(c, id, doing)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		user := session.User(c)
		now, err := decide(c, store.FromContext(c), pl, user, repo)
		if errors.Is(err, &pipeline.ErrConflict{}) && now != nil && now.Reviewer == user.Login &&
			now.CancelInfo == nil && (now.Status == model.StatusDeclined) == (doing == "declining") {
			err = nil // they did so already: sent again, or pressed twice
		}
		if err != nil {
			writeV2Error(c, decideError(err))
			return
		}
		summary, err := views.Pipeline(v2Access(c), pl.ID)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.JSON(http.StatusOK, summary)
	}
}

func decideError(err error) error {
	if away, ok := errors.AsType[*pipeline.ErrUnavailable](err); ok {
		return unavailable(away)
	}
	switch {
	case errors.Is(err, &pipeline.ErrConflict{}):
		return conflictError(err)
	case errors.Is(err, &pipeline.ErrNotFound{}):
		return view.Errorf(view.NotFound, "%s", err)
	}
	return notFoundOr(err)
}

// unavailable is what did not answer, as API v2 tells it.
func unavailable(away *pipeline.ErrUnavailable) error {
	return &view.Error{Kind: view.Unavailable, Msg: away.Msg, RetryAfter: away.RetryAfter}
}

// awayError is a request that takes what the forge, or another service, does not
// tell now.
func awayError(format string, args ...any) error {
	e := view.Errorf(view.Unavailable, format, args...)
	e.RetryAfter = awayRetryAfter
	return e
}
