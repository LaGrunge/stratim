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
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// unmatchedRoute is the route label of a request no route matched: the
// web UI's files, say.
const unmatchedRoute = "unmatched"

// Timing times each request into sli.HTTP on the clock now, by method,
// route and status class. Streams and long polls, which last as long as
// their client wants, are left out.
func Timing(now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = unmatchedRoute
		}
		if longLived(route) {
			return
		}
		sli.Since(sli.HTTP.WithLabelValues(c.Request.Method, route, statusClass(c.Writer.Status())), start, now())
	}
}

// longLived tells the routes of streams and long polls.
func longLived(route string) bool {
	return strings.Contains(route, "/api/stream/") ||
		strings.HasSuffix(route, "/api/v2/events") ||
		strings.HasSuffix(route, "/wait")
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
