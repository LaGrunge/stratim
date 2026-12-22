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
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// goTestFailure is a step whose log is of go test, one subtest failed, with
// lines of the log of a server the tests run: the dummy backend prints the
// commands as its log.
const goTestFailure = `
skip_clone: true
steps:
  - name: unit
    image: dummy
    commands:
      - '{"level":"error","error":"context deadline exceeded","message":"could not store log entries"}'
      - '{"level":"info","message":"no line end"}--- FAIL: TestOpen (0.16s)'
      - '    --- FAIL: TestOpen/empty (0.00s)'
      - '        store_test.go:43: want 1, got 2'
      - '{"level":"error","error":"context deadline exceeded","message":"could not store log entries"}'
      - 'FAIL'
      - "FAIL\texample.com/ci/store\t54.039s"
      - "ok  \texample.com/ci/queue\t(cached)"
      - 'FAIL'
      - 'make: *** [Makefile:208: test] Error 1'
    environment:
      STEP_EXIT_CODE: "1"
`

// TestGoTestFailure: a failed test of go test is in the tests of the
// pipeline, in ci_tests, and the cause of the step.
func TestGoTestFailure(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(goTestFailure)}})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)

	var page view.TestsPage
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		page = view.TestsPage{}
		env.GetV2(t, fmt.Sprintf("pipelines/%d/tests", created.ID), &page)
		assert.NotEmpty(c, page.Steps)
	}, time.Minute, 200*time.Millisecond)
	assert.Equal(t, view.TestCounts{Total: 1, Failed: 1, PassedUnlisted: true}, page.Total)
	require.Len(t, page.Results, 1)
	failed := page.Results[0]
	assert.Equal(t, "example.com/ci/store.TestOpen/empty", failed.Name)
	assert.Equal(t, "store_test.go:43: want 1, got 2", failed.Message)

	var result explain.Result
	env.GetV2(t, fmt.Sprintf("steps/%d/explain", failed.StepID), &result)
	require.NotEmpty(t, result.Causes)
	assert.Equal(t, "gotest", result.Causes[0].Kind)
	assert.Equal(t, "go test: store.TestOpen/empty failed: store_test.go:43: want 1, got 2", result.Causes[0].Title)
	assert.Equal(t, failed.Line, result.Causes[0].Line)

	env.AllowOwner(t, true)
	bot, err := env.OwnerBrowserClient(t).BotTokenCreate(woodpecker.BotTokenCreateOptions{Name: "agent", Scopes: []string{woodpecker.BotScopeRead}})
	require.NoError(t, err)
	s := startAgentSession(t, &mcp.Bridge{
		Server: env.APIURL(t), Token: bot.Token, Git: checkoutGit(env.Fixtures.Repo, "main", created.Commit),
	})
	text := s.tool("ci_tests", map[string]any{"pipeline": created.ID})
	assert.Contains(t, text, "1 failed · the log does not list the tests that passed or were skipped")
	assert.Contains(t, text, "| example.com/ci/store.TestOpen/empty · store_test.go:43: want 1, got 2")
}
