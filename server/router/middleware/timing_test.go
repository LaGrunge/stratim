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

package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// steppedClock is a clock that each handler moves by step.
type steppedClock struct {
	at   time.Time
	step time.Duration
}

func (c *steppedClock) now() time.Time { return c.at }

func (c *steppedClock) handler(code int) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		c.at = c.at.Add(c.step)
		ctx.String(code, "ok")
	}
}

// get serves a GET of path.
func get(e *gin.Engine, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestTiming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	clock := &steppedClock{at: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), step: 30 * time.Millisecond}
	e := gin.New()
	e.Use(Timing(clock.now))
	e.GET("/api/v2/steps/:step_id/log", clock.handler(http.StatusOK))
	e.GET("/api/v2/events", LongLived, clock.handler(http.StatusOK))
	e.GET("/api/v2/pipelines/:pipeline_id/wait", LongLived, clock.handler(http.StatusOK))
	e.GET("/api/stream/logs/:repo_id/:pipeline/:step_id", LongLived, clock.handler(http.StatusOK))
	e.NoRoute(clock.handler(http.StatusNotFound))

	logRoute := sli.HTTP.WithLabelValues(http.MethodGet, "/api/v2/steps/:step_id/log", "2xx")
	count, sum := sli.Totals(logRoute)
	get(e, "/api/v2/steps/7/log")
	after, afterSum := sli.Totals(logRoute)
	assert.Equal(t, count+1, after, "by route, not by path")
	assert.InDelta(t, .03, afterSum-sum, 1e-9)

	for _, path := range []string{"/api/v2/events", "/api/v2/pipelines/1/wait", "/api/stream/logs/1/2/3"} {
		get(e, path)
		for _, route := range []string{"/api/v2/events", "/api/v2/pipelines/:pipeline_id/wait", "/api/stream/logs/:repo_id/:pipeline/:step_id"} {
			n, _ := sli.Totals(sli.HTTP.WithLabelValues(http.MethodGet, route, "2xx"))
			assert.Zero(t, n, "streams and long polls are not timed: %s", route)
		}
	}

	unmatched := sli.HTTP.WithLabelValues(http.MethodGet, unmatchedRoute, "4xx")
	count, _ = sli.Totals(unmatched)
	get(e, "/no/such/page")
	after, _ = sli.Totals(unmatched)
	assert.Equal(t, count+1, after)

	// a method of the client's own is no series of its own
	other := sli.HTTP.WithLabelValues("other", unmatchedRoute, "4xx")
	count, _ = sli.Totals(other)
	for _, method := range []string{"FOO-1", "FOO-2"} {
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "/no/such/page", nil))
	}
	after, _ = sli.Totals(other)
	assert.Equal(t, count+2, after)
}

func TestTimingOfAPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	e := gin.New()
	// as the router orders them
	e.Use(Timing(func() time.Time { return at }), gin.Recovery())
	e.GET("/api/v2/blows-up", func(*gin.Context) { panic("boom") }) //nolint:forbidigo // what is timed

	failed := sli.HTTP.WithLabelValues(http.MethodGet, "/api/v2/blows-up", "5xx")
	count, _ := sli.Totals(failed)
	assert.Equal(t, http.StatusInternalServerError, get(e, "/api/v2/blows-up").Code)
	after, _ := sli.Totals(failed)
	assert.Equal(t, count+1, after, "timed with the 500 it answered")
}

func TestMethodLabel(t *testing.T) {
	assert.Equal(t, http.MethodGet, methodLabel(http.MethodGet))
	assert.Equal(t, "other", methodLabel("FOO-1234"), "a client's own method is no series of its own")
}

func TestStatusClass(t *testing.T) {
	assert.Equal(t, "2xx", statusClass(204))
	assert.Equal(t, "5xx", statusClass(503))
	assert.Equal(t, "other", statusClass(0))
}

func TestServerTiming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	clock := &steppedClock{at: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), step: 12500 * time.Microsecond}
	e := gin.New()
	e.Use(ServerTiming(clock.now))
	e.GET("/body", clock.handler(http.StatusOK))
	e.GET("/empty", func(c *gin.Context) {
		clock.at = clock.at.Add(clock.step)
		c.Status(http.StatusNoContent)
	})
	e.GET("/stream", func(c *gin.Context) {
		clock.at = clock.at.Add(clock.step)
		c.Header("Content-Type", "text/event-stream")
		_ = http.NewResponseController(c.Writer).Flush()
		clock.at = clock.at.Add(time.Hour) // the stream goes on
		_, _ = c.Writer.WriteString("data: x\n\n")
	})

	for _, path := range []string{"/body", "/empty", "/stream"} {
		w := get(e, path)
		assert.Equal(t, "total;dur=12.5", w.Header().Get("Server-Timing"), path)
	}
}
