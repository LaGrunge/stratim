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

func TestForgesSet(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET /api/v2/forges", r.Method+" "+r.URL.Path)
		_, _ = w.Write([]byte(`{"items":[{"id":1,"type":"github","url":"https://github.com","client_id":"c","has_secret":true,"orgs":["acme"],"options":{"merge-ref":true},"from_env":true,"repos":2,"users":3}],"redirect_url":"https://ci.example.com/authorize"}`))
	}))
	defer ts.Close()

	got, err := NewClient(ts.URL, http.DefaultClient).ForgesSet()
	require.NoError(t, err)
	assert.Equal(t, &ForgesSet{
		Items: []ForgeSet{{
			ID: 1, Type: "github", URL: "https://github.com", ClientID: "c", HasSecret: true, Orgs: []string{"acme"},
			Options: map[string]any{"merge-ref": true}, FromEnv: true, Repos: 2, Users: 3,
		}},
		RedirectURL: "https://ci.example.com/authorize",
	}, got)
}
