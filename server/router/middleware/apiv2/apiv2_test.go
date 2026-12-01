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

package apiv2

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// v2Engine serves the routes given under /api/v2 and one of API v1, behind
// the middleware of API v2.
func v2Engine(routes map[string]gin.HandlerFunc) *gin.Engine {
	e := gin.New()
	e.Use(Middleware("/api/v2/"))
	for path, h := range routes {
		e.GET(path, h)
	}
	return e
}

func serve(e *gin.Engine, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func errorOf(t *testing.T, w *httptest.ResponseRecorder) Body {
	t.Helper()
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))
	var e Error
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &e), "%s", w.Body.String())
	return e.Error
}

func TestV2ErrorEnvelope(t *testing.T) {
	e := v2Engine(map[string]gin.HandlerFunc{
		"/api/v2/text":  func(c *gin.Context) { c.String(http.StatusBadRequest, "limit: want 1 to 100") },
		"/api/v2/empty": func(c *gin.Context) { c.AbortWithStatus(http.StatusNotFound) },
		"/api/v2/internal": func(c *gin.Context) {
			_ = c.AbortWithError(http.StatusInternalServerError, errors.New("secret detail"))
		},
		"/api/v2/scope":  func(c *gin.Context) { c.String(http.StatusForbidden, "missing scope: restart") },
		"/api/v2/teapot": func(c *gin.Context) { c.String(http.StatusTeapot, "short and stout") },
		"/api/v2/told": func(c *gin.Context) {
			Abort(c, &view.Error{Kind: view.Overloaded, Msg: "busy", RetryAfter: 2 * time.Second})
		},
		"/api/v2/ok": func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"fine": true}) },
		"/api/v1":    func(c *gin.Context) { c.String(http.StatusNotFound, "v1 text") },
	})

	w := serve(e, "/api/v2/text")
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, Body{Code: "invalid_request", Message: "limit: want 1 to 100", Param: "limit"}, errorOf(t, w))
	assert.Equal(t, "unstable", w.Header().Get(StabilityHeader))
	assert.Equal(t, "private, no-cache", w.Header().Get("Cache-Control"))

	w = serve(e, "/api/v2/empty")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, Body{Code: "not_found", Message: "not found"}, errorOf(t, w))

	w = serve(e, "/api/v2/internal")
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, Body{Code: "internal", Message: "internal error", Retryable: true}, errorOf(t, w), "the cause is not told")

	w = serve(e, "/api/v2/scope")
	assert.Equal(t, Body{Code: "forbidden", Message: "missing scope: restart"}, errorOf(t, w),
		"the text of a 403 is a forbidden; the guard of bot tokens tells a missing scope itself")

	w = serve(e, "/api/v2/teapot")
	assert.Equal(t, http.StatusTeapot, w.Code, "a status the kinds do not have stays")
	assert.Equal(t, "invalid_request", errorOf(t, w).Code)

	w = serve(e, "/api/v2/told")
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Equal(t, Body{Code: "overloaded", Message: "busy", Retryable: true, RetryAfterS: 2}, errorOf(t, w))
	assert.Equal(t, "2", w.Header().Get("Retry-After"))

	w = serve(e, "/api/v2/ok")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"fine":true}`, w.Body.String())

	w = serve(e, "/api/v1")
	assert.Equal(t, "v1 text", w.Body.String(), "API v1 is left as it is")
	assert.Empty(t, w.Header().Get(StabilityHeader))
}

// TestErrorKinds: every kind has a status of its class, and the retryable
// ones are those a client may send again.
func TestErrorKinds(t *testing.T) {
	for _, kind := range view.ErrorKinds {
		status := StatusOf(kind)
		assert.GreaterOrEqual(t, status, 400, kind)
		if kind != view.Unavailable && kind != view.Stopping && kind != view.MissingScope {
			assert.Equal(t, kind, KindOf(status), "the kind of its status")
		}
	}
	assert.True(t, view.Stopping.Retryable())
	assert.False(t, view.Unavailable.Retryable())
	assert.False(t, view.Invalid.Retryable())
}
