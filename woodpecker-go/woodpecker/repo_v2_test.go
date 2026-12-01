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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserRepos(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/repos", r.URL.Path)
		query = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"items":[{"id":7,"full_name":"o/r","owner":"o","name":"r","default_branch":"trunk",` +
			`"forge_url":"https://forge/o/r","private":true}]}`))
	}))
	t.Cleanup(srv.Close)

	list, err := NewClient(srv.URL, srv.Client()).UserRepos(UserReposOptions{})
	require.NoError(t, err)
	assert.Empty(t, query, "limit left out when 0")
	assert.Equal(t, []RepoView{{
		ID: 7, FullName: "o/r", Owner: "o", Name: "r", DefaultBranch: "trunk", ForgeURL: "https://forge/o/r", Private: true,
	}}, list.Items)

	_, err = NewClient(srv.URL, srv.Client()).UserRepos(UserReposOptions{Limit: 5})
	require.NoError(t, err)
	assert.Equal(t, "limit=5", query)
}
