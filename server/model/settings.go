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
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// SettingsLevel is where a setting is set: of the server, of an organization or
// of a repo, the nearer one in place of the farther.
type SettingsLevel string

const (
	SettingsServer SettingsLevel = "server"
	SettingsOrg    SettingsLevel = "org"
	SettingsRepo   SettingsLevel = "repo"
	// SettingsDefault is where a value comes from that no level sets.
	SettingsDefault SettingsLevel = "default"
)

// SettingsKey is the key the settings of the server have in its config.
const SettingsKey = "settings"

// SettingsOf names whose settings are meant; ID is 0 of the server.
type SettingsOf struct {
	Level SettingsLevel
	ID    int64
}

// ReviewRule tells whether a pull request is to be reviewed before it is merged.
type ReviewRule string

const (
	// ReviewRequired: somebody is to be asked, and to approve.
	ReviewRequired ReviewRule = "required"
	// ReviewNotRequired: one nobody was asked to review may be merged as it is.
	ReviewNotRequired ReviewRule = "not_required"
)

// Settings are what one level sets, or what a repo has of all of them. A zero
// value is not set: it is inherited.
type Settings struct {
	ReviewBeforeMerge ReviewRule
}

// SettingReviewBeforeMerge is the key of Settings.ReviewBeforeMerge.
const SettingReviewBeforeMerge = "review_before_merge"

// setting is how one of Settings is read and inherited. A new one is a row of
// settings: one of a single value takes the nearest, a list of rules merges them
// by their key.
type setting struct {
	key string
	// levels are those it may be set at, none for every one: elsewhere a write is
	// refused, and what is stored all the same does not hold
	levels []SettingsLevel
	// read takes the value of a level, the error telling what is wanted
	read func(s *Settings, value json.RawMessage) error
	// inherit takes from a level farther away what s does not set
	inherit func(s, from *Settings)
	// judges: what the open pull requests wait for follows from it
	judges bool
}

var settings = []setting{
	{
		key: SettingReviewBeforeMerge,
		read: func(s *Settings, value json.RawMessage) error {
			var rule ReviewRule
			if json.Unmarshal(value, &rule) != nil || rule != ReviewRequired && rule != ReviewNotRequired {
				return fmt.Errorf("want %q, %q, or null to inherit it", ReviewRequired, ReviewNotRequired)
			}
			s.ReviewBeforeMerge = rule
			return nil
		},
		inherit: func(s, from *Settings) {
			if s.ReviewBeforeMerge == "" {
				s.ReviewBeforeMerge = from.ReviewBeforeMerge
			}
		},
		judges: true,
	},
}

// LevelSettings are the settings one level sets.
type LevelSettings struct {
	Level SettingsLevel
	Settings
}

// PullAround is what else than its row a pull request is judged by.
type PullAround struct {
	// MainOwner is who is to repair the default branch for it to pass, empty
	// when nobody is.
	MainOwner string
	// Settings are those of its repo, inherited ones too.
	Settings Settings
}

func (s *setting) setAt(level SettingsLevel) bool {
	return len(s.levels) == 0 || slices.Contains(s.levels, level)
}

func settingOf(key string) *setting {
	i := slices.IndexFunc(settings, func(s setting) bool { return s.key == key })
	if i < 0 {
		return nil
	}
	return &settings[i]
}

// SettingKeys are the keys of the settings there are.
func SettingKeys() []string {
	keys := make([]string, len(settings))
	for i := range settings {
		keys[i] = settings[i].key
	}
	return keys
}

// ReadSettings are the settings a level stores, as JSON. What this server does
// not know, a key or a value of one, is as if it were not set: a newer one wrote
// it.
func ReadSettings(stored string) Settings {
	var s Settings
	for key, value := range storedSettings(stored) {
		if of := settingOf(key); of != nil {
			_ = of.read(&s, value)
		}
	}
	return s
}

func storedSettings(stored string) map[string]json.RawMessage {
	var values map[string]json.RawMessage
	if stored == "" || json.Unmarshal([]byte(stored), &values) != nil {
		return nil
	}
	return values
}

// InheritLevels are the settings that hold of levels, the nearest first.
func InheritLevels(levels []LevelSettings) Settings {
	var s Settings
	for i := range levels {
		for j := range settings {
			if settings[j].setAt(levels[i].Level) {
				settings[j].inherit(&s, &levels[i].Settings)
			}
		}
	}
	return s
}

// SettingsPatch are the settings a level is to have, by key: null for one to be
// inherited again. Those not in it stay.
type SettingsPatch map[string]json.RawMessage

// Validate tells what is wrong with the first, by key, that cannot be taken at
// the level.
func (p SettingsPatch) Validate(level SettingsLevel) error {
	keys := make([]string, 0, len(p))
	for key := range p {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		of := settingOf(key)
		if of == nil {
			return fmt.Errorf("%.100q: no such setting, there are: %s", key, strings.Join(SettingKeys(), ", "))
		}
		if !of.setAt(level) {
			return fmt.Errorf("%s: is not set at the level %s, only at: %s", key, level, joinLevels(of.levels))
		}
		if isNull(p[key]) {
			continue
		}
		if err := of.read(new(Settings), p[key]); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// Judges tells whether what the open pull requests wait for may be another with
// it.
func (p SettingsPatch) Judges() bool {
	for key := range p {
		if of := settingOf(key); of != nil && of.judges {
			return true
		}
	}
	return false
}

// Apply gives what a level stores with the patch in it, "" for nothing. What a
// newer server stored there stays.
func (p SettingsPatch) Apply(stored string) (string, error) {
	values := storedSettings(stored)
	if values == nil {
		values = make(map[string]json.RawMessage, len(p))
	}
	for key, value := range p {
		if isNull(value) {
			delete(values, key)
		} else {
			values[key] = value
		}
	}
	if len(values) == 0 {
		return "", nil
	}
	next, err := json.Marshal(values)
	return string(next), err
}

func joinLevels(levels []SettingsLevel) string {
	names := make([]string, len(levels))
	for i, level := range levels {
		names[i] = string(level)
	}
	return strings.Join(names, ", ")
}

func isNull(value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	return len(value) == 0 || bytes.Equal(value, []byte("null"))
}
