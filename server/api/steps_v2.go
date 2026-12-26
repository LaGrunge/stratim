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
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// MaxStepLogReadsV2 are the most logs /api/v2 reads at once; a request
// beyond them is answered 429.
const MaxStepLogReadsV2 = 8

var (
	// Reading a log for /api/v2 takes at most stepLogV2Timeout: an
	// explanation or a window not found by then is not.
	stepLogV2Timeout = 10 * time.Second
	// For each log /api/v2 reads, stepLogReadsV2 holds a token.
	stepLogReadsV2 = make(chan struct{}, MaxStepLogReadsV2)
)

// StepExplainV2 tells why a step failed.
//
//	@Summary		Why a step failed
//	@Description	The causes found in the end of the step's log by rules for ninja, cmake and compiler errors,
//	@Description	gtest, ctest, MTR and Playwright failures, dh_install, OOM kills, timeouts and panics, the first cause first;
//	@Description	none when the step did not fail. Titles and excerpts are text of the log: the result is marked
//	@Description	untrusted. See the documentation of /api/v2/events.
//	@Router			/v2/steps/{step_id}/explain [get]
//	@Produce		json
//	@Success		200	{object}	explain.Result
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		429	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Pipeline logs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the step id"
func StepExplainV2(x *explain.Explainer) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := stepIDParam(c)
		if !ok {
			return
		}
		result, step, err := explainStep(c, c.Request.Context(), x, id)
		if err != nil {
			stepLogV2Error(c, err)
			return
		}
		writeStepAnswer(c, step, result)
	}
}

// StepLogV2 gives a window of a step's log.
//
//	@Summary		A window of a step's log
//	@Description	Up to lines lines of the step's log from the line from on, and at most max_bytes bytes of them,
//	@Description	without escape sequences, each with its number as the UI shows it and its time in seconds since
//	@Description	the step started. A negative from counts from the end: -100 starts 100 lines before it. With grep
//	@Description	or regex only the lines that match are given, and context lines before and after each. around
//	@Description	gives the lines around a line instead: line:N, or cause, the first cause explain finds at a line
//	@Description	(the end of the log if none is). next is the line to ask from for the next window, and stopped_by
//	@Description	tells what ended the window; there is neither at the end of the log. The lines are text of the
//	@Description	log: the window is marked untrusted.
//	@Router			/v2/steps/{step_id}/log [get]
//	@Produce		json
//	@Success		200	{object}	explain.Window
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		429	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Pipeline logs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the step id"
//	@Param			from			query	int		false	"the first line, from 1; negative counts from the end"									default(1)
//	@Param			lines			query	int		false	"the most lines, at most 500"															default(100)
//	@Param			max_bytes		query	int		false	"the most bytes of the lines' text, 32 more counted for each line; from 256 to 1048576"	default(8192)
//	@Param			grep			query	string	false	"only the lines that contain this text, at most 256 bytes"
//	@Param			regex			query	string	false	"only the lines that match this regular expression (RE2), at most 256 bytes; not with grep"
//	@Param			ignore_case		query	bool	false	"grep or regex ignoring the case"
//	@Param			context			query	int		false	"lines before and after each line that matches grep or regex, at most 20"	default(0)
//	@Param			around			query	string	false	"cause, or line:N: the lines around it instead of from on; not with from, grep or regex"
//	@Param			part			query	string	false	"only the lines of that part of a step with an after, with their numbers in the whole log"	Enums(commands, after)
//	@Param			styles			query	bool	false	"the colors of the lines too, in s; the text stays without escape sequences, and max_bytes does not count them"
func StepLogV2(w *explain.Windows) gin.HandlerFunc {
	return func(c *gin.Context) {
		q, err := parseWindowQuery(c, false)
		if err != nil {
			writeV2Error(c, view.InvalidError("%s", err.Error()))
			return
		}
		id, ok := stepIDParam(c)
		if !ok {
			return
		}
		window, step, err := stepLogWindow(c, c.Request.Context(), w, id, q)
		if err != nil {
			stepLogV2Error(c, err)
			return
		}
		writeStepAnswer(c, step, window)
	}
}

// StepLogMetaV2 tells of a step's log what is known without reading it.
//
//	@Summary		What a step's log is
//	@Description	The lines of the step's log, the bytes it takes in the store, which its text takes at most, and the
//	@Description	time of its last line in seconds since the step started: what to know before reading it. Of a store
//	@Description	that cannot tell them, the log is read. Of a log that is gone deleted is true. If the
//	@Description	server deleted it as it was kept for long enough, expired_at tells when, and kept_days for how many
//	@Description	days it was kept; if not, somebody did: deleted_by and deleted_at tell who and when.
//	@Description	The groups are the commands of the step, what they put
//	@Description	between lines ::group::name and ::endgroup::, and its after, with their lines and times. Their
//	@Description	titles are text of the log: untrusted is true if there are any. While groups_pending is true they
//	@Description	are being found: ask again.
//	@Router			/v2/steps/{step_id}/log/meta [get]
//	@Produce		json
//	@Success		200	{object}	explain.LogMeta
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		429	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Pipeline logs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the step id"
func StepLogMetaV2(w *explain.Windows) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := stepIDParam(c)
		if !ok {
			return
		}
		if w == nil {
			stepLogV2Error(c, errNoWindows)
			return
		}
		meta, step, err := readStepLog(c, c.Request.Context(), id, w.MetaWithGroups)
		if err != nil {
			stepLogV2Error(c, err)
			return
		}
		writeStepAnswer(c, step, meta)
	}
}

// writeStepAnswer answers what was read of the log of a step; of a step
// that ended, with an ETag: what is read of its log does not change.
func writeStepAnswer(c *gin.Context, step *model.Step, v any) {
	if !step.State.IsDone() {
		c.JSON(http.StatusOK, v)
		return
	}
	writeTagged(c, v, view.ETagOf(v))
}

// readContext is the context of reading a log or a file for a request: it ends
// with the request, after the timeout, or once the server stops.
func readContext(c *gin.Context, parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	if stopping := middleware.StoppingOf(c); stopping != nil {
		go func() {
			select {
			case <-stopping:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}

// isClosed tells whether the channel is closed.
func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// acquireLogRead takes a token to read a log, or refuses as overloaded when
// all are taken.
func acquireLogRead() (func(), error) {
	select {
	case stepLogReadsV2 <- struct{}{}:
		return func() { <-stepLogReadsV2 }, nil
	default:
		return nil, &view.Error{Kind: view.Overloaded, Msg: "too many logs are being read, try again", RetryAfter: time.Second}
	}
}

// errClientGone is the error of a read whose client went away: nothing is
// answered.
var errClientGone = errors.New("the client went away")

// explainStep explains a step the user of the request may read.
func explainStep(c *gin.Context, parent context.Context, x *explain.Explainer, id int64) (*explain.Result, *model.Step, error) {
	if x == nil {
		return nil, nil, view.Errorf(view.Unavailable, "explaining steps is not available")
	}
	return readStepLog(c, parent, id, x.Explain)
}

// stepLogWindow reads a window of the log of a step the user of the request
// may read.
func stepLogWindow(c *gin.Context, parent context.Context, w *explain.Windows, id int64, q explain.WindowQuery) (*explain.Window, *model.Step, error) {
	if w == nil {
		return nil, nil, errNoWindows
	}
	return readStepLog(c, parent, id, func(ctx context.Context, step *model.Step) (*explain.Window, error) {
		return w.Window(ctx, step, q)
	})
}

var errNoWindows = view.Errorf(view.Unavailable, "log windows are not available")

// stepLogMeta tells what the log of a step the user of the request may read
// is.
func stepLogMeta(c *gin.Context, parent context.Context, w *explain.Windows, id int64) (*explain.LogMeta, *model.Step, error) {
	if w == nil {
		return nil, nil, errNoWindows
	}
	return readStepLog(c, parent, id, w.Meta)
}

// readStepLog reads of the log of the step with the id, which the user of
// the request may read, with read: one of MaxStepLogReadsV2 at once, in
// stepLogV2Timeout at most, and no longer than the parent context lasts.
func readStepLog[T any](c *gin.Context, parent context.Context, id int64, read func(context.Context, *model.Step) (T, error)) (T, *model.Step, error) {
	var none T
	step, err := readableStep(parent, c, id)
	if err != nil {
		return none, nil, err
	}
	release, err := acquireLogRead()
	if err != nil {
		return none, nil, err
	}
	defer release()
	ctx, cancel := readContext(c, parent, stepLogV2Timeout)
	defer cancel()
	v, err := read(ctx, step)
	if err != nil {
		return none, nil, readError(c, ctx, step, err)
	}
	return v, step, nil
}

// parseWindowQuery is the window a request asks for of a log, or of a file: that
// has no cause, but lines numbered from its end.
func parseWindowQuery(c *gin.Context, file bool) (explain.WindowQuery, error) {
	q := explain.WindowQuery{From: 1, Lines: explain.DefaultWindowLines, MaxBytes: explain.DefaultWindowBytes, Grep: c.Query("grep")}
	if s := c.Query("from"); s != "" {
		from, err := strconv.Atoi(s)
		if err != nil || from == 0 {
			return q, errors.New("from: want a line number, from 1, or a negative one counting from the end")
		}
		q.From = from
	}
	var err error
	if q.Lines, err = queryIntIn(c, "lines", q.Lines, 1, explain.MaxWindowLines); err != nil {
		return q, err
	}
	if q.MaxBytes, err = queryIntIn(c, "max_bytes", q.MaxBytes, explain.MinWindowBytes, explain.MaxWindowBytes); err != nil {
		return q, err
	}
	if q.Context, err = queryIntIn(c, "context", 0, 0, explain.MaxWindowContext); err != nil {
		return q, err
	}
	if len(q.Grep) > explain.MaxGrepBytes {
		return q, errors.New("grep: at most " + strconv.Itoa(explain.MaxGrepBytes) + " bytes")
	}
	ignoreCase, err := queryBool(c, "ignore_case")
	if err != nil {
		return q, errors.New("ignore_case must be a boolean")
	}
	q.IgnoreCase = ignoreCase
	regex, hasRegex := c.GetQuery("regex")
	if hasRegex {
		if q.Grep != "" {
			return q, errors.New("regex: not with grep")
		}
		if q.Regex, err = explain.CompileRegex(regex, ignoreCase); err != nil {
			return q, fmt.Errorf("regex: %w", err)
		}
	}
	if q.Context > 0 && q.Grep == "" && q.Regex == nil {
		return q, errors.New("context: only with grep or regex")
	}
	if !file {
		if q.Part, err = view.StepPartOf(c.Query("part")); err != nil {
			return q, err
		}
		if q.Styles, err = queryBool(c, "styles"); err != nil {
			return q, errors.New("styles must be a boolean")
		}
	}
	if around := c.Query("around"); around != "" {
		if c.Query("from") != "" || q.Grep != "" || q.Regex != nil {
			return q, errors.New("around: not with from, grep or regex")
		}
		n, err := strconv.Atoi(strings.TrimPrefix(around, "line:"))
		isLine := strings.HasPrefix(around, "line:") && err == nil && n != 0
		switch {
		case file && !isLine:
			return q, errors.New("around: want line:N with a line number from 1, or a negative one counting from the end")
		case file || isLine && n > 0:
			q.AroundLine = n
		case around == "cause":
			q.AroundCause = true
		default:
			return q, errors.New("around: want cause, or line:N with a line number from 1")
		}
	}
	return q, nil
}

// queryIntIn is the query parameter name as a number from lo to hi, def
// when it is not given.
func queryIntIn(c *gin.Context, name string, def, lo, hi int) (int, error) {
	s := c.Query(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s: want a number from %d to %d", name, lo, hi)
	}
	return n, nil
}

// stepIDParam is the step_id of the path; it answers the request when it
// gives false.
func stepIDParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("step_id"), 10, 64)
	if err != nil || id <= 0 {
		abortV2f(c, view.Invalid, "step_id: want a step id")
		return 0, false
	}
	return id, true
}

// readableStep loads the step with the id that the user may read, by the
// permission as the rest of the API checks it: stored, and synced from the
// forge once it is old. A step that does not exist or that the user may not
// read is not found.
func readableStep(ctx context.Context, c *gin.Context, id int64) (*model.Step, error) {
	s := store.FromContext(c) //nolint:contextcheck // the store of the request, not a context to read in
	step, err := s.StepGet(id)
	if err != nil {
		return nil, notFoundOr(err)
	}
	if _, err := readablePipeline(ctx, c, step.PipelineID, step.ID); err != nil {
		return nil, err
	}
	return step, nil
}

// readablePipeline gives the pipeline with the id if the user may read it,
// see readableStep; stepID is the step of it asked for, 0 if none.
func readablePipeline(ctx context.Context, c *gin.Context, id, stepID int64) (*model.Pipeline, error) {
	s := store.FromContext(c) //nolint:contextcheck // as in readableStep
	pipeline, err := s.GetPipeline(id)
	if err != nil {
		return nil, notFoundOr(err)
	}
	repo, err := s.GetRepo(pipeline.RepoID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	perm, err := session.PrincipalOf(c).Perm(ctx, s, session.RepoForge(repo), repo, time.Now())
	if err != nil {
		return nil, notFoundOr(err)
	}
	if !perm.Pull {
		return nil, errNotFound
	}
	// the audit of the call takes them as read
	session.SetBotAuditResolved(c, stepID, pipeline.ID, repo.ID)
	return pipeline, nil
}

// readError is the error of a read of the log of a step in ctx: the client
// went away, the server stops, the read took too long, or else err.
func readError(c *gin.Context, ctx context.Context, step *model.Step, err error) error {
	if c.Request.Context().Err() != nil {
		return errClientGone
	}
	if ctx.Err() != nil {
		if stopping := middleware.StoppingOf(c); stopping != nil && isClosed(stopping) {
			return view.Errorf(view.Stopping, "the server stops")
		}
		return view.Errorf(view.Timeout, "the log could not be read in time")
	}
	if _, ok := errors.AsType[*view.Error](err); !ok {
		log.Error().Err(err).Int64("step", step.ID).Msg("api v2: cannot read the log of a step")
	}
	return err
}

// stepLogV2Error answers a request whose log could not be read; one whose
// client went away is not answered.
func stepLogV2Error(c *gin.Context, err error) {
	if errors.Is(err, errClientGone) {
		c.Abort()
		return
	}
	writeV2Error(c, err)
}
