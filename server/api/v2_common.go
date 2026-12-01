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

// What the handlers of /api/v2 share: their errors, as view tells them.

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

	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func badRequest(format string, args ...any) error { return view.InvalidError(format, args...) }

var (
	errNotFound = view.ErrNotFound
	errUserGone = view.ErrUserGone
)

func notFoundOr(err error) error {
	if errors.Is(err, types.ErrRecordNotExist) {
		return errNotFound
	}
	return err
}

// ErrorV2 is the body of every answer of /api/v2 that is not a success.
type ErrorV2 struct {
	Error ErrorBodyV2 `json:"error"`
} //	@name	Error

// ErrorBodyV2 tells what went wrong with a request.
type ErrorBodyV2 struct {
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
} //	@name	ErrorBody

// statusOfKind is the HTTP status of an error of the kind.
func statusOfKind(kind view.ErrorKind) int {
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

// kindOfStatus is the kind of an error answered with the HTTP status by
// code that does not tell one.
func kindOfStatus(status int) view.ErrorKind {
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

// writeV2Error answers a request with an error: as view tells it, or as an
// internal error, whose cause is logged and not told.
func writeV2Error(c *gin.Context, err error) {
	e, ok := errors.AsType[*view.Error](err)
	if !ok {
		_ = c.Error(err)
		log.Error().Err(err).Str("path", c.FullPath()).Msg("api v2: internal error")
		e = &view.Error{Kind: view.Internal, Msg: "internal error"}
	}
	writeV2ErrorBody(c.Writer, statusOfKind(e.Kind), e)
	c.Abort()
}

// abortV2f answers a request with an error of the kind.
func abortV2f(c *gin.Context, kind view.ErrorKind, format string, args ...any) {
	if kind == view.Invalid {
		writeV2Error(c, view.InvalidError(format, args...))
		return
	}
	writeV2Error(c, view.Errorf(kind, format, args...))
}

// writeV2ErrorBody writes the error with the status.
func writeV2ErrorBody(w http.ResponseWriter, status int, e *view.Error) {
	body := ErrorV2{Error: ErrorBodyV2{
		Code: string(e.Kind), Message: e.Msg, Param: e.Param, Scope: e.Scope,
		Retryable: e.Kind.Retryable(), RetryAfterS: int64(e.RetryAfter / time.Second),
	}}
	if body.Error.RetryAfterS > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(body.Error.RetryAfterS, 10))
	}
	data, err := json.Marshal(body)
	if err != nil {
		// of strings and numbers: never
		data = []byte(`{"error":{"code":"internal","message":"internal error","retryable":true}}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Del("Content-Length")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// StabilityHeader tells the stability of the API of an answer.
const StabilityHeader = "X-Stratim-API-Stability"

// Stability is that of API v2: it may change in ways that break clients
// until it is released.
const Stability = "unstable"

// V2 is the middleware of every route under the prefix, /api/v2/ after the
// root path: it tells the stability of the API, keeps its answers out of
// shared caches, and answers every error with an ErrorV2, also one that
// code shared with API v1, or a middleware before the route, writes as text.
// It goes before the middlewares that may refuse a request of API v2.
func V2(prefix string) gin.HandlerFunc {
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

// envelopeWriter holds back an error answer, to rewrite it as an ErrorV2
// unless it is one.
type envelopeWriter struct {
	gin.ResponseWriter
	// status is the status of an error held back, 0 if none is.
	status int
	body   bytes.Buffer
}

func (w *envelopeWriter) WriteHeader(code int) {
	if code >= http.StatusBadRequest && !w.ResponseWriter.Written() {
		w.status = code
		return
	}
	w.ResponseWriter.WriteHeader(code)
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

// missingScopePrefix starts the message of a bot token that lacks a scope.
const missingScopePrefix = "missing scope: "

// flushError writes the error held back: as it is if it is an ErrorV2,
// else rewritten as one.
func (w *envelopeWriter) flushError(out gin.ResponseWriter, c *gin.Context) {
	data := w.body.Bytes()
	var already ErrorV2
	if strings.HasPrefix(out.Header().Get("Content-Type"), "application/json") &&
		json.Unmarshal(data, &already) == nil && already.Error.Code != "" {
		out.WriteHeader(w.status)
		_, _ = out.Write(data)
		return
	}
	msg := strings.TrimSpace(string(data))
	kind := kindOfStatus(w.status)
	e := &view.Error{Kind: kind, Msg: msg}
	switch {
	case kind == view.Internal:
		// the cause is logged, not told
		e.Msg = "internal error"
	case msg == "":
		e.Msg = strings.ToLower(http.StatusText(w.status))
	case w.status == http.StatusForbidden && strings.HasPrefix(msg, missingScopePrefix):
		e.Kind, e.Scope = view.MissingScope, strings.TrimPrefix(msg, missingScopePrefix)
	case kind == view.Invalid:
		e = view.Invalidf("%s", msg)
	}
	if kind == view.Internal && len(c.Errors) > 0 {
		log.Error().Err(c.Errors.Last()).Str("path", c.FullPath()).Msg("api v2: internal error")
	}
	// a status the kinds do not have stays
	writeV2ErrorBody(out, w.status, e)
}

// v2Access is the access of the user of a request to repos, as the views
// check it.
func v2Access(c *gin.Context) *view.Access {
	p := session.PrincipalOf(c)
	return view.NewAccess(store.FromContext(c), view.Principal{User: p.User, Bot: p.Bot})
}
