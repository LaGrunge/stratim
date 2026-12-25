// Copyright 2026 Woodpecker Authors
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

package setup

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestForgeUnknownType(t *testing.T) {
	t.Parallel()
	_, err := Forge(&model.Forge{Type: model.ForgeType("nope")})
	assert.Error(t, err)
}

func TestForgeBitbucket(t *testing.T) {
	t.Parallel()
	// bitbucket needs no URL, so it constructs successfully
	f, err := Forge(&model.Forge{
		ID:                1,
		Type:              model.ForgeTypeBitbucket,
		OAuthClientID:     "id",
		OAuthClientSecret: "secret",
	})
	require.NoError(t, err)
	assert.NotNil(t, f)
}

func TestForgeGitHub(t *testing.T) {
	t.Parallel()
	f, err := Forge(&model.Forge{
		ID:   1,
		Type: model.ForgeTypeGithub,
		URL:  "https://github.com",
	})
	require.NoError(t, err)
	assert.NotNil(t, f)
}

func TestForgeGiteaRequiresURL(t *testing.T) {
	t.Parallel()
	_, err := Forge(&model.Forge{Type: model.ForgeTypeGitea, URL: ""})
	assert.Error(t, err)
}

func TestForgeForgejoRequiresURL(t *testing.T) {
	t.Parallel()
	_, err := Forge(&model.Forge{Type: model.ForgeTypeForgejo, URL: ""})
	assert.Error(t, err)
}

func TestForgeBitbucketDatacenterMissingOptions(t *testing.T) {
	t.Parallel()

	t.Run("missing git-username", func(t *testing.T) {
		t.Parallel()
		_, err := Forge(&model.Forge{
			Type:              model.ForgeTypeBitbucketDatacenter,
			AdditionalOptions: make(map[string]any),
		})
		assert.Error(t, err)
	})

	t.Run("missing git-password", func(t *testing.T) {
		t.Parallel()
		_, err := Forge(&model.Forge{
			Type:              model.ForgeTypeBitbucketDatacenter,
			AdditionalOptions: map[string]any{"git-username": "u"},
		})
		assert.Error(t, err)
	})

	t.Run("missing oauth-enable-project-admin-scope", func(t *testing.T) {
		t.Parallel()
		_, err := Forge(&model.Forge{
			Type: model.ForgeTypeBitbucketDatacenter,
			AdditionalOptions: map[string]any{
				"git-username": "u",
				"git-password": "p",
			},
		})
		assert.Error(t, err)
	})
}

func TestForgeAddonMissingExecutable(t *testing.T) {
	t.Parallel()
	_, err := Forge(&model.Forge{
		Type:              model.ForgeTypeAddon,
		AdditionalOptions: make(map[string]any),
	})
	assert.Error(t, err)
}

func TestURL(t *testing.T) {
	t.Parallel()
	const github, gitea = model.ForgeTypeGithub, model.ForgeTypeGitea
	for _, tt := range []struct {
		of          model.ForgeType
		typed, want string // none is refused
	}{
		{github, "https://github.com", "https://github.com"},
		{github, " GitHub.com/ ", "https://github.com"},
		{github, "www.github.com", "https://github.com"},
		{github, "http://github.com", "https://github.com"},
		{github, "HTTPS://WWW.GitHub.com//", "https://github.com"},
		{github, "github.com/acme", ""},
		{github, "https://ghe.example.com/", "https://ghe.example.com"},
		{model.ForgeTypeGitlab, "http://gitlab.com", "https://gitlab.com"},
		{gitea, "git.example.com:3000/Sub/", "https://git.example.com:3000/Sub"},
		{gitea, "http://Git.example.com", "http://git.example.com"},
		{gitea, "http://[::1]:3000", "http://[::1]:3000"},
		{gitea, "http.example.com", "https://http.example.com"},
		{gitea, "", ""},
		{gitea, "ftp://git.example.com", ""},
		{gitea, "https:/x", ""},
		{gitea, "https:x", ""},
		{gitea, "https://", ""},
		{gitea, "https://https://", ""},
		{gitea, "https://https://git.example.com", ""},
		{gitea, "http://ftp://git.example.com", ""},
		{gitea, "https://a b.example.com", ""},
		{gitea, "https://git.example.com/a b", ""},
		{gitea, "https://u:p@git.example.com", ""},
		{gitea, "https://git.example.com?a=1", ""},
		{gitea, "https://git.example.com/#a", ""},
		{gitea, "https://git.example.com//a", ""},
		{model.ForgeTypeBitbucket, "", "https://bitbucket.org"},
		{model.ForgeTypeBitbucket, "bitbucket.org", "https://bitbucket.org"},
		{model.ForgeTypeBitbucket, "https://git.example.com", ""},
	} {
		is, err := URL(tt.of, tt.typed)
		assert.Equal(t, tt.want, is, tt.typed)
		assert.Equal(t, tt.want == "", err != nil, tt.typed)
		if err == nil {
			again, err := URL(tt.of, is)
			assert.NoError(t, err)
			assert.Equal(t, is, again, "it stays as it is stored")
		}
	}

	_, err := URL(github, "github.com/acme")
	assert.ErrorContains(t, err, "https://github.com")
	is, err := URL(model.ForgeTypeAddon, "")
	assert.NoError(t, err)
	assert.Empty(t, is)
	is, err = OAuthHost(gitea, " ")
	assert.NoError(t, err)
	assert.Empty(t, is)
	_, err = OAuthHost(gitea, "ftp://x")
	assert.Error(t, err)
}

func TestCheck(t *testing.T) {
	t.Parallel()
	assert.NoError(t, Check(&model.Forge{Type: model.ForgeTypeGitea, URL: "https://git.invalid"}), "nobody is asked")
	assert.Error(t, Check(&model.Forge{Type: model.ForgeTypeBitbucketDatacenter, URL: "https://git.invalid"}))
	assert.Error(t, Check(&model.Forge{Type: "nope"}))
	addon := func(program string) *model.Forge {
		return &model.Forge{Type: model.ForgeTypeAddon, AdditionalOptions: map[string]any{"executable": program}}
	}
	assert.NoError(t, Check(addon("sh")))
	assert.Error(t, Check(addon("/no/such/addon")))
	assert.Error(t, Check(addon("")))
}
