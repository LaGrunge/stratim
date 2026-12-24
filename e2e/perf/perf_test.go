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

//go:build test && perf

// Package perf holds the speed gates of the server and its load test: a
// server in the process, as e2e/setup makes it, over a store that e2e/synth
// fills as a busy CI server's is. They run in the perf workflow, on MariaDB
// when STRATIM_E2E_DATASOURCE names one, never in make test-e2e.
package perf

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/synth"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// ScaleEnv set to "full" makes the nightly scale: the big log of 300 MB.
const ScaleEnv = "PERF_SCALE"

// The budgets, by the server's time of a request (Server-Timing), the 95th
// percentile of gateRequests requests.
const (
	gateRequests = 20
	// The lists the new UI opens with, kept by the board.
	boardBudget = 20 * time.Millisecond
	// Any other request of API v2.
	apiBudget = 100 * time.Millisecond
	// A window of the big log at its first failure.
	logBudget = 300 * time.Millisecond
)

// TestMain logs warnings and worse, as a server in production does at most:
// a trace of every step would be measured with the server. Set
// WOODPECKER_LOG_LEVEL to see more.
func TestMain(m *testing.M) {
	level := zerolog.WarnLevel
	if l, err := zerolog.ParseLevel(os.Getenv("WOODPECKER_LOG_LEVEL")); err == nil && l != zerolog.NoLevel {
		level = l
	}
	zerolog.SetGlobalLevel(level)
	log.Logger = log.Output(setup.LogWriter(zerolog.ConsoleWriter{Out: os.Stderr, NoColor: true}))
	os.Exit(m.Run())
}

func scale() synth.Spec {
	if os.Getenv(ScaleEnv) == "full" {
		return synth.Full
	}
	return synth.PR
}

// world is a server over a filled store, with a bot token of its owner.
type world struct {
	env *setup.ServerEnv
	// base is where the API is served
	base  string
	synth *synth.World
	token string
}

func newWorld(t *testing.T, files []*forge_types.FileMeta) *world {
	t.Helper()
	env := setup.StartServer(t.Context(), t, files)
	env.AllowOwner(t, true)
	w := synth.Seed(t.Context(), t, env.Store, env.Fixtures.Owner, env.Fixtures.Repo, scale())
	t.Logf("synthetic store made in %s", w.Took.Round(time.Millisecond))
	for repoID, pulls := range w.Pulls {
		env.OpenPulls.Set(repoID, pulls)
		env.Pulls.Changed(model.PullAsk{RepoID: repoID, Number: 0})
	}
	tok, err := env.OwnerBrowserClient(t).BotTokenCreate(woodpecker.BotTokenCreateOptions{Name: "perf", Scopes: []string{woodpecker.BotScopeRead}})
	require.NoError(t, err)
	return &world{env: env, synth: w, token: tok.Token, base: env.APIURL(t)}
}

func (w *world) client() *http.Client {
	return &http.Client{Transport: woodpecker.NewBotTokenTransport(w.token, nil)}
}

// get asks for the path and gives the server's time of it.
func (w *world) get(ctx context.Context, c *http.Client, path string) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.base+path, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	return serverTiming(resp.Header.Get("Server-Timing"))
}

// warm asks for the pull requests until they are read: the gates measure
// a server that serves them from memory.
func (w *world) warm(t *testing.T) {
	t.Helper()
	c := w.client()
	require.Eventually(t, func() bool {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, w.base+"/api/v2/pulls", nil)
		if err != nil {
			return false
		}
		resp, err := c.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return err == nil && resp.StatusCode == http.StatusOK && !strings.Contains(string(body), `"warming"`)
	}, time.Minute, 50*time.Millisecond, "the pull requests are read")
	_, err := w.get(t.Context(), c, "/api/v2/heads")
	require.NoError(t, err)
}

// serverTiming reads total;dur=<ms>.
func serverTiming(header string) (time.Duration, error) {
	_, ms, ok := strings.Cut(header, "total;dur=")
	if !ok {
		return 0, fmt.Errorf("no total in Server-Timing %q", header)
	}
	if i := strings.IndexAny(ms, ",;"); i >= 0 {
		ms = ms[:i]
	}
	f, err := strconv.ParseFloat(ms, 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(f * float64(time.Millisecond)), nil
}

// TestPerfGates: on a store of 10 000 pipelines in 21 repos, with open pull
// requests and a pipeline of 200 steps, the requests of API v2 take the
// server their budgets, at the 95th percentile.
func TestPerfGates(t *testing.T) {
	w := newWorld(t, nil)
	w.warm(t)
	r := newResults(t, "server")
	c := w.client()
	first := w.synth.Repos[0]
	gates := []struct {
		name, path string
		budget     time.Duration
	}{
		{"pulls p95", "/api/v2/pulls", boardBudget},
		{"heads p95", "/api/v2/heads", boardBudget},
		{"states of repos p95", "/api/v2/repos/state", boardBudget},
		{"repos p95", "/api/v2/repos", apiBudget},
		{"pipelines p95", fmt.Sprintf("/api/v2/pipelines?repo=%d", first.ID), apiBudget},
		{"pipelines of a branch p95", fmt.Sprintf("/api/v2/pipelines?repo=%d&branch=branch-7", first.ID), apiBudget},
		{"pipeline of 200 steps p95", fmt.Sprintf("/api/v2/pipelines/%d", w.synth.Big.ID), apiBudget},
		{"explain p95", fmt.Sprintf("/api/v2/steps/%d/explain", w.synth.BigStep.ID), apiBudget},
		{"log at the cause p95", fmt.Sprintf("/api/v2/steps/%d/log?around=cause", w.synth.BigStep.ID), logBudget},
		{"log tail p95", fmt.Sprintf("/api/v2/steps/%d/log?from=-200", w.synth.BigStep.ID), logBudget},
	}
	for _, g := range gates {
		took := make([]time.Duration, 0, gateRequests)
		for range gateRequests {
			d, err := w.get(t.Context(), c, g.path)
			require.NoError(t, err)
			took = append(took, d)
		}
		r.ms(g.name, percentile(took, 0.95), g.budget)
	}
}
