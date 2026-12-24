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

package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

var update = flag.Bool("update", false, "rewrite the golden files of the watch")

// waitAnswer is an answer of the wait route: a status and a body, or the
// summary of a 204.
type waitAnswer struct {
	status  int
	body    string
	summary string
	// delay is how long the answer takes.
	delay time.Duration
}

// fakeServer serves recorded event streams, one per connection, and the
// answers of the wait route, one per request; the last of each is repeated.
type fakeServer struct {
	t *testing.T
	// streams are the files of testdata served, or an HTTP status as "503".
	streams []string
	// hold keeps the last stream open until the client goes.
	hold  bool
	waits []waitAnswer

	mu          sync.Mutex
	lastEventID []string
	queries     []string
	waitQueries []string
}

// got are the Last-Event-ID headers and queries of the streams and the
// queries of the waits so far.
func (s *fakeServer) got() (lastEventID, queries, waitQueries []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.lastEventID), slices.Clone(s.queries), slices.Clone(s.waitQueries)
}

func (s *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.URL.Path {
	case "/api/v2/events":
		n := len(s.lastEventID)
		s.lastEventID = append(s.lastEventID, r.Header.Get("Last-Event-ID"))
		s.queries = append(s.queries, r.URL.RawQuery)
		name := s.streams[min(n, len(s.streams)-1)]
		if name == "400evil" {
			http.Error(w, evilBody, http.StatusBadRequest)
			return
		}
		if !strings.HasSuffix(name, ".sse") {
			http.Error(w, "unavailable", map[string]int{"404": http.StatusNotFound, "503": http.StatusServiceUnavailable, "401": http.StatusUnauthorized}[name])
			return
		}
		data, err := os.ReadFile(filepath.Join("testdata", name))
		require.NoError(s.t, err)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(data)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		if (s.hold && n >= len(s.streams)-1) || name == "hold.sse" {
			s.mu.Unlock()
			<-r.Context().Done()
			s.mu.Lock()
		}
	case "/api/v2/pipelines/812/wait":
		n := len(s.waitQueries)
		s.waitQueries = append(s.waitQueries, r.URL.RawQuery)
		answer := waitAnswer{status: http.StatusNoContent}
		if len(s.waits) > 0 {
			answer = s.waits[min(n, len(s.waits)-1)]
		}
		if answer.delay > 0 {
			s.mu.Unlock()
			time.Sleep(answer.delay)
			s.mu.Lock()
		}
		if answer.status == http.StatusNoContent {
			// a wait whose timeout passed
			body, err := json.Marshal(map[string]any{
				"v": 1, "done": false, "met": false, "reason": "timeout", "until": "finished",
				"pipeline": map[string]any{"id": 812, "number": 345, "status": "running"}, "summary": answer.summary,
			})
			require.NoError(s.t, err)
			answer = waitAnswer{status: http.StatusOK, body: string(body)}
		}
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	default:
		http.NotFound(w, r)
	}
}

// evilBody is an answer of a server that tries to drive the terminal.
const evilBody = "\x1b[2Jboom\u202e\tnow\nsecond line"

// watchResult is how a watch went.
type watchResult struct {
	code     int
	err      error
	out, log string
}

// runWatch watches with the severity notice, unless the options give one
// above.
func runWatch(ctx context.Context, t *testing.T, srv *fakeServer, opt Options) (watchResult, *fakeServer) {
	t.Helper()
	return runWatchSeverity(ctx, t, srv, opt)
}

func runWatchSeverity(ctx context.Context, t *testing.T, srv *fakeServer, opt Options) (watchResult, *fakeServer) {
	t.Helper()
	srv.t = t
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	var out, log bytes.Buffer
	opt.Out, opt.Err = &out, &log
	opt.Now = func() time.Time { return time.Date(2026, 11, 6, 3, 9, 59, 0, time.UTC) }
	opt.MaxBackoff = 10 * time.Millisecond
	opt.Jitter = func(d time.Duration) time.Duration { return d }
	if opt.RetryBudget == 0 {
		opt.RetryBudget = 300 * time.Millisecond
	}
	if opt.SummaryInterval == 0 {
		opt.SummaryInterval = time.Millisecond
	}
	if opt.ExitOn == "" {
		opt.ExitOn = ExitOnFinished
	}
	if opt.Level == "" {
		opt.Level = LevelLine
	}
	client := woodpecker.NewClient(ts.URL, ts.Client())
	code, err := Watch(ctx, client, Target{PipelineID: 812, Name: "owner/name #345", Status: "running"}, opt)
	return watchResult{code: code, err: err, out: out.String(), log: log.String()}, srv
}

// golden compares the lines with testdata/<name>.golden.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "golden file; run the test with -update to make it")
	assert.Equal(t, string(want), got)
}

const metFinished = `{"v":1,"done":true,"met":true,"reason":"pipeline_finished","until":"finished","pipeline":{"id":812,"repo_id":7,"repo":"owner/name","number":345,"status":"%s","steps_total":3,"steps_ok":%d,"steps_failed":0},"summary":"#345 %s · %d/3 ok"}`

func finishedAnswer(status string, ok int) waitAnswer {
	return waitAnswer{status: http.StatusOK, body: fmt.Sprintf(metFinished, status, ok, status, ok)}
}

func TestWatchFinished(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{streams: []string{"success.sse"}, hold: true}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	golden(t, "success", got.out)
	_, queries, _ := srv.got()
	assert.Equal(t, []string{"min_severity=notice&pipeline_id=812"}, queries)
}

func TestWatchFailed(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"failed.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, CauseWait: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	golden(t, "failed", got.out)
	assert.NotContains(t, got.out, "Expected equality", "only the first line of the excerpt")
	assert.NotContains(t, got.out, "\x1b", "no escape sequence of the log")
}

// A watch for a stalled step exits on the first step.stalled with code 5; a
// step that resumed does not end it.
func TestWatchStalled(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"stalled.sse"}, hold: true}, Options{ExitOn: ExitOnStalled})
	require.NoError(t, got.err)
	assert.Equal(t, ExitStalled, got.code)
	golden(t, "stalled", got.out)
}

// A step stalled already when the watch starts: the check tells it.
func TestWatchStalledAlready(t *testing.T) {
	body := `{"v":1,"done":true,"met":true,"reason":"step_stalled","until":"stalled","pipeline":{"id":812,"number":345,"status":"running"},"summary":"#345 running · 3/9 ok"}`
	got, srv := runWatch(t.Context(), t, &fakeServer{streams: []string{"hold.sse"}, waits: []waitAnswer{{status: http.StatusOK, body: body}}},
		Options{ExitOn: ExitOnStalled})
	require.NoError(t, got.err)
	assert.Equal(t, ExitStalled, got.code)
	assert.Contains(t, got.out, "exit 5: #345 running · 3/9 ok")
	_, _, waits := srv.got()
	require.Len(t, waits, 1)
	assert.Contains(t, waits[0], "until=stalled")
}

// A watch for a stalled step of a pipeline that ended exits with the code
// of its status.
func TestWatchStalledFinished(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"success.sse"}, hold: true}, Options{ExitOn: ExitOnStalled})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
}

func TestWatchFailedWithoutCause(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"failed.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, Level: LevelSummary})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	golden(t, "failed-summary", got.out)
}

func TestWatchFailedIgnored(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"ignored.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, CauseWait: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code, "an ignored failure is no failure")
	golden(t, "ignored", got.out)
}

func TestWatchDebugSeverity(t *testing.T) {
	got, srv := runWatchSeverity(t.Context(), t, &fakeServer{streams: []string{"success.sse"}, hold: true}, Options{Severity: woodpecker.SeverityDebug})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	_, queries, _ := srv.got()
	assert.Equal(t, []string{"min_severity=debug&pipeline_id=812"}, queries)

	got, srv = runWatch(t.Context(), t, &fakeServer{streams: []string{"success.sse"}, hold: true}, Options{Severity: woodpecker.SeverityError})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code, "the end of the pipeline is followed below the severity printed")
	_, queries, _ = srv.got()
	assert.Equal(t, []string{"min_severity=notice&pipeline_id=812"}, queries)
	golden(t, "severity-error", got.out)
}

func TestWatchReconnect(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{streams: []string{"reconnect-1.sse", "503", "reconnect-2.sse"}, hold: true}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	golden(t, "reconnect", got.out)
	lastEventID, _, _ := srv.got()
	assert.Equal(t, []string{"", "1793934000000101", "1793934000000101"}, lastEventID, "resumed from the last event")
	assert.Contains(t, got.log, "reconnecting in 10ms: the stream ended")
	assert.Contains(t, got.log, "reconnecting in 10ms: the server answered 503: unavailable")
}

func TestWatchTooSlow(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{streams: []string{"too-slow.sse", "reconnect-2.sse"}, hold: true}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	lastEventID, _, _ := srv.got()
	assert.Equal(t, []string{"", "1793934000000041"}, lastEventID)
	assert.Equal(t, "03:09:59  reconnecting in 0s: the server ended the stream: too_slow\n", got.log, "reconnected at once")
}

func TestWatchReset(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"reset.sse"}, hold: true,
		waits: []waitAnswer{{status: http.StatusNoContent}, finishedAnswer("killed", 1)},
	}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitStopped, got.code)
	golden(t, "reset", got.out)
	_, _, waitQueries := srv.got()
	assert.Len(t, waitQueries, 3, "the state read again after the reset, and at the end for the restart to go on with")
}

func TestWatchFinishedAlready(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{finishedAnswer("success", 3)}}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	golden(t, "finished-already", got.out)
}

func TestWatchFailedAlready(t *testing.T) {
	body := `{"v":1,"done":true,"met":true,"reason":"step_failed","until":"failed","pipeline":{"id":812,"repo_id":7,"repo":"owner/name","number":345,"status":"running","steps_total":3,"steps_ok":1,"steps_failed":1},"summary":"#345 running · 1/3 ok · 1 failed"}`
	got, srv := runWatch(t.Context(), t, &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{{status: http.StatusOK, body: body}}},
		Options{ExitOn: ExitOnFailed, CauseWait: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	golden(t, "failed-already", got.out)
	_, _, waitQueries := srv.got()
	assert.Equal(t, "timeout_s=1&until=failed", waitQueries[0])
}

func TestWatchSummary(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"summary.sse"}, hold: true,
		waits: []waitAnswer{{status: http.StatusNoContent, summary: "#345 running · 1/3 ok · ETA 2m"}, finishedAnswer("success", 3)},
	}, Options{Level: LevelSummary})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	golden(t, "summary", got.out)
	_, queries, _ := srv.got()
	assert.Equal(t, []string{"min_severity=info&pipeline_id=812"}, queries)
}

func TestWatchErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		srv     *fakeServer
		message string
	}{
		{"no v2", &fakeServer{streams: []string{"404"}}, "does not serve /api/v2/events (404)"},
		{"login", &fakeServer{streams: []string{"401"}}, "refused the login"},
		{"unauthorized", &fakeServer{streams: []string{"unauthorized.sse"}}, "ended the event stream: unauthorized"},
		{"no wait", &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{{status: http.StatusNotFound, body: `{"error":{"code":"not_found","message":"no route"}}`}}}, "does not serve /api/v2/pipelines/812/wait"},
		{"wait gone", &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{{status: http.StatusNotFound}}}, "cannot read the state of the pipeline after 300ms of failures in a row: the server answered 404"},
		{"gone", &fakeServer{streams: []string{"503"}}, "gave up on the event stream after 10 attempts in a row: the server answered 503: unavailable"},
		{"gone once served", &fakeServer{streams: []string{"reconnect-1.sse", "503"}}, "gave up on the event stream after 300ms of failures in a row: the server answered 503: unavailable"},
		{"refused", &fakeServer{streams: []string{"400evil"}}, "the server refused the event stream: the server answered 400: ?[2Jboom? now"},
		{
			"no state", &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{{status: http.StatusBadGateway, body: evilBody}}},
			"cannot read the state of the pipeline after 300ms of failures in a row: the server answered 502: ?[2Jboom? now",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := runWatch(t.Context(), t, tc.srv, Options{})
			assert.Equal(t, ExitError, got.code)
			require.Error(t, got.err)
			assert.Contains(t, got.err.Error(), tc.message)
			var watchErr *Error
			require.ErrorAs(t, got.err, &watchErr)
			assert.Equal(t, ExitError, watchErr.ExitCode())
			assert.NotContains(t, got.err.Error(), "\x1b")
			assert.NotContains(t, got.err.Error(), "\n")
			assert.NotContains(t, got.err.Error(), "second line", "the first line of an answer")
			assert.NotContains(t, got.log, "\x1b")
			assert.Equal(t, "ERROR the watch could not run — see the error", lastLine(got.out), "a watch that cannot run says so last")
		})
	}

	srv := &fakeServer{streams: []string{"503"}}
	_, _ = runWatch(t.Context(), t, srv, Options{})
	requests, _, _ := srv.got()
	assert.Len(t, requests, 10, "as many requests as attempts")
}

func TestWatchTimeout(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"hold.sse"}, hold: true}, Options{Timeout: 100 * time.Millisecond})
	assert.Equal(t, ExitTimeout, got.code)
	require.Error(t, got.err)
	assert.Equal(t, "the watch timed out after 100ms", got.err.Error())
	assert.Equal(t, "WAIT the watch timed out before the end — watch again", lastLine(got.out))
}

func TestWatchInterrupted(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	got, _ := runWatch(ctx, t, &fakeServer{streams: []string{"hold.sse"}, hold: true}, Options{Timeout: time.Minute})
	assert.Equal(t, ExitInterrupted, got.code)
	require.Error(t, got.err)
	assert.Empty(t, got.err.Error(), "nothing to tell")
	assert.Equal(t, "WAIT the watch was interrupted — watch again", lastLine(got.out))
}

func TestClean(t *testing.T) {
	assert.Equal(t, "plain · text", clean("plain · text"))
	assert.Equal(t, "?[31mred?[0m a b  c", clean("\x1b[31mred\x1b[0m a\tb\r\nc"))
	assert.Equal(t, "?evil", clean("\u202eevil"))
	assert.Equal(t, "abc…", cut("abcdef", 4))
	assert.Equal(t, "abc", cut("abc", 4))
}

func TestWatchCheckRetried(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"hold.sse"}, hold: true,
		waits: []waitAnswer{{status: http.StatusServiceUnavailable}, {status: http.StatusTooManyRequests}, finishedAnswer("success", 3)},
	}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	_, _, waits := srv.got()
	assert.Len(t, waits, 3)
	assert.Contains(t, got.log, "cannot read the state of the pipeline, again in 10ms: the server answered 503")
}

func TestWatchIdleStream(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{streams: []string{"hold.sse", "reconnect-2.sse"}, hold: true}, Options{IdleTimeout: 50 * time.Millisecond})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	lastEventID, _, _ := srv.got()
	assert.Equal(t, []string{"", "1793934000000040"}, lastEventID, "a quiet stream is taken for dead and reconnected to")
	assert.Contains(t, got.log, "reconnecting in 10ms: no frame for 50ms")
}

func TestWatchEndWhileCauseWaited(t *testing.T) {
	// the pipeline ends while the cause of its failure is waited for: the
	// verdict is of the end, as ci_wait words it, the code of the failure
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"failed-then-end.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, CauseWait: 50 * time.Millisecond})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	assert.Equal(t, "END failure · met failed", lastLine(got.out))
}

func TestWatchCauseWaitPasses(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"failed-no-cause.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, CauseWait: 50 * time.Millisecond})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	golden(t, "failed-no-cause", got.out)
}

func TestWatchSummaryCause(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"failed.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, Level: LevelSummary, CauseWait: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	golden(t, "failed-summary-cause", got.out)
}

func TestWatchWorkflowFailed(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"workflow-failed.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, CauseWait: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	golden(t, "workflow-failed", got.out)
}

// A workflow a restart took over fails in another pipeline: no event of the
// stream tells it, the state does.
func TestWatchTakenOverFailed(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"hold.sse"},
		waits: []waitAnswer{{status: http.StatusNoContent}, {status: http.StatusNoContent}, {status: http.StatusOK, body: `{"v":1,"done":true,"met":true,` +
			`"reason":"workflow_failed","until":"failed","pipeline":{"id":812,"number":345,"status":"running"},"summary":"#345 running"}`}},
	}, Options{ExitOn: ExitOnFailed, FailedInterval: time.Millisecond, Timeout: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	assert.Equal(t, "MET failed", lastLine(got.out))
}

// A pipeline that ended red, all of which restarts ran again, names the one to
// go on with, before the verdict.
func TestWatchSuperseded(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{hold: true, streams: []string{"hold.sse"}, waits: []waitAnswer{{status: http.StatusOK, body: `{"v":1,"done":true,` +
		`"met":true,"reason":"pipeline_finished","until":"finished","pipeline":{"id":812,"number":345,"status":"failure","superseded_by":347,"superseded_by_id":990},"summary":"#345 failure"}`}}}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	assert.Equal(t, "END failure", lastLine(got.out))
	assert.Contains(t, got.out, "go on with pipeline 990 #347\nEND failure")
}

func TestWatchFailedAlreadyStatuses(t *testing.T) {
	for _, tc := range []struct {
		reason, status string
		met            bool
		code           int
	}{
		{woodpecker.PipelineWaitReasonPipelineFailed, woodpecker.StatusTimeout, true, ExitFailed},
		{woodpecker.PipelineWaitReasonPipelineFailed, woodpecker.StatusError, true, ExitStopped},
		{woodpecker.PipelineWaitReasonPipelineFinished, woodpecker.StatusKilled, false, ExitStopped},
		{woodpecker.PipelineWaitReasonWorkflowFailed, woodpecker.StatusRunning, true, ExitFailed},
		// a pipeline that ended has the code and verdict of its end
		{woodpecker.PipelineWaitReasonStepFailed, woodpecker.StatusError, true, ExitStopped},
		{woodpecker.PipelineWaitReasonStepFailed, woodpecker.StatusRunning, true, ExitFailed},
	} {
		t.Run(tc.reason+" "+tc.status, func(t *testing.T) {
			body := fmt.Sprintf(`{"v":1,"done":true,"met":%t,"reason":%q,"until":"failed","pipeline":{"id":812,"repo_id":7,"repo":"owner/name","number":345,"status":%q,"steps_total":3,"steps_ok":1,"steps_failed":1},"summary":"#345 %s · 1/3 ok · 1 failed"}`,
				tc.met, tc.reason, tc.status, tc.status)
			got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{{status: http.StatusOK, body: body}}},
				Options{ExitOn: ExitOnFailed, CauseWait: time.Minute})
			require.NoError(t, got.err)
			assert.Equal(t, tc.code, got.code)
			assert.Contains(t, got.out, fmt.Sprintf("  done               -  %s  exit %d: #345 %s · 1/3 ok · 1 failed\n", tc.status, tc.code, tc.status))
			want := "MET failed"
			if verdict.Ended(tc.status) {
				want = verdict.EndLine(tc.status, ExitOnFailed, tc.met)
			}
			assert.Equal(t, want, lastLine(got.out))
		})
	}
}

func TestWatchPipelineEndCodes(t *testing.T) {
	// the end of the pipeline gives the code of its status, also when
	// watched for a failure
	for status, code := range map[string]int{"error": ExitStopped, "timeout": ExitFailed, "killed": ExitStopped} {
		for _, exitOn := range []string{ExitOnFinished, ExitOnFailed} {
			t.Run(status+" "+exitOn, func(t *testing.T) {
				got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"finished-" + status + ".sse"}, hold: true}, Options{ExitOn: exitOn})
				require.NoError(t, got.err)
				assert.Equal(t, code, got.code)
				assert.Contains(t, got.out, fmt.Sprintf("  done               -  %s  exit %d: #345 %s after 122s\n", status, code, status))
			})
		}
	}
}

func TestWatchFailureSeenThenStopped(t *testing.T) {
	// a failure seen ends the watch as one while its cause is waited for
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"failed-then-unauthorized.sse"}}, Options{ExitOn: ExitOnFailed, CauseWait: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code, "the stream ended for good")
	assert.Contains(t, got.out, "  done               -  failure  exit 1: #345 build/test failure after 31s, exit 1\n")
	assert.Contains(t, got.log, "no cause of the failure: the server ended the event stream: unauthorized")

	got, _ = runWatch(t.Context(), t, &fakeServer{streams: []string{"failed-no-cause.sse"}, hold: true},
		Options{ExitOn: ExitOnFailed, CauseWait: time.Minute, Timeout: 200 * time.Millisecond})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code, "the timeout passed")
	assert.Contains(t, got.out, "  done               -  timeout  exit 1: #345 build/test timeout after 60s\n")

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	got, _ = runWatch(ctx, t, &fakeServer{streams: []string{"failed-no-cause.sse"}, hold: true}, Options{ExitOn: ExitOnFailed, CauseWait: time.Minute})
	assert.Equal(t, ExitInterrupted, got.code, "Ctrl-C")
}

func TestWatchEvilType(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"evil-type.sse"}, hold: true}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	assert.NotContains(t, got.out, "\x1b")
	assert.NotContains(t, got.out, "\u202e")
	assert.Contains(t, got.out, "03:11:00  step.?[2Jodd?      -  success  #345 odd\n")
}

func TestWatchOddFrames(t *testing.T) {
	// a reset without a reason, an event of another pipeline, an end that
	// does not decode: the state read again ends the watch
	finished := finishedAnswer("success", 3)
	// the reset has the state read again as well: its answer comes after the
	// frames that follow, or the watch ends before it has read them
	finished.delay = 500 * time.Millisecond
	got, srv := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"odd.sse"}, hold: true,
		waits: []waitAnswer{{status: http.StatusNoContent}, finished},
	}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	golden(t, "odd", got.out)
	assert.Contains(t, got.log, "cannot read a pipeline.finished event, reading the state of the pipeline")
	_, _, waits := srv.got()
	assert.GreaterOrEqual(t, len(waits), 2)
}

func TestWatchSummaryThrottled(t *testing.T) {
	got, srv := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"many.sse"}, hold: true,
		waits: []waitAnswer{
			{status: http.StatusNoContent, summary: "#345 running · 0/30 ok"},
			{status: http.StatusNoContent, summary: "#345 running · 30/30 ok"},
			finishedAnswer("success", 3),
		},
	}, Options{Level: LevelSummary, SummaryInterval: 300 * time.Millisecond, Timeout: time.Second})
	assert.Equal(t, ExitTimeout, got.code)
	_, _, waits := srv.got()
	assert.Len(t, waits, 2, "30 events: the check at the start and one put off after it")
	assert.Contains(t, got.out, "#345 running · 30/30 ok")
}

// lastLine is the last line of the output of a watch.
func lastLine(out string) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return lines[len(lines)-1]
}

// TestWatchServerRecreated: once the stream gave a frame, a 404 without an
// error of API v2 is a proxy whose server is recreated: the watch
// reconnects and ends with the end of the pipeline.
func TestWatchServerRecreated(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: []string{"reconnect-1.sse", "404", "404", "reconnect-2.sse"}, hold: true}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	assert.Equal(t, "END failure", lastLine(got.out))
	assert.Equal(t, 2, strings.Count(got.log, "reconnecting in 10ms: the server answered 404"), got.log)
}

// TestWatchCheckServerRecreated: the same for a check of the state after
// the stream started.
func TestWatchCheckServerRecreated(t *testing.T) {
	got, _ := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"hold.sse"}, hold: true,
		waits: []waitAnswer{{status: http.StatusNotFound}, {status: http.StatusBadGateway}, finishedAnswer("success", 3)},
	}, Options{})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	assert.Equal(t, "END success", lastLine(got.out))
	assert.Contains(t, got.log, "cannot read the state of the pipeline, again in 10ms: the server answered 404")
}

// TestWatchBlocked: a pipeline that waits for an approval is told once,
// and so is the verdict of a watch that timed out meanwhile.
func TestWatchBlocked(t *testing.T) {
	blocked := `{"v":1,"done":false,"met":false,"reason":"timeout","until":"finished","pipeline":{"id":812,"number":345,"status":"blocked"},"summary":"#345 blocked"}`
	got, _ := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{{status: http.StatusOK, body: blocked}},
	}, Options{Timeout: 300 * time.Millisecond})
	assert.Equal(t, ExitTimeout, got.code)
	assert.Equal(t, 1, strings.Count(got.out, "blocked  the pipeline waits for the approval of a person"), got.out)
	assert.Equal(t, "WAIT the watch timed out before the end: the pipeline was blocked when last seen, it waits for the approval of a person — watch again", lastLine(got.out))
}

// TestWatchBlockedStale: a check that read "blocked" before the stream told
// that the pipeline started does not put "blocked" back.
func TestWatchBlockedStale(t *testing.T) {
	blocked := `{"v":1,"done":false,"met":false,"reason":"timeout","until":"finished","pipeline":{"id":812,"number":345,"status":"blocked"},"summary":"#345 blocked"}`
	got, srv := runWatch(t.Context(), t, &fakeServer{
		streams: []string{"started.sse"}, hold: true,
		waits: []waitAnswer{{status: http.StatusOK, body: blocked, delay: 100 * time.Millisecond}},
	}, Options{Timeout: 400 * time.Millisecond})
	assert.Equal(t, ExitTimeout, got.code)
	_, _, waits := srv.got()
	require.NotEmpty(t, waits, "the check ran")
	assert.NotContains(t, got.out, "approval", "no blocked line: the pipeline started since")
	assert.Equal(t, "WAIT the watch timed out before the end — watch again", lastLine(got.out))
}

// TestWatchServedRetryBudget: once API v2 answered, the stream and the
// checks are retried for the time of the failures in a row, beyond the
// count of attempts; past it the watch ends with ERROR naming the time.
func TestWatchServedRetryBudget(t *testing.T) {
	streams := []string{"reconnect-1.sse"}
	for range woodpecker.DefaultEventsMaxAttempts + 2 {
		streams = append(streams, "503")
	}
	got, _ := runWatch(t.Context(), t, &fakeServer{streams: append(streams, "reconnect-2.sse"), hold: true}, Options{RetryBudget: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitFailed, got.code)
	assert.Equal(t, "END failure", lastLine(got.out))
	assert.Equal(t, woodpecker.DefaultEventsMaxAttempts+2, strings.Count(got.log, "the server answered 503"), got.log)

	var waits []waitAnswer
	for range woodpecker.DefaultEventsMaxAttempts + 2 {
		waits = append(waits, waitAnswer{status: http.StatusBadGateway})
	}
	got, srv := runWatch(t.Context(), t, &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: append(waits, finishedAnswer("success", 3))},
		Options{RetryBudget: time.Minute})
	require.NoError(t, got.err)
	assert.Equal(t, ExitSuccess, got.code)
	assert.Equal(t, "END success", lastLine(got.out))
	_, _, waitQueries := srv.got()
	assert.Len(t, waitQueries, woodpecker.DefaultEventsMaxAttempts+3)

	got, _ = runWatch(t.Context(), t, &fakeServer{streams: []string{"reconnect-1.sse", "503"}}, Options{RetryBudget: 200 * time.Millisecond})
	assert.Equal(t, ExitError, got.code)
	require.Error(t, got.err)
	assert.Equal(t, "gave up on the event stream after 200ms of failures in a row: the server answered 503: unavailable", got.err.Error())
	assert.Equal(t, "ERROR the watch could not run — see the error", lastLine(got.out))

	got, _ = runWatch(t.Context(), t, &fakeServer{streams: []string{"reconnect-1.sse", "503"}}, Options{RetryBudget: time.Minute, Timeout: 300 * time.Millisecond})
	assert.Equal(t, ExitTimeout, got.code, "the timeout bounds the retries")
	assert.Equal(t, "WAIT the watch timed out before the end — watch again", lastLine(got.out))
}

// TestServedTracker: a bare 404 is retried only once API v2 answered, and
// the failures in a row are bounded by attempts before, by time after;
// any success starts the time again.
func TestServedTracker(t *testing.T) {
	s := newServedTracker(50 * time.Millisecond)
	bare404 := &woodpecker.ClientError{StatusCode: http.StatusNotFound}
	assert.False(t, s.retryable(bare404))
	assert.True(t, s.retryable(&woodpecker.ClientError{StatusCode: http.StatusBadGateway}))
	assert.False(t, s.giveUp(9, 10))
	assert.True(t, s.giveUp(10, 10))

	s.mark()
	assert.True(t, s.retryable(bare404))
	assert.False(t, s.retryable(&woodpecker.ClientError{StatusCode: http.StatusNotFound, Code: "not_found"}))
	assert.False(t, s.retryable(&woodpecker.EventsGaveUpError{Attempts: 3, Err: bare404}))
	assert.False(t, s.giveUp(100, 10), "attempts do not count once served")
	time.Sleep(60 * time.Millisecond)
	assert.True(t, s.giveUp(101, 10))
	s.mark()
	assert.False(t, s.giveUp(102, 10), "a success starts the time again")
}

func TestNothingAfterTheVerdict(t *testing.T) {
	var out strings.Builder
	w := &watcher{opt: Options{Out: &out, Err: &out, Now: time.Now, Location: time.UTC}}
	w.logf("before")
	w.verdict("END success", 0, "success", "ended")
	w.logf("reconnecting in 2.5s: context canceled")
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	assert.Equal(t, "END success", lines[len(lines)-1])
	assert.NotContains(t, out.String(), "reconnecting")
}
