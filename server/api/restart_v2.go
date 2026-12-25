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
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// restartReasonMaxLen is the longest reason of a restart.
const restartReasonMaxLen = 200

// RestartRequest is what restarts a pipeline over /api/v2.
type RestartRequest struct {
	// FailedOnly restarts only the failed workflows and those depending on
	// them.
	FailedOnly bool `json:"failed_only"`
	// Run are steps to run though they passed, of a restart with failed_only: each by
	// its ref in the restart plan, or for all it fits by its name or as workflow/step.
	Run []string `json:"run"`
	// FromStart runs the failed workflows from the start, though steps of them passed.
	FromStart bool `json:"from_start"`
	// PlanKey is the key of a restart plan: the restart does what that told, or
	// nothing. The plan was made with the same run.
	PlanKey string `json:"plan_key"`
	// Reason is recorded in the audit of a call made with a bot token.
	Reason string `json:"reason"`
} //	@name	RestartRequest

// RestartPipelineV2
//
//	@Summary		Restart a pipeline
//	@Description	Creates a new pipeline out of the pipeline, or only out of its failed workflows and those depending on
//	@Description	them, and answers with it. Needs push access to the repo; a bot token needs the restart scope and the
//	@Description	repo among those it may use. The body is optional. A request sent again with the same Idempotency-Key
//	@Description	within an hour answers with the pipeline the first one made instead of making another; the key is kept
//	@Description	with the pipeline, per user and bot token. A pipeline whose config selects none of its workflows
//	@Description	any more is not made: 409. If its failed workflows were restarted before, failed_only restarts those that
//	@Description	failed since, and takes the others over from the newest restart: 409 if none did. Out of a pipeline
//	@Description	that waited for an approval nobody gave, as it was declined or canceled, all of it is restarted, and
//	@Description	waits for the approval again; with a bot token that is refused: 403. A restart of a deployment asks what a
//	@Description	deployment asks: 403 with a bot token, 409 if the repo allows none. With failed_only a
//	@Description	workflow goes on from the steps that did not pass: those that passed are credited, if the steps to run name
//	@Description	their inputs, else it runs from the start, as with from_start; the answer tells which, per workflow. With the
//	@Description	key of a restart plan it does what the plan told, or answers 409 with the plan of now.
//	@Router			/v2/pipelines/{pipeline_id}/restart [post]
//	@Produce		json
//	@Success		201	{object}	view.PipelineSummary
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			Idempotency-Key	header	string			false	"makes the request safe to send again, at most 200 bytes"
//	@Param			pipeline_id		path	int				true	"the id of the pipeline"
//	@Param			request			body	RestartRequest	false	"what to restart"
func RestartPipelineV2(views *view.Service, keys IdempotencyKeys) gin.HandlerFunc {
	return func(c *gin.Context) {
		summary, err := restartPipelineV2(c, views, keys)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		if summary != nil {
			c.JSON(http.StatusCreated, summary)
		}
	}
}

// restartPipelineV2 restarts the pipeline of the request; nil, nil when
// it answered the request already.
func restartPipelineV2(c *gin.Context, views *view.Service, keys IdempotencyKeys) (*view.PipelineSummary, error) {
	id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
	if err != nil || id <= 0 {
		return nil, badRequest("pipeline_id: want a pipeline id")
	}
	var req RestartRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		return nil, badRequest("body: %s", err)
	}
	// a refused reason is not recorded
	if len(req.Reason) > restartReasonMaxLen {
		return nil, badRequest("reason: want at most %d bytes", restartReasonMaxLen)
	}
	session.SetBotAuditReason(c, req.Reason)
	key := c.GetHeader(IdempotencyKeyHeader)
	if len(key) > idempotencyKeyMaxLen {
		return nil, badRequest("Idempotency-Key: want at most %d bytes", idempotencyKeyMaxLen)
	}
	once := func(*model.Pipeline, *model.Repo) (string, int64, error) { return key, 0, nil }
	summary, replayed, err := restartPipelineV2Core(c, views, keys, id, req, once, idempotencyKeyTTL)
	if replayed {
		c.Header("Idempotent-Replayed", "true")
	}
	return summary, err
}

// restartPipelineV2Core restarts the pipeline with the id as the user of the
// request, unless once names the pipeline an earlier request made, and at most
// once for the idempotency key it gives, if any, which is kept for ttl: replayed
// tells the pipeline is the one an earlier request made.
func restartPipelineV2Core(c *gin.Context, views *view.Service, keys IdempotencyKeys, id int64, req RestartRequest,
	once func(*model.Pipeline, *model.Repo) (key string, made int64, _ error), ttl time.Duration,
) (
	summary *view.PipelineSummary, replayed bool, err error,
) {
	if len(req.Reason) > restartReasonMaxLen {
		return nil, false, badRequest("reason: want at most %d bytes", restartReasonMaxLen)
	}
	if err := req.check(); err != nil {
		return nil, false, err
	}
	pl, repo, err := pipelineForPush(c, id, "restarting")
	if err != nil {
		return nil, false, err
	}
	if session.Bot(c) != nil && pipeline.NeverApproved(pl) {
		return nil, false, view.Errorf(view.Forbidden, "a bot token cannot restart a pipeline that nobody approved. %s "+
			"Somebody who may push to the repo has to approve it, or to restart and approve it", view.ApprovalReason(pl.Approval.RequiredFor))
	}
	// before the key, which would answer with the one made when it was allowed
	if err := view.RestartOfDeployment(store.FromContext(c), repo, pl, session.Bot(c)); err != nil {
		return nil, false, err
	}
	key, newID, err := once(pl, repo)
	if err != nil {
		return nil, false, err
	}
	_store := store.FromContext(c)
	principal := session.PrincipalOf(c)

	restarted := func(request *model.RequestKey) (int64, error) {
		pl.Request = request
		owner, err := _store.GetUser(repo.UserID)
		if err != nil {
			return 0, err
		}
		restart := pipeline.Restart
		if req.FailedOnly {
			restart = restartFailed(pipeline.FailedRestart{Run: req.Run, FromStart: req.FromStart, PlanKey: req.PlanKey})
		}
		p, err := restartPipelineAs(c, owner, repo, pl, restartRequest{envs: make(map[string]string)}, restart)
		switch {
		case errors.Is(err, pipeline.ErrFiltered):
			return 0, view.Errorf(view.Conflict, "the config of the pipeline selects none of its workflows any more")
		case err != nil:
			return 0, restartRefused(c, views, repo, err)
		}
		return p.ID, nil
	}
	switch {
	case newID != 0:
		replayed = true
	case key == "":
		newID, err = restarted(nil)
	default:
		fingerprint := fmt.Sprintf("%d/%t/%t/%s/%q", pl.ID, req.FailedOnly, req.FromStart, req.PlanKey, req.Run)
		newID, replayed, err = keys.DoWithin(c.Request.Context(), _store, principalOf(principal), key, fingerprint, ttl, restarted)
	}
	if err != nil {
		return nil, replayed, err
	}
	summary, err = madePipeline(c, views, newID)
	return summary, replayed, err
}

// madePipeline tells of the pipeline a request made. One that cannot be read is made all
// the same, so that is no failure of the request, which would be made anew.
func madePipeline(c *gin.Context, views *view.Service, id int64) (*view.PipelineSummary, error) {
	summary, err := views.Pipeline(v2Access(c), id)
	if err == nil {
		return summary, nil
	}
	if _, told := errors.AsType[*view.Error](err); told {
		return nil, err
	}
	log.Error().Err(err).Int64("pipeline_id", id).Msg("cannot read the pipeline a request made")
	e := view.Errorf(view.Timeout, "the new pipeline is made, and could not be read: send it again with the same Idempotency-Key")
	e.PipelineID = id
	return nil, e
}

// check refuses what does not go together.
func (r *RestartRequest) check() error {
	switch {
	case len(r.Run) > maxStepWishes:
		return badRequest("run: want at most %d steps", maxStepWishes)
	case !r.FailedOnly && len(r.Run) > 0:
		return badRequest("run: only with failed_only: a restart of all runs every step")
	case !r.FailedOnly && r.FromStart:
		return badRequest("from_start: only with failed_only: a restart of all runs every step")
	case !r.FailedOnly && r.PlanKey != "":
		return badRequest("plan_key: only with failed_only: a plan is of the failed workflows")
	case r.FromStart && len(r.Run) > 0:
		return badRequest("run: not with from_start, which runs every step")
	}
	return nil
}

// restartRefused is the error of a restart as API v2 tells it: with the plan of now, if
// that is not the one the restart was to do.
func restartRefused(c *gin.Context, views *view.Service, repo *model.Repo, err error) error {
	changed, ok := errors.AsType[*pipeline.ErrPlanChanged](err)
	if !ok {
		return restartError(err)
	}
	plan, err := estimatedPlan(views, v2Access(c), repo, changed.Plan)
	if err != nil {
		return err
	}
	return &view.Error{Kind: view.Conflict, Msg: changed.Error(), Plan: plan}
}

// conflictError tells a restart that conflicts, and whether to ask again.
func conflictError(err error) error {
	e := view.Errorf(view.Conflict, "%s", err)
	if c, ok := errors.AsType[*pipeline.ErrConflict](err); ok {
		e.RetryAfter, e.PipelineID = c.RetryAfter, c.PipelineID
	}
	return e
}

// pipelineForPush reads the pipeline with the id and its repo for a write
// that needs push access to the repo, such as a restart or a cancel, named
// by doing ("restarting"): not found when the user of the request may not
// pull from the repo, forbidden when they may not push to it.
func pipelineForPush(c *gin.Context, id int64, doing string) (*model.Pipeline, *model.Repo, error) {
	pl, repo, perm, err := pipelineForPull(c, id)
	if err != nil {
		return nil, nil, err
	}
	if !perm.Push && session.PermNeedsSync(session.User(c), repo, perm, time.Now()) {
		return nil, nil, awayError("%s needs push access to the repo, and its forge does not tell now whether you have it", doing)
	}
	if !perm.Push {
		return nil, nil, view.Errorf(view.Forbidden, "%s needs push access to the repo", doing)
	}
	return pl, repo, nil
}

// pipelineForAdmin is pipelineForPush for a write that needs an admin of the repo.
func pipelineForAdmin(c *gin.Context, id int64, doing string) (*model.Pipeline, *model.Repo, error) {
	pl, repo, perm, err := pipelineForPull(c, id)
	switch {
	case err != nil:
		return nil, nil, err
	case perm.Admin:
		return pl, repo, nil
	case session.PermNeedsSync(session.User(c), repo, perm, time.Now()):
		return nil, nil, awayError("%s needs an admin of the repo, and its forge does not tell now whether you are one", doing)
	}
	return nil, nil, view.Errorf(view.Forbidden, "%s needs an admin of the repo", doing)
}

// pipelineForPull reads the pipeline with the id, its repo and what the user of the
// request may do there: not found when they may not pull from it.
func pipelineForPull(c *gin.Context, id int64) (*model.Pipeline, *model.Repo, *model.Perm, error) {
	_store := store.FromContext(c)
	pl, err := _store.GetPipeline(id)
	if err != nil {
		return nil, nil, nil, notFoundOr(err)
	}
	repo, err := _store.GetRepo(pl.RepoID)
	if err != nil {
		return nil, nil, nil, notFoundOr(err)
	}
	perm, err := session.PrincipalOf(c).Perm(c, _store, session.RepoForge(repo), repo, time.Now())
	if err != nil {
		return nil, nil, nil, err
	}
	if !perm.Pull {
		return nil, nil, nil, errNotFound
	}
	return pl, repo, perm, nil
}

// principalOf names the user and bot token of a request, whose idempotency
// keys are theirs.
func principalOf(p session.Principal) string {
	var userID, botID int64
	if p.User != nil {
		userID = p.User.ID
	}
	if p.Bot != nil {
		botID = p.Bot.ID
	}
	return fmt.Sprintf("%d/%d", userID, botID)
}
