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

//go:build test

package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
)

// maxAnswer is the longest answer of the bridge a Session reads.
const maxAnswer = 1 << 20

// Session is an agent that speaks MCP with the server through the stdio
// bridge of woodpecker-cli, as Claude Code does. It is used by one
// goroutine at a time.
type Session struct {
	in   *io.PipeWriter
	out  *bufio.Scanner
	id   int
	done chan error
}

// Start starts the bridge and initializes the session.
func Start(ctx context.Context, b *mcp.Bridge) (*Session, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &Session{in: inW, out: bufio.NewScanner(outR), done: make(chan error, 1)}
	s.out.Buffer(make([]byte, 0, bufio.MaxScanTokenSize), maxAnswer)
	go func() {
		s.done <- b.Run(ctx, inR, outW)
		outW.Close()
	}()
	_, err := s.Request("initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": make(map[string]any), "clientInfo": map[string]any{"name": "e2e", "version": "1"},
	})
	if err == nil {
		_, err = io.WriteString(s.in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	}
	if err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// Close ends the session and gives the error the bridge ended with.
func (s *Session) Close() error {
	s.in.Close()
	return <-s.done
}

// Request sends a request and gives its result.
func (s *Session) Request(method string, params any) (json.RawMessage, error) {
	s.id++
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": s.id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if _, err := s.in.Write(append(data, '\n')); err != nil {
		return nil, err
	}
	if !s.out.Scan() {
		return nil, fmt.Errorf("no answer to %s: %w", method, errors.Join(s.out.Err(), io.ErrUnexpectedEOF))
	}
	var answer struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(s.out.Bytes(), &answer); err != nil {
		return nil, fmt.Errorf("the answer to %s: %w: %s", method, err, s.out.Text())
	}
	switch {
	case answer.ID != s.id:
		return nil, fmt.Errorf("the answer to %s is of request %d, not %d", method, answer.ID, s.id)
	case len(answer.Error) > 0:
		return nil, fmt.Errorf("%s answered the error %s", method, answer.Error)
	}
	return answer.Result, nil
}

// Tool calls a tool as the model does, and gives what the model reads and
// whether it is an error of the tool.
func (s *Session) Tool(name string, args map[string]any) (text string, isError bool, err error) {
	result, err := s.Request("tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", false, err
	}
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		return "", false, err
	}
	if len(res.Content) != 1 {
		return "", false, fmt.Errorf("%s answered %d contents, not 1", name, len(res.Content))
	}
	return res.Content[0].Text, res.IsError, nil
}
