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
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mcp_sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// The official SDK's client speaks with the server as with any: it
// initializes, lists the tools, calls them, and copes with the stream it may
// not open.
func TestSDKClient(t *testing.T) {
	h := newHarness(t)
	keepAlive := KeepAlive
	KeepAlive = 10 * time.Millisecond
	t.Cleanup(func() { KeepAlive = keepAlive })
	h.backend.wait = func(_ context.Context, id int64, _ time.Duration) (*view.WaitResult, error) {
		time.Sleep(30 * time.Millisecond)
		sum, _ := h.backend.Pipeline(id)
		return &view.WaitResult{Done: true, Met: true, Reason: "pipeline_finished", Until: "finished", Pipeline: sum.PipelineView}, nil
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.srv.ServeHTTP(w, r, &Call{Backend: h.backend})
	}))
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := mcp_sdk.NewClient(&mcp_sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp_sdk.StreamableClientTransport{Endpoint: ts.URL, MaxRetries: -1}, nil)
	require.NoError(t, err)
	defer session.Close()
	assert.Equal(t, "stratim", session.InitializeResult().ServerInfo.Name)
	assert.Contains(t, session.InitializeResult().Instructions, "ci_status")

	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, len(Tools()))
	assert.True(t, tools.Tools[0].Annotations.ReadOnlyHint)

	res, err := session.CallTool(ctx, &mcp_sdk.CallToolParams{Name: "ci_status", Arguments: map[string]any{"repo": "lagrunge/stratim", "pr": 77}})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	require.Len(t, res.Content, 1)
	assert.Contains(t, textOf(t, res), "first cause, step 9912")

	res, err = session.CallTool(ctx, &mcp_sdk.CallToolParams{Name: "ci_log", Arguments: map[string]any{"step": 1}})
	require.NoError(t, err)
	assert.True(t, res.IsError)

	// a long wait, streamed
	res, err = session.CallTool(ctx, &mcp_sdk.CallToolParams{Name: "ci_wait", Arguments: map[string]any{"pipeline": 48190, "timeout_s": 300}})
	require.NoError(t, err)
	assert.Contains(t, textOf(t, res), "done: pipeline_finished")

	require.NoError(t, session.Ping(ctx, nil))
}

func textOf(t *testing.T, res *mcp_sdk.CallToolResult) string {
	t.Helper()
	require.Len(t, res.Content, 1)
	text, ok := res.Content[0].(*mcp_sdk.TextContent)
	require.True(t, ok, "text content")
	return text.Text
}
