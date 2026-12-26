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
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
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

func told(t *testing.T, w *httptest.ResponseRecorder) (got view.SettingsChanged) {
	t.Helper()
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), w.Body.String())
	return got
}

// TestSettingsOverrides: which repos of an organization set their own is told of those the
// user sees, with as many reads however many there are.
func TestSettingsOverrides(t *testing.T) {
	env := newBotRouterEnv(t)
	perms := make(orgPerms)
	server.Config.Services.Membership = perms
	org, elsewhere := &model.Org{Name: "acme"}, &model.Org{Name: "elsewhere"}
	require.NoError(t, env.store.OrgCreate(org))
	require.NoError(t, env.store.OrgCreate(elsewhere))
	root, member := env.person(t, "root", true, nil), env.person(t, "member", false, nil)
	perms["member"] = &model.OrgPerm{Member: true}
	add := func(name string, of *model.Org, active bool, settings string) *model.Repo {
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: of.Name, Name: name, FullName: of.Name + "/" + name, OrgID: of.ID, UserID: 99, IsActive: true, ForgeVisibility: model.VisibilityPrivate, IsSCMPrivate: true}
		require.NoError(t, env.store.CreateRepo(repo))
		w := env.doBody(http.MethodPatch, fmt.Sprintf("/api/v2/repos/%d/settings", repo.ID), `{"settings":`+settings+`}`, personalAuth(t, root))
		require.Equal(t, http.StatusOK, w.Code, w.Body)
		repo.IsActive = active
		require.NoError(t, env.store.UpdateRepo(repo))
		return repo
	}
	perm := func(repo *model.Repo, admin bool) {
		require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: member.ID, RepoID: repo.ID, Pull: true, Push: admin, Admin: admin, Synced: time.Now().Unix()}))
	}
	perm(add("two", org, true, `{"timeout_minutes":7,"approval.required_for":"none","visibility":"public","trackers":{"ABC":{"off":true}}}`), true)
	perm(add("one", org, true, `{"timeout_minutes":60,"approval.required_for":"all_events"}`), false)
	perm(add("follows", org, true, `{}`), true)
	add("hidden", org, true, `{"timeout_minutes":9}`)
	add("off", org, false, `{"timeout_minutes":9}`)
	add("another", elsewhere, true, `{"timeout_minutes":9}`)

	path := fmt.Sprintf("/api/v2/orgs/%d/settings/overrides", org.ID)
	lines := func(user *model.User) map[string][]string {
		is := make(map[string][]string)
		for key, of := range tell[view.SettingsOverrides](t, env, path, personalAuth(t, user)).Settings {
			is[key] = []string{fmt.Sprint(len(of.Own), " of ", of.Repos)}
			for _, own := range of.Own {
				require.NotNil(t, own.Changed)
				is[key] = append(is[key], fmt.Sprintf("%s %v %t by %s", own.Repo, own.Value, own.CanChange, own.Changed.By))
			}
		}
		return is
	}
	is := lines(member)
	assert.Equal(t, []string{"2 of 3", "acme/one 60 false by root", "acme/two 7 true by root"}, is["timeout_minutes"], "one set as it is inherited too")
	assert.Equal(t, []string{"1 of 2", "acme/two none true by root"}, is["approval.required_for"], "of those they administer")
	assert.Equal(t, []string{"0 of 3"}, is["accept.pull_requests"])
	assert.NotContains(t, is, "visibility", "no organization sets it")
	assert.NotContains(t, is, "trackers")
	assert.Equal(t, "3 of 4", lines(root)["timeout_minutes"][0])

	queries := datastore.CountQueries(t, env.store)
	asked := func() int {
		lines(root) // what is kept of the user is there then
		queries.Take()
		lines(root)
		return len(queries.Take())
	}
	few := asked()
	for i := range 6 {
		add(fmt.Sprint("more", i), org, true, `{"timeout_minutes":8}`)
	}
	assert.Equal(t, few, asked())

	stranger := env.person(t, "stranger", false, nil)
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, path, personalAuth(t, stranger)).Code)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}).Code)
}

// unsigned takes out who changed each setting.
func unsigned(v view.SettingsView) {
	for key, is := range v.Settings {
		is.Changed = nil
		v.Settings[key] = is
	}
}

// TestSettingsRights: who reads and who changes the settings of each level. What
// one may not see is not there; what one may see and not change is forbidden.
func TestSettingsRights(t *testing.T) {
	env := newBotRouterEnv(t)
	org := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(org))
	env.mine.OrgID = org.ID
	storetest.SetPlace(t, env.store, env.mine)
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
	// an admin's bot token, which changes nothing without the scope settings; with it, see
	// TestSettingsOfSections
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix()}))
	headers["bot"] = http.Header{bottoken.Header: {env.token(t, []model.BotScope{model.BotScopeRead, model.BotScopeRestart}, env.mine.ID)}}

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
				got := told(t, w)
				assert.Equal(t, want.patch == http.StatusOK, got.CanChange, "%s of %s", name, path)
				assert.Equal(t, got.CanChange, got.Version != "", "it changes with what others may not see")
			}
			w = env.doBody(http.MethodPatch, path, `{"settings":{"review_before_merge":"required"}}`, headers[name])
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
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	admin := &model.User{Login: "root", ForgeRemoteID: "9", Hash: "root", Admin: true}
	require.NoError(t, env.store.CreateUser(admin))
	auth := personalAuth(t, admin)
	repo, ofOrg := fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID), fmt.Sprintf("/api/v2/orgs/%d/settings", org.ID)
	call := func(method, path, body string) view.SettingsChanged {
		t.Helper()
		w := env.doBody(method, path, body, auth)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		got := told(t, w)
		unsigned(got.SettingsView)
		return got
	}
	setting := func(value, inherited string, own any, from model.SettingsSource) view.SettingValue {
		return view.SettingValue{Value: value, From: string(from.Level), FromID: from.ID, FromName: from.Name, Own: own, Inherited: inherited, CanChange: true}
	}
	ofDefault := model.SettingsSource{Level: model.SettingsDefault}
	byOrg := model.SettingsSource{Level: model.SettingsOrg, ID: org.ID, Name: "acme"}
	byRepo := model.SettingsSource{Level: model.SettingsRepo, ID: env.mine.ID, Name: "owner/mine"}
	const free, asks = `{"settings":{"review_before_merge":"not_required"}}`, `{"settings":{"review_before_merge":"required"}}`
	const key = "review_before_merge"

	got := call(http.MethodGet, repo, "")
	assert.Equal(t, []any{"repo", env.mine.ID, "owner/mine", true}, []any{got.Level, got.ID, got.Name, got.CanChange})
	assert.Equal(t, setting("required", "required", nil, ofDefault), got.Settings[key])
	got = call(http.MethodPatch, ofOrg, free)
	assert.Equal(t, []any{"org", org.ID, "acme", true}, []any{got.Level, got.ID, got.Name, got.CanChange})
	assert.Equal(t, setting("not_required", "required", "not_required", byOrg), got.Settings[key])
	assert.Equal(t, []view.SettingChange{{Key: key, Was: "required", Is: "not_required", WasFrom: "default", IsFrom: "org"}}, got.Changed)
	assert.Equal(t, setting("not_required", "not_required", nil, byOrg), call(http.MethodGet, repo, "").Settings[key])
	own := setting("required", "not_required", "required", byRepo)
	got = call(http.MethodPatch, repo, asks)
	assert.Equal(t, own, got.Settings[key])
	version := got.Version
	got = call(http.MethodPatch, repo, `{"settings":{}}`)
	assert.Equal(t, own, got.Settings[key], "what is not given stays")
	assert.Empty(t, got.Changed)
	assert.Equal(t, version, got.Version)

	for body, says := range map[string]string{
		"": "", "null": "settings", "[]": "", "{": "", `"x"`: "", `{}`: "settings",
		`{"review_before_merge":"required"}`:                                                        "review_before_merge",
		`{"settings":{"review_before_merge":"required"},"dryrun":true}`:                             "dryrun",
		`{"settings":{"review_before_merge":"never"}}`:                                              "review_before_merge",
		`{"settings":{"review_before_merge":true}}`:                                                 "review_before_merge",
		`{"settings":{"reviews":"required"}}`:                                                       "reviews",
		`{"settings":{"review_before_merge":"not_required","reviews":1}}`:                           "reviews",
		`{"settings":{"review_before_merge":"required","x":"` + strings.Repeat("x", 70<<10) + `"}}`: "",
	} {
		w := env.doBody(http.MethodPatch, repo, body, auth)
		assert.Equal(t, http.StatusBadRequest, w.Code, "%.60s", body)
		assert.Contains(t, w.Body.String(), `"code":"invalid_request"`)
		assert.Contains(t, w.Body.String(), says, "%.60s", body)
	}
	assert.Equal(t, own, call(http.MethodGet, repo, "").Settings[key], "nothing of what was refused")

	// tried, nothing is written
	inherits := `{"settings":{"review_before_merge":null},"version":"` + version + `"`
	got = call(http.MethodPatch, repo, inherits+`,"dry_run":true}`)
	assert.True(t, got.DryRun)
	assert.Equal(t, setting("not_required", "not_required", nil, byOrg), got.Settings[key])
	assert.Equal(t, []view.SettingChange{{Key: key, Was: "required", Is: "not_required", WasFrom: "repo", IsFrom: "org"}}, got.Changed)
	assert.Equal(t, version, got.Version, "the one that holds, to make the change with")
	assert.Equal(t, own, call(http.MethodGet, repo, "").Settings[key])
	// of two with one version the second is refused, tried or not, and told what holds now
	got = call(http.MethodPatch, repo, inherits+"}")
	assert.False(t, got.DryRun)
	assert.Equal(t, setting("not_required", "not_required", nil, byOrg), got.Settings[key])
	for _, end := range []string{"}", `,"dry_run":true}`} {
		w := env.doBody(http.MethodPatch, repo, inherits+end, auth)
		require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		var refused struct {
			Error struct {
				Code     string            `json:"code"`
				Settings view.SettingsView `json:"settings"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &refused))
		assert.Equal(t, "conflict", refused.Error.Code)
		assert.Equal(t, "root", refused.Error.Settings.Settings[key].Changed.By, "who was faster")
		unsigned(refused.Error.Settings)
		assert.Equal(t, call(http.MethodGet, repo, "").SettingsView, refused.Error.Settings)
	}

	// set to what was inherited, it is set all the same
	same := call(http.MethodPatch, repo, `{"settings":{"review_before_merge":"not_required"},"dry_run":true}`)
	assert.Equal(t, []view.SettingChange{{Key: key, Was: "not_required", Is: "not_required", WasFrom: "org", IsFrom: "repo"}}, same.Changed)

	text, isError := env.mcpTool(t, "/api/v2/mcp/readonly", env.token(t, allScopes, env.mine.ID), "ci_settings", `{"repo":"owner/mine"}`)
	assert.False(t, isError, text)
	assert.Contains(t, text, "owner/mine · settings\n")
	assert.Contains(t, text, "\nreview_before_merge: not_required · set by the org")
}

// TestTrackersAPI: a tracker of the organization makes links wherever a title or a
// branch of its repos is told, and none once the repo turns it off.
func TestTrackersAPI(t *testing.T) {
	env := newBotRouterEnv(t)
	org := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(org))
	env.mine.OrgID = org.ID
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	admin := &model.User{Login: "root", ForgeRemoteID: "9", Hash: "root", Admin: true}
	require.NoError(t, env.store.CreateUser(admin))
	auth := personalAuth(t, admin)
	call := func(method, path, body string, code int) string {
		t.Helper()
		w := env.doBody(method, path, body, auth)
		require.Equal(t, code, w.Code, w.Body.String())
		return regexp.MustCompile(`,"changed":{[^}]*}`).ReplaceAllString(w.Body.String(), "")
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

	call(http.MethodPatch, ofOrg, `{"settings":{"trackers":{"ABC":`+tracker+`}}}`, http.StatusOK)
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
	assert.Contains(t, call(http.MethodGet, repo, "", http.StatusOK), `"trackers":{"can_change":true,"entries":{"ABC":{"value":`+tracker+`,`+from+`,"inherited":`+tracker+`,"can_change":true}}}`)
	own := fmt.Sprintf(`"trackers":{"can_change":true,"entries":{"ABC":{"value":{"off":true},"from":"repo","from_id":%d,"from_name":"owner/mine","own":{"off":true},"inherited":%s,"can_change":true}}}`, env.mine.ID, tracker)
	assert.Contains(t, call(http.MethodPatch, repo, `{"settings":{"trackers":{"ABC":{"off":true}}}}`, http.StatusOK), own)
	for _, path := range places {
		assert.NotContains(t, call(http.MethodGet, path, "", http.StatusOK), "tickets", path)
	}
	text, _ = env.mcpTool(t, "/api/v2/mcp/readonly", token, "ci_settings", `{"repo":"owner/mine"}`)
	assert.Contains(t, text, "\ntrackers ABC: off · set by the repo")

	call(http.MethodPatch, ofOrg, `{"settings":{"trackers":{"ABC":{"off":true}}}}`, http.StatusOK)
	assert.Contains(t, call(http.MethodPatch, repo, `{"settings":{"trackers":{"ABC":null}}}`, http.StatusOK), `"trackers":{"can_change":true,"entries":{"ABC":{"value":{"off":true},`+from+`,"can_change":true}}}`, "off is no tracker to inherit")
	assert.Contains(t, call(http.MethodPatch, repo, `{"settings":{"trackers":{"ABC":{"off":true}}}}`, http.StatusOK), `"own":{"off":true},"can_change":true}}`)
	call(http.MethodPatch, ofOrg, `{"settings":{"trackers":{"ABC":`+tracker+`}}}`, http.StatusOK)

	many := make(map[string]any)
	for i := range model.MaxTrackers {
		many[fmt.Sprintf("P%d", i)] = map[string]bool{"off": true}
	}
	body, err := json.Marshal(map[string]any{"settings": map[string]any{"trackers": many}})
	require.NoError(t, err)
	assert.Contains(t, call(http.MethodPatch, repo, string(body), http.StatusBadRequest), "trackers: want 50 at most", "with the one there")
	assert.Contains(t, call(http.MethodPatch, repo, `{"settings":{"trackers":{"DOC":{"url":"javascript:{key}"}}}}`, http.StatusBadRequest), `"code":"invalid_request"`)
	assert.Contains(t, call(http.MethodGet, repo, "", http.StatusOK), own, "nothing of what was refused")
}

// TestSettingsOfSections: what is told of each setting, and who changes it, is as the
// schema says: of access and extensions only the admins know there is something.
func TestSettingsOfSections(t *testing.T) {
	env := newBotRouterEnv(t)
	now := time.Now().Unix()
	const address = "https://u:p@ext.example.com/v1"
	storetest.SetSettings(t, env.store, env.mine, model.SecretExtensionURL.Patch(address))
	path := fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID)
	schema := model.NewSettingsSchema(new(model.ServerSettings), true)

	pusher, admin := &model.Perm{Synced: now, Pull: true, Push: true}, &model.Perm{Synced: now, Pull: true, Push: true, Admin: true}
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: now}))
	for name, who := range map[string]struct {
		auth  http.Header
		right model.SettingRight
		bot   bool
	}{
		"writer": {personalAuth(t, env.person(t, "writer", false, pusher)), model.SettingForPushers, false},
		"admin":  {personalAuth(t, env.person(t, "admin", false, admin)), model.SettingForAdmins, false},
		"root":   {personalAuth(t, env.person(t, "root", true, nil)), model.SettingForServerAdmins, false},
		"bot":    {http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}, model.SettingForPushers, true},
	} {
		w := env.do(http.MethodGet, path, who.auth)
		require.Equal(t, http.StatusOK, w.Code, name)
		got := told(t, w).Settings
		assert.Equal(t, model.SettingForAdmins.Within(who.right), strings.Contains(w.Body.String(), "ext.example.com"), name)
		for _, spec := range schema.Settings {
			is, there := got[spec.Key]
			assert.Equal(t, spec.Sees(model.SettingsRepo, who.right), there, "%s sees %s", name, spec.Key)
			changes := spec.Changes(model.SettingsRepo, who.right)
			if who.bot { // of an admin, with the scope settings
				changes = spec.Token && spec.Changes(model.SettingsRepo, model.SettingForAdmins)
			}
			assert.Equal(t, changes, is.CanChange, "%s changes %s", name, spec.Key)

			body := fmt.Sprintf(`{"settings":{%q:null},"dry_run":true}`, spec.Key)
			want := http.StatusForbidden
			if is.CanChange {
				want = http.StatusOK
			}
			assert.Equal(t, want, env.doBody(http.MethodPatch, path, body, who.auth).Code, "%s changes %s", name, spec.Key)
		}
	}
	text, isError := env.mcpTool(t, "/api/v2/mcp/readonly", env.token(t, allScopes, env.mine.ID), "ci_settings", `{"repo":"owner/mine"}`)
	assert.False(t, isError, text)
	assert.NotContains(t, text, "extensions")
	assert.NotContains(t, text, "example.com")
}

var (
	agoInText       = regexp.MustCompile(`\d+\w* ago|just now`)
	settingsVersion = regexp.MustCompile(`"version":("[^"]*"|\d+),?`)
)

// TestSettingsToldByRight: wherever something of a repo is told, a setting makes a
// difference only to those who may see it. That holds for each setting there is.
func TestSettingsToldByRight(t *testing.T) {
	env := newBotRouterEnv(t)
	env.forge(t).EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, "owner", "mine").Return(nil, errForgeDown).Maybe()
	env.mine.ForgeVisibility, env.mine.IsActive, env.mine.Branch = model.VisibilityPublic, true, "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	require.NoError(t, env.store.CreatePipeline(&model.Pipeline{RepoID: env.mine.ID, Status: model.StatusSuccess, Event: model.EventPush, Branch: "main", Commit: "c", Title: "Sort"}))
	perm := func(push, admin bool) *model.Perm {
		return &model.Perm{Synced: time.Now().Unix(), Pull: true, Push: push, Admin: admin}
	}
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix()}))
	token := env.token(t, allScopes, env.mine.ID)
	id := env.mine.ID
	ways := []string{
		fmt.Sprintf("/api/repos/%d", id), "/api/repos/lookup/owner/mine", "/api/user/repos", fmt.Sprintf("/api/repos/%d/pipelines", id),
		fmt.Sprintf("/api/v2/repos/%d/settings", id), "/api/v2/repos", "/api/v2/repos/state?repo=owner/mine", "/api/v2/heads", "/api/v2/pipelines?repo=owner/mine", "/api/v2/settings/schema",
	}
	told := func(auth http.Header) (all []string) {
		for _, way := range ways {
			w := env.do(http.MethodGet, way, auth)
			body := w.Body.String()
			if auth.Get(bottoken.Header) != "" { // of an admin, it may change some: the version is of them all
				body = settingsVersion.ReplaceAllString(body, "")
			}
			all = append(all, fmt.Sprint(way, " ", w.Code, " ", body))
		}
		if auth.Get(bottoken.Header) != "" {
			text, _ := env.mcpTool(t, "/api/v2/mcp/readonly", token, "ci_settings", `{"repo":"owner/mine"}`)
			all = append(all, "ci_settings "+agoInText.ReplaceAllString(text, "ago")) // the clock goes on meanwhile
		}
		return all
	}
	people := []struct {
		name  string
		auth  http.Header
		right model.SettingRight
	}{
		{"nobody", nil, model.SettingForReaders},
		{"bot", http.Header{bottoken.Header: {token}}, model.SettingForPushers},
		{"reader", personalAuth(t, env.person(t, "reader", false, perm(false, false))), model.SettingForReaders},
		{"writer", personalAuth(t, env.person(t, "writer", false, perm(true, false))), model.SettingForPushers},
		{"admin", personalAuth(t, env.person(t, "admin", false, perm(true, true))), model.SettingForAdmins},
		{"stale admin", personalAuth(t, env.person(t, "stale", false, &model.Perm{Synced: 1, Pull: true, Push: true, Admin: true})), model.SettingForReaders},
		{"root", personalAuth(t, env.person(t, "root", true, perm(true, true))), model.SettingForServerAdmins},
	}
	for _, way := range ways { // to the last of them, all there is
		w := env.do(http.MethodGet, way, people[len(people)-1].auth)
		require.Equal(t, http.StatusOK, w.Code, way)
		require.NotRegexp(t, `^\[\]|"items":\[\]`, w.Body.String(), way)
	}
	ways = append(ways, fmt.Sprintf("/api/v2/repos/%d/settings/history", id)) // empty until now
	for _, spec := range model.NewSettingsSchema(new(model.ServerSettings), true).Settings {
		values := map[model.SettingType][2]string{
			model.SettingBool: {"true", "false"}, model.SettingSomeOf: {`["push"]`, `["tag"]`}, model.SettingMinutes: {"7", "8"},
			model.SettingText: {`"https://a.example"`, `"https://b.example"`}, model.SettingList: {`["ann"]`, `["bob"]`},
			model.SettingMap: {`{"ABC":{"url":"https://a.example/{key}"}}`, `{"ABC":{"url":"https://b.example/{key}"}}`},
		}[spec.Type]
		if spec.Type == model.SettingOneOf { // the last two: a repo that is public or not is told by who may read it
			n := len(spec.Options)
			values = [2]string{strconv.Quote(spec.Options[n-1].Value), strconv.Quote(spec.Options[n-2].Value)}
		}
		require.NotEmpty(t, values[0], "values of the type %s", spec.Type)
		tells := make([][2][]string, len(people))
		for i, value := range values {
			storetest.SetSettings(t, env.store, env.mine, model.SettingsPatch{spec.Key: json.RawMessage(value)})
			for j, who := range people {
				tells[j][i] = told(who.auth)
			}
		}
		storetest.SetSettings(t, env.store, env.mine, model.SettingsPatch{spec.Key: json.RawMessage("null")})
		for j, who := range people {
			var differ []string
			for i := range tells[j][0] {
				if tells[j][0][i] != tells[j][1][i] {
					differ = append(differ, ways[min(i, len(ways)-1)])
				}
			}
			switch {
			case who.name == "nobody" && spec.Key == model.Visibility.Key(): // reads the repo or not
			case who.name == "nobody" && len(differ) == 0: // API v2 is for users
			case spec.Sees(model.SettingsRepo, who.right):
				assert.NotEmpty(t, differ, "%s is told %s", who.name, spec.Key)
			default:
				assert.Empty(t, differ, "%s is told %s", who.name, spec.Key)
			}
		}
	}
}

// TestSettingsOverV1: API v1 tells the repo with what holds, and sets what it is sent:
// a field that is not stays inherited, and follows its organization.
func TestSettingsOverV1(t *testing.T) {
	env := newBotRouterEnv(t)
	auth := personalAuth(t, env.person(t, "root", true, nil))
	org := &model.Org{Name: "owner", ForgeID: 1}
	require.NoError(t, env.store.OrgCreate(org))
	env.mine.OrgID = org.ID
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	path := fmt.Sprintf("/api/repos/%d", env.mine.ID)
	patch := func(settings, stored string) {
		t.Helper()
		w := env.doBody(http.MethodPatch, fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID), `{"settings":`+settings+`}`, auth)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		repo, err := env.store.GetRepo(env.mine.ID)
		require.NoError(t, err)
		if stored == "" {
			assert.Empty(t, repo.Settings)
			return
		}
		assert.JSONEq(t, stored, repo.Settings)
	}
	patch(`{}`, "")
	patch(`{"timeout_minutes":7,"accept.pull_requests":true}`, `{"timeout_minutes":7,"accept.pull_requests":true}`)

	w := env.doBody(http.MethodPatch, fmt.Sprintf("/api/v2/orgs/%d/settings", env.mine.OrgID), `{"settings":{"approval.required_for":"all_events"}}`, auth)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, env.do(http.MethodGet, path, auth).Body.String(), `"require_approval":"all_events"`)
	patch(`{"approval.required_for":"all_events"}`, `{"timeout_minutes":7,"accept.pull_requests":true,"approval.required_for":"all_events"}`)
}

// TestSettingsOverV1ByRight: each way API v1 tells of a repo has all the settings the user
// may see.
func TestSettingsOverV1ByRight(t *testing.T) {
	env := newBotRouterEnv(t)
	env.mine.IsActive = true // the lists tell of no other
	require.NoError(t, env.store.UpdateRepo(env.mine))
	storetest.SetSettings(t, env.store, env.mine, model.SecretExtensionURL.Patch("https://a.example"))
	perm := &model.Perm{Synced: time.Now().Unix(), Pull: true}
	admin := *perm
	admin.Push, admin.Admin = true, true
	forReaders := []string{`"timeout":`, `"allow_pr":`, `"config_file":`}
	forAdmins := []string{`"visibility":`, `"trusted":`, `"require_approval":`, `"secret_extension_endpoint":"https://a.example"`}
	for _, who := range []struct {
		auth         http.Header
		told, untold []string
	}{
		{personalAuth(t, env.person(t, "reader", false, perm)), forReaders, forAdmins},
		{personalAuth(t, env.person(t, "admin", false, &admin)), append(forReaders, forAdmins...), nil},
	} {
		paths := []string{fmt.Sprintf("/api/repos/%d", env.mine.ID), "/api/repos/lookup/owner/mine"}
		if who.untold == nil { // the list is of the repos one may push to
			paths = append(paths, "/api/user/repos")
		}
		for _, path := range paths {
			w := env.do(http.MethodGet, path, who.auth)
			require.Equal(t, http.StatusOK, w.Code, path)
			for _, field := range who.told {
				assert.Contains(t, w.Body.String(), field, path)
			}
			for _, field := range who.untold {
				assert.NotContains(t, w.Body.String(), field, path)
			}
		}
	}
}

// TestSettingsOfManyRepos: the lists of repos read the settings of all at once.
func TestSettingsOfManyRepos(t *testing.T) {
	env := newBotRouterEnv(t)
	org := &model.Org{Name: "acme"}
	require.NoError(t, env.store.OrgCreate(org))
	root := env.person(t, "root", true, nil)
	auth := personalAuth(t, root)
	queries := datastore.CountQueries(t, env.store)
	add := func(name string) {
		repo := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "acme", Name: name, FullName: "acme/" + name, OrgID: org.ID, UserID: root.ID, IsActive: true}
		require.NoError(t, env.store.CreateRepo(repo))
		require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: root.ID, RepoID: repo.ID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix()}))
	}
	asked := func() map[string]int {
		n := make(map[string]int)
		for _, path := range []string{"/api/v2/repos", "/api/v2/heads", "/api/user/repos"} {
			env.do(http.MethodGet, path, auth) // what is kept of the user is there then
			queries.Take()
			w := env.do(http.MethodGet, path, auth)
			require.Equal(t, http.StatusOK, w.Code, "%s: %s", path, w.Body)
			asks := queries.Take()
			if path == "/api/v2/heads" { // it asks more of each repo, but not its settings
				asks = slices.DeleteFunc(asks, func(sql string) bool { return !strings.Contains(sql, "`settings`") })
			}
			n[path] = len(asks)
		}
		return n
	}
	add("one")
	add("two")
	few := asked()
	for i := range 6 {
		add(fmt.Sprint("more", i))
	}
	assert.Equal(t, few, asked())
}
