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

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

// userAuth is the header of a request made with the personal token of the
// user.
func userAuth(t *testing.T, user *model.User) http.Header {
	t.Helper()
	tok := token.New(token.UserToken)
	tok.Set("user-id", strconv.FormatInt(user.ID, 10))
	signed, err := tok.Sign(user.Hash)
	require.NoError(t, err)
	return http.Header{"Authorization": {"Bearer " + signed}}
}

// browserAuth is the header of a request made by the web browser of the
// user: its session cookie and its csrf token.
func browserAuth(t *testing.T, user *model.User) http.Header {
	t.Helper()
	csrf, err := session.CsrfToken(user)
	require.NoError(t, err)
	return sessionAuth(t, user, csrf)
}

func botAuth(secret string) http.Header {
	return http.Header{bottoken.Header: {secret}}
}

// call makes a request of the test server and gives its status and body.
func (env *eventsV2Env) call(t *testing.T, method, path string, header http.Header, body any) (int, []byte) {
	t.Helper()
	status, out, _ := env.callHeader(t, method, path, header, body)
	return status, out
}

// callHeader is call with the headers of the answer.
func (env *eventsV2Env) callHeader(t *testing.T, method, path string, header http.Header, body any) (int, []byte, http.Header) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, env.srv.URL+path, reader)
	require.NoError(t, err)
	maps.Copy(req.Header, header)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, out, resp.Header
}

// createBot creates a bot token of the user through the API.
func (env *eventsV2Env) createBot(t *testing.T, req BotTokenRequest) BotTokenCreated {
	t.Helper()
	status, body := env.call(t, http.MethodPost, "/api/v2/bot-tokens", browserAuth(t, env.user), req)
	require.Equal(t, http.StatusCreated, status, string(body))
	var created BotTokenCreated
	require.NoError(t, json.Unmarshal(body, &created))
	return created
}

func TestBotTokenManagement(t *testing.T) {
	env := newEventsV2Env(t)
	me := userAuth(t, env.user)

	created := env.createBot(t, BotTokenRequest{Name: "watcher", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.mine.ID}})
	assert.True(t, model.IsBotToken(created.Token))
	assert.Equal(t, created.Token[:12], created.Prefix)
	assert.Equal(t, string(model.BotTokenActive), created.Status)
	assert.Equal(t, env.user.ID, created.OwnerID)
	expires, err := time.Parse(time.RFC3339, created.ExpiresAt)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(30*24*time.Hour), expires, 5*time.Second, "30 days by default")

	status, body := env.call(t, http.MethodGet, "/api/v2/bot-tokens", me, nil)
	require.Equal(t, http.StatusOK, status)
	assert.NotContains(t, string(body), created.Token, "the secret is told once")
	assert.NotContains(t, string(body), model.HashBotToken(created.Token), "the hash is never told")
	var page BotTokenPage
	require.NoError(t, json.Unmarshal(body, &page))
	listed := page.Items
	require.Len(t, listed, 1)
	assert.Empty(t, page.NextCursor, "the one page")
	assert.Equal(t, "watcher", listed[0].Name)
	assert.Equal(t, []int64{env.mine.ID}, listed[0].RepoIDs)
	assert.Empty(t, listed[0].LastUsedAt, "never used")

	t.Run("refused", func(t *testing.T) {
		admin, err := env.store.GetUser(env.user.ID)
		require.NoError(t, err)
		for _, tt := range []struct {
			name string
			req  BotTokenRequest
			want string
		}{
			{"no name", BotTokenRequest{Scopes: []model.BotScope{model.BotScopeRead}}, "name"},
			{"annotate is reserved", BotTokenRequest{Name: "a", Scopes: []model.BotScope{model.BotScopeAnnotate}}, "cannot be granted"},
			{"a lifetime too long", BotTokenRequest{Name: "a", Scopes: []model.BotScope{model.BotScopeRead}, ExpiresInDays: 366}, "expires_in_days"},
			{"a repo the owner may not read", BotTokenRequest{Name: "a", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.theirs.ID}}, "no repo"},
			{"a repo that does not exist", BotTokenRequest{Name: "a", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{9999}}, "no repo"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				status, body := env.call(t, http.MethodPost, "/api/v2/bot-tokens", browserAuth(t, admin), tt.req)
				assert.Equal(t, http.StatusBadRequest, status)
				assert.Contains(t, string(body), tt.want)
			})
		}
		t.Run("an admin's without repos", func(t *testing.T) {
			env.setAdmin(t, true)
			defer env.setAdmin(t, false)
			status, body := env.call(t, http.MethodPost, "/api/v2/bot-tokens", browserAuth(t, env.user),
				BotTokenRequest{Name: "a", Scopes: []model.BotScope{model.BotScopeRead}})
			assert.Equal(t, http.StatusBadRequest, status)
			assert.Contains(t, string(body), "has to name its repos")
		})
		t.Run("by a bot token", func(t *testing.T) {
			bot := botAuth(created.Token)
			status, _ := env.call(t, http.MethodGet, "/api/v2/bot-tokens", bot, nil)
			assert.Equal(t, http.StatusForbidden, status)
			status, _ = env.call(t, http.MethodPost, "/api/v2/bot-tokens", bot, BotTokenRequest{Name: "b", Scopes: []model.BotScope{model.BotScopeRead}})
			assert.Equal(t, http.StatusForbidden, status)
			status, _ = env.call(t, http.MethodDelete, fmt.Sprintf("/api/v2/bot-tokens/%d", created.ID), bot, nil)
			assert.Equal(t, http.StatusForbidden, status)
		})
		t.Run("by a personal token", func(t *testing.T) {
			status, _ := env.call(t, http.MethodPost, "/api/v2/bot-tokens", me, BotTokenRequest{Name: "p", Scopes: []model.BotScope{model.BotScopeRead}})
			assert.Equal(t, http.StatusForbidden, status, "a bot token is made in a web browser only")
		})
		t.Run("all tokens to a user", func(t *testing.T) {
			status, _ := env.call(t, http.MethodGet, "/api/v2/bot-tokens?all=true", me, nil)
			assert.Equal(t, http.StatusForbidden, status)
		})
	})

	t.Run("at most 20 active", func(t *testing.T) {
		other, err := env.store.GetUserByLogin(0, "other")
		require.NoError(t, err)
		for i := range botTokensPerUser {
			status, body := env.call(t, http.MethodPost, "/api/v2/bot-tokens", browserAuth(t, other),
				BotTokenRequest{Name: fmt.Sprint("t", i), Scopes: []model.BotScope{model.BotScopeRead}})
			require.Equal(t, http.StatusCreated, status, string(body))
		}
		status, _ := env.call(t, http.MethodPost, "/api/v2/bot-tokens", browserAuth(t, other),
			BotTokenRequest{Name: "one more", Scopes: []model.BotScope{model.BotScopeRead}})
		assert.Equal(t, http.StatusConflict, status)
	})

	t.Run("whoami", func(t *testing.T) {
		status, body := env.call(t, http.MethodGet, "/api/v2/whoami", botAuth(created.Token), nil)
		require.Equal(t, http.StatusOK, status)
		var who Whoami
		require.NoError(t, json.Unmarshal(body, &who))
		assert.Equal(t, "me", who.User.Login)
		assert.Equal(t, "https://avatars.example.test/me", who.User.AvatarURL)
		require.NotNil(t, who.Bot)
		assert.Equal(t, created.ID, who.Bot.ID)
		assert.Equal(t, []string{string(model.BotScopeRead)}, who.Token.Scopes)
		assert.NotContains(t, string(body), created.Token)
		assert.NotContains(t, string(body), `"csrf"`, "a bot token has no session")

		status, body = env.call(t, http.MethodGet, "/api/v2/whoami", me, nil)
		require.Equal(t, http.StatusOK, status)
		who = Whoami{}
		require.NoError(t, json.Unmarshal(body, &who))
		assert.Nil(t, who.Bot)
		assert.NotContains(t, string(body), `"csrf"`, "a user token has no session")
	})

	t.Run("calls", func(t *testing.T) {
		status, body := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/bot-tokens/%d/calls?limit=1", created.ID), me, nil)
		require.Equal(t, http.StatusOK, status)
		var page BotTokenCallPage
		require.NoError(t, json.Unmarshal(body, &page))
		calls := page.Items
		require.Len(t, calls, 1)
		assert.Equal(t, "/api/v2/whoami", calls[0].Route)
		assert.Equal(t, http.StatusOK, calls[0].HTTPStatus)
		require.NotEmpty(t, page.NextCursor, "more calls")
		status, body = env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/bot-tokens/%d/calls?limit=1&cursor=%s", created.ID, page.NextCursor), me, nil)
		require.Equal(t, http.StatusOK, status)
		var next BotTokenCallPage
		require.NoError(t, json.Unmarshal(body, &next))
		require.Len(t, next.Items, 1)
		assert.Less(t, next.Items[0].ID, calls[0].ID, "the page after")
		status, _ = env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/bot-tokens/%d/calls?cursor=x", created.ID), me, nil)
		assert.Equal(t, http.StatusBadRequest, status)

		status, _ = env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/bot-tokens/%d/calls?limit=0", created.ID), me, nil)
		assert.Equal(t, http.StatusBadRequest, status)
		other, err := env.store.GetUserByLogin(0, "other")
		require.NoError(t, err)
		status, _ = env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/bot-tokens/%d/calls", created.ID), userAuth(t, other), nil)
		assert.Equal(t, http.StatusNotFound, status, "only the owner sees the calls")
	})

	t.Run("revoke", func(t *testing.T) {
		other, err := env.store.GetUserByLogin(0, "other")
		require.NoError(t, err)
		path := fmt.Sprintf("/api/v2/bot-tokens/%d", created.ID)
		status, _ := env.call(t, http.MethodDelete, path, userAuth(t, other), nil)
		assert.Equal(t, http.StatusNotFound, status, "only the owner revokes")
		status, _ = env.call(t, http.MethodGet, "/api/v2/whoami", botAuth(created.Token), nil)
		assert.Equal(t, http.StatusOK, status, "still active")

		status, _ = env.call(t, http.MethodDelete, path, me, nil)
		assert.Equal(t, http.StatusNoContent, status)
		status, _ = env.call(t, http.MethodDelete, path, me, nil)
		assert.Equal(t, http.StatusNoContent, status, "revoking again changes nothing")

		status, body := env.call(t, http.MethodGet, "/api/v2/whoami", botAuth(created.Token), nil)
		assert.Equal(t, http.StatusUnauthorized, status)
		assert.JSONEq(t, `{"error":{"code":"unauthorized","message":"invalid bot token","retryable":false}}`, string(body))

		status, body = env.call(t, http.MethodGet, "/api/v2/bot-tokens", me, nil)
		require.Equal(t, http.StatusOK, status)
		var page BotTokenPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Items, 1)
		assert.Equal(t, string(model.BotTokenRevoked), page.Items[0].Status, "a revoked token stays listed")
		assert.NotEmpty(t, page.Items[0].RevokedAt)
	})
}

func TestBotTokenRenew(t *testing.T) {
	env := newEventsV2Env(t)
	renew := func(id int64, header http.Header, days int) (int, []byte) {
		t.Helper()
		return env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/bot-tokens/%d/renew", id), header, BotTokenRenewRequest{ExpiresInDays: days})
	}
	works := func(secret string) int {
		t.Helper()
		status, _ := env.call(t, http.MethodGet, "/api/v2/whoami", botAuth(secret), nil)
		return status
	}
	old := env.createBot(t, BotTokenRequest{
		Name: "agent", Scopes: []model.BotScope{model.BotScopeRead, model.BotScopeSettings}, RepoIDs: []int64{env.mine.ID}, ExpiresInDays: 7,
	})
	me := browserAuth(t, env.user)

	for _, days := range []int{-1, 366} {
		status, body := renew(old.ID, me, days)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Contains(t, string(body), "expires_in_days")
	}
	status, _ := renew(old.ID, userAuth(t, env.user), 0)
	assert.Equal(t, http.StatusForbidden, status, "in a web browser only")
	status, _ = renew(old.ID, botAuth(old.Token), 0)
	assert.Equal(t, http.StatusForbidden, status, "a bot token does not renew itself")
	status, _ = renew(old.ID+100, me, 0)
	assert.Equal(t, http.StatusNotFound, status)

	other, err := env.store.GetUserByLogin(0, "other")
	require.NoError(t, err)
	status, _ = renew(old.ID, browserAuth(t, other), 0)
	assert.Equal(t, http.StatusNotFound, status)
	other.Admin = true
	require.NoError(t, env.store.UpdateUser(other))
	status, _ = renew(old.ID, browserAuth(t, other), 0)
	assert.Equal(t, http.StatusNotFound, status, "nor does an admin get one that acts as another")

	status, body := renew(old.ID, me, 90)
	require.Equal(t, http.StatusCreated, status, string(body))
	var fresh BotTokenCreated
	require.NoError(t, json.Unmarshal(body, &fresh))
	assert.NotEqual(t, old.Token, fresh.Token)
	assert.Equal(t, old.Name, fresh.Name)
	assert.Equal(t, old.Scopes, fresh.Scopes)
	assert.Equal(t, old.RepoIDs, fresh.RepoIDs)
	ends := func(at string) time.Time {
		end, err := time.Parse(time.RFC3339, at)
		require.NoError(t, err)
		return end
	}
	assert.WithinDuration(t, time.Now().Add(90*24*time.Hour), ends(fresh.ExpiresAt), 5*time.Second)
	assert.Equal(t, http.StatusOK, works(old.Token), "the old one lives on")
	assert.Equal(t, http.StatusOK, works(fresh.Token))

	status, body = env.call(t, http.MethodGet, "/api/v2/bot-tokens", me, nil)
	require.Equal(t, http.StatusOK, status)
	assert.NotContains(t, string(body), fresh.Token)
	var page BotTokenPage
	require.NoError(t, json.Unmarshal(body, &page))
	require.Len(t, page.Items, 2)
	assert.Equal(t, fresh.ID, page.Items[1].RenewedBy)
	assert.WithinDuration(t, time.Now().Add(24*time.Hour), ends(page.Items[1].ExpiresAt), 5*time.Second)

	status, _ = renew(old.ID, me, 0)
	assert.Equal(t, http.StatusConflict, status, "once")
	_, err = env.store.BotTokenRevoke(fresh.ID, time.Now().Unix())
	require.NoError(t, err)
	status, _ = renew(fresh.ID, me, 0)
	assert.Equal(t, http.StatusConflict, status, "one that was revoked is not renewed")
	assert.Equal(t, http.StatusOK, works(old.Token))

	all := env.createBot(t, BotTokenRequest{Name: "all", Scopes: []model.BotScope{model.BotScopeRead}})
	env.setAdmin(t, true)
	defer env.setAdmin(t, false)
	status, body = renew(all.ID, me, 0)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "has to name its repos")
}

// TestBotTokenRenewLimit: a renewed token takes no place among those a user
// may have, and one that expired gets one only if there is room.
func TestBotTokenRenewLimit(t *testing.T) {
	env := newEventsV2Env(t)
	me := browserAuth(t, env.user)
	req := BotTokenRequest{Name: "agent", Scopes: []model.BotScope{model.BotScopeRead}}
	renew := func(id int64) (int, string) {
		status, body := env.call(t, http.MethodPost, fmt.Sprintf("/api/v2/bot-tokens/%d/renew", id), me, BotTokenRenewRequest{})
		return status, string(body)
	}
	now := time.Now()
	_, hash, shown := model.NewBotTokenSecret()
	expired := &model.BotToken{
		OwnerID: env.user.ID, Name: "expired", Hash: hash, Prefix: shown, Scopes: req.Scopes,
		Created: now.Add(-time.Hour).Unix(), Expires: now.Add(-time.Minute).Unix(),
	}
	require.NoError(t, env.store.BotTokenCreate(expired, env.user.Hash, botTokensPerUser, now.Unix()))

	first := env.createBot(t, req)
	status, body := renew(first.ID)
	require.Equal(t, http.StatusCreated, status, body)
	// with the new one as many as there may be: the old one does not count
	var last BotTokenCreated
	for range botTokensPerUser - 1 {
		last = env.createBot(t, req)
	}
	status, _ = env.call(t, http.MethodPost, "/api/v2/bot-tokens", me, req)
	assert.Equal(t, http.StatusConflict, status)

	status, body = renew(expired.ID)
	assert.Equal(t, http.StatusConflict, status, "one that expired is one more")
	assert.Contains(t, body, "at most 20 active bot tokens")
	status, body = renew(last.ID)
	assert.Equal(t, http.StatusCreated, status, "one that is active keeps its place: %s", body)

	_, err := env.store.BotTokenRevoke(first.ID+1, now.Unix())
	require.NoError(t, err)
	status, body = renew(expired.ID)
	assert.Equal(t, http.StatusCreated, status, body)
}

func TestEventsV2BotToken(t *testing.T) {
	env := newEventsV2Env(t)
	for _, repo := range []*model.Repo{env.mine, env.theirs, env.open} {
		env.fail(repo, env.pipeline(t, repo, 1))
	}

	t.Run("never more than its owner", func(t *testing.T) {
		bot := env.createBot(t, BotTokenRequest{Name: "all", Scopes: []model.BotScope{model.BotScopeRead}})
		c := env.connect(t, "since=oldest&min_severity=error", botAuth(bot.Token))
		require.Equal(t, "hello", c.next(t).event)
		assert.Equal(t, []int64{env.mine.ID, env.mine.ID, env.mine.ID, env.open.ID, env.open.ID, env.open.ID}, repoIDs(c.quiet(t)))
	})
	t.Run("only its repos", func(t *testing.T) {
		bot := env.createBot(t, BotTokenRequest{Name: "open", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.open.ID}})
		c := env.connect(t, "since=oldest&min_severity=error", botAuth(bot.Token))
		require.Equal(t, "hello", c.next(t).event)
		assert.Equal(t, []int64{env.open.ID, env.open.ID, env.open.ID}, repoIDs(c.quiet(t)))

		resp := env.get(t, fmt.Sprintf("repo=%d", env.mine.ID), botAuth(bot.Token))
		defer resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a repo it is restricted away from")
	})
	t.Run("not the read scope", func(t *testing.T) {
		bot := env.createBot(t, BotTokenRequest{Name: "restart", Scopes: []model.BotScope{model.BotScopeRestart}})
		resp := env.get(t, "", botAuth(bot.Token))
		defer resp.Body.Close()
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
	t.Run("the hello of an admin's", func(t *testing.T) {
		bot := env.createBot(t, BotTokenRequest{Name: "admin", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.mine.ID}})
		env.setAdmin(t, true)
		defer env.setAdmin(t, false)
		c := env.connect(t, "", botAuth(bot.Token))
		hello := c.next(t)
		require.Equal(t, "hello", hello.event)
		var data events.Hello
		require.NoError(t, json.Unmarshal([]byte(hello.data), &data))
		assert.Equal(t, env.hub.Head(), data.Head, "the ids are told to all")
	})
}

func TestEventsV2EndsWhenTheBotTokenIsRevoked(t *testing.T) {
	env := newEventsV2Env(t)
	view.AccessTTL = 100 * time.Millisecond
	bot := env.createBot(t, BotTokenRequest{Name: "watcher", Scopes: []model.BotScope{model.BotScopeRead}})
	c := env.connect(t, "", botAuth(bot.Token))
	require.Equal(t, "hello", c.next(t).event)

	env.fail(env.mine, env.pipeline(t, env.mine, 1))
	assert.Equal(t, "pipeline.started", c.next(t).event, "the stream goes on")

	_, err := env.store.BotTokenRevoke(bot.ID, time.Now().Unix())
	require.NoError(t, err)
	var f sseFrame
	for f = c.next(t); f.event != "end"; f = c.next(t) {
	}
	assert.Contains(t, f.data, `"code":"unauthorized"`)
	_, open := <-c.frames
	assert.False(t, open, "the stream ends")
}

// A reset of the owner's secret revokes their bot tokens, which ends a
// stream of one.
func TestEventsV2EndsWhenTheOwnerResetsTheSecret(t *testing.T) {
	env := newEventsV2Env(t)
	view.AccessTTL = 100 * time.Millisecond
	bot := env.createBot(t, BotTokenRequest{Name: "watcher", Scopes: []model.BotScope{model.BotScopeRead}})
	c := env.connect(t, "", botAuth(bot.Token))
	require.Equal(t, "hello", c.next(t).event)

	_, err := env.store.UserResetSecret(env.user.ID, time.Now().Unix())
	require.NoError(t, err)
	var f sseFrame
	for f = c.next(t); f.event != "end"; f = c.next(t) {
	}
	assert.Contains(t, f.data, `"code":"unauthorized"`)
}

func TestWaitV2BotToken(t *testing.T) {
	env := newEventsV2Env(t)
	bot := env.createBot(t, BotTokenRequest{Name: "open", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.open.ID}})
	open, mine := env.pipeline(t, env.open, 1), env.pipeline(t, env.mine, 1)

	status, body := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/wait?timeout_s=1", open.ID), botAuth(bot.Token), nil)
	assert.Equal(t, http.StatusOK, status, "waited for the pipeline: %s", body)
	assert.Contains(t, string(body), `"reason":"timeout"`)
	status, _ = env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/wait?timeout_s=1", mine.ID), botAuth(bot.Token), nil)
	assert.Equal(t, http.StatusNotFound, status, "a repo it is restricted away from")

	calls, err := env.store.BotTokenCallList(bot.ID, model.BotTokenCallCursor{}, 2)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	assert.Equal(t, http.StatusNotFound, calls[0].Status)
	assert.Zero(t, calls[0].PipelineID, "what a refused call was about is not recorded")
	assert.Zero(t, calls[0].RepoID)
	assert.Equal(t, env.open.ID, calls[1].RepoID)
	assert.Equal(t, open.ID, calls[1].PipelineID)
}

func TestRestartV2Refused(t *testing.T) {
	env := newEventsV2Env(t)
	restarter := env.createBot(t, BotTokenRequest{Name: "restarter", Scopes: []model.BotScope{model.BotScopeRestart}})
	restricted := env.createBot(t, BotTokenRequest{Name: "open", Scopes: []model.BotScope{model.BotScopeRestart}, RepoIDs: []int64{env.open.ID}})
	reader := env.createBot(t, BotTokenRequest{Name: "reader", Scopes: []model.BotScope{model.BotScopeRead}})
	mine, theirs := env.pipeline(t, env.mine, 1), env.pipeline(t, env.theirs, 1)
	path := func(p *model.Pipeline) string { return fmt.Sprintf("/api/v2/pipelines/%d/restart", p.ID) }

	for _, tt := range []struct {
		name   string
		header http.Header
		path   string
		body   any
		status int
		want   string
	}{
		{"without the restart scope", botAuth(reader.Token), path(mine), nil, http.StatusForbidden, `"code":"missing_scope","message":"missing scope: restart","scope":"restart"`},
		{"an owner who may only pull", botAuth(restarter.Token), path(mine), nil, http.StatusForbidden, `"code":"forbidden"`},
		{"an owner who may not pull", botAuth(restarter.Token), path(theirs), nil, http.StatusNotFound, "not found"},
		{"a repo it is restricted away from", botAuth(restricted.Token), path(mine), nil, http.StatusNotFound, "not found"},
		{"no such pipeline", botAuth(restarter.Token), "/api/v2/pipelines/9999/restart", nil, http.StatusNotFound, ""},
		{"a long reason", botAuth(restarter.Token), path(mine), RestartRequest{Reason: strings.Repeat("x", 201)}, http.StatusBadRequest, `"param":"reason"`},
		{"a user who may only pull", userAuth(t, env.user), path(mine), RestartRequest{FailedOnly: true}, http.StatusForbidden, "push access"},
		{"steps of a whole restart", botAuth(restarter.Token), path(mine), RestartRequest{Run: []string{"a"}}, http.StatusBadRequest, `"param":"run"`},
		{"a whole restart from the start", botAuth(restarter.Token), path(mine), RestartRequest{FromStart: true}, http.StatusBadRequest, `"param":"from_start"`},
		{"the plan of a whole restart", botAuth(restarter.Token), path(mine), RestartRequest{PlanKey: "k"}, http.StatusBadRequest, `"param":"plan_key"`},
		{"steps from the start", botAuth(restarter.Token), path(mine), RestartRequest{FailedOnly: true, FromStart: true, Run: []string{"a"}}, http.StatusBadRequest, `"param":"run"`},
		{"too many steps", botAuth(restarter.Token), path(mine), RestartRequest{FailedOnly: true, Run: make([]string, maxStepWishes+1)}, http.StatusBadRequest, "at most 100 steps"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			status, body := env.call(t, http.MethodPost, tt.path, tt.header, tt.body)
			assert.Equal(t, tt.status, status)
			assert.Contains(t, string(body), tt.want)
		})
	}

	status, _ := env.call(t, http.MethodPost, path(mine), botAuth(restarter.Token), RestartRequest{Reason: "flaky"})
	require.Equal(t, http.StatusForbidden, status)
	calls, err := env.store.BotTokenCallList(restarter.ID, model.BotTokenCallCursor{}, 1)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, "flaky", calls[0].Reason)
	assert.Zero(t, calls[0].RepoID, "what a refused call was about is not recorded")
	assert.Zero(t, calls[0].PipelineID)

	// nor the repo of a pipeline of a repo the owner may not read
	status, _ = env.call(t, http.MethodPost, path(theirs), botAuth(restarter.Token), nil)
	require.Equal(t, http.StatusNotFound, status)
	calls, err = env.store.BotTokenCallList(restarter.ID, model.BotTokenCallCursor{}, 1)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Zero(t, calls[0].RepoID)
	assert.Zero(t, calls[0].PipelineID)
}

// The plan of a restart is for whom may read the repo.
func TestRestartPlanV2Refused(t *testing.T) {
	env := newEventsV2Env(t)
	restarter := env.createBot(t, BotTokenRequest{Name: "restarter", Scopes: []model.BotScope{model.BotScopeRestart}})
	reader := env.createBot(t, BotTokenRequest{Name: "reader", Scopes: []model.BotScope{model.BotScopeRead}})
	mine, theirs := env.pipeline(t, env.mine, 1), env.pipeline(t, env.theirs, 1)
	path := func(p *model.Pipeline) string { return fmt.Sprintf("/api/v2/pipelines/%d/restart-plan", p.ID) }

	for _, tt := range []struct {
		name   string
		header http.Header
		path   string
		status int
		want   string
	}{
		{"a reading bot whose owner may not pull", botAuth(reader.Token), path(theirs), http.StatusNotFound, "not found"},
		{"an owner who may not pull", botAuth(restarter.Token), path(theirs), http.StatusNotFound, "not found"},
		{"a user who may not pull", userAuth(t, env.user), path(theirs), http.StatusNotFound, "not found"},
		{"a bad id", userAuth(t, env.user), "/api/v2/pipelines/abc/restart-plan", http.StatusBadRequest, `"param":"pipeline_id"`},
		{"too many steps", userAuth(t, env.user), path(mine) + "?run=a" + strings.Repeat("&run=a", maxStepWishes), http.StatusBadRequest, "at most 100 steps"},
		{"no login", nil, path(mine), http.StatusUnauthorized, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			status, body := env.call(t, http.MethodGet, tt.path, tt.header, nil)
			assert.Equal(t, tt.status, status)
			assert.Contains(t, string(body), tt.want)
		})
	}
}

// sessionAuth is the header of a request made with the session cookie of
// the user, as a web browser sends it, and the csrf token, if any.
func sessionAuth(t *testing.T, user *model.User, csrf string) http.Header {
	t.Helper()
	tok := token.New(token.SessToken)
	tok.Set("user-id", strconv.FormatInt(user.ID, 10))
	signed, err := tok.Sign(user.Hash)
	require.NoError(t, err)
	header := http.Header{"Cookie": {"user_sess=" + signed}}
	if csrf != "" {
		header.Set("X-CSRF-TOKEN", csrf)
	}
	return header
}

// whoami of a session tells the csrf token its other requests send, and is
// not kept by a cache.
func TestWhoamiCsrf(t *testing.T) {
	env := newEventsV2Env(t)
	withCancelScheduler(t)
	env.pushTo(t, env.mine)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.srv.URL+"/api/v2/whoami", nil)
	require.NoError(t, err)
	maps.Copy(req.Header, sessionAuth(t, env.user, ""))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "private, no-store", resp.Header.Get("Cache-Control"))
	var who Whoami
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&who))
	assert.Equal(t, "me", who.User.Login)
	require.NotEmpty(t, who.Csrf)

	check := httptest.NewRequest(http.MethodPost, "/", nil)
	check.Header.Set("X-CSRF-TOKEN", who.Csrf)
	assert.NoError(t, token.CheckCsrf(check, func(*token.Token) (string, error) { return env.user.Hash, nil }))

	// the session's other requests send it
	p := env.pipeline(t, env.mine, 1)
	status, _ := env.call(t, http.MethodPost, cancelPath(p), sessionAuth(t, env.user, ""), nil)
	assert.Equal(t, http.StatusUnauthorized, status, "without the csrf token")
	status, body := env.call(t, http.MethodPost, cancelPath(p), sessionAuth(t, env.user, who.Csrf), nil)
	assert.Equal(t, http.StatusOK, status, string(body))
}

// A token its owner made unrestricted before they became an admin is
// refused, at once and in a stream already open.
func TestBotTokenOfAPromotedOwner(t *testing.T) {
	env := newEventsV2Env(t)
	view.AccessTTL = 100 * time.Millisecond
	for _, repo := range []*model.Repo{env.mine, env.theirs, env.open} {
		env.fail(repo, env.pipeline(t, repo, 1))
	}
	bot := env.createBot(t, BotTokenRequest{Name: "all", Scopes: []model.BotScope{model.BotScopeRead}})
	restricted := env.createBot(t, BotTokenRequest{Name: "mine", Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.mine.ID}})
	c := env.connect(t, "", botAuth(bot.Token))
	require.Equal(t, "hello", c.next(t).event)

	env.setAdmin(t, true)
	var f sseFrame
	for f = c.next(t); f.event != "end"; f = c.next(t) {
	}
	assert.Contains(t, f.data, `"code":"unauthorized"`, "the open stream ends")
	status, _ := env.call(t, http.MethodGet, "/api/v2/whoami", botAuth(bot.Token), nil)
	assert.Equal(t, http.StatusUnauthorized, status)

	// one that names its repos reads them as its owner did, never as an
	// admin: not the private repo of another user
	stream := env.connect(t, "since=oldest&min_severity=error", botAuth(restricted.Token))
	require.Equal(t, "hello", stream.next(t).event)
	assert.Equal(t, []int64{env.mine.ID, env.mine.ID, env.mine.ID}, repoIDs(stream.quiet(t)))
}

// A wait ends by the time its bot token expires.
func TestWaitV2EndsWhenTheBotTokenExpires(t *testing.T) {
	env := newEventsV2Env(t)
	secret, hash, shown := model.NewBotTokenSecret()
	require.NoError(t, env.store.BotTokenCreate(&model.BotToken{
		OwnerID: env.user.ID, Name: "short", Hash: hash, Prefix: shown, Scopes: []model.BotScope{model.BotScopeRead},
		// expiry is kept in whole seconds: from the start of the next second
		// one more on, so the token lives 1 to 2 s, never a sliver of one
		Created: time.Now().Unix(), Expires: time.Now().Truncate(time.Second).Add(2 * time.Second).Unix(),
	}, env.user.Hash, 20, time.Now().Unix()))
	p := env.pipeline(t, env.mine, 1)

	started := time.Now()
	status, body := env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/pipelines/%d/wait?timeout_s=30", p.ID), botAuth(secret), nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, string(body), `"done":false`)
	assert.Less(t, time.Since(started), 3500*time.Millisecond, "not the 30 s asked")
}

// TestBotTokensPaged: the tokens come a page at a time, each once.
func TestBotTokensPaged(t *testing.T) {
	env := newEventsV2Env(t)
	me := userAuth(t, env.user)
	for i := range 3 {
		env.createBot(t, BotTokenRequest{Name: fmt.Sprint("t", i), Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{env.mine.ID}})
	}
	var ids []int64
	cursor := ""
	for range 4 {
		status, body := env.call(t, http.MethodGet, "/api/v2/bot-tokens?limit=1&cursor="+cursor, me, nil)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var page BotTokenPage
		require.NoError(t, json.Unmarshal(body, &page))
		for _, token := range page.Items {
			ids = append(ids, token.ID)
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	require.Len(t, ids, 3)
	assert.Greater(t, ids[0], ids[1], "newest first")
	assert.Greater(t, ids[1], ids[2])

	status, body := env.call(t, http.MethodGet, "/api/v2/bot-tokens?limit=3", me, nil)
	require.Equal(t, http.StatusOK, status)
	assert.NotContains(t, string(body), "next_cursor", "all on the page: no next one")

	for _, query := range []string{"cursor=0", "cursor=-1", "cursor=abc", "limit=0", "limit=101"} {
		status, body := env.call(t, http.MethodGet, "/api/v2/bot-tokens?"+query, me, nil)
		assert.Equal(t, http.StatusBadRequest, status, query)
		assert.Contains(t, string(body), `"code":"invalid_request"`, query)
	}
}

// resetsBeforeCreate is a store whose owner resets their secret right
// before a bot token of theirs is created.
type resetsBeforeCreate struct {
	store.Store
}

func (s resetsBeforeCreate) BotTokenCreate(token *model.BotToken, ownerHash string, maxActive int, now int64) error {
	if _, err := s.UserResetSecret(token.OwnerID, now); err != nil {
		return err
	}
	return s.Store.BotTokenCreate(token, ownerHash, maxActive, now)
}

// A creation of a bot token that a reset of the secret overtakes is
// refused: no bot token outlives the reset.
func TestBotTokenCreateRacingAReset(t *testing.T) {
	env := newEventsV2Env(t)
	env.wrap = func(s store.Store) store.Store { return resetsBeforeCreate{s} }
	status, body := env.call(t, http.MethodPost, "/api/v2/bot-tokens", browserAuth(t, env.user),
		BotTokenRequest{Name: "late", Scopes: []model.BotScope{model.BotScopeRead}})
	assert.Equal(t, http.StatusUnauthorized, status, string(body))
	tokens, err := env.store.BotTokenList(env.user.ID, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, tokens)
}
