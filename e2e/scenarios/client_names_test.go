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

package scenarios

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// TestClientNames: the Go client reaches the one it names, not another of a like name.
func TestClientNames(t *testing.T) {
	env := setup.StartServer(t.Context(), t, nil)
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo.ID
	c := woodpecker.NewClient(env.APIURL(t), oauth2.NewClient(t.Context(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: env.OwnerToken(t)})))

	const name, twin = "a+b/c", "a b/c"
	for _, n := range []string{name, twin} {
		_, err := c.SecretCreate(repo, &woodpecker.Secret{Name: n, Value: "x", Note: n, Events: []string{"push"}})
		require.NoError(t, err)
	}
	got, err := c.Secret(repo, name)
	require.NoError(t, err)
	assert.Equal(t, name, got.Name)

	_, err = c.SecretUpdate(repo, &woodpecker.Secret{Name: name, Note: "changed"})
	require.NoError(t, err)
	for n, note := range map[string]string{name: "changed", twin: twin} {
		got, err = c.Secret(repo, n)
		require.NoError(t, err)
		assert.Equal(t, note, got.Note)
	}

	require.NoError(t, c.SecretDelete(repo, name))
	_, err = c.Secret(repo, name)
	assert.Error(t, err)
	got, err = c.Secret(repo, twin)
	require.NoError(t, err)
	assert.Equal(t, twin, got.Name)
}
