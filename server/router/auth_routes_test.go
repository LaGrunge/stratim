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

package router

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

// personalAuth is the header of a request made with the personal token of
// the user.
func personalAuth(t *testing.T, user *model.User) http.Header {
	t.Helper()
	tok := token.New(token.UserToken)
	tok.Set("user-id", strconv.FormatInt(user.ID, 10))
	signed, err := tok.Sign(user.Hash)
	require.NoError(t, err)
	return http.Header{"Authorization": {"Bearer " + signed}}
}

// sessionAuth is the header of a request made by the web browser of the
// user: its session cookie and its csrf token.
func sessionAuth(t *testing.T, user *model.User) http.Header {
	t.Helper()
	tok := token.New(token.SessToken)
	tok.Set("user-id", strconv.FormatInt(user.ID, 10))
	signed, err := tok.Sign(user.Hash)
	require.NoError(t, err)
	csrf, err := session.CsrfToken(user)
	require.NoError(t, err)
	return http.Header{"Cookie": {"user_sess=" + signed}, "X-Csrf-Token": {csrf}}
}

// The tokens of a user are made and reset with the session of a web
// browser only, through the routes of the server.
func TestTokenRoutesNeedASession(t *testing.T) {
	env := newBotRouterEnv(t)
	admin := &model.User{Login: "root", ForgeRemoteID: "9", Hash: "root-hash", Admin: true}
	require.NoError(t, env.store.CreateUser(admin))
	target := &model.User{Login: "target", ForgeID: 1, ForgeRemoteID: "8", Hash: "target-hash"}
	require.NoError(t, env.store.CreateUser(target))
	// a fresh copy: a reset of a test before changes the secret
	fresh := func(user *model.User) *model.User {
		got, err := env.store.GetUser(user.ID)
		require.NoError(t, err)
		return got
	}

	for _, tc := range []struct {
		name, method, path, body string
		ok                       int
	}{
		{"make the personal token", http.MethodPost, "/api/user/token", "", http.StatusOK},
		{"reset the personal token", http.MethodDelete, "/api/user/token", "", http.StatusOK},
		{"make a bot token", http.MethodPost, "/api/v2/bot-tokens", `{"name":"bot","scopes":["read"]}`, http.StatusCreated},
		// the one just made
		{"renew a bot token", http.MethodPost, "/api/v2/bot-tokens/1/renew", `{}`, http.StatusCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := env.doBody(tc.method, tc.path, tc.body, personalAuth(t, fresh(env.owner)))
			assert.Equal(t, http.StatusForbidden, w.Code, "a personal token: %s", w.Body.String())
			w = env.doBody(tc.method, tc.path, tc.body, sessionAuth(t, fresh(env.owner)))
			assert.Equal(t, tc.ok, w.Code, "a session: %s", w.Body.String())
		})
	}

	t.Run("reset the tokens of a user", func(t *testing.T) {
		path := "/api/users/target/token"
		w := env.do(http.MethodDelete, path, personalAuth(t, fresh(admin)))
		assert.Equal(t, http.StatusForbidden, w.Code, "the personal token of an admin")
		w = env.do(http.MethodDelete, path, sessionAuth(t, fresh(env.owner)))
		assert.Equal(t, http.StatusForbidden, w.Code, "the session of a user who is not an admin")
		assert.Equal(t, "target-hash", fresh(target).Hash)
		w = env.do(http.MethodDelete, path, sessionAuth(t, fresh(admin)))
		assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		assert.NotEqual(t, "target-hash", fresh(target).Hash)
	})
}

// The hooks and the metrics carry a token of their own, under the root
// path of the server: a path outside it is strict.
func TestOwnTokenRoutesUnderTheRootPath(t *testing.T) {
	env := newBotRouterEnv(t)
	server.Config.Server.RootPath = "/ci"
	server.Config.Prometheus.AuthToken = "prom-secret"
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })
	refused := func() float64 { return userAuthFailures(t) }
	before := refused()

	w := env.do(http.MethodGet, "/ci/metrics", http.Header{"Authorization": {"Bearer prom-secret"}})
	assert.Equal(t, http.StatusOK, w.Code, "the metrics with their token")
	w = env.do(http.MethodGet, "/ci/metrics", http.Header{"Authorization": {"Bearer junk"}})
	assert.Equal(t, http.StatusForbidden, w.Code, "the metrics refuse another token themselves")
	w = env.do(http.MethodPost, "/ci/api/hook", http.Header{"Authorization": {"Bearer junk"}})
	assert.Equal(t, http.StatusBadRequest, w.Code, "the hook refuses a junk token itself")
	assert.InDelta(t, before, refused(), 0, "no user token is refused")

	w = env.do(http.MethodGet, "/metrics", http.Header{"Authorization": {"Bearer junk"}})
	assert.Equal(t, http.StatusUnauthorized, w.Code, "outside the root path")
	assert.Equal(t, "invalid token", strings.TrimSpace(w.Body.String()))
	w = env.do(http.MethodPost, "/api/hook", http.Header{"Authorization": {"Bearer junk"}})
	assert.Equal(t, http.StatusUnauthorized, w.Code, "outside the root path")
}

// doBody makes a request with a JSON body of the router.
func (env *botRouterEnv) doBody(method, path, body string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	maps.Copy(req.Header, header)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	env.engine.ServeHTTP(w, req)
	return w
}

// userAuthFailures is the count of the refused user tokens.
func userAuthFailures(t *testing.T) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != "woodpecker_auth_failures_total" {
			continue
		}
		for _, m := range family.GetMetric() {
			for _, label := range m.GetLabel() {
				if label.GetName() == "kind" && label.GetValue() == "user" {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	t.Fatal("no count of the refused user tokens")
	return 0
}
