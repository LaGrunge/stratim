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
	// Level is repo or org.
	Level string `json:"level"`
	// ID is that of the repo or the organization, Name its name.
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// CanChange tells whether who asks may change them, as their permission was
	// last told by the forge.
	CanChange bool           `json:"can_change"`
	Settings  SettingsValues `json:"settings"`
} //	@name	SettingsView

// SettingsValues are the settings by key. More may come; one that only admins of
// the level may see is absent for the others.
type SettingsValues struct {
	// ReviewBeforeMerge is required, or not_required: then a pull request nobody
	// was asked to review waits for its author to merge it, not for a reviewer.
	// One somebody was asked to review waits for them all the same. More values may
	// come.
	ReviewBeforeMerge SettingValue `json:"review_before_merge"`
} //	@name	SettingsValues

// SettingValue is a setting of a single value.
type SettingValue struct {
	// Value is what holds.
	Value string `json:"value"`
	// From is the level that sets it: repo, org, or default when none does. More
	// may come.
	From string `json:"from"`
	// FromID and FromName are the repo or the organization that sets it, absent of
	// the default.
	FromID   int64  `json:"from_id,omitempty"`
	FromName string `json:"from_name,omitempty"`
	// Own is what this level sets itself, absent when it inherits.
	Own *string `json:"own,omitempty"`
	// Inherited is what holds when this level does not set it.
	Inherited string `json:"inherited"`
} //	@name	SettingValue

// NewSettingsView tells the settings of the levels, the nearest first: that is
// the one asked of.
func NewSettingsView(levels []model.LevelSettings, canChange bool) *SettingsView {
	of, is := levels[0], model.ResolveSettings(levels)
	return &SettingsView{
		Level: string(of.Level), ID: of.ID, Name: of.Name, CanChange: canChange,
		Settings: SettingsValues{ReviewBeforeMerge: settingValue(is.ReviewBeforeMerge)},
	}
}

func settingValue[T ~string](is model.SettingInForce[T]) SettingValue {
	v := SettingValue{
		Value: string(is.Value), From: string(is.From.Level), FromID: is.From.ID, FromName: is.From.Name,
		Inherited: string(is.Inherited),
	}
	if is.Own != nil {
		v.Own = new(string(*is.Own))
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
	return NewSettingsView(levels, a.CanAdmin(repo)), nil
}
