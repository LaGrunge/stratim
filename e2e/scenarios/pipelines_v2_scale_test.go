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
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

const (
	scalePipelines = 10_000
	// The budgets of the server's time, by Server-Timing, the median of
	// scaleRequests requests.
	scaleListBudget    = 50 * time.Millisecond
	scaleSummaryBudget = 80 * time.Millisecond
	scaleRequests      = 9
	// The steps of the pipeline summed up.
	scaleSteps = 200
)

// TestPipelinesV2At10kPipelines: with 10 000 pipelines in a repo, a page of
// them, with each filter, takes the server 50 ms at most, and the summary of
// a pipeline of 200 steps 80 ms, by Server-Timing.
func TestPipelinesV2At10kPipelines(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: simpleSuccessYAML}})
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo

	started := time.Now()
	var big *model.Pipeline
	for i := range scalePipelines {
		p := &model.Pipeline{
			RepoID: repo.ID, Event: model.EventPush, Branch: fmt.Sprintf("branch-%d", i%50),
			Commit: fmt.Sprintf("%040x", i), Ref: "refs/heads/main", Status: model.StatusSuccess,
			Created: started.Unix(), Message: "a commit",
		}
		if i%10 == 0 {
			p.Event, p.Ref = model.EventPull, fmt.Sprintf("refs/pull/%d/head", i%500)
		}
		if i%10 == 1 {
			// of the default branch, which a part of the others' names is not in
			p.Event, p.Branch, p.Cron = model.EventCron, "main", "nightly"
		}
		if i%7 == 0 {
			p.Status = model.StatusFailure
		}
		require.NoError(t, env.Store.CreatePipeline(p))
		if i%100 == 0 || i == scalePipelines-1 {
			steps := 2
			if i == scalePipelines/2 {
				steps, big = scaleSteps, p
			}
			workflow := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "build", State: p.Status}
			for s := range steps {
				workflow.Children = append(workflow.Children, &model.Step{
					UUID: fmt.Sprintf("%d-%d", p.ID, s), PipelineID: p.ID, PID: s + 2, PPID: 1, Name: fmt.Sprintf("step-%d", s),
					State: model.StatusSuccess, Started: 100, Finished: 110,
				})
			}
			require.NoError(t, env.Store.WorkflowsCreate([]*model.Workflow{workflow}))
		}
	}
	t.Logf("%d pipelines stored in %s", scalePipelines, time.Since(started).Round(time.Millisecond))
	require.NotNil(t, big)

	owner := env.OwnerBrowserClient(t)
	token, err := owner.BotTokenCreate(woodpecker.BotTokenCreateOptions{Name: "scale", Scopes: []string{woodpecker.BotScopeRead}})
	require.NoError(t, err)

	for _, query := range []string{
		"", "&branch=branch-7", "&branch_contains=ANCH-7", "&branch_contains=nosuch",
		"&branch_contains=branch&event=cron", "&branch_contains=branch&event=push,cron", "&branch_contains=branch&author=nobody",
		"&branch_contains=branch&status=failure,error", "&branch_contains=branch&status=success&event=cron",
		"&pull_request=70", "&commit=" + fmt.Sprintf("%040x", 4321),
		"&status=failure", "&branch=branch-0&status=failure", "&cursor=" + strconv.FormatInt(big.ID, 10),
	} {
		took := medianTiming(t, env, token.Token, fmt.Sprintf("/api/v2/pipelines?repo=%d%s", repo.ID, query))
		assert.LessOrEqual(t, took, scaleListBudget, "a page%s", query)
	}
	took := medianTiming(t, env, token.Token, fmt.Sprintf("/api/v2/pipelines/%d", big.ID))
	assert.LessOrEqual(t, took, scaleSummaryBudget, "the summary of %d steps", scaleSteps)
}

// medianTiming asks for the path a few times with the bot token, and gives
// the median of the server's times of it by its Server-Timing header.
func medianTiming(t *testing.T, env *setup.ServerEnv, secret, path string) time.Duration {
	t.Helper()
	transport, err := woodpecker.NewTokenTransport(env.APIURL(t), secret, nil)
	require.NoError(t, err)
	client := &http.Client{Transport: transport}
	var took []time.Duration
	for range scaleRequests {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.APIURL(t)+path, nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		took = append(took, serverTiming(t, resp.Header.Get("Server-Timing")))
	}
	slices.Sort(took)
	median := took[len(took)/2]
	t.Logf("%s: median %s, %s to %s", path, median, took[0], took[len(took)-1])
	return median
}

// serverTiming reads total;dur=<ms>.
func serverTiming(t *testing.T, header string) time.Duration {
	t.Helper()
	_, ms, ok := strings.Cut(header, "total;dur=")
	require.True(t, ok, "Server-Timing: %q", header)
	f, err := strconv.ParseFloat(ms, 64)
	require.NoError(t, err)
	return time.Duration(f * float64(time.Millisecond))
}
