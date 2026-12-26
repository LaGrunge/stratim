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

package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// The web UI answers every address it does not know with its page: not those of the API.
func TestNoAPIRoute(t *testing.T) {
	env := newBotRouterEnv(t)
	signedIn := personalAuth(t, env.owner)
	const page = "the web UI"
	ui := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(page))
	}

	for _, root := range []string{"", "/ci"} {
		server.Config.Server.RootPath = root
		e, _ := load(ui, func(c *gin.Context) { c.Set("store", env.store) })
		do := func(method, path string, header http.Header) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, nil)
			if header != nil {
				req.Header = header.Clone()
			}
			w := httptest.NewRecorder()
			e.ServeHTTP(w, req)
			return w
		}

		for _, r := range []struct{ method, path string }{
			{http.MethodPatch, "/api/repos/1"},
			{http.MethodPost, "/api/repos/repair"},
			{http.MethodGet, "/api/stream/events"},
			{http.MethodGet, "/api"},
			{http.MethodGet, "/api/"},
			{http.MethodDelete, "/api/nothing"},
			{http.MethodGet, "/api/v2"},
			{http.MethodGet, "/api/v2/nothing"},
			{http.MethodPut, "/api/v2/nothing/of%2Fit"},
		} {
			for who, header := range map[string]http.Header{"nobody": nil, "a person": signedIn} {
				t.Run(who+" "+r.method+" "+root+r.path, func(t *testing.T) {
					w := do(r.method, root+r.path, header)
					assert.Equal(t, http.StatusNotFound, w.Code)
					assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))
					var body apiv2.Error
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
					assert.Equal(t, string(view.NotFound), body.Error.Code)
					assert.Contains(t, body.Error.Message, "the API has no "+r.method+" "+root+"/api")
				})
			}
		}

		for _, path := range []string{"/", "/nothing", "/apis", "/r/owner/api/p/1", "/repos/1/pipeline/2"} {
			t.Run("page "+root+path, func(t *testing.T) {
				w := do(http.MethodGet, root+path, nil)
				assert.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, page, w.Body.String())
			})
		}
	}
}
