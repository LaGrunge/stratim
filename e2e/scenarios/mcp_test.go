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

package scenarios

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// agentSession is an agent that speaks MCP with the server through the
// stdio bridge of woodpecker-cli, as Claude Code does.
type agentSession struct {
	t     *testing.T
	in    *io.PipeWriter
	out   *bufio.Scanner
	id    int
	calls int
	// bytes are those of the answers of the tools the model reads
	bytes int
}

func startAgentSession(t *testing.T, b *mcp.Bridge) *agentSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- b.Run(t.Context(), inR, outW)
		outW.Close()
	}()
	t.Cleanup(func() {
		inW.Close()
		require.NoError(t, <-done)
	})
	s := &agentSession{t: t, in: inW, out: bufio.NewScanner(outR)}
	s.out.Buffer(make([]byte, 64<<10), 1<<20)
	s.request("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": make(map[string]any), "clientInfo": map[string]any{"name": "e2e", "version": "1"}})
	_, _ = io.WriteString(s.in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	return s
}

func (s *agentSession) request(method string, params any) json.RawMessage {
	s.t.Helper()
	s.id++
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": s.id, "method": method, "params": params})
	require.NoError(s.t, err)
	_, err = s.in.Write(append(data, '\n'))
	require.NoError(s.t, err)
	require.True(s.t, s.out.Scan(), "an answer to %s", method)
	var answer struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	require.NoError(s.t, json.Unmarshal(s.out.Bytes(), &answer), s.out.Text())
	require.Equal(s.t, s.id, answer.ID)
	require.Empty(s.t, answer.Error, "%s", answer.Error)
	return answer.Result
}

// tool calls a tool as the model would, and gives what the model reads.
func (s *agentSession) tool(name string, args map[string]any) string {
	s.t.Helper()
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	require.NoError(s.t, json.Unmarshal(s.request("tools/call", map[string]any{"name": name, "arguments": args}), &res))
	require.Len(s.t, res.Content, 1)
	require.False(s.t, res.IsError, res.Content[0].Text)
	s.calls++
	s.bytes += len(res.Content[0].Text)
	return res.Content[0].Text
}

func (s *agentSession) toolNames() []string {
	s.t.Helper()
	var res struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	require.NoError(s.t, json.Unmarshal(s.request("tools/list", make(map[string]any)), &res))
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// checkoutGit is the git of a checkout of the fixture repo at the commit of
// the pipeline.
func checkoutGit(repo *model.Repo, branch, commit string) func(context.Context, string, ...string) (string, error) {
	return func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "remote get-url origin":
			return "git@github.com:" + repo.FullName + ".git", nil
		case "symbolic-ref --short -q HEAD":
			return branch, nil
		case "rev-parse -q --verify HEAD":
			return commit, nil
		}
		return "", errors.New("no such remote")
	}
}

// TestMCPFailedPR is the contract of S0-17: an agent in the checkout of a PR
// whose pipeline fails learns the status and the first cause in at most 3
// calls and 2000 tokens, through the bridge, with no argument to give.
func TestMCPFailedPR(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(gtestFailure)}})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo

	p := env.DummyPipeline(model.EventPull)
	p.Ref, p.Refspec, p.Branch, p.Commit = "refs/pull/77/head", "feat/mcp:main", "main", "c0ffee77"
	created, err := pipeline.Create(t.Context(), env.Store, repo, p)
	require.NoError(t, err)

	owner := env.OwnerBrowserClient(t)
	bot, err := owner.BotTokenCreate(woodpecker.BotTokenCreateOptions{
		Name: "agent", Scopes: []string{woodpecker.BotScopeRead},
	})
	require.NoError(t, err)
	s := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: bot.Token, Git: checkoutGit(repo, "feat/mcp", "c0ffee77")})
	assert.NotContains(t, s.toolNames(), "ci_restart", "a token without the restart scope")

	// the agent pushed: how does CI fare?
	status := s.tool("ci_status", make(map[string]any))
	if !strings.Contains(status, "first cause") {
		require.Contains(t, status, fmt.Sprintf("next: ci_wait pipeline=%d", created.ID), status)
		status = s.tool("ci_wait", map[string]any{"pipeline": created.ID, "timeout_s": 60})
	}
	assert.Contains(t, status, fmt.Sprintf("pipeline %d #%d failure · PR 77 feat/mcp → main · c0ffee7", created.ID, created.Number))
	assert.Contains(t, status, repo.FullName+" · steps 1: 0 ok, 1 failed")
	assert.Contains(t, status, "first cause, step ")
	assert.Contains(t, status, "gtest · high")
	assert.Contains(t, status, "title| gtest: ColumnstoreRowgroup.SerializeNulls failed at rowgroup-tests.cpp:211")
	assert.Contains(t, status, "| /src/tests/rowgroup-tests.cpp:211: Failure")
	t.Logf("in %d calls, %d bytes; the model read:\n%s", s.calls, s.bytes, status)
	assert.LessOrEqual(t, s.calls, 3)
	assert.LessOrEqual(t, s.bytes/4, 2000, "tokens of the answers")
	assert.LessOrEqual(t, len(status)/4, 600, "tokens of the answer with the cause:\n%s", status)

	// the log around it, by the step the answer names
	var stepID int64
	_, err = fmt.Sscanf(status[strings.Index(status, "first cause, step ")+len("first cause, step "):], "%d", &stepID)
	require.NoError(t, err)
	window := s.tool("ci_log", map[string]any{"step": stepID, "lines": 5})
	assert.Contains(t, window, fmt.Sprintf("step %d failure · lines", stepID))
	assert.Contains(t, window, "| [  FAILED  ] ColumnstoreRowgroup.SerializeNulls (3 ms)")

	// a commit not pushed yet: the newest of the work on its branch, the PR
	// from it
	later := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: bot.Token, Git: checkoutGit(repo, "feat/mcp", "abcdef12")})
	text := later.tool("ci_status", make(map[string]any))
	assert.True(t, strings.HasPrefix(text, "NOT the pipeline of HEAD abcdef1: "), text)
	assert.Contains(t, text, "ci_wait commit=abcdef12 waits for the one of HEAD", "and how to wait for HEAD's")
	assert.Contains(t, text, fmt.Sprintf("\npipeline %d #%d failure · PR 77 feat/mcp → main", created.ID, created.Number))

	// the read-only server never offers a restart, whoever asks
	ro := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), ReadOnly: true, Git: checkoutGit(repo, "", "")})
	assert.NotContains(t, ro.toolNames(), "ci_restart")
	rw := startAgentSession(t, &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(repo, "", "")})
	assert.Contains(t, rw.toolNames(), "ci_restart")
}

// The headers of MCP and of bot tokens are those of the SDK, which the
// bridge sends.
func TestMCPWire(t *testing.T) {
	assert.Equal(t, woodpecker.MCPRepoHeader, api.MCPRepoHeader)
	assert.Equal(t, woodpecker.MCPBranchHeader, api.MCPBranchHeader)
	assert.Equal(t, woodpecker.MCPCommitHeader, api.MCPCommitHeader)
	assert.Equal(t, woodpecker.BotTokenHeader, bottoken.Header)
	assert.Equal(t, woodpecker.BotTokenPrefix, model.BotTokenPrefix)
}
