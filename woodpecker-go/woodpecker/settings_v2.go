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

import (
	"encoding/json"
	"fmt"
)

const (
	pathRepoSettings = "%s/api/v2/repos/%d/settings"
	pathOrgSettings  = "%s/api/v2/orgs/%d/settings"
)

// The values of SettingsValues.ReviewBeforeMerge.
const (
	ReviewRequired    = "required"
	ReviewNotRequired = "not_required"
)

// SettingReviewBeforeMerge is the key of SettingsValues.ReviewBeforeMerge in a
// SettingsPatch.
const SettingReviewBeforeMerge = "review_before_merge"

// SettingTrackers is the key of SettingsValues.Trackers in a SettingsPatch: a
// map[string]*Tracker by prefix, nil for one to be inherited again.
const SettingTrackers = "trackers"

// TrackerSetting is an entry of SettingsValues.Trackers, as SettingValue is of a
// single value.
type TrackerSetting struct {
	Value     Tracker  `json:"value"`
	From      string   `json:"from"`
	FromID    int64    `json:"from_id,omitempty"`
	FromName  string   `json:"from_name,omitempty"`
	Own       *Tracker `json:"own,omitempty"`
	Inherited *Tracker `json:"inherited,omitempty"`
}

// Tracker is where the tickets of a prefix are.
type Tracker struct {
	// URL is an address with {key} for the key of the ticket, or {number} for its
	// number.
	URL string `json:"url,omitempty"`
	// Off: the prefix is of no tracker, whatever is inherited.
	Off bool `json:"off,omitempty"`
}

// Ticket is a ticket a title or a branch names.
type Ticket struct {
	Key string `json:"key"`
	URL string `json:"url"`
}

// SettingsView are the settings that hold at a level: of a repo or an
// organization.
type SettingsView struct {
	// Level is repo or org.
	Level string `json:"level"`
	// ID is that of the repo or the organization, Name its name.
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// CanChange tells whether the user may change them.
	CanChange bool           `json:"can_change"`
	Settings  SettingsValues `json:"settings"`
}

// SettingsValues are the settings by key.
type SettingsValues struct {
	// ReviewBeforeMerge is ReviewRequired or ReviewNotRequired.
	ReviewBeforeMerge SettingValue `json:"review_before_merge"`
	// Trackers are where the tickets are that titles and branches name, by the
	// prefix of their keys.
	Trackers map[string]TrackerSetting `json:"trackers,omitempty"`
	// All are the settings as the server told them, those this client does not know
	// too.
	All map[string]json.RawMessage `json:"-"`
}

// UnmarshalJSON reads the settings, and keeps them all.
func (v *SettingsValues) UnmarshalJSON(data []byte) error {
	type known SettingsValues
	if err := json.Unmarshal(data, (*known)(v)); err != nil {
		return err
	}
	return json.Unmarshal(data, &v.All)
}

// SettingValue is a setting of a single value.
type SettingValue struct {
	// Value is what holds.
	Value string `json:"value"`
	// From is the level that sets it: repo, org, or default when none does.
	From string `json:"from"`
	// FromID and FromName are the repo or the organization that sets it.
	FromID   int64  `json:"from_id,omitempty"`
	FromName string `json:"from_name,omitempty"`
	// Own is what this level sets itself, nil when it inherits.
	Own *string `json:"own,omitempty"`
	// Inherited is what holds when this level does not set it.
	Inherited string `json:"inherited"`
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
