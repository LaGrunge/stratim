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

// Package apiv2 is what every route of API v2 shares: its one body of an
// error, and the middleware that answers every error with it.
package apiv2

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// Error is the body of every answer of /api/v2 that is not a success.
type Error struct {
	Error Body `json:"error"`
} //	@name	Error

// Body tells what went wrong with a request.
type Body struct {
	// Code names what went wrong; the codes are open, see /api/v2/meta. A
	// client takes one it does not know as the class of the HTTP status.
	Code    string `json:"code"`
	Message string `json:"message"`
	// Param is the parameter of the request that is wrong, if one is.
	Param string `json:"param,omitempty"`
	// Scope is the scope a bot token lacks, of missing_scope.
	Scope string `json:"scope,omitempty"`
	// Retryable tells whether the same request may succeed when sent again.
	Retryable bool `json:"retryable"`
	// RetryAfterS is how many seconds to wait before that, if known; the
	// Retry-After header tells the same.
	RetryAfterS int64 `json:"retry_after_s,omitempty"`
	// PipelineID is the id of the pipeline to wait for instead, whose number the message
	// names, of a conflict with a restart that runs; of a timeout, of the pipeline made.
	PipelineID int64 `json:"pipeline_id,omitempty"`
	// Settings are those there are now, of a change of settings that somebody else
	// changed meanwhile.
	Settings *view.SettingsView `json:"settings,omitempty"`
	// Plan is what a restart does now, of a conflict with the plan whose key it was
	// given.
	Plan *view.RestartPlan `json:"plan,omitempty"`
} //	@name	ErrorBody

// StatusOf is the HTTP status of an error of the kind.
func StatusOf(kind view.ErrorKind) int {
	switch kind {
	case view.Invalid:
		return http.StatusBadRequest
	case view.Unauthorized:
		return http.StatusUnauthorized
	case view.Forbidden, view.MissingScope:
		return http.StatusForbidden
	case view.NotFound:
		return http.StatusNotFound
	case view.Conflict:
		return http.StatusConflict
	case view.Overloaded:
		return http.StatusTooManyRequests
	case view.Timeout:
		return http.StatusGatewayTimeout
	case view.Unavailable, view.Stopping:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// KindOf is the kind of an error answered with the HTTP status by code that
// does not tell one.
func KindOf(status int) view.ErrorKind {
	switch status {
	case http.StatusUnauthorized:
		return view.Unauthorized
	case http.StatusForbidden:
		return view.Forbidden
	case http.StatusNotFound:
		return view.NotFound
	case http.StatusConflict:
		return view.Conflict
	case http.StatusTooManyRequests:
		return view.Overloaded
	case http.StatusGatewayTimeout:
		return view.Timeout
	case http.StatusServiceUnavailable:
		return view.Unavailable
	}
	if status < http.StatusInternalServerError {
		return view.Invalid
	}
	return view.Internal
}

// Abort answers a request with an error: as view tells it, or as an
// internal error, whose cause is logged and not told.
func Abort(c *gin.Context, err error) {
	e, ok := errors.AsType[*view.Error](err)
	if !ok {
		_ = c.Error(err)
		log.Error().Err(err).Str("path", c.FullPath()).Msg("api v2: internal error")
		e = &view.Error{Kind: view.Internal, Msg: "internal error"}
	}
	Write(c.Writer, StatusOf(e.Kind), e)
	c.Abort()
}

// Write writes the error with the status.
func Write(w http.ResponseWriter, status int, e *view.Error) {
	body := Error{Error: Body{
		Code: string(e.Kind), Message: e.Msg, Param: e.Param, Scope: e.Scope,
		Retryable: e.Kind.Retryable() || e.RetryAfter > 0, RetryAfterS: int64(e.RetryAfter / time.Second),
		PipelineID: e.PipelineID, Settings: e.Settings, Plan: e.Plan,
	}}
	h := w.Header()
	if body.Error.RetryAfterS > 0 {
		h.Set("Retry-After", strconv.FormatInt(body.Error.RetryAfterS, 10))
	}
	data, err := json.Marshal(body)
	if err != nil {
		// of what was read as JSON: never
		data = []byte(`{"error":{"code":"internal","message":"internal error","retryable":true}}`)
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Del("Content-Length")
	h.Del("Content-Encoding")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// WritePage answers with a page for a browser, an error too, which is not
// told as an Error then.
func WritePage(c *gin.Context, status int, html []byte) {
	// a middleware after this one may have a writer of its own around it
	for w := http.ResponseWriter(c.Writer); w != nil; {
		if held, ok := w.(*envelopeWriter); ok {
			held.page = true
			break
		}
		around, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		w = around.Unwrap()
	}
	c.Writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.Writer.WriteHeader(status)
	_, _ = c.Writer.Write(html)
	c.Abort()
}

// StabilityHeader tells the stability of the API of an answer.
const StabilityHeader = "X-Stratim-API-Stability"

// Stability is that of API v2: it may change in ways that break clients
// until it is released.
const Stability = "unstable"

// Middleware is the middleware of every route under the prefix, /api/v2/
// after the root path: it tells the stability of the API, keeps its answers
// out of shared caches, and answers every error with an Error, also one
// that code shared with API v1, or a middleware before the route, writes as
// text. It goes before the middlewares that may refuse a request of API v2.
func Middleware(prefix string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !strings.HasPrefix(c.Request.URL.Path, prefix) {
			c.Next()
			return
		}
		h := c.Writer.Header()
		h.Set(StabilityHeader, Stability)
		h.Set("Cache-Control", "private, no-cache")

		orig := c.Writer
		w := &envelopeWriter{ResponseWriter: orig}
		c.Writer = w
		defer func() { c.Writer = orig }()
		c.Next()
		c.Writer = orig
		if w.status != 0 {
			w.flushError(orig, c)
		}
	}
}

// envelopeWriter holds back an error answer, to rewrite it as an Error
// unless it is one.
type envelopeWriter struct {
	gin.ResponseWriter
	// status is the status of an error held back, 0 if none is.
	status int
	body   bytes.Buffer
	// page is set once the answer is a page, which is sent as it is.
	page bool
}

// Unwrap lets http.ResponseController reach the connection, e.g. to set
// the deadlines of a stream.
func (w *envelopeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *envelopeWriter) WriteHeader(code int) {
	switch {
	case w.page, w.ResponseWriter.Written():
		w.ResponseWriter.WriteHeader(code)
	case code >= http.StatusBadRequest:
		w.status = code
	default:
		// a success after all: what was held back is not an answer
		w.status = 0
		w.body.Reset()
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *envelopeWriter) WriteHeaderNow() {
	if w.status == 0 {
		w.ResponseWriter.WriteHeaderNow()
	}
}

func (w *envelopeWriter) Write(data []byte) (int, error) {
	if w.status != 0 {
		return w.body.Write(data)
	}
	return w.ResponseWriter.Write(data)
}

func (w *envelopeWriter) WriteString(s string) (int, error) {
	if w.status != 0 {
		return w.body.WriteString(s)
	}
	return w.ResponseWriter.WriteString(s)
}

func (w *envelopeWriter) Status() int {
	if w.status != 0 {
		return w.status
	}
	return w.ResponseWriter.Status()
}

func (w *envelopeWriter) Written() bool {
	return w.status != 0 || w.ResponseWriter.Written()
}

func (w *envelopeWriter) Size() int {
	if w.status != 0 {
		return w.body.Len()
	}
	return w.ResponseWriter.Size()
}

func (w *envelopeWriter) Flush() {
	if w.status == 0 {
		w.ResponseWriter.Flush()
	}
}

// flushError writes the error held back: as it is if it is an Error, else
// rewritten as one.
func (w *envelopeWriter) flushError(out gin.ResponseWriter, c *gin.Context) {
	h := out.Header()
	data := w.body.Bytes()
	if h.Get("Content-Encoding") != "" {
		data = nil // compressed by a middleware after this one: not read
	}
	var already Error
	if strings.HasPrefix(h.Get("Content-Type"), "application/json") &&
		json.Unmarshal(data, &already) == nil && already.Error.Code != "" {
		h.Del("Content-Length")
		out.WriteHeader(w.status)
		_, _ = out.Write(data)
		return
	}
	msg := strings.TrimSpace(string(data))
	kind := KindOf(w.status)
	e := &view.Error{Kind: kind, Msg: msg}
	switch {
	case kind == view.Internal:
		// the cause is logged, not told
		e.Msg = "internal error"
		if len(c.Errors) > 0 {
			log.Error().Err(c.Errors.Last()).Str("path", c.FullPath()).Msg("api v2: internal error")
		}
	case msg == "":
		e.Msg = strings.ToLower(http.StatusText(w.status))
	case kind == view.Invalid:
		e = view.Invalidf("%s", msg)
	}
	// a status the kinds do not have stays
	Write(out, w.status, e)
}
