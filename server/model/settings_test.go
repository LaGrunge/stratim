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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadSettings(t *testing.T) {
	yes, no := new(ReviewRequired), new(ReviewNotRequired)
	for stored, want := range map[string]struct {
		rule    *ReviewRule
		skipped string
	}{
		"":                                   {},
		"{}":                                 {},
		"null":                               {},
		"[1]":                                {skipped: "not an object"},
		"{not json":                          {skipped: "not an object"},
		`{"review_before_merge":"required"}`: {rule: yes},
		`{"review_before_merge":"as_forge"}`: {skipped: "review_before_merge: not a value"}, // of a newer server
		`{"review_before_merge":{"main":1}}`: {skipped: "review_before_merge: not a value"},
		`{"review_before_merge":""}`:         {skipped: "review_before_merge: not a value"},
		`{"review_before_merge":null}`:       {},
		`{"new":[1],"review_before_merge":"not_required"}`: {rule: no},
	} {
		got, err := ReadSettings(SettingsRepo, stored)
		assert.Equal(t, want.rule, ReviewBeforeMerge.Own(&got), stored)
		if want.skipped == "" {
			assert.NoError(t, err, stored)
		} else {
			assert.ErrorContains(t, err, want.skipped, stored)
		}
	}
}

func TestResolveSettings(t *testing.T) {
	repo := SettingsSource{Level: SettingsRepo, ID: 7, Name: "o/a"}
	org := SettingsSource{Level: SettingsOrg, ID: 3, Name: "o"}
	none := SettingsSource{Level: SettingsDefault}
	yes, no := new(ReviewRequired), new(ReviewNotRequired)
	for _, tt := range []struct {
		repo, org *ReviewRule
		want      SettingInForce[ReviewRule]
	}{
		{nil, nil, SettingInForce[ReviewRule]{Value: ReviewRequired, From: none, Inherited: ReviewRequired}},
		{nil, no, SettingInForce[ReviewRule]{Value: ReviewNotRequired, From: org, Inherited: ReviewNotRequired}},
		{no, nil, SettingInForce[ReviewRule]{Value: ReviewNotRequired, From: repo, Own: no, Inherited: ReviewRequired}},
		{yes, no, SettingInForce[ReviewRule]{Value: ReviewRequired, From: repo, Own: yes, Inherited: ReviewNotRequired}},
	} {
		levels := []LevelSettings{{SettingsSource: repo}, {SettingsSource: org}, {SettingsSource: none}}
		for i, rule := range []*ReviewRule{tt.repo, tt.org} {
			if rule != nil {
				ReviewBeforeMerge.Set(&levels[i].Settings, *rule)
			}
		}
		assert.Equal(t, tt.want, ReviewBeforeMerge.Is(ResolveSettings(levels)))
	}
	var set Settings
	ReviewBeforeMerge.Set(&set, *no)
	alone := ReviewBeforeMerge.Is(ResolveSettings([]LevelSettings{{SettingsSource: org, Settings: set}}))
	assert.Equal(t, SettingInForce[ReviewRule]{Value: ReviewNotRequired, From: org, Own: no, Inherited: ReviewRequired}, alone, "asked of the organization")
	assert.Equal(t, ReviewRequired, ReviewBeforeMerge.In(ResolveSettings(nil)))
	assert.Equal(t, ReviewRequired, ReviewBeforeMerge.In(SettingsInForce{}), "never resolved")
}

func TestSettingsPatch(t *testing.T) {
	assert.NoError(t, SettingsPatch{ReviewBeforeMerge.Key(): []byte(`"required"`)}.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)))
	assert.NoError(t, SettingsPatch{ReviewBeforeMerge.Key(): []byte(`null`)}.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)))
	assert.NoError(t, SettingsPatch{}.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)))
	for _, value := range []string{`""`, `"Required"`, `true`, `["required"]`, `{}`} {
		assert.ErrorContains(t, SettingsPatch{ReviewBeforeMerge.Key(): []byte(value)}.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)), "review_before_merge: want", value)
	}
	assert.ErrorContains(t, SettingsPatch{"Review_Before_Merge": []byte(`null`)}.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)), "no such setting, there are: review_before_merge")

	assert.True(t, SettingsPatch{ReviewBeforeMerge.Key(): []byte(`null`)}.Judges())
	assert.False(t, SettingsPatch{}.Judges())

	for _, tt := range []struct{ stored, value, want string }{
		{"", `"required"`, `{"review_before_merge":"required"}`},
		{"", `null`, ""},
		{`{"review_before_merge":"required"}`, `null`, ""},
		{`{"new":{"a": 1},"review_before_merge":"required"}`, ` "not_required" `, `{"new":{"a":1},"review_before_merge":"not_required"}`},
		{`{"new":1,"review_before_merge":"required"}`, `null`, `{"new":1}`},
	} {
		got, err := SettingsPatch{ReviewBeforeMerge.Key(): []byte(tt.value)}.Apply(tt.stored)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, tt.stored)
	}
}
