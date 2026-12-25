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
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
)

// open asks for the path of /api/v2 as a browser does, or with another Accept.
func (env *outputsV2Env) visit(t *testing.T, path, accept string, loggedIn bool) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.srv.URL+"/api/v2/"+path, nil)
	require.NoError(t, err)
	req.Header.Set("Accept", accept)
	if loggedIn {
		req.Header.Set("X-Test-User", "1")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(body)
}

const browserAccepts = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

func TestDownloadLogin(t *testing.T) {
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprint("public ", public), func(t *testing.T) {
			env := newOutputsV2Env(t, public)
			require.NoError(t, env.store.ForgeCreate(&model.Forge{Type: model.ForgeTypeGithub, URL: "https://github.com"}))
			for _, step := range []*model.Step{env.theirs, env.open} {
				env.keep(t, step, "logs", time.Hour, "dir/a.log")
			}
			file := func(id int64, rest string) string { return fmt.Sprintf("steps/%d/outputs/%s", id, rest) }

			// the page is the same whether there is such a file or not
			resp, there := env.visit(t, file(env.theirs.ID, "logs/files/dir/a.log"), browserAccepts, false) //nolint:bodyclose // visit closes it
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
			assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
			assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "default-src 'none'")
			assert.Contains(t, there, "Log in to download")
			assert.Contains(t, there, "<bdi>a.log</bdi>")
			assert.Contains(t, there, "Log in with github.com</a>")
			for _, path := range []string{file(env.theirs.ID, "logs/files/other/a.log"), file(env.theirs.ID, "none/files/dir/a.log"), file(9999, "logs/files/dir/a.log")} {
				resp, page := env.visit(t, path, browserAccepts, false) //nolint:bodyclose // visit closes it
				assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
				back := func(path string) string { return url.QueryEscape("/api/v2/" + path) }
				assert.Equal(t, strings.ReplaceAll(there, back(file(env.theirs.ID, "logs/files/dir/a.log")), back(path)), page)
			}

			// a public one, if those are for anybody, is given or told to be missing
			for path, want := range map[string]int{file(env.open.ID, "logs/files/dir/a.log"): http.StatusOK, file(env.open.ID, "logs/files/none"): http.StatusNotFound} {
				if !public {
					want = http.StatusUnauthorized
				}
				resp, _ := env.visit(t, path, browserAccepts, false) //nolint:bodyclose // visit closes it
				assert.Equal(t, want, resp.StatusCode)
				assert.Equal(t, !public, strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html"))
			}

			// scripts, and lists of files, are answered as ever
			none := map[bool]int{false: http.StatusUnauthorized, true: http.StatusNotFound}[public]
			for _, accept := range []string{"*/*", "application/json", ""} {
				resp, body := env.visit(t, file(env.theirs.ID, "logs/files/dir/a.log"), accept, false) //nolint:bodyclose // visit closes it
				assert.Equal(t, none, resp.StatusCode)
				assert.True(t, strings.HasPrefix(body, `{"error":`), body)
			}
			resp, body := env.visit(t, file(env.theirs.ID, "logs"), browserAccepts, false) //nolint:bodyclose // visit closes it
			assert.Equal(t, none, resp.StatusCode)
			assert.True(t, strings.HasPrefix(body, `{"error":`), body)
			// who is logged in and may not read it is told what the API tells
			resp, body = env.visit(t, file(env.theirs.ID, "logs/files/dir/a.log"), browserAccepts, true) //nolint:bodyclose // visit closes it
			assert.Equal(t, http.StatusNotFound, resp.StatusCode)
			assert.True(t, strings.HasPrefix(body, `{"error":`), body)
		})
	}
}

// What a link has for a name is text on the page, of a length to look at.
func TestDownloadLoginNames(t *testing.T) {
	env := newOutputsV2Env(t, false)
	for _, f := range []*model.Forge{
		{Type: model.ForgeTypeGitea, URL: "https://one.example.com"},
		{Type: model.ForgeTypeGitea, URL: "https://two.example.com/git"},
		{Type: model.ForgeTypeAddon},
	} {
		require.NoError(t, env.store.ForgeCreate(f))
	}
	for name, want := range map[string]string{
		"<script>alert(1)</script>": "script&gt;",
		`"onload="x`:                "&#34;onload=&#34;x",
		"a\u202egpj.exe\n":          "a\uFFFDgpj.exe\uFFFD",
		"\xff.log":                  "\uFFFD.log",
		"dir/ü ä+.log":              "ü ä&#43;.log",
		strings.Repeat("я", 300):    strings.Repeat("я", maxFileNameShown) + "…",
	} {
		_, page := env.visit(t, "steps/1/outputs/logs/files/"+url.PathEscape(name), browserAccepts, false) //nolint:bodyclose // visit closes it
		assert.Contains(t, page, "<bdi>"+want+"</bdi>")
		assert.NotContains(t, page, "<script")
	}
	_, page := env.visit(t, "steps/1/outputs/logs/files/a", browserAccepts, false) //nolint:bodyclose // visit closes it
	for _, name := range []string{"one.example.com", "two.example.com", "forge 3"} {
		assert.Contains(t, page, "Log in with "+name)
	}
}

var loginLink = regexp.MustCompile(`<a href="([^"]+)"`)

// The login a page of a file leads to ends at that file.
func TestDownloadLoginLeadsBack(t *testing.T) {
	for _, root := range []string{"", "/ci"} {
		t.Run("root "+root, func(t *testing.T) {
			s := newTestStore(t)
			was := server.Config
			t.Cleanup(func() { server.Config = was })
			server.Config.Server.RootPath = root
			server.Config.Server.JWTSecret = "secret"
			server.Config.Server.SessionExpires = time.Hour
			server.Config.Permissions.Open = true
			server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
			server.Config.Permissions.Admins = permissions.NewAdmins(nil)
			require.NoError(t, s.ForgeCreate(&model.Forge{Type: model.ForgeTypeGithub}))

			manager := manager_mocks.NewMockManager(t)
			server.Config.Services.Manager = manager
			forge := forge_mocks.NewMockForge(t)
			manager.On("ForgeAsSet", int64(1)).Return(forge, &model.Forge{ID: 1, Type: model.ForgeTypeGithub}, nil)
			forge.On("Repos", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
			forge.EXPECT().Login(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *forge_types.OAuthRequest) (*model.User, string, error) {
				if r.Code == "" {
					return nil, "https://forge.example.com/?" + url.Values{"state": {r.State}}.Encode(), nil
				}
				return &model.User{Login: "me", ForgeRemoteID: "1"}, "", nil
			})

			e := gin.New()
			e.UseRawPath = true
			e.Use(func(c *gin.Context) { c.Set("store", s) })
			e.GET(root+"/authorize", HandleAuth)
			e.GET(root+"/api/v2/steps/:step_id/outputs/:output/files/*path", OutputFileReader(false))
			get := func(address string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
				r.Header.Set("Accept", browserAccepts)
				e.ServeHTTP(w, r)
				return w
			}
			login := func(address string) string {
				w := get(address)
				require.Equal(t, http.StatusSeeOther, w.Code)
				to, err := url.Parse(w.Header().Get("Location"))
				require.NoError(t, err)
				require.Equal(t, "forge.example.com", to.Host)
				// what the forge is asked with is not asked for again
				w = get(root + "/authorize?" + url.Values{"code": {"1"}, "state": {to.Query().Get("state")}, "return_to": {root + "/elsewhere"}}.Encode())
				require.Equal(t, http.StatusSeeOther, w.Code)
				require.Contains(t, w.Header().Get("Set-Cookie"), "user_sess=")
				return w.Header().Get("Location")
			}

			long := strings.TrimSuffix(strings.Repeat(url.PathEscape("я")+"/", 330), "/")
			for asked, want := range map[string]string{
				"/api/v2/steps/7/outputs/cores/files/build/core.4711":               "",
				"/api/v2/steps/7/outputs/cores/files/a%20b%2Bc%25/%D1%8F?attempt=2": "",
				"/api/v2/steps/7/outputs/cores/files/" + long:                       "",
				"/api/v2/steps/7/outputs/cores/files/a?x=1&attempt=2":               "/api/v2/steps/7/outputs/cores/files/a?attempt=2",
			} {
				if want == "" {
					want = asked
				}
				found := loginLink.FindStringSubmatch(get(root + asked).Body.String())
				require.Len(t, found, 2)
				assert.Equal(t, root+want, login(html.UnescapeString(found[1])))
			}
			assert.Equal(t, root+"/", login(root+"/authorize"))
			assert.Equal(t, root+"/", login(root+"/authorize?return_to="+url.QueryEscape("https://evil.example.com/")))
		})
	}
}

func TestReturnTo(t *testing.T) {
	was := server.Config.Server.RootPath
	defer func() { server.Config.Server.RootPath = was }()
	for root, addresses := range map[string]map[string]bool{
		"": {
			"/": true, "/r/a/b/p/1?step=2#x": true, "/a%2F%2Fb": true, "": false, "a": false, "//evil.example.com": false, "///evil.example.com": false,
			`/\evil.example.com`: false, `/\/evil.example.com`: false, "/\t/evil.example.com": false, "/\n/evil.example.com": false, "%20//evil.example.com": false,
			"https://evil.example.com/": false, "https:/evil.example.com": false, "javascript:alert(1)": false, "@evil.example.com": false, "/%zz": false,
			"/" + strings.Repeat("a", maxReturnTo): false,
		},
		"/ci": {"/ci": true, "/ci/": true, "/ci/r": true, "/": false, "/other": false, "/cix": false, "/ci/../other": false, "/ci/%2e%2e/other": false, "//ci/r": false},
	} {
		server.Config.Server.RootPath = root
		for address, own := range addresses {
			want := root + "/"
			if own {
				want = address
			}
			assert.Equal(t, want, returnTo(address), "%q under %q", address, root)
		}
	}
}
