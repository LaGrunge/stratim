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
	free := Settings{ReviewBeforeMerge: ReviewNotRequired}
	for stored, want := range map[string]Settings{
		"":                                   {},
		"{}":                                 {},
		"null":                               {},
		"[1]":                                {},
		"{not json":                          {},
		`{"review_before_merge":"required"}`: {ReviewBeforeMerge: ReviewRequired},
		`{"review_before_merge":"as_forge"}`: {}, // of a newer server
		`{"review_before_merge":{"main":1}}`: {},
		`{"review_before_merge":null}`:       {},
		`{"new":[{"a":1}],"review_before_merge":"not_required"}`: free,
	} {
		assert.Equal(t, want, ReadSettings(stored), stored)
	}
}

func TestInheritLevels(t *testing.T) {
	levels := func(rules ...ReviewRule) (levels []LevelSettings) {
		for _, rule := range rules {
			levels = append(levels, LevelSettings{ReviewBeforeMerge: rule})
		}
		return levels
	}
	const yes, no = ReviewRequired, ReviewNotRequired
	for _, tt := range []struct {
		levels []LevelSettings // repo, org, server
		want   ReviewRule
	}{
		{nil, ""},
		{levels("", "", ""), ""},
		{levels("", "", no), no},
		{levels("", yes, no), yes},
		{levels(no, yes, yes), no},
		{levels(yes, no, no), yes},
		{levels(no, "", yes), no},
	} {
		assert.Equal(t, tt.want, InheritLevels(tt.levels).ReviewBeforeMerge, "%v", tt.levels)
	}
}

func TestSettingsPatch(t *testing.T) {
	assert.NoError(t, SettingsPatch{SettingReviewBeforeMerge: []byte(`"required"`)}.Validate())
	assert.NoError(t, SettingsPatch{SettingReviewBeforeMerge: []byte(`null`)}.Validate())
	assert.NoError(t, SettingsPatch{}.Validate())
	for _, value := range []string{`""`, `"Required"`, `true`, `["required"]`, `{}`} {
		assert.ErrorContains(t, SettingsPatch{SettingReviewBeforeMerge: []byte(value)}.Validate(), "review_before_merge: want", value)
	}
	assert.ErrorContains(t, SettingsPatch{"Review_Before_Merge": []byte(`null`)}.Validate(), "no such setting, there are: review_before_merge")

	assert.True(t, SettingsPatch{SettingReviewBeforeMerge: []byte(`null`)}.Judges())
	assert.False(t, SettingsPatch{}.Judges())

	for _, tt := range []struct{ stored, value, want string }{
		{"", `"required"`, `{"review_before_merge":"required"}`},
		{"", `null`, ""},
		{`{"review_before_merge":"required"}`, `null`, ""},
		{`{"new":{"a": 1},"review_before_merge":"required"}`, ` "not_required" `, `{"new":{"a":1},"review_before_merge":"not_required"}`},
		{`{"new":1,"review_before_merge":"required"}`, `null`, `{"new":1}`},
		{"broken", `"required"`, `{"review_before_merge":"required"}`},
	} {
		got, err := SettingsPatch{SettingReviewBeforeMerge: []byte(tt.value)}.Apply(tt.stored)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, tt.stored)
	}
}
