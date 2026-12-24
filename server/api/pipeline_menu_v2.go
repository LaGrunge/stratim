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
	"mime"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// What the menus of a pipeline and of a step read of them.

// pipelineIDParam is the pipeline a request is about.
func pipelineIDParam(c *gin.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("pipeline_id: want a pipeline id")
	}
	return id, nil
}

// PipelineConfigV2 gives the config a pipeline ran with.
//
//	@Summary		Get the config of a pipeline
//	@Description	The files of the config as they were read when the pipeline was made, before jsonnet and variables:
//	@Description	of secrets they have the names only, as from_secret gives them. places are the lines the errors and
//	@Description	warnings of the pipeline are at, of those whose line is known. Of a restart, restart_of tells
//	@Description	whether it ran with the same config as the pipeline it restarts. For who may read the repo. With
//	@Description	If-None-Match and the ETag of the answer, 304 when nothing changed.
//	@Router			/v2/pipelines/{pipeline_id}/config [get]
//	@Produce		json
//	@Success		200	{object}	view.PipelineConfig
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
func PipelineConfigV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := pipelineIDParam(c)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		config, err := views.Config(v2Access(c), id)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		writeTagged(c, config, view.ETagOf(config))
	}
}

// PipelineMetadataV2 gives the metadata of a pipeline.
//
//	@Summary		Download the metadata of a pipeline
//	@Description	What the steps of the pipeline are told of it, as a file to run its workflows with on another
//	@Description	machine: `woodpecker-cli exec --metadata-file`. What is in it is between the server and the CLI
//	@Description	of the same version, no part of the API. Needs push access to the repo: 403 without it, 404
//	@Description	for who may not read the repo. Not with a bot token.
//	@Router			/v2/pipelines/{pipeline_id}/metadata [get]
//	@Produce		json
//	@Success		200	{file}		binary
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
func PipelineMetadataV2(c *gin.Context) {
	id, err := pipelineIDParam(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	pl, repo, err := pipelineForPush(c, id, "reading the metadata")
	if err != nil {
		writeV2Error(c, err)
		return
	}
	m, err := metadataOf(store.FromContext(c), repo, pl)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		writeV2Error(c, fmt.Errorf("encode the metadata: %w", err))
		return
	}
	name := sanitizeDownloadFilename(fmt.Sprintf("%s-%d-metadata.json", repo.Name, pl.Number))
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-cache")
	writeJSON(c, data)
}

// StepLogDownloadV2 gives the log of a step as a file.
//
//	@Summary		Download the log of a step
//	@Description	The log as plain text, an attachment named {repo}-{number}-{workflow}-{step}.log: each line as a
//	@Description	terminal shows it in the end, without escape sequences. It is streamed; of a step that runs it is
//	@Description	what there is by now. If it cannot be read to the end the connection is closed before the end of
//	@Description	the body, or, where that cannot be, the last line starts with "--- log truncated". For who may
//	@Description	read the log. Of a log that was deleted 404, whose message tells so.
//	@Router			/v2/steps/{step_id}/log/download [get]
//	@Produce		plain
//	@Success		200	{string}	string
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipeline logs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the step id"
//	@Param			attempt			query	int		false	"the attempt of the step, the current one by default"
func StepLogDownloadV2(c *gin.Context) {
	if err := downloadStepLogV2(c); err != nil {
		writeV2Error(c, err)
	}
}

func downloadStepLogV2(c *gin.Context) error {
	id, attempt, err := attemptParams(c)
	if err != nil {
		return err
	}
	step, err := readableStep(c.Request.Context(), c, id)
	if err != nil {
		return err
	}
	if attempt > step.Attempt {
		return view.Errorf(view.NotFound, "the step has no attempt %d", attempt)
	}
	_store := store.FromContext(c)
	pl, err := _store.GetPipeline(step.PipelineID)
	if err != nil {
		return notFoundOr(err)
	}
	repo, err := _store.GetRepo(pl.RepoID)
	if err != nil {
		return notFoundOr(err)
	}
	workflow, err := _store.WorkflowByStep(step)
	if err != nil {
		return notFoundOr(err)
	}
	name := fmt.Sprintf("%s-%d-%s-%s", repo.Name, pl.Number, workflow.Name, step.Name)
	if attempt != 0 && attempt != step.Attempt {
		past := *step
		past.Attempt = attempt
		step = &past
		name += fmt.Sprintf("-attempt-%d", attempt)
	}
	c.Header("Cache-Control", "private, no-cache")
	err = streamStepLog(c, step, name+".log", false, false)
	return logDownloadError(err)
}

// PrioritizedV2 is what a pipeline put first in the queue answers.
type PrioritizedV2 struct {
	// Moved is how many workflows of it wait first in the queue now.
	Moved int `json:"moved"`
} //	@name	Prioritized

// PrioritizePipelineV2 puts a pipeline first in the queue.
//
//	@Summary		Put a pipeline first in the queue
//	@Description	Its workflows that wait are handed to agents before all others of the server. For admins of the
//	@Description	server, in a web browser: 403 for others, and for a personal or a bot token. 409 when nothing of
//	@Description	the pipeline waits in the queue.
//	@Router			/v2/pipelines/{pipeline_id}/prioritize [post]
//	@Produce		json
//	@Success		200	{object}	PrioritizedV2
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			pipeline_id	path	int	true	"the id of the pipeline"
func PrioritizePipelineV2(c *gin.Context) {
	moved, err := prioritizeV2(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.JSON(http.StatusOK, PrioritizedV2{Moved: moved})
}

func prioritizeV2(c *gin.Context) (int, error) {
	user := session.User(c)
	if !user.Admin {
		return 0, view.Errorf(view.Forbidden, "putting a pipeline first needs an admin of the server")
	}
	id, err := pipelineIDParam(c)
	if err != nil {
		return 0, err
	}
	_store := store.FromContext(c)
	pl, err := _store.GetPipeline(id)
	if err != nil {
		return 0, notFoundOr(err)
	}
	moved, err := pipeline.Prioritize(c, _store, pl)
	switch {
	case errors.Is(err, pipeline.ErrNothingPending):
		return 0, view.Errorf(view.Conflict, "nothing of the pipeline waits in the queue")
	case errors.Is(err, &pipeline.ErrNotFound{}):
		return 0, errNotFound
	case err != nil:
		return 0, err
	}
	log.Info().Str("user", user.Login).Int64("pipeline", pl.ID).Int64("repo", pl.RepoID).Int64("number", pl.Number).
		Int("workflows", moved).Msg("a pipeline was put first in the queue")
	return moved, nil
}

// logDownloadError is why a log cannot be downloaded.
func logDownloadError(err error) error {
	switch {
	case errors.Is(err, errLogGone):
		return view.Errorf(view.NotFound, "%s", err)
	case errors.Is(err, types.ErrLogDeleted):
		return view.Errorf(view.NotFound, "the log was deleted")
	}
	return err
}
