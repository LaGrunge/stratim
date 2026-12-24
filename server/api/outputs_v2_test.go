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

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/textfile"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// outputsV2Env serves the outputs of the steps of a stepsV2Env.
type outputsV2Env struct {
	*stepsV2Env
	// blobs fail with away, if it is set.
	blobs *awayStore
	// contents are those of files, by path, that are not their name.
	contents map[string]string
}

// awayStore is a store that can be away, or gone in the middle of a file.
type awayStore struct {
	blob.Store
	away, midway error
	// stall is waited for by each read, or for its context.
	stall   chan struct{}
	waiting atomic.Int32
}

func (s *awayStore) Get(ctx context.Context, key string, rng blob.Range) (io.ReadCloser, blob.Info, error) {
	if s.away != nil {
		return nil, blob.Info{}, s.away
	}
	if s.stall != nil {
		s.waiting.Add(1)
		select {
		case <-s.stall:
		case <-ctx.Done():
			return nil, blob.Info{}, ctx.Err()
		}
	}
	r, info, err := s.Store.Get(ctx, key, rng)
	if err == nil && s.midway != nil {
		return struct {
			io.Reader
			io.Closer
		}{io.MultiReader(io.LimitReader(r, 3), iotest.ErrReader(s.midway)), r}, info, nil
	}
	return r, info, err
}

func newOutputsV2Env(t *testing.T, public bool) *outputsV2Env {
	env := &outputsV2Env{stepsV2Env: newStepsV2Env(t)}
	dir, err := file.New(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { dir.Close() })
	env.blobs = &awayStore{Store: dir}
	kept, err := outputs.New(env.store, env.store, env.blobs, outputs.Options{MaxStep: 1, MaxFile: 1, MaxFiles: 1, Keep: time.Hour, ReadTimeout: time.Second})
	require.NoError(t, err)
	e := gin.New()
	e.UseRawPath = true // as the router has it
	e.Use(apiv2.Middleware("/api/v2/"), func(c *gin.Context) {
		c.Set("store", env.store)
		if c.GetHeader("X-Test-User") != "" {
			c.Set("user", env.user)
		}
	})
	reader := OutputsReader(public)
	e.GET("/api/v2/pipelines/:pipeline_id/outputs", reader, PipelineOutputsV2)
	e.GET("/api/v2/steps/:step_id/outputs", reader, StepOutputsV2)
	e.GET("/api/v2/steps/:step_id/inputs", session.MustUser(), StepInputsV2)
	e.GET("/api/v2/steps/:step_id/outputs/:output", reader, StepOutputV2)
	e.GET("/api/v2/steps/:step_id/outputs/:output/files/*path", OutputFileReader(public), StepOutputFileV2(kept))
	e.GET("/api/v2/steps/:step_id/outputs/:output/text/*path", reader, StepOutputTextV2(textfile.New(kept, textfile.Options{Timeout: 2 * time.Second})))
	env.srv = httptest.NewServer(e)
	t.Cleanup(env.srv.Close)
	return env
}

// keep has the step keep the output of the files, each named as its content,
// for a time.
func (env *outputsV2Env) keep(t *testing.T, step *model.Step, name string, keep time.Duration, paths ...string) {
	t.Helper()
	require.NoError(t, env.store.OutputsDeclare([]*model.StepOutput{{
		PipelineID: step.PipelineID, StepID: step.ID, Attempt: step.Attempt, Name: name, State: model.OutputPending, Keep: int64(keep.Seconds()), Created: 1,
	}}))
	if len(paths) == 0 {
		return
	}
	id, err := blob.ID(t.Context(), env.blobs)
	require.NoError(t, err)
	r := &model.OutputResult{Name: name, State: model.OutputKept, Digest: "d"}
	for _, p := range paths {
		key := fmt.Sprintf("outputs/%d-%d-%x", step.ID, step.Attempt, name+p)
		content := cmp.Or(env.contents[p], p)
		written, err := env.blobs.Put(t.Context(), key, strings.NewReader(content), int64(len(content)), blob.PutOptions{})
		require.NoError(t, err)
		require.NoError(t, env.store.BlobsCreate([]*model.Blob{{
			Key: key, SHA256: written.SHA256, Size: written.Size, RepoID: 1, StoreID: id, StepID: step.ID, Attempt: step.Attempt, State: model.BlobStored,
		}}, model.BlobLimit{Files: 100, Size: 10000}))
		r.Files = append(r.Files, model.OutputFile{Path: p, SHA256: written.SHA256, Size: written.Size, Mode: 0o644})
	}
	missing, err := env.store.OutputsPublish(t.Context(), model.BlobScope{StoreID: id, RepoID: 1, AnyRepo: true}, step.ID, step.Attempt, []*model.OutputResult{r}, time.Now().Unix())
	require.NoError(t, err)
	require.Empty(t, missing)
}

func TestOutputsV2(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.keep(t, env.mine, "logs", time.Hour, "a.log", "dir/b c.log", "dir/ä.log")
	env.keep(t, env.mine, "old", -time.Hour, "a.log")
	env.keep(t, env.mine, "waiting", time.Hour)

	for _, path := range []string{fmt.Sprintf("pipelines/%d/outputs", env.mine.PipelineID), fmt.Sprintf("steps/%d/outputs", env.mine.ID)} {
		status, body := env.get(t, path, true)
		require.Equal(t, http.StatusOK, status, body)
		var page view.OutputsPage
		require.NoError(t, json.Unmarshal([]byte(body), &page))
		require.Len(t, page.Outputs, 3)
		assert.Equal(t, "kept", page.Outputs[0].State)
		assert.Equal(t, 3, page.Outputs[0].Count)
		assert.Equal(t, "d", page.Outputs[0].SHA256)
		assert.NotEmpty(t, page.Outputs[0].Expires)
		assert.Equal(t, "expired", page.Outputs[1].State)
		assert.Equal(t, "pending", page.Outputs[2].State)
	}
	output := fmt.Sprintf("steps/%d/outputs/", env.mine.ID)
	var paths []string
	for cursor := ""; ; {
		status, body := env.get(t, output+"logs?limit=2&cursor="+cursor, true)
		require.Equal(t, http.StatusOK, status, body)
		var page view.OutputPage
		require.NoError(t, json.Unmarshal([]byte(body), &page))
		for _, f := range page.Files {
			paths = append(paths, f.Path+" "+f.Mode)
		}
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	assert.Equal(t, []string{"a.log 0644", "dir/b c.log 0644", "dir/ä.log 0644"}, paths)

	status, body := env.get(t, output+"logs/files/dir/b%20c.log", true)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "dir/b c.log", body)
	status, body = env.get(t, output+"old/files/a.log", true)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Contains(t, body, "expired at")
	status, body = env.get(t, output+"waiting/files/a.log", true)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Contains(t, body, "not all sent yet")

	for path, want := range map[string]int{
		output + "logs/files/A.log":           http.StatusNotFound,
		output + "logs/files/dir":             http.StatusNotFound,
		output + "other":                      http.StatusNotFound,
		output + "logs?attempt=2":             http.StatusNotFound,
		output + "logs?attempt=1":             http.StatusOK,
		output + "logs?attempt=x":             http.StatusBadRequest,
		output + "logs?limit=0":               http.StatusBadRequest,
		output + "logs?cursor=x":              http.StatusBadRequest,
		"steps/x/outputs":                     http.StatusBadRequest,
		"pipelines/x/outputs":                 http.StatusBadRequest,
		"pipelines/9999/outputs":              http.StatusNotFound,
		fmt.Sprintf("steps/%d/outputs", 9999): http.StatusNotFound,
	} {
		status, body := env.get(t, path, true)
		assert.Equal(t, want, status, "%s: %s", path, body)
	}
}

// What an output is kept after tells a core from the rest.
func TestOutputsV2When(t *testing.T) {
	env := newOutputsV2Env(t, false)
	require.NoError(t, env.store.OutputsDeclare([]*model.StepOutput{
		{PipelineID: env.mine.PipelineID, StepID: env.mine.ID, Attempt: env.mine.Attempt, Name: "cores", When: "failure", State: model.OutputPending, Created: 1},
		{PipelineID: env.mine.PipelineID, StepID: env.mine.ID, Attempt: env.mine.Attempt, Name: "older", State: model.OutputPending, Created: 1},
	}))
	step := fmt.Sprintf("steps/%d/outputs", env.mine.ID)
	for _, path := range []string{fmt.Sprintf("pipelines/%d/outputs", env.mine.PipelineID), step} {
		status, body := env.get(t, path, true)
		require.Equal(t, http.StatusOK, status, body)
		var page struct {
			Outputs []map[string]any `json:"outputs"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &page))
		require.Len(t, page.Outputs, 2)
		assert.Equal(t, "failure", page.Outputs[0]["when"], path)
		assert.NotContains(t, page.Outputs[1], "when", path)
	}
	_, body := env.get(t, step+"/cores", true)
	assert.Contains(t, body, `"when":"failure"`)
}

func TestOutputFileV2Ranges(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.keep(t, env.mine, "logs", time.Hour, "0123456789.html")
	ask := func(header, value string) (int, http.Header, string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("%s/api/v2/steps/%d/outputs/logs/files/0123456789.html", env.srv.URL, env.mine.ID), nil)
		require.NoError(t, err)
		req.Header.Set("X-Test-User", "1")
		req.Header.Set(header, value)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, resp.Header, string(body)
	}
	status, header, body := ask("Range", "bytes=3-5")
	assert.Equal(t, http.StatusPartialContent, status)
	assert.Equal(t, "345", body)
	assert.Equal(t, "bytes 3-5/15", header.Get("Content-Range"))
	assert.Equal(t, "application/octet-stream", header.Get("Content-Type"))
	assert.Equal(t, `attachment; filename=0123456789.html`, header.Get("Content-Disposition"))
	assert.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))
	status, _, _ = ask("If-None-Match", header.Get("ETag"))
	assert.Equal(t, http.StatusNotModified, status)
	status, _, _ = ask("Range", "bytes=20-")
	assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, status)
}

// A text file is read in windows, as JSON whatever is in it.
func TestOutputTextV2(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.contents = map[string]string{"a b/x+y.html": "<script>\n\x1b[31mred\x1b[0m\nlast\n", "core.1": "\x7fELF\x00"}
	env.keep(t, env.mine, "logs", time.Hour, "a b/x+y.html", "core.1")
	env.keep(t, env.mine, "old", -time.Hour, "core.1")
	of := fmt.Sprintf("steps/%d/outputs/", env.mine.ID)
	text := of + "logs/text/a%20b/x+y.html"
	read := func(query string) (w view.OutputText) {
		status, body := env.get(t, text+"?"+query, true)
		require.Equal(t, http.StatusOK, status, body)
		require.NoError(t, json.Unmarshal([]byte(body), &w))
		return w
	}
	three := 3
	assert.Equal(t, view.OutputText{
		StepID: env.mine.ID, Attempt: 1, Output: "logs", Path: "a b/x+y.html", Size: 27,
		Kind: "text", LineCount: &three, Untrusted: true, NextFrom: 3, StoppedBy: "lines",
		Lines: []textfile.Line{{N: 1, Text: "<script>"}, {N: 2, Text: "red"}},
	}, read("lines=2"))
	assert.Equal(t, []textfile.Line{{N: 3, Text: "last"}}, read("from=-1").Lines)
	assert.Equal(t, []textfile.Line{{N: 2, Text: "red", Match: true}}, read("regex=^R&ignore_case=true").Lines)
	assert.Equal(t, 2, read("around=line:-2").Around)

	status, body, header := env.getWith(t, text, nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, header.Get("Content-Type"), "application/json")
	assert.NotContains(t, body, "<script>")
	status, _, _ = env.getWith(t, text, http.Header{"If-None-Match": {header.Get("ETag")}})
	assert.Equal(t, http.StatusNotModified, status)
	_, body = env.get(t, of+"logs/text/core.1", true)
	assert.Contains(t, body, `"kind":"binary"`)

	for path, want := range map[string]string{
		"logs/text/a%20b/x+y.html?around=cause":  "400 around: want line:N",
		"logs/text/a%20b/x+y.html?around=line:0": "400 around: want line:N",
		"logs/text/a%20b/x+y.html?lines=501":     "400 lines: want a number from 1 to 500",
		"logs/text/a%20b/x+y.html?attempt=x":     "400 attempt: want",
		"logs/text/none":                         "404 not found",
		"none/text/a":                            "404 the step declares no output of the name",
		"old/text/core.1":                        "404 the output expired at",
	} {
		status, body := env.get(t, of+path, true)
		code, msg, _ := strings.Cut(want, " ")
		assert.Equal(t, code, fmt.Sprint(status), path)
		assert.Contains(t, body, msg, path)
	}

	env.blobs.away = fmt.Errorf("%w: at s3.example.com", blob.ErrTemporary)
	status, body = env.get(t, text+"?from=2", true)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.NotContains(t, body, "example.com")
	env.blobs.away = blob.ErrNotFound
	status, body = env.get(t, text+"?from=2", true)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Contains(t, body, "not in the blob store any more")

	// a store that does not answer: the slots of a user are taken, and then it
	// took too long
	env.blobs.away, env.blobs.stall = nil, make(chan struct{})
	var wg sync.WaitGroup
	for i := range textfile.ReadsOfOne {
		wg.Go(func() {
			status, body := env.get(t, fmt.Sprintf("%s?from=2&lines=%d&regex=x", text, i+1), true)
			assert.Equal(t, http.StatusGatewayTimeout, status)
			assert.Contains(t, body, `"code":"timeout"`)
			assert.Contains(t, body, "a simpler regex is faster")
		})
	}
	assert.Eventually(t, func() bool { return env.blobs.waiting.Load() == textfile.ReadsOfOne }, 2*time.Second, time.Millisecond)
	status, body, header = env.getWith(t, text+"?from=3", nil)
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Contains(t, body, `"code":"overloaded"`)
	assert.Equal(t, "1", header.Get("Retry-After"))
	wg.Wait()
}

// The files of an output that is on its way are asked for again.
func TestOutputPendingV2(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.keep(t, env.mine, "late", time.Hour)
	for _, as := range []string{"files", "text"} {
		status, body := env.get(t, fmt.Sprintf("steps/%d/outputs/late/%s/a.log", env.mine.ID, as), true)
		assert.Equal(t, http.StatusNotFound, status)
		assert.Contains(t, body, "not all sent yet")
		assert.Contains(t, body, `"retryable":true`)
		assert.Contains(t, body, `"retry_after_s":10`)
	}
}

func TestOutputsV2Access(t *testing.T) {
	for _, public := range []bool{false, true} {
		env := newOutputsV2Env(t, public)
		for _, step := range []*model.Step{env.mine, env.theirs, env.open} {
			env.keep(t, step, "logs", time.Hour, "a.log")
		}
		nobody := map[bool]int{false: http.StatusUnauthorized, true: http.StatusOK}[public]
		private := map[bool]int{false: http.StatusUnauthorized, true: http.StatusNotFound}[public]
		for _, c := range []struct {
			step        *model.Step
			user, guest int
		}{
			{env.mine, http.StatusOK, private}, {env.open, http.StatusOK, nobody}, {env.theirs, http.StatusNotFound, private},
		} {
			for _, path := range []string{
				fmt.Sprintf("pipelines/%d/outputs", c.step.PipelineID), fmt.Sprintf("steps/%d/outputs", c.step.ID),
				fmt.Sprintf("steps/%d/outputs/logs", c.step.ID), fmt.Sprintf("steps/%d/outputs/logs/files/a.log", c.step.ID),
				fmt.Sprintf("steps/%d/outputs/logs/text/a.log", c.step.ID),
			} {
				status, _ := env.get(t, path, true)
				assert.Equal(t, c.user, status, "%s of a user, public %t", path, public)
				status, _ = env.get(t, path, false)
				assert.Equal(t, c.guest, status, "%s of nobody, public %t", path, public)
			}
		}
	}
}

// The list has what is needed to show the outputs, and tells where those of
// the workflows are that a restart took over.
func TestPipelineOutputsV2OfRestart(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.keep(t, env.mine, "cores", time.Hour, "build/core.1")
	env.keep(t, env.mine, "logs", time.Hour, "a.log", "b.log")
	env.keep(t, env.mine, "a-late-one", time.Hour)
	ran := &model.Workflow{PipelineID: env.mine.PipelineID, PID: env.mine.PPID, Name: "build", State: model.StatusSuccess}
	idle := &model.Workflow{PipelineID: env.mine.PipelineID, PID: 77, Name: "lint", State: model.StatusSuccess}
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{ran, idle}))
	restarted := &model.Pipeline{RepoID: env.mineRepo.ID, Status: model.StatusRunning, ReusedWorkflows: []*model.ReusedWorkflow{
		{Name: "new", PipelineNumber: 0}, {Name: "lint", PipelineNumber: 1, WorkflowID: idle.ID}, {Name: "build", PipelineNumber: 1, WorkflowID: ran.ID},
	}}
	require.NoError(t, env.store.CreatePipeline(restarted))

	read := func(id int64) (page view.OutputsPage) {
		status, body := env.get(t, fmt.Sprintf("pipelines/%d/outputs", id), true)
		require.Equal(t, http.StatusOK, status, body)
		require.NoError(t, json.Unmarshal([]byte(body), &page))
		return page
	}
	page := read(env.mine.PipelineID)
	require.Len(t, page.Outputs, 3)
	assert.Equal(t, "build/core.1", page.Outputs[0].Path)
	assert.Equal(t, fmt.Sprintf("/api/v2/steps/%d/outputs/cores/files/build/core.1", env.mine.ID), page.Outputs[0].Address())
	assert.Empty(t, page.Outputs[1].Path)
	assert.Equal(t, "a-late-one", page.Outputs[2].Name, "in the order they were declared")
	assert.Empty(t, page.TakenOver)

	page = read(restarted.ID)
	assert.Equal(t, []view.OutputSummary{}, page.Outputs)
	assert.Equal(t, []view.TakenOverFiles{{Workflow: "build", WorkflowID: ran.ID, PipelineNumber: 1, Count: 3, Size: int64(len("build/core.1a.logb.log"))}}, page.TakenOver)
}

// A pipeline has the files of the steps it credits too, of the run they passed in; one
// that took the workflow over from it counts them.
func TestOutputsV2OfCreditedSteps(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.keep(t, env.mine, "packages", time.Hour, "a.rpm", "b.rpm")
	restarted := &model.Pipeline{RepoID: env.mineRepo.ID, Status: model.StatusSuccess}
	require.NoError(t, env.store.CreatePipeline(restarted))
	workflow := &model.Workflow{PipelineID: restarted.ID, PID: 1, Name: "build", State: model.StatusSuccess, ReusedSteps: []*model.ReusedStep{
		{Name: "build", StepID: env.mine.ID, PipelineNumber: 1, State: model.StatusSuccess},
	}}
	mtr := &model.Step{PipelineID: restarted.ID, UUID: "mtr", PID: 2, PPID: 1, Name: "mtr", State: model.StatusSuccess, Attempt: 1}
	workflow.Children = []*model.Step{mtr}
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{workflow}))
	env.keep(t, mtr, "report", time.Hour, "report.xml")
	again := &model.Pipeline{RepoID: env.mineRepo.ID, Status: model.StatusRunning, ReusedWorkflows: []*model.ReusedWorkflow{
		{Name: "build", PipelineNumber: restarted.Number, WorkflowID: workflow.ID},
	}}
	require.NoError(t, env.store.CreatePipeline(again))

	read := func(id int64) (page view.OutputsPage) {
		status, body := env.get(t, fmt.Sprintf("pipelines/%d/outputs", id), true)
		require.Equal(t, http.StatusOK, status, body)
		require.NoError(t, json.Unmarshal([]byte(body), &page))
		return page
	}
	page := read(restarted.ID)
	require.Len(t, page.Outputs, 2)
	credited, own := page.Outputs[0], page.Outputs[1]
	assert.Equal(t, []any{"packages", env.mine.ID, int64(1), 2}, []any{credited.Name, credited.StepID, credited.PipelineNumber, credited.Count})
	assert.Equal(t, []any{"report", mtr.ID, int64(0)}, []any{own.Name, own.StepID, own.PipelineNumber})
	page = read(again.ID)
	assert.Empty(t, page.Outputs)
	require.Len(t, page.TakenOver, 1)
	assert.Equal(t, 3, page.TakenOver[0].Count, "of its own step and of the one it credits")
}

// What an attempt kept before its agent was lost stays its own: the next one,
// that has nothing yet, is not told to have it.
func TestOutputsV2OfAttempts(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.keep(t, env.mine, "logs", time.Hour, "first")
	workflow := &model.Workflow{PipelineID: env.mine.PipelineID, PID: env.mine.PPID, State: model.StatusRunning}
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{workflow}))
	_, err := env.store.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	step, err := env.store.StepLoad(env.mine.PipelineID, env.mine.ID)
	require.NoError(t, err)
	require.Equal(t, 2, step.Attempt)

	outputs := func(path string) (states []string) {
		status, body := env.get(t, path, true)
		require.Equal(t, http.StatusOK, status, body)
		var page view.OutputsPage
		require.NoError(t, json.Unmarshal([]byte(body), &page))
		for _, o := range page.Outputs {
			states = append(states, fmt.Sprint(o.Attempt, " ", o.State))
		}
		return states
	}
	of := fmt.Sprintf("steps/%d/outputs", step.ID)

	// no agent took the next attempt yet, so nothing of it is declared
	assert.Empty(t, outputs(of))
	for _, path := range []string{"/logs", "/logs/files/first"} {
		status, body := env.get(t, of+path, true)
		assert.Equal(t, http.StatusNotFound, status)
		assert.Contains(t, body, "attempt 2 of the step has no output of the name; attempt=1 has")
	}
	_, body := env.get(t, of+"/none", true)
	assert.Contains(t, body, "the step declares no output of the name")

	env.keep(t, step, "logs", time.Hour)
	assert.Equal(t, []string{"2 pending"}, outputs(of))
	assert.Equal(t, []string{"1 kept"}, outputs(of+"?attempt=1"))
	assert.Equal(t, []string{"1 kept", "2 pending"}, outputs(fmt.Sprintf("pipelines/%d/outputs", step.PipelineID)))
	status, _ := env.get(t, of+"/logs/files/first", true)
	assert.Equal(t, http.StatusNotFound, status)
	status, body = env.get(t, of+"/logs/files/first?attempt=1", true)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "first", body)
}

// A file is the one of the path that was asked for, however that is escaped.
func TestOutputFileV2Paths(t *testing.T) {
	env := newOutputsV2Env(t, false)
	paths := []string{"x+y,1.deb", "x y,1.deb", "a+b", "a b", "100%.log", "100%25.log", "f(1)/[x]/?#&=;.log", "dir/ä+.log"}
	env.keep(t, env.mine, "packages", time.Hour, paths...)
	for _, path := range paths {
		parts := strings.Split(path, "/")
		for i := range parts {
			parts[i] = url.PathEscape(parts[i])
		}
		every := ""
		for _, b := range []byte(path) {
			every += fmt.Sprintf("%%%02X", b)
		}
		for _, escaped := range []string{strings.Join(parts, "/"), url.PathEscape(path), every, (&url.URL{Path: path}).EscapedPath()} {
			status, body := env.get(t, fmt.Sprintf("steps/%d/outputs/packages/files/%s", env.mine.ID, escaped), true)
			assert.Equal(t, http.StatusOK, status, escaped)
			assert.Equal(t, path, body, escaped)
		}
	}
}

// What is wrong with the store is told before a file is said to come, and what
// goes wrong later is in the log.
func TestOutputFileV2Unreadable(t *testing.T) {
	env := newOutputsV2Env(t, false)
	env.keep(t, env.mine, "logs", time.Hour, "0123456789")
	ask := func(header string) (int, string, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("%s/api/v2/steps/%d/outputs/logs/files/0123456789", env.srv.URL, env.mine.ID), nil)
		require.NoError(t, err)
		req.Header.Set("X-Test-User", "1")
		if header != "" {
			req.Header.Set("Range", header)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body), err
	}
	for _, header := range []string{"", "bytes=3-5"} {
		env.blobs.away = fmt.Errorf("%w: at s3.example.com", blob.ErrTemporary)
		status, body, err := ask(header)
		require.NoError(t, err)
		assert.Equal(t, http.StatusServiceUnavailable, status)
		assert.NotContains(t, body, "example.com")
		assert.Contains(t, body, `"retryable":true,"retry_after_s":10`)
		env.blobs.away = blob.ErrNotFound
		status, body, err = ask(header)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, status)
		assert.Contains(t, body, "not in the blob store any more")
		env.blobs.away = nil
	}

	var logged syncBuffer
	was := log.Logger
	log.Logger = zerolog.New(&logged)
	defer func() { log.Logger = was }()
	env.blobs.midway = errors.New("the disk failed")
	_, body, err := ask("")
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, "012", body)
	assert.Eventually(t, func() bool { return strings.Contains(logged.String(), "the disk failed") }, 10*time.Second, time.Millisecond)
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}
