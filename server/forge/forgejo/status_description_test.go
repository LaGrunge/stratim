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

package forgejo

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestStatusDescription: the forge shows no status notes, says so, and its
// statuses go with the usual description.
func TestStatusDescription(t *testing.T) {
	var sent struct {
		Description string `json:"description"`
	}
	f := newTestForge(t, map[string]http.HandlerFunc{
		"/api/v1/repos/octocat/hello/statuses/abc123": func(w http.ResponseWriter, r *http.Request) {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			respond(http.StatusCreated, `{}`)(w, r)
		},
	})
	assert.Zero(t, forge.CapabilitiesOf(f).StatusDescriptionMax)
	require.NoError(t, f.Status(t.Context(), &model.User{AccessToken: "token"}, &model.Repo{Owner: "octocat", Name: "hello"},
		&model.Pipeline{Number: 9, Event: model.EventPush, Commit: "abc123"},
		&model.Workflow{Name: "test", State: model.StatusFailure, StatusNote: "3 tests failed since abc123"}))
	assert.Equal(t, "Pipeline failed", sent.Description)
}

// What the forge is sent of a workflow that did not run, by how its pipeline ended.
func TestStatusOfOneThatDidNotRun(t *testing.T) {
	var sent struct {
		State string `json:"state"`
	}
	f := newTestForge(t, map[string]http.HandlerFunc{
		"/api/v1/repos/octocat/hello/statuses/abc123": func(w http.ResponseWriter, r *http.Request) {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			respond(http.StatusCreated, `{}`)(w, r)
		},
	})
	for _, tt := range []struct {
		workflow, pipeline model.StatusValue
		want               string
	}{
		{model.StatusSkipped, model.StatusRunning, "pending"},
		{model.StatusSkipped, model.StatusSuccess, "success"},
		{model.StatusSkipped, model.StatusFailure, "error"},
		{model.StatusSkipped, model.StatusKilled, "failure"},
		{model.StatusBlocked, model.StatusError, "error"},
		{model.StatusDeclined, model.StatusDeclined, "warning"},
	} {
		require.NoError(t, f.Status(t.Context(), &model.User{AccessToken: "token"}, &model.Repo{Owner: "octocat", Name: "hello"},
			&model.Pipeline{Number: 9, Event: model.EventPush, Commit: "abc123", Status: tt.pipeline},
			&model.Workflow{Name: "test", State: tt.workflow}))
		assert.Equal(t, tt.want, sent.State, "%s in a pipeline %s", tt.workflow, tt.pipeline)
	}
}
