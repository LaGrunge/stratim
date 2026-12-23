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

package view

import (
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// SettingsView are the settings that hold at a level, each with where it comes
// from.
type SettingsView struct {
	// Level is repo, org or server.
	Level string `json:"level"`
	// ID is that of the repo or the organization, Name its name: none of the
	// server.
	ID       int64          `json:"id,omitempty"`
	Name     string         `json:"name,omitempty"`
	Settings SettingsValues `json:"settings"`
} //	@name	SettingsView

// SettingsValues are the settings by key. More may come; one that only admins of
// the level may see is absent for the others.
type SettingsValues struct {
	// ReviewBeforeMerge is required, or not_required: then a pull request nobody
	// was asked to review waits for its author to merge it, not for a reviewer.
	// One somebody was asked to review waits for them all the same.
	ReviewBeforeMerge SettingValue `json:"review_before_merge"`
} //	@name	SettingsValues

// SettingValue is a setting of a single value.
type SettingValue struct {
	// Value is what holds.
	Value string `json:"value"`
	// From is the level that sets it: repo, org, server, or default when none
	// does.
	From string `json:"from"`
	// Own is what this level sets itself, absent when it inherits.
	Own string `json:"own,omitempty"`
} //	@name	SettingValue

// NewSettingsView tells the settings of the levels, the nearest first: that is
// the one asked of.
func NewSettingsView(id int64, name string, levels []model.LevelSettings) *SettingsView {
	v := &SettingsView{ID: id, Name: name}
	if len(levels) > 0 {
		v.Level = string(levels[0].Level)
	}
	v.Settings.ReviewBeforeMerge = settingValue(levels, string(model.ReviewRequired), func(s *model.Settings) string { return string(s.ReviewBeforeMerge) })
	return v
}

// settingValue is a setting of a single value: that of the nearest level that
// has it.
func settingValue(levels []model.LevelSettings, byDefault string, of func(*model.Settings) string) SettingValue {
	v := SettingValue{Value: byDefault, From: string(model.SettingsDefault)}
	for i := range levels {
		is := of(&levels[i].Settings)
		if i == 0 {
			v.Own = is
		}
		if is != "" {
			v.Value, v.From = is, string(levels[i].Level)
			break
		}
	}
	return v
}

// RepoSettings are the settings of a repo, by id or full name, for whoever may
// read it.
func (s *Service) RepoSettings(a *Access, ref string) (*SettingsView, error) {
	repo, err := a.FindRepo(ref)
	if err != nil {
		return nil, err
	}
	levels, err := a.Store().Settings(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID})
	if err != nil {
		return nil, notFoundOr(err)
	}
	return NewSettingsView(repo.ID, repo.FullName, levels), nil
}
