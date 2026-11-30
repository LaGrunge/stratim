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
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// unmatchedRoute is the route label of a request no route matched: the
// web UI's files, say.
const unmatchedRoute = "unmatched"

// longLivedKey marks a request of a route LongLived marks.
const longLivedKey = "long-lived"

// LongLived marks the requests of a stream or a long poll, which last as
// long as their client wants: Timing leaves them out.
func LongLived(c *gin.Context) {
	c.Set(longLivedKey, true)
	c.Next()
}

// Timing times each request into sli.HTTP on the clock now, by method,
// route and status class, but those of the routes marked LongLived.
func Timing(now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := now()
		c.Next()
		if c.GetBool(longLivedKey) {
			return
		}
		route := c.FullPath()
		if route == "" {
			route = unmatchedRoute
		}
		sli.Since(sli.HTTP.WithLabelValues(methodLabel(c.Request.Method), route, statusClass(c.Writer.Status())), start, now())
	}
}

// methodLabel is the method, or other for one HTTP does not define: a
// client chooses it, and each label value is a series of its own.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return method
	default:
		return "other"
	}
}

// statusClass is 2xx for 200 and so on.
func statusClass(code int) string {
	if code < 100 || code > 599 {
		return "other"
	}
	return strconv.Itoa(code/100) + "xx" //nolint:mnd
}

// ServerTiming tells the client in a Server-Timing header how long the
// server took to its answer's first byte, on the clock now.
func ServerTiming(now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		w := &timingWriter{ResponseWriter: c.Writer, start: now(), now: now}
		c.Writer = w
		c.Next()
		// an answer without a body is written after the handlers
		w.stamp()
	}
}

// timingWriter sets the Server-Timing header as the answer starts.
type timingWriter struct {
	gin.ResponseWriter
	start   time.Time
	now     func() time.Time
	stamped bool
}

func (w *timingWriter) stamp() {
	if w.stamped || w.Written() {
		return
	}
	w.stamped = true
	ms := float64(max(w.now().Sub(w.start), 0).Microseconds()) / 1000 //nolint:mnd
	w.Header().Set("Server-Timing", "total;dur="+strconv.FormatFloat(ms, 'f', 1, 64))
}

func (w *timingWriter) WriteHeaderNow() {
	w.stamp()
	w.ResponseWriter.WriteHeaderNow()
}

func (w *timingWriter) Write(b []byte) (int, error) {
	w.stamp()
	return w.ResponseWriter.Write(b)
}

func (w *timingWriter) WriteString(s string) (int, error) {
	w.stamp()
	return w.ResponseWriter.WriteString(s)
}

func (w *timingWriter) Flush() {
	w.stamp()
	w.ResponseWriter.Flush()
}

// Unwrap lets http.ResponseController reach the writer below.
func (w *timingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
