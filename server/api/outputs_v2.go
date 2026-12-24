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
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// OutputsReader lets requests for outputs through: of a user or a bot token
// only, or with public of anybody, who then may read those of public repos.
func OutputsReader(public bool) gin.HandlerFunc {
	if public {
		return func(*gin.Context) {}
	}
	return session.MustUser()
}

// PipelineOutputsV2 tells the outputs of the steps of a pipeline.
//
//	@Summary		Get the outputs of a pipeline
//	@Description	The files its steps declare to keep, each output with what became of it: of every attempt
//	@Description	of the steps, by step and attempt, in the order of the config. Those of the steps a restart credits
//	@Description	come first, each with the pipeline_number of the run it passed in. Those of the workflows that a
//	@Description	restart of the failed ones took over are not among them: taken_over tells the pipelines that have them.
//	@Router			/v2/pipelines/{pipeline_id}/outputs [get]
//	@Produce		json
//	@Success		200	{object}	view.OutputsPage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			pipeline_id		path	int		true	"the id of the pipeline"
func PipelineOutputsV2(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
	if err != nil || id <= 0 {
		abortV2f(c, view.Invalid, "pipeline_id: want a pipeline id")
		return
	}
	pipeline, err := readablePipeline(c.Request.Context(), c, id, 0)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	_store, now := store.FromContext(c), time.Now()
	credited, err := creditedOutputs(_store, pipeline, now)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	rows, err := _store.OutputsOfPipeline(id)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	takenOver, err := takenOverFiles(_store, pipeline, now)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	writeOutputs(c, view.OutputsPage{Outputs: append(credited, outputsAt(rows, now)...), TakenOver: takenOver})
}

// creditedOutputs are those of the steps the pipeline has of the runs they passed in.
func creditedOutputs(s store.Store, pipeline *model.Pipeline, now time.Time) ([]view.OutputSummary, error) {
	workflows, err := s.WorkflowList(pipeline)
	if err != nil {
		return nil, err
	}
	var ids []int64
	numbers := make(map[int64]int64) // of their pipelines, by step
	for _, w := range workflows {
		for _, step := range w.ReusedSteps {
			ids = append(ids, step.StepID)
			numbers[step.StepID] = step.PipelineNumber
		}
	}
	rows, err := s.OutputsOfSteps(ids)
	if err != nil {
		return nil, err
	}
	outputs := outputsAt(rows, now)
	for i := range outputs {
		outputs[i].PipelineNumber = numbers[outputs[i].StepID]
	}
	return outputs, nil
}

// takenOverFiles counts the files of the workflows the pipeline took over.
func takenOverFiles(s store.OutputStore, pipeline *model.Pipeline, now time.Time) ([]view.TakenOverFiles, error) {
	var ids []int64
	for _, r := range pipeline.ReusedWorkflows {
		if r.WorkflowID > 0 {
			ids = append(ids, r.WorkflowID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	counts, err := s.OutputsOfWorkflows(ids, now.Unix())
	if err != nil {
		return nil, err
	}
	var files []view.TakenOverFiles
	for _, r := range pipeline.ReusedWorkflows {
		i := slices.IndexFunc(counts, func(n *model.WorkflowFiles) bool { return n.WorkflowID == r.WorkflowID })
		if i >= 0 {
			files = append(files, view.TakenOverFiles{
				Workflow: r.Name, WorkflowID: r.WorkflowID, PipelineNumber: r.PipelineNumber, Count: counts[i].Files, Size: counts[i].Size,
			})
		}
	}
	return files, nil
}

// StepOutputsV2 tells the outputs of a step.
//
//	@Summary		Get the outputs of a step
//	@Description	The files the step declares to keep, each output with what became of it. An attempt that waits for
//	@Description	an agent has none yet: what an earlier one kept is told by its number.
//	@Router			/v2/steps/{step_id}/outputs [get]
//	@Produce		json
//	@Success		200	{object}	view.OutputsPage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the id of the step"
//	@Param			attempt			query	int		false	"the attempt of the step, the current one by default"
func StepOutputsV2(c *gin.Context) {
	rows, attempt, err := outputsOfStep(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	writeOutputs(c, view.OutputsPage{Outputs: outputsAt(ofAttempt(rows, attempt), time.Now())})
}

// StepOutputV2 tells of an output of a step and its files.
//
//	@Summary		Get an output of a step
//	@Description	What became of the output, and a page of its files, by path. next, if there is one, is the cursor of
//	@Description	the next page.
//	@Router			/v2/steps/{step_id}/outputs/{output} [get]
//	@Produce		json
//	@Success		200	{object}	view.OutputPage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the id of the step"
//	@Param			output			path	string	true	"the name of the output"
//	@Param			attempt			query	int		false	"the attempt of the step, the current one by default"
//	@Param			cursor			query	string	false	"next of the page before"
//	@Param			limit			query	int		false	"the most files, 100 by default, 1000 at most"
func StepOutputV2(c *gin.Context) {
	limit, after := view.DefaultOutputFiles, int64(0)
	if s := c.Query("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			abortV2f(c, view.Invalid, "limit: want a number above 0")
			return
		}
		limit = min(n, view.MaxOutputFiles)
	}
	if s := c.Query("cursor"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n <= 0 {
			abortV2f(c, view.Invalid, "cursor: want next of a page")
			return
		}
		after = n
	}
	o, err := outputOfStep(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	summary := view.OutputOf(o, time.Now())
	var files []*model.StoredFile
	if summary.Readable() == nil {
		if files, err = store.FromContext(c).FileSetFiles(o.SetID, after, limit+1); err != nil {
			writeV2Error(c, err)
			return
		}
	}
	page := view.OutputPageOf(summary, files, limit)
	writeTagged(c, page, view.ETagOf(page))
}

// StepOutputFileV2 gives a file of an output of a step.
//
//	@Summary		Download a file of an output
//	@Description	The bytes of the file, as an attachment: from the server, which answers ranges too, or by a redirect to
//	@Description	a link of the blob store that works for 5 minutes. The answer of an output that expired or is not kept
//	@Description	is 404 and tells so. A browser, which accepts text/html, gets a page to log in from instead of a 401.
//	@Router			/v2/steps/{step_id}/outputs/{output}/files/{path} [get]
//	@Produce		octet-stream
//	@Success		200	{file}	binary
//	@Success		206	{file}	binary
//	@Success		302
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		416
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the id of the step"
//	@Param			output			path	string	true	"the name of the output"
//	@Param			path			path	string	true	"the path of the file in the output"
//	@Param			attempt			query	int		false	"the attempt of the step, the current one by default"
func StepOutputFileV2(kept *outputs.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		o, file, err := fileOfRequest(c, kept != nil)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		ctx := c.Request.Context()
		link, err := kept.ReadLink(ctx, file)
		switch {
		case err == nil:
			c.Header("Cache-Control", "no-store") // the link stops to work
			c.Redirect(http.StatusFound, link)
			return
		case !errors.Is(err, blob.ErrUnsupported):
			writeV2Error(c, contentError(err))
			return
		}
		content, err := kept.Open(ctx, file)
		if err != nil {
			writeV2Error(c, contentError(err))
			return
		}
		defer content.Close()
		c.Header("Cache-Control", "private, no-cache")
		c.Header("Content-Type", outputs.ContentType)
		c.Header("Content-Disposition", outputs.Disposition(file))
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("ETag", `"`+file.SHA256+`"`)
		http.ServeContent(c.Writer, c.Request, "", time.Time{}, content)
		if err := content.Err(); err != nil && ctx.Err() == nil {
			// the client got less than it was told of
			log.Error().Err(err).Int64("step", o.StepID).Str("output", o.Name).Str("path", file.Path).Msg("outputs: a file could not be read to its end")
		}
	}
}

// storeRetryAfter is when to ask again for a file that the blob store did not
// give.
const storeRetryAfter = 10 * time.Second

// contentError is why a file cannot be sent.
func contentError(err error) error {
	switch {
	case errors.Is(err, outputs.ErrLost):
		return view.Errorf(view.NotFound, "%s", err)
	case errors.Is(err, blob.ErrTemporary):
		log.Error().Err(err).Msg("outputs: the blob store cannot be read now")
		e := view.Errorf(view.Unavailable, "the store of the files cannot be read now")
		e.RetryAfter = storeRetryAfter
		return e
	}
	return err
}

// wildcardOf is what the last part of the route, "*...", has of the path of the
// request, without the slash before it. Gin gives it as if it were of a query,
// with a space for each "+", if anything in the path is escaped.
func wildcardOf(c *gin.Context) (string, error) {
	rest := c.Request.URL.EscapedPath()
	for range strings.Count(c.FullPath(), "/") {
		_, after, found := strings.Cut(rest, "/")
		if !found {
			return "", errors.New("too short")
		}
		rest = after
	}
	return url.PathUnescape(rest)
}

func outputsAt(rows []*model.StepOutput, now time.Time) []view.OutputSummary {
	outputs := make([]view.OutputSummary, len(rows))
	for i, o := range rows {
		outputs[i] = view.OutputOf(o, now)
	}
	return outputs
}

func writeOutputs(c *gin.Context, page view.OutputsPage) {
	writeTagged(c, page, view.ETagOf(page))
}

// attemptParams are the step and the attempt of it a request is about, 0 for the
// current one.
func attemptParams(c *gin.Context) (id int64, attempt int, err error) {
	id, err = strconv.ParseInt(c.Param("step_id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, 0, badRequest("step_id: want a step id")
	}
	if s := c.Query("attempt"); s != "" {
		if attempt, err = strconv.Atoi(s); err != nil || attempt <= 0 {
			return 0, 0, badRequest("attempt: want a number above 0")
		}
	}
	return id, attempt, nil
}

// outputsOfStep gives the outputs of all attempts of the step a request is
// about, that its user may read, and the attempt it asks for or the current one.
func outputsOfStep(c *gin.Context) ([]*model.StepOutput, int, error) {
	id, attempt, err := attemptParams(c)
	if err != nil {
		return nil, 0, err
	}
	return outputsOfAttempt(c.Request.Context(), c, id, attempt)
}

func outputsOfAttempt(ctx context.Context, c *gin.Context, id int64, attempt int) ([]*model.StepOutput, int, error) {
	step, err := readableStep(ctx, c, id)
	if err != nil {
		return nil, 0, err
	}
	if attempt == 0 {
		attempt = step.Attempt
	}
	rows, err := store.FromContext(c).OutputsOfStep(id) //nolint:contextcheck // the store of the request, not a context to read in
	return rows, attempt, err
}

func ofAttempt(rows []*model.StepOutput, attempt int) []*model.StepOutput {
	return slices.DeleteFunc(rows, func(o *model.StepOutput) bool { return o.Attempt != attempt })
}

// outputOfStep gives the output of the name a request is about.
func outputOfStep(c *gin.Context) (*model.StepOutput, error) {
	rows, attempt, err := outputsOfStep(c)
	if err != nil {
		return nil, err
	}
	return outputNamed(rows, attempt, c.Param("output"))
}

func outputNamed(rows []*model.StepOutput, attempt int, name string) (*model.StepOutput, error) {
	other := 0 // the last of the other attempts that has it
	for _, o := range rows {
		switch {
		case o.Name != name:
		case o.Attempt == attempt:
			return o, nil
		default:
			other = max(other, o.Attempt)
		}
	}
	if other > 0 {
		return nil, view.Errorf(view.NotFound, "attempt %d of the step has no output of the name; attempt=%d has", attempt, other)
	}
	return nil, view.Errorf(view.NotFound, "the step declares no output of the name")
}

// readableOutput gives the output of the name of a step the user of the request
// may read, with files that are kept still.
func readableOutput(ctx context.Context, c *gin.Context, id int64, attempt int, name string) (*model.StepOutput, error) {
	rows, attempt, err := outputsOfAttempt(ctx, c, id, attempt)
	if err != nil {
		return nil, err
	}
	o, err := outputNamed(rows, attempt, name)
	if err != nil {
		return nil, err
	}
	return o, view.OutputOf(o, time.Now()).Readable()
}

// fileOfRequest gives the file of an output a request is about, if its user may
// read it and it is kept still; keeps tells whether the server keeps any.
func fileOfRequest(c *gin.Context, keeps bool) (*model.StepOutput, *model.StoredFile, error) {
	id, attempt, err := attemptParams(c)
	if err != nil {
		return nil, nil, err
	}
	o, err := readableOutput(c.Request.Context(), c, id, attempt, c.Param("output"))
	if err != nil {
		return nil, nil, err
	}
	if !keeps {
		return nil, nil, errNoOutputs
	}
	path, err := wildcardOf(c)
	if err != nil {
		return nil, nil, badRequest("path: %s", err)
	}
	file, err := store.FromContext(c).FileSetFile(o.SetID, path)
	return o, file, notFoundOr(err)
}

var errNoOutputs = view.Errorf(view.Unavailable, "the server keeps no outputs")
