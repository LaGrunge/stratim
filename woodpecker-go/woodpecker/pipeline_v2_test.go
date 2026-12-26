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

package woodpecker

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelineFind(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/pipelines", r.URL.Path)
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"items":[{"id":812,"number":345,"status":"failure","pull_request_url":"https://forge/pull/7",` +
			`"created_at":"2026-12-01T10:00:00Z",` +
			`"failed_steps":[{"id":9,"name":"test","workflow":"build","status":"failure","exit_code":0,"duration_s":31}],"eta_s":60}],` +
			`"next_cursor":"811","event_id":42}`))
	}))
	t.Cleanup(srv.Close)

	page, err := NewClient(srv.URL, srv.Client()).PipelineFind(PipelineFindOptions{
		Repo: "owner/name", Branch: "feature/a b", PullRequest: "7", Statuses: []string{"failure", "timeout"}, Cursor: "9&x",
	})
	require.NoError(t, err)
	assert.Equal(t, url.Values{
		"repo": {"owner/name"}, "branch": {"feature/a b"}, "pull_request": {"7"}, "status": {"failure,timeout"}, "cursor": {"9&x"},
	}, got, "limit left out when 0, values escaped")
	require.Len(t, page.Items, 1)
	item := page.Items[0]
	assert.Equal(t, "https://forge/pull/7", item.PullRequestURL)
	assert.Equal(t, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), item.CreatedAt.UTC())
	assert.True(t, item.FinishedAt.IsZero(), "a time left out")
	require.Len(t, item.FailedSteps, 1)
	require.NotNil(t, item.FailedSteps[0].ExitCode)
	assert.Equal(t, 0, *item.FailedSteps[0].ExitCode, "an exit code of 0 kept")
	assert.Equal(t, int64(31), *item.FailedSteps[0].DurationS)
	assert.Equal(t, int64(60), *item.ETAS)
	assert.Equal(t, "811", page.NextCursor)
	assert.Equal(t, int64(42), page.EventID)

	_, err = NewClient(srv.URL, srv.Client()).PipelineFind(PipelineFindOptions{Repo: "7", Limit: 5})
	require.NoError(t, err)
	assert.Equal(t, url.Values{"repo": {"7"}, "limit": {"5"}}, got)

	_, err = NewClient(srv.URL, srv.Client()).PipelineFind(PipelineFindOptions{
		Repo: "7", Repos: []string{"owner/name", "8"}, Events: []string{"push", "cron"}, Author: "alice", BranchContains: "fix%",
	})
	require.NoError(t, err)
	assert.Equal(t, url.Values{"repo": {"7", "owner/name", "8"}, "event": {"push,cron"}, "author": {"alice"}, "branch_contains": {"fix%"}}, got, "several repos")

	_, err = NewClient(srv.URL, srv.Client()).PipelineFind(PipelineFindOptions{Repo: "7", Cron: "perf-bench/nightly"})
	require.NoError(t, err)
	assert.Equal(t, url.Values{"repo": {"7"}, "cron": {"perf-bench/nightly"}}, got, "the cron")

	_, err = NewClient(srv.URL, srv.Client()).PipelineFind(PipelineFindOptions{Repos: []string{"owner/name"}, Number: 345})
	require.NoError(t, err)
	assert.Equal(t, url.Values{"repo": {"owner/name"}, "number": {"345"}}, got, "the repo in Repos alone")
}

func TestPipelineSummary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/pipelines/812", r.URL.Path)
		_, _ = w.Write([]byte(`{"id":812,"status":"running","event_id":7,"workflows":[{"id":1,"name":"build","status":"running","steps":[{"id":2,"name":"test","status":"running"}]}]}`))
	}))
	t.Cleanup(srv.Close)
	sum, err := NewClient(srv.URL, srv.Client()).PipelineSummary(812)
	require.NoError(t, err)
	assert.Equal(t, int64(812), sum.ID, "the view embedded")
	assert.Equal(t, int64(7), sum.EventID)
	require.Len(t, sum.Workflows, 1)
	assert.Equal(t, "test", sum.Workflows[0].Steps[0].Name)
}

func TestRestartPlan(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v2/pipelines/812/restart-plan", r.URL.Path)
		assert.Equal(t, []string{"smoke", "a/b"}, r.URL.Query()["run"])
		_, _ = io.WriteString(w, `{"pipeline_id":812,"workflows":[{"name":"pkg","from_step":"test","steps":[{"name":"test","action":"run"}]}]}`)
	}))
	defer srv.Close()

	plan, err := NewClient(srv.URL, srv.Client()).RestartPlan(812, RestartPlanOptions{Run: []string{"smoke", "a/b"}})
	require.NoError(t, err)
	assert.Equal(t, "test", plan.Workflows[0].FromStep)
	assert.Equal(t, "run", plan.Workflows[0].Steps[0].Action)
}

func TestPipelineCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v2/pipelines/812/cancel", r.URL.Path)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"reason":"superseded"}`, string(body))
		_, _ = w.Write([]byte(`{"id":812,"status":"killed","event_id":7}`))
	}))
	t.Cleanup(srv.Close)
	sum, err := NewClient(srv.URL, srv.Client()).PipelineCancel(812, PipelineCancelOptions{Reason: "superseded"})
	require.NoError(t, err)
	assert.Equal(t, "killed", sum.Status)
}

func TestPipelineCancelFinished(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"conflict","message":"the pipeline is success"}}`))
	}))
	t.Cleanup(srv.Close)
	_, err := NewClient(srv.URL, srv.Client()).PipelineCancel(812, PipelineCancelOptions{})
	var clientErr *ClientError
	require.ErrorAs(t, err, &clientErr)
	assert.Equal(t, http.StatusConflict, clientErr.StatusCode)
}

func TestRepoActsAs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT /api/v2/repos/7/acts-as", r.Method+" "+r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		assert.JSONEq(t, `{"user_id":3}`, string(body))
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	require.NoError(t, NewClient(srv.URL, srv.Client()).RepoActsAs(7, 3))
}
