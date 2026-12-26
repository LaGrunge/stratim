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

package datastore

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const botNow = int64(1_800_000_000)

// botOwner stores a user to own bot tokens.
func botOwner(t *testing.T, s *storage, login string) *model.User {
	t.Helper()
	user := &model.User{Login: login, ForgeRemoteID: model.ForgeRemoteID(login), Hash: "h-" + login}
	require.NoError(t, s.CreateUser(user))
	return user
}

// ownerHash is the secret of the user, which a creation of their bot token
// is asked with.
func ownerHash(t *testing.T, s *storage, owner int64) string {
	t.Helper()
	user, err := s.GetUser(owner)
	require.NoError(t, err)
	return user.Hash
}

func newBotToken(t *testing.T, s *storage, owner int64, name string) (*model.BotToken, string) {
	t.Helper()
	secret, hash, shown := model.NewBotTokenSecret()
	token := &model.BotToken{
		OwnerID: owner, Name: name, Hash: hash, Prefix: shown,
		Scopes: []model.BotScope{model.BotScopeRead}, RepoIDs: []int64{4, 9},
		Created: botNow, Expires: botNow + 3600,
	}
	require.NoError(t, s.BotTokenCreate(token, ownerHash(t, s, owner), 100, botNow))
	require.NotZero(t, token.ID)
	return token, secret
}

func TestBotTokenCreateFind(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.BotToken), new(model.PullLimit))
	defer closer()
	owner := botOwner(t, s, "one")

	token, secret := newBotToken(t, s, owner.ID, "watcher")

	found, err := s.BotTokenFindByHash(model.HashBotToken(secret))
	require.NoError(t, err)
	assert.Equal(t, token, found)
	assert.Equal(t, []model.BotScope{model.BotScopeRead}, found.Scopes, "the scopes round-trip")
	assert.Equal(t, []int64{4, 9}, found.RepoIDs, "the repos round-trip")

	got, err := s.BotTokenGet(token.ID)
	require.NoError(t, err)
	assert.Equal(t, token, got)

	_, err = s.BotTokenFindByHash(model.HashBotToken(secret + "x"))
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = s.BotTokenFindByHash("")
	assert.Error(t, err)
	_, err = s.BotTokenGet(token.ID + 100)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)

	// the hash is unique
	dup := &model.BotToken{OwnerID: owner.ID, Name: "dup", Hash: token.Hash, Expires: botNow + 1}
	assert.ErrorIs(t, s.BotTokenCreate(dup, owner.Hash, 100, botNow), types.ErrInsertDuplicateDetected)
	// of a user that does not exist
	orphan := &model.BotToken{OwnerID: owner.ID + 100, Name: "orphan", Hash: "x", Expires: botNow + 1}
	assert.ErrorIs(t, s.BotTokenCreate(orphan, "x", 100, botNow), types.ErrRecordNotExist)
}

func TestBotTokenCreateCapped(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.BotToken), new(model.PullLimit))
	defer closer()
	owner := botOwner(t, s, "capped")

	create := func(name string, expires int64) error {
		_, hash, shown := model.NewBotTokenSecret()
		return s.BotTokenCreate(&model.BotToken{OwnerID: owner.ID, Name: name, Hash: hash, Prefix: shown, Created: botNow, Expires: expires}, owner.Hash, 2, botNow)
	}
	require.NoError(t, create("expired", botNow))
	require.NoError(t, create("one", botNow+10))
	revoked, _ := newBotToken(t, s, owner.ID, "revoked")
	_, err := s.BotTokenRevoke(revoked.ID, botNow)
	require.NoError(t, err)
	require.NoError(t, create("two", botNow+10), "expired and revoked tokens do not count")
	assert.ErrorIs(t, create("three", botNow+10), types.ErrBotTokenLimit)

	// creations at once do not pass the count together
	other := botOwner(t, s, "racing")
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() {
			_, hash, shown := model.NewBotTokenSecret()
			errs[i] = s.BotTokenCreate(&model.BotToken{OwnerID: other.ID, Name: fmt.Sprint(i), Hash: hash, Prefix: shown, Created: botNow, Expires: botNow + 10}, other.Hash, 2, botNow)
		})
	}
	wg.Wait()
	created := 0
	for _, err := range errs {
		if err == nil {
			created++
		} else {
			assert.ErrorIs(t, err, types.ErrBotTokenLimit)
		}
	}
	assert.Equal(t, 2, created)
}

func TestBotTokenRenew(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.BotToken), new(model.PullLimit))
	defer closer()
	owner := botOwner(t, s, "renewing")
	const lives = botNow + 600
	renew := func(old *model.BotToken, most int) (*model.BotToken, error) {
		_, hash, shown := model.NewBotTokenSecret()
		token := &model.BotToken{
			OwnerID: owner.ID, Name: old.Name, Hash: hash, Prefix: shown, Scopes: old.Scopes, RepoIDs: old.RepoIDs,
			Created: botNow, Expires: botNow + 7200,
		}
		return token, s.BotTokenRenew(token, old.ID, lives, ownerHash(t, s, owner.ID), most, botNow)
	}
	get := func(id int64) *model.BotToken {
		token, err := s.BotTokenGet(id)
		require.NoError(t, err)
		return token
	}

	old, _ := newBotToken(t, s, owner.ID, "agent")
	fresh, err := renew(old, 1)
	require.NoError(t, err, "in place of the only one there may be")
	assert.Equal(t, fresh, get(fresh.ID))
	was := get(old.ID)
	assert.Equal(t, fresh.ID, was.RenewedBy)
	assert.Equal(t, lives, was.Expires, "it lives on for a while")
	assert.Zero(t, was.Revoked)

	_, err = renew(old, 10)
	assert.ErrorIs(t, err, types.ErrBotTokenRenewed, "once")
	_, err = renew(fresh, 1)
	assert.ErrorIs(t, err, types.ErrBotTokenLimit, "as many as there may be still live after they were renewed")
	assert.Zero(t, get(fresh.ID).RenewedBy)

	revoked, _ := newBotToken(t, s, owner.ID, "revoked")
	_, err = s.BotTokenRevoke(revoked.ID, botNow)
	require.NoError(t, err)
	_, err = renew(revoked, 10)
	assert.ErrorIs(t, err, types.ErrBotTokenRenewed)
	all, err := s.BotTokenList(owner.ID, 0, 10)
	require.NoError(t, err)
	assert.Len(t, all, 3, "nothing is left of what was refused")

	// one that ends sooner is not made longer
	short, _ := newBotToken(t, s, owner.ID, "short")
	_, err = s.engine.ID(short.ID).Cols("expires").Update(&model.BotToken{Expires: botNow - 5})
	require.NoError(t, err)
	_, err = renew(short, 1)
	assert.ErrorIs(t, err, types.ErrBotTokenLimit, "one that ended takes no place, a new one does")
	_, err = renew(short, 10)
	require.NoError(t, err)
	assert.Equal(t, botNow-5, get(short.ID).Expires)

	// the token of another
	other := botOwner(t, s, "other")
	theirs, _ := newBotToken(t, s, other.ID, "theirs")
	_, err = renew(theirs, 10)
	assert.ErrorIs(t, err, types.ErrBotTokenRenewed)

	// a session that ended
	assert.ErrorIs(t, s.BotTokenRenew(&model.BotToken{OwnerID: owner.ID, Hash: "x"}, fresh.ID, lives, "gone", 10, botNow), types.ErrUserSecretChanged)

	// at once: one of them
	racing, _ := newBotToken(t, s, owner.ID, "racing")
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { _, errs[i] = renew(racing, 100) })
	}
	wg.Wait()
	made := 0
	for _, err := range errs {
		if err == nil {
			made++
		} else {
			assert.ErrorIs(t, err, types.ErrBotTokenRenewed)
		}
	}
	assert.Equal(t, 1, made)
}

func TestBotTokenListRevokeTouch(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.BotToken), new(model.PullLimit))
	defer closer()
	one, two := botOwner(t, s, "one"), botOwner(t, s, "two")

	first, _ := newBotToken(t, s, one.ID, "first")
	second, _ := newBotToken(t, s, one.ID, "second")
	other, _ := newBotToken(t, s, two.ID, "other")

	mine, err := s.BotTokenList(one.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, mine, 2)
	assert.Equal(t, second.ID, mine[0].ID, "newest first")
	all, err := s.BotTokenList(0, 0, 10)
	require.NoError(t, err)
	assert.Len(t, all, 3)
	page, err := s.BotTokenList(0, other.ID, 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, second.ID, page[0].ID, "the page after other")

	revoked, err := s.BotTokenRevoke(first.ID, botNow+5)
	require.NoError(t, err)
	assert.True(t, revoked)
	revoked, err = s.BotTokenRevoke(first.ID, botNow+6)
	require.NoError(t, err)
	assert.False(t, revoked, "revoked once")
	got, err := s.BotTokenGet(first.ID)
	require.NoError(t, err)
	assert.Equal(t, botNow+5, got.Revoked)

	require.NoError(t, s.BotTokenTouch(other.ID, botNow+10))
	require.NoError(t, s.BotTokenTouch(other.ID, botNow+5), "an earlier use changes nothing")
	got, err = s.BotTokenGet(other.ID)
	require.NoError(t, err)
	assert.Equal(t, botNow+10, got.LastUsed)
}

func TestBotTokenCalls(t *testing.T) {
	s, closer := newTestStore(t, new(model.BotTokenCall))
	defer closer()

	// appended out of the order they were made in
	for i, created := range []int64{botNow - 100, botNow, botNow - 10} {
		require.NoError(t, s.BotTokenCallAppend(&model.BotTokenCall{
			TokenID: 1, OwnerID: 3, Created: created, Method: "GET", Route: "/api/v2/events", Status: 200 + i,
		}))
	}
	require.NoError(t, s.BotTokenCallAppend(&model.BotTokenCall{TokenID: 2, Created: botNow, Status: 401, Reason: "revoked token"}))

	calls, err := s.BotTokenCallList(1, model.BotTokenCallCursor{}, 2)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	assert.Equal(t, botNow, calls[0].Created, "the newest first")
	assert.Equal(t, botNow-10, calls[1].Created)
	next, err := s.BotTokenCallList(1, model.BotTokenCallCursor{Created: calls[1].Created, ID: calls[1].ID}, 2)
	require.NoError(t, err)
	require.Len(t, next, 1)
	assert.Equal(t, botNow-100, next[0].Created, "the page after the cursor")

	// calls made in the same second are paged by their ids
	for range 3 {
		require.NoError(t, s.BotTokenCallAppend(&model.BotTokenCall{TokenID: 5, Created: botNow, Method: "GET"}))
	}
	var paged []int64
	cursor := model.BotTokenCallCursor{}
	for range 4 {
		page, err := s.BotTokenCallList(5, cursor, 1)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		paged = append(paged, page[0].ID)
		cursor = model.BotTokenCallCursor{Created: page[0].Created, ID: page[0].ID}
	}
	require.Len(t, paged, 3, "each once")
	assert.Greater(t, paged[0], paged[1])
	assert.Greater(t, paged[1], paged[2])

	purged, err := s.BotTokenCallPurge(botNow - 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), purged)
	calls, err = s.BotTokenCallList(1, model.BotTokenCallCursor{}, 10)
	require.NoError(t, err)
	assert.Len(t, calls, 2)
	calls, err = s.BotTokenCallList(2, model.BotTokenCallCursor{}, 10)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, "revoked token", calls[0].Reason)
}

// The text of a call comes from the request: it never fails its record.
func TestBotTokenCallText(t *testing.T) {
	s, closer := newTestStore(t, new(model.BotTokenCall))
	defer closer()

	call := &model.BotTokenCall{
		TokenID: 1, Created: botNow,
		Method: "PROPPATCHES",
		Route:  "/api/\xff\x00x" + strings.Repeat("é", 200),
		Reason: strings.Repeat("r", 300),
		IP:     strings.Repeat("1", 80),
	}
	require.NoError(t, s.BotTokenCallAppend(call))
	calls, err := s.BotTokenCallList(1, model.BotTokenCallCursor{}, 1)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	got := calls[0]
	assert.Equal(t, "PROPPATCHE", got.Method, "cut to its column")
	assert.True(t, utf8.ValidString(got.Route))
	assert.NotContains(t, got.Route, "\x00")
	assert.True(t, strings.HasPrefix(got.Route, "/api/�x"))
	assert.LessOrEqual(t, len(got.Route), 255)
	assert.Len(t, got.Reason, 255)
	assert.Len(t, got.IP, 64)
}

func TestBotTokenCallPurgeBatches(t *testing.T) {
	s, closer := newTestStore(t, new(model.BotTokenCall))
	defer closer()

	calls := make([]*model.BotTokenCall, 0, botCallPurgeBatch*2+5)
	for i := range botCallPurgeBatch*2 + 5 {
		calls = append(calls, &model.BotTokenCall{TokenID: 1, Created: botNow - 100 + int64(i%2)})
	}
	_, err := s.engine.Insert(calls)
	require.NoError(t, err)
	require.NoError(t, s.BotTokenCallAppend(&model.BotTokenCall{TokenID: 1, Created: botNow}))

	purged, err := s.BotTokenCallPurge(botNow)
	require.NoError(t, err)
	assert.Equal(t, int64(botCallPurgeBatch*2+5), purged, "every batch")
	left, err := s.BotTokenCallList(1, model.BotTokenCallCursor{}, 10)
	require.NoError(t, err)
	assert.Len(t, left, 1)
}

func TestDeleteUserDeletesBotTokens(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.Secret), new(model.Registry), new(model.Agent), new(model.Repo), new(model.Perm), new(model.BotToken), new(model.PullLimit))
	defer closer()

	user := botOwner(t, s, "bot-owner")
	keeper := botOwner(t, s, "keeper")
	token, _ := newBotToken(t, s, user.ID, "watcher")
	kept, _ := newBotToken(t, s, keeper.ID, "someone else's")

	require.NoError(t, s.DeleteUser(user, nil))
	_, err := s.BotTokenGet(token.ID)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = s.BotTokenGet(kept.ID)
	assert.NoError(t, err)
}

// A reset of the secret writes only the secret and revokes the active bot
// tokens of the user, in one go: not the expired or revoked ones, nor those
// of others.
func TestUserResetSecret(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.BotToken), new(model.PullLimit))
	defer closer()
	owner := botOwner(t, s, "resetting")
	other := botOwner(t, s, "bystander")
	active, _ := newBotToken(t, s, owner.ID, "active")
	revoked, _ := newBotToken(t, s, owner.ID, "revoked")
	_, err := s.BotTokenRevoke(revoked.ID, botNow-5)
	require.NoError(t, err)
	_, hash, shown := model.NewBotTokenSecret()
	expired := &model.BotToken{OwnerID: owner.ID, Name: "expired", Hash: hash, Prefix: shown, Created: botNow - 20, Expires: botNow - 10}
	require.NoError(t, s.BotTokenCreate(expired, owner.Hash, 100, botNow-20))
	others, _ := newBotToken(t, s, other.ID, "others")

	// a change made since the copy of the owner was read
	changed := *owner
	changed.Email = "new@example.com"
	require.NoError(t, s.UpdateUser(&changed))

	secret, err := s.UserResetSecret(owner.ID, botNow)
	require.NoError(t, err)
	assert.NotEmpty(t, secret)
	assert.NotEqual(t, owner.Hash, secret)

	stored, err := s.GetUser(owner.ID)
	require.NoError(t, err)
	assert.Equal(t, secret, stored.Hash)
	assert.Equal(t, "new@example.com", stored.Email, "only the secret is written")

	revokedAt := func(id int64) int64 {
		token, err := s.BotTokenGet(id)
		require.NoError(t, err)
		return token.Revoked
	}
	assert.Equal(t, botNow, revokedAt(active.ID), "the active token is revoked")
	assert.Equal(t, botNow-5, revokedAt(revoked.ID), "a revoked token keeps its time")
	assert.Zero(t, revokedAt(expired.ID), "an expired token stays expired")
	assert.Zero(t, revokedAt(others.ID), "the tokens of others are not touched")

	_, err = s.UserResetSecret(owner.ID+100, botNow)
	assert.ErrorIs(t, err, types.ErrRecordNotExist)
}

// A bot token asked with a secret that is not the owner's anymore is not
// created: a creation that raced a reset fails.
func TestBotTokenCreateRefusesAnOldSecret(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.BotToken), new(model.PullLimit))
	defer closer()
	owner := botOwner(t, s, "stale")
	old := owner.Hash
	_, err := s.UserResetSecret(owner.ID, botNow)
	require.NoError(t, err)

	for _, hash := range []string{old, ""} {
		_, tokenHash, shown := model.NewBotTokenSecret()
		token := &model.BotToken{OwnerID: owner.ID, Name: "late", Hash: tokenHash, Prefix: shown, Created: botNow, Expires: botNow + 10}
		assert.ErrorIs(t, s.BotTokenCreate(token, hash, 100, botNow), types.ErrUserSecretChanged)
	}
	tokens, err := s.BotTokenList(owner.ID, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, tokens)
}

// A copy of a user read before a reset of the secret never writes the old
// secret back, whole or by columns.
func TestUpdateUserKeepsTheSecret(t *testing.T) {
	s, closer := newTestStore(t, new(model.User), new(model.Org), new(model.BotToken), new(model.PullLimit))
	defer closer()
	owner := botOwner(t, s, "copied")
	stale, err := s.GetUser(owner.ID)
	require.NoError(t, err)
	secret, err := s.UserResetSecret(owner.ID, botNow)
	require.NoError(t, err)

	stale.AccessToken = "refreshed"
	require.NoError(t, s.UpdateUserCols(stale, "access_token", "refresh_token", "expiry"))
	stored, err := s.GetUser(owner.ID)
	require.NoError(t, err)
	assert.Equal(t, secret, stored.Hash)
	assert.Equal(t, "refreshed", stored.AccessToken)

	stale.Email = "whole@example.com"
	require.NoError(t, s.UpdateUser(stale))
	stored, err = s.GetUser(owner.ID)
	require.NoError(t, err)
	assert.Equal(t, secret, stored.Hash)
	assert.Equal(t, "whole@example.com", stored.Email)

	assert.Error(t, s.UpdateUserCols(stale, "hash"), "the secret is not a column to update")
	assert.Error(t, s.UpdateUserCols(stale), "nor is no column")
}
