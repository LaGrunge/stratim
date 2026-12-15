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

// Package mcp is the stdio bridge to the MCP server of Stratim: an agent
// starts it as a local MCP server, and it sends each message to the server
// over HTTP, with the token and with the repo, branch and commit of the
// checkout it runs in, which the tools then take when not told.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal/config"
	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

const (
	// The longest message read from the agent.
	maxMessage = 1 << 20
	// The longest answer read from the server, and refusal.
	maxAnswer  = 16 << 20
	maxRefusal = 4 << 10
	// How long finding the checkout may take.
	gitTimeout = 2 * time.Second
	// The JSON-RPC errors of a message that is not one, or too long, and of a
	// request that failed.
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeInternal       = -32603
)

// drainTimeout is how long the requests still running may take once the
// agent left.
var drainTimeout = 5 * time.Second

// The retries of a ci_wait whose server is away: the first pause, longer
// after each failure up to retryMax, all within the window of the call.
var (
	retryFirst = time.Second
	retryMax   = 5 * time.Second
)

// retryGrowth is how much each pause of a retry is longer than the one before.
const retryGrowth = 2

// maxAway is how long the server may be away, in a row, before a ci_wait
// stops asking for another call and answers an error.
var maxAway = 10 * time.Minute

// awayGap is how long without a failure ends a time the server is away.
const awayGap = time.Minute

// The window of a ci_wait without timeout_s, and the longest it takes, as the
// server has them.
const (
	waitDefault = 50 * time.Second
	waitMaxS    = 1500
)

// Bridge passes the messages of an agent to the MCP server of Stratim.
type Bridge struct {
	// Server is the address of the server, Token a bot token (stb_...) or
	// a personal one; without them every tool tells how to set them. A
	// server that is not https and not on this machine is refused as well.
	Server string
	Token  string
	// Problem, if set, is why there is no server or token, which every tool
	// tells instead.
	Problem string
	// ReadOnly uses the server that offers no tool that changes anything.
	ReadOnly bool
	// Repo, if set, is the repo of the checkout, by full name; else it is
	// found from the remotes upstream and origin.
	Repo string
	// Dir is the checkout, the working directory if empty.
	Dir string
	// Transport carries the messages; one that connects within 5 s if nil.
	// The token goes over it only to the server, and only a redirect on the
	// server is followed.
	Transport http.RoundTripper
	// Git runs git in the checkout and gives its output, trimmed.
	Git func(ctx context.Context, dir string, args ...string) (string, error)

	client   *http.Client
	out      io.Writer
	writeMu  sync.Mutex
	mu       sync.Mutex
	inFlight map[string]context.CancelCauseFunc
	// served tells that the server answered the bridge once.
	served atomic.Bool
	// awaySince is when the server stopped answering, zero while it
	// answers; awayLast the last failure since.
	awayMu              sync.Mutex
	awaySince, awayLast time.Time
}

// message is a JSON-RPC message of the agent.
type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Run passes the messages read from in, one per line, and writes the
// answers to out, until in ends or the context does; then it cancels the
// requests still running.
func (b *Bridge) Run(ctx context.Context, in io.Reader, out io.Writer) error {
	b.out, b.inFlight = out, make(map[string]context.CancelCauseFunc)
	b.prepare()
	ctx, cancel := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	defer func() {
		// the requests still running get a moment to answer, as a script
		// that pipes them in and then reads; a long one nobody would read
		drained := make(chan struct{})
		go func() { wg.Wait(); close(drained) }()
		select {
		case <-drained:
		case <-ctx.Done():
		case <-time.After(drainTimeout):
		}
		cancel(errors.New("the agent left"))
		wg.Wait()
	}()

	// a read of the agent's messages does not end with the context
	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		readErr <- readLines(in, func(line []byte) bool {
			select {
			case lines <- line:
				return true
			case <-ctx.Done():
				return false
			}
		})
		close(lines)
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-lines:
			if !ok {
				return <-readErr
			}
			b.take(ctx, &wg, line)
		}
	}
}

// prepare sets up what the bridge asks the server with: the client, unless
// it cannot ask, and git.
func (b *Bridge) prepare() {
	if b.Transport == nil {
		b.Transport = newTransport(false)
	}
	if b.client == nil && b.problem() == "" {
		trans, err := woodpecker.NewTokenTransport(b.Server, b.Token, b.Transport)
		if err != nil {
			b.Problem = err.Error()
		} else {
			b.client = &http.Client{Transport: trans, CheckRedirect: woodpecker.SameOriginRedirects(b.Server)}
		}
	}
	if b.Git == nil {
		b.Git = runGit
	}
}

// take takes a message of the agent.
func (b *Bridge) take(ctx context.Context, wg *sync.WaitGroup, line []byte) {
	if line == nil {
		b.write(rpcError(nil, codeInvalidRequest, fmt.Sprintf("a message may have %d bytes at most", maxMessage)))
		return
	}
	var msg message
	if err := json.Unmarshal(line, &msg); err != nil {
		b.write(rpcError(nil, codeParseError, "not a JSON-RPC message: "+err.Error()))
		return
	}
	switch {
	case msg.Method == "notifications/cancelled": //nolint:misspell // the name of the method
		b.cancel(msg.Params)
	case len(msg.ID) == 0 || msg.Method == "":
		// a notification, or an answer: the server keeps no state to tell
	default:
		reqCtx, reqCancel := context.WithCancelCause(ctx)
		b.mu.Lock()
		b.inFlight[string(msg.ID)] = reqCancel
		b.mu.Unlock()
		wg.Go(func() {
			defer func() {
				b.mu.Lock()
				delete(b.inFlight, string(msg.ID))
				b.mu.Unlock()
				reqCancel(nil)
			}()
			if answer := b.handle(reqCtx, msg, line); answer != nil {
				b.write(answer)
			}
		})
	}
}

// readLines calls take with each line of in that is not empty, trimmed, or
// nil for one longer than maxMessage, until in ends or take returns false.
func readLines(in io.Reader, take func([]byte) bool) error {
	r := bufio.NewReader(in)
	var line []byte
	tooLong := false
	for {
		part, isPrefix, err := r.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read the messages of the agent: %w", err)
		}
		if !tooLong {
			line = append(line, part...)
			tooLong = len(line) > maxMessage
		}
		if isPrefix {
			continue
		}
		next, skip := bytes.Clone(bytes.TrimSpace(line)), false
		switch {
		case tooLong:
			next = nil
		case len(next) == 0:
			skip = true
		}
		line, tooLong = line[:0], false
		if !skip && !take(next) {
			return nil
		}
	}
}

// cancel cancels the request the agent canceled.
func (b *Bridge) cancel(params json.RawMessage) {
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if cancel, ok := b.inFlight[string(p.RequestID)]; ok {
		cancel(errors.New("canceled by the agent"))
	}
}

// handle gives the answer to a request of the agent: as the server does, or,
// when the server cannot be asked, with what to do about it; nil when there
// is none to write, of a notification or a canceled request.
func (b *Bridge) handle(ctx context.Context, msg message, body []byte) []byte {
	if why := b.problem(); why != "" {
		return b.unconfigured(msg, why)
	}
	if window, ok := waitWindow(msg); ok {
		return b.handleWait(ctx, msg, body, window)
	}
	answer, err := b.send(ctx, msg, body)
	switch {
	case ctx.Err() != nil:
		// canceled: the agent waits for no answer
		return nil
	case err != nil:
		log.Warn().Err(err).Str("method", msg.Method).Msg("mcp: the server cannot be asked")
		return b.failed(msg, err)
	}
	return answer
}

// handleWait answers a ci_wait: a server that answered before and is away
// is asked again with a growing pause within the window of the call; when
// the window is used up the answer is the verdict WAIT, and once the server
// is away for maxAway in a row it is an error that ends the waiting.
func (b *Bridge) handleWait(ctx context.Context, msg message, body []byte, window time.Duration) []byte {
	end := time.Now().Add(window)
	pause := retryFirst
	for {
		answer, err := b.send(ctx, msg, body)
		switch {
		case ctx.Err() != nil:
			return nil
		case err == nil:
			return answer
		case !b.retryable(err):
			log.Warn().Err(err).Str("method", msg.Method).Msg("mcp: the server cannot be asked")
			return b.failed(msg, err)
		}
		if b.away() >= maxAway {
			return toolError(msg.ID, fmt.Sprintf("unavailable: the server has not answered for %s — stop waiting and tell the user",
				verdict.Duration(maxAway)))
		}
		wait := pause
		if refusal, ok := errors.AsType[*statusError](err); ok {
			wait = max(wait, refusal.retryAfter)
		}
		if left := time.Until(end); wait >= left {
			if !sleep(ctx, left) {
				return nil
			}
			text := verdict.WaitLine("", verdict.ServerAway(b.away()), verdict.CallWaitAgain) + "\n" + err.Error()
			return result(msg.ID, map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}})
		}
		if !sleep(ctx, wait) {
			return nil
		}
		pause = min(retryGrowth*pause, retryMax)
		body = withTimeout(body, max(int64(time.Until(end)/time.Second), 1))
	}
}

// sleep waits for the time given, false if the context ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// waitWindow is the window of a call of ci_wait: its timeout_s, else the
// server's default; ok only for a ci_wait.
func waitWindow(msg message) (window time.Duration, ok bool) {
	if msg.Method != "tools/call" {
		return 0, false
	}
	var call struct {
		Name      string `json:"name"`
		Arguments struct {
			TimeoutS json.RawMessage `json:"timeout_s"`
		} `json:"arguments"`
	}
	if json.Unmarshal(msg.Params, &call) != nil || call.Name != verdict.WaitTool {
		return 0, false
	}
	var s int64
	if json.Unmarshal(call.Arguments.TimeoutS, &s) == nil && s >= 1 && s <= waitMaxS {
		return time.Duration(s) * time.Second, true
	}
	return waitDefault, true
}

// withTimeout is the message of a tool call with its timeout_s set to the
// seconds given; the message as it is when it is not one.
func withTimeout(body []byte, seconds int64) []byte {
	var msg map[string]json.RawMessage
	var params map[string]json.RawMessage
	args := make(map[string]json.RawMessage)
	if json.Unmarshal(body, &msg) != nil || json.Unmarshal(msg["params"], &params) != nil {
		return body
	}
	if raw, ok := params["arguments"]; ok && json.Unmarshal(raw, &args) != nil {
		return body
	}
	args["timeout_s"] = json.RawMessage(strconv.FormatInt(seconds, 10))
	var err error
	if params["arguments"], err = json.Marshal(args); err != nil {
		return body
	}
	if msg["params"], err = json.Marshal(params); err != nil {
		return body
	}
	out, err := json.Marshal(msg)
	if err != nil {
		return body
	}
	return out
}

// away is how long the server has not answered, from the first failure in
// a row, which starts now if none came before, or none for awayGap: an agent
// that did not call for a while does not know the server was away meanwhile.
func (b *Bridge) away() time.Duration {
	b.awayMu.Lock()
	defer b.awayMu.Unlock()
	now := time.Now()
	if b.awaySince.IsZero() || now.Sub(b.awayLast) > awayGap {
		b.awaySince = now
	}
	b.awayLast = now
	return now.Sub(b.awaySince)
}

// answered tells that the server answered: it is no longer away.
func (b *Bridge) answered() {
	b.served.Store(true)
	b.awayMu.Lock()
	b.awaySince = time.Time{}
	b.awayMu.Unlock()
}

// send sends a message to the server and gives its answer, nil if it has
// none.
func (b *Bridge) send(ctx context.Context, msg message, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if msg.Method == "tools/call" || msg.Method == "tools/list" || msg.Method == "initialize" {
		repos, branch, commit := b.checkout(ctx)
		setHeader(req.Header, woodpecker.MCPRepoHeader, strings.Join(repos, ","))
		setHeader(req.Header, woodpecker.MCPBranchHeader, branch)
		setHeader(req.Header, woodpecker.MCPCommitHeader, commit)
	}
	resp, err := b.client.Do(req)
	var redirect *woodpecker.RedirectError
	switch {
	case errors.As(err, &redirect):
		// the token goes to the server, not to where it sends it
		return nil, redirected(b.Server, redirect.Location)
	case err != nil:
		return nil, &unreachableError{server: b.Server, err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		b.answered()
	}
	switch {
	case resp.StatusCode == http.StatusAccepted:
		return nil, nil
	case resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest:
		// a redirect not followed, as one without a Location
		return nil, redirected(b.Server, resp.Header.Get("Location"))
	case resp.StatusCode != http.StatusOK:
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxRefusal))
		refusal := &statusError{status: resp.StatusCode, body: data}
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			refusal.retryAfter = time.Duration(s) * time.Second
		}
		return nil, refusal
	case strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream"):
		answer, err := readEvent(resp.Body)
		if err != nil {
			// a stream cut before its answer: the server went away
			return nil, &unreachableError{server: b.Server, err: err}
		}
		return answer, nil
	default:
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
		if err != nil {
			return nil, &unreachableError{server: b.Server, err: err}
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, data); err != nil {
			return nil, fmt.Errorf("the server answered what is not JSON: %w", err)
		}
		return compact.Bytes(), nil
	}
}

// redirected is the error of a server that redirects to location.
func redirected(server, location string) error {
	return fmt.Errorf("unavailable: %s redirects to %s; set the server to the address it redirects to", server, location)
}

func setHeader(h http.Header, name, value string) {
	if value != "" {
		h.Set(name, value)
	}
}

// endpoint is the address of the MCP server.
func (b *Bridge) endpoint() string {
	path := woodpecker.MCPPath
	if b.ReadOnly {
		path = woodpecker.MCPReadOnlyPath
	}
	return strings.TrimRight(b.Server, "/") + path
}

// readEvent reads the first message of a stream of server-sent events.
func readEvent(r io.Reader) ([]byte, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, bufio.MaxScanTokenSize), maxAnswer)
	var data [][]byte
	event := ""
	for scanner.Scan() {
		line := scanner.Bytes()
		switch {
		case len(line) == 0:
			if len(data) > 0 && (event == "" || event == "message") {
				return bytes.Join(data, []byte("\n")), nil
			}
			data, event = nil, ""
		case bytes.HasPrefix(line, []byte(":")):
			// a comment that keeps the stream alive
		case bytes.HasPrefix(line, []byte("event:")):
			event = strings.TrimSpace(string(line[len("event:"):]))
		case bytes.HasPrefix(line, []byte("data:")):
			data = append(data, bytes.Clone(bytes.TrimPrefix(line[len("data:"):], []byte(" "))))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(data) > 0 {
		return bytes.Join(data, []byte("\n")), nil
	}
	return nil, errors.New("the stream of the server ended without an answer")
}

// unreachableError is a server that could not be asked.
type unreachableError struct {
	server string
	err    error
}

func (e *unreachableError) Error() string {
	return fmt.Sprintf("unavailable: cannot reach %s (%v); check the server address and the network", e.server, e.err)
}

// statusError is a request the server refused.
type statusError struct {
	status int
	body   []byte
	// retryAfter is how long the server asks to wait before asking again.
	retryAfter time.Duration
}

// envelope is the error of API v2 the server answered with, if any.
func (e *statusError) envelope() (code, message string) {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(e.body, &envelope)
	return envelope.Error.Code, envelope.Error.Message
}

func (e *statusError) Error() string {
	code, message := e.envelope()
	switch {
	case e.status == http.StatusUnauthorized:
		return "unauthorized: the server refused the token; set a valid one with woodpecker-cli setup or STRATIM_TOKEN"
	case code != "":
		return code + ": " + message
	case e.status == http.StatusNotFound:
		return "not_found: the server has no MCP; is it Stratim, at the right address?"
	}
	return fmt.Sprintf("unavailable: the server answered %d %s; try again later", e.status, http.StatusText(e.status))
}

// failed is the answer of a request the server could not answer: of a tool
// call, an error of the tool, which the model reads; else a JSON-RPC error.
func (b *Bridge) failed(msg message, err error) []byte {
	if msg.Method == "tools/call" {
		return toolError(msg.ID, err.Error())
	}
	return rpcError(msg.ID, codeInternal, err.Error())
}

// retryable tells an error that may go away on its own, of a server that
// answered the bridge before: one it could not be reached by, or a status
// woodpecker.RetryableStatus tells, the rule of the CLI's watch. Before the
// first answer such an error is more likely a wrong address, and told as it
// is.
func (b *Bridge) retryable(err error) bool {
	if !b.served.Load() {
		return false
	}
	if _, ok := errors.AsType[*unreachableError](err); ok {
		return true
	}
	refusal, ok := errors.AsType[*statusError](err)
	if !ok {
		return false
	}
	code, _ := refusal.envelope()
	return woodpecker.RetryableStatus(refusal.status, code != "", true)
}

// notConfigured tells how to set up the bridge.
const notConfigured = "not configured: no Stratim server or token; run woodpecker-cli setup, or set STRATIM_SERVER " +
	"with STRATIM_TOKEN_FILE (or STRATIM_TOKEN)"

// problem is why the bridge cannot ask the server, empty if it can.
func (b *Bridge) problem() string {
	switch {
	case b.Problem != "":
		return "not configured: " + b.Problem
	case b.Server == "" || b.Token == "":
		return notConfigured
	}
	if err := config.CheckServer(strings.TrimRight(b.Server, "/")); err != nil {
		return "not configured: " + err.Error()
	}
	return ""
}

// unconfigured is the answer of a bridge that cannot ask the server: it
// starts, and its one tool tells why and how to set it up.
func (b *Bridge) unconfigured(msg message, why string) []byte {
	switch msg.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		version := params.ProtocolVersion
		if version == "" {
			version = "2025-06-18"
		}
		return result(msg.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": make(map[string]any)},
			"serverInfo":      map[string]string{"name": "stratim", "version": "unconfigured"},
			"instructions":    "Stratim CI is " + why,
		})
	case "ping":
		return result(msg.ID, make(map[string]any))
	case "tools/list":
		return result(msg.ID, map[string]any{"tools": []any{map[string]any{
			"name": "ci_status", "description": "Stratim CI is " + why,
			"inputSchema": map[string]any{"type": "object"},
		}}})
	case "tools/call":
		return toolError(msg.ID, why)
	}
	return rpcError(msg.ID, -32601, "unknown method "+msg.Method)
}

// result is a JSON-RPC result.
func result(id json.RawMessage, v any) []byte {
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": v})
	if err != nil {
		return rpcError(id, codeInternal, "cannot encode the answer")
	}
	return data
}

func toolError(id json.RawMessage, text string) []byte {
	return result(id, map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}, "isError": true})
}

func rpcError(id json.RawMessage, code int, msg string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
	if err != nil {
		// of strings and numbers: never
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"cannot encode the answer"}}`)
	}
	return data
}

// write writes a message to the agent, on a line of its own.
func (b *Bridge) write(data []byte) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	_, _ = b.out.Write(append(data, '\n'))
}

// checkout finds the repos the checkout may be of, the upstream before the
// origin, its branch and its commit.
func (b *Bridge) checkout(ctx context.Context) (repos []string, branch, commit string) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	if b.Repo != "" {
		repos = []string{b.Repo}
	} else {
		for _, remote := range []string{"upstream", "origin"} {
			if u, err := b.Git(ctx, b.Dir, "remote", "get-url", remote); err == nil {
				if name := RepoOf(u); name != "" && !slices.Contains(repos, name) {
					repos = append(repos, name)
				}
			}
		}
	}
	branch, _ = b.Git(ctx, b.Dir, "symbolic-ref", "--short", "-q", "HEAD")
	commit, _ = b.Git(ctx, b.Dir, "rev-parse", "-q", "--verify", "HEAD")
	return repos, branch, commit
}

// RepoOf is the full name of the repo of a remote's URL: its path, e.g.
// owner/name of git@github.com:owner/name.git; "" when it has none.
func RepoOf(remote string) string {
	remote = strings.TrimSpace(remote)
	path := ""
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" && u.Host != "" {
		path = u.Path
	} else if host, after, ok := strings.Cut(remote, ":"); ok && !strings.Contains(host, "/") {
		path = after // scp-like: user@host:owner/name
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if !strings.Contains(path, "/") {
		return ""
	}
	return path
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
