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

// The values of SettingReviewBeforeMerge.
const (
	ReviewRequired    = "required"
	ReviewNotRequired = "not_required"
)

// The keys of settings that this client has types or values for; all there are tells
// the schema, /api/v2/settings/schema.
const (
	SettingReviewBeforeMerge = "review_before_merge"
	// SettingTrackers has entries: in a SettingsPatch a map[string]*Tracker by prefix,
	// nil for one to be inherited again.
	SettingTrackers = "trackers"
)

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
	// CanChange tells whether the user may change settings there; each tells of itself.
	CanChange bool `json:"can_change"`
	// RightsState is fresh, stale or unknown: by any but fresh the user is told what a
	// reader is, until the forge is asked again.
	RightsState string `json:"rights_state"`
	// Version names what the level sets itself, see SettingsChange; told to who may
	// change some.
	Version string `json:"version,omitempty"`
	// Settings are by key; one the user may not see is absent.
	Settings map[string]SettingValue `json:"settings"`
}

// SettingValue is a setting as it holds, or an entry of one: its values are JSON of the
// type the schema tells.
type SettingValue struct {
	// Value is what holds; absent of a setting that has entries.
	Value json.RawMessage `json:"value,omitempty"`
	// From is the level that sets it: repo, org, or default when none does.
	From string `json:"from,omitempty"`
	// FromID and FromName are the repo or the organization that sets it.
	FromID   int64  `json:"from_id,omitempty"`
	FromName string `json:"from_name,omitempty"`
	// Own is what this level sets itself, nil when it inherits.
	Own json.RawMessage `json:"own,omitempty"`
	// Inherited is what holds when this level does not set it.
	Inherited json.RawMessage `json:"inherited,omitempty"`
	// CanChange tells whether the user may change it there.
	CanChange bool `json:"can_change"`
	// Changed is who changed it last, here or where the value comes from; nil when
	// nobody did. Of a map it is of the last of its entries, one that is gone too.
	Changed *SettingChangedBy `json:"changed,omitempty"`
	// Entries are those of a map by key.
	Entries map[string]SettingValue `json:"entries,omitempty"`
}

// SettingChangedBy is who changed something, and when.
type SettingChangedBy struct {
	At string `json:"at"`
	// By is their login then, Token the name of the bot token they did it with.
	By    string `json:"by"`
	Token string `json:"token,omitempty"`
}

// SettingsPatch are the settings to change by key: nil has one inherited again,
// those left out stay.
type SettingsPatch map[string]any

// SettingsChange is a change of settings.
type SettingsChange struct {
	Settings SettingsPatch `json:"settings"`
	// Version is that of the settings the change is made for: once somebody else changed
	// some it is refused, with ClientError.Settings as they are now. Empty for a change
	// made whatever there is.
	Version string `json:"version,omitempty"`
	// DryRun has all told as it would be, and nothing written.
	DryRun bool `json:"dry_run,omitempty"`
}

// SettingsChanged are the settings after a change, and what became of it.
type SettingsChanged struct {
	SettingsView
	// Changed are those the level sets otherwise than before.
	Changed []SettingChange `json:"changed"`
	// DryRun: nothing was written.
	DryRun bool `json:"dry_run"`
}

// SettingChange is a setting, or an entry of one, that a level sets otherwise than
// before: Was and Is are what held and what holds.
type SettingChange struct {
	Key   string          `json:"key"`
	Entry string          `json:"entry,omitempty"`
	Was   json.RawMessage `json:"was,omitempty"`
	Is    json.RawMessage `json:"is,omitempty"`
	// WasFrom and IsFrom are the levels that set them: repo, org, or default for none.
	WasFrom string `json:"was_from"`
	IsFrom  string `json:"is_from"`
}

// RepoSettings returns the settings of a repo.
func (c *client) RepoSettings(repoID int64) (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.get(fmt.Sprintf(pathRepoSettings, c.addr, repoID), out)
}

// RepoSettingsPatch changes settings of a repo.
func (c *client) RepoSettingsPatch(repoID int64, in SettingsChange) (*SettingsChanged, error) {
	out := new(SettingsChanged)
	return out, c.patch(fmt.Sprintf(pathRepoSettings, c.addr, repoID), in, out)
}

// OrgSettings returns the settings of an organization.
func (c *client) OrgSettings(orgID int64) (*SettingsView, error) {
	out := new(SettingsView)
	return out, c.get(fmt.Sprintf(pathOrgSettings, c.addr, orgID), out)
}

// OrgSettingsPatch changes settings of an organization.
func (c *client) OrgSettingsPatch(orgID int64, in SettingsChange) (*SettingsChanged, error) {
	out := new(SettingsChanged)
	return out, c.patch(fmt.Sprintf(pathOrgSettings, c.addr, orgID), in, out)
}
