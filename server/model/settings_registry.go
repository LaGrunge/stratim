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

import "slices"

// SettingsServer is a level only lists are of, as the secrets of the whole
// server: no setting is set there.
const SettingsServer SettingsLevel = "server"

// SettingRight is what somebody needs to see or to change a setting, at the
// level it is of.
type SettingRight string

const (
	// SettingForReaders: who may read the repo, is a member of the organization, or
	// is a user of the server.
	SettingForReaders SettingRight = "read"
	// SettingForPushers: who may push to the repo.
	SettingForPushers SettingRight = "push"
	// SettingForAdmins: the admins of the repo or the organization.
	SettingForAdmins SettingRight = "admin"
	// SettingForServerAdmins: the admins of the server alone.
	SettingForServerAdmins SettingRight = "server_admin"
)

// Within tells whether somebody with the right given has this one too.
func (r SettingRight) Within(given SettingRight) bool {
	order := []SettingRight{SettingForReaders, SettingForPushers, SettingForAdmins, SettingForServerAdmins}
	return slices.Index(order, r) <= slices.Index(order, given)
}

// SettingType is the kind of the values of a setting.
type SettingType string

const (
	SettingOneOf SettingType = "one_of"
	SettingMap   SettingType = "map"
)

// SettingOption is a value that may be chosen.
type SettingOption struct {
	Value string `json:"value"`
	Title string `json:"title"`
	About string `json:"about,omitempty"`
} //	@name	SettingOption

// SettingsAt is a level something is set at, and by whom.
type SettingsAt struct {
	// Level is repo, org or server.
	Level SettingsLevel `json:"level" swaggertype:"string"`
	// See and Change are who sees it there and who changes it: read, push, admin or
	// server_admin.
	See    SettingRight `json:"see"    swaggertype:"string"`
	Change SettingRight `json:"change" swaggertype:"string"`
} //	@name	SettingsAt

// SettingsSection is a page of settings, or a list of things that are kept by
// name, as secrets are.
type SettingsSection struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	About string `json:"about"`
	// Words are others it is searched by.
	Words []string `json:"words"`
	// Levels are where it is.
	Levels []SettingsAt `json:"levels"`
} //	@name	SettingsSection

// SettingSpec describes a setting.
type SettingSpec struct {
	// Key names it, and is its anchor on the page of its section.
	Key     string `json:"key"`
	Section string `json:"section"`
	Title   string `json:"title"`
	About   string `json:"about"`
	// Words are others it is searched by.
	Words []string `json:"words"`
	// Type is one_of or map. More may come.
	Type SettingType `json:"type" swaggertype:"string"`
	// Options are the values of one_of.
	Options []SettingOption `json:"options,omitempty"`
	// Levels are where it is set: of a repo, or of an org for the repos that do not.
	Levels []SettingsAt `json:"levels"`
	// Default is what holds when nobody sets it; absent for nothing.
	Default any `json:"default,omitempty"`
} //	@name	SettingSpec

// SettingsSchema are the settings there are, in the order they are shown.
type SettingsSchema struct {
	Sections []SettingsSection `json:"sections"`
	Settings []SettingSpec     `json:"settings"`
} //	@name	SettingsSchema

// sectionPulls is the key of the section of the pull requests.
const sectionPulls = "pull_requests"

// ofPulls is where what pull requests wait for is set.
var ofPulls = []SettingsAt{
	{Level: SettingsRepo, See: SettingForReaders, Change: SettingForAdmins},
	{Level: SettingsOrg, See: SettingForReaders, Change: SettingForAdmins},
}

// NewSettingsSchema tells of the settings there are, and of the lists beside them,
// as the routes let them be seen and changed. Organizations may have agents of their
// own or not.
func NewSettingsSchema(orgAgents bool) *SettingsSchema {
	ofPushers := SettingsAt{Level: SettingsRepo, See: SettingForPushers, Change: SettingForPushers}
	ofOrgAdmins := SettingsAt{Level: SettingsOrg, See: SettingForAdmins, Change: SettingForAdmins}
	everywhere := []SettingsAt{ofPushers, ofOrgAdmins, {Level: SettingsServer, See: SettingForReaders, Change: SettingForServerAdmins}}
	agents := []SettingsAt{{Level: SettingsServer, See: SettingForServerAdmins, Change: SettingForServerAdmins}}
	if orgAgents {
		agents = append([]SettingsAt{ofOrgAdmins}, agents...)
	}

	schema := &SettingsSchema{Sections: []SettingsSection{
		{Key: sectionPulls, Title: "Pull requests", About: "What a pull request waits for before it is merged, and where its tickets are.", Words: []string{"pr", "merge", "review", "tickets"}, Levels: ofPulls},
		{Key: "secrets", Title: "Secrets", About: "Values that steps get by name.", Words: []string{"password", "token", "key", "variable", "environment"}, Levels: everywhere},
		{Key: "registries", Title: "Registries", About: "Logins that steps pull their images with.", Words: []string{"docker", "image", "login", "password", "pull"}, Levels: everywhere},
		{Key: "crons", Title: "Crons", About: "Pipelines that start by the clock.", Words: []string{"schedule", "nightly", "timer", "time zone"}, Levels: []SettingsAt{ofPushers}},
		{Key: "agents", Title: "Agents", About: "Machines that run the pipelines.", Words: []string{"runner", "worker", "machine", "labels", "platform", "capacity"}, Levels: agents},
	}}
	for i := range settings {
		schema.Settings = append(schema.Settings, settings[i].spec)
	}
	return schema
}
