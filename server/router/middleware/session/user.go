// Copyright 2018 Drone.IO Inc.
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

package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

func User(c *gin.Context) *model.User {
	v, ok := c.Get("user")
	if !ok {
		return nil
	}
	u, ok := v.(*model.User)
	if !ok {
		return nil
	}
	return u
}

// sessionKey marks a request authenticated by the session of a web browser.
const sessionKey = "user-session"

const expiresKey = "user-token-expires"

// TokenExpires is when the token the user of a request is authenticated by
// ends, unix seconds; 0 when it does not. A bot token tells its own.
func TokenExpires(c *gin.Context) int64 { return c.GetInt64(expiresKey) }

// BySession tells whether the user of the request was authenticated by the
// session of a web browser, not by a token.
func BySession(c *gin.Context) bool {
	return c.GetBool(sessionKey)
}

// CsrfToken is the token a web browser sends in X-CSRF-TOKEN with every
// request but a GET made with the session of the user.
func CsrfToken(user *model.User) (string, error) {
	t := token.New(token.CsrfToken)
	t.Set("user-id", strconv.FormatInt(user.ID, 10))
	return t.Sign(user.Hash)
}

const (
	authKindUser = "user"
	authKindBot  = "bot"
)

// authFailures counts the requests refused for a token that does not
// authenticate, by kind: user or bot.
var authFailures = newAuthFailures()

func newAuthFailures() *prometheus.CounterVec {
	v := promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "woodpecker",
		Name:      "auth_failures_total",
		Help:      "Requests refused for a token that does not authenticate, by kind: user or bot.",
	}, []string{"kind"})
	// both kinds are told from the start, at 0
	v.WithLabelValues(authKindUser)
	v.WithLabelValues(authKindBot)
	return v
}

// authFailureBurst is how many refused user tokens are logged a minute.
const authFailureBurst = 10

// authFailureSampler keeps the count of the refused user tokens that were
// logged.
var authFailureSampler zerolog.Sampler = &zerolog.BurstSampler{Burst: authFailureBurst, Period: time.Minute}

// OwnTokenRoutes are the routes whose Authorization header carries a token
// of their own, not one of a user: the hooks of the forges and the metrics.
// SetUser lets a request of one through as a guest whatever the header.
type OwnTokenRoutes struct {
	routes map[string]bool
}

// NewOwnTokenRoutes makes the routes with a token of their own: none until
// they are registered.
func NewOwnTokenRoutes() *OwnTokenRoutes {
	return &OwnTokenRoutes{routes: make(map[string]bool)}
}

// Handle registers a route of the group that carries a token of its own.
func (o *OwnTokenRoutes) Handle(g *gin.RouterGroup, method, relativePath string, handlers ...gin.HandlerFunc) {
	o.routes[method+" "+path.Join(g.BasePath(), relativePath)] = true
	g.Handle(method, relativePath, handlers...)
}

// has tells whether the request is of a route with a token of its own.
func (o *OwnTokenRoutes) has(c *gin.Context) bool {
	return o != nil && o.routes[c.Request.Method+" "+c.FullPath()]
}

// LoginRoutes are the routes one logs in or out with, and what the login page
// reads. The pages themselves are no routes.
type LoginRoutes struct {
	own    *OwnTokenRoutes
	routes map[string]bool
}

// NewLoginRoutes makes the routes to log in with: none until they are registered. Those
// of own, which know no user, are as open.
func NewLoginRoutes(own *OwnTokenRoutes) *LoginRoutes {
	return &LoginRoutes{own: own, routes: make(map[string]bool)}
}

// Handle registers a route of the group one logs in or out with.
func (l *LoginRoutes) Handle(g *gin.RouterGroup, method, relativePath string, handlers ...gin.HandlerFunc) {
	l.routes[method+" "+path.Join(g.BasePath(), relativePath)] = true
	g.Handle(method, relativePath, handlers...)
}

// WithoutForge has the request of a user whose forge is deleted go on as that of a
// guest on a route to log in with or with a token of its own, and refuses it with 401 on another.
func (l *LoginRoutes) WithoutForge(c *gin.Context) {
	if route := c.FullPath(); route == "" || l.own.has(c) || l.routes[c.Request.Method+" "+route] {
		for _, key := range []string{"user", sessionKey, expiresKey} {
			c.Set(key, nil)
		}
		c.Next()
		return
	}
	c.Set(botReasonKey, reasonNoForge)
	c.String(http.StatusUnauthorized, msgNoForge)
	c.Abort()
}

// refuseUserToken aborts a request whose Authorization header does not
// authenticate a user with 401, counted and logged without the token.
func refuseUserToken(c *gin.Context, err error) {
	authFailures.WithLabelValues(authKindUser).Inc()
	sampled := log.Logger.Sample(authFailureSampler)
	sampled.Warn().Err(err).
		Str("ip", c.ClientIP()).
		Str("method", c.Request.Method).
		Str("path", c.Request.URL.Path).
		Msg("a user token is refused")
	c.String(http.StatusUnauthorized, msgInvalidUser)
	c.Abort()
}

// errAuthorization refuses an Authorization header that is not one token.
var errAuthorization = errors.New("want one Authorization header with a token")

// errTwoTokens refuses a request with a bot token in its header and an
// Authorization header too.
var errTwoTokens = errors.New("want one of the Authorization and the " + bottoken.Header + " headers")

// userCredential is the Authorization header of a user, or "" when the
// request has none: an HTTP basic credential, which a proxy in front may
// ask for and forward, is never one of the server.
func userCredential(authorization []string) string {
	if len(authorization) != 1 {
		return ""
	}
	scheme, _, _ := strings.Cut(strings.TrimSpace(authorization[0]), " ")
	if strings.EqualFold(scheme, "Basic") {
		return ""
	}
	return authorization[0]
}

// SetUser authenticates the request by its bot token, its personal token or
// the session of a web browser. A request is refused with 401 unless it
// has at most one Authorization header, not along with a bot token header,
// and that header, unless it is an HTTP basic credential, is one token of
// a user or of a bot; one without credentials goes on as a guest. The
// routes of own, which carry a token of their own, go on as a guest
// whatever their Authorization header.
func SetUser(own *OwnTokenRoutes) gin.HandlerFunc {
	return func(c *gin.Context) {
		authorization := c.Request.Header.Values("Authorization")
		exempt := own.has(c)
		if !exempt {
			if len(authorization) > 1 || (len(authorization) == 1 && strings.TrimSpace(authorization[0]) == "") {
				refuseUserToken(c, errAuthorization)
				return
			}
			if _, ok := c.Request.Header[http.CanonicalHeaderKey(bottoken.Header)]; ok && len(authorization) > 0 {
				refuseUserToken(c, errTwoTokens)
				return
			}
		}

		// a bot token is the only credential of a request that carries one
		if raw, found, err := bottoken.FromRequest(c.Request); found {
			setBotUser(c, raw, err)
			return
		}

		credential := userCredential(authorization)
		strict := credential != "" && !exempt

		var user *model.User
		var storeErr error
		secret := func(t *token.Token) (string, error) {
			// the claims are not verified yet: none of them goes to the log
			userID, err := strconv.ParseInt(t.Get("user-id"), 10, 64)
			if err != nil {
				return "", errUserID
			}
			found, err := store.FromContext(c).GetUser(userID)
			if err != nil {
				if !errors.Is(err, types.ErrRecordNotExist) {
					storeErr = err
				}
				return "", err
			}
			// a token signed with no secret proves nothing
			if found.Hash == "" {
				return "", errNoHash
			}
			user = found
			return user.Hash, nil
		}
		var t *token.Token
		var err error
		if credential != "" {
			t, err = parseCredential(credential, secret)
		} else {
			t, err = parseSession(c.Request, secret)
		}
		if storeErr != nil {
			log.Error().Err(storeErr).Msg("cannot get the user of a token")
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		if err != nil && strict {
			refuseUserToken(c, err)
			return
		}
		if err == nil {
			c.Set("user", user)
			c.Set(expiresKey, t.Expires)

			// if this is a session token (ie not the API token)
			// this means the user is accessing with a web browser,
			// so we should implement CSRF protection measures.
			if t.Type == token.SessToken {
				err = token.CheckCsrf(c.Request, func(_ *token.Token) (string, error) {
					return user.Hash, nil
				})
				// if csrf token validation fails, exit immediately
				// with a not authorized error.
				if err != nil {
					c.AbortWithStatus(http.StatusUnauthorized)
					return
				}
				c.Set(sessionKey, true)
			}
		}
		c.Next()
	}
}

// userTokenTypes are the tokens that authenticate a user.
var userTokenTypes = []token.Type{token.UserToken, token.SessToken}

// errNotBearer refuses an Authorization header that is not a bearer token.
var errNotBearer = errors.New("want a Bearer token")

// parseCredential parses the bearer token of an Authorization header.
func parseCredential(credential string, secret token.SecretFunc) (*token.Token, error) {
	scheme, raw, ok := strings.Cut(strings.TrimSpace(credential), " ")
	raw = strings.TrimSpace(raw)
	if !ok || scheme != "Bearer" || raw == "" {
		return nil, errNotBearer
	}
	return token.Parse(userTokenTypes, raw, secret)
}

// parseSession parses the session cookie of a web browser.
func parseSession(r *http.Request, secret token.SecretFunc) (*token.Token, error) {
	cookie, err := r.Cookie("user_sess")
	if err != nil {
		return nil, err
	}
	return token.Parse(userTokenTypes, cookie.Value, secret)
}

// errUserID refuses a token whose user-id is not a number.
var errUserID = errors.New("the token has no user-id")

// errNoHash refuses the token of a user who has no secret to sign it with.
var errNoHash = errors.New("the user has no token secret")

const (
	msgInvalidUser = "invalid token"
	msgNoForge     = "the forge of this login is not on this server any more: log in with another"
)

// MustSession lets through a request made with the session of a web
// browser only: not one made with a personal token or a bot token.
func MustSession() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch {
		case User(c) == nil:
			c.String(http.StatusUnauthorized, "User not authorized")
			c.Abort()
		case !BySession(c):
			c.String(http.StatusForbidden, "only the session of a web browser may do this")
			c.Abort()
		default:
			c.Next()
		}
	}
}

func MustAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := User(c)
		switch {
		case user == nil:
			c.String(http.StatusUnauthorized, "User not authorized")
			c.Abort()
		case !user.Admin:
			c.String(http.StatusForbidden, "User not authorized")
			c.Abort()
		default:
			c.Next()
		}
	}
}

func MustRepoAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := User(c)
		perm := Perm(c)
		switch {
		case user == nil:
			c.String(http.StatusUnauthorized, "User not authorized")
			c.Abort()
		case !perm.Admin:
			c.String(http.StatusForbidden, "User not authorized")
			c.Abort()
		default:
			c.Next()
		}
	}
}

func MustUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := User(c)
		switch user {
		case nil:
			c.String(http.StatusUnauthorized, "User not authorized")
			c.Abort()
		default:
			c.Next()
		}
	}
}

// OrgPerm is what the user may do in the organization: all in their own, and an
// admin of the server in every one; else what its forge tells.
func OrgPerm(ctx context.Context, user *model.User, org *model.Org) (*model.OrgPerm, error) {
	return perm.InOrg(user, org, func() (*model.OrgPerm, error) {
		_forge, err := server.Config.Services.Manager.ForgeFromUser(user)
		if err != nil {
			return nil, fmt.Errorf("get the forge of the user: %w", err)
		}
		return server.Config.Services.Membership.Get(ctx, _forge, user, org.Name)
	})
}

func MustOrgMember(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		user := User(c)
		if user == nil {
			c.String(http.StatusUnauthorized, "User not authorized")
			c.Abort()
			return
		}

		org := Org(c)
		if org == nil {
			c.String(http.StatusBadRequest, "Organization not loaded")
			c.Abort()
			return
		}

		perm, err := OrgPerm(c, user, org)
		if err != nil {
			log.Error().Err(err).Msg("failed to check membership")
			c.String(http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError))
			c.Abort()
			return
		}

		if (!admin && !perm.Member) || (admin && !perm.Admin) {
			c.String(http.StatusForbidden, "user not authorized")
			c.Abort()
			return
		}

		c.Next()
	}
}
