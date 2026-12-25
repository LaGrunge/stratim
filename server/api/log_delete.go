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
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/testresults"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// logDeleteTimeout is how long the deletion of a log may take: it goes on when who asked
// for it is gone.
const logDeleteTimeout = time.Minute

// testsRetryAfter is when to ask again to delete a log whose tests are not read yet.
const testsRetryAfter = 10 * time.Second

// deleteStepLog deletes the log of a step that ended, that of all its attempts, for the
// user of the request: who it was and when is kept, in the journal of the repo too, and an
// event tells of it. Its tests are read before, if they were not: testresults.ErrNotRead if
// they cannot be yet. Of one that has no lines nothing is done. One whose deletion failed
// halfway is read by nobody, and is deleted by the next call, or by the scan of the logs.
// ErrStepRuns of a step that did not end.
func deleteStepLog(c *gin.Context, repo *model.Repo, pl *model.Pipeline, step *model.Step) error {
	if !step.State.IsDone() {
		return types.ErrStepRuns
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), logDeleteTimeout)
	defer cancel()
	logs, _store := server.Config.Services.LogStore, store.FromContext(c)

	if step.LogDeleted {
		return service_log.DeleteAll(ctx, logs, step)
	}
	lines := linesOf(ctx, logs, step)
	if lines == 0 {
		return nil
	}
	if err := testresults.ReadNow(ctx, _store, logs, step); err != nil {
		return err
	}
	workflow, err := _store.WorkflowByStep(step)
	if err != nil {
		return err
	}
	entry := model.DeletedLogEntry(pl.Number, workflow.Name, step, lines)
	if err := _store.StepLogDeleted(ctx, step, repo.ID, changedBy(c), entry); err != nil {
		return err
	}
	// from here on nobody reads it, whatever is left of it
	failed := service_log.DeleteAll(ctx, logs, step)
	log.Info().Str("user", session.User(c).Login).Int64("repo", repo.ID).Int64("number", pl.Number).Int64("step", step.ID).
		Msg("the log of a step was deleted")
	if hub := server.Config.Services.Events; hub != nil {
		hub.Append(events.LogDeleted(repo, pl, workflow, step, time.Now()))
	}
	return failed
}

// linesOf counts the lines of the log in all the attempts of the step, -1 if they cannot be
// read: that does not keep a log from being deleted.
func linesOf(ctx context.Context, logs service_log.Service, step *model.Step) int {
	lines := 0
	for attempt := 1; attempt <= max(step.Attempt, 1); attempt++ {
		past := *step
		past.Attempt = attempt
		meta, err := service_log.ReadMeta(ctx, logs, &past)
		if err != nil {
			log.Warn().Err(err).Int64("step", step.ID).Msg("cannot count the lines of a log to delete")
			return -1
		}
		lines += meta.Lines
	}
	return lines
}

// goneFor is explain.GoneOf for the user of the request: without a login nobody is told who
// deleted the log.
func goneFor(c *gin.Context, step *model.Step) explain.Gone {
	gone := explain.GoneOf(step)
	if session.User(c) == nil {
		gone.DeletedBy, gone.DeletedAt = "", ""
	}
	return gone
}

// DeleteStepLogV2 deletes the log of a step.
//
//	@Summary		Delete the log of a step
//	@Description	Deletes the lines of all its attempts and what is kept of them beside: its groups and the lines of
//	@Description	its cause. The state of the step, the title of its cause, its test results and its files stay. Who
//	@Description	did it and when is told with the log from then on, by a step.log_deleted event, and in the history
//	@Description	of the settings of the repo. Needs an admin of the repo: 403 for others, 404 for who may not read it.
//	@Description	409 of a step that did not end, and, with retry_after_s, of one whose tests are not read from its log
//	@Description	yet. Not with a bot token.
//	@Router			/v2/steps/{step_id}/log [delete]
//	@Produce		json
//	@Success		204
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Pipeline logs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the step id"
func DeleteStepLogV2(c *gin.Context) {
	id, ok := stepIDParam(c)
	if !ok {
		return
	}
	if err := deleteStepLogV2(c, id); err != nil {
		writeV2Error(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func deleteStepLogV2(c *gin.Context, id int64) error {
	step, err := store.FromContext(c).StepGet(id)
	if err != nil {
		return notFoundOr(err)
	}
	pl, repo, err := pipelineForAdmin(c, step.PipelineID, "deleting a log")
	if err != nil {
		return err
	}
	err = deleteStepLog(c, repo, pl, step)
	switch {
	case errors.Is(err, types.ErrStepRuns):
		return view.Errorf(view.Conflict, "%s", err)
	case errors.Is(err, testresults.ErrNotRead):
		log.Warn().Err(err).Int64("step", id).Msg("a log is not deleted: the tests of the step are not read yet")
		return &view.Error{Kind: view.Conflict, Msg: testresults.ErrNotRead.Error(), RetryAfter: testsRetryAfter}
	}
	return notFoundOr(err)
}
