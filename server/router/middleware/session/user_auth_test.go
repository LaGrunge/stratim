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

package session

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

type authEnv struct {
	store store.Store
	user  *model.User
	e     *gin.Engine
}

func newAuthEnv(t *testing.T) *authEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "alice", ForgeRemoteID: "1", Hash: "alice-hash"}
	require.NoError(t, s.CreateUser(user))

	e := gin.New()
	e.Use(func(c *gin.Context) { c.Set("store", s) })
	e.Use(SetUser())
	who := func(c *gin.Context) {
		if user := User(c); user != nil {
			c.String(http.StatusOK, "%s", user.Login)
			return
		}
		c.String(http.StatusOK, "guest")
	}
	e.GET("/api/repos/:repo_id", who)
	e.GET("/metrics", who)
	e.POST("/api/hook", who)
	e.POST("/api/user/token", MustSession(), who)
	return &authEnv{store: s, user: user, e: e}
}

func (env *authEnv) do(t *testing.T, method, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for key, values := range header {
		for _, v := range values {
			req.Header.Add(key, v)
		}
	}
	w := httptest.NewRecorder()
	env.e.ServeHTTP(w, req)
	return w
}

func signed(t *testing.T, typ token.Type, user *model.User, secret string) string {
	t.Helper()
	tok := token.New(typ)
	tok.Set("user-id", strconv.FormatInt(user.ID, 10))
	raw, err := tok.Sign(secret)
	require.NoError(t, err)
	return raw
}

func bearer(raw string) http.Header {
	return http.Header{"Authorization": {"Bearer " + raw}}
}

func TestSetUserAuthorization(t *testing.T) {
	env := newAuthEnv(t)
	valid := signed(t, token.UserToken, env.user, env.user.Hash)

	for _, tc := range []struct {
		name   string
		path   string
		method string
		header http.Header
		code   int
		body   string
	}{
		{"no header is a guest", "/api/repos/1", http.MethodGet, nil, http.StatusOK, "guest"},
		{"a valid token", "/api/repos/1", http.MethodGet, bearer(valid), http.StatusOK, "alice"},
		{"a junk token", "/api/repos/1", http.MethodGet, bearer("junk"), http.StatusUnauthorized, ""},
		{
			"a token of another secret", "/api/repos/1", http.MethodGet,
			bearer(signed(t, token.UserToken, env.user, "other")), http.StatusUnauthorized, "",
		},
		{"not a bearer", "/api/repos/1", http.MethodGet, http.Header{"Authorization": {"Basic YTpi"}}, http.StatusUnauthorized, ""},
		{"an empty header", "/api/repos/1", http.MethodGet, http.Header{"Authorization": {""}}, http.StatusUnauthorized, ""},
		{
			"an empty header and a valid one", "/api/repos/1", http.MethodGet,
			http.Header{"Authorization": {"", "Bearer " + valid}},
			http.StatusUnauthorized, "",
		},
		{
			"two valid headers", "/api/repos/1", http.MethodGet,
			http.Header{"Authorization": {"Bearer " + valid, "Bearer " + valid}},
			http.StatusUnauthorized, "",
		},
		{"the metrics compare their own token", "/metrics", http.MethodGet, bearer("prometheus"), http.StatusOK, "guest"},
		{"a hook carries its own token", "/api/hook", http.MethodPost, bearer("junk"), http.StatusOK, "guest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := env.do(t, tc.method, tc.path, tc.header)
			assert.Equal(t, tc.code, w.Code, w.Body.String())
			if tc.body != "" {
				assert.Equal(t, tc.body, w.Body.String())
			}
		})
	}
}

// A user with no secret has no token: one signed with nothing is refused.
func TestSetUserEmptyHash(t *testing.T) {
	env := newAuthEnv(t)
	nohash := &model.User{Login: "nohash", ForgeRemoteID: "2"}
	require.NoError(t, env.store.CreateUser(nohash))
	nohash.Hash = ""
	require.NoError(t, env.store.UpdateUser(nohash))
	stored, err := env.store.GetUser(nohash.ID)
	require.NoError(t, err)
	require.Empty(t, stored.Hash)

	// signed with the empty secret of the user
	raw := signed(t, token.UserToken, nohash, "")
	w := env.do(t, http.MethodGet, "/api/repos/1", bearer(raw))
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	w = env.do(t, http.MethodGet, "/api/repos/1", http.Header{"Cookie": {"user_sess=" + signed(t, token.SessToken, nohash, "")}})
	assert.Equal(t, "guest", w.Body.String(), "a session of no secret is a guest")
}

// A refused user token is counted, a refused bot token too.
func TestSetUserCountsFailures(t *testing.T) {
	env := newAuthEnv(t)
	users, bots := testutil.ToFloat64(authFailures.WithLabelValues(authKindUser)), testutil.ToFloat64(authFailures.WithLabelValues(authKindBot))

	env.do(t, http.MethodGet, "/api/repos/1", bearer("junk"))
	env.do(t, http.MethodGet, "/api/repos/1", bearer("stb_junk"))
	env.do(t, http.MethodGet, "/api/repos/1", bearer(signed(t, token.UserToken, env.user, env.user.Hash)))

	assert.InDelta(t, users+1, testutil.ToFloat64(authFailures.WithLabelValues(authKindUser)), 0)
	assert.InDelta(t, bots+1, testutil.ToFloat64(authFailures.WithLabelValues(authKindBot)), 0)
}

// The personal token is made in a web browser only: not with a personal
// token, nor with a bot token.
func TestMustSession(t *testing.T) {
	env := newAuthEnv(t)

	w := env.do(t, http.MethodPost, "/api/user/token", nil)
	assert.Equal(t, http.StatusUnauthorized, w.Code, "a guest")

	w = env.do(t, http.MethodPost, "/api/user/token", bearer(signed(t, token.UserToken, env.user, env.user.Hash)))
	assert.Equal(t, http.StatusForbidden, w.Code, "a personal token")

	secret, hash, shown := model.NewBotTokenSecret()
	bot := &model.BotToken{
		OwnerID: env.user.ID, Name: "bot", Hash: hash, Prefix: shown, Scopes: []model.BotScope{model.BotScopeRead},
		Created: 1, Expires: 1 << 40,
	}
	require.NoError(t, env.store.BotTokenCreate(bot, 100, 1))
	w = env.do(t, http.MethodPost, "/api/user/token", bearer(secret))
	assert.Equal(t, http.StatusForbidden, w.Code, "a bot token")

	sess := signed(t, token.SessToken, env.user, env.user.Hash)
	csrf, err := CsrfToken(env.user)
	require.NoError(t, err)
	w = env.do(t, http.MethodPost, "/api/user/token", http.Header{"Cookie": {"user_sess=" + sess}, "X-Csrf-Token": {csrf}})
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "alice", w.Body.String())
}
