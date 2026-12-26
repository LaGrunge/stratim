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
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	pathWhoami          = "%s/api/v2/whoami"
	pathBotTokens       = "%s/api/v2/bot-tokens"
	pathBotToken        = "%s/api/v2/bot-tokens/%d"
	pathBotTokenRenew   = "%s/api/v2/bot-tokens/%d/renew"
	pathBotTokenCalls   = "%s/api/v2/bot-tokens/%d/calls"
	pathPipelineRestart = "%s/api/v2/pipelines/%d/restart"
	pathPipelineCancel  = "%s/api/v2/pipelines/%d/cancel"
)

// BotTokenHeader carries a bot token.
const BotTokenHeader = "X-Stratim-Token"

// BotTokenPrefix starts every bot token.
const BotTokenPrefix = "stb_"

// The scopes of a bot token.
const (
	BotScopeRead     = "read"
	BotScopeRestart  = "restart"
	BotScopeSettings = "settings"
)

// IsBotToken tells whether a token is a bot token.
func IsBotToken(token string) bool {
	return strings.HasPrefix(token, BotTokenPrefix)
}

// NewBotTokenTransport sends the bot token with each request in
// BotTokenHeader, over base (http.DefaultTransport if nil). The token goes
// only to the scheme and host of the first request, the server's; a request
// to another, such as a redirect, goes without it.
//
// Deprecated: the first request may be to another host than the server's;
// use NewTokenTransport(server, token, base), which names the server.
func NewBotTokenTransport(token string, base http.RoundTripper) http.RoundTripper {
	return newTokenTransport("", BotTokenHeader, token, base)
}

// BotToken is a bot token, without its secret. LastUsedAt and RevokedAt
// are zero until it is so.
type BotToken struct {
	ID      int64  `json:"id"`
	OwnerID int64  `json:"owner_id"`
	Name    string `json:"name"`
	Prefix  string `json:"prefix"`
	// Scopes are read and restart; the scopes are open.
	Scopes  []string `json:"scopes"`
	RepoIDs []int64  `json:"repo_ids"`
	// Status is active, expired or revoked; the statuses are open.
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at,omitzero"`
	ExpiresAt  time.Time `json:"expires_at,omitzero"`
	LastUsedAt time.Time `json:"last_used_at,omitzero"`
	RevokedAt  time.Time `json:"revoked_at,omitzero"`
	// RenewedBy is the id of the token made in its place, 0 if there is none.
	RenewedBy int64 `json:"renewed_by,omitempty"`
}

// BotTokenPage is a page of bot tokens, newest first. NextCursor asks for
// the next page; none when this is the last.
type BotTokenPage struct {
	Items      []*BotToken `json:"items"`
	NextCursor string      `json:"next_cursor,omitempty"`
}

// BotTokenListOptions select a page of bot tokens: of all users with All
// (admins only), Limit at most (50 if 0), after Cursor.
type BotTokenListOptions struct {
	All    bool
	Cursor string
	Limit  int
}

// BotTokenCreated is a bot token just created, with its secret, which the
// server never tells again.
type BotTokenCreated struct {
	BotToken
	Token string `json:"token"`
}

// BotTokenCreateOptions are a bot token to create.
type BotTokenCreateOptions struct {
	Name    string   `json:"name"`
	Scopes  []string `json:"scopes"`
	RepoIDs []int64  `json:"repo_ids,omitempty"`
	// ExpiresInDays is 1 to 365; 0 is 30.
	ExpiresInDays int `json:"expires_in_days,omitempty"`
}

// BotTokenRenewOptions are how to renew a bot token.
type BotTokenRenewOptions struct {
	// ExpiresInDays is 1 to 365; 0 is 30.
	ExpiresInDays int `json:"expires_in_days,omitempty"`
}

// BotTokenCall is the audit line of a call made with a bot token.
type BotTokenCall struct {
	ID         int64     `json:"id"`
	CreatedAt  time.Time `json:"created_at,omitzero"`
	Method     string    `json:"method"`
	Route      string    `json:"route"`
	RepoID     int64     `json:"repo_id,omitempty"`
	PipelineID int64     `json:"pipeline_id,omitempty"`
	// HTTPStatus is the status the call was answered with.
	HTTPStatus int    `json:"http_status"`
	LatencyMS  int64  `json:"latency_ms"`
	IP         string `json:"ip"`
	Reason     string `json:"reason,omitempty"`
}

// BotTokenCallPage is a page of the calls of a bot token, newest first.
// NextCursor asks for the next page; none when this is the last.
type BotTokenCallPage struct {
	Items      []*BotTokenCall `json:"items"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

// BotTokenCallListOptions select a page of calls: Limit at most (100 if 0,
// up to 1000), after Cursor.
type BotTokenCallListOptions struct {
	Cursor string
	Limit  int
}

// Whoami tells who the requests of a client are made by.
type Whoami struct {
	User struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		// AvatarURL is the URL of the user's picture on the forge.
		AvatarURL string `json:"avatar_url,omitempty"`
		// Admin tells whether the user administers the server; false with a bot
		// token.
		Admin bool `json:"admin"`
		// OrgID is the user's own organization.
		OrgID int64 `json:"org_id,omitempty"`
	} `json:"user"`
	// Token is what the client is authenticated by.
	Token WhoamiToken `json:"token"`
	// Bot is the bot token of the client, if any.
	Bot *WhoamiBot `json:"bot,omitempty"`
	// Csrf is the token the web UI sends with its requests; only of a
	// request made with the session of a web browser, never of a client
	// with a token.
	Csrf string `json:"csrf,omitempty"`
}

// WhoamiBot is the bot token of a client; its scopes and its end are those of
// WhoamiToken.
type WhoamiBot struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Prefix is the start of the token.
	Prefix string `json:"prefix"`
	// RepoIDs are the repos the token is restricted to, none for no restriction.
	RepoIDs []int64 `json:"repo_ids"`
}

// WhoamiToken is the token of a client.
type WhoamiToken struct {
	// Kind is session, personal or bot.
	Kind string `json:"kind"`
	// Scopes are those of a bot token; the others may do all their user may.
	Scopes []string `json:"scopes,omitempty"`
	// ExpiresAt is when it ends, RFC 3339 in UTC; empty when it does not.
	ExpiresAt string `json:"expires_at,omitempty"`
}

// PipelineRestartOptions are how to restart a pipeline over /api/v2.
type PipelineRestartOptions struct {
	// FailedOnly restarts only the failed workflows and those depending on
	// them.
	FailedOnly bool `json:"failed_only,omitempty"`
	// Run are steps to run though they passed, of the failed workflows: each by its
	// Ref in the RestartPlan, or for all it fits by its name or as workflow/step.
	Run []string `json:"run,omitempty"`
	// FromStart runs the failed workflows from the start.
	FromStart bool `json:"from_start,omitempty"`
	// PlanKey is the Key of a RestartPlan made with the same Run: the restart does
	// what it told, or answers 409 and nothing.
	PlanKey string `json:"plan_key,omitempty"`
	// Reason is recorded in the audit of a bot token.
	Reason string `json:"reason,omitempty"`
	// IdempotencyKey makes the restart safe to send again: within an hour, the
	// same key answers with the pipeline the first restart made. The client makes
	// one if it is empty, and sends a restart whose answer was lost again itself.
	IdempotencyKey string `json:"-"`
}

// PipelineCancelOptions are how to cancel a pipeline over /api/v2.
type PipelineCancelOptions struct {
	// Reason is recorded in the audit of a bot token.
	Reason string `json:"reason,omitempty"`
	// Again stops the after of steps and the finalizers a canceled pipeline still runs.
	Again bool `json:"again,omitempty"`
}

// Whoami tells who the requests of the client are made by.
func (c *client) Whoami() (*Whoami, error) {
	out := new(Whoami)
	return out, c.get(fmt.Sprintf(pathWhoami, c.addr), out)
}

// BotTokenList lists a page of the bot tokens of the user.
func (c *client) BotTokenList(opt BotTokenListOptions) (*BotTokenPage, error) {
	query := url.Values{}
	if opt.All {
		query.Set("all", "true")
	}
	if opt.Cursor != "" {
		query.Set("cursor", opt.Cursor)
	}
	if opt.Limit > 0 {
		query.Set("limit", strconv.Itoa(opt.Limit))
	}
	out := new(BotTokenPage)
	return out, c.get(withQuery(fmt.Sprintf(pathBotTokens, c.addr), query), out)
}

// BotTokenCreate creates a bot token of the user.
func (c *client) BotTokenCreate(opt BotTokenCreateOptions) (*BotTokenCreated, error) {
	out := new(BotTokenCreated)
	return out, c.post(fmt.Sprintf(pathBotTokens, c.addr), opt, out)
}

// BotTokenRenew makes a bot token in place of another of the user, with its
// name, scopes and repos.
func (c *client) BotTokenRenew(id int64, opt BotTokenRenewOptions) (*BotTokenCreated, error) {
	out := new(BotTokenCreated)
	return out, c.post(fmt.Sprintf(pathBotTokenRenew, c.addr, id), opt, out)
}

// BotTokenRevoke revokes a bot token.
func (c *client) BotTokenRevoke(id int64) error {
	return c.delete(fmt.Sprintf(pathBotToken, c.addr, id))
}

// BotTokenCalls lists a page of the latest calls made with a bot token,
// newest first.
func (c *client) BotTokenCalls(id int64, opt BotTokenCallListOptions) (*BotTokenCallPage, error) {
	query := url.Values{}
	if opt.Cursor != "" {
		query.Set("cursor", opt.Cursor)
	}
	if opt.Limit > 0 {
		query.Set("limit", strconv.Itoa(opt.Limit))
	}
	out := new(BotTokenCallPage)
	return out, c.get(withQuery(fmt.Sprintf(pathBotTokenCalls, c.addr, id), query), out)
}

// PipelineRestart restarts the pipeline with the id over /api/v2, and
// returns the pipeline it made.
func (c *client) PipelineRestart(pipelineID int64, opt PipelineRestartOptions) (*PipelineSummary, error) {
	out := new(PipelineSummary)
	return out, c.start(fmt.Sprintf(pathPipelineRestart, c.addr, pipelineID), opt.IdempotencyKey, opt, out)
}

// PipelineCancel cancels the pipeline with the id over /api/v2, and returns
// it canceled.
func (c *client) PipelineCancel(pipelineID int64, opt PipelineCancelOptions) (*PipelineSummary, error) {
	out := new(PipelineSummary)
	return out, c.post(fmt.Sprintf(pathPipelineCancel, c.addr, pipelineID), opt, out)
}

// withQuery is the uri with the query, if any.
func withQuery(uri string, query url.Values) string {
	if len(query) == 0 {
		return uri
	}
	return uri + "?" + query.Encode()
}
