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

package api

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const testHost = "https://ci.example.test"

// fetch asks the server for the path as the user, with the headers.
func (env *eventsV2Env) fetch(t *testing.T, path string, header ...string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.srv.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("X-Test-User", "1")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultTransport.RoundTrip(req) // no transparent gunzip
	require.NoError(t, err)
	return resp
}

// fetchJSON fetches the path as the user and decodes its JSON.
func fetchJSON[T any](t *testing.T, env *eventsV2Env, path string, header ...string) T {
	t.Helper()
	return decodeBody[T](t, env.fetch(t, path, header...)) //nolint:bodyclose // decodeBody closes it
}

func decodeBody[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var body io.Reader = resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(resp.Body)
		require.NoError(t, err)
		body = gz
	}
	var out T
	require.NoError(t, json.NewDecoder(body).Decode(&out))
	return out
}

// queries counts the queries of the store from now on.
func queries(t *testing.T) func() uint64 {
	t.Helper()
	count := func() uint64 {
		ch := make(chan prometheus.Metric, 64)
		go func() {
			sli.DB.Collect(ch)
			close(ch)
		}()
		var n uint64
		for m := range ch {
			var d dto.Metric
			require.NoError(t, m.Write(&d))
			n += d.GetHistogram().GetSampleCount()
		}
		return n
	}
	start := count()
	return func() uint64 { return count() - start }
}

// seed stores pipelines of the repo: a push to main, a pull request 7 that
// failed with its step, a push to dev, the pull request 7 again, a timeout.
func (env *eventsV2Env) seed(t *testing.T, repo *model.Repo) []*model.Pipeline {
	t.Helper()
	specs := []model.Pipeline{
		{Event: model.EventPush, Branch: "main", Commit: "aaaa1111", Ref: "refs/heads/main", Status: model.StatusSuccess, Message: "first\n\nbody"},
		{Event: model.EventPull, Branch: "main", Commit: "bbbb2222", Ref: "refs/pull/7/head", Status: model.StatusFailure, Title: "Fix it", ForgeURL: "https://forge.example.test/me/mine/pull/7"},
		{Event: model.EventPush, Branch: "dev", Commit: "aaaa3333", Ref: "refs/heads/dev", Status: model.StatusRunning},
		{Event: model.EventPull, Branch: "main", Commit: "bbbb4444", Ref: "refs/pull/7/head", Status: model.StatusSuccess},
		{Event: model.EventPush, Branch: "main", Commit: "cccc5555", Ref: "refs/heads/main", Status: model.StatusTimeout},
	}
	out := make([]*model.Pipeline, 0, len(specs))
	for i := range specs {
		p := specs[i]
		p.RepoID = repo.ID
		require.NoError(t, env.store.CreatePipeline(&p))
		state := p.Status
		require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{{
			PipelineID: p.ID, PID: 1, Name: "build", State: state,
			Children: []*model.Step{
				{UUID: fmt.Sprintf("%d-2", p.ID), PipelineID: p.ID, PID: 2, PPID: 1, Name: "test", State: state, Started: 100, Finished: 160, ExitCode: map[bool]int{true: 1}[state == model.StatusFailure], Failure: model.FailureFail},
				{UUID: fmt.Sprintf("%d-3", p.ID), PipelineID: p.ID, PID: 3, PPID: 1, Name: "lint", State: model.StatusSuccess, Started: 100, Finished: 110},
			},
		}}))
		out = append(out, &p)
	}
	return out
}

func TestPipelinesV2Pages(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seed(t, env.mine)

	var ids []int64
	cursor := ""
	for range 10 {
		page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&limit=2&cursor="+cursor)
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		if page.NextCursor == "" {
			break
		}
		assert.Len(t, page.Items, 2)
		cursor = page.NextCursor
	}
	assert.Equal(t, []int64{ps[4].ID, ps[3].ID, ps[2].ID, ps[1].ID, ps[0].ID}, ids, "every pipeline once, newest first")

	page := fetchJSON[view.PipelinePage](t, env, fmt.Sprintf("/api/v2/pipelines?repo=%d&pull_request=7", env.mine.ID))
	require.Len(t, page.Items, 2)
	failed := page.Items[1]
	assert.Equal(t, view.PipelineView{
		ID: ps[1].ID, RepoID: env.mine.ID, Repo: "me/mine", Number: ps[1].Number, Trigger: "pull_request", Branch: "main",
		Commit: "bbbb2222", PullRequest: "7", Title: "Fix it", Status: "failure", CreatedAt: view.TimeAt(ps[1].Created),
		StepsTotal: 2, StepsOK: 1, StepsFailed: 1,
		FailedSteps: []view.StepView{{
			ID: failed.FailedSteps[0].ID, PID: 2, Name: "test", WorkflowID: failed.FailedSteps[0].WorkflowID, Workflow: "build",
			Status: "failure", ExitCode: new(1), StartedAt: "1970-01-01T00:01:40Z", FinishedAt: "1970-01-01T00:02:40Z",
			DurationS: new(int64(60)),
		}},
		URL:            fmt.Sprintf("%s/r/me/mine/p/%d", testHost, ps[1].Number),
		PullRequestURL: "https://forge.example.test/me/mine/pull/7",
	}, failed)
	assert.Equal(t, "first", fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&commit=aaaa1111").Items[0].Title, "the first line")

	for query, want := range map[string][]int64{
		"branch=dev":             {ps[2].ID},
		"commit=aaaa":            {ps[2].ID, ps[0].ID},
		"status=failure,timeout": {ps[4].ID, ps[1].ID},
		"status=success&status=running&branch=main": {ps[3].ID, ps[0].ID},
	} {
		page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&"+query)
		var got []int64
		for _, item := range page.Items {
			got = append(got, item.ID)
		}
		assert.Equal(t, want, got, query)
	}
}

// TestPipelinesV2Cron: cron selects the pipelines the cron with the name
// made, each told with its cron, with the other filters and the cursor.
func TestPipelinesV2Cron(t *testing.T) {
	env := newEventsV2Env(t)
	var ids []int64
	for _, spec := range []model.Pipeline{
		{Event: model.EventCron, Cron: "perf-bench/nightly", Status: model.StatusSuccess},
		{Event: model.EventCron, Cron: "perf-ui/nightly", Status: model.StatusSuccess},
		{Event: model.EventCron, Cron: "perf-bench/nightly", Status: model.StatusFailure},
		{Event: model.EventPush, Status: model.StatusSuccess},
		{Event: model.EventCron, Cron: "perf-bench/nightly", Status: model.StatusSuccess},
	} {
		p := spec
		p.RepoID, p.Branch, p.Commit, p.Ref = env.mine.ID, "main", "aaaa1111", "refs/heads/main"
		require.NoError(t, env.store.CreatePipeline(&p))
		ids = append(ids, p.ID)
	}
	got := func(query string) (out []int64, crons []string, next string) {
		page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&"+query)
		for _, item := range page.Items {
			out, crons = append(out, item.ID), append(crons, item.Cron)
		}
		return out, crons, page.NextCursor
	}
	found, crons, _ := got("cron=perf-bench/nightly")
	assert.Equal(t, []int64{ids[4], ids[2], ids[0]}, found)
	assert.Equal(t, []string{"perf-bench/nightly", "perf-bench/nightly", "perf-bench/nightly"}, crons)
	found, _, _ = got("cron=perf-bench/nightly&status=success&event=cron&branch=main")
	assert.Equal(t, []int64{ids[4], ids[0]}, found)
	found, _, next := got("cron=perf-bench/nightly&status=success&limit=1")
	assert.Equal(t, []int64{ids[4]}, found)
	found, _, next = got("cron=perf-bench/nightly&status=success&limit=1&cursor=" + next)
	assert.Equal(t, []int64{ids[0]}, found, "the cursor keeps the cron")
	assert.Empty(t, next)
	found, _, _ = got("cron=nightly")
	assert.Empty(t, found, "the whole name")
	_, crons, _ = got("event=push")
	assert.Equal(t, []string{""}, crons, "a push has no cron")
}

// TestPipelinesV2PageBounds: a page that is exactly full has no next page,
// an empty one no items but [], and limits at their bounds.
func TestPipelinesV2PageBounds(t *testing.T) {
	env := newEventsV2Env(t)
	env.seed(t, env.mine) // 4 of them on main

	first := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&branch=main&limit=1")
	assert.Len(t, first.Items, 1)
	assert.NotEmpty(t, first.NextCursor)
	all := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&branch=main&limit=4")
	assert.Len(t, all.Items, 4, "main has 4")
	assert.Empty(t, all.NextCursor, "a page exactly full is the last")
	half := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&branch=main&limit=2")
	second := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&branch=main&limit=2&cursor="+half.NextCursor)
	assert.Len(t, second.Items, 2)
	assert.Empty(t, second.NextCursor, "the second of two full pages is the last")
	assert.Len(t, fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&limit=100").Items, 5)

	resp := env.fetch(t, "/api/v2/pipelines?repo=me/mine&branch=none")
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.NoError(t, err)
	assert.Contains(t, string(body), `"items":[]`)
	assert.NotContains(t, string(body), "next_cursor")

	upper := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&commit=AAAA1111")
	assert.Len(t, upper.Items, 1, "a sha in capitals")
	empty := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&status=,")
	assert.Len(t, empty.Items, 5, "no status given: any")
	twice := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&status=failure,,failure")
	assert.Len(t, twice.Items, 1)
}

func TestPipelinesV2Refused(t *testing.T) {
	env := newEventsV2Env(t)
	env.seed(t, env.theirs)
	for query, want := range map[string]int{
		"":                            http.StatusBadRequest,
		"repo=me/mine&commit=XYZ":     http.StatusBadRequest,
		"repo=me/mine&commit=abc":     http.StatusBadRequest,
		"repo=me/mine&pull_request=x": http.StatusBadRequest,
		"repo=me/mine&status=lost":    http.StatusBadRequest,
		"repo=me/mine&limit=0":        http.StatusBadRequest,
		"repo=me/mine&limit=-1":       http.StatusBadRequest,
		"repo=me/mine&limit=abc":      http.StatusBadRequest,
		"repo=me/mine&status=Failure": http.StatusBadRequest,
		"repo=me/mine&limit=101":      http.StatusBadRequest,
		"repo=me/mine&cursor=-1":      http.StatusBadRequest,
		"repo=other/theirs":           http.StatusNotFound,
		"repo=nobody/nothing":         http.StatusNotFound,
		"repo=other/open":             http.StatusOK,
	} {
		resp := env.fetch(t, "/api/v2/pipelines?"+query)
		resp.Body.Close()
		assert.Equal(t, want, resp.StatusCode, query)
	}
	p, err := env.store.GetPipelineNumber(env.theirs, 1)
	require.NoError(t, err)
	resp := env.fetch(t, fmt.Sprintf("/api/v2/pipelines/%d", p.ID))
	resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a pipeline of a repo the user may not read")
	resp = env.fetch(t, "/api/v2/pipelines/999999")
	resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestPipelineV2Summary(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seed(t, env.mine)
	env.hub.Append(events.Event{Type: events.PipelineCreated}) // an event before the read

	resp := env.fetch(t, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID)) //nolint:bodyclose // decodeBody closes it
	etag := resp.Header.Get("ETag")
	eventID := resp.Header.Get(EventIDHeader)
	sum := decodeBody[view.PipelineSummary](t, resp)
	assert.Equal(t, strconv.FormatInt(sum.EventID, 10), eventID, "the header tells the event_id")
	assert.NotEmpty(t, etag)
	assert.Equal(t, env.hub.Head(), sum.EventID, "after the newest event")
	assert.Equal(t, ps[1].ID, sum.ID)
	require.Len(t, sum.Workflows, 1)
	assert.Equal(t, "build", sum.Workflows[0].Name)
	require.Len(t, sum.Workflows[0].Steps, 2)
	assert.Equal(t, []string{"test", "lint"}, []string{sum.Workflows[0].Steps[0].Name, sum.Workflows[0].Steps[1].Name})
	assert.Equal(t, 1, sum.StepsFailed)

	// the same summary, newer events of other pipelines: not modified
	env.hub.Append(events.Event{Type: events.PipelineCreated})
	resp = env.fetch(t, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID), "If-None-Match", etag)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	assert.Equal(t, http.StatusNotModified, resp.StatusCode)
	assert.Empty(t, body)
	assert.Equal(t, etag, resp.Header.Get("ETag"))
	assert.Equal(t, strconv.FormatInt(env.hub.Head(), 10), resp.Header.Get(EventIDHeader),
		"the event to go on from, newer than that of the summary the client has")

	// the pipeline changed: a new summary, a new tag
	env.finish(t, ps[1], model.StatusKilled)
	resp = env.fetch(t, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID), "If-None-Match", etag) //nolint:bodyclose // decodeBody closes it
	assert.NotEqual(t, etag, resp.Header.Get("ETag"))
	assert.Equal(t, "killed", decodeBody[view.PipelineSummary](t, resp).Status)

	// a page has its tag too
	resp = env.fetch(t, "/api/v2/pipelines?repo=me/mine")
	pageTag := resp.Header.Get("ETag")
	resp.Body.Close()
	env.hub.Append(events.Event{Type: events.PipelineCreated})
	resp = env.fetch(t, "/api/v2/pipelines?repo=me/mine", "If-None-Match", strings.TrimPrefix(pageTag, "W/")) // compared weakly
	resp.Body.Close()
	assert.Equal(t, http.StatusNotModified, resp.StatusCode)
}

// A workflow tells its agent: the name, by default that of its machine, only
// to those who may push, the id to all who may read.
func TestPipelineV2Agent(t *testing.T) {
	env := newEventsV2Env(t)
	agent := &model.Agent{Name: "amd64-1", Token: "agent-token"}
	require.NoError(t, env.store.AgentCreate(agent))
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Push: true, Synced: env.synced()}))
	for _, tc := range []struct {
		repo *model.Repo
		want view.AgentView
	}{
		{env.mine, view.AgentView{ID: agent.ID, Name: "amd64-1"}},
		{env.open, view.AgentView{ID: agent.ID}},
	} {
		p := env.seed(t, tc.repo)[2]
		workflows, err := env.store.WorkflowGetTree(p)
		require.NoError(t, err)
		require.NoError(t, env.store.TaskInsert(&model.Task{ID: strconv.FormatInt(workflows[0].ID, 10)}))
		won, err := env.store.WorkflowHandOut(workflows[0].ID, workflows[0].Attempt, agent.ID, false)
		require.NoError(t, err)
		require.True(t, won)
		sum := fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", p.ID))
		require.NotNil(t, sum.Workflows[0].Agent)
		assert.Equal(t, tc.want, *sum.Workflows[0].Agent, tc.repo.FullName)
		assert.Equal(t, tc.want.Name != "", sum.MayRestart, "as who may push")
	}
}

// The summary tells the pids of workflows and steps as stored, not their
// places: those of a pipeline whose workflow 2 was not selected skip it.
func TestPipelineV2PIDs(t *testing.T) {
	env := newEventsV2Env(t)
	p := &model.Pipeline{RepoID: env.mine.ID, Number: 1, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess}
	require.NoError(t, env.store.CreatePipeline(p))
	step := func(pid, ppid int, name string) *model.Step {
		return &model.Step{
			UUID: fmt.Sprintf("%d-%d", p.ID, pid), PipelineID: p.ID, PID: pid, PPID: ppid, Name: name, State: model.StatusSuccess,
		}
	}
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{
		{PipelineID: p.ID, PID: 1, Name: "build", State: model.StatusSuccess, Children: []*model.Step{step(4, 1, "compile")}},
		{PipelineID: p.ID, PID: 3, Name: "test", State: model.StatusSuccess, Children: []*model.Step{step(5, 3, "unit"), step(6, 3, "lint")}},
	}))

	sum := fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", p.ID))
	require.Len(t, sum.Workflows, 2)
	assert.Equal(t, "build", sum.Workflows[0].Name)
	assert.Equal(t, 1, sum.Workflows[0].PID)
	assert.Equal(t, "test", sum.Workflows[1].Name)
	assert.Equal(t, 3, sum.Workflows[1].PID)
	require.Len(t, sum.Workflows[0].Steps, 1)
	assert.Equal(t, 4, sum.Workflows[0].Steps[0].PID)
	require.Len(t, sum.Workflows[1].Steps, 2)
	assert.Equal(t, []int{5, 6}, []int{sum.Workflows[1].Steps[0].PID, sum.Workflows[1].Steps[1].PID})
}

// A pipeline its config stopped tells why, in the summary and in the
// list; one that ran tells its warnings, with where they are.
func TestPipelineV2Errors(t *testing.T) {
	env := newEventsV2Env(t)
	secret := `secret "aws_access_key_id" is not allowed to be used with pipeline event "pull_request"`
	errored := &model.Pipeline{
		RepoID: env.mine.ID, Number: 1, Event: model.EventPull, Branch: "main", Status: model.StatusError,
		Errors: []*pipeline_errors.PipelineError{
			{
				Type: pipeline_errors.PipelineErrorTypeLinter, Message: "steps.build: no commands", IsWarning: true,
				Data: &pipeline_errors.LinterErrorData{File: ".woodpecker.yaml", Field: "steps.build"},
			},
			{Type: pipeline_errors.PipelineErrorTypeGeneric, Message: secret + "\n"},
			{Type: pipeline_errors.PipelineErrorTypeCompiler, Message: "second error"},
		},
	}
	require.NoError(t, env.store.CreatePipeline(errored))
	warned := &model.Pipeline{
		RepoID: env.mine.ID, Number: 2, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess,
		Errors: []*pipeline_errors.PipelineError{{
			Type: pipeline_errors.PipelineErrorTypeDeprecation, Message: "secrets is deprecated, use from_secret", IsWarning: true,
			Data: &pipeline_errors.DeprecationErrorData{File: ".woodpecker.yaml", Field: "steps.lint.secrets", Docs: "https://woodpecker-ci.org/docs/usage/secrets"},
		}},
	}
	require.NoError(t, env.store.CreatePipeline(warned))

	sum := fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", errored.ID))
	assert.Equal(t, secret, sum.Error, "the first error, on one line")
	assert.Equal(t, 1, sum.Warnings)
	assert.Empty(t, sum.Workflows)
	assert.Equal(t, []view.PipelineErrorView{
		{Type: "generic", Message: secret},
		{Type: "compiler", Message: "second error"},
		{Type: "linter", Message: "steps.build: no commands", IsWarning: true, File: ".woodpecker.yaml", Field: "steps.build"},
	}, sum.Errors, "errors first, then warnings, with where they are")
	assert.Equal(t, 2, sum.ErrorsTotal)

	sum = fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", warned.ID))
	assert.Empty(t, sum.Error)
	assert.Zero(t, sum.ErrorsTotal)
	assert.Equal(t, 1, sum.Warnings)
	assert.Equal(t, []view.PipelineErrorView{{
		Type: "deprecation", Message: "secrets is deprecated, use from_secret", IsWarning: true,
		File: ".woodpecker.yaml", Field: "steps.lint.secrets", Docs: "https://woodpecker-ci.org/docs/usage/secrets",
	}}, sum.Errors)

	page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine")
	require.Len(t, page.Items, 2)
	assert.Equal(t, warned.ID, page.Items[0].ID)
	assert.Empty(t, page.Items[0].Error)
	assert.Equal(t, 1, page.Items[0].Warnings)
	assert.Equal(t, secret, page.Items[1].Error, "a list row tells the first error")
}

// userLookups are the queries the test server makes of each request before
// its handler: it looks the user up, as the server's session does.
const userLookups = 1

// TestPipelinesV2Queries: a page and a summary take seven queries at most,
// however many pipelines, workflows, steps and causes they tell of.
func TestPipelinesV2Queries(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seed(t, env.mine)
	env.seed(t, env.mine)

	count := queries(t)
	page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&limit=10")
	assert.Len(t, page.Items, 10)
	assert.LessOrEqual(t, count()-userLookups, uint64(7), "a page")

	env.seed(t, env.open)
	count = queries(t)
	page = fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&repo=other/open&limit=15")
	assert.Len(t, page.Items, 15)
	assert.LessOrEqual(t, count()-userLookups, uint64(7+3), "a page of two repos: three more reads")

	count = queries(t)
	fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID))
	assert.LessOrEqual(t, count()-userLookups, uint64(7), "a summary")

	count = queries(t)
	fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", ps[0].ID))
	assert.LessOrEqual(t, count()-userLookups, uint64(5), "a summary without a failed step reads no causes")
}

// TestPipelinesV2Causes: the failed steps of a page and of a summary tell
// the cause the server found of them, the others none.
func TestPipelinesV2Causes(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seed(t, env.mine)
	steps, err := env.store.StepList(ps[1].ID)
	require.NoError(t, err)
	byName := make(map[string]*model.Step)
	for _, s := range steps {
		byName[s.Name] = s
	}
	before := fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID))
	assert.Nil(t, before.Workflows[0].Steps[0].Cause, "none found yet")

	for _, s := range []*model.Step{byName["test"], byName["lint"]} {
		require.NoError(t, errOf(env.store.StepCauseSave(t.Context(), 1, &model.StepCause{
			StepID: s.ID, PipelineID: ps[1].ID, Kind: "gtest", Title: "gtest: A.B failed at t.cc:12", Line: 2,
			Confidence: "high", Created: 100,
		})))
	}
	want := &view.CauseView{Kind: "gtest", Title: "gtest: A.B failed at t.cc:12", Line: 2, Confidence: "high", Untrusted: true}

	sum := fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID))
	require.Len(t, sum.Workflows[0].Steps, 2)
	assert.Equal(t, want, sum.Workflows[0].Steps[0].Cause)
	assert.Nil(t, sum.Workflows[0].Steps[1].Cause, "not of a step that succeeded")
	require.Len(t, sum.FailedSteps, 1)
	assert.Equal(t, want, sum.FailedSteps[0].Cause)

	page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine")
	for _, item := range page.Items {
		if item.ID != ps[1].ID {
			for _, s := range item.FailedSteps {
				assert.Nil(t, s.Cause, "pipeline %d", item.ID)
			}
			continue
		}
		require.Len(t, item.FailedSteps, 1)
		assert.Equal(t, want, item.FailedSteps[0].Cause)
	}

	resp := env.fetch(t, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID))
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.NoError(t, err)
	assert.Contains(t, string(body),
		`"cause":{"kind":"gtest","title":"gtest: A.B failed at t.cc:12","line":2,"confidence":"high","untrusted":true}`)
}

// causesDown is a store whose causes cannot be read.
type causesDown struct{ store.Store }

func (causesDown) StepCausesFind(...int64) (map[int64]*model.StepCause, error) {
	return nil, errors.New("database is down")
}

// TestPipelinesV2CausesDown: causes that cannot be read leave them out, the
// pipelines and their failed steps are told all the same.
func TestPipelinesV2CausesDown(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seed(t, env.mine)
	steps, err := env.store.StepList(ps[1].ID)
	require.NoError(t, err)
	for _, s := range steps {
		require.NoError(t, errOf(env.store.StepCauseSave(t.Context(), 1, &model.StepCause{StepID: s.ID, PipelineID: ps[1].ID, Kind: "gtest"})))
	}
	env.wrap = func(s store.Store) store.Store { return causesDown{s} }

	sum := fetchJSON[view.PipelineSummary](t, env, fmt.Sprintf("/api/v2/pipelines/%d", ps[1].ID))
	require.Len(t, sum.FailedSteps, 1)
	assert.Equal(t, "test", sum.FailedSteps[0].Name)
	assert.Nil(t, sum.FailedSteps[0].Cause)
	assert.Nil(t, sum.Workflows[0].Steps[0].Cause)

	page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&pull_request=7")
	require.Len(t, page.Items, 2)
	require.Len(t, page.Items[1].FailedSteps, 1)
	assert.Equal(t, "test", page.Items[1].FailedSteps[0].Name)
	assert.Nil(t, page.Items[1].FailedSteps[0].Cause)
}

func TestPipelinesV2Gzip(t *testing.T) {
	env := newEventsV2Env(t)
	for range 4 {
		env.seed(t, env.mine)
	}
	resp := env.fetch(t, "/api/v2/pipelines?repo=me/mine", "Accept-Encoding", "gzip") //nolint:bodyclose // decodeBody closes it
	assert.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
	assert.Contains(t, resp.Header.Values("Vary"), "Accept-Encoding")
	page := decodeBody[view.PipelinePage](t, resp)
	assert.Len(t, page.Items, 20)

	resp = env.fetch(t, "/api/v2/pipelines?repo=me/mine", "Accept-Encoding", "gzip;q=0")
	assert.Empty(t, resp.Header.Get("Content-Encoding"))
	resp.Body.Close()

	small := url.Values{"repo": {"me/mine"}, "branch": {"none"}}
	resp = env.fetch(t, "/api/v2/pipelines?"+small.Encode(), "Accept-Encoding", "gzip")
	assert.Empty(t, resp.Header.Get("Content-Encoding"), "a small answer as it is")
	resp.Body.Close()

	resp = env.fetch(t, "/api/v2/pipelines?repo=me/mine")
	etag := resp.Header.Get("ETag")
	resp.Body.Close()
	resp = env.fetch(t, "/api/v2/pipelines?repo=me/mine", "Accept-Encoding", "gzip", "If-None-Match", etag)
	assert.Equal(t, http.StatusNotModified, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Content-Encoding"))
	resp.Body.Close()
}

// ids are the ids of the items of a page.
func ids(page view.PipelinePage) []int64 {
	out := make([]int64, 0, len(page.Items))
	for _, item := range page.Items {
		out = append(out, item.ID)
	}
	return out
}

// TestPipelinesV2ManyRepos: a page of several repos is newest first across
// them, and its cursor goes through every pipeline of them once, with the
// filters too.
func TestPipelinesV2ManyRepos(t *testing.T) {
	env := newEventsV2Env(t)
	var all, pushes []int64 // newest first
	for i := range 7 {
		for _, repo := range []*model.Repo{env.mine, env.open} {
			event := []model.WebhookEvent{model.EventPush, model.EventCron, model.EventManual}[i%3]
			p := &model.Pipeline{RepoID: repo.ID, Event: event, Branch: "main", Status: model.StatusSuccess, Author: "alice"}
			require.NoError(t, env.store.CreatePipeline(p))
			all = append([]int64{p.ID}, all...)
			if event == model.EventPush {
				pushes = append([]int64{p.ID}, pushes...)
			}
		}
	}
	theirs := &model.Pipeline{RepoID: env.theirs.ID, Event: model.EventPush, Status: model.StatusSuccess}
	require.NoError(t, env.store.CreatePipeline(theirs))

	walk := func(query string) []int64 {
		var got []int64
		cursor := ""
		for range 20 {
			page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?"+query+"&cursor="+cursor)
			got = append(got, ids(page)...)
			if page.NextCursor == "" {
				return got
			}
			cursor = page.NextCursor
		}
		t.Fatalf("%s: no last page", query)
		return nil
	}
	assert.Equal(t, all, walk("repo=me/mine&repo=other/open&limit=3"), "every pipeline once, newest first across the repos")
	assert.Equal(t, all, walk(fmt.Sprintf("repo=%d,other/open&limit=4", env.mine.ID)), "separated by commas, by id or name")
	assert.Equal(t, all, walk(fmt.Sprintf("repo=other/open&repo=%d&repo=me/mine&limit=100", env.mine.ID)), "a repo given twice is once")
	assert.Equal(t, pushes, walk("repo=me/mine&repo=other/open&event=push&limit=2"), "a filter across the repos")

	page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&repo=other/open&limit=2")
	require.Len(t, page.Items, 2)
	assert.Equal(t, []string{"other/open", "me/mine"}, []string{page.Items[0].Repo, page.Items[1].Repo}, "each item tells its repo")
	assert.Equal(t, env.open.ID, page.Items[0].RepoID)
	assert.Contains(t, page.Items[0].URL, "/r/"+env.open.FullName+"/p/", "and its link")

	// a repo the user may not read, or that is not: not found, which one told
	for _, query := range []string{"repo=me/mine&repo=other/theirs", "repo=me/mine,nobody/nothing"} {
		resp := env.fetch(t, "/api/v2/pipelines?"+query)
		e := decodeV2Error(t, resp)
		resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, query)
		assert.Equal(t, "not_found", e.Code, query)
		assert.Equal(t, "repo", e.Param, query)
	}
	// more repos than a page may be of
	many := url.Values{}
	for i := range view.MaxRepos + 1 {
		many.Add("repo", fmt.Sprintf("someone/r%d", i))
	}
	resp := env.fetch(t, "/api/v2/pipelines?"+many.Encode())
	e := decodeV2Error(t, resp)
	resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, "repo", e.Param)
}

// TestPipelinesV2ManyReposBot: a bot token restricted to some repos lists
// those only.
func TestPipelinesV2ManyReposBot(t *testing.T) {
	env := newEventsV2Env(t)
	env.seed(t, env.mine)
	env.seed(t, env.open)
	bot := env.createBot(t, BotTokenRequest{Name: "watcher", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.mine.ID}})

	status, body := env.call(t, http.MethodGet, "/api/v2/pipelines?repo=me/mine", botAuth(bot.Token), nil)
	assert.Equal(t, http.StatusOK, status, string(body))
	status, body = env.call(t, http.MethodGet, "/api/v2/pipelines?repo=me/mine&repo=other/open", botAuth(bot.Token), nil)
	assert.Equal(t, http.StatusNotFound, status, "a repo the token is restricted away from: %s", body)
	assert.Contains(t, string(body), "other/open")
	status, _ = env.call(t, http.MethodGet, "/api/v2/pipelines?repo=me/mine&repo=other/open", userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusOK, status, "the owner reads both")
}

// TestPipelinesV2NumberEventAuthor: the pipeline with a number of the one
// repo given, the pipelines of events and of an author.
func TestPipelinesV2NumberEventAuthor(t *testing.T) {
	env := newEventsV2Env(t)
	create := func(event model.WebhookEvent, author string) *model.Pipeline {
		p := &model.Pipeline{RepoID: env.mine.ID, Event: event, Branch: "main", Status: model.StatusSuccess, Author: author}
		require.NoError(t, env.store.CreatePipeline(p))
		return p
	}
	push := create(model.EventPush, "alice")
	cron := create(model.EventCron, "")
	manual := create(model.EventManual, "bob")
	tag := create(model.EventTag, "alice")
	env.seed(t, env.open) // its numbers are those of mine too

	for query, want := range map[string][]int64{
		fmt.Sprintf("number=%d", cron.Number):            {cron.ID},
		fmt.Sprintf("number=%d&event=push", cron.Number): {},
		"number=99":                  {},
		"number=9223372036854775807": {},
		"event=cron":                 {cron.ID},
		"event=push,manual":          {manual.ID, push.ID},
		"event=push&event=tag":       {tag.ID, push.ID},
		"author=alice":               {tag.ID, push.ID},
		"author=alice&event=tag":     {tag.ID},
		"author=nobody":              {},
		fmt.Sprintf("author=alice&cursor=%d", tag.ID):        {push.ID},
		fmt.Sprintf("event=manual&number=%d", manual.Number): {manual.ID},
	} {
		page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&"+query)
		assert.Equal(t, want, ids(page), query)
		assert.Empty(t, page.NextCursor, query)
	}
	one := fetchJSON[view.PipelinePage](t, env, fmt.Sprintf("/api/v2/pipelines?repo=me/mine&number=%d&limit=1", push.Number))
	assert.Equal(t, []int64{push.ID}, ids(one))
	assert.Empty(t, one.NextCursor, "the one pipeline of the number has no next page")

	for query, param := range map[string]string{
		"repo=me/mine&repo=other/open&number=1":   "number",
		"repo=me/mine,other/open&number=1":        "number",
		"number=1":                                "repo",
		"repo=me/mine&number=abc":                 "number",
		"repo=me/mine&number=0":                   "number",
		"repo=me/mine&number=-1":                  "number",
		"repo=me/mine&number=9223372036854775808": "number",
		"repo=me/mine&event=Push":                 "event",
		"repo=me/mine&event=commit":               "event",
	} {
		resp := env.fetch(t, "/api/v2/pipelines?"+query)
		e := decodeV2Error(t, resp)
		resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, query)
		assert.Equal(t, "invalid_request", e.Code, query)
		assert.Equal(t, param, e.Param, query)
	}
}

// TestPipelinesV2Branch: branch is the whole name the forge tells, and
// branch_contains a part of the one worked on, over the pages too.
func TestPipelinesV2Branch(t *testing.T) {
	env := newEventsV2Env(t)
	create := func(event model.WebhookEvent, branch, refspec string) int64 {
		p := &model.Pipeline{RepoID: env.mine.ID, Event: event, Branch: branch, Refspec: refspec, Status: model.StatusSuccess}
		if refspec != "" {
			p.Ref = "refs/pull/7/head"
		}
		require.NoError(t, env.store.CreatePipeline(p))
		return p.ID
	}
	push := create(model.EventPush, "Fix-join", "")
	main := create(model.EventPush, "main", "")
	pr := create(model.EventPull, "main", "Fix-join:main")

	ids := func(query string) []int64 {
		out := []int64{}
		for cursor := ""; ; {
			page := fetchJSON[view.PipelinePage](t, env, "/api/v2/pipelines?repo=me/mine&limit=1&cursor="+cursor+"&"+query)
			for _, item := range page.Items {
				out = append(out, item.ID)
			}
			if cursor = page.NextCursor; cursor == "" {
				return out
			}
		}
	}
	assert.Equal(t, []int64{pr, main}, ids("branch=main"), "the pull requests into it too, as the forge tells")
	assert.Equal(t, []int64{push}, ids("branch=Fix-join"))
	assert.Empty(t, ids("branch=join"), "the whole name")
	assert.Equal(t, []int64{pr, push}, ids("branch_contains=+JOIN+"))
	assert.Equal(t, []int64{main}, ids("branch_contains=main"))
	assert.Empty(t, ids("branch_contains=nosuch"))

	resp := env.fetch(t, "/api/v2/pipelines?repo=me/mine&branch_contains="+strings.Repeat("a", 256))
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}
