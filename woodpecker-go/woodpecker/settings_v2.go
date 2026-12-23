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

package woodpecker

import "fmt"

const (
	pathRepoSettings   = "%s/api/v2/repos/%d/settings"
	pathOrgSettings    = "%s/api/v2/orgs/%d/settings"
	pathServerSettings = "%s/api/v2/settings"
)

// The values of SettingsValues.ReviewBeforeMerge.
const (
	ReviewRequired    = "required"
	ReviewNotRequired = "not_required"
)

// SettingReviewBeforeMerge is the key of SettingsValues.ReviewBeforeMerge in a
// SettingsPatch.
const SettingReviewBeforeMerge = "review_before_merge"

// SettingsView are the settings that hold at a level: of a repo, an organization
// or the server.
type SettingsView struct {
	// Level is repo, org or server.
	Level string `json:"level"`
	// ID is that of the repo or the organization, Name its name: none of the
	// server.
	ID       int64          `json:"id,omitempty"`
	Name     string         `json:"name,omitempty"`
	Settings SettingsValues `json:"settings"`
}

// SettingsValues are the settings by key.
type SettingsValues struct {
	// ReviewBeforeMerge is ReviewRequired or ReviewNotRequired.
	ReviewBeforeMerge SettingValue `json:"review_before_merge"`
}

// SettingValue is a setting of a single value.
type SettingValue struct {
	// Value is what holds.
	Value string `json:"value"`
	// From is the level that sets it: repo, org, server, or default when none
	// does.
	From string `json:"from"`
	// Own is what this level sets itself, empty when it inherits.
	Own string `json:"own,omitempty"`
}

// SettingsPatch are the settings to change by key: nil has one inherited again,
// those left out stay.
type SettingsPatch map[string]any

// RepoSettings returns the settings of a repo.
func (c *client) RepoSettings(repoID int64) (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.get(fmt.Sprintf(pathRepoSettings, c.addr, repoID), out)
}

// RepoSettingsPatch changes the settings of a repo, and returns those that hold
// then.
func (c *client) RepoSettingsPatch(repoID int64, in SettingsPatch) (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.patch(fmt.Sprintf(pathRepoSettings, c.addr, repoID), in, out)
}

// OrgSettings returns the settings of an organization.
func (c *client) OrgSettings(orgID int64) (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.get(fmt.Sprintf(pathOrgSettings, c.addr, orgID), out)
}

// OrgSettingsPatch changes the settings of an organization, and returns those
// that hold then.
func (c *client) OrgSettingsPatch(orgID int64, in SettingsPatch) (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.patch(fmt.Sprintf(pathOrgSettings, c.addr, orgID), in, out)
}

// ServerSettings returns the settings of the server.
func (c *client) ServerSettings() (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.get(fmt.Sprintf(pathServerSettings, c.addr), out)
}

// ServerSettingsPatch changes the settings of the server, and returns those that
// hold then.
func (c *client) ServerSettingsPatch(in SettingsPatch) (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.patch(fmt.Sprintf(pathServerSettings, c.addr), in, out)
}
