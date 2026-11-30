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

package bitbucketdatacenter

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestStatusDescription: Bitbucket Data Center shows no status notes here,
// says so, and its statuses go with the usual description.
func TestStatusDescription(t *testing.T) {
	var sent struct {
		Description string `json:"description"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.True(t, strings.HasSuffix(r.URL.Path, "/projects/PRJ/repos/hello/commits/abc123/builds"), r.URL.Path)
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	c := &client{urlAPI: server.URL}
	assert.Zero(t, forge.CapabilitiesOf(c).StatusDescriptionMax)
	require.NoError(t, c.Status(t.Context(), fakeUser, &model.Repo{Owner: "PRJ", Name: "hello"},
		&model.Pipeline{Number: 9, Event: model.EventPush, Commit: "abc123", Branch: "main"},
		&model.Workflow{Name: "test", State: model.StatusFailure, StatusNote: "3 tests failed since abc123"}))
	assert.Equal(t, "Pipeline failed", sent.Description)
}
