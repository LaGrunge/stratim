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
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/textfile"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// outputTextTimeout is how long a request waits for a window of a file: the read
// itself ends before it, with what it has.
const outputTextTimeout = 15 * time.Second

// StepOutputTextV2 gives a window of a text file of an output of a step.
//
//	@Summary		A window of a text file of an output
//	@Description	The lines of the file as those of a step's log, with the same parameters: up to lines lines from the
//	@Description	line from on, at most max_bytes bytes of them, without escape sequences; with grep or regex only those
//	@Description	that match. A gzip is unpacked. kind is binary for a file that is no text, which has no lines.
//	@Description	The lines of a large file are not counted for it: read from its end they are numbered from there, -1
//	@Description	the last, and such a number is as good for from and around. line_count is there once they are counted.
//	@Description	next_from is the line to ask from for the next window, and stopped_by tells what ended this one before
//	@Description	the end of the file: lines, max_bytes, timeout, or, of a gzip that cannot be read on, unpack_limit or damaged. The lines
//	@Description	are text of the file: the window is marked untrusted.
//	@Router			/v2/steps/{step_id}/outputs/{output}/text/{path} [get]
//	@Produce		json
//	@Success		200	{object}	view.OutputText
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		429	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the id of the step"
//	@Param			output			path	string	true	"the name of the output"
//	@Param			path			path	string	true	"the path of the file in the output"
//	@Param			attempt			query	int		false	"the attempt of the step, the current one by default"
//	@Param			from			query	int		false	"the first line, from 1; negative counts from the end"									default(1)
//	@Param			lines			query	int		false	"the most lines, at most 500"															default(100)
//	@Param			max_bytes		query	int		false	"the most bytes of the lines' text, 32 more counted for each line; from 256 to 1048576"	default(8192)
//	@Param			grep			query	string	false	"only the lines that contain this text, at most 256 bytes"
//	@Param			regex			query	string	false	"only the lines that match this regular expression (RE2), at most 256 bytes; not with grep"
//	@Param			ignore_case		query	bool	false	"grep or regex ignoring the case"
//	@Param			context			query	int		false	"lines before and after each line that matches grep or regex, at most 20"	default(0)
//	@Param			around			query	string	false	"line:N: the lines around it instead of from on; not with from, grep or regex"
func StepOutputTextV2(texts *textfile.Reader) gin.HandlerFunc {
	return func(c *gin.Context) {
		q, err := parseWindowQuery(c, true)
		if err != nil {
			writeV2Error(c, view.InvalidError("%s", err.Error()))
			return
		}
		o, file, err := fileOfRequest(c, texts != nil)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		window, err := outputText(c, c.Request.Context(), texts, o, file, q)
		if err != nil {
			stepLogV2Error(c, err)
			return
		}
		writeTagged(c, window, view.ETagOf(window))
	}
}

// outputText reads a window of a file of the output, which the user of the
// request may read.
func outputText(c *gin.Context, parent context.Context, texts *textfile.Reader, o *model.StepOutput, file *model.StoredFile, q explain.WindowQuery) (*view.OutputText, error) {
	if texts == nil {
		return nil, errNoOutputs
	}
	ctx, cancel := readContext(c, parent, outputTextTimeout)
	defer cancel()
	w, err := texts.Window(ctx, readerOf(c), file, q)
	if err != nil {
		err = textError(c, err, q)
		if _, told := errors.AsType[*view.Error](err); !told && !errors.Is(err, errClientGone) {
			log.Error().Err(err).Int64("step", o.StepID).Str("output", o.Name).Str("path", file.Path).Msg("outputs: a text file could not be read")
		}
		return nil, err
	}
	return &view.OutputText{StepID: o.StepID, Attempt: o.Attempt, Output: o.Name, Path: file.Path, Size: file.Size, Window: *w}, nil
}

// textError is what to answer for a read of a textfile.Reader that failed.
func textError(c *gin.Context, err error, q explain.WindowQuery) error {
	switch {
	case c.Request.Context().Err() != nil:
		return errClientGone
	case errors.Is(err, textfile.ErrBusy):
		return &view.Error{Kind: view.Overloaded, Msg: err.Error(), RetryAfter: time.Second}
	}
	if stopping := middleware.StoppingOf(c); stopping != nil && isClosed(stopping) {
		return view.Errorf(view.Stopping, "the server stops")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		hint := ""
		if q.Regex != nil {
			hint = "; a simpler regex is faster"
		}
		return view.Errorf(view.Timeout, "the file could not be read that far in time; a try again goes on from there, unless it is a gzip%s", hint)
	}
	return contentError(err)
}

// readerOf names who reads files, of whom each may have some reads at a time.
func readerOf(c *gin.Context) string {
	if who := mcpPrincipal(c); who != "" {
		return who
	}
	return "ip:" + c.ClientIP()
}
