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

package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// How long a bot token lives by default, and at most.
	botTokenDefaultDays = 30
	botTokenMaxDays     = 365
	// How long a bot token that was renewed still lives, for those who use it
	// to get the new one.
	botTokenRenewedLives = 24 * time.Hour
	// How many active bot tokens a user may have.
	botTokensPerUser = 20
	// How many calls of a token are listed by default, and at most.
	botCallsDefault = 100
	botCallsMax     = 1000
	// How many tokens are listed by default, and at most.
	botTokensDefault = 50
	botTokensMax     = 100
)

// BotTokenRequest creates a bot token.
type BotTokenRequest struct {
	Name string `json:"name"`
	// Scopes are read, restart and settings; the scopes are open.
	Scopes []model.BotScope `json:"scopes" swaggertype:"array,string"`
	// RepoIDs restrict the token to these repos; an admin has to name them.
	RepoIDs []int64 `json:"repo_ids"`
	// ExpiresInDays is how long the token lives: 1 to 365 days, 30 if 0.
	ExpiresInDays int `json:"expires_in_days"`
} //	@name	BotTokenRequest

// BotTokenRenewRequest renews a bot token.
type BotTokenRenewRequest struct {
	// ExpiresInDays is how long the new token lives: 1 to 365 days, 30 if 0.
	ExpiresInDays int `json:"expires_in_days"`
} //	@name	BotTokenRenewRequest

// BotTokenInfo is a bot token as the API shows it: never its secret.
type BotTokenInfo struct {
	ID      int64  `json:"id"`
	OwnerID int64  `json:"owner_id"`
	Name    string `json:"name"`
	// Prefix is the start of the token, to tell it in a list.
	Prefix string `json:"prefix"`
	// Scopes are read, restart and settings; the scopes are open.
	Scopes []string `json:"scopes"`
	// RepoIDs restrict the token to these repos; none restricts it to
	// nothing more than its owner's.
	RepoIDs []int64 `json:"repo_ids"`
	// Status is active, expired or revoked; the statuses are open.
	Status string `json:"status"`
	// The times are RFC 3339 in UTC; LastUsedAt and RevokedAt are left out
	// until it is so.
	CreatedAt  string `json:"created_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	RevokedAt  string `json:"revoked_at,omitempty"`
	// RenewedBy is the id of the token made in its place, once it was renewed.
	RenewedBy int64 `json:"renewed_by,omitempty"`
} //	@name	BotToken

// BotTokenPage is a page of bot tokens, newest first. NextCursor asks for
// the next page; none when this is the last.
type BotTokenPage struct {
	Items      []BotTokenInfo `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
} //	@name	BotTokenPage

// BotTokenCallInfo is a call made with a bot token.
type BotTokenCallInfo struct {
	ID int64 `json:"id"`
	// CreatedAt is when it was made, RFC 3339 in UTC.
	CreatedAt  string `json:"created_at,omitempty"`
	Method     string `json:"method"`
	Route      string `json:"route"`
	RepoID     int64  `json:"repo_id,omitempty"`
	PipelineID int64  `json:"pipeline_id,omitempty"`
	// HTTPStatus is the status it was answered with.
	HTTPStatus int    `json:"http_status"`
	LatencyMS  int64  `json:"latency_ms"`
	IP         string `json:"ip"`
	// Reason is the reason of a write the caller gave, or why the call was
	// refused.
	Reason string `json:"reason,omitempty"`
} //	@name	BotTokenCall

// BotTokenCallPage is a page of the calls of a bot token, newest first.
// NextCursor asks for the next page; none when this is the last.
type BotTokenCallPage struct {
	Items      []BotTokenCallInfo `json:"items"`
	NextCursor string             `json:"next_cursor,omitempty"`
} //	@name	BotTokenCallPage

// BotTokenCreated is a bot token just created, with its secret: the only
// time the server tells it.
type BotTokenCreated struct {
	BotTokenInfo
	Token string `json:"token"`
} //	@name	BotTokenCreated

// Whoami tells who a request is made by.
type Whoami struct {
	User WhoamiUser `json:"user"`
	// Token is what the request is authenticated by.
	Token WhoamiToken `json:"token"`
	// Bot is the bot token the request is made with, if any.
	Bot *WhoamiBot `json:"bot,omitempty"`
	// Csrf is the token the web UI sends in X-CSRF-TOKEN with every request
	// but a GET; only of a request made with the session of a web browser.
	Csrf string `json:"csrf,omitempty"`
} //	@name	Whoami

// WhoamiUser is the user a request is made by; with a bot token, its
// owner.
type WhoamiUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	// AvatarURL is the URL of the user's picture on the forge.
	AvatarURL string `json:"avatar_url,omitempty"`
	// Admin tells whether the user administers the server; false of a request
	// made with a bot token, which never does.
	Admin bool `json:"admin"`
	// OrgID is the user's own organization: its secrets, registries and agents
	// are the user's.
	OrgID int64 `json:"org_id,omitempty"`
} //	@name	WhoamiUser

// WhoamiToken is the token of a request.
type WhoamiToken struct {
	// Kind is session, that of a web browser, personal or bot.
	Kind string `json:"kind"`
	// Scopes are those of a bot token; absent of the others, which may do all
	// their user may.
	Scopes []string `json:"scopes,omitempty"`
	// ExpiresAt is when it ends, RFC 3339 in UTC; absent when it does not.
	ExpiresAt string `json:"expires_at,omitempty"`
} //	@name	WhoamiToken

// WhoamiBot is the bot token of a request; its scopes and its end are those of
// WhoamiToken.
type WhoamiBot struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Prefix is the start of the token, to tell it in a list.
	Prefix string `json:"prefix"`
	// RepoIDs restrict the token to these repos; none restricts it to
	// nothing more than its owner's.
	RepoIDs []int64 `json:"repo_ids"`
} //	@name	WhoamiBot

func newBotTokenInfo(token *model.BotToken, now time.Time) BotTokenInfo {
	info := BotTokenInfo{
		ID: token.ID, OwnerID: token.OwnerID, Name: token.Name, Prefix: token.Prefix,
		Scopes: make([]string, 0, len(token.Scopes)), RepoIDs: token.RepoIDs, Status: string(token.Status(now)),
		CreatedAt: view.TimeAt(token.Created), ExpiresAt: view.TimeAt(token.Expires),
		LastUsedAt: view.TimeAt(token.LastUsed), RevokedAt: view.TimeAt(token.Revoked),
		RenewedBy: token.RenewedBy,
	}
	for _, scope := range token.Scopes {
		info.Scopes = append(info.Scopes, string(scope))
	}
	if info.RepoIDs == nil {
		info.RepoIDs = []int64{}
	}
	return info
}

func newBotTokenCallInfo(call *model.BotTokenCall) BotTokenCallInfo {
	return BotTokenCallInfo{
		ID: call.ID, CreatedAt: view.TimeAt(call.Created), Method: call.Method, Route: call.Route,
		RepoID: call.RepoID, PipelineID: call.PipelineID, HTTPStatus: call.Status, LatencyMS: call.LatencyMS,
		IP: call.IP, Reason: call.Reason,
	}
}

// queryLimit is the limit of a list: def if not given, else 1 to most.
func queryLimit(c *gin.Context, def, most int) (int, error) {
	s := c.Query("limit")
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > most {
		return 0, badRequest("limit: want 1 to %d", most)
	}
	return n, nil
}

// errBadCursor refuses a cursor that is not a next_cursor of the list.
var errBadCursor = view.InvalidError("cursor: want the next_cursor of the page before")

// refuseBot answers 403 to a request made with a bot token: bot tokens are
// managed by their owner only.
func refuseBot(c *gin.Context) bool {
	if session.Bot(c) != nil {
		abortV2f(c, view.Forbidden, "bot tokens cannot manage bot tokens")
		return true
	}
	return false
}

// WhoamiV2
//
//	@Summary		Who the request is made by
//	@Description	The user of the request, whether they administer the server, and their own organization; the kind, the
//	@Description	scopes and the end of the token it is made with; with a bot token, its owner and that token. Of a
//	@Description	request made with the session of a web browser, the csrf token the web UI sends with its other
//	@Description	requests; never stored by a cache.
//	@Router			/v2/whoami [get]
//	@Produce		json
//	@Success		200	{object}	Whoami
//	@Failure		401	{object}	apiv2.Error
//	@Tags			Bot tokens
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func WhoamiV2(c *gin.Context) {
	user := session.User(c)
	who := Whoami{User: WhoamiUser{ID: user.ID, Login: user.Login, AvatarURL: user.Avatar, Admin: user.Admin, OrgID: user.OrgID}}
	who.Token = WhoamiToken{Kind: "personal", ExpiresAt: view.TimeAt(session.TokenExpires(c))}
	if bot := session.Bot(c); bot != nil {
		info := newBotTokenInfo(bot, time.Now())
		who.Bot = &WhoamiBot{ID: info.ID, Name: info.Name, Prefix: info.Prefix, RepoIDs: info.RepoIDs}
		who.Token = WhoamiToken{Kind: "bot", Scopes: info.Scopes, ExpiresAt: info.ExpiresAt}
	}
	if session.BySession(c) {
		who.Token.Kind = "session"
		csrf, err := session.CsrfToken(user)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		who.Csrf = csrf
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, who)
}

// GetBotTokens
//
//	@Summary		List bot tokens
//	@Description	The bot tokens of the user, newest first, a page at a time: next_cursor asks for the next page. An
//	@Description	admin lists those of all users with all=true.
//	@Router			/v2/bot-tokens [get]
//	@Produce		json
//	@Success		200	{object}	BotTokenPage
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Bot tokens
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			all				query	bool	false	"of all users (admins only)"
//	@Param			cursor			query	string	false	"the next_cursor of the page before"
//	@Param			limit			query	int		false	"tokens on a page, 1 to 100"	default(50)
func GetBotTokens(c *gin.Context) {
	if refuseBot(c) {
		return
	}
	user := session.User(c)
	owner := user.ID
	if c.Query("all") == "true" {
		if !user.Admin {
			abortV2f(c, view.Forbidden, "only admins list the bot tokens of all users")
			return
		}
		owner = 0
	}
	limit, err := queryLimit(c, botTokensDefault, botTokensMax)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	var before int64
	if cursor := c.Query("cursor"); cursor != "" {
		if before, err = strconv.ParseInt(cursor, 10, 64); err != nil || before <= 0 {
			writeV2Error(c, errBadCursor)
			return
		}
	}
	tokens, err := store.FromContext(c).BotTokenList(owner, before, limit+1)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	now := time.Now()
	page := BotTokenPage{Items: make([]BotTokenInfo, 0, len(tokens))}
	for i, token := range tokens {
		if i == limit {
			page.NextCursor = strconv.FormatInt(tokens[i-1].ID, 10)
			break
		}
		page.Items = append(page.Items, newBotTokenInfo(token, now))
	}
	c.JSON(http.StatusOK, page)
}

// PostBotToken
//
//	@Summary		Create a bot token
//	@Description	Creates a bot token of the user. The response carries the token, which the server never tells again.
//	@Description	Scopes: read, restart, settings. A token never may more than its owner; it can be restricted to some repos, and
//	@Description	an admin's has to be. Requires the session of a web browser.
//	@Router			/v2/bot-tokens [post]
//	@Produce		json
//	@Success		201	{object}	BotTokenCreated
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Tags			Bot tokens
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			request			body	BotTokenRequest	true	"the token to create"
func PostBotToken(c *gin.Context) {
	if refuseBot(c) {
		return
	}
	var req BotTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortV2f(c, view.Invalid, "body: %s", err)
		return
	}
	user := session.User(c)
	now := time.Now()
	expires, err := botTokenEnd(now, req.ExpiresInDays)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	token := &model.BotToken{
		OwnerID: user.ID,
		Name:    req.Name,
		Scopes:  req.Scopes,
		RepoIDs: req.RepoIDs,
		Created: now.Unix(),
		Expires: expires,
	}
	if err := token.Validate(); err != nil {
		abortV2f(c, view.Invalid, "%s", err)
		return
	}
	if user.Admin && len(token.RepoIDs) == 0 {
		writeV2Error(c, errAdminBotRepos)
		return
	}

	_store := store.FromContext(c)
	// the token acts as its owner never an admin
	acting := session.Principal{User: bottoken.AsBot(user)}
	for _, id := range token.RepoIDs {
		repo, err := _store.GetRepo(id)
		if errors.Is(err, types.ErrRecordNotExist) {
			abortV2f(c, view.Invalid, "repo_ids: no repo %d", id)
			return
		}
		if err != nil {
			writeV2Error(c, err)
			return
		}
		readable, err := acting.CanReadStored(_store, repo)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		if !readable {
			abortV2f(c, view.Invalid, "repo_ids: no repo %d", id)
			return
		}
	}

	makeBotToken(c, token, now, func() error {
		return _store.BotTokenCreate(token, user.Hash, botTokensPerUser, now.Unix())
	})
}

// errAdminBotRepos refuses a bot token of an admin that names no repos.
var errAdminBotRepos = view.InvalidError("repo_ids: the bot token of an admin has to name its repos")

// botTokenEnd is when a bot token made now for so many days expires, in unix
// seconds; 0 days are the default.
func botTokenEnd(now time.Time, days int) (int64, error) {
	if days == 0 {
		days = botTokenDefaultDays
	}
	if days < 1 || days > botTokenMaxDays {
		return 0, view.InvalidError("expires_in_days: want 1 to %d", botTokenMaxDays)
	}
	return now.Add(time.Duration(days) * 24 * time.Hour).Unix(), nil
}

// makeBotToken gives a bot token its secret, has it stored and answers with
// both. It is stored with the secret of the user the request was
// authenticated with: a reset of that one since refuses it.
func makeBotToken(c *gin.Context, token *model.BotToken, now time.Time, insert func() error) {
	secret, hash, shown := model.NewBotTokenSecret()
	token.Hash, token.Prefix = hash, shown
	err := insert()
	switch {
	case errors.Is(err, types.ErrUserSecretChanged):
		abortV2f(c, view.Unauthorized, "the session ended: sign in again")
	case errors.Is(err, types.ErrBotTokenLimit):
		abortV2f(c, view.Conflict, "at most %d active bot tokens per user: revoke one first", botTokensPerUser)
	case errors.Is(err, types.ErrBotTokenRenewed):
		writeV2Error(c, errBotTokenOver)
	case err != nil:
		writeV2Error(c, err)
	default:
		c.JSON(http.StatusCreated, BotTokenCreated{BotTokenInfo: newBotTokenInfo(token, now), Token: secret})
	}
}

// errBotTokenOver refuses to renew a bot token twice, or one that was revoked.
var errBotTokenOver = view.Errorf(view.Conflict, "the bot token was renewed or revoked already")

// RenewBotToken
//
//	@Summary		Renew a bot token
//	@Description	Makes a new bot token with the name, the scopes and the repos of one of the user, and answers with it as
//	@Description	a creation does: the server never tells it again. The old one still lives for a day, or till its own end
//	@Description	if that comes first, so that who uses it goes on meanwhile, and names the new one in renewed_by. One that
//	@Description	expired can be renewed too; one that was renewed or revoked cannot. Requires the session of a web browser.
//	@Router			/v2/bot-tokens/{token_id}/renew [post]
//	@Produce		json
//	@Success		201	{object}	BotTokenCreated
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Tags			Bot tokens
//	@Param			Authorization	header	string					true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			token_id		path	int						true	"the id of the bot token"
//	@Param			request			body	BotTokenRenewRequest	true	"how long the new token lives"
func RenewBotToken(c *gin.Context) {
	if refuseBot(c) {
		return
	}
	var req BotTokenRenewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortV2f(c, view.Invalid, "body: %s", err)
		return
	}
	now := time.Now()
	expires, err := botTokenEnd(now, req.ExpiresInDays)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	old := botTokenOf(c)
	if old == nil {
		return
	}
	user := session.User(c)
	switch {
	case old.OwnerID != user.ID:
		// an admin revokes the token of another, and never gets one that acts
		// as them
		writeV2Error(c, errNotFound)
		return
	case old.Revoked != 0 || old.RenewedBy != 0:
		writeV2Error(c, errBotTokenOver)
		return
	case user.Admin && len(old.RepoIDs) == 0:
		writeV2Error(c, errAdminBotRepos)
		return
	}
	token := &model.BotToken{
		OwnerID: user.ID, Name: old.Name, Scopes: old.Scopes, RepoIDs: old.RepoIDs,
		Created: now.Unix(), Expires: expires,
	}
	_store := store.FromContext(c)
	makeBotToken(c, token, now, func() error {
		return _store.BotTokenRenew(token, old.ID, now.Add(botTokenRenewedLives).Unix(), user.Hash, botTokensPerUser, now.Unix())
	})
}

// botTokenOf finds the bot token of the path that the user may manage: their
// own, or any for an admin. It answers 404 itself if there is none.
func botTokenOf(c *gin.Context) *model.BotToken {
	id, err := strconv.ParseInt(c.Param("token_id"), 10, 64)
	if err != nil || id <= 0 {
		abortV2f(c, view.Invalid, "token_id: want a bot token id")
		return nil
	}
	token, err := store.FromContext(c).BotTokenGet(id)
	if err != nil {
		writeV2Error(c, notFoundOr(err))
		return nil
	}
	if user := session.User(c); token.OwnerID != user.ID && !user.Admin {
		writeV2Error(c, errNotFound)
		return nil
	}
	return token
}

// DeleteBotToken
//
//	@Summary		Revoke a bot token
//	@Description	Revokes a bot token of the user, or any for an admin: it is refused from then on, and requests running
//	@Description	with it end within a minute. A revoked token stays listed; revoking it again changes nothing.
//	@Router			/v2/bot-tokens/{token_id} [delete]
//	@Success		204
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Bot tokens
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			token_id		path	int		true	"the id of the bot token"
func DeleteBotToken(c *gin.Context) {
	if refuseBot(c) {
		return
	}
	token := botTokenOf(c)
	if token == nil {
		return
	}
	if _, err := store.FromContext(c).BotTokenRevoke(token.ID, time.Now().Unix()); err != nil {
		writeV2Error(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// GetBotTokenCalls
//
//	@Summary		List the calls of a bot token
//	@Description	The latest calls made with a bot token of the user, or any for an admin, newest first, a page at a
//	@Description	time: what was called, the answer and why a call was refused. Calls are kept for a retention set on the
//	@Description	server.
//	@Router			/v2/bot-tokens/{token_id}/calls [get]
//	@Produce		json
//	@Success		200	{object}	BotTokenCallPage
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Bot tokens
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			token_id		path	int		true	"the id of the bot token"
//	@Param			cursor			query	string	false	"the next_cursor of the page before"
//	@Param			limit			query	int		false	"calls on a page, 1 to 1000"	default(100)
func GetBotTokenCalls(c *gin.Context) {
	if refuseBot(c) {
		return
	}
	limit, err := queryLimit(c, botCallsDefault, botCallsMax)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	var before model.BotTokenCallCursor
	if cursor := c.Query("cursor"); cursor != "" {
		created, id, ok := strings.Cut(cursor, "_")
		var errCreated, errID error
		before.Created, errCreated = strconv.ParseInt(created, 10, 64)
		before.ID, errID = strconv.ParseInt(id, 10, 64)
		if !ok || errCreated != nil || errID != nil || before.ID <= 0 {
			writeV2Error(c, errBadCursor)
			return
		}
	}
	token := botTokenOf(c)
	if token == nil {
		return
	}
	calls, err := store.FromContext(c).BotTokenCallList(token.ID, before, limit+1)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	page := BotTokenCallPage{Items: make([]BotTokenCallInfo, 0, len(calls))}
	for i, call := range calls {
		if i == limit {
			last := calls[i-1]
			page.NextCursor = strconv.FormatInt(last.Created, 10) + "_" + strconv.FormatInt(last.ID, 10)
			break
		}
		page.Items = append(page.Items, newBotTokenCallInfo(call))
	}
	c.JSON(http.StatusOK, page)
}
