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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

const ciTools = `{"jsonrpc":"2.0","id":1,"result":{"tools":[` +
	`{"name":"ci_status","description":"Status.","inputSchema":{"type":"object","properties":{"pr":{"type":"string","description":"pull request number"},"pipeline":{"type":"integer","description":"pipeline id"}}}},` +
	`{"name":"ci_restart","description":"Restart.","inputSchema":{"type":"object","properties":{"pipeline":{"type":"integer","description":"pipeline id"},"failed_only":{"type":"boolean","description":"only failed"}},"required":["pipeline"]}},` +
	`{"name":"ci_wait","description":"Wait.","inputSchema":{"type":"object","properties":{"commit":{"type":"string","description":"sha"}}}}]}}`

// ciServer is an MCP server that lists ciTools and answers each call with
// the next of answers, and keeps the calls' params.
func ciServer(t *testing.T, answers ...string) (*Bridge, *[]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var msg struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(body, &msg))
		w.Header().Set("Content-Type", "application/json")
		if msg.Method == "tools/list" {
			_, _ = io.WriteString(w, ciTools)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, msg.Params)
		text, isError := answers[0], false
		if len(answers) > 1 {
			answers = answers[1:]
		}
		if text[0] == '!' {
			text, isError = text[1:], true
		}
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
			"content": []any{map[string]string{"type": "text", "text": text}}, "isError": isError,
		}})
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return &Bridge{Server: srv.URL, Token: "t", Git: fakeGit(nil, "", "")}, &calls
}

func TestCIList(t *testing.T) {
	b, _ := ciServer(t, "")
	var out bytes.Buffer
	require.NoError(t, ci(t.Context(), b, nil, "", &out, io.Discard))
	assert.Equal(t, "status — Status.\n"+
		"    pipeline=<integer> pipeline id\n"+
		"    pr=<string> pull request number\n"+
		"restart — Restart.\n"+
		"    failed_only=<boolean> only failed\n"+
		"    pipeline=<integer, required> pipeline id\n"+
		"wait — Wait.\n"+
		"    commit=<string> sha\n", out.String())
}

func TestCICall(t *testing.T) {
	b, calls := ciServer(t, "restarted pipeline 5 as pipeline 6 #2")
	var out bytes.Buffer
	require.NoError(t, ci(t.Context(), b, []string{"restart", "pipeline=#5", "failed_only=false"}, `{"reason":"flaky"}`, &out, io.Discard))
	assert.Equal(t, "restarted pipeline 5 as pipeline 6 #2\n", out.String())
	require.Len(t, *calls, 1)
	assert.Equal(t, map[string]any{"name": "ci_restart", "arguments": map[string]any{
		"pipeline": float64(5), "failed_only": false, "reason": "flaky",
	}}, (*calls)[0])
}

func TestCIToolError(t *testing.T) {
	b, _ := ciServer(t, "!not_found: no pipeline 5")
	var out bytes.Buffer
	err := ci(t.Context(), b, []string{"ci_status", "pipeline=5"}, "", &out, io.Discard)
	var exit cli.ExitCoder
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 1, exit.ExitCode())
	assert.Equal(t, "not_found: no pipeline 5\n", out.String())
}

func TestCIWaitAgain(t *testing.T) {
	b, calls := ciServer(t, "WAIT running · call ci_wait again\npipeline 5", "WAIT running · call ci_wait again", "END success\npipeline 5")
	var out, progress bytes.Buffer
	require.NoError(t, ci(t.Context(), b, []string{"wait", "commit=abc"}, "", &out, &progress))
	assert.Len(t, *calls, 3)
	assert.Equal(t, "END success\npipeline 5\n", out.String())
	assert.Equal(t, "WAIT running · call ci_wait again\nWAIT running · call ci_wait again\n", progress.String())
}

func TestCIRefused(t *testing.T) {
	b, calls := ciServer(t, "")
	for args, want := range map[string][]string{
		"no tool nothing the token may call; the tools: status, restart, wait": {"nothing"},
		"ci_status takes no step; it takes: pipeline, pr":                      {"status", "step=1"},
		"pipeline: want an integer, not \"x\"":                                 {"status", "pipeline=x"},
		"failed_only: want true or false, not \"no\"":                          {"restart", "failed_only=no"},
		"pr: want name=value":                                                  {"status", "pr"},
	} {
		assert.EqualError(t, ci(t.Context(), b, want, "", io.Discard, io.Discard), args)
	}
	assert.ErrorContains(t, ci(t.Context(), b, []string{"status"}, "[1]", io.Discard, io.Discard), "--json: want a JSON object")
	assert.Empty(t, *calls)

	unset := &Bridge{}
	assert.ErrorContains(t, ci(t.Context(), unset, nil, "", io.Discard, io.Discard), "not configured")
}
