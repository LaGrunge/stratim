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

package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-github/v93/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestStatusDescription: GitHub shows a workflow's status note, cut to what
// a commit status holds, and says it can.
func TestStatusDescription(t *testing.T) {
	assert.Equal(t, 140, forge.CapabilitiesOf(&client{}).StatusDescriptionMax)

	tests := []struct{ name, note, want string }{
		{name: "no note", want: "Pipeline failed"},
		{name: "note", note: "3 tests failed since abc123", want: "3 tests failed since abc123"},
		{name: "long note", note: strings.Repeat("x", 300), want: strings.Repeat("x", 139) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent struct {
				Description string `json:"description"`
			}
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(fake.Close)
			gh, err := github.NewClient(github.WithURLs(new(fake.URL+"/"), nil), github.WithHTTPClient(fake.Client()))
			require.NoError(t, err)
			ctx := context.WithValue(t.Context(), githubClientKey, gh)

			c := &client{}
			require.NoError(t, c.Status(ctx, fakeUser, &model.Repo{Owner: "octocat", Name: "Hello-World"},
				&model.Pipeline{Number: 9, Event: model.EventPull, Commit: "abc123"},
				&model.Workflow{Name: "test", State: model.StatusFailure, StatusNote: tt.note}))
			assert.Equal(t, tt.want, sent.Description)
		})
	}
}

// What GitHub is sent of a workflow that did not run, and of a deployment canceled.
func TestStatusOfOneThatDidNotRun(t *testing.T) {
	var sent struct {
		State string `json:"state"`
	}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(fake.Close)
	gh, err := github.NewClient(github.WithURLs(new(fake.URL+"/"), nil), github.WithHTTPClient(fake.Client()))
	require.NoError(t, err)
	ctx := context.WithValue(t.Context(), githubClientKey, gh)
	for _, tt := range []struct {
		event    model.WebhookEvent
		pipeline model.StatusValue
		want     string
	}{
		{model.EventPull, model.StatusRunning, statusPending},
		{model.EventPull, model.StatusSuccess, statusSuccess},
		{model.EventPull, model.StatusFailure, statusError},
		{model.EventPull, model.StatusKilled, statusError},
		{model.EventPull, model.StatusCanceled, statusError},
		{model.EventDeploy, model.StatusCanceled, statusError},
		{model.EventDeploy, model.StatusSkipped, statusError},
	} {
		require.NoError(t, (&client{}).Status(ctx, fakeUser, &model.Repo{Owner: "octocat", Name: "Hello-World"},
			&model.Pipeline{Number: 9, Event: tt.event, Commit: "abc123", Status: tt.pipeline, ForgeURL: "https://github.com/x/deployments/7"},
			&model.Workflow{Name: "test", State: model.StatusSkipped}))
		assert.Equal(t, tt.want, sent.State, "%s, pipeline %s", tt.event, tt.pipeline)
	}
}
