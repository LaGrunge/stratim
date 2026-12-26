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

// SettingsYou is the level of what each user has of their own, as their tokens: only
// lists are of it too.
const SettingsYou SettingsLevel = "you"

// SettingRight is what somebody needs to see or to change a setting, at the
// level it is of.
type SettingRight string

const (
	// SettingForReaders: who may read the repo, is a member of the organization, or
	// is a user of the server. Of their own: every user.
	SettingForReaders SettingRight = "read"
	// SettingForPushers: who may push to the repo.
	SettingForPushers SettingRight = "push"
	// SettingForAdmins: the admins of the repo or the organization.
	SettingForAdmins SettingRight = "admin"
	// SettingForServerAdmins: the admins of the server alone.
	SettingForServerAdmins SettingRight = "server_admin"
)

// Within tells whether somebody with the right given has this one too. None is nobody's.
func (r SettingRight) Within(given SettingRight) bool {
	order := []SettingRight{SettingForReaders, SettingForPushers, SettingForAdmins, SettingForServerAdmins}
	needs := slices.Index(order, r)
	return needs >= 0 && needs <= slices.Index(order, given)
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
	// Level is repo, org, server or you, what a user has of their own.
	Level SettingsLevel `json:"level" swaggertype:"string"`
	// See and Change are who sees it there and who changes it: read, push, admin or
	// server_admin. No change: there is nothing to change.
	See    SettingRight `json:"see"              swaggertype:"string"`
	Change SettingRight `json:"change,omitempty" swaggertype:"string"`
} //	@name	SettingsAt

// SettingsSection is a page of settings, or a list of things that are kept by
// name, as secrets are.
type SettingsSection struct {
	// Key names it, and is in the address of its page.
	Key   string `json:"key"`
	Title string `json:"title"`
	About string `json:"about"`
	// Words are others it is searched by: what else it is called, here before or in
	// other CI systems, in lower case. What its key and title have is not repeated.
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
	// Words are others it is searched by, as those of a section; what its options have
	// is not repeated either.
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
	sectionPulls      = "pull-requests"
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
	ofYou := SettingsAt{Level: SettingsYou, See: SettingForReaders, Change: SettingForReaders}
	ofServerAdmins := SettingsAt{Level: SettingsServer, See: SettingForServerAdmins, Change: SettingForServerAdmins}
	everywhere := []SettingsAt{ofPushers, ofOrgAdmins, ofYou, {Level: SettingsServer, See: SettingForReaders, Change: SettingForServerAdmins}}
	onServer := []SettingsAt{ofServerAdmins}
	agents := onServer
	if orgAgents {
		agents = []SettingsAt{ofOrgAdmins, ofYou, ofServerAdmins}
	}

	// the web UI has the same: a test of web-next/src/lib/model/settings.ts compares them
	schema := &SettingsSchema{Sections: []SettingsSection{
		{
			Key: sectionPulls, Title: "Pull requests", Levels: ofPulls,
			About: "What a pull request waits for before it is merged, and where its tickets are.",
			Words: []string{"pr", "mr", "merge", "review", "tickets"},
		},
		{
			Key: sectionBuilds, Title: "Builds", Levels: ofBuilds,
			About: "What starts a pipeline, where its configuration is and when it is ended.",
			Words: []string{"pipeline", "timeout", "config", "cancel", "general", "trigger"},
		},
		{
			Key: sectionAccess, Title: "Access", Levels: ofAccess,
			About: "Who sees the pipelines, whose wait for an approval and what containers may do.",
			Words: []string{"visibility", "approval", "trusted", "permissions", "security", "protected"},
		},
		{
			Key: "queue", Title: "Queue", Levels: onServer,
			About: "What runs on the server and what waits for an agent.",
			Words: []string{"waiting", "running", "pending", "pause", "resume", "stuck", "priority", "jobs", "tasks"},
		},
		{
			Key: "tokens", Title: "Tokens", Levels: []SettingsAt{ofYou},
			About: "Tokens for bots and agents, each with its own rights, repositories and end.",
			Words: []string{"bot", "api", "mcp", "ai", "pat", "personal access", "credentials", "scopes", "cli"},
		},
		{
			Key: SectionSecrets, Title: "Secrets", Levels: everywhere,
			About: "Values that steps get by name.",
			Words: []string{"password", "token", "key", "variable", "environment", "parameters", "credentials"},
		},
		{
			Key: SectionRegistries, Title: "Registries", Levels: everywhere,
			About: "Logins that steps pull their images with.",
			Words: []string{"registry", "docker", "container", "image", "login", "password", "pull", "credentials"},
		},
		{
			Key: SectionCrons, Title: "Crons", Levels: []SettingsAt{ofPushers},
			About: "Pipelines that start by the clock.",
			Words: []string{"schedule", "nightly", "timer", "periodic", "trigger", "time zone"},
		},
		{
			Key: sectionExtensions, Title: "Extensions", Levels: ofExtensions,
			About: "Services of your own that are asked when a pipeline starts.",
			Words: []string{"http", "service", "webhook", "endpoint", "plugin", "public key", "signature"},
		},
		{
			Key: "repository", Title: "Repository", Levels: ofRepoBuilds,
			About: "How the repository is connected to its forge, its badge, and turning it off or deleting it.",
			Words: []string{"project", "badge", "webhook", "hook", "repair", "rename", "move", "transfer", "owner", "disable", "enable", "turn off", "delete", "remove", "danger"},
		},
		{
			Key: "agents", Title: "Agents", Levels: agents,
			About: "Machines that run the pipelines.",
			Words: []string{"runner", "worker", "machine", "node", "executor", "pool", "autoscaler", "labels", "platform", "capacity"},
		},
		{
			Key: "users", Title: "Users", Levels: onServer,
			About: "Who has signed in to the server, and who administers it.",
			Words: []string{"people", "members", "accounts", "logins", "admin", "permissions"},
		},
		{
			Key: "organizations", Title: "Organizations", Levels: onServer,
			About: "The owners of the repositories on the server.",
			Words: []string{"groups", "teams", "owners", "namespace"},
		},
		{
			Key: "repositories", Title: "Repositories", Levels: onServer,
			About: "All on the server, and whose access to the forge each uses.",
			Words: []string{"repository", "projects", "webhook", "owner", "hand over", "chown"},
		},
		{
			Key: "forges", Title: "Forges", Levels: onServer,
			About: "Where the code is: the systems that users sign in with and repositories come from.",
			Words: []string{"github", "gitlab", "gitea", "forgejo", "bitbucket", "git", "vcs", "scm", "oauth", "login", "connections", "integrations"},
		},
		{
			Key: "about", Title: "About", Levels: []SettingsAt{{Level: SettingsServer, See: SettingForReaders}},
			About: "What this server is.",
			Words: []string{"version", "uptime", "address"},
		},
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
