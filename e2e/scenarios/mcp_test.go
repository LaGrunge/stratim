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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/agents"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// agentSession is an agent that speaks MCP with the server through the
// stdio bridge of woodpecker-cli, as Claude Code does, that counts what the
// model reads.
type agentSession struct {
	t       *testing.T
	session *agents.Session
	calls   int
	// bytes are those of the answers of the tools the model reads
	bytes int
}

func startAgentSession(t *testing.T, b *mcp.Bridge) *agentSession {
	t.Helper()
	session, err := agents.Start(t.Context(), b)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, session.Close()) })
	return &agentSession{t: t, session: session}
}

func (s *agentSession) request(method string, params any) json.RawMessage {
	s.t.Helper()
	result, err := s.session.Request(method, params)
	require.NoError(s.t, err)
	return result
}

// tool calls a tool as the model would, and gives what the model reads.
func (s *agentSession) tool(name string, args map[string]any) string {
	s.t.Helper()
	text, isError, err := s.session.Tool(name, args)
	require.NoError(s.t, err)
	require.False(s.t, isError, text)
	s.calls++
	s.bytes += len(text)
	return text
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

	// crons are changed by people, and read by all
	assert.Contains(t, rw.toolNames(), "ci_cron_set")
	assert.NotContains(t, s.toolNames(), "ci_cron_set")
	made := rw.tool("ci_cron_set", map[string]any{"cron": "nightly", "schedule": "0 3 * * *", "timezone": "Europe/Berlin"})
	assert.Contains(t, made, "made: nightly · 0 3 * * * Europe/Berlin")

	// every tool the server lists answers woodpecker-cli ci, by name=value
	// pairs typed by the server's own schemas, with a bot token that may
	// restart and cancel
	writer, err := owner.BotTokenCreate(woodpecker.BotTokenCreateOptions{
		Name: "cli", Scopes: []string{woodpecker.BotScopeRead, woodpecker.BotScopeRestart},
	})
	require.NoError(t, err)
	cliBridge := &mcp.Bridge{Server: env.APIURL(t), Token: writer.Token, Git: checkoutGit(repo, "feat/mcp", "c0ffee77")}
	tools, err := cliBridge.Tools(t.Context())
	require.NoError(t, err)
	pid, sid := strconv.FormatInt(created.ID, 10), strconv.FormatInt(stepID, 10)
	type want struct {
		args []string
		text string
		exit int
	}
	wants := map[string]want{
		"status":    {nil, fmt.Sprintf("pipeline %d #%d", created.ID, created.Number), 0},
		"pipelines": {[]string{"limit=2"}, repo.FullName + ", newest first:", 0},
		// a red pipeline: exit 2
		"wait":     {[]string{"pipeline=" + pid, "timeout_s=5"}, "END failure", 2},
		"explain":  {[]string{"step=" + sid}, "gtest", 0},
		"tests":    {[]string{"pipeline=#" + pid}, "pipeline " + pid, 0},
		"flakes":   {[]string{"days=14"}, repo.FullName + " · ", 0},
		"main":     {nil, repo.FullName + " main ", 0},
		"pulls":    {[]string{"person=anna"}, repo.FullName + " · ", 0},
		"log":      {[]string{"step=" + sid, "lines=3", "grep=FAILED"}, fmt.Sprintf("step %d failure", stepID), 0},
		"config":   {[]string{"pipeline=" + pid, "file=.woodpecker.yaml"}, "ColumnstoreRowgroup.SerializeNulls", 0},
		"restart":  {[]string{"pipeline=" + pid, "failed_only=true", "reason=e2e"}, "restarted the failed workflows of pipeline", 0},
		"cancel":   {nil, "canceled pipeline", 0},
		"settings": {nil, "review_before_merge: required · the default", 0},
		"repos":    {[]string{"limit=5"}, repo.FullName, 0},
		"health":   {nil, "objectives in the last", 0},
		"crons":    {nil, "nightly · 0 3 * * * Europe/Berlin", 0},
	}
	restarted := ""
	called := make([]string, 0, len(tools))
	for _, tool := range tools {
		name := strings.TrimPrefix(tool.Name, "ci_")
		w, ok := wants[name]
		require.True(t, ok, "a tool the e2e of woodpecker-cli ci does not call: %s", tool.Name)
		if name == "cancel" {
			// the restart's pipeline, pending
			require.NotEmpty(t, restarted, "ci_restart is listed before ci_cancel")
			w.args = []string{"pipeline=" + restarted, "reason=e2e"}
		}
		var out, errOut bytes.Buffer
		err := mcp.CI(t.Context(), cliBridge, mcp.Call{Args: append([]string{name}, w.args...)}, &out, &errOut)
		if w.exit == 0 {
			require.NoError(t, err, "%s: %s", name, errOut.String())
			assert.Contains(t, out.String(), w.text, name)
		} else {
			var exit cli.ExitCoder
			require.ErrorAs(t, err, &exit, name)
			assert.Equal(t, w.exit, exit.ExitCode(), name)
			assert.Contains(t, out.String()+errOut.String(), w.text, name)
		}
		if name == "restart" {
			text := out.String()
			restarted = strings.Fields(text[strings.Index(text, " as pipeline ")+len(" as pipeline "):])[0]
		}
		called = append(called, name)
	}
	assert.ElementsMatch(t, slices.Collect(maps.Keys(wants)), called)

	// the calls are measured as they are answered: in /api/v2/health/slo
	// and in ci_health
	report := getSLOReport(t, env)
	objectives := make([]string, 0, len(report.Objectives))
	for _, o := range report.Objectives {
		objectives = append(objectives, o.Name)
	}
	assert.Contains(t, objectives, "agent_learned")
	assert.GreaterOrEqual(t, report.Count("agent_tool_calls"), uint64(len(called)), "the calls of the tools")
	assert.Zero(t, report.Count("agent_missed_end"), "no wait missed an end")
	var out, errOut bytes.Buffer
	require.NoError(t, mcp.CI(t.Context(), cliBridge, mcp.Call{Args: []string{"health"}}, &out, &errOut), errOut.String())
	assert.Contains(t, out.String(), "\nagents: ")
	assert.Contains(t, out.String(), " · 0 missed ends · ")
}

// An agent that waits for a pipeline is told of its end, and the time the
// server took to tell it counts in the objective agent_learned.
func TestMCPAgentLearned(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(gtestFailure)}})
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	// no agent: it stays pending until it is canceled
	created, err := pipeline.Create(t.Context(), env.Store, repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	learned := func() sli.ObjectiveReport {
		for _, o := range getSLOReport(t, env).Objectives {
			if o.Name == "agent_learned" {
				return o
			}
		}
		t.Fatal("no objective agent_learned")
		return sli.ObjectiveReport{}
	}
	// the observations within the target, of the objective's report
	within := func(o sli.ObjectiveReport) float64 {
		if o.WithinTarget == nil {
			return 0
		}
		return *o.WithinTarget * float64(o.Count)
	}
	before := learned()

	watching := make(chan struct{}, 1)
	signal := func() {
		select {
		case watching <- struct{}{}:
		default:
		}
	}
	view.WaitWatching.Store(&signal)
	defer view.WaitWatching.Store(nil)
	bridge := &mcp.Bridge{Server: env.APIURL(t), Token: env.OwnerToken(t), Git: checkoutGit(repo, "", "")}
	id := strconv.FormatInt(created.ID, 10)
	waited := make(chan string, 1)
	go func() {
		var out, errOut bytes.Buffer
		_ = mcp.CI(t.Context(), bridge, mcp.Call{Args: []string{"wait", "pipeline=" + id, "timeout_s=60"}}, &out, &errOut)
		waited <- out.String() + errOut.String()
	}()
	select {
	case <-watching:
	case <-time.After(10 * time.Second):
		t.Fatal("the wait does not watch the events")
	}
	view.WaitWatching.Store(nil)

	var out, errOut bytes.Buffer
	require.NoError(t, mcp.CI(t.Context(), bridge, mcp.Call{Args: []string{"cancel", "pipeline=" + id, "reason=e2e"}}, &out, &errOut), errOut.String())
	select {
	case text := <-waited:
		assert.Contains(t, text, "END canceled")
	case <-time.After(30 * time.Second):
		t.Fatal("the wait did not end")
	}
	after := learned()
	assert.GreaterOrEqual(t, after.Count, before.Count+1, "the end the agent waited for")
	assert.GreaterOrEqual(t, within(after), within(before)+1-1e-6, "told within the target")
	assert.NotEqual(t, sli.StatusBreach, after.Status)
}

// getSLOReport reads /api/v2/health/slo as the owner.
func getSLOReport(t *testing.T, env *setup.ServerEnv) sli.Report {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.APIURL(t)+"/api/v2/health/slo", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var report sli.Report
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&report))
	return report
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
