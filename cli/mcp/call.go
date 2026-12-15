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
	"strings"
)

// ToolInfo is a tool of the server as tools/list tells it.
type ToolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	} `json:"inputSchema"`
}

// ToolResult is the answer of a tool: its text, and whether it is an error.
type ToolResult struct {
	Text    string
	IsError bool
}

// Tools are the tools the server offers the token, with the defaults of the
// checkout.
func (b *Bridge) Tools(ctx context.Context) ([]ToolInfo, error) {
	raw, err := b.request(ctx, "tools/list", make(map[string]any))
	if err != nil {
		return nil, err
	}
	var list struct {
		Tools []ToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("the server listed its tools in what is not a list: %w", err)
	}
	return list.Tools, nil
}

// CallTool calls a tool of the server as an agent does through the bridge,
// a ci_wait retried while the server is away too, and gives its answer.
func (b *Bridge) CallTool(ctx context.Context, name string, args map[string]any) (*ToolResult, error) {
	raw, err := b.request(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("the server answered a tool in what is not its result: %w", err)
	}
	var texts []string
	for _, c := range res.Content {
		if c.Type == "text" {
			texts = append(texts, c.Text)
		}
	}
	return &ToolResult{Text: strings.Join(texts, "\n"), IsError: res.IsError}, nil
}

// request sends one request to the server through the bridge and gives its
// result; an error of the protocol, or a bridge that cannot ask the server,
// is an error.
func (b *Bridge) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if why := b.problem(); why != "" {
		return nil, errors.New(why)
	}
	b.prepare()
	if why := b.problem(); why != "" {
		return nil, errors.New(why)
	}
	p, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	id := json.RawMessage("1")
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(p)})
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	b.writeMu.Lock()
	b.out = &out
	b.writeMu.Unlock()
	b.handle(ctx, message{ID: id, Method: method, Params: p}, body)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &answer); err != nil {
		return nil, fmt.Errorf("the server answered what is not JSON-RPC: %w", err)
	}
	if answer.Error != nil {
		return nil, errors.New(answer.Error.Message)
	}
	return answer.Result, nil
}
