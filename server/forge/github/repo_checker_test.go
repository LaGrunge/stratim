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

package github

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
)

// checkedClient is a client of a fake GitHub that answers the calls by method and path,
// and keeps the bodies of those that change something.
func checkedClient(t *testing.T, answers map[string]string, status int) (c *client, sent *[]string) {
	t.Helper()
	sent = new([]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := r.Method + " " + r.URL.Path
		answer, ok := answers[call]
		if !ok {
			t.Errorf("an unexpected call: %s", call)
		}
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			*sent = append(*sent, call+" "+strings.TrimSpace(string(body)))
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	return &client{API: srv.URL + "/"}, sent
}

func TestServerHooks(t *testing.T) {
	const list = "GET /repos/acme/engine/hooks"
	hook := func(id int, active, address, events string) string {
		return fmt.Sprintf(`{"id":%d%s,"config":{"url":%q},"events":[%s]}`, id, active, address, events)
	}
	c, _ := checkedClient(t, map[string]string{list: "[" + strings.Join([]string{
		hook(1, `,"active":true`, "https://ci.example.com/chat", `"push"`),
		hook(2, `,"active":true`, "https://ci.example.com/other/api/hook?access_token=x", `"push"`),
		hook(3, `,"active":true`, "https://other.example.com/api/hook", `"push"`),
		hook(4, `,"active":false`, "https://CI.example.com/api/hook?access_token=x", `"push"`),
		hook(5, ``, "https://ci.example.com/api/hook?access_token=y", `"*"`),
	}, ",") + "]"}, http.StatusOK)
	got, err := c.ServerHooks(t.Context(), graphUserModel, graphRepoModel, "https://ci.example.com")
	require.NoError(t, err)
	assert.Equal(t, []*forge_types.Hook{
		{ID: "4", URL: "https://CI.example.com/api/hook?access_token=x", Partial: true},
		{ID: "5", URL: "https://ci.example.com/api/hook?access_token=y", Active: true},
	}, got, "not another tool's, nor another server's of the host")
	got, err = c.ServerHooks(t.Context(), graphUserModel, graphRepoModel, "https://ci.example.com/other")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "2", got[0].ID)

	for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
		c, _ := checkedClient(t, map[string]string{list: `{}`}, status)
		_, err := c.ServerHooks(t.Context(), graphUserModel, graphRepoModel, "https://ci.example.com")
		assert.ErrorIs(t, err, forge_types.ErrHookForbidden, status)
	}
	c, _ = checkedClient(t, map[string]string{list: `{}`}, http.StatusTooManyRequests)
	_, err = c.ServerHooks(t.Context(), graphUserModel, graphRepoModel, "https://ci.example.com")
	assert.ErrorIs(t, err, forge_types.ErrRateLimited)
}

func TestChangeHook(t *testing.T) {
	const create, edit = "POST /repos/acme/engine/hooks", "PATCH /repos/acme/engine/hooks/4"
	answers := map[string]string{create: `{}`, edit: `{}`, edit + "/config": `{}`}
	c, sent := checkedClient(t, answers, http.StatusOK)
	require.NoError(t, c.CreateHook(t.Context(), graphUserModel, graphRepoModel, "https://ci.example.com/api/hook?access_token=x"))
	require.Len(t, *sent, 1, "none is deleted, nor looked for")
	assert.Contains(t, (*sent)[0], `"url":"https://ci.example.com/api/hook?access_token=x"`)

	*sent = nil
	require.NoError(t, c.EditHook(t.Context(), graphUserModel, graphRepoModel, "4", forge_types.HookEdit{URL: "https://new", Activate: true}))
	require.NoError(t, c.EditHook(t.Context(), graphUserModel, graphRepoModel, "4", forge_types.HookEdit{Activate: true}))
	assert.Equal(t, []string{edit + `/config {"url":"https://new"}`, edit + ` {"active":true}`, edit + ` {"active":true}`}, *sent, "nothing else of it")
	assert.Error(t, c.EditHook(t.Context(), graphUserModel, graphRepoModel, "x", forge_types.HookEdit{Activate: true}))

	// one of an archived repo, or without the right to
	c, _ = checkedClient(t, answers, http.StatusForbidden)
	require.ErrorIs(t, c.CreateHook(t.Context(), graphUserModel, graphRepoModel, "https://new"), forge_types.ErrHookForbidden)
	require.ErrorIs(t, c.EditHook(t.Context(), graphUserModel, graphRepoModel, "4", forge_types.HookEdit{URL: "https://new"}), forge_types.ErrHookForbidden)
}
