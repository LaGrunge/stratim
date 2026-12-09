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
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/cli/pipeline/watch"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/agents"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// slowFailure runs long enough for the agents to wait more than once, and
// fails.
const slowFailure = `
skip_clone: true
steps:
  - name: unit
    image: dummy
    commands:
      - echo testing
    environment:
      SLEEP: 12s
      STEP_EXIT_CODE: "1"
`

// agentCommit is the commit the agent pushed.
const agentCommit = "5f1ac0ffee5f1ac0ffee5f1ac0ffee5f1ac0ffee"

// window is the window of a ci_wait of the agent that calls it in a loop,
// in seconds: shorter than the pipeline, and than the time its webhook
// takes.
const window = 2

// startMCPAgent waits through the bridge in the background, ci_wait with
// the window given, and sends what it read.
func startMCPAgent(t *testing.T, server, token string, repo *model.Repo, windowS int) <-chan agents.Verdict {
	t.Helper()
	s, err := agents.Start(t.Context(), &mcp.Bridge{Server: server, Token: token, Git: checkoutGit(repo, "main", agentCommit)})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	done := make(chan agents.Verdict, 1)
	go func() { done <- agents.WaitMCP(s, agentCommit, windowS, 100) }()
	return done
}

// endOf waits for the end of the pipeline, and gives the last time it was
// seen running and the first time it was seen ended, as this test saw them.
func endOf(t *testing.T, s store.Store, id int64) (running, ended time.Time, p *model.Pipeline) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		before := time.Now()
		got, err := s.GetPipeline(id)
		require.NoError(t, err)
		if got.Status.IsDone() {
			return running, time.Now(), got
		}
		running = before
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the pipeline did not end")
	return running, ended, nil
}

// TestAgentWaitsThroughRestart is the contract of S1-0f: three agents wait
// for the pipeline of the commit they pushed, one through pipeline watch,
// one through a loop of short ci_wait calls and one through a single
// ci_wait answered as a stream, from before the pipeline exists, through a
// proxy that cuts the requests and answers a bare 404 while the server is
// recreated, then a bare 500 while it stops, to its end: each reads END
// failure as the first final verdict it reads, not before the end and
// within 5 s of it.
func TestAgentWaitsThroughRestart(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(slowFailure)}})
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	proxy := agents.NewProxy(t, env.APIURL(t))
	token := env.OwnerToken(t)

	// they start waiting right after the push, before the pipeline exists
	var watchOut agents.SyncBuffer
	watched := make(chan agents.Verdict, 1)
	go func() {
		watched <- agents.Watch(t.Context(), proxy.URL, token, repo.FullName, agentCommit, "2m", &watchOut)
	}()
	looped := startMCPAgent(t, proxy.URL, token, repo, window)
	streamed := startMCPAgent(t, proxy.URL, token, repo, 90)

	// the webhook comes later than a window of ci_wait
	time.Sleep(time.Duration(window)*time.Second + 1500*time.Millisecond)
	p := env.DummyPipeline(model.EventPush)
	p.Commit = agentCommit
	created, err := pipeline.Create(t.Context(), env.Store, repo, p)
	require.NoError(t, err)
	setup.WaitForStepRunning(t, env.Store, created.ID, "unit")
	require.Eventually(t, func() bool { return strings.Contains(watchOut.String(), " watch ") }, 10*time.Second, 10*time.Millisecond, "the watch found the pipeline")
	time.Sleep(500 * time.Millisecond)

	// the server is recreated: the proxy cuts the requests, the stream of
	// the long ci_wait among them, and answers a bare 404 for longer than
	// the first delay to reconnect after; then the server stops, and the
	// proxy's forward-auth answers a bare 500
	require.Positive(t, proxy.InFlight(), "the long ci_wait streams")
	proxy.Down(http.StatusNotFound, 3*time.Second)
	proxy.Down(http.StatusInternalServerError, 1500*time.Millisecond)

	running, ended, end := endOf(t, env.Store, created.ID)
	require.Equal(t, model.StatusFailure, end.Status)

	for name, ch := range map[string]<-chan agents.Verdict{"pipeline watch": watched, "ci_wait in a loop": looped, "ci_wait streamed": streamed} {
		var got agents.Verdict
		select {
		case got = <-ch:
		case <-time.After(time.Minute):
			t.Fatalf("%s did not end", name)
		}
		t.Logf("%s read:\n%s", name, got.Out)
		require.NoError(t, got.Err, "%s: %s", name, got.Out)
		assert.Equal(t, "END failure", got.Line, name)
		assert.True(t, got.At.After(running), "%s read the end after the pipeline was last seen running", name)
		assert.Less(t, got.At.Sub(ended), 5*time.Second, "%s told the end within 5 s", name)
		assert.Empty(t, got.Finals, "%s read no final verdict before the end", name)
		switch name {
		case "ci_wait in a loop":
			waits := strings.Join(got.Waits, "\n")
			t.Logf("%s waited:\n%s", name, waits)
			assert.Contains(t, waits, "WAIT no pipeline of commit 5f1ac0f yet — call ci_wait again", "before the webhook")
			assert.Contains(t, waits, "WAIT the server is restarting or cannot be reached, away for ", "a window the proxy answered in")
			assert.Contains(t, got.Out, fmt.Sprintf("\npipeline %d #%d failure", created.ID, created.Number), "the lines after the verdict name the pipeline")
		case "ci_wait streamed":
			assert.Empty(t, got.Waits, "one call, its stream cut and asked again within its window")
		default:
			assert.Equal(t, watch.ExitFailed, got.Code)
			assert.Contains(t, got.Out, "404", "the watch went through the 404 of the proxy")
		}
	}
}
