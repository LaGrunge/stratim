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
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/registry"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// historyEnv is a repo and its organization, that are changed over the API.
type historyEnv struct {
	*botRouterEnv
	t         *testing.T
	repo, org string
	repoV1    string
	root      http.Header
}

func newHistoryEnv(t *testing.T) *historyEnv {
	env := &historyEnv{botRouterEnv: newBotRouterEnv(t), t: t}
	org := &model.Org{Name: "owner", ForgeID: 1}
	require.NoError(t, env.store.OrgCreate(org))
	env.mine.OrgID = org.ID
	storetest.SetPlace(t, env.store, env.mine)
	require.NoError(t, env.store.UpdateRepo(env.mine))
	f, manager := forge_mocks.NewMockForge(t), manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromUser(mock.Anything).Return(f, nil).Maybe()
	manager.EXPECT().ForgeFromRepo(mock.Anything).Return(f, nil).Maybe()
	manager.EXPECT().SecretService().Return(secret.NewDB(env.store)).Maybe()
	manager.EXPECT().RegistryService().Return(registry.NewDB(env.store)).Maybe()
	f.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, "owner", "mine").Return(nil, errForgeDown).Maybe()
	server.Config.Services.Manager = manager
	env.root = personalAuth(t, env.person(t, "root", true, nil))
	env.repo, env.org = fmt.Sprintf("/api/v2/repos/%d/settings", env.mine.ID), fmt.Sprintf("/api/v2/orgs/%d/settings", org.ID)
	env.repoV1 = fmt.Sprintf("/api/repos/%d", env.mine.ID)
	return env
}

func (env *historyEnv) call(method, path, body string, auth http.Header) string {
	env.t.Helper()
	w := env.doBody(method, path, body, auth)
	require.Less(env.t, w.Code, http.StatusBadRequest, "%s %s: %s", method, path, w.Body)
	return w.Body.String()
}

func (env *historyEnv) history(path string, auth http.Header) (got view.SettingsHistory) {
	env.t.Helper()
	require.NoError(env.t, json.Unmarshal([]byte(env.call(http.MethodGet, path, "", auth)), &got))
	return got
}

// lines are the entries, each as one line.
func lines(t *testing.T, history view.SettingsHistory) []string {
	all := make([]string, 0, len(history.Items))
	for _, e := range history.Items {
		was, err := json.Marshal(e.Was)
		require.NoError(t, err)
		is, err := json.Marshal(e.Is)
		require.NoError(t, err)
		line := fmt.Sprintf("%s of %s %s: %s %s %s -> %s", e.By, e.Level, e.Of, e.Key+"/"+e.Entry, e.Action, was, is)
		if e.Overridden {
			line += " overridden"
		}
		all = append(all, line)
	}
	return all
}

// TestSettingsHistory: what is changed is told with who did it, and nothing of a value
// that is kept secret.
func TestSettingsHistory(t *testing.T) {
	env := newHistoryEnv(t)
	patch := func(path, settings string) {
		t.Helper()
		env.call(http.MethodPatch, path, `{"settings":`+settings+`}`, env.root)
	}
	patch(env.org, `{"timeout_minutes":50,"accept.pull_requests":false}`)
	patch(env.repo, `{"timeout_minutes":60}`)
	env.call(http.MethodPost, env.repoV1+"/secrets", `{"name":"key","value":"s3cret","events":["push"]}`, env.root)
	env.call(http.MethodPatch, env.repoV1+"/secrets/key", `{"value":"s3cret","events":["push","pull_request"]}`, env.root)
	env.call(http.MethodPatch, env.repoV1+"/secrets/key", `{"events":["push"]}`, env.root)
	env.call(http.MethodPost, env.repoV1+"/registries", `{"address":"docker.io","username":"ann","password":"s3cret"}`, env.root)
	env.call(http.MethodPatch, env.repoV1+"/registries/docker.io", `{"password":"s3cret2"}`, env.root)
	env.call(http.MethodDelete, env.repoV1+"/registries/docker.io", "", env.root)
	patch(env.repo, `{"extensions.secrets.url":"https://u:s3cret@ext.example/s3cret"}`)
	patch(env.repo, `{"extensions.secrets.url":"https://ext.example/s3cret2"}`)

	got := env.history(env.repo+"/history", env.root)
	assert.Equal(t, []string{
		`root of repo owner/mine: extensions.secrets.url/ changed "https://ext.example" -> "https://ext.example"`,
		`root of repo owner/mine: extensions.secrets.url/ changed "" -> "https://ext.example"`,
		`root of repo owner/mine: registries/docker.io deleted {"username":"ann"} -> null`,
		`root of repo owner/mine: registries/docker.io changed null -> {"password":"new"}`,
		`root of repo owner/mine: registries/docker.io made null -> {"password":"new","username":"ann"}`,
		`root of repo owner/mine: secrets/key changed {"events":["pull_request","push"]} -> {"events":["push"]}`,
		`root of repo owner/mine: secrets/key changed {"events":["push"]} -> {"events":["pull_request","push"],"value":"new"}`,
		`root of repo owner/mine: secrets/key made null -> {"events":["push"],"value":"new"}`,
		`root of repo owner/mine: timeout_minutes/ changed 50 -> 60`,
		`root of org owner: accept.pull_requests/ changed true -> false`,
		`root of org owner: timeout_minutes/ changed 60 -> 50 overridden`,
		`server of repo owner/mine: forge/repo changed {"organization":""} -> {"organization":"owner"}`,
	}, lines(t, got))
	assert.Equal(t, "another path or key, which is not told", got.Items[0].Note)
	assert.Equal(t, []model.SettingsLevel{model.SettingsOrg, model.SettingsRepo}, []model.SettingsLevel{got.Items[8].WasFrom, got.Items[8].IsFrom})
	assert.Equal(t, got.Items[9].Change, got.Items[10].Change)
	assert.NotContains(t, env.call(http.MethodGet, env.repo+"/history", "", env.root), "s3cret")

	// each setting tells who changed what holds
	at := told(t, env.do(http.MethodGet, env.repo, env.root)).Settings
	assert.Equal(t, "root", at["accept.pull_requests"].Changed.By, "by the organization")
	assert.Equal(t, got.Items[8].At, at["timeout_minutes"].Changed.At)
	assert.Nil(t, at["config_file"].Changed)

	// a map tells of its entries, one taken out too
	patch(env.repo, `{"trackers":{"ABC":{"url":"https://jira.example.com/{key}"}}}`)
	patch(env.repo, `{"trackers":{"ABC":null}}`)
	at = told(t, env.do(http.MethodGet, env.repo, env.root)).Settings
	assert.Empty(t, at["trackers"].Entries)
	require.NotNil(t, at["trackers"].Changed)
	assert.Equal(t, "root", at["trackers"].Changed.By)
	got = env.history(env.repo+"/history", env.root)

	// a page at a time, over both levels
	var paged []view.SettingsHistoryEntry
	for next, pages := "", 0; pages == 0 || next != ""; pages++ {
		page := env.history(env.repo+"/history?limit=3&cursor="+next, env.root)
		assert.LessOrEqual(t, len(page.Items), 3)
		paged, next = append(paged, page.Items...), page.NextCursor
		require.Less(t, pages, 5)
	}
	assert.Equal(t, got.Items, paged)

	env.call(http.MethodPatch, env.repoV1+"/secrets/key", `{"value":"other"}`, personalAuth(t, env.person(t, "Bob", false, &model.Perm{Synced: time.Now().Unix(), Pull: true, Push: true})))
	assert.Equal(t, []string{`Bob of repo owner/mine: secrets/key changed null -> {"value":"new"}`}, lines(t, env.history(env.repo+"/history?by=bob", env.root)))
	assert.Len(t, env.history(env.repo+"/history?key=timeout_minutes", env.root).Items, 2)
	assert.Len(t, env.history(env.org+"/history", env.root).Items, 2)
	for query, code := range map[string]int{
		"key=reviews": http.StatusBadRequest, "cursor=x": http.StatusBadRequest, "cursor=-1": http.StatusBadRequest, "limit=0": http.StatusBadRequest,
	} {
		assert.Equal(t, code, env.do(http.MethodGet, env.repo+"/history?"+query, env.root).Code, query)
	}
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, env.org+"/history?key=crons", env.root).Code, "of no organization")
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, "/api/v2/orgs/999/settings/history", env.root).Code)
}

// TestSettingsHistoryOfSections: a section gives what the journal has of it, and one it has
// nothing of is refused, not told to have no changes.
func TestSettingsHistoryOfSections(t *testing.T) {
	env := newHistoryEnv(t)
	to := model.RepoPlace{Owner: "owner", Name: "new", FullName: "owner/new", OrgID: env.mine.OrgID}
	require.NoError(t, env.store.RepoMove(env.mine.ID, to, model.ByServer))
	env.call(http.MethodPatch, env.repo, `{"settings":{"timeout_minutes":7,"visibility":"private"}}`, env.root)
	env.call(http.MethodPost, env.repoV1+"/secrets", `{"name":"key","value":"v","events":["push"]}`, env.root)

	renamed := env.history(env.repo+"/history?key=repository", env.root)
	require.NotEmpty(t, renamed.Items)
	assert.Contains(t, lines(t, renamed)[0], `forge/repo changed {"name":"owner/mine"} -> {"name":"owner/new"}`)
	assert.Equal(t, env.history(env.repo+"/history?key=forge", env.root), renamed)
	keys := func(section string) (keys []string) {
		for _, e := range env.history(env.repo+"/history?key="+section, env.root).Items {
			keys = append(keys, e.Key)
		}
		return keys
	}
	assert.Equal(t, []string{"timeout_minutes"}, keys("builds"))
	assert.Equal(t, []string{"visibility"}, keys("access"))
	assert.Equal(t, []string{"secrets"}, keys("secrets"))

	reader := personalAuth(t, env.person(t, "reader", false, &model.Perm{Synced: time.Now().Unix(), Pull: true}))
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, env.repo+"/history?key=repository", reader).Code)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, env.org+"/history?key=repository", env.root).Code)

	kept := []string{"pull-requests", "builds", "access", "secrets", "registries", "crons", "extensions", "repository"}
	for _, section := range model.NewSettingsSchema(new(model.ServerSettings), true).Sections {
		want := http.StatusBadRequest
		if slices.Contains(kept, section.Key) {
			want = http.StatusOK
		}
		assert.Equal(t, want, env.do(http.MethodGet, env.repo+"/history?key="+section.Key, env.root).Code, section.Key)
	}
}

// TestSettingsHistoryRights: who sees a section sees its entries, and nobody else learns
// that there are any.
func TestSettingsHistoryRights(t *testing.T) {
	env := newHistoryEnv(t)
	now := time.Now().Unix()
	env.call(http.MethodPatch, env.org, `{"settings":{"approval.required_for":"all_events"}}`, env.root)
	env.call(http.MethodPost, fmt.Sprintf("/api/orgs/%d/secrets", env.mine.OrgID), `{"name":"of_org","value":"v","events":["push"]}`, env.root)
	env.call(http.MethodPost, env.repoV1+"/secrets", `{"name":"key","value":"v","events":["push"]}`, env.root)
	env.call(http.MethodPatch, env.repo, `{"settings":{"extensions.secrets.url":"https://ext.example"}}`, env.root)
	env.call(http.MethodPatch, env.repo, `{"settings":{"timeout_minutes":7}}`, env.root)
	const timeout, extension, secret, approval, forge = "timeout_minutes", "extensions.secrets.url", "secrets", "approval.required_for", "forge"

	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Pull: true, Push: true, Admin: true, Synced: now}))
	bot := func(scopes ...model.BotScope) http.Header {
		return http.Header{bottoken.Header: {env.token(t, scopes, env.mine.ID)}}
	}
	person := func(name string, perm *model.Perm) http.Header {
		return personalAuth(t, env.person(t, name, false, perm))
	}
	for name, who := range map[string]struct {
		auth  http.Header
		sees  []string
		state string
	}{
		"root":        {env.root, []string{timeout, extension, secret, approval, forge}, "fresh"},
		"admin":       {person("admin", &model.Perm{Synced: now, Pull: true, Push: true, Admin: true}), []string{timeout, extension, secret, approval, forge}, "fresh"},
		"writer":      {person("writer", &model.Perm{Synced: now, Pull: true, Push: true}), []string{timeout, secret}, "fresh"},
		"reader":      {person("reader", &model.Perm{Synced: now, Pull: true}), []string{timeout}, "fresh"},
		"stale admin": {person("stale", &model.Perm{Synced: 1, Pull: true, Push: true, Admin: true}), []string{timeout}, ""},
		"bot":         {bot(allScopes...), []string{timeout, secret}, "fresh"},
		"reading bot": {bot(model.BotScopeRead), []string{timeout, secret}, "fresh"},
	} {
		got := env.history(env.repo+"/history", who.auth)
		var keys []string
		for _, e := range got.Items {
			keys = append(keys, e.Key)
		}
		assert.Equal(t, who.sees, keys, name)
		if who.state != "" {
			assert.EqualValues(t, who.state, got.RightsState, name)
		} else {
			assert.NotEqualValues(t, "fresh", got.RightsState, name)
		}
		for _, key := range []string{timeout, extension, secret, approval, forge} {
			code := env.do(http.MethodGet, env.repo+"/history?key="+key, who.auth).Code
			want := http.StatusOK
			if who.state != "" && !slices.Contains(who.sees, key) {
				want = http.StatusForbidden // whether there are any or not; asked again when the rights are known
			}
			assert.Equal(t, want, code, "%s asks for %s", name, key)
		}
	}
	orgRegistries := fmt.Sprintf("/api/orgs/%d/registries", env.mine.OrgID)
	env.call(http.MethodPost, orgRegistries, `{"address":"docker.io","username":"ann","password":"p"}`, env.root)
	env.call(http.MethodPatch, orgRegistries+"/docker.io", `{"address":"ghcr.io","password":"p"}`, env.root)
	stranger := personalAuth(t, env.person(t, "stranger", false, nil))
	registries := env.repoV1 + "/registries"
	for _, address := range []string{"docker.io", "quay.io"} {
		env.call(http.MethodPost, registries, `{"address":"`+address+`","username":"ann","password":"p"}`, env.root)
	}
	assert.Contains(t, env.call(http.MethodPatch, registries+"/docker.io", `{"address":"ghcr.io","password":"p"}`, env.root), `"address":"ghcr.io","username":"ann"`)
	assert.Contains(t, env.call(http.MethodGet, registries+"/ghcr.io", "", env.root), `"username":"ann"`)
	assert.Equal(t, http.StatusConflict, env.doBody(http.MethodPatch, registries+"/ghcr.io", `{"address":"quay.io","password":"p"}`, env.root).Code)
	assert.Equal(t, `root of repo owner/mine: registries/docker.io changed {"address":"docker.io"} -> {"address":"ghcr.io","password":"new"}`,
		lines(t, env.history(env.repo+"/history?key=registries", env.root))[0])
	assert.Equal(t, http.StatusNotFound, env.do(http.MethodGet, env.repo+"/history", stranger).Code)
	for _, auth := range []http.Header{stranger, bot(allScopes...)} {
		assert.GreaterOrEqual(t, env.do(http.MethodGet, env.org+"/history", auth).Code, http.StatusUnauthorized)
	}
	assert.Equal(t, []string{
		`root of org owner: registries/docker.io changed {"address":"docker.io"} -> {"address":"ghcr.io","password":"new"}`,
		`root of org owner: registries/docker.io made null -> {"password":"new","username":"ann"}`,
		`root of org owner: secrets/of_org made null -> {"events":["push"],"value":"new"}`,
		`root of org owner: approval.required_for/ changed "forks" -> "all_events"`,
	}, lines(t, env.history(env.org+"/history", env.root)))
}

// TestBotTokenReadsByItsOwner: what a bot token is told of settings, their journal and
// the crons goes by whether its owner may push, not by its scopes, and is never what is
// for admins. What it changes TestBotTokenChanges tells.
func TestBotTokenReadsByItsOwner(t *testing.T) {
	env := newHistoryEnv(t)
	heads, crons := fmt.Sprintf("/api/v2/heads?repo=%d", env.mine.ID), fmt.Sprintf("/api/v2/repos/%d/crons", env.mine.ID)
	env.call(http.MethodPost, env.repoV1+"/secrets", `{"name":"key","value":"s3cret","events":["push"],"images":["plugin/ship"]}`, env.root)
	env.call(http.MethodPatch, env.repoV1+"/secrets/key", `{"events":["cron"],"images":["plugin/other"],"note":"n"}`, env.root)
	env.call(http.MethodPatch, env.repoV1+"/secrets/key", `{"value":"s3cret"}`, env.root)
	assert.Equal(t, http.StatusUnprocessableEntity, env.doBody(http.MethodPatch, env.repoV1+"/secrets/key", `{"value":"of a change refused","events":["no"]}`, env.root).Code)
	env.call(http.MethodPost, env.repoV1+"/registries", `{"address":"docker.io","username":"ann","password":"s3cret"}`, env.root)
	env.call(http.MethodPatch, env.repoV1+"/registries/docker.io", `{"username":"bob"}`, env.root)
	env.call(http.MethodPost, crons, `{"name":"nightly","schedule":"@daily","variables":{"TIER":"s3cret"}}`, env.root)
	env.call(http.MethodPatch, env.repo, `{"settings":{"timeout_minutes":7}}`, env.root)
	env.call(http.MethodPatch, env.repo, `{"settings":{"visibility":"private","extensions.secrets.url":"https://ext.example"}}`, env.root)

	synced := time.Now().Unix()
	for owner, perm := range map[string]model.Perm{
		"reads": {Pull: true}, "pushes": {Pull: true, Push: true}, "administers": {Pull: true, Push: true, Admin: true},
	} {
		synced++ // each is newer than the one before
		perm.UserID, perm.RepoID, perm.Synced = env.owner.ID, env.mine.ID, synced
		require.NoError(t, env.store.PermUpsert(&perm))
		journal, listed := []string{"timeout_minutes"}, http.StatusForbidden
		if perm.Push {
			journal, listed = []string{"timeout_minutes", "crons", "registries", "registries", "secrets", "secrets", "secrets"}, http.StatusOK
		}
		for _, scopes := range [][]model.BotScope{{model.BotScopeRead}, {model.BotScopeRead, model.BotScopeRestart}, {model.BotScopeRead, model.BotScopeSettings}} {
			who := fmt.Sprintf("%v of one who %s", scopes, owner)
			auth := http.Header{bottoken.Header: {env.token(t, scopes, env.mine.ID)}}

			w := env.do(http.MethodGet, env.repo, auth)
			require.Equal(t, http.StatusOK, w.Code, who)
			settings := told(t, w)
			assert.Contains(t, settings.Settings, "timeout_minutes", who)
			assert.NotContains(t, settings.Settings, "visibility", who)
			assert.NotContains(t, settings.Settings, "extensions.secrets.url", who)
			changes := perm.Admin && slices.Contains(scopes, model.BotScopeSettings)
			assert.Equal(t, changes, settings.CanChange, who)
			assert.Equal(t, changes, settings.Settings["timeout_minutes"].CanChange, who)

			var keys []string
			for _, e := range env.history(env.repo+"/history", auth).Items {
				keys = append(keys, e.Key)
			}
			assert.Equal(t, journal, keys, who)
			assert.NotContains(t, env.call(http.MethodGet, env.repo+"/history", "", auth), "s3cret", who)
			assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, env.repo+"/history?key=visibility", auth).Code, who)

			// no more of the secrets and registries than their lists, which are closed, but that
			// there is another value: neither events, images nor user names
			assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, env.repoV1+"/registries", auth).Code, who)
			assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, env.repoV1+"/secrets", auth).Code, who)
			if perm.Push {
				got := env.history(env.repo+"/history?key=registries", auth)
				assert.Equal(t, []string{
					`root of repo owner/mine: registries/docker.io changed null -> null`,
					`root of repo owner/mine: registries/docker.io made null -> {"password":"new"}`,
				}, lines(t, got), who)
				assert.Equal(t, []string{"other fields, which are not told", ""}, []string{got.Items[0].Note, got.Items[1].Note}, who)
				got = env.history(env.repo+"/history?key=secrets", auth)
				assert.Equal(t, []string{
					`root of repo owner/mine: secrets/key changed null -> {"value":"new"}`,
					`root of repo owner/mine: secrets/key changed null -> null`,
					`root of repo owner/mine: secrets/key made null -> {"value":"new"}`,
				}, lines(t, got), who)
				assert.Equal(t, []string{"", "other fields, which are not told", ""}, []string{got.Items[0].Note, got.Items[1].Note, got.Items[2].Note}, who)
			}

			assert.Equal(t, listed, env.do(http.MethodGet, crons, auth).Code, who)
			assert.Equal(t, perm.Push, strings.Contains(env.call(http.MethodGet, heads, "", auth), `"schedule":"@daily"`), "heads: %s", who)
		}
	}
	// a person who may push is told by both
	writer := personalAuth(t, env.person(t, "writer", false, &model.Perm{Synced: synced, Pull: true, Push: true}))
	assert.Contains(t, env.call(http.MethodGet, env.repoV1+"/registries", "", writer), `"username":"bob"`)
	assert.Equal(t, `root of repo owner/mine: registries/docker.io changed {"username":"ann"} -> {"username":"bob"}`,
		lines(t, env.history(env.repo+"/history?key=registries", writer))[0])
	assert.Contains(t, env.call(http.MethodGet, env.repoV1+"/secrets", "", writer), `"images":["plugin/other"]`)
	assert.Equal(t, `root of repo owner/mine: secrets/key changed {"events":["push"],"images":["plugin/ship"]} -> {"events":["cron"],"images":["plugin/other"],"note":"new"}`,
		lines(t, env.history(env.repo+"/history?key=secrets", writer))[1])
}

// TestRegistryAddressNeedsPassword: a password is stored for the address it was given for,
// and none is moved to another.
func TestRegistryAddressNeedsPassword(t *testing.T) {
	env := newHistoryEnv(t)
	for _, registries := range []string{env.repoV1 + "/registries", fmt.Sprintf("/api/orgs/%d/registries", env.mine.OrgID), "/api/registries"} {
		env.call(http.MethodPost, registries, `{"address":"docker.io","username":"ann","password":"p"}`, env.root)
		for _, change := range []string{`{"address":"ghcr.io"}`, `{"address":"ghcr.io","username":"bob"}`} {
			w := env.doBody(http.MethodPatch, registries+"/docker.io", change, env.root)
			assert.Equal(t, http.StatusUnprocessableEntity, w.Code, registries)
			assert.Equal(t, "password: another address needs it given anew", w.Body.String())
		}
		assert.Contains(t, env.call(http.MethodGet, registries+"/docker.io", "", env.root), `"username":"ann"`, "nothing of it is made")
		env.call(http.MethodPatch, registries+"/docker.io", `{"address":"docker.io","username":"bob"}`, env.root)
		env.call(http.MethodPatch, registries+"/docker.io", `{"address":"ghcr.io","password":"p"}`, env.root)
	}
}

// An entry of a map that no level set, or sets now, is told to be of the default, in the
// answer of the change and in the journal.
func TestSettingsHistoryOfNewEntry(t *testing.T) {
	env := newHistoryEnv(t)
	for _, change := range [][3]string{{`{"off":true}`, "default", "repo"}, {`null`, "repo", "default"}} {
		answer := env.call(http.MethodPatch, env.repo, `{"settings":{"trackers":{"ABC":`+change[0]+`}}}`, env.root)
		assert.Contains(t, answer, fmt.Sprintf(`"was_from":%q,"is_from":%q`, change[1], change[2]))
		last := env.history(env.repo+"/history", env.root).Items[0]
		assert.Equal(t, change[1:], []string{string(last.WasFrom), string(last.IsFrom)})
	}
}
