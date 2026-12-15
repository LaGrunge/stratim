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

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakeGit(remotes map[string]string, branch, commit string) func(context.Context, string, ...string) (string, error) {
	return func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "remote get-url upstream":
			if u, ok := remotes["upstream"]; ok {
				return u, nil
			}
		case "remote get-url origin":
			if u, ok := remotes["origin"]; ok {
				return u, nil
			}
		case "symbolic-ref --short -q HEAD":
			return branch, nil
		case "rev-parse -q --verify HEAD":
			return commit, nil
		}
		return "", errors.New("exit status 1")
	}
}

// runBridge passes the lines to the bridge and gives what it answered, a line
// each.
func runBridge(t *testing.T, b *Bridge, lines ...string) []string {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, b.Run(t.Context(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out))
	answers := strings.Split(strings.TrimSpace(out.String()), "\n")
	if answers[0] == "" {
		return nil
	}
	return answers
}

func TestBridgePasses(t *testing.T) {
	var mu sync.Mutex
	var got []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r)
		mu.Unlock()
		switch {
		case strings.Contains(string(body), `"ci_wait"`):
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, ": running\n\n: running\n\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"content\":[]}}\n\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{\n  \"jsonrpc\": \"2.0\", \"id\": 2, \"result\": {}\n}")
		}
	}))
	t.Cleanup(srv.Close)

	b := &Bridge{
		Server: srv.URL + "/", Token: "stb_secret",
		Git: fakeGit(map[string]string{"origin": "git@github.com:me/stratim.git", "upstream": "https://github.com/lagrunge/stratim"}, "feat/mcp", "9f3c2ab"),
	}
	answers := runBridge(t, b,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ci_status"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"ci_wait","arguments":{"pipeline":1,"timeout_s":300}}}`,
	)
	require.Len(t, answers, 2)
	assert.ElementsMatch(t, []string{
		`{"jsonrpc":"2.0","id":2,"result":{}}`,
		`{"jsonrpc":"2.0","id":3,"result":{"content":[]}}`,
	}, answers, "one line each, the stream's message")

	require.Len(t, got, 2, "notifications are not sent")
	for _, r := range got {
		assert.Equal(t, "/api/v2/mcp", r.URL.Path)
		assert.Equal(t, "stb_secret", r.Header.Get("X-Stratim-Token"))
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Equal(t, "lagrunge/stratim,me/stratim", r.Header.Get("X-Stratim-Repo"), "the upstream first")
		assert.Equal(t, "feat/mcp", r.Header.Get("X-Stratim-Branch"))
		assert.Equal(t, "9f3c2ab", r.Header.Get("X-Stratim-Commit"))
		assert.Contains(t, r.Header.Get("Accept"), "text/event-stream")
	}

	// a personal token, a repo set, read-only
	got = nil
	b = &Bridge{Server: srv.URL, Token: "personal", ReadOnly: true, Repo: "x/y", Git: fakeGit(nil, "", "")}
	runBridge(t, b, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	require.Len(t, got, 1)
	assert.Equal(t, "/api/v2/mcp/readonly", got[0].URL.Path)
	assert.Equal(t, "Bearer personal", got[0].Header.Get("Authorization"))
	assert.Equal(t, "x/y", got[0].Header.Get("X-Stratim-Repo"))
	assert.Empty(t, got[0].Header.Get("X-Stratim-Branch"), "detached")
}

// What the server cannot answer is told as a tool's error the model reads,
// with what to do about it.
func TestBridgeFailures(t *testing.T) {
	t.Setenv("STRATIM_INSECURE_HTTP", "")
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Stratim-Token") == "stb_noscope" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"missing_scope","message":"missing scope: read","scope":"read","retryable":false}}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(refused.Close)
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ci_status"}}`
	for name, c := range map[string]struct {
		b    *Bridge
		line string
		want string
	}{
		"unauthorized": {
			&Bridge{Server: refused.URL, Token: "stb_bad"}, call,
			`{"jsonrpc":"2.0","id":1,"result":{"content":[{"text":"unauthorized: the server refused the token; set a valid one with woodpecker-cli setup or STRATIM_TOKEN","type":"text"}],"isError":true}}`,
		},
		"missing scope": {
			&Bridge{Server: refused.URL, Token: "stb_noscope"}, call,
			`{"jsonrpc":"2.0","id":1,"result":{"content":[{"text":"missing_scope: missing scope: read","type":"text"}],"isError":true}}`,
		},
		"list unauthorized": {
			&Bridge{Server: refused.URL, Token: "stb_bad"}, `{"jsonrpc":"2.0","id":"l","method":"tools/list"}`,
			`{"error":{"code":-32603,"message":"unauthorized: the server refused the token; set a valid one with woodpecker-cli setup or STRATIM_TOKEN"},"id":"l","jsonrpc":"2.0"}`,
		},
		"not configured": {
			&Bridge{}, call,
			`{"jsonrpc":"2.0","id":1,"result":{"content":[{"text":"` + notConfigured + `","type":"text"}],"isError":true}}`,
		},
		"not https": {
			&Bridge{Server: "http://ci.example.com", Token: "stb_x"}, call,
			`{"jsonrpc":"2.0","id":1,"result":{"content":[{"text":"not configured: the server address http://ci.example.com is not https: ` +
				`the token would cross the network in the clear; use https://, or set STRATIM_INSECURE_HTTP=1 to allow it","type":"text"}],"isError":true}}`,
		},
		"a refused pair": {
			&Bridge{Problem: "the server and the token come from different places"}, call,
			`{"jsonrpc":"2.0","id":1,"result":{"content":[{"text":"not configured: the server and the token come from different places","type":"text"}],"isError":true}}`,
		},
		"not JSON": {
			&Bridge{}, `{"jsonrpc":`,
			`{"error":{"code":-32700,"message":"not a JSON-RPC message: unexpected end of JSON input"},"id":null,"jsonrpc":"2.0"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c.b.Git = fakeGit(nil, "", "")
			answers := runBridge(t, c.b, c.line)
			require.Len(t, answers, 1)
			assert.JSONEq(t, c.want, answers[0])
		})
	}

	b := &Bridge{Server: down.URL, Token: "stb_x", Git: fakeGit(nil, "", "")}
	answers := runBridge(t, b, call)
	require.Len(t, answers, 1)
	assert.Contains(t, answers[0], `"isError":true`)
	assert.Contains(t, answers[0], "unavailable: cannot reach "+down.URL)
}

// A bridge without a server starts, and tells how to set it up.
func TestBridgeUnconfigured(t *testing.T) {
	answers := runBridge(t, &Bridge{},
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	require.Len(t, answers, 2)
	joined := strings.Join(answers, "\n")
	assert.Contains(t, joined, `"protocolVersion":"2025-06-18"`)
	assert.Contains(t, joined, "run woodpecker-cli setup")
}

// A request the agent cancels is not waited for, nor answered.
func TestBridgeCancel(t *testing.T) {
	started, ended := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body) // the server sees a client go only once it read the body
		close(started)
		<-r.Context().Done()
		close(ended)
	}))
	t.Cleanup(srv.Close)
	in, feed := io.Pipe()
	var out bytes.Buffer
	b := &Bridge{Server: srv.URL, Token: "stb_x", Git: fakeGit(nil, "", "")}
	done := make(chan error, 1)
	go func() { done <- b.Run(t.Context(), in, &out) }()

	_, _ = io.WriteString(feed, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ci_wait"}}`+"\n")
	<-started
	_, _ = io.WriteString(feed, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":5}}`+"\n") //nolint:misspell // the name of the method
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the request was not canceled")
	}
	feed.Close()
	require.NoError(t, <-done)
	assert.Empty(t, out.String())
}

func TestRepoOf(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:LaGrunge/stratim.git":          "LaGrunge/stratim",
		"https://github.com/LaGrunge/stratim":          "LaGrunge/stratim",
		"https://github.com/LaGrunge/stratim.git/":     "LaGrunge/stratim",
		"ssh://git@gitlab.example:2222/g/sub/repo.git": "g/sub/repo",
		"https://user:pw@gitea.example/o/r.git":        "o/r",
		"/home/me/repos/stratim":                       "",
		"stratim":                                      "",
	} {
		assert.Equal(t, want, RepoOf(remote), remote)
	}
}

// A message too long is refused, and the next one taken.
func TestBridgeTooLong(t *testing.T) {
	long := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("x", maxMessage) + `"}}`
	answers := runBridge(t, &Bridge{Git: fakeGit(nil, "", "")}, long, "", "   ", `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	require.Len(t, answers, 2)
	assert.Contains(t, answers[0], `"code":-32600`)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":2,"result":{}}`, answers[1])
}

// A server that redirects gets no token sent on: the answer says where it
// redirects to.
func TestBridgeRedirect(t *testing.T) {
	var elsewhere []string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		elsewhere = append(elsewhere, r.Header.Get("X-Stratim-Token"))
	}))
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.RedirectHandler(other.URL+"/api/v2/mcp", http.StatusMovedPermanently))
	t.Cleanup(srv.Close)
	b := &Bridge{Server: srv.URL, Token: "stb_x", Git: fakeGit(nil, "", "")}
	answers := runBridge(t, b, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ci_status"}}`)
	require.Len(t, answers, 1)
	assert.Contains(t, answers[0], "redirects to "+other.URL+"/api/v2/mcp")
	assert.Empty(t, elsewhere)
}

// A redirect on the server is followed, with the token.
func TestBridgeRedirectOnTheServer(t *testing.T) {
	var tokens []string
	mux := http.NewServeMux()
	mux.Handle("/api/v2/mcp", http.RedirectHandler("/moved/mcp", http.StatusTemporaryRedirect))
	mux.HandleFunc("/moved/mcp", func(w http.ResponseWriter, r *http.Request) {
		tokens = append(tokens, r.Header.Get("X-Stratim-Token"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	b := &Bridge{Server: srv.URL + "/", Token: "stb_x", Git: fakeGit(nil, "", "")}
	answers := runBridge(t, b, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ci_status"}}`)
	require.Len(t, answers, 1)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{}}`, answers[0])
	assert.Equal(t, []string{"stb_x"}, tokens)
}

// The agent leaving, or a signal, ends the bridge and the requests it runs.
func TestBridgeEnds(t *testing.T) {
	ended := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		<-r.Context().Done()
		close(ended)
	}))
	t.Cleanup(srv.Close)

	// stdin closed while a wait runs
	drain := drainTimeout
	drainTimeout = 50 * time.Millisecond
	t.Cleanup(func() { drainTimeout = drain })
	b := &Bridge{Server: srv.URL, Token: "stb_x", Git: fakeGit(nil, "", "")}
	var out bytes.Buffer
	require.NoError(t, b.Run(t.Context(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ci_wait"}}`+"\n"), &out))
	<-ended

	// a signal while stdin stays open
	in, feed := io.Pipe()
	t.Cleanup(func() { feed.Close() })
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx, in, &out) }()
	cancel(errors.New("SIGTERM"))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge did not end")
	}
}

// TestRetryable pins which answers a ci_wait asks again after: those the
// rule of woodpecker.RetryableStatus tells, with an error of API v2 or
// without, and nothing before the server answered once.
func TestRetryable(t *testing.T) {
	envelope := []byte(`{"error":{"code":"internal","message":"boom"}}`)
	for _, c := range []struct {
		err    error
		served bool
		want   bool
	}{
		{&statusError{status: http.StatusBadGateway}, true, true},
		{&statusError{status: http.StatusServiceUnavailable, body: envelope}, true, true},
		{&statusError{status: http.StatusGatewayTimeout}, true, true},
		{&statusError{status: http.StatusInternalServerError}, true, true},
		{&statusError{status: http.StatusInternalServerError, body: envelope}, true, false},
		{&statusError{status: http.StatusTooManyRequests}, true, true},
		{&statusError{status: http.StatusTooManyRequests, body: envelope}, true, false},
		{&statusError{status: http.StatusNotFound}, true, true},
		{&statusError{status: http.StatusNotFound, body: envelope}, true, false},
		{&statusError{status: http.StatusUnauthorized}, true, false},
		{&statusError{status: http.StatusBadRequest, body: envelope}, true, false},
		{&statusError{status: http.StatusBadGateway}, false, false},
		{&statusError{status: http.StatusNotFound}, false, false},
		{&unreachableError{err: errors.New("connection refused")}, true, true},
		{&unreachableError{err: errors.New("connection refused")}, false, false},
	} {
		b := &Bridge{}
		b.served.Store(c.served)
		assert.Equal(t, c.want, b.retryable(c.err), "%v served=%t", c.err, c.served)
	}
}

// shortRetries makes the pauses of the retries short for a test.
func shortRetries(t *testing.T, first, most, away time.Duration) {
	t.Helper()
	f, m, a := retryFirst, retryMax, maxAway
	retryFirst, retryMax, maxAway = first, most, away
	t.Cleanup(func() { retryFirst, retryMax, maxAway = f, m, a })
}

// scripted is a server that answers each request with the next of its
// answers, the last one again once they are used up, and keeps the bodies.
type scripted struct {
	mu      sync.Mutex
	answers []func(http.ResponseWriter)
	bodies  []string
	at      []time.Time
}

func (s *scripted) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.bodies = append(s.bodies, string(body))
	s.at = append(s.at, time.Now())
	answer := s.answers[min(len(s.bodies), len(s.answers))-1]
	s.mu.Unlock()
	answer(w)
}

func (s *scripted) requests() ([]string, []time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.bodies), slices.Clone(s.at)
}

func status(code int, body string, header ...string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

func answered(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":7,"result":{"content":[{"type":"text","text":"END success"}]}}`)
}

// cutStream starts a stream of server-sent events and ends it before the
// answer.
func cutStream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, ": running\n\n")
}

// waitBridge is a bridge to the server, set up as Run sets it up, which
// served before when served is set, and what it writes.
func waitBridge(t *testing.T, srv *httptest.Server, served bool) (*Bridge, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	b := &Bridge{Server: srv.URL, Token: "stb_x", Git: fakeGit(nil, "", ""), out: &out, client: srv.Client()}
	b.served.Store(served)
	return b, &out
}

func waitCall(timeoutS int) (message, []byte) {
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"ci_wait","arguments":{"pipeline":1,"timeout_s":%d}}}`, timeoutS)
	var msg message
	_ = json.Unmarshal([]byte(body), &msg)
	return msg, []byte(body)
}

// A ci_wait whose server is away is asked again after a pause that grows,
// with what is left of its window, and passes the answer once there is one.
func TestBridgeWaitRetries(t *testing.T) {
	t.Setenv("STRATIM_INSECURE_HTTP", "1")
	shortRetries(t, 50*time.Millisecond, 100*time.Millisecond, time.Minute)
	s := &scripted{answers: []func(http.ResponseWriter){
		status(http.StatusBadGateway, ""),
		status(http.StatusInternalServerError, "forward auth failed"),
		cutStream,
		answered,
	}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	b, out := waitBridge(t, srv, true)
	msg, body := waitCall(30)
	b.handled(t.Context(), msg, body)

	assert.JSONEq(t, `{"jsonrpc":"2.0","id":7,"result":{"content":[{"type":"text","text":"END success"}]}}`, strings.TrimSpace(out.String()))
	bodies, at := s.requests()
	require.Len(t, bodies, 4)
	for i, want := range []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 100 * time.Millisecond} {
		assert.GreaterOrEqual(t, at[i+1].Sub(at[i]), want, "pause %d", i)
	}
	assert.Contains(t, bodies[0], `"timeout_s":30`)
	assert.Contains(t, bodies[1], `"timeout_s":29`, "what is left of the window")
	assert.Zero(t, b.awaySince, "the server answered: no longer away")
}

// A 429 of the proxy is asked again after the pause it asks for.
func TestBridgeWaitRetryAfter(t *testing.T) {
	t.Setenv("STRATIM_INSECURE_HTTP", "1")
	shortRetries(t, 10*time.Millisecond, 10*time.Millisecond, time.Minute)
	s := &scripted{answers: []func(http.ResponseWriter){status(http.StatusTooManyRequests, "too many", "Retry-After", "1"), answered}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	b, out := waitBridge(t, srv, true)
	msg, body := waitCall(5)
	b.handled(t.Context(), msg, body)
	assert.Contains(t, out.String(), "END success")
	_, at := s.requests()
	require.Len(t, at, 2)
	assert.GreaterOrEqual(t, at[1].Sub(at[0]), time.Second)
}

// A window used up while the server is away is the verdict WAIT, which says
// how long it is away; a server away for maxAway in a row is an error that
// ends the waiting.
func TestBridgeWaitAway(t *testing.T) {
	t.Setenv("STRATIM_INSECURE_HTTP", "1")
	shortRetries(t, 300*time.Millisecond, 600*time.Millisecond, 3*time.Second)
	s := &scripted{answers: []func(http.ResponseWriter){status(http.StatusNotFound, "404 page not found")}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	b, out := waitBridge(t, srv, true)
	msg, body := waitCall(2)
	start := time.Now()
	b.handled(t.Context(), msg, body)
	assert.GreaterOrEqual(t, time.Since(start), 2*time.Second, "the whole window")
	assert.NotContains(t, out.String(), "isError")
	assert.Regexp(t, `"text":"WAIT the server is restarting or cannot be reached, away for [12]s — call ci_wait again\\n`, out.String())
	bodies, _ := s.requests()
	assert.Len(t, bodies, 4, "asked again within the window, after 300 ms, 600 ms and 600 ms")

	out.Reset()
	b.handled(t.Context(), msg, body)
	assert.Contains(t, out.String(), `"isError":true`)
	assert.Contains(t, out.String(), "unavailable: the server has not answered for 3s — stop waiting and tell the user")
}

// An agent that cancels a ci_wait while it pauses gets no answer.
func TestBridgeWaitCanceled(t *testing.T) {
	t.Setenv("STRATIM_INSECURE_HTTP", "1")
	shortRetries(t, time.Minute, time.Minute, time.Hour)
	s := &scripted{answers: []func(http.ResponseWriter){status(http.StatusServiceUnavailable, "")}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	b, out := waitBridge(t, srv, true)
	msg, body := waitCall(600)
	ctx, cancel := context.WithCancelCause(t.Context())
	time.AfterFunc(100*time.Millisecond, func() { cancel(errors.New("canceled by the agent")) })
	start := time.Now()
	b.handled(ctx, msg, body)
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Empty(t, out.String())
}

// Before the server answered once, and of another tool, an error is told at
// once; so is one the server answers with an error of API v2.
func TestBridgeWaitNotRetried(t *testing.T) {
	t.Setenv("STRATIM_INSECURE_HTTP", "1")
	shortRetries(t, time.Minute, time.Minute, time.Hour)
	for name, c := range map[string]struct {
		answer func(http.ResponseWriter)
		served bool
		tool   string
		want   string
	}{
		"never served": {status(http.StatusBadGateway, ""), false, "ci_wait", "unavailable: the server answered 502"},
		"another tool": {status(http.StatusBadGateway, ""), true, "ci_status", "unavailable: the server answered 502"},
		"API v2 error": {status(http.StatusNotFound, `{"error":{"code":"not_found","message":"no such pipeline"}}`), true, "ci_wait", "not_found: no such pipeline"},
		"a 500 of v2":  {status(http.StatusInternalServerError, `{"error":{"code":"internal","message":"boom"}}`), true, "ci_wait", "internal: boom"},
		"unauthorized": {status(http.StatusUnauthorized, ""), true, "ci_wait", "unauthorized"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &scripted{answers: []func(http.ResponseWriter){c.answer}}
			srv := httptest.NewServer(s)
			t.Cleanup(srv.Close)
			b, out := waitBridge(t, srv, c.served)
			msg, body := waitCall(600)
			msg.Params = json.RawMessage(strings.Replace(string(msg.Params), "ci_wait", c.tool, 1))
			start := time.Now()
			b.handled(t.Context(), msg, body)
			assert.Less(t, time.Since(start), 10*time.Second)
			assert.Contains(t, out.String(), `"isError":true`)
			assert.Contains(t, out.String(), c.want)
			bodies, _ := s.requests()
			assert.Len(t, bodies, 1)
		})
	}
}

// TestBridgeAwayGap: failures in a row make one time away; a failure after
// a quiet gap starts another.
func TestBridgeAwayGap(t *testing.T) {
	b := &Bridge{}
	assert.Less(t, b.away(), time.Second, "the first failure")
	b.awaySince = time.Now().Add(-5 * time.Minute)
	assert.GreaterOrEqual(t, b.away(), 5*time.Minute, "in a row")
	b.awayLast = time.Now().Add(-awayGap - time.Second)
	assert.Less(t, b.away(), time.Second, "after a quiet gap")
	b.answered()
	assert.True(t, b.awaySince.IsZero(), "the server answered")
}

// handled handles a message as Run does: the answer, if any, is written.
func (b *Bridge) handled(ctx context.Context, msg message, body []byte) {
	if answer := b.handle(ctx, msg, body); answer != nil {
		b.write(answer)
	}
}
