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
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// runCommand runs "watch" with the args against a server with the repo
// owner/name (7) and its pipeline 345 (812), whose events and waits srv
// serves. It returns the exit code and what was printed.
func runCommand(t *testing.T, srv *fakeServer, args ...string) (int, string, string) {
	t.Helper()
	return runApp(t, serveFake(t, srv), args...)
}

// serveFake serves the repo owner/name (7) and its pipeline 345 (812),
// whose events and waits srv serves, and returns the address.
func serveFake(t *testing.T, srv *fakeServer) string {
	t.Helper()
	srv.t = t
	mux := http.NewServeMux()
	mux.HandleFunc("/api/repos/lookup/owner/name", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":7,"full_name":"owner/name"}`))
	})
	mux.HandleFunc("/api/repos/7", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":7,"full_name":"owner/name"}`))
	})
	pipeline := func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"id":812,"number":345,"status":"running"}`))
	}
	mux.HandleFunc("/api/repos/7/pipelines/345", pipeline)
	mux.HandleFunc("/api/repos/7/pipelines/latest", pipeline)
	mux.HandleFunc("/api/repos/7/pipelines/347", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, evilBody, http.StatusInternalServerError)
	})
	mux.HandleFunc("/api/repos/7/pipelines/348", func(_ http.ResponseWriter, r *http.Request) {
		select { // a server that does not answer
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	})
	var flakyLookups atomic.Int32
	mux.HandleFunc("/api/repos/7/pipelines/349", func(w http.ResponseWriter, r *http.Request) {
		if flakyLookups.Add(1) <= 2 {
			// a server restarting answers 503 twice
			http.Error(w, "restarting", http.StatusServiceUnavailable)
			return
		}
		pipeline(w, r)
	})
	mux.HandleFunc("/api/repos/7/pipelines/350", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	})
	var lateLookups, outageLookups, restartLookups atomic.Int32
	mux.HandleFunc("/api/v2/pipelines", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("commit") == "late" && lateLookups.Add(1) > 2 {
			// the pipeline of a commit just pushed comes at the third lookup
			q.Set("commit", "abcd")
		}
		if q.Get("commit") == "outage" {
			// a server down for 4 lookups, then 2 with no pipeline yet
			switch n := outageLookups.Add(1); {
			case n <= 4:
				http.Error(w, "restarting", http.StatusServiceUnavailable)
				return
			case n > 6:
				q.Set("commit", "abcd")
			}
		}
		if q.Get("commit") == "restart" {
			// none yet, then a proxy whose server is recreated answers 404
			// twice, then the pipeline came
			switch n := restartLookups.Add(1); {
			case n == 2 || n == 3:
				http.Error(w, "404 page not found", http.StatusNotFound)
				return
			case n > 3:
				q.Set("commit", "abcd")
			}
		}
		assert.Equal(t, "1", q.Get("limit"))
		switch {
		case q.Get("repo") != "owner/name" && q.Get("repo") != "7":
			http.Error(w, "not found", http.StatusNotFound)
		case q.Get("pull_request") == "7", q.Get("commit") == "abcd", q.Get("branch") == "main":
			_, _ = w.Write([]byte(`{"items":[{"id":812,"number":345,"repo":"owner/name","status":"running"}],"event_id":1}`))
		default:
			_, _ = w.Write([]byte(`{"items":[],"event_id":1}`))
		}
	})
	mux.Handle("/api/v2/", srv)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts.URL
}

// runApp runs "watch" with the args against the server at the address.
func runApp(t *testing.T, server string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut lockedBuffer
	code := runCLI(t.Context(), t, &out, &errOut, append([]string{"--server", server, "--token", "secret", "watch"}, args...)...)
	return code, out.String(), errOut.String()
}

// lockedBuffer is a buffer written to from more than one goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runCLI runs woodpecker-cli with the args, as main does, its standard
// output and error written to out and errOut, which may be one writer as
// with 2>&1; the global logger writes to errOut too. It returns the exit
// code.
func runCLI(ctx context.Context, t *testing.T, out, errOut io.Writer, args ...string) int {
	t.Helper()
	logger, level := log.Logger, zerolog.GlobalLevel()
	t.Cleanup(func() {
		log.Logger = logger
		zerolog.SetGlobalLevel(level)
	})
	app := &cli.Command{
		Name:      "woodpecker-cli",
		Flags:     common.GlobalFlags,
		Commands:  []*cli.Command{Command},
		Writer:    out,
		ErrWriter: errOut,
	}
	common.Prepare(app)
	return common.Run(ctx, app, append([]string{"woodpecker-cli"}, args...))
}

func TestCommand(t *testing.T) {
	code, out, _ := runCommand(t, &fakeServer{streams: []string{"success.sse"}, hold: true}, "owner/name", "345")
	assert.Equal(t, ExitSuccess, code)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 6)
	assert.Contains(t, lines[0], "watch              -  running  owner/name #345 (pipeline 812) until finished, events from notice")
	assert.Contains(t, lines[4], "done               -  success  exit 0: #345 success after 122s")
	assert.Equal(t, "END success", lines[5], "the last line is the verdict, as ci_wait words it")

	code, out, _ = runCommand(t, &fakeServer{streams: []string{"failed.sse"}, hold: true}, "--exit-on", "failed", "--level", "summary", "--cause-wait", "0", "7", "last")
	assert.Equal(t, ExitFailed, code)
	assert.Contains(t, out, "owner/name #345 (pipeline 812) until failed\n")
	assert.True(t, strings.HasSuffix(out, "\nMET failed\n"), out)

	code, _, _ = runCommand(t, &fakeServer{streams: []string{"reconnect-2.sse"}, hold: true}, "owner/name")
	assert.Equal(t, ExitFailed, code, "the latest pipeline")
}

// TestCommandCommitLate: a commit just pushed has no pipeline until the
// forge's webhook came; --commit looks again for a while instead of failing.
func TestCommandCommitLate(t *testing.T) {
	findEvery, findWait = 10*time.Millisecond, time.Second
	t.Cleanup(func() { findEvery, findWait = 3*time.Second, 2*time.Minute })
	code, out, errOut := runCommand(t, &fakeServer{streams: []string{"success.sse"}, hold: true}, "--commit", "late", "owner/name")
	assert.Equal(t, ExitSuccess, code)
	assert.Contains(t, errOut, "no pipeline of commit late yet, looking again in 10ms")
	assert.True(t, strings.HasSuffix(out, "\nEND success\n"), out)

	findWait = 50 * time.Millisecond
	code, out, errOut = runCommand(t, &fakeServer{streams: []string{"hold.sse"}}, "--commit", "never", "owner/name")
	assert.Equal(t, ExitError, code)
	assert.Contains(t, errOut, "no pipeline of commit never after 50ms: CI skipped for it, or the webhook is late")
	assert.Equal(t, "ERROR the watch could not run — see the error\n", out)
}

// TestCommandFind: --pr, --commit and --branch watch the latest pipeline of
// a pull request, a commit or a branch.
func TestCommandFind(t *testing.T) {
	for _, args := range [][]string{
		{"--pr", "7", "owner/name"},
		{"--commit", "abcd", "owner/name"},
		{"--branch", "main", "7"},
	} {
		t.Run(args[0], func(t *testing.T) {
			code, out, _ := runCommand(t, &fakeServer{streams: []string{"success.sse"}, hold: true}, args...)
			assert.Equal(t, ExitSuccess, code)
			assert.Contains(t, out, "owner/name #345 (pipeline 812) until finished")
		})
	}
}

func TestCommandErrors(t *testing.T) {
	quickRetries(t)
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"--exit-on", "never", "owner/name", "345"}, `--exit-on: want finished, failed or stalled, not "never"`},
		{[]string{"--level", "chatty", "owner/name", "345"}, `--level: want line or summary, not "chatty"`},
		{[]string{"--severity", "loud", "owner/name", "345"}, `--severity: unknown severity "loud"`},
		{[]string{"owner/name", "first"}, `want a pipeline number or last, not "first"`},
		{[]string{"owner/name", "346"}, "cannot find pipeline 346"},
		{[]string{"owner/name", "345", "extra"}, "want a repository and a pipeline number or last"},
		{[]string{"--timeout", "-1s", "owner/name", "345"}, "--timeout and --cause-wait cannot be negative"},
		{[]string{"--cause-wait", "-1s", "owner/name", "345"}, "--timeout and --cause-wait cannot be negative"},
		{[]string{"owner/name", "347"}, "cannot find pipeline 347: the server answered 500: ?[2Jboom? now\n"},
		{[]string{"--pr", "9", "owner/name"}, "no pipeline of pull request 9"},
		{[]string{"--pr", "7", "owner/name", "345"}, "give a pipeline number or --pr, --commit, --branch, not both"},
		{[]string{"--branch", "main", "other/repo"}, "cannot find the latest pipeline of branch main"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			code, out, errOut := runCommand(t, &fakeServer{streams: []string{"hold.sse"}}, tc.args...)
			assert.Equal(t, ExitError, code)
			assert.Equal(t, "ERROR the watch could not run — see the error\n", out, "a watch that cannot start says so as its verdict")
			assert.Contains(t, errOut, tc.message)
			assert.NotContains(t, errOut, "\x1b")
		})
	}

	code, _, errOut := runCommand(t, &fakeServer{streams: []string{"hold.sse"}}, "--timeout", "200ms", "owner/name", "348")
	assert.Equal(t, ExitTimeout, code, "the timeout bounds the lookups")
	assert.Contains(t, errOut, "the watch timed out after 200ms")

	// the lookup by number is of the older API: the stream is the first
	// contact with API v2, and its 404 is final
	srv := &fakeServer{streams: []string{"404"}}
	code, out, errOut := runCommand(t, srv, "owner/name", "345")
	assert.Equal(t, ExitError, code)
	assert.Contains(t, errOut, "the server does not serve /api/v2/events (404)")
	assert.NotContains(t, errOut, "reconnecting")
	assert.Equal(t, "ERROR the watch could not run — see the error", lastLine(out))
	requests, _, _ := srv.got()
	assert.Len(t, requests, 1, "not tried again")
}

// quickRetries makes a lookup that failed on the way tried again at once,
// for 50ms at most.
func quickRetries(t *testing.T) {
	t.Helper()
	transientEvery, transientMaxDelay, transientWait = time.Millisecond, time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { transientEvery, transientMaxDelay, transientWait = time.Second, 15*time.Second, 2*time.Minute })
}

// TestCommandRetriesTheLookup: a server that answers 5xx or cannot be
// reached at the start is asked again; one that refuses is not.
func TestCommandRetriesTheLookup(t *testing.T) {
	quickRetries(t)
	transientWait = 5 * time.Second
	code, out, errOut := runCommand(t, &fakeServer{streams: []string{"success.sse"}, hold: true}, "owner/name", "349")
	assert.Equal(t, ExitSuccess, code, errOut)
	assert.Equal(t, 2, strings.Count(errOut, "the lookup failed on the way (cannot find pipeline 349: the server answered 503: restarting), trying again in"), errOut)
	assert.True(t, strings.HasSuffix(out, "\nEND success\n"), out)

	code, out, errOut = runCommand(t, &fakeServer{streams: []string{"hold.sse"}}, "owner/name", "350")
	assert.Equal(t, ExitError, code)
	assert.NotContains(t, errOut, "trying again", "a refusal is not tried again")
	assert.Contains(t, errOut, "the server answered 403")
	assert.Equal(t, "ERROR the watch could not run — see the error\n", out)

	transientWait = 50 * time.Millisecond
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	code, out, errOut = runApp(t, down.URL, "owner/name", "345")
	assert.Equal(t, ExitError, code)
	assert.Contains(t, errOut, "the lookup failed on the way", "a server that cannot be reached is tried again")
	assert.Contains(t, errOut, "connection refused")
	assert.Equal(t, "ERROR the watch could not run — see the error\n", out, "and given up on in the end")

	transientWait = 5 * time.Second
	code, _, errOut = runApp(t, down.URL, "--timeout", "100ms", "owner/name", "345")
	assert.Equal(t, ExitTimeout, code, "the timeout bounds the retries")
	assert.Contains(t, errOut, "the watch timed out after 100ms")
}

// TestCommandRetriesCapped: a server that always answers 5xx is given up on
// after transientWait of failures in a row, however long the timeout.
func TestCommandRetriesCapped(t *testing.T) {
	quickRetries(t)
	transientWait = 100 * time.Millisecond
	start := time.Now()
	code, out, errOut := runCommand(t, &fakeServer{streams: []string{"hold.sse"}}, "--timeout", "90m", "owner/name", "347")
	assert.Equal(t, ExitError, code, errOut)
	assert.Contains(t, errOut, "the lookup failed on the way")
	assert.Contains(t, errOut, "the server answered 500")
	assert.Equal(t, "ERROR the watch could not run — see the error\n", out)
	assert.Less(t, time.Since(start), 10*time.Second, "not until the timeout")
}

// TestCommandCommitAfterOutage: the wait for the pipeline of a commit runs
// from the first lookup that found none, so a server down at the start does
// not take it.
func TestCommandCommitAfterOutage(t *testing.T) {
	transientEvery, transientMaxDelay, transientWait = 40*time.Millisecond, 40*time.Millisecond, 5*time.Second
	findEvery, findWait = 10*time.Millisecond, 80*time.Millisecond
	t.Cleanup(func() {
		transientEvery, transientMaxDelay, transientWait = time.Second, 15*time.Second, 2*time.Minute
		findEvery, findWait = 3*time.Second, 2*time.Minute
	})
	code, out, errOut := runCommand(t, &fakeServer{streams: []string{"success.sse"}, hold: true}, "--commit", "outage", "owner/name")
	assert.Equal(t, ExitSuccess, code, errOut)
	assert.Equal(t, 4, strings.Count(errOut, "the lookup failed on the way"), errOut)
	assert.Equal(t, 2, strings.Count(errOut, "no pipeline of commit outage yet"), errOut)
	assert.True(t, strings.HasSuffix(out, "\nEND success\n"), out)
}

func TestTransient(t *testing.T) {
	for err, want := range map[error]bool{
		nil:                                                            false,
		errors.New("want a repository"):                                false,
		&woodpecker.ClientError{StatusCode: 503}:                       true,
		&woodpecker.ClientError{StatusCode: 404}:                       false,
		&woodpecker.ClientError{StatusCode: 401}:                       false,
		&woodpecker.RedirectError{Location: "https://elsewhere"}:       false,
		&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}:            true,
		&net.OpError{Op: "dial", Err: &net.DNSError{IsNotFound: true}}: false,
		context.Canceled:                                               false,
		io.ErrUnexpectedEOF:                                            true,
	} {
		assert.Equal(t, want, transient(err, newServedTracker(0)), "%v", err)
	}
	served := newServedTracker(0)
	served.mark()
	assert.True(t, transient(&woodpecker.ClientError{StatusCode: 404}, served), "a proxy whose server is recreated, once API v2 answered")
	assert.False(t, transient(&woodpecker.ClientError{StatusCode: 404, Code: "not_found"}, served), "the server's own 404")
}

// TestCommandCommitServerRecreated: once the server answered a lookup, a
// 404 without an error of API v2 is a proxy whose server is recreated, and
// the lookup is tried again; a 404 at the first lookup is not.
func TestCommandCommitServerRecreated(t *testing.T) {
	quickRetries(t)
	transientWait = 5 * time.Second
	findEvery, findWait = 10*time.Millisecond, 5*time.Second
	t.Cleanup(func() { findEvery, findWait = 3*time.Second, 2*time.Minute })
	code, out, errOut := runCommand(t, &fakeServer{streams: []string{"success.sse"}, hold: true}, "--commit", "restart", "owner/name")
	assert.Equal(t, ExitSuccess, code, errOut)
	assert.Equal(t, 2, strings.Count(errOut, "the server answered 404"), errOut)
	assert.True(t, strings.HasSuffix(out, "\nEND success\n"), out)

	code, _, errOut = runCommand(t, &fakeServer{streams: []string{"hold.sse"}}, "--commit", "abcd", "other/repo")
	assert.Equal(t, ExitError, code, "a 404 at the first lookup is final")
	assert.NotContains(t, errOut, "trying again")
}

// TestCommandCombinedOutput: with stdout and stderr written to one file, as
// 2>&1 does, the verdict is the last line on every exit, after the error,
// and it is written once.
func TestCommandCombinedOutput(t *testing.T) {
	quickRetries(t)
	commandMaxBackoff, commandRetryBudget = time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { commandMaxBackoff, commandRetryBudget = 0, 0 })
	const errorVerdict = "ERROR the watch could not run — see the error"
	hold := func() *fakeServer { return &fakeServer{streams: []string{"hold.sse"}, hold: true} }
	for _, tc := range []struct {
		name    string
		srv     *fakeServer
		args    []string
		cancel  time.Duration
		code    int
		message string
		verdict string
	}{
		{"timeout", hold(), []string{"--timeout", "200ms", "owner/name", "345"}, 0, ExitTimeout, "the watch timed out after 200ms", "WAIT the watch timed out before the end — watch again"},
		{"lookup timeout", hold(), []string{"--timeout", "200ms", "owner/name", "348"}, 0, ExitTimeout, "the watch timed out after 200ms", "WAIT the watch timed out before the end — watch again"},
		{"error", hold(), []string{"owner/name", "350"}, 0, ExitError, "the server answered 403", errorVerdict},
		{"usage", hold(), []string{"--level", "chatty", "owner/name"}, 0, ExitError, "--level: want line or summary", errorVerdict},
		{"unknown flag", hold(), []string{"--exit-onn", "failed", "owner/name"}, 0, ExitError, "flag provided but not defined: -exit-onn", errorVerdict},
		{"interrupt", hold(), []string{"owner/name", "345"}, 200 * time.Millisecond, ExitInterrupted, "", "WAIT the watch was interrupted — watch again"},
		{"stream refused", &fakeServer{streams: []string{"400evil"}}, []string{"owner/name", "345"}, 0, ExitError, "the server refused the event stream: the server answered 400", errorVerdict},
		{"login refused", &fakeServer{streams: []string{"401"}}, []string{"owner/name", "345"}, 0, ExitError, "the server refused the login to the event stream (401)", errorVerdict},
		{"gave up", &fakeServer{streams: []string{"503"}}, []string{"owner/name", "345"}, 0, ExitError, "gave up on the event stream after 10 attempts in a row", errorVerdict},
		{
			"gave up once served", &fakeServer{streams: []string{"reconnect-1.sse", "503"}},
			[]string{"owner/name", "345"},
			0, ExitError,
			"gave up on the event stream after 200ms of failures in a row", errorVerdict,
		},
		{
			"check failing", &fakeServer{streams: []string{"hold.sse"}, hold: true, waits: []waitAnswer{{status: http.StatusBadRequest, body: "bad"}}},
			[]string{"owner/name", "345"},
			0, ExitError, "cannot read the state of the pipeline: the server answered 400", errorVerdict,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := serveFake(t, tc.srv)
			ctx := t.Context()
			if tc.cancel > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.cancel)
				defer cancel()
			}
			var both lockedBuffer
			code := runCLI(ctx, t, &both, &both, append([]string{"--server", server, "--token", "secret", "watch"}, tc.args...)...)
			assert.Equal(t, tc.code, code)
			assert.Equal(t, tc.verdict, lastLine(both.String()), both.String())
			assert.Equal(t, 1, strings.Count(both.String(), tc.verdict), "one verdict")
			assert.Contains(t, both.String(), tc.message)
		})
	}
}

// TestCommandConfigErrors: a watch whose server or token cannot be loaded
// ends as any watch that cannot run: the error, then the verdict ERROR as
// the last line, and code 3, not the 1 of a failed pipeline.
func TestCommandConfigErrors(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, name := range []string{"STRATIM_SERVER", "STRATIM_TOKEN", "STRATIM_TOKEN_FILE", "WOODPECKER_SERVER", "WOODPECKER_TOKEN"} {
		t.Setenv(name, "")
	}
	for _, tc := range []struct {
		name    string
		env     map[string]string
		args    []string
		message string
	}{
		{"not set up", nil, nil, "woodpecker-cli is not configured"},
		{"no token file", nil, []string{"--server", "https://ci.example.test", "--token-file", "/nonexistent/token"}, "--token-file: open /nonexistent/token"},
		{"mixed", map[string]string{"STRATIM_TOKEN": "secret"}, []string{"--server", "https://ci.example.test"}, "the server and the token come from different places"},
		{"log level", nil, []string{"--log-level", "bogus"}, "unknown logging level: bogus"},
		{"log file", nil, []string{"--log-file", "/nonexistent/dir/log"}, "could not open log file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var both lockedBuffer
			code := runCLI(t.Context(), t, &both, &both, append(tc.args, "watch", "--commit", "abcd", "owner/name")...)
			assert.Equal(t, ExitError, code)
			assert.Equal(t, "ERROR the watch could not run — see the error", lastLine(both.String()), both.String())
			assert.Contains(t, both.String(), tc.message)
		})
	}
}
