// Copyright 2022 Woodpecker Authors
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
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	cron_scheduler "go.woodpecker-ci.org/woodpecker/v3/server/cron"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// GetCron
//
//	@Summary	Get a cron job
//	@Router		/repos/{repo_id}/cron/{cron} [get]
//	@Produce	json
//	@Success	200	{object}	Cron
//	@Tags		Repository cron jobs
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
//	@Param		cron			path	string	true	"the cron job id"
func GetCron(c *gin.Context) {
	repo := session.Repo(c)
	id, err := strconv.ParseInt(c.Param("cron"), 10, 64)
	if err != nil {
		c.String(http.StatusBadRequest, "Error parsing cron id. %s", err)
		return
	}

	cron, err := store.FromContext(c).CronFind(repo, id)
	if err != nil {
		handleDBError(c, err)
		return
	}
	c.JSON(http.StatusOK, cron)
}

// RunCron
//
//	@Summary	Start a cron job now
//	@Router		/repos/{repo_id}/cron/{cron} [post]
//	@Produce	json
//	@Success	200	{object}	Pipeline
//	@Tags		Repository cron jobs
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
//	@Param		cron			path	string	true	"the cron job id"
//	@Param		Idempotency-Key	header	string	false	"makes the request safe to send again, at most 200 bytes"
func RunCron(keys IdempotencyKeys) gin.HandlerFunc {
	return func(c *gin.Context) {
		repo := session.Repo(c)
		_store := store.FromContext(c)
		id, err := strconv.ParseInt(c.Param("cron"), 10, 64)
		if err != nil {
			c.String(http.StatusBadRequest, "Error parsing cron id. %s", err)
			return
		}
		key := c.GetHeader(IdempotencyKeyHeader)
		if len(key) > idempotencyKeyMaxLen {
			c.String(http.StatusBadRequest, "Idempotency-Key: want at most %d bytes", idempotencyKeyMaxLen)
			return
		}
		cron, err := _store.CronFind(repo, id)
		if err != nil {
			handleDBError(c, err)
			return
		}

		var made int64
		if key == "" {
			made, err = startCron(c, cron, nil)
		} else {
			var replayed bool
			made, replayed, err = keys.Do(c.Request.Context(), _store, principalOf(session.PrincipalOf(c)), key, fmt.Sprintf("cron/%d", cron.ID),
				func(request *model.RequestKey) (int64, error) { return startCron(c, cron, request) })
			if replayed {
				c.Header("Idempotent-Replayed", "true")
			}
		}
		if _, refused := errors.AsType[*view.Error](err); refused {
			writeCronError(c, err)
			return
		}
		if failed, ok := errors.AsType[cronStartError](err); ok {
			c.String(http.StatusInternalServerError, "Error creating pipeline for cron %q. %s", cron.Name, failed)
			return
		}
		if err != nil {
			handlePipelineErr(c, err)
			return
		}
		pl, err := _store.GetPipeline(made)
		if err != nil {
			answerUnread(c, made, err)
			return
		}
		c.JSON(http.StatusOK, pl)
	}
}

// cronStartError is why the pipeline of a cron could not be made.
type cronStartError struct{ error }

// startCron makes the pipeline of a cron and tells its id.
func startCron(c *gin.Context, cron *model.Cron, request *model.RequestKey) (int64, error) {
	_store := store.FromContext(c)
	repo, newPipeline, err := cron_scheduler.CreatePipeline(c, _store, cron, time.Now().Unix())
	if errors.Is(err, &pipeline.ErrConflict{}) {
		return 0, err
	}
	if err != nil {
		return 0, cronStartError{err}
	}
	id, err := createPipelineOnce(c, repo, newPipeline, request)
	if err != nil {
		return 0, err
	}
	// it is the run the cron owed, unless the scheduler made that meanwhile
	if err := cron_scheduler.Ran(_store, cron); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Str("cron", cron.Name).Msg("cannot save that a cron ran")
	}
	return id, nil
}

// PostCron
//
//	@Summary	Create a cron job
//	@Router		/repos/{repo_id}/cron [post]
//	@Produce	json
//	@Success	200	{object}	Cron
//	@Tags		Repository cron jobs
//	@Param		Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int			true	"the repository id"
//	@Param		cronJob			body	CronPatch	true	"the new cron job"
func PostCron(c *gin.Context) {
	in := new(model.CronPatch)
	if err := c.Bind(in); err != nil {
		c.String(http.StatusBadRequest, "Error parsing request. %s", err)
		return
	}
	cron, err := createCron(c, session.Repo(c), in)
	if err != nil {
		writeCronError(c, err)
		return
	}
	c.JSON(http.StatusOK, cron)
}

// writeCronError answers a change of a cron that was refused, or failed.
func writeCronError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	if told, ok := errors.AsType[*view.Error](err); ok {
		switch told.Kind {
		case view.Invalid:
			status = http.StatusUnprocessableEntity
		case view.Conflict:
			status = http.StatusConflict
		case view.NotFound:
			status = http.StatusNotFound
		case view.Timeout, view.Overloaded:
			status = http.StatusGatewayTimeout
		}
	}
	c.String(status, "%s", err)
}

// PatchCron
//
//	@Summary	Update a cron job
//	@Router		/repos/{repo_id}/cron/{cron} [patch]
//	@Produce	json
//	@Success	200	{object}	Cron
//	@Tags		Repository cron jobs
//	@Param		Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int			true	"the repository id"
//	@Param		cron			path	string		true	"the cron job id"
//	@Param		cronJob			body	CronPatch	true	"the cron job data"
func PatchCron(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("cron"), 10, 64)
	if err != nil {
		c.String(http.StatusBadRequest, "Error parsing cron id. %s", err)
		return
	}
	in := new(model.CronPatch)
	if err := c.Bind(in); err != nil {
		c.String(http.StatusBadRequest, "Error parsing request. %s", err)
		return
	}
	cron, err := changeCron(c, session.Repo(c), id, in)
	if err != nil {
		writeCronError(c, err)
		return
	}
	c.JSON(http.StatusOK, cron)
}

// GetCronList
//
//	@Summary	List cron jobs
//	@Router		/repos/{repo_id}/cron [get]
//	@Produce	json
//	@Success	200	{array}	Cron
//	@Tags		Repository cron jobs
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
//	@Param		page			query	int		false	"for response pagination, page offset number"	default(1)
//	@Param		perPage			query	int		false	"for response pagination, max items per page"	default(50)
func GetCronList(c *gin.Context) {
	repo := session.Repo(c)
	list, err := store.FromContext(c).CronList(repo, session.Pagination(c).All())
	if err != nil {
		c.String(http.StatusInternalServerError, "Error getting cron list. %s", err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// DeleteCron
//
//	@Summary	Delete a cron job
//	@Router		/repos/{repo_id}/cron/{cron} [delete]
//	@Produce	plain
//	@Success	204
//	@Tags		Repository cron jobs
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
//	@Param		cron			path	string	true	"the cron job id"
func DeleteCron(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("cron"), 10, 64)
	if err != nil {
		c.String(http.StatusBadRequest, "Error parsing cron id. %s", err)
		return
	}
	if err := deleteCron(c, session.Repo(c), id); err != nil {
		writeCronError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// scheduleOverdueCrons has the crons of a repo that is enabled again run at
// their next times: what was due while it was off is not made up for.
func scheduleOverdueCrons(_store store.Store, repo *model.Repo, now time.Time) error {
	crons, err := _store.CronList(repo, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return err
	}
	for _, cron := range crons {
		if cron.NextExec > now.Unix() {
			continue
		}
		next, err := cron_scheduler.CalcNewNext(cron.Schedule, cron.Timezone, now)
		if err != nil {
			continue // the scheduler tells it
		}
		is := *cron
		is.NextExec = next.Unix()
		is.OweNone()
		if _, err := _store.CronSetRun(cron, &is); err != nil {
			return err
		}
	}
	return nil
}
