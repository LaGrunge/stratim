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

package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// orgPerms are what users may do in organizations, by login.
type orgPerms map[string]*model.OrgPerm

func (p orgPerms) Get(_ context.Context, _ forge.Forge, u *model.User, _ string) (*model.OrgPerm, error) {
	return p[u.Login], nil
}

func (p orgPerms) Known(u *model.User, _ string) (*model.OrgPerm, time.Time, bool) {
	return p[u.Login], time.Now(), true
}

// TestSettingsRights: who reads and who changes the settings of each level. What
// one may not see is not there; what one may see and not change is forbidden.
func TestSettingsRights(t *testing.T) {
	env := newBotRouterEnv(t)
	org := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(org))
	env.mine.OrgID = org.ID
	require.NoError(t, env.store.UpdateRepo(env.mine))

	headers := map[string]http.Header{"nobody": nil}
	perms := make(orgPerms)
	server.Config.Services.Membership = perms
	for i, name := range []string{"stranger", "reader", "writer", "repo admin", "member", "org admin", "server admin"} {
		user := &model.User{Login: name, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint(100 + i)), Hash: name, Admin: name == "server admin", Expiry: time.Now().Add(time.Hour).Unix()}
		require.NoError(t, env.store.CreateUser(user))
		perm := &model.Perm{UserID: user.ID, RepoID: env.mine.ID, Synced: time.Now().Unix()}
		switch name {
		case "reader":
			perm.Pull = true
		case "writer":
			perm.Pull, perm.Push = true, true
		case "repo admin":
			perm.Pull, perm.Push, perm.Admin = true, true, true
		case "member":
			perms[name] = &model.OrgPerm{Member: true}
		case "org admin":
			perms[name] = &model.OrgPerm{Member: true, Admin: true}
		}
		require.NoError(t, env.store.PermUpsert(perm))
		headers[name] = personalAuth(t, user)
	}
	// an admin's bot token, which changes nothing all the same
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix()}))
	headers["bot"] = http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}

	repo, ofOrg := fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID), fmt.Sprintf("/api/v2/orgs/%d/settings", org.ID)
	type codes struct{ get, patch int }
	for name, want := range map[string]map[string]codes{
		"nobody":       {repo: {401, 401}, ofOrg: {401, 401}},
		"stranger":     {repo: {404, 404}, ofOrg: {404, 404}},
		"reader":       {repo: {200, 403}, ofOrg: {404, 404}},
		"writer":       {repo: {200, 403}, ofOrg: {404, 404}},
		"repo admin":   {repo: {200, 200}, ofOrg: {404, 404}},
		"member":       {repo: {404, 404}, ofOrg: {200, 403}},
		"org admin":    {repo: {404, 404}, ofOrg: {200, 200}},
		"server admin": {repo: {200, 200}, ofOrg: {200, 200}},
		"bot":          {repo: {200, 403}, ofOrg: {403, 403}},
	} {
		for path, want := range want {
			w := env.do(http.MethodGet, path, headers[name])
			assert.Equal(t, want.get, w.Code, "%s reads %s: %s", name, path, w.Body)
			if w.Code == http.StatusOK {
				assert.Contains(t, w.Body.String(), fmt.Sprintf(`"can_change":%t`, want.patch == http.StatusOK), "%s of %s", name, path)
			}
			w = env.doBody(http.MethodPatch, path, `{"review_before_merge":"required"}`, headers[name])
			assert.Equal(t, want.patch, w.Code, "%s changes %s: %s", name, path, w.Body)
		}
	}
	for _, path := range []string{"/api/v2/repos/1000/settings", "/api/v2/orgs/1000/settings"} {
		for _, method := range []string{http.MethodGet, http.MethodPatch} {
			assert.Equal(t, http.StatusNotFound, env.doBody(method, path, "{}", headers["server admin"]).Code, path)
			assert.Equal(t, http.StatusBadRequest, env.doBody(method, strings.Replace(path, "1000", "x", 1), "{}", headers["server admin"]).Code, path)
		}
	}
}

// TestSettingsAPI: the settings of a level tell where each comes from; what
// cannot be is refused, and changes nothing.
func TestSettingsAPI(t *testing.T) {
	env := newBotRouterEnv(t)
	org := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(org))
	env.mine.OrgID = org.ID
	require.NoError(t, env.store.UpdateRepo(env.mine))
	admin := &model.User{Login: "root", ForgeRemoteID: "9", Hash: "root", Admin: true}
	require.NoError(t, env.store.CreateUser(admin))
	auth := personalAuth(t, admin)
	repo, ofOrg := fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID), fmt.Sprintf("/api/v2/orgs/%d/settings", org.ID)
	call := func(method, path, body string) view.SettingsView {
		t.Helper()
		w := env.doBody(method, path, body, auth)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got view.SettingsView
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}
	setting := func(value, inherited string, own *string, from model.SettingsSource) view.SettingsValues {
		return view.SettingsValues{ReviewBeforeMerge: view.SettingValue{
			Value: value, From: string(from.Level), FromID: from.ID, FromName: from.Name, Own: own, Inherited: inherited,
		}}
	}
	ofDefault := model.SettingsSource{Level: model.SettingsDefault}
	byOrg := model.SettingsSource{Level: model.SettingsOrg, ID: org.ID, Name: "acme"}
	byRepo := model.SettingsSource{Level: model.SettingsRepo, ID: env.mine.ID, Name: "owner/mine"}
	const free, asks = `{"review_before_merge":"not_required"}`, `{"review_before_merge":"required"}`

	assert.Equal(t, view.SettingsView{
		Level: "repo", ID: env.mine.ID, Name: "owner/mine", CanChange: true, Settings: setting("required", "required", nil, ofDefault),
	}, call(http.MethodGet, repo, ""))
	assert.Equal(t, view.SettingsView{
		Level: "org", ID: org.ID, Name: "acme", CanChange: true, Settings: setting("not_required", "required", new("not_required"), byOrg),
	}, call(http.MethodPatch, ofOrg, free))
	assert.Equal(t, setting("not_required", "not_required", nil, byOrg), call(http.MethodGet, repo, "").Settings)
	own := setting("required", "not_required", new("required"), byRepo)
	assert.Equal(t, own, call(http.MethodPatch, repo, asks).Settings)
	assert.Equal(t, own, call(http.MethodPatch, repo, `{}`).Settings, "what is not given stays")

	for _, body := range []string{
		"", "null", "[]", "{", `"x"`, `{"review_before_merge":"never"}`, `{"review_before_merge":true}`,
		`{"reviews":"required"}`, `{"review_before_merge":"required","reviews":1}`,
		`{"review_before_merge":"required","x":"` + strings.Repeat("x", 70<<10) + `"}`,
	} {
		w := env.doBody(http.MethodPatch, repo, body, auth)
		assert.Equal(t, http.StatusBadRequest, w.Code, "%.60s", body)
		assert.Contains(t, w.Body.String(), `"code":"invalid_request"`)
	}
	assert.Equal(t, own, call(http.MethodGet, repo, "").Settings, "nothing of what was refused")
	assert.Equal(t, setting("not_required", "not_required", nil, byOrg), call(http.MethodPatch, repo, `{"review_before_merge":null}`).Settings)

	text, isError := env.mcpTool(t, "/api/v2/mcp/readonly", env.token(t, allScopes, env.mine.ID), "ci_settings", `{"repo":"owner/mine"}`)
	assert.False(t, isError, text)
	assert.Equal(t, "owner/mine · settings\nreview_before_merge: not_required · set by the org", strings.TrimSpace(text))
}

// TestTrackersAPI: a tracker of the organization makes links wherever a title or a
// branch of its repos is told, and none once the repo turns it off.
func TestTrackersAPI(t *testing.T) {
	env := newBotRouterEnv(t)
	org := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(org))
	env.mine.OrgID = org.ID
	require.NoError(t, env.store.UpdateRepo(env.mine))
	admin := &model.User{Login: "root", ForgeRemoteID: "9", Hash: "root", Admin: true}
	require.NoError(t, env.store.CreateUser(admin))
	auth := personalAuth(t, admin)
	call := func(method, path, body string, code int) string {
		t.Helper()
		w := env.doBody(method, path, body, auth)
		require.Equal(t, code, w.Code, w.Body.String())
		return w.Body.String()
	}
	repo, ofOrg := fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID), fmt.Sprintf("/api/v2/orgs/%d/settings", org.ID)
	const tracker = `{"url":"https://jira.example.com/browse/{key}"}`
	const link = `"tickets":[{"key":"ABC-12","url":"https://jira.example.com/browse/ABC-12"}]`

	p := &model.Pipeline{
		RepoID: env.mine.ID, Number: 2, Status: model.StatusSuccess, Event: model.EventPull, PullRequest: "5", Commit: "c",
		Title: "Sort", Branch: "main", Refspec: "feat/abc-12:main",
	}
	require.NoError(t, env.store.CreatePipeline(p))
	_, _, err := env.store.PullApply(env.mine, 5, 0, func(row *model.Pull) bool {
		row.State, row.Title, row.HeadRef, row.HeadSHA = model.PullMerged, "Sort", "feat/abc-12", "c"
		return true
	}, nil)
	require.NoError(t, err)
	// of this one only its pipeline is known
	require.NoError(t, env.store.CreatePipeline(&model.Pipeline{
		RepoID: env.mine.ID, Number: 3, Status: model.StatusSuccess, Event: model.EventPull, PullRequest: "7", Commit: "e",
		Title: "ABC-12 Sort", Branch: "main", Refspec: "feat/sort:main",
	}))
	places := []string{
		"/api/v2/pulls/owner/mine/7",
		fmt.Sprintf("/api/v2/pipelines/%d", p.ID), fmt.Sprintf("/api/v2/pipelines?repo=%d&number=2", env.mine.ID), "/api/v2/pulls/owner/mine/5",
	}
	for _, path := range places {
		assert.NotContains(t, call(http.MethodGet, path, "", http.StatusOK), "tickets", path)
	}

	call(http.MethodPatch, ofOrg, `{"trackers":{"ABC":`+tracker+`}}`, http.StatusOK)
	// the list tells what was found as the pull request was written
	_, _, err = env.store.PullApply(env.mine, 6, 0, func(row *model.Pull) bool {
		row.State, row.Title, row.HeadSHA = model.PullOpen, "Sort", "d"
		row.Tickets = []model.Ticket{{Key: "ABC-12", URL: "https://jira.example.com/browse/ABC-12"}}
		return true
	}, nil)
	require.NoError(t, err)
	at := time.Now().Unix()
	_, err = env.store.PullSyncSave(env.mine, &model.PullSync{SeededAt: at, ListSyncedAt: at})
	require.NoError(t, err)
	assert.Contains(t, call(http.MethodGet, fmt.Sprintf("/api/v2/pulls?repo=%d", env.mine.ID), "", http.StatusOK), link)
	for _, path := range places {
		assert.Contains(t, call(http.MethodGet, path, "", http.StatusOK), link, "%s, also of one merged before", path)
	}
	token := env.token(t, allScopes, env.mine.ID)
	text, isError := env.mcpTool(t, "/api/v2/mcp/readonly", token, "ci_status", `{"repo":"owner/mine","pr":"5"}`)
	assert.False(t, isError, text)
	assert.Contains(t, text, "\ntickets ABC-12 https://jira.example.com/browse/ABC-12\n")
	text, _ = env.mcpTool(t, "/api/v2/mcp/readonly", token, "ci_settings", `{"repo":"owner/mine"}`)
	assert.Contains(t, text, "\ntrackers ABC: https://jira.example.com/browse/{key} · set by the org")

	from := fmt.Sprintf(`"from":"org","from_id":%d,"from_name":"acme"`, org.ID)
	assert.Contains(t, call(http.MethodGet, repo, "", http.StatusOK), `"trackers":{"ABC":{"value":`+tracker+`,`+from+`,"inherited":`+tracker+`}}`)
	own := fmt.Sprintf(`"trackers":{"ABC":{"value":{"off":true},"from":"repo","from_id":%d,"from_name":"owner/mine","own":{"off":true},"inherited":%s}}`, env.mine.ID, tracker)
	assert.Contains(t, call(http.MethodPatch, repo, `{"trackers":{"ABC":{"off":true}}}`, http.StatusOK), own)
	for _, path := range places {
		assert.NotContains(t, call(http.MethodGet, path, "", http.StatusOK), "tickets", path)
	}
	text, _ = env.mcpTool(t, "/api/v2/mcp/readonly", token, "ci_settings", `{"repo":"owner/mine"}`)
	assert.Contains(t, text, "\ntrackers ABC: off · set by the repo")

	call(http.MethodPatch, ofOrg, `{"trackers":{"ABC":{"off":true}}}`, http.StatusOK)
	assert.Contains(t, call(http.MethodPatch, repo, `{"trackers":{"ABC":null}}`, http.StatusOK), `"trackers":{"ABC":{"value":{"off":true},`+from+`}}`, "off is no tracker to inherit")
	assert.Contains(t, call(http.MethodPatch, repo, `{"trackers":{"ABC":{"off":true}}}`, http.StatusOK), `"own":{"off":true}}}`)
	call(http.MethodPatch, ofOrg, `{"trackers":{"ABC":`+tracker+`}}`, http.StatusOK)

	many := make(map[string]any)
	for i := range model.MaxTrackers {
		many[fmt.Sprintf("P%d", i)] = map[string]bool{"off": true}
	}
	body, err := json.Marshal(map[string]any{"trackers": many})
	require.NoError(t, err)
	assert.Contains(t, call(http.MethodPatch, repo, string(body), http.StatusBadRequest), "trackers: want 50 at most", "with the one there")
	assert.Contains(t, call(http.MethodPatch, repo, `{"trackers":{"DOC":{"url":"javascript:{key}"}}}`, http.StatusBadRequest), `"code":"invalid_request"`)
	assert.Contains(t, call(http.MethodGet, repo, "", http.StatusOK), own, "nothing of what was refused")
}
