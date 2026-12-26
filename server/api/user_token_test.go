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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

// createBotTokens stores n active bot tokens of the user and one revoked.
func createBotTokens(t *testing.T, s store.Store, owner *model.User, n int) {
	t.Helper()
	now := time.Now()
	for i := 0; i <= n; i++ {
		_, hash, shown := model.NewBotTokenSecret()
		bot := &model.BotToken{
			OwnerID: owner.ID, Name: "bot", Hash: hash, Prefix: shown, Scopes: []model.BotScope{model.BotScopeRead},
			Created: now.Unix(), Expires: now.Add(time.Hour).Unix(),
		}
		require.NoError(t, s.BotTokenCreate(bot, owner.Hash, 1000, now.Unix()))
		if i == n {
			_, err := s.BotTokenRevoke(bot.ID, now.Unix())
			require.NoError(t, err)
		}
	}
}

// activeBotTokens is how many bot tokens of the user are active.
func activeBotTokens(t *testing.T, s store.Store, owner *model.User) int {
	t.Helper()
	tokens, err := s.BotTokenList(owner.ID, 0, 1000)
	require.NoError(t, err)
	active := 0
	for _, bot := range tokens {
		if bot.Status(time.Now()) == model.BotTokenActive {
			active++
		}
	}
	return active
}

// Resetting the personal token gives a new secret, which the old token
// does not verify with, and revokes all the bot tokens of the user, more
// than a page of them too.
func TestDeleteTokenRevokesBotTokens(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "1", Hash: "old"}
	require.NoError(t, s.CreateUser(user))
	other := &model.User{Login: "other", ForgeRemoteID: "2", Hash: "other"}
	require.NoError(t, s.CreateUser(other))
	createBotTokens(t, s, user, 105)
	createBotTokens(t, s, other, 2)

	tc := newTestContext(t, s)
	withUser(user)(tc)
	withRequest(http.MethodDelete, nil)(tc)
	DeleteToken(tc.Ctx)

	require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())
	stored, err := s.GetUser(user.ID)
	require.NoError(t, err)
	assert.NotEqual(t, "old", stored.Hash)
	_, err = token.Parse([]token.Type{token.UserToken}, tc.Recorder.Body.String(), func(*token.Token) (string, error) { return stored.Hash, nil })
	assert.NoError(t, err, "the new token")
	assert.Zero(t, activeBotTokens(t, s, user), "all bot tokens of the user are revoked")
	assert.Equal(t, 2, activeBotTokens(t, s, other), "those of others are not")
}

// An admin resets the tokens of another user.
func TestDeleteUserToken(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "carol", ForgeID: defaultForgeID, ForgeRemoteID: "3", Hash: "old"}
	require.NoError(t, s.CreateUser(user))
	createBotTokens(t, s, user, 2)

	tc := newTestContext(t, s)
	withRequest(http.MethodDelete, nil)(tc)
	withParam("login", "carol")(tc)
	DeleteUserToken(tc.Ctx)

	require.Equal(t, http.StatusNoContent, tc.Ctx.Writer.Status(), tc.Recorder.Body.String())
	stored, err := s.GetUser(user.ID)
	require.NoError(t, err)
	assert.NotEqual(t, "old", stored.Hash)
	assert.Zero(t, activeBotTokens(t, s, user))

	tc = newTestContext(t, s)
	withRequest(http.MethodDelete, nil)(tc)
	withParam("login", "nobody")(tc)
	DeleteUserToken(tc.Ctx)
	assert.Equal(t, http.StatusNotFound, tc.Recorder.Code)
}

// An admin names the user by their id at the forge, which wins over the
// login; a forge id that is not a number is refused.
func TestDeleteUserTokenQuery(t *testing.T) {
	s := newTestStore(t)
	user := &model.User{Login: "dave", ForgeID: defaultForgeID, ForgeRemoteID: "4", Hash: "old-dave"}
	require.NoError(t, s.CreateUser(user))
	other := &model.User{Login: "erin", ForgeID: defaultForgeID, ForgeRemoteID: "5", Hash: "old-erin"}
	require.NoError(t, s.CreateUser(other))

	call := func(query string) int {
		tc := newTestContext(t, s)
		withRequest(http.MethodDelete, nil)(tc)
		tc.Ctx.Request.URL.RawQuery = query
		withParam("login", "erin")(tc)
		DeleteUserToken(tc.Ctx)
		return tc.Ctx.Writer.Status()
	}
	hash := func(u *model.User) string {
		stored, err := s.GetUser(u.ID)
		require.NoError(t, err)
		return stored.Hash
	}

	assert.Equal(t, http.StatusNoContent, call("forge_id=1&forge_remote_id=4"))
	assert.NotEqual(t, "old-dave", hash(user), "the user of the forge id")
	assert.Equal(t, "old-erin", hash(other), "not the user of the login")

	assert.Equal(t, http.StatusBadRequest, call("forge_id=abc"))
	assert.Equal(t, http.StatusNotFound, call("forge_remote_id=404"))
	assert.Equal(t, "old-erin", hash(other))
}

// A guest looks up a public org, and not a private one, without a forge.
func TestLookupOrgGuest(t *testing.T) {
	s := newTestStore(t)
	manager := server.Config.Services.Manager
	server.Config.Services.Manager = nil
	t.Cleanup(func() { server.Config.Services.Manager = manager })
	require.NoError(t, s.OrgCreate(&model.Org{Name: "open", ForgeID: defaultForgeID}))
	require.NoError(t, s.OrgCreate(&model.Org{Name: "closed", ForgeID: defaultForgeID, Private: true}))

	for _, tc := range []struct {
		name string
		want int
	}{{"open", http.StatusOK}, {"closed", http.StatusNotFound}, {"none", http.StatusNotFound}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newTestContext(t, s)
			withRequest(http.MethodGet, nil)(ctx)
			withParam("org_full_name", "/"+tc.name)(ctx)
			LookupOrg(ctx.Ctx)
			assert.Equal(t, tc.want, ctx.Recorder.Code, ctx.Recorder.Body.String())
		})
	}
}

// Of two orgs with one name on two forges that of one's own is found, and the other by its
// forge, for an admin of the server alone.
func TestLookupOrgOfForge(t *testing.T) {
	s := newTestStore(t)
	orgs := map[int64]*model.Org{1: {Name: "acme", ForgeID: 1}, 2: {Name: "acme", ForgeID: 2}}
	for _, org := range orgs {
		require.NoError(t, s.OrgCreate(org))
	}
	for _, tc := range []struct {
		user  *model.User
		query string
		want  int64
		code  int
	}{
		{&model.User{Admin: true, ForgeID: 1}, "", 1, http.StatusOK},
		{&model.User{Admin: true, ForgeID: 1}, "?forge_id=2", 2, http.StatusOK},
		{&model.User{Admin: true, ForgeID: 2}, "", 2, http.StatusOK},
		{&model.User{Admin: true, ForgeID: 1}, "?forge_id=3", 0, http.StatusNotFound},
		{&model.User{Admin: true, ForgeID: 1}, "?forge_id=x", 0, http.StatusBadRequest},
		{&model.User{ForgeID: 1}, "?forge_id=1", 1, http.StatusOK},
		{&model.User{ForgeID: 1}, "?forge_id=2", 0, http.StatusNotFound},
		{nil, "?forge_id=2", 0, http.StatusNotFound},
		{nil, "", 0, http.StatusBadRequest},
	} {
		ctx := newTestContext(t, s)
		ctx.Ctx.Request = httptest.NewRequest(http.MethodGet, "/"+tc.query, nil)
		if tc.user != nil {
			withUser(tc.user)(ctx)
		}
		withParam("org_full_name", "/acme")(ctx)
		LookupOrg(ctx.Ctx)
		assert.Equal(t, tc.code, ctx.Ctx.Writer.Status(), "%+v", tc)
		if tc.want != 0 {
			var org model.Org
			ctx.decodeJSON(t, &org)
			assert.Equal(t, orgs[tc.want].ID, org.ID, "%+v", tc)
		}
	}
}
