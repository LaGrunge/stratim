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
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

type authEnv struct {
	store store.Store
	user  *model.User
	e     *gin.Engine
}

func newAuthEnv(t *testing.T) *authEnv {
	t.Helper()
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "alice", ForgeRemoteID: "1", Hash: "alice-hash"}
	require.NoError(t, s.CreateUser(user))
	return newAuthEnvWith(s, user)
}

func newAuthEnvWith(s store.Store, user *model.User) *authEnv {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(func(c *gin.Context) { c.Set("store", s) })
	own := NewOwnTokenRoutes()
	e.Use(SetUser(own))
	who := func(c *gin.Context) {
		if user := User(c); user != nil {
			c.String(http.StatusOK, "%s", user.Login)
			return
		}
		c.String(http.StatusOK, "guest")
	}
	e.GET("/api/repos/:repo_id", who)
	root := e.Group("")
	own.Handle(root, http.MethodGet, "/metrics", who)
	own.Handle(root, http.MethodPost, "/api/hook", who)
	e.GET("/api/other/metrics", who)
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
		{"basic is no credential", "/api/repos/1", http.MethodGet, http.Header{"Authorization": {"Basic YTpi"}}, http.StatusOK, "guest"},
		{"basic in any case", "/api/repos/1", http.MethodGet, http.Header{"Authorization": {"bAsIc YTpi"}}, http.StatusOK, "guest"},
		{"not a bearer", "/api/repos/1", http.MethodGet, http.Header{"Authorization": {"Token " + valid}}, http.StatusUnauthorized, ""},
		{"a lower case bearer", "/api/repos/1", http.MethodGet, http.Header{"Authorization": {"bearer " + valid}}, http.StatusUnauthorized, ""},
		{
			"basic and a valid token", "/api/repos/1", http.MethodGet,
			http.Header{"Authorization": {"Basic YTpi", "Bearer " + valid}},
			http.StatusUnauthorized, "",
		},
		{
			"two basic headers", "/api/repos/1", http.MethodGet,
			http.Header{"Authorization": {"Basic YTpi", "Basic YTpi"}},
			http.StatusUnauthorized, "",
		},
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
		{"a route of the same name is strict", "/api/other/metrics", http.MethodGet, bearer("prometheus"), http.StatusUnauthorized, ""},
		{"an unknown route is strict", "/nowhere", http.MethodGet, bearer("junk"), http.StatusUnauthorized, ""},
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
	require.NoError(t, env.store.BotTokenCreate(bot, env.user.Hash, 100, 1))
	w = env.do(t, http.MethodPost, "/api/user/token", bearer(secret))
	assert.Equal(t, http.StatusForbidden, w.Code, "a bot token")

	sess := signed(t, token.SessToken, env.user, env.user.Hash)
	csrf, err := CsrfToken(env.user)
	require.NoError(t, err)
	w = env.do(t, http.MethodPost, "/api/user/token", http.Header{"Cookie": {"user_sess=" + sess}, "X-Csrf-Token": {csrf}})
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "alice", w.Body.String())
}

// The bot token is the one credential of a request: never with an
// Authorization header too, whatever is in it, and the count of the
// Authorization headers comes before it.
func TestSetUserBotTokenAlone(t *testing.T) {
	env := newAuthEnv(t)
	secret, hash, shown := model.NewBotTokenSecret()
	bot := &model.BotToken{
		OwnerID: env.user.ID, Name: "bot", Hash: hash, Prefix: shown, Scopes: []model.BotScope{model.BotScopeRead},
		Created: 1, Expires: 1 << 40,
	}
	require.NoError(t, env.store.BotTokenCreate(bot, env.user.Hash, 100, 1))
	valid := signed(t, token.UserToken, env.user, env.user.Hash)

	for _, tc := range []struct {
		name   string
		header http.Header
		code   int
	}{
		{"a bot token in its header", http.Header{bottoken.Header: {secret}}, http.StatusOK},
		{"a bot token as a bearer", bearer(secret), http.StatusOK},
		{"a bot token and a personal token", http.Header{bottoken.Header: {secret}, "Authorization": {"Bearer " + valid}}, http.StatusUnauthorized},
		{"a bot token and basic", http.Header{bottoken.Header: {secret}, "Authorization": {"Basic YTpi"}}, http.StatusUnauthorized},
		{"an empty bot token header and a bot bearer", http.Header{bottoken.Header: {""}, "Authorization": {"Bearer " + secret}}, http.StatusUnauthorized},
		{"a bot token and an empty header", http.Header{bottoken.Header: {secret}, "Authorization": {""}}, http.StatusUnauthorized},
		{"a bot bearer before a personal token", http.Header{"Authorization": {"Bearer " + secret, "Bearer " + valid}}, http.StatusUnauthorized},
		{"a bot bearer after an empty header", http.Header{"Authorization": {"", "Bearer " + secret}}, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := env.do(t, http.MethodGet, "/api/repos/1", tc.header)
			assert.Equal(t, tc.code, w.Code, w.Body.String())
			if tc.code == http.StatusOK {
				assert.Equal(t, "alice", w.Body.String())
			}
		})
	}
}

// A proxy in front that asks for HTTP basic credentials forwards them: the
// session of the web browser still authenticates its user.
func TestSetUserSessionBehindBasic(t *testing.T) {
	env := newAuthEnv(t)
	sess := signed(t, token.SessToken, env.user, env.user.Hash)
	csrf, err := CsrfToken(env.user)
	require.NoError(t, err)
	basic := "Basic YTpi"

	w := env.do(t, http.MethodGet, "/api/repos/1", http.Header{"Cookie": {"user_sess=" + sess}, "Authorization": {basic}})
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "alice", w.Body.String())

	w = env.do(t, http.MethodPost, "/api/user/token", http.Header{"Cookie": {"user_sess=" + sess}, "X-Csrf-Token": {csrf}, "Authorization": {basic}})
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "alice", w.Body.String(), "the session is a session behind basic too")

	w = env.do(t, http.MethodGet, "/api/repos/1", http.Header{"Authorization": {basic}})
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "guest", w.Body.String())
}

// A store that fails is not a token that does not authenticate: 500, not
// counted as a refused token; a user that is not there is a 401.
func TestSetUserStoreError(t *testing.T) {
	user := &model.User{ID: 7, Login: "alice", Hash: "alice-hash"}
	s := store_mocks.NewMockStore(t)
	s.On("GetUser", int64(7)).Return(nil, errors.New("database is down"))
	s.On("GetUser", int64(8)).Return(nil, types.ErrRecordNotExist)
	env := newAuthEnvWith(s, user)
	failures := testutil.ToFloat64(authFailures.WithLabelValues(authKindUser))

	w := env.do(t, http.MethodGet, "/api/repos/1", bearer(signed(t, token.UserToken, user, user.Hash)))
	assert.Equal(t, http.StatusInternalServerError, w.Code, "a personal token")
	w = env.do(t, http.MethodGet, "/api/repos/1", http.Header{"Cookie": {"user_sess=" + signed(t, token.SessToken, user, user.Hash)}})
	assert.Equal(t, http.StatusInternalServerError, w.Code, "a session")
	assert.InDelta(t, failures, testutil.ToFloat64(authFailures.WithLabelValues(authKindUser)), 0, "not counted")

	gone := &model.User{ID: 8, Hash: "gone"}
	w = env.do(t, http.MethodGet, "/api/repos/1", bearer(signed(t, token.UserToken, gone, gone.Hash)))
	assert.Equal(t, http.StatusUnauthorized, w.Code, "a user that is not there")
	assert.InDelta(t, failures+1, testutil.ToFloat64(authFailures.WithLabelValues(authKindUser)), 0)
}
