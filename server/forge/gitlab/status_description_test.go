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

package gitlab

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestStatusDescription: GitLab shows no status notes here, says so, and
// its statuses go with the usual description.
func TestStatusDescription(t *testing.T) {
	var sent struct {
		Description string `json:"description"`
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/7", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":7}`))
	})
	mux.HandleFunc("/api/v4/projects/7/statuses/abc123", func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	g := load(server.URL)
	assert.Zero(t, forge.CapabilitiesOf(g).StatusDescriptionMax)
	require.NoError(t, g.Status(t.Context(), &model.User{AccessToken: "token"},
		&model.Repo{ForgeRemoteID: "7", Owner: "octocat", Name: "hello"},
		&model.Pipeline{Number: 9, Event: model.EventPush, Commit: "abc123"},
		&model.Workflow{Name: "test", State: model.StatusFailure, StatusNote: "3 tests failed since abc123"}))
	assert.Equal(t, "Pipeline failed", sent.Description)
}

// What the forge is sent of a workflow that did not run, by how its pipeline ended.
func TestStatusOfOneThatDidNotRun(t *testing.T) {
	var sent struct {
		State string `json:"state"`
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/7", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":7}`))
	})
	mux.HandleFunc("/api/v4/projects/7/statuses/abc123", func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	g := load(server.URL)
	for _, tt := range []struct {
		workflow, pipeline model.StatusValue
		want               string
	}{
		{model.StatusSkipped, model.StatusRunning, "pending"},
		{model.StatusSkipped, model.StatusSuccess, "success"},
		{model.StatusSkipped, model.StatusFailure, "failed"},
		{model.StatusSkipped, model.StatusKilled, "canceled"},
		{model.StatusBlocked, model.StatusError, "failed"},
		{model.StatusDeclined, model.StatusDeclined, "failed"},
	} {
		require.NoError(t, g.Status(t.Context(), &model.User{AccessToken: "token"},
			&model.Repo{ForgeRemoteID: "7", Owner: "octocat", Name: "hello"},
			&model.Pipeline{Number: 9, Event: model.EventPush, Commit: "abc123", Status: tt.pipeline},
			&model.Workflow{Name: "test", State: tt.workflow}))
		assert.Equal(t, tt.want, sent.State, "%s in a pipeline %s", tt.workflow, tt.pipeline)
	}
}
