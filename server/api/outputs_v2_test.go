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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// outputsV2Env serves the outputs of the steps of a stepsV2Env.
type outputsV2Env struct {
	*stepsV2Env
	blobs blob.Store
}

func newOutputsV2Env(t *testing.T, public bool) *outputsV2Env {
	env := &outputsV2Env{stepsV2Env: newStepsV2Env(t)}
	dir, err := file.New(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { dir.Close() })
	env.blobs = dir
	kept, err := outputs.New(env.store, env.store, dir, outputs.Options{MaxStep: 1, MaxFile: 1, MaxFiles: 1, Keep: time.Hour, ReadTimeout: time.Second})
	require.NoError(t, err)
	e := gin.New()
	e.Use(apiv2.Middleware("/api/v2/"), func(c *gin.Context) {
		c.Set("store", env.store)
		if c.GetHeader("X-Test-User") != "" {
			c.Set("user", env.user)
		}
	})
	reader := OutputsReader(public)
	e.GET("/api/v2/pipelines/:pipeline_id/outputs", reader, PipelineOutputsV2)
	e.GET("/api/v2/steps/:step_id/outputs", reader, StepOutputsV2)
	e.GET("/api/v2/steps/:step_id/outputs/:output", reader, StepOutputV2)
	e.GET("/api/v2/steps/:step_id/outputs/:output/files/*path", reader, StepOutputFileV2(kept))
	env.srv = httptest.NewServer(e)
	t.Cleanup(env.srv.Close)
	return env
}

// keep has the step keep the output of the files, each named as its content,
// for a time.
func (env *outputsV2Env) keep(t *testing.T, step *model.Step, name string, keep time.Duration, paths ...string) {
	t.Helper()
	require.NoError(t, env.store.OutputsDeclare([]*model.StepOutput{{
		PipelineID: step.PipelineID, StepID: step.ID, Attempt: 1, Name: name, State: model.OutputPending, Keep: int64(keep.Seconds()), Created: 1,
	}}))
	if len(paths) == 0 {
		return
	}
	r := &model.OutputResult{Name: name, State: model.OutputKept, Digest: "d"}
	for _, p := range paths {
		key := fmt.Sprintf("outputs/%d-%x", step.ID, name+p)
		written, err := env.blobs.Put(t.Context(), key, strings.NewReader(p), int64(len(p)), blob.PutOptions{})
		require.NoError(t, err)
		require.NoError(t, env.store.BlobsCreate([]*model.Blob{{
			Key: key, SHA256: written.SHA256, Size: written.Size, RepoID: 1, State: model.BlobStored,
		}}))
		r.Files = append(r.Files, model.OutputFile{Path: p, SHA256: written.SHA256, Size: written.Size, Mode: 0o644})
	}
	missing, err := env.store.OutputsPublish(t.Context(), model.BlobScope{RepoID: 1, AnyRepo: true}, step.ID, 1, []*model.OutputResult{r}, time.Now().Unix())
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
	assert.Contains(t, body, "it is pending")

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
			} {
				status, _ := env.get(t, path, true)
				assert.Equal(t, c.user, status, "%s of a user, public %t", path, public)
				status, _ = env.get(t, path, false)
				assert.Equal(t, c.guest, status, "%s of nobody, public %t", path, public)
			}
		}
	}
}
