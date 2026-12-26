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
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// cancelReasonMaxLen is the longest reason of a cancel.
const cancelReasonMaxLen = 200

// CancelRequest is what cancels a pipeline over /api/v2.
type CancelRequest struct {
	// Reason is recorded in the audit of a call made with a bot token.
	Reason string `json:"reason"`
	// Again stops what a canceled pipeline still runs, the after of its steps and its
	// finalizers. Without it a pipeline canceled meanwhile is left to finish.
	Again bool `json:"again"`
} //	@name	CancelRequest

// CancelPipelineV2
//
//	@Summary		Cancel a pipeline
//	@Description	Cancels a pending, running or blocked pipeline and answers with it. Needs push access to the repo; a
//	@Description	bot token needs the restart scope and the repo among those it may use. The body is optional. A
//	@Description	pipeline that finished already is not canceled: 409, so a cancel sent again answers 409 once the
//	@Description	first one took. Of a canceled pipeline whose workflows still run the after of a step or their
//	@Description	finalizers, one with again stops those too: until in the after of a step tells how long that may go on.
//	@Description	waited_for_by of the answer names the restarts that took over its workflows that had not
//	@Description	ended: they do not pass now.
//	@Router			/v2/pipelines/{pipeline_id}/cancel [post]
//	@Produce		json
//	@Success		200	{object}	view.PipelineSummary
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int				true	"the id of the pipeline"
//	@Param			request			body	CancelRequest	false	"why"
func CancelPipelineV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		summary, err := cancelPipelineV2(c, views)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.JSON(http.StatusOK, summary)
	}
}

// cancelPipelineV2 cancels the pipeline of the request as its user.
func cancelPipelineV2(c *gin.Context, views *view.Service) (*view.PipelineSummary, error) {
	id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
	if err != nil || id <= 0 {
		return nil, badRequest("pipeline_id: want a pipeline id")
	}
	var req CancelRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		return nil, badRequest("body: %s", err)
	}
	// a refused reason is not recorded
	if len(req.Reason) > cancelReasonMaxLen {
		return nil, badRequest("reason: want at most %d bytes", cancelReasonMaxLen)
	}
	session.SetBotAuditReason(c, req.Reason)
	return cancelPipelineV2Core(c, views, id, req.Reason, req.Again)
}

// cancelPipelineV2Core cancels the pipeline as the user of the request, over
// API v2 and MCP alike; the reason is checked, not recorded: the caller
// records it.
func cancelPipelineV2Core(c *gin.Context, views *view.Service, id int64, reason string, again bool) (*view.PipelineSummary, error) {
	if len(reason) > cancelReasonMaxLen {
		return nil, badRequest("reason: want at most %d bytes", cancelReasonMaxLen)
	}
	pl, repo, err := pipelineForPush(c, id, "canceling")
	if err != nil {
		return nil, err
	}
	if pl.Status == model.StatusKilled && !again {
		return nil, view.Errorf(view.Conflict, "the pipeline was canceled already: a cancel with again stops the finishing steps that still run")
	}
	// who waits for what the cancel stops is told as of before it
	before, err := views.Pipeline(v2Access(c), pl.ID)
	if err != nil {
		return nil, err
	}
	end, ok := pipeline.WorkflowEndFromContext(c)
	if !ok {
		return nil, errors.New("api: no workflow end to cancel with")
	}
	_store := store.FromContext(c)
	by := session.PrincipalOf(c)
	info := &model.CancelInfo{CanceledByUser: by.User.Login}
	if by.Bot != nil {
		info.CanceledByToken = by.Bot.Name
	}
	// the cancel does not ask the forge: none is looked up for it
	err = pipeline.Cancel(c, nil, _store, end, repo, by.User, pl, info)
	switch {
	case errors.Is(err, &pipeline.ErrBadRequest{}):
		return nil, notCancelable(pl.Status)
	case errors.Is(err, &pipeline.ErrNotFound{}):
		return nil, view.Errorf(view.NotFound, "%s", err)
	case err != nil:
		return nil, err
	}
	// the pipeline may have ended between its read and the cancel's claim
	// of it: the cancel then changed nothing
	fresh, err := _store.GetPipeline(pl.ID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	if err := canceledOrConflict(fresh); err != nil {
		return nil, err
	}
	sum, err := views.Pipeline(v2Access(c), pl.ID)
	if err != nil {
		return nil, err
	}
	sum.WaitedForBy = before.WaitedForBy
	if pl.Status == model.StatusKilled {
		afterStopped(sum)
	}
	return sum, nil
}

// afterStopped tells no time until which the after of a step goes on: a second cancel
// stops each.
func afterStopped(sum *view.PipelineSummary) {
	for _, w := range sum.Workflows {
		for _, s := range w.Steps {
			if s.After != nil {
				s.After.Until = ""
			}
		}
	}
}

// canceledOrConflict is nil when the pipeline, read after a cancel, is
// canceled as pipeline.Cancel writes it (canceled, or killed), else the
// conflict that tells the status it ended in.
func canceledOrConflict(p *model.Pipeline) error {
	if p.Status == model.StatusKilled || p.Status == model.StatusCanceled {
		return nil
	}
	return notCancelable(p.Status)
}

// notCancelable is the conflict of a cancel of a pipeline in the status.
func notCancelable(status model.StatusValue) error {
	return view.Errorf(view.Conflict, "the pipeline is %s: only a pending, running or blocked pipeline can be canceled", status)
}
