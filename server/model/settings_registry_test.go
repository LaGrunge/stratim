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
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSettingsSchema: no setting is without words, a section or somebody who may
// change it, and what the schema offers is what a patch takes: each option, and none
// else, at the levels it names, from those it names.
func TestSettingsSchema(t *testing.T) {
	schema := NewSettingsSchema(true)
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

		value := json.RawMessage("{}")
		if s.Type == SettingOneOf {
			assert.True(t, slices.ContainsFunc(s.Options, func(o SettingOption) bool { return o.Value == fmt.Sprint(s.Default) }), "the default of %s", s.Key)
			for _, option := range s.Options {
				value = json.RawMessage(fmt.Sprintf("%q", option.Value))
				assert.NoError(t, SettingsPatch{s.Key: value}.Validate(s.Levels[0].Level, SettingForServerAdmins), s.Key)
				read, err := ReadSettings(fmt.Sprintf(`{%q: %s}`, s.Key, value))
				require.NoError(t, err)
				assert.NotEqual(t, Settings{}, read)
			}
			assert.Error(t, SettingsPatch{s.Key: []byte(`"else"`)}.Validate(s.Levels[0].Level, SettingForServerAdmins), s.Key)
		} else {
			assert.Equal(t, SettingMap, s.Type, s.Key)
			assert.Empty(t, s.Options, s.Key)
		}
		for _, level := range []SettingsLevel{SettingsRepo, SettingsOrg, SettingsServer} {
			at := slices.IndexFunc(s.Levels, func(at SettingsAt) bool { return at.Level == level })
			for _, right := range rights {
				for _, value := range []json.RawMessage{value, nil} {
					err := SettingsPatch{s.Key: value}.Validate(level, right)
					if at < 0 {
						assert.ErrorContains(t, err, s.Key+": is not set of "+string(level))
						assert.NotErrorIs(t, err, ErrSettingRight)
						continue
					}
					assert.True(t, slices.ContainsFunc(section.Levels, func(in SettingsAt) bool { return in == s.Levels[at] }), "%s is in its section", s.Key)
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
	assert.Equal(t, schema.Settings[0].Default, ResolveSettings(nil).ReviewBeforeMerge.Value, "what holds when nobody sets it")

	agents := func(orgAgents bool) []SettingsAt {
		all := NewSettingsSchema(orgAgents).Sections
		return all[slices.IndexFunc(all, func(s SettingsSection) bool { return s.Key == "agents" })].Levels
	}
	assert.Len(t, agents(true), 2)
	assert.Len(t, agents(false), 1)
}
