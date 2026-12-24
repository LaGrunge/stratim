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

// Package mcp is the MCP server of Stratim: tools an agent calls to learn
// how CI of its change fares, why a step failed, to read log windows, wait
// and restart. It speaks the stateless Streamable HTTP transport, answers
// with text written for a model to read in few tokens, and reads what the
// tools tell through a Backend, as the user of the request.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// The protocol versions the server speaks, the newest first.
var ProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// MaxRequestBytes is the largest request body.
const MaxRequestBytes = 64 << 10

var (
	// KeepAlive is how often a streamed answer writes a comment while a tool
	// runs, to keep proxies from closing the connection.
	KeepAlive = 20 * time.Second
	// StreamAfter is the longest call that is answered as JSON: a longer
	// one, of a client that accepts a stream, is streamed.
	StreamAfter = 55 * time.Second
)

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// Request is a JSON-RPC request or notification.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server answers the MCP requests of the tools it has.
type Server struct {
	// Name and Version tell the server in initialize.
	Name    string
	Version string
	Tools   []*Tool
	// Now is the clock of the answers, time.Now if nil.
	Now func() time.Time
	// Friction, if set, measures each call of a tool as its answer is
	// written, and each refused.
	Friction *Friction
}

// Call is one request to the server.
type Call struct {
	Backend Backend
	// Defaults finds the defaults of the call; called when first needed, at
	// most once. None if nil.
	Defaults func() Defaults
	// ReadOnly offers only the tools that change nothing.
	ReadOnly bool
	// Principal tells who calls, a user or a bot token, e.g. "bot:12": the
	// waits of ci_wait of one caller for one thing make a chain, measured
	// as one.
	Principal string
	// Started is called once a tool is asked for, with its name, whether it
	// is offered or not, before it runs; Done once it succeeded, with what it
	// was about: a pipeline, or a step, 0 for none. nil for none.
	// runs; nil for none.
	Started func(tool string)
	Done    func(pipelineID, stepID int64)

	defaultsOnce sync.Once
	defaults     Defaults
}

// ServeHTTP answers an MCP request, as the stateless Streamable HTTP
// transport does: a POST of one JSON-RPC message, answered with JSON, or,
// of a long tool call of a client that accepts it, with a stream.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request, call *Call) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "MCP takes a POST of a JSON-RPC message; this server keeps no sessions and sends no streams of its own", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, fmt.Sprintf("a request may have %d bytes at most", MaxRequestBytes), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "cannot read the request", http.StatusBadRequest)
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		writeJSON(w, errorResponse(nil, codeInvalidRequest, "batches are not supported: send one message"))
		return
	}
	var req request
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeJSON(w, errorResponse(nil, codeParseError, "not a JSON-RPC message: "+err.Error()))
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		// a notification, or a response to a request this server never sends
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeJSON(w, errorResponse(req.ID, codeInvalidRequest, `want {"jsonrpc":"2.0","id":...,"method":...}`))
		return
	}

	if req.Method == "tools/call" {
		if params, tool, ok := s.longCall(req, call); ok && acceptsStream(r) {
			s.stream(w, r, req.ID, func(ctx context.Context) any {
				return s.callTool(ctx, call, tool, params)
			})
			return
		}
	}
	writeJSON(w, s.handle(r.Context(), call, req))
}

// handle answers a request.
func (s *Server) handle(ctx context.Context, call *Call, req request) response {
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := ProtocolVersions[0]
		if slices.Contains(ProtocolVersions, params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		return result(req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": make(map[string]any)},
			"serverInfo":      map[string]string{"name": s.Name, "version": s.Version},
			"instructions":    s.instructions(call),
		})
	case "ping":
		return result(req.ID, make(map[string]any))
	case "tools/list":
		return result(req.ID, map[string]any{"tools": s.listed(call)})
	case "tools/call":
		var params callParams
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			s.refused(call)
			return errorResponse(req.ID, codeInvalidParams, `want {"name":<tool>,"arguments":{...}}`)
		}
		if call.Started != nil {
			call.Started(params.Name)
		}
		tool := s.tool(call, params.Name)
		if tool == nil {
			s.refused(call)
			return errorResponse(req.ID, codeInvalidParams, s.notOffered(call, params.Name))
		}
		return result(req.ID, s.callTool(ctx, call, tool, params))
	default:
		return errorResponse(req.ID, codeMethodNotFound, "unknown method "+req.Method)
	}
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// toolResult is the result of a tool call: text, an error if IsError.
type toolResult struct {
	Content []textContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// callTool calls a tool: what it tells, or its error, as text.
func (s *Server) callTool(ctx context.Context, call *Call, tool *Tool, params callParams) (res toolResult) {
	env := &Env{Backend: call.Backend, defaults: call.defaultsOf, readOnly: call.ReadOnly, Now: s.now()}
	defer func() {
		if p := recover(); p != nil {
			log.Error().Str("tool", tool.Name).Str("recovered", fmt.Sprint(p)).Msg("mcp: a tool broke")
			res = errorResult(view.Errorf(view.Internal, "the tool broke"))
			env.wait = nil
			s.answered(call, tool.Name, string(view.Internal), res, env)
		}
	}()
	args := params.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	text, err := tool.Call(ctx, env, args)
	if err != nil {
		res = errorResult(err)
		env.wait = nil
		s.answered(call, tool.Name, errorCode(err), res, env)
		return res
	}
	if call.Done != nil {
		call.Done(env.pipeline, env.step)
	}
	res = toolResult{Content: []textContent{{Type: "text", Text: text}}}
	s.answered(call, tool.Name, ResultOK, res, env)
	return res
}

// answered measures the answer of a call, as it is written.
func (s *Server) answered(call *Call, tool, result string, res toolResult, env *Env) {
	if s.Friction == nil {
		return
	}
	bytes := 0
	for _, c := range res.Content {
		bytes += len(c.Text)
	}
	s.Friction.Answered(Answer{
		Tool: tool, Principal: call.Principal, Result: result, Bytes: bytes,
		Started: env.Now, Written: s.now(), wait: env.wait,
	})
}

// refused measures a call of a tool refused before it ran.
func (s *Server) refused(call *Call) {
	if s.Friction == nil {
		return
	}
	at := s.now()
	s.Friction.Answered(Answer{
		Tool: ToolUnknown, Principal: call.Principal, Result: string(view.Invalid), Started: at, Written: at,
	})
}

func errorResult(err error) toolResult {
	return toolResult{Content: []textContent{{Type: "text", Text: ErrorText(err)}}, IsError: true}
}

// longCall tells whether a tool call may take longer than a proxy lets a
// request be silent: then it is answered with a stream.
func (s *Server) longCall(req request, call *Call) (callParams, *Tool, bool) {
	var params callParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return params, nil, false
	}
	tool := s.tool(call, params.Name)
	if tool == nil || tool.Lasts == nil {
		return params, nil, false
	}
	return params, tool, tool.Lasts(params.Arguments) > StreamAfter
}

// stream answers a request with a stream of server-sent events: comments
// every KeepAlive while the call runs, then its response.
func (s *Server) stream(w http.ResponseWriter, r *http.Request, id json.RawMessage, run func(context.Context) any) {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	ctx := r.Context()
	done := make(chan any, 1)
	go func() { done <- run(ctx) }()
	tick := time.NewTicker(KeepAlive)
	defer tick.Stop()
	for {
		select {
		case res := <-done:
			data, err := json.Marshal(result(id, res))
			if err != nil {
				data = []byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"error":{"code":-32603,"message":"cannot encode the result"}}`)
			}
			extendDeadline(rc)
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
			_ = rc.Flush()
			return
		case <-tick.C:
			extendDeadline(rc)
			if _, err := io.WriteString(w, ": running\n\n"); err != nil {
				<-done // the call ends with the request's context
				return
			}
			_ = rc.Flush()
		}
	}
}

func extendDeadline(rc *http.ResponseController) {
	_ = rc.SetWriteDeadline(time.Now().Add(KeepAlive + 10*time.Second))
}

// acceptsStream tells whether the client accepts an answer as server-sent
// events.
func acceptsStream(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept"), ",") {
		media, _, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err == nil && media == "text/event-stream" {
			return true
		}
	}
	return false
}

// defaultsOf are the defaults of the call, found once.
func (call *Call) defaultsOf() Defaults {
	call.defaultsOnce.Do(func() {
		if call.Defaults != nil {
			call.defaults = call.Defaults()
		}
	})
	return call.defaults
}

// tool is the tool of the name the call offers, nil if none.
func (s *Server) tool(call *Call, name string) *Tool {
	for _, t := range s.Tools {
		if t.Name == name && s.offers(call, t) {
			return t
		}
	}
	return nil
}

// offers tells whether a call offers a tool: one that changes something
// only when the server is not read-only and the user may do it.
func (s *Server) offers(call *Call, t *Tool) bool {
	if t.ReadOnly {
		return true
	}
	if call.ReadOnly {
		return false
	}
	if t.Refused != nil {
		return t.Refused(call.Backend) == nil
	}
	return call.Backend.CanRestart()
}

// notOffered tells why a call offers no tool of the name.
func (s *Server) notOffered(call *Call, name string) string {
	for _, t := range s.Tools {
		if t.Name == name && t.Refused != nil && !call.ReadOnly {
			if err := t.Refused(call.Backend); err != nil {
				return name + " is not offered: " + err.Error()
			}
		}
	}
	return "unknown tool " + name + ": see tools/list"
}

// listed are the tools a call offers, as tools/list tells them.
func (s *Server) listed(call *Call) []map[string]any {
	tools := make([]map[string]any, 0, len(s.Tools))
	for _, t := range s.Tools {
		if s.offers(call, t) {
			tools = append(tools, t.listing(call.defaultsOf()))
		}
	}
	return tools
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func result(id json.RawMessage, v any) response {
	return response{JSONRPC: "2.0", ID: id, Result: v}
}

func errorResponse(id json.RawMessage, code int, msg string) response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

// writeJSON answers with a JSON-RPC message.
func writeJSON(w http.ResponseWriter, v response) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "cannot encode the answer", http.StatusInternalServerError)
		return
	}
	extendDeadline(http.NewResponseController(w))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
