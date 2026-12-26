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
	SettingBool   SettingType = "bool"
	SettingOneOf  SettingType = "one_of"
	SettingSomeOf SettingType = "some_of"
	// SettingMinutes is a whole number of minutes.
	SettingMinutes SettingType = "minutes"
	SettingText    SettingType = "text"
	// SettingList is a list of words, changed as a whole.
	SettingList SettingType = "list"
	// SettingMap are entries by a key, changed one by one.
	SettingMap SettingType = "map"
)

// SettingHolds is from when a change of a setting holds.
type SettingHolds string

const (
	HoldsAtOnce SettingHolds = "at_once"
	// HoldsNextPipeline is from the next pipeline on, or the next restart.
	HoldsNextPipeline SettingHolds = "next_pipeline"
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
	// Type is bool, one_of, some_of (any of the options, a list), minutes, text, list
	// (of words, changed as a whole) or map (changed entry by entry). More may come.
	Type SettingType `json:"type" swaggertype:"string"`
	// Options are the values of one_of and some_of.
	Options []SettingOption `json:"options,omitempty"`
	// Placeholder is an example of a text, shown in its field when it is empty.
	Placeholder string `json:"placeholder,omitempty"`
	// Levels are where it is set: of a repo, or of an org for the repos that do not.
	Levels []SettingsAt `json:"levels"`
	// Default is what holds when nobody sets it, as the server is set to; absent for
	// nothing, and of visibility, which then is as on the forge.
	Default any `json:"default,omitempty"`
	// Max is the most that others than the admins of the server set, of minutes;
	// absent for any.
	Max int64 `json:"max,omitempty"`
	// Token tells whether a bot token with the scope settings may change it, of a repo
	// that its owner may change it of. Every other is for people.
	Token bool `json:"token"`
	// Holds is from when a change holds: at_once, or next_pipeline.
	Holds SettingHolds `json:"holds" swaggertype:"string"`
} //	@name	SettingSpec

// SettingsSchema are the settings there are, in the order they are shown.
type SettingsSchema struct {
	Sections []SettingsSection `json:"sections"`
	Settings []SettingSpec     `json:"settings"`
} //	@name	SettingsSchema

// The keys of the sections of settings.
const (
	sectionPulls      = "pull_requests"
	sectionBuilds     = "builds"
	sectionAccess     = "access"
	sectionExtensions = "extensions"
)

// Sees and Changes tell whether somebody with the right may see the setting, and
// change it, at the level.
func (s *SettingSpec) Sees(level SettingsLevel, right SettingRight) bool {
	at := s.at(level)
	return at != nil && at.See.Within(right)
}

// Changes: see Sees.
func (s *SettingSpec) Changes(level SettingsLevel, right SettingRight) bool {
	at := s.at(level)
	return at != nil && at.Change.Within(right)
}

// SetAt tells whether it is set at the level at all.
func (s *SettingSpec) SetAt(level SettingsLevel) bool { return s.at(level) != nil }

// at is by whom it is set at the level, nil when it is not set there.
func (s *SettingSpec) at(level SettingsLevel) *SettingsAt {
	for i := range s.Levels {
		if s.Levels[i].Level == level {
			return &s.Levels[i]
		}
	}
	return nil
}

// NewSettingsSchema tells of the settings there are on the server, and of the lists
// beside them, as the routes let them be seen and changed. Organizations may have
// agents of their own or not.
func NewSettingsSchema(server *ServerSettings, orgAgents bool) *SettingsSchema {
	ofPushers := SettingsAt{Level: SettingsRepo, See: SettingForPushers, Change: SettingForPushers}
	ofOrgAdmins := SettingsAt{Level: SettingsOrg, See: SettingForAdmins, Change: SettingForAdmins}
	everywhere := []SettingsAt{ofPushers, ofOrgAdmins, {Level: SettingsServer, See: SettingForReaders, Change: SettingForServerAdmins}}
	agents := []SettingsAt{{Level: SettingsServer, See: SettingForServerAdmins, Change: SettingForServerAdmins}}
	if orgAgents {
		agents = append([]SettingsAt{ofOrgAdmins}, agents...)
	}

	schema := &SettingsSchema{Sections: []SettingsSection{
		{Key: sectionPulls, Title: "Pull requests", About: "What a pull request waits for before it is merged, and where its tickets are.", Words: []string{"pr", "merge", "review", "tickets"}, Levels: ofPulls},
		{Key: sectionBuilds, Title: "Builds", About: "What starts a pipeline, where its configuration is and when it is ended.", Words: []string{"pipeline", "timeout", "config", "cancel"}, Levels: ofBuilds},
		{Key: sectionAccess, Title: "Access", About: "Who sees the pipelines, whose wait for an approval and what containers may do.", Words: []string{"visibility", "approval", "trusted", "permissions"}, Levels: ofAccess},
		{Key: SectionSecrets, Title: "Secrets", About: "Values that steps get by name.", Words: []string{"password", "token", "key", "variable", "environment"}, Levels: everywhere},
		{Key: SectionRegistries, Title: "Registries", About: "Logins that steps pull their images with.", Words: []string{"docker", "image", "login", "password", "pull"}, Levels: everywhere},
		{Key: SectionCrons, Title: "Crons", About: "Pipelines that start by the clock.", Words: []string{"schedule", "nightly", "timer", "time zone"}, Levels: []SettingsAt{ofPushers}},
		{Key: sectionExtensions, Title: "Extensions", About: "Services of your own that are asked when a pipeline starts.", Words: []string{"http", "service", "webhook", "endpoint"}, Levels: ofExtensions},
		{Key: "agents", Title: "Agents", About: "Machines that run the pipelines.", Words: []string{"runner", "worker", "machine", "labels", "platform", "capacity"}, Levels: agents},
	}}
	for _, of := range settings {
		spec := of.spec
		if value, ok := server.Defaults.values[spec.Key]; ok {
			spec.Default = value
		}
		if of.most != nil {
			spec.Max = of.most(server)
		}
		if spec.Key == ConfigFile.Key() && len(server.ConfigPaths) > 0 {
			spec.About += server.usualPlaces()
			spec.Placeholder = server.ConfigPaths[0]
		}
		schema.Settings = append(schema.Settings, spec)
	}
	return schema
}
