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

package model

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

var updateSchema = flag.Bool("update-schema", false, "write the schema of the settings for the fixtures of the web UI")

// TestSettingsSchemaOfFixtures: the web UI is tried with the settings there are.
func TestSettingsSchemaOfFixtures(t *testing.T) {
	const file = "../../web-next/fixtures/settings-schema.json"
	server := &ServerSettings{MaxTimeoutMinutes: 480, ConfigPaths: constant.DefaultConfigOrder}
	TimeoutMinutes.Set(&server.Defaults, 60)
	ApprovalRequiredFor.Set(&server.Defaults, RequireApprovalForks)
	is, err := json.MarshalIndent(NewSettingsSchema(server, true), "", "  ")
	require.NoError(t, err)
	if *updateSchema {
		require.NoError(t, os.WriteFile(file, append(is, '\n'), 0o644))
	}
	was, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.JSONEq(t, string(is), string(was), "run the test with -update-schema, then prettier, and commit "+file)
}

// TestSettingsSchemaConfigPaths: where the config is looked for is as the server is set to.
func TestSettingsSchemaConfigPaths(t *testing.T) {
	const about = "The file, or with a slash at its end the folder, of the workflows."
	for _, test := range []struct {
		paths              []string
		about, placeholder string
	}{
		{nil, about, ""},
		{[]string{"ci/"}, about + " Empty: ci/.", "ci/"},
		{[]string{"ci/", "ci.yaml"}, about + " Empty: ci/, then ci.yaml.", "ci/"},
		{[]string{"a/", "b", "c", "d"}, about + " Empty: a/, then b, c and d.", "a/"},
	} {
		schema := NewSettingsSchema(&ServerSettings{ConfigPaths: test.paths}, true)
		i := slices.IndexFunc(schema.Settings, func(s SettingSpec) bool { return s.Key == ConfigFile.Key() })
		assert.Equal(t, test.about, schema.Settings[i].About)
		assert.Equal(t, test.placeholder, schema.Settings[i].Placeholder)
	}
}

// TestSettingsSchema: no setting is without words, a section or somebody who may
// change it, and what the schema offers is what a patch takes: each option, and none
// else, at the levels it names, from those it names.
func TestSettingsSchema(t *testing.T) {
	server := &ServerSettings{MaxTimeoutMinutes: 120}
	TimeoutMinutes.Set(&server.Defaults, 90)
	schema := NewSettingsSchema(server, true)
	rights := []SettingRight{SettingForReaders, SettingForPushers, SettingForAdmins, SettingForServerAdmins}
	checkLevels := func(key string, levels []SettingsAt) {
		assert.NotEmpty(t, levels, key)
		for _, at := range levels {
			assert.Contains(t, rights, at.See, key)
			assert.Contains(t, rights, at.Change, key)
			assert.True(t, at.See.Within(at.Change), "who changes %s of %s sees it", key, at.Level)
		}
	}
	sections := make(map[string]SettingsSection)
	for _, s := range schema.Sections {
		assert.NotContains(t, sections, s.Key)
		sections[s.Key] = s
		assert.NotEmpty(t, s.Title, s.Key)
		assert.NotEmpty(t, s.About, s.Key)
		assert.NotEmpty(t, s.Words, s.Key)
		checkLevels(s.Key, s.Levels)
	}
	var keys []string
	for _, s := range schema.Settings {
		assert.Regexp(t, regexp.MustCompile(`^[a-z_]+(\.[a-z_]+)*$`), s.Key)
		keys = append(keys, s.Key)
		section, ok := sections[s.Section]
		assert.True(t, ok, "%s has a section", s.Key)
		assert.NotEmpty(t, s.Title, s.Key)
		assert.NotEmpty(t, s.About, s.Key)
		assert.NotEmpty(t, s.Words, s.Key)
		checkLevels(s.Key, s.Levels)

		assert.Contains(t, []SettingHolds{HoldsAtOnce, HoldsNextPipeline}, s.Holds, s.Key)

		good, bad := valuesOf(t, s)
		at := s.Levels[0].Level
		for _, value := range good {
			patch := SettingsPatch{s.Key: value}
			require.NoError(t, patch.Validate(at, SettingForServerAdmins, server), "%s: %s", s.Key, value)
			stored, err := patch.Apply("")
			require.NoError(t, err)
			read, err := ReadSettings(at, stored)
			require.NoError(t, err, stored)
			if s.Type != SettingMap {
				assert.Contains(t, read.values, s.Key)
			}
			again, err := patch.Apply(stored)
			require.NoError(t, err)
			assert.Equal(t, stored, again, "the same change is of the same version")
		}
		for _, value := range bad {
			assert.ErrorContains(t, SettingsPatch{s.Key: json.RawMessage(value)}.Validate(at, SettingForServerAdmins, server), s.Key+": ", value)
		}
		value := good[0]
		for _, level := range []SettingsLevel{SettingsRepo, SettingsOrg, SettingsServer} {
			at := slices.IndexFunc(s.Levels, func(at SettingsAt) bool { return at.Level == level })
			for _, right := range rights {
				for _, value := range []json.RawMessage{value, nil} {
					err := SettingsPatch{s.Key: value}.Validate(level, right, server)
					if at < 0 {
						assert.ErrorContains(t, err, s.Key+": is ")
						assert.NotErrorIs(t, err, ErrSettingRight)
						continue
					}
					assert.True(t, slices.ContainsFunc(section.Levels, func(in SettingsAt) bool {
						return in.Level == level && in.See == s.Levels[at].See && in.Change.Within(s.Levels[at].Change)
					}), "%s is in its section", s.Key)
					if s.Levels[at].Change.Within(right) {
						assert.NoError(t, err)
					} else {
						assert.ErrorIs(t, err, ErrSettingRight, "%s of %s by %s", s.Key, level, right)
					}
				}
			}
		}
	}
	assert.Equal(t, SettingKeys(), keys)
	for i, is := range ResolveSettings(server.Below(nil, nil)).All() {
		if spec := schema.Settings[i]; spec.Key != Visibility.Key() && spec.Type != SettingMap {
			assert.Equal(t, is.Value, spec.Default, "what holds when nobody sets %s", spec.Key)
		} else {
			assert.Nil(t, spec.Default, spec.Key)
		}
		assert.Equal(t, schema.Settings[i].Key == TimeoutMinutes.Key(), schema.Settings[i].Max == 120)
	}

	agents := func(orgAgents bool) []SettingsAt {
		all := NewSettingsSchema(server, orgAgents).Sections
		return all[slices.IndexFunc(all, func(s SettingsSection) bool { return s.Key == "agents" })].Levels
	}
	assert.Len(t, agents(true), 2)
	assert.Len(t, agents(false), 1)
}

// valuesOf are values a setting takes, and what it does not.
func valuesOf(t *testing.T, s SettingSpec) (good []json.RawMessage, bad []string) {
	quoted := func(o SettingOption) json.RawMessage { return json.RawMessage(fmt.Sprintf("%q", o.Value)) }
	bad = []string{`{"a":{}}`, `[1]`, `1.5`}
	add := func(values ...string) {
		for _, value := range values {
			good = append(good, json.RawMessage(value))
		}
	}
	if s.Type != SettingOneOf && s.Type != SettingSomeOf {
		assert.Empty(t, s.Options, s.Key)
	}
	switch s.Type {
	case SettingOneOf:
		for _, option := range s.Options {
			assert.NotEmpty(t, option.Title, s.Key)
			good = append(good, quoted(option))
		}
		bad = append(bad, `"else"`, `""`, `true`)
	case SettingSomeOf:
		for _, option := range s.Options {
			good = append(good, json.RawMessage("["+string(quoted(option))+"]"))
		}
		add(`[]`)
		bad = append(bad, `["else"]`, `"push"`, `[""]`)
	case SettingBool:
		add(`true`, `false`)
		bad = append(bad, `"true"`, `1`)
	case SettingMinutes:
		add(`1`, `90`, `525600`)
		bad = append(bad, `0`, `-1`, `"60"`, `525601`, `99999999999999999999`)
	case SettingText:
		add(`""`, `"https://a.b/c"`)
		bad = append(bad, `true`, `"a\nb"`, `"`+strings.Repeat("a", 501)+`"`)
	case SettingList:
		add(`[]`, `["a","b"]`)
		bad = append(bad, `"a"`, `[""]`, `["a\u0000"]`)
	case SettingMap:
		add(`{}`)
		bad = []string{`[1]`, `"a"`}
	default:
		t.Errorf("%s is of the type %q", s.Key, s.Type)
	}
	return good, bad
}

func TestSettingValues(t *testing.T) {
	server := &ServerSettings{MaxTimeoutMinutes: 120}
	check := func(patch SettingsPatch, right SettingRight) error {
		return patch.Validate(SettingsRepo, right, server)
	}

	assert.NoError(t, check(TimeoutMinutes.Patch(120), SettingForAdmins))
	assert.NoError(t, check(TimeoutMinutes.Patch(121), SettingForServerAdmins))
	err := check(TimeoutMinutes.Patch(121), SettingForAdmins)
	require.ErrorIs(t, err, ErrSettingRight)
	assert.EqualError(t, err, "timeout_minutes: you may not change it to more than 120: only an admin of the server may")
	assert.NoError(t, TimeoutMinutes.Patch(500).Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)), "a server without a limit")
	assert.ErrorIs(t, check(TrustedVolumes.Patch(false), SettingForAdmins), ErrSettingRight)
	assert.ErrorContains(t, TrustedVolumes.Patch(true).Validate(SettingsOrg, SettingForServerAdmins, server), "trusted.volumes: is set for each repository, not for an organization")

	var hundred []string
	for i := range 100 {
		hundred = append(hundred, fmt.Sprint("user", i))
	}
	assert.NoError(t, check(ApprovalNeverFor.Patch(hundred), SettingForAdmins))
	assert.ErrorContains(t, check(ApprovalNeverFor.Patch(append(hundred, "one more")), SettingForAdmins), "want 100 at most")

	for _, address := range []string{"ftp://a.b", "a.b/c", "https://", "javascript:alert(1)"} {
		assert.ErrorContains(t, check(SecretExtensionURL.Patch(address), SettingForAdmins), "want an http or https address", address)
	}
	told := SettingsPatch{SecretExtensionURL.Key(): []byte(`"https://u:p@a.b"`), TimeoutMinutes.Key(): []byte("5"), RegistryExtensionURL.Key(): nil}.Told()
	assert.Equal(t, map[string]string{SecretExtensionURL.Key(): "(not told)", TimeoutMinutes.Key(): "5", RegistryExtensionURL.Key(): ""}, told)

	stored, err := SettingsPatch{
		ApprovalNeverFor.Key():     []byte(`[" b", "a", "b"]`),
		CancelPreviousEvents.Key(): []byte(`["tag", "push", "push"]`),
		ConfigFile.Key():           []byte(`" .ci/ "`),
	}.Apply("")
	require.NoError(t, err)
	assert.JSONEq(t, `{"approval.never_for":["b","a"],"cancel_previous.events":["push","tag"],"config_file":".ci/"}`, stored)
}

// TestRepoVisibility: as it is set, else as on the forge; what cannot be read hides
// the repo.
func TestRepoVisibility(t *testing.T) {
	for _, tt := range []struct {
		repo Repo
		want RepoVisibility
	}{
		{Repo{}, VisibilityPublic},
		{Repo{IsSCMPrivate: true}, VisibilityPrivate},
		{Repo{IsSCMPrivate: true, ForgeVisibility: VisibilityInternal}, VisibilityInternal},
		{Repo{Settings: `{"visibility":"private"}`}, VisibilityPrivate},
		{Repo{Settings: `{"visibility":"public"}`, IsSCMPrivate: true}, VisibilityPublic},
		{Repo{Settings: `{"visibility":"friends"}`}, VisibilityPrivate},
		{Repo{Settings: `{"config_file":"visibility"}`}, VisibilityPublic},
		{Repo{Settings: `{"visibility":"public","timeout_minutes":"long"}`, IsSCMPrivate: true}, VisibilityPublic},
		{Repo{Settings: `{"visibility":null,"timeout_minutes":"long"}`}, VisibilityPublic},
		{Repo{Settings: `{"visibility":`}, VisibilityPrivate},
	} {
		assert.Equal(t, tt.want, tt.repo.Visibility(), "%+v", tt.repo)
		own, _ := ReadSettings(SettingsRepo, tt.repo.Settings)
		is := Visibility.Is(ResolveSettings(new(ServerSettings).Below([]LevelSettings{{Settings: own}}, &tt.repo)))
		assert.Equal(t, tt.want, is.Value, "as the settings tell it")
	}
	server := new(ServerSettings)
	server.Below(nil, &Repo{})
	assert.Equal(t, Settings{}, server.Defaults, "what is of one repo is not left for the next")
}

// TestRepoPatchChanges: each field that is sent is set, and none else.
func TestRepoPatchChanges(t *testing.T) {
	is := ResolveSettings(new(ServerSettings).Below(nil, &Repo{}))
	told, err := json.Marshal(NewAPIRepo(&Repo{ID: 1}, is, SettingForAdmins))
	require.NoError(t, err)
	patch := new(RepoPatch)
	require.NoError(t, json.Unmarshal(told, patch))
	changes := patch.Changes()
	for _, of := range settings {
		if of.spec.Section == sectionPulls { // not of API v1
			assert.NotContains(t, changes, of.spec.Key)
		} else {
			assert.Contains(t, changes, of.spec.Key)
		}
	}

	// each field alone sets its setting, and none else
	v := reflect.ValueOf(patch).Elem()
	fields := make(map[string]RepoPatch)
	for i := range v.NumField() {
		if field := v.Type().Field(i); field.Name != "Trusted" {
			var alone RepoPatch
			reflect.ValueOf(&alone).Elem().Field(i).Set(v.Field(i))
			fields[field.Name] = alone
		}
	}
	fields["Network"] = RepoPatch{Trusted: &TrustedConfigurationPatch{Network: new(true)}}
	fields["Volumes"] = RepoPatch{Trusted: &TrustedConfigurationPatch{Volumes: new(true)}}
	fields["Security"] = RepoPatch{Trusted: &TrustedConfigurationPatch{Security: new(true)}}
	set := make(map[string]string)
	for name, alone := range fields {
		for key := range alone.Changes() {
			set[name] += key
		}
	}
	assert.Equal(t, map[string]string{
		"Config": "config_file", "RequireApproval": "approval.required_for", "ApprovalAllowedUsers": "approval.never_for", "Timeout": "timeout_minutes",
		"Visibility": "visibility", "AllowPull": "accept.pull_requests", "AllowDeploy": "accept.deployments",
		"CancelPreviousPipelineEvents": "cancel_previous.events", "CancelPreviousDefaultBranch": "cancel_previous.default_branch",
		"NetrcTrusted": "git_credentials.images", "Network": "trusted.network", "Volumes": "trusted.volumes", "Security": "trusted.security",
		"ConfigExtensionEndpoint": "extensions.config.url", "ConfigExtensionExclusive": "extensions.config.only", "ConfigExtensionNetrc": "extensions.config.netrc",
		"RegistryExtensionEndpoint": "extensions.registry.url", "RegistryExtensionNetrc": "extensions.registry.netrc",
		"SecretExtensionEndpoint": "extensions.secrets.url", "SecretExtensionNetrc": "extensions.secrets.netrc",
	}, set)

	assert.Empty(t, new(RepoPatch).Changes())
	patch = &RepoPatch{Timeout: new(int64(60)), Trusted: &TrustedConfigurationPatch{Volumes: new(true)}}
	assert.Equal(t, SettingsPatch{TimeoutMinutes.Key(): []byte("60"), TrustedVolumes.Key(): []byte("true")}, patch.Changes())
}

// TestSettingsUnread: where what is stored cannot be read the repo is hidden, everything
// waits for an approval, and nothing stored there is lost by a change.
func TestSettingsUnread(t *testing.T) {
	for _, tt := range []struct{ stored, visibility, approval string }{
		{`{"visibility":"public"`, "private", "all_events"},
		{`[1]`, "private", "all_events"},
		{`{"approval.required_for":"some","visibility":"public"}`, "public", "all_events"},
		{`{"approval.required_for":"none","visibility":"some"}`, "private", "none"},
		{`{"timeout_minutes":"long"}`, "public", "forks"},
	} {
		own, err := ReadSettings(SettingsRepo, tt.stored)
		require.Error(t, err, tt.stored)
		repo := &Repo{Settings: tt.stored}
		is := ResolveSettings(new(ServerSettings).Below([]LevelSettings{{Settings: own}}, repo))
		assert.EqualValues(t, tt.visibility, Visibility.In(is), tt.stored)
		assert.EqualValues(t, tt.visibility, repo.Visibility(), tt.stored)
		assert.EqualValues(t, tt.approval, ApprovalRequiredFor.In(is), tt.stored)
	}
	// an organization does not say who sees its repos, but whose pipelines wait
	org, err := ReadSettings(SettingsOrg, "{")
	require.Error(t, err)
	assert.Nil(t, Visibility.Own(&org))
	assert.Equal(t, new(RequireApprovalAllEvents), ApprovalRequiredFor.Own(&org))

	for _, stored := range []string{`{"visibility":"public"`, `[1]`, `x`} {
		_, err := TimeoutMinutes.Patch(5).Apply(stored)
		var refused *SettingError
		require.ErrorAs(t, err, &refused, stored)
		assert.ErrorContains(t, err, "cannot be read")
	}
}

// TestSettingsRegister: each key names one setting; that of a repo alone is read without
// its organization.
func TestSettingsRegister(t *testing.T) {
	assert.Panics(t, func() { register(&setting{spec: SettingSpec{Key: TimeoutMinutes.Key()}}) })
	assert.Nil(t, Visibility.spec.at(SettingsOrg), "Repo.Visibility knows no organization: it is to read it too before one may set it")
	var sections []string
	for _, of := range settings {
		sections = append(sections, of.spec.Section)
	}
	assert.Equal(t, []string{sectionPulls, sectionBuilds, sectionAccess, sectionExtensions}, slices.Compact(sections), "in the order they are declared")
	assert.Equal(t, []string{ReviewBeforeMerge.Key(), SettingTrackers, TimeoutMinutes.Key(), ConfigFile.Key()}, SettingKeys()[:4])
}

// TestSettingsDocs: the page of the docs has a row for each setting, with whether an
// organization sets it too, and none else.
func TestSettingsDocs(t *testing.T) {
	page, err := os.ReadFile("../../docs/docs/20-usage/75-project-settings.md")
	require.NoError(t, err)
	rows := make(map[string]string)
	for _, row := range regexp.MustCompile("(?m)^\\| `([a-z_.]+)` +\\| (yes|no) +\\| \\S").FindAllStringSubmatch(string(page), -1) {
		assert.NotContains(t, rows, row[1])
		rows[row[1]] = row[2]
	}
	want := make(map[string]string)
	for _, of := range settings {
		want[of.spec.Key] = "no"
		if of.spec.at(SettingsOrg) != nil {
			want[of.spec.Key] = "yes"
		}
	}
	assert.Equal(t, want, rows)
}
