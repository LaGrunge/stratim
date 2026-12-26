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

package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func TestSettings(t *testing.T) {
	h := newHarness(t)
	h.backend.settings = []model.LevelSettings{{Level: model.SettingsRepo, Name: "lagrunge/stratim"}, {Level: model.SettingsOrg}}
	assert.Equal(t, strings.Join([]string{
		"lagrunge/stratim · settings", "review_before_merge: required · the default",
		"trackers: none",
		"timeout_minutes: 60 · the default", `config_file: "" · the default`,
		"accept.pull_requests: true · the default", "accept.deployments: false · the default",
		`cancel_previous.events: ["push","pull_request"] · the default`, "cancel_previous.default_branch: false · the default",
	}, "\n"), h.ok("ci_settings", map[string]any{"repo": "lagrunge/stratim"}))

	model.ReviewBeforeMerge.Set(&h.backend.settings[1].Settings, model.ReviewNotRequired)
	h.defaults = Defaults{Repo: "lagrunge/stratim"}
	assert.Contains(t, h.ok("ci_settings", nil), "lagrunge/stratim · settings\nreview_before_merge: not_required · set by the org\n")

	for state, says := range map[perm.State]string{perm.Stale: "there may be more", perm.Unknown: "has not told your rights"} {
		h.backend.rights = state
		assert.Contains(t, h.ok("ci_settings", nil), says)
	}

	text, isError := h.call("ci_settings", map[string]any{"repo": "a/b"})
	assert.True(t, isError)
	assert.Contains(t, text, "not_found")
	h.defaults = Defaults{}
	_, isError = h.call("ci_settings", nil)
	assert.True(t, isError, "of no repo")
	_, isError = h.call("ci_settings", map[string]any{"repo": "lagrunge/stratim", "review_before_merge": "required"})
	assert.True(t, isError, "it changes nothing")
}

func settingsHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.defaults = Defaults{Repo: "lagrunge/stratim"}
	h.backend.settings = []model.LevelSettings{{Level: model.SettingsRepo, Name: "lagrunge/stratim", Version: "v1"}, {Level: model.SettingsOrg}}
	model.TimeoutMinutes.Set(&h.backend.settings[1].Settings, 90)
	h.backend.settingsUser = view.SettingsUser{Sees: model.SettingForPushers, Changes: model.SettingForAdmins, ByToken: true}
	return h
}

// TestSettingsWhole: the values with who set them, the schema and the history.
func TestSettingsWhole(t *testing.T) {
	h := settingsHarness(t)
	h.backend.changed = &view.SettingChangedBy{At: rfc(3 * time.Hour), By: "anna", Token: "agent"}
	h.backend.history = &view.SettingsHistory{RightsState: perm.Fresh, NextCursor: "7", Items: []view.SettingsHistoryEntry{
		{SettingChangedBy: *h.backend.changed, Level: model.SettingsRepo, Key: "timeout_minutes", Action: model.SettingsSet, Was: json.RawMessage("90"), Is: json.RawMessage("120")},
		{At: rfc(4 * time.Hour), By: "bob", Level: model.SettingsOrg, Key: "timeout_minutes", Action: model.SettingsSet, Was: json.RawMessage("60"), Is: json.RawMessage("90"), Overridden: true},
		{At: rfc(5 * time.Hour), By: "bob", Level: model.SettingsRepo, Key: "secrets", Entry: "key", Action: model.SettingsMade, Is: json.RawMessage(`{"events":["push"],"value":"new"}`)},
		{At: rfc(6 * time.Hour), By: "bob", Level: model.SettingsRepo, Key: "registries", Entry: "docker.io", Action: model.SettingsSet, Note: "other fields, which are not told"},
	}}
	golden(t, "settings", strings.Join([]string{
		h.ok("ci_settings", map[string]any{"key": "timeout_minutes"}), h.ok("ci_settings", map[string]any{"show": "history", "cursor": 9}), h.ok("ci_settings", map[string]any{"show": "schema"}),
	}, "\n\n"), 1600)
	assert.Equal(t, view.SettingsHistoryQuery{Before: 9, Limit: 20}, h.backend.historyQuery)
	assert.Contains(t, h.ok("ci_settings", map[string]any{"show": "schema", "key": "visibility"}), "public | internal | private")

	h.backend.settings[0].Trackers = nil
	assert.Contains(t, h.ok("ci_settings", map[string]any{"key": "trackers"}), "trackers: none\nversion v1; ci_settings_set may change trackers")
	h.readOnly = true
	assert.NotContains(t, h.ok("ci_settings", nil), "ci_settings_set", "it is not offered there")
	h.readOnly = false
	for says, args := range map[string]map[string]any{
		"no changes are kept of typo": {"show": "history", "key": "typo"}, "no changes are kept of queue": {"show": "history", "key": "queue"},
		"show: want": {"show": "all"}, "cursor: is of": {"cursor": "3"}, "cursor: want": {"show": "history", "cursor": "x"},
		"has no setting visibility": {"key": "visibility"}, "no setting reviews": {"show": "schema", "key": "reviews"},
	} {
		text, isError := h.call("ci_settings", args)
		assert.True(t, isError, says)
		assert.Contains(t, text, says)
	}
}

// TestSettingsSet: the answer tells what was, what holds now and since when, or what
// holds if somebody was faster.
func TestSettingsSet(t *testing.T) {
	h := settingsHarness(t)
	set := func(args map[string]any) string { return h.ok("ci_settings_set", args) }
	change := map[string]any{"timeout_minutes": 120, "trackers": map[string]any{"ABC": map[string]any{"off": true}}}
	golden(t, "settings-set", strings.Join([]string{
		set(map[string]any{"settings": change, "version": "v1", "dry_run": true}),
		set(map[string]any{"settings": change, "version": "v1"}),
	}, "\n\n"), 300)
	same := set(map[string]any{"settings": change, "dry_run": true})
	assert.Contains(t, same, "nothing to change")
	assert.NotContains(t, same, "without dry_run")

	text, isError := h.call("ci_settings_set", map[string]any{"settings": map[string]any{"timeout_minutes": 5}, "version": "v1"})
	assert.True(t, isError)
	assert.Contains(t, text, "conflict")
	assert.Contains(t, text, "timeout_minutes: 120 · set by the repo\nversion v2")
	assert.NotContains(t, text, "config_file", "only what was asked for")

	_, isError = h.call("ci_settings_set", nil)
	assert.True(t, isError)
	h.backend.settingsRefused = &view.Error{Kind: view.MissingScope, Msg: "missing scope: settings"}
	assert.NotContains(t, toolNames(t, h), "ci_settings_set")
	hidden := h.answer(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ci_settings_set","arguments":{}}}`)
	require.NotNil(t, hidden.Error)
	assert.Contains(t, hidden.Error.Message, "missing scope: settings")
	h.backend.settingsRefused, h.readOnly = nil, true
	assert.NotContains(t, toolNames(t, h), "ci_settings_set")
}

func TestSettingsHeld(t *testing.T) {
	h := newHarness(t)
	h.backend.secrets = &view.SecretList{
		Repo: "a/b", DefaultBranch: "main", External: true, Unsure: []view.SecretAsksUnsure{{Reason: model.SecretAsksVariables, Branch: "main", Pipeline: 812}},
		Items: []view.SecretView{
			{
				Name: "token", Source: model.SettingsRepo, Overrides: []model.SettingsLevel{model.SettingsOrg, model.SettingsServer}, Events: []model.WebhookEvent{"push", "tag"},
				Asked: "yes", AskedBy: []view.SecretAskedBy{{Workflow: "mtr", Branch: "main"}, {Workflow: "packages", Branch: "fix"}},
			},
			{Name: "old", Source: model.SettingsServer, Images: []string{"plugin"}, Asked: "unknown"},
			{Name: "none", Source: model.SettingsOrg, Asked: "no"},
		},
	}
	assert.Equal(t, strings.Join([]string{
		"a/b · 3 secrets hold",
		"token · of the repo, over that of the org and that of the server · asked for by mtr, packages on fix · for push, tag",
		"old · of the server · not known who asks for it · only plugins plugin",
		"none · of the org · nobody asks for it",
		"a service outside gives more, which are not told and come first",
		"more steps may ask: the jsonnet config reads the variables of a run (main #812)",
	}, "\n"), h.ok("ci_settings", map[string]any{"repo": "a/b", "show": "secrets"}))

	h.backend.registries = &view.RegistryList{Repo: "a/b", Items: []view.RegistryView{{Address: "https://x.io", Source: model.SettingsServerFile, NeverUsed: true}}}
	assert.Equal(t, "a/b · 1 registries hold\nhttps://x.io · of a file of the server · never used: no image is of this address", h.ok("ci_settings", map[string]any{"repo": "a/b", "show": "registries"}))

	text, isError := h.call("ci_settings", map[string]any{"repo": "a/b", "show": "secrets", "key": "token"})
	assert.True(t, isError)
	assert.Contains(t, text, "key: is of a setting")
}

func TestPullsUnreviewed(t *testing.T) {
	h := newHarness(t)
	h.backend.pulls = &view.PullList{Items: []view.PullView{{
		Repo: "lagrunge/stratim", Number: 7, Title: "Sort", Author: "anna",
		Group: "approved_merge", MoverRole: "author", Movers: []string{"anna"}, Unreviewed: true,
		WaitingSince: now.Add(-time.Hour).Format(time.RFC3339),
	}}}
	assert.Contains(t, h.ok("ci_pulls", nil), "nobody reviewed it, none is required here")

	h.backend.pulls.Items[0].Tickets = []view.TicketView{{Key: "ABC-1", URL: "https://a.b/ABC-1"}, {Key: "ABC-2", URL: "https://a.b/ABC-2"}}
	assert.Contains(t, h.ok("ci_pulls", nil), " · tickets ABC-1 https://a.b/ABC-1, ABC-2 https://a.b/ABC-2 | Sort")
}
