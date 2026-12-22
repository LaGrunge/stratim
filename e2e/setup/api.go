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

package setup

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// APIURL serves the whole router of the server over HTTP, once, as the
// server does: its authentication, its routes and their guards. StopServer
// stops serving it, StartServerAgain serves it again at the same address.
func (env *ServerEnv) APIURL(t *testing.T) string {
	t.Helper()
	env.apiOnce.Do(func() {
		gin.SetMode(gin.TestMode)
		env.loadAPI(t)
		env.serveAPI(t, "127.0.0.1:0")
	})
	return env.apiURL()
}

// loadAPI makes the router of the server as it is now.
func (env *ServerEnv) loadAPI(t *testing.T) {
	t.Helper()
	env.apiHandler = router.Load(http.NotFound,
		middleware.Store(env.Store),
		middleware.WorkflowEnd(env.WorkflowEnd),
		middleware.Inbox(env.Inbox),
		middleware.Stopping(t.Context()),
	)
}

// serveAPI serves the router at addr.
func (env *ServerEnv) serveAPI(t *testing.T, addr string) {
	t.Helper()
	lis, err := net.Listen("tcp", addr)
	require.NoError(t, err, "listen on %s for the API", addr)
	// the requests in flight are waited for when it stops: one that ends
	// after the store closed would write to it, as a bot token's audit row
	var inflight sync.WaitGroup
	handler := env.apiHandler
	counted := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inflight.Add(1)
		defer inflight.Done()
		handler.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: counted, ReadHeaderTimeout: shortTimeout}
	go func() { _ = srv.Serve(lis) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = srv.Close()
			done := make(chan struct{})
			go func() { inflight.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(shortTimeout):
				t.Log("the API stopped with requests still in flight")
			}
		})
	}
	t.Cleanup(stop)

	env.apiMu.Lock()
	defer env.apiMu.Unlock()
	env.apiBase = "http://" + lis.Addr().String()
	env.stopAPI = stop
}

func (env *ServerEnv) apiURL() string {
	env.apiMu.Lock()
	defer env.apiMu.Unlock()
	return env.apiBase
}

// OwnerToken is the personal token of the fixture owner, who is given a
// secret to sign it with.
func (env *ServerEnv) OwnerToken(t *testing.T) string {
	t.Helper()
	return env.ownerSigned(t, token.UserToken)
}

// ownerSigned is a token of the type of the fixture owner, who is given a
// secret to sign it with.
func (env *ServerEnv) ownerSigned(t *testing.T, typ token.Type) string {
	t.Helper()
	owner := env.Fixtures.Owner
	if owner.Hash == "" {
		hash, err := env.Store.UserResetSecret(owner.ID, time.Now().Unix())
		require.NoError(t, err)
		owner.Hash = hash
	}
	tok := token.New(typ)
	tok.Set("user-id", strconv.FormatInt(owner.ID, 10))
	signed, err := tok.Sign(owner.Hash)
	require.NoError(t, err)
	return signed
}

// OwnerClient is a woodpecker-go client of APIURL as the fixture owner.
func (env *ServerEnv) OwnerClient(t *testing.T) woodpecker.Client {
	t.Helper()
	return woodpecker.NewClient(env.APIURL(t), &http.Client{Transport: &bearer{token: env.OwnerToken(t)}})
}

// OwnerBrowserClient is a woodpecker-go client of APIURL as the web
// browser of the fixture owner: its session cookie and its csrf token. It
// makes bot tokens, which a personal token may not.
func (env *ServerEnv) OwnerBrowserClient(t *testing.T) woodpecker.Client {
	t.Helper()
	sess := env.ownerSigned(t, token.SessToken)
	csrf, err := session.CsrfToken(env.Fixtures.Owner)
	require.NoError(t, err)
	return woodpecker.NewClient(env.APIURL(t), &http.Client{Transport: &browser{session: sess, csrf: csrf}})
}

// BotClient is a woodpecker-go client of APIURL with the bot token.
func (env *ServerEnv) BotClient(t *testing.T, secret string) woodpecker.Client {
	t.Helper()
	server := env.APIURL(t)
	transport, err := woodpecker.NewTokenTransport(server, secret, nil)
	require.NoError(t, err)
	return woodpecker.NewClient(server, &http.Client{Transport: transport})
}

// AllowOwner stores the owner's permission on the fixture repo, synced
// now, so that the forge is not asked.
func (env *ServerEnv) AllowOwner(t *testing.T, push bool) {
	t.Helper()
	require.NoError(t, env.Store.PermUpsert(&model.Perm{
		UserID: env.Fixtures.Owner.ID, RepoID: env.Fixtures.Repo.ID, Pull: true, Push: push, Synced: time.Now().Unix(),
	}))
}

type bearer struct{ token string }

func (b *bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

// browser authenticates a request as a web browser does: by the session
// cookie, with the csrf token.
type browser struct{ session, csrf string }

func (b *browser) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.AddCookie(&http.Cookie{Name: "user_sess", Value: b.session})
	req.Header.Set("X-CSRF-TOKEN", b.csrf)
	return http.DefaultTransport.RoundTrip(req)
}
