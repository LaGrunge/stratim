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

package forge_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/forgejo"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/gitea"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/github"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/gitlab"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestRepoAnswers: whether a forge told that a repo is not there for the user, or
// that they have no access, or told nothing of it.
func TestRepoAnswers(t *testing.T) {
	forges := map[string]func(url string) (forge.Forge, error){
		"github":  func(url string) (forge.Forge, error) { return github.New(1, github.Opts{URL: url}) },
		"gitea":   func(url string) (forge.Forge, error) { return gitea.New(1, gitea.Opts{URL: url}) },
		"forgejo": func(url string) (forge.Forge, error) { return forgejo.New(1, forgejo.Opts{URL: url}) },
		"gitlab":  func(url string) (forge.Forge, error) { return gitlab.New(1, gitlab.Opts{URL: url}) },
	}
	for name, create := range forges {
		for _, tt := range []struct {
			code    int
			limited bool
			scopes  string // of the token, as GitHub tells them; "none" for a header without any
			want    error  // nil for no answer
		}{
			{code: http.StatusNotFound, want: types.ErrRepoNotFound},
			{code: http.StatusForbidden}, // a blocked account, a suspended app, an address not allowed, …
			{code: http.StatusNotFound, scopes: "public_repo, user:email"},
			{code: http.StatusNotFound, scopes: "none", want: types.ErrRepoNotFound},
			{code: http.StatusNotFound, scopes: "admin:repo_hook, repo, user:email", want: types.ErrRepoNotFound},
			{code: http.StatusUnauthorized},
			{code: http.StatusBadGateway},
			{code: http.StatusForbidden, limited: true},
		} {
			switch {
			case (tt.limited || tt.scopes != "") && name != "github":
				continue // the others answer a 429, and a 403 to a token without the scope
			case tt.code == http.StatusBadGateway && name == "gitlab":
				continue // its client asks again for seconds
			}
			t.Run(name+" "+http.StatusText(tt.code)+" "+tt.scopes, func(t *testing.T) {
				t.Parallel()
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path == "/api/v1/version" {
						_, _ = w.Write([]byte(`{"version":"11.0.0"}`))
						return
					}
					if tt.limited {
						w.Header().Set("X-RateLimit-Remaining", "0")
					}
					if tt.scopes != "" {
						w.Header().Set("X-OAuth-Scopes", strings.TrimPrefix(tt.scopes, "none"))
					}
					w.WriteHeader(tt.code)
					_, _ = w.Write([]byte(`{"message":"no"}`))
				}))
				t.Cleanup(s.Close)
				f, err := create(s.URL)
				require.NoError(t, err)
				for _, id := range []model.ForgeRemoteID{"5", ""} {
					_, err = f.Repo(t.Context(), &model.User{AccessToken: "t", ForgeRemoteID: "1"}, id, "acme", "engine")
					require.Error(t, err)
					for _, definite := range []error{types.ErrRepoNotFound, types.ErrRepoDenied} {
						assert.Equal(t, errors.Is(tt.want, definite), errors.Is(err, definite), "%q: %s", id, err)
					}
				}
			})
		}
	}
}
