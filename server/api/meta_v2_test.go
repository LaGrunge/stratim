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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func metaServer(deps MetaDeps) http.Handler {
	e := gin.New()
	e.Use(apiv2.Middleware("/api/v2/"))
	e.GET("/api/v2/meta", MetaV2(deps))
	return e
}

func getMeta(t *testing.T, e http.Handler, header http.Header) (*httptest.ResponseRecorder, *Meta) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v2/meta", nil)
	req.Header = header
	e.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		return w, nil
	}
	var m Meta
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m))
	return w, &m
}

func TestMetaV2(t *testing.T) {
	hub := events.NewHub(events.Options{BufferSize: 500})
	// one server for both requests: the answer has the second it started in
	e := metaServer(MetaDeps{Hub: hub, Explain: true, APIDocs: true, URL: "https://ci.example.test"})
	w, m := getMeta(t, e, http.Header{})
	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, m)

	assert.Equal(t, "2", m.API.Version)
	assert.Equal(t, "unstable", m.API.Stability)
	assert.Equal(t, events.SchemaVersion, m.API.SchemaV)
	assert.Equal(t, "https://ci.example.test", m.Server.URL)
	assert.NotEmpty(t, m.Server.StartedAt)
	assert.Equal(t, MetaFeatures{Events: true, Explain: true, APIDocs: true}, m.Features)

	assert.Equal(t, hub.Epoch(), m.Events.Epoch)
	assert.Equal(t, 500, m.Events.Kept)
	assert.Equal(t, "id", m.Events.DedupBy)
	assert.Len(t, m.Events.Types, len(events.Types))
	assert.Contains(t, m.Events.Types, "step.stalled")
	assert.Equal(t, []string{"debug", "info", "notice", "warning", "error"}, m.Events.Severities)
	assert.Equal(t, "notice", m.Events.DefaultMinSeverity)
	assert.Equal(t, []string{"hello", "reset", "end"}, m.Events.Frames)
	assert.Equal(t, []MetaEndCode{{Code: "too_slow", Retryable: true}, {Code: "unauthorized"}}, m.Events.EndCodes)
	assert.Equal(t, map[string]int{"default": events.MaxEventBytes, "step.explained": events.MaxStepExplainedBytes}, m.Events.MaxBytes)

	byName := make(map[string]MetaStatus)
	for _, s := range m.Statuses {
		byName[s.Name] = s
	}
	assert.Equal(t, MetaStatus{Name: "failure", Done: true, Failed: true}, byName["failure"])
	assert.Equal(t, MetaStatus{Name: "killed", Done: true}, byName["killed"])
	assert.Equal(t, MetaStatus{Name: "running"}, byName["running"])

	assert.Contains(t, m.Wait.Reasons, view.WaitTimeout)
	assert.Contains(t, m.Wait.Reasons, events.ReasonStepStalled)
	assert.Equal(t, MetaRange{Default: 50, Min: 1, Max: 1500}, m.Wait.TimeoutS)
	assert.Equal(t, MetaRange{Default: explain.DefaultWindowBytes, Min: explain.MinWindowBytes, Max: explain.MaxWindowBytes}, m.Log.MaxBytes)
	assert.Equal(t, explain.Kinds(), m.Explain.CauseKinds)
	assert.Equal(t, []string{"read", "restart", "settings"}, m.BotTokens.Scopes)
	assert.Equal(t, view.MaxRepos, m.Pipelines.ReposMax)
	assert.Equal(t, []string{
		"push", "pull_request", "pull_request_closed", "pull_request_metadata", "tag", "release", "deployment", "cron", "manual",
	}, m.Pipelines.Events)

	var codes []string
	for _, c := range m.Errors.Codes {
		codes = append(codes, c.Code)
		assert.Equal(t, apiv2.StatusOf(view.ErrorKind(c.Code)), c.HTTPStatus, c.Code)
	}
	assert.True(t, slices.Contains(codes, "server_stopping"))
	assert.Len(t, codes, len(view.ErrorKinds))

	assert.Equal(t, "private, max-age=60", w.Header().Get("Cache-Control"))
	etag := w.Header().Get("ETag")
	require.NotEmpty(t, etag)
	w, _ = getMeta(t, e, http.Header{"If-None-Match": {etag}})
	assert.Equal(t, http.StatusNotModified, w.Code)
}

func TestMetaV2WithoutEvents(t *testing.T) {
	w, m := getMeta(t, metaServer(MetaDeps{}), http.Header{})
	require.Equal(t, http.StatusOK, w.Code)
	assert.False(t, m.Features.Events)
	assert.Zero(t, m.Events.Epoch)
	assert.NotEmpty(t, m.Events.Types, "the enums are told all the same")
}
