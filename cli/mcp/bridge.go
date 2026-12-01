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
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// The headers the server takes the checkout from, and the bot token: the
// server knows a bot token by its prefix.
const (
	repoHeader   = "X-Stratim-Repo"
	branchHeader = "X-Stratim-Branch"
	commitHeader = "X-Stratim-Commit"
	botHeader    = "X-Stratim-Token"
	botPrefix    = "stb_"
	// The longest message read from the agent.
	maxMessage = 1 << 20
	// The longest answer read from the server, and refusal.
	maxAnswer  = 16 << 20
	maxRefusal = 4 << 10
	// How long finding the checkout may take.
	gitTimeout = 2 * time.Second
	// The JSON-RPC error of a request that failed.
	codeInternal = -32603
)

// Bridge passes the messages of an agent to the MCP server of Stratim.
type Bridge struct {
	// Server is the address of the server, Token a bot token (stb_...) or
	// a personal one; without them every tool tells how to set them.
	Server string
	Token  string
	// ReadOnly uses the server that offers no tool that changes anything.
	ReadOnly bool
	// Repo, if set, is the repo of the checkout, by full name; else it is
	// found from the remotes upstream and origin.
	Repo string
	// Dir is the checkout, the working directory if empty.
	Dir string
	// Client sends the messages; one that connects within 5 s if nil.
	Client *http.Client
	// Git runs git in the checkout and gives its output, trimmed.
	Git func(ctx context.Context, dir string, args ...string) (string, error)

	out      io.Writer
	writeMu  sync.Mutex
	mu       sync.Mutex
	inFlight map[string]context.CancelCauseFunc
}

// message is a JSON-RPC message of the agent.
type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Run passes the messages read from in, one per line, and writes the
// answers to out, until in ends or the context does.
func (b *Bridge) Run(ctx context.Context, in io.Reader, out io.Writer) error {
	b.out, b.inFlight = out, make(map[string]context.CancelCauseFunc)
	if b.Client == nil {
		b.Client = newClientTLS(false)
	}
	if b.Git == nil {
		b.Git = runGit
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	defer wg.Wait()

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), maxMessage)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg message
		if err := json.Unmarshal(line, &msg); err != nil {
			b.write(rpcError(nil, -32700, "not a JSON-RPC message: "+err.Error()))
			continue
		}
		switch {
		case msg.Method == "notifications/cancelled": //nolint:misspell // the name of the method
			b.cancel(msg.Params)
		case len(msg.ID) == 0 || msg.Method == "":
			// a notification, or an answer: the server keeps no state to tell
		default:
			body := bytes.Clone(line)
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
				b.handle(reqCtx, msg, body)
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read the messages of the agent: %w", err)
	}
	return nil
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

// handle answers a request of the agent: as the server does, or, when the
// server cannot be asked, with what to do about it.
func (b *Bridge) handle(ctx context.Context, msg message, body []byte) {
	if b.Server == "" || b.Token == "" {
		b.write(b.unconfigured(msg))
		return
	}
	answer, err := b.send(ctx, msg, body)
	switch {
	case ctx.Err() != nil:
		// canceled: the agent waits for no answer
	case err != nil:
		log.Warn().Err(err).Str("method", msg.Method).Msg("mcp: the server cannot be asked")
		b.write(b.failed(msg, err))
	case answer != nil:
		b.write(answer)
	}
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
	if strings.HasPrefix(b.Token, botPrefix) {
		req.Header.Set(botHeader, b.Token)
	} else {
		req.Header.Set("Authorization", "Bearer "+b.Token)
	}
	if msg.Method == "tools/call" || msg.Method == "tools/list" || msg.Method == "initialize" {
		repos, branch, commit := b.checkout(ctx)
		setHeader(req.Header, repoHeader, strings.Join(repos, ","))
		setHeader(req.Header, branchHeader, branch)
		setHeader(req.Header, commitHeader, commit)
	}
	resp, err := b.Client.Do(req)
	if err != nil {
		return nil, &unreachableError{server: b.Server, err: err}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusAccepted:
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxRefusal))
		return nil, &statusError{status: resp.StatusCode, body: data}
	case strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream"):
		return readEvent(resp.Body)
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

func setHeader(h http.Header, name, value string) {
	if value != "" {
		h.Set(name, value)
	}
}

// endpoint is the address of the MCP server.
func (b *Bridge) endpoint() string {
	path := "/api/v2/mcp"
	if b.ReadOnly {
		path += "/readonly"
	}
	return strings.TrimRight(b.Server, "/") + path
}

// readEvent reads the first message of a stream of server-sent events.
func readEvent(r io.Reader) ([]byte, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxAnswer)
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
}

func (e *statusError) Error() string {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(e.body, &envelope)
	switch {
	case e.status == http.StatusUnauthorized:
		return "unauthorized: the server refused the token; set a valid one with woodpecker-cli setup or STRATIM_TOKEN"
	case envelope.Error.Code != "":
		return envelope.Error.Code + ": " + envelope.Error.Message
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

// notConfigured tells how to set up the bridge.
const notConfigured = "not configured: no Stratim server or token; run woodpecker-cli setup, or set STRATIM_SERVER and STRATIM_TOKEN"

// unconfigured is the answer of a bridge without a server or a token: it
// starts, and its one tool tells how to set it up.
func (b *Bridge) unconfigured(msg message) []byte {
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
			"instructions":    "Stratim CI is " + notConfigured,
		})
	case "ping":
		return result(msg.ID, make(map[string]any))
	case "tools/list":
		return result(msg.ID, map[string]any{"tools": []any{map[string]any{
			"name": "ci_status", "description": "Stratim CI is " + notConfigured,
			"inputSchema": map[string]any{"type": "object"},
		}}})
	case "tools/call":
		return toolError(msg.ID, notConfigured)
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
