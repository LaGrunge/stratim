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
	"cmp"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// SettingsOverrides tell which repos of an organization do not follow what it sets.
type SettingsOverrides struct {
	// Settings are by key those the organization may set, but the maps. One the user
	// sees of no repo is absent.
	Settings map[string]SettingOverrides `json:"settings"`
} //	@name	SettingsOverrides

// SettingOverrides are the repos that set a setting themselves.
type SettingOverrides struct {
	// Repos are how many active repos of the organization there are of which the user
	// sees the setting.
	Repos int `json:"repos"`
	// Own are those of them that set their own, by name.
	Own []SettingOverride `json:"own"`
} //	@name	SettingOverrides

// SettingOverride is what a repo sets itself.
type SettingOverride struct {
	RepoID int64  `json:"repo_id"`
	Repo   string `json:"repo"`
	Value  any    `json:"value"`
	// CanChange tells whether who asks may change it there.
	CanChange bool              `json:"can_change"`
	Changed   *SettingChangedBy `json:"changed,omitempty"`
} //	@name	SettingOverride

// SettingsOverrides tells of the repos of the organization what they set themselves, to
// each what they see of the settings of the repos. Its reads are as many however many
// repos there are.
func (s *Service) SettingsOverrides(a *Access, org *model.Org) (*SettingsOverrides, error) {
	if err := a.Refresh(); err != nil {
		return nil, err
	}
	repos, err := a.Store().OrgRepoList(org, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, err
	}
	a.primePerms(repos)
	repos = slices.DeleteFunc(repos, func(repo *model.Repo) bool { return !repo.IsActive || !a.canRead(repo) })
	slices.SortFunc(repos, func(x, y *model.Repo) int { return cmp.Compare(x.FullName, y.FullName) })
	ids := make([]int64, len(repos))
	for i, repo := range repos {
		ids[i] = repo.ID
	}
	settings, err := a.Store().RepoSettings(ids...)
	if err != nil {
		return nil, err
	}
	log, err := a.Store().SettingsLast(model.SettingsRepo, ids...)
	if err != nil {
		return nil, err
	}
	type place struct {
		repo int64
		key  string
	}
	last := make(map[place]*model.SettingsEntry, len(log))
	for _, e := range log {
		last[place{e.OfID, e.Key}] = e
	}

	told := &SettingsOverrides{Settings: make(map[string]SettingOverrides)}
	rights := a.SettingRights(repos)
	for i, repo := range repos {
		for _, is := range settings[repo.ID].All() {
			key := is.Spec.Key
			if is.Entries != nil || !is.Spec.SetAt(model.SettingsOrg) || !is.Spec.Sees(model.SettingsRepo, rights[i]) {
				continue
			}
			of, ok := told.Settings[key]
			if !ok {
				of.Own = []SettingOverride{}
			}
			of.Repos++
			if is.Own != nil {
				own := SettingOverride{RepoID: repo.ID, Repo: repo.FullName, Value: *is.Own, CanChange: is.Spec.Changes(model.SettingsRepo, rights[i])}
				if e := last[place{repo.ID, key}]; e != nil {
					own.Changed = new(changedBy(e))
				}
				of.Own = append(of.Own, own)
			}
			told.Settings[key] = of
		}
	}
	return told, nil
}
