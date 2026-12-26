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
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

const (
	maxSettingText    = 500           // bytes
	maxSettingList    = 100           // entries
	maxTimeoutMinutes = 365 * 24 * 60 // more than a year is a mistake
	timeoutByDefault  = 60
)

// settings are the settings there are, in the order they are shown: that in which they
// are declared below, as register puts each here.
var settings []*setting

// register makes it one of settings.
func register(s *setting) *setting {
	if settingOf(s.spec.Key) != nil {
		panic("two settings of the key " + s.spec.Key) //nolint:forbidigo // a mistake no server starts with
	}
	settings = append(settings, s)
	return s
}

// Where settings are set, by whom. They are before the settings for these to be
// registered in the order they are declared.
var (
	ofRepoBuilds = []SettingsAt{{Level: SettingsRepo, See: SettingForReaders, Change: SettingForAdmins}}
	ofBuilds     = append(ofRepoBuilds, SettingsAt{Level: SettingsOrg, See: SettingForReaders, Change: SettingForAdmins})
	ofPulls      = ofBuilds
	ofRepoAccess = []SettingsAt{{Level: SettingsRepo, See: SettingForAdmins, Change: SettingForAdmins}}
	ofAccess     = append(ofRepoAccess, SettingsAt{Level: SettingsOrg, See: SettingForAdmins, Change: SettingForAdmins})
	ofExtensions = ofRepoAccess
	ofTrusted    = []SettingsAt{{Level: SettingsRepo, See: SettingForAdmins, Change: SettingForServerAdmins}}
)

// ReviewBeforeMerge tells whether a pull request is to be reviewed before it is merged.
var ReviewBeforeMerge = judges(oneOf(SettingSpec{
	Key: "review_before_merge", Section: sectionPulls, Title: "Review before merge", Levels: ofPulls, Holds: HoldsAtOnce, Token: true,
	About: "Whether a pull request nobody was asked to review waits for a reviewer.",
	Words: []string{"approve", "approvals", "reviewers", "mandatory"},
	Options: []SettingOption{
		{Value: string(ReviewRequired), Title: "Required", About: "somebody is asked, and approves"},
		{Value: string(ReviewNotRequired), Title: "Not required", About: "its author may merge it"},
	},
}, ReviewRequired))

var _ = register(trackersSetting()) // read as Settings.Trackers

// The settings of how the pipelines of a repo are made and ended.
var (
	// TimeoutMinutes is how long a pipeline may take. Above the most of the server
	// only its admins set it.
	TimeoutMinutes = timeout(SettingSpec{
		Key: "timeout_minutes", Section: sectionBuilds, Title: "Timeout", Levels: ofBuilds, Holds: HoldsNextPipeline, Token: true,
		About: "How many minutes a workflow may run before it is ended. A workflow may set a shorter time itself.",
		Words: []string{"limits", "max", "duration", "hang", "stuck"},
	})
	// ConfigFile is where the config is, empty for the usual places.
	ConfigFile = text(SettingSpec{
		Key: "config_file", Section: sectionBuilds, Title: "Configuration file", Levels: ofRepoBuilds, Holds: HoldsNextPipeline,
		About: "The file, or with a slash at its end the folder, of the workflows.", // and usualPlaces
		Words: []string{"path", "yaml", "yml", "woodpecker", "folder", "directory", "workflows"},
	}, nil)
	AcceptPulls = boolean(SettingSpec{
		Key: "accept.pull_requests", Section: sectionBuilds, Title: "Run pull requests", Levels: ofBuilds, Holds: HoldsNextPipeline, Token: true,
		About: "Whether pull requests start pipelines.",
		Words: []string{"prs", "mrs", "allow", "webhooks", "triggers", "events"},
	}, true)
	AcceptDeployments = boolean(SettingSpec{
		Key: "accept.deployments", Section: sectionBuilds, Title: "Allow deployments", Levels: ofRepoBuilds, Holds: HoldsAtOnce, Token: true,
		About: "Whether who may push may start a deployment from a pipeline that passed, or restart a deployment, one that the forge made too. A deployment gets the secrets of deployments.",
		Words: []string{"releases", "promote", "events", "production", "environment"},
	}, false)
	CancelPreviousEvents = events(SettingSpec{
		Key: "cancel_previous.events", Section: sectionBuilds, Title: "Cancel previous pipelines", Levels: ofBuilds, Holds: HoldsNextPipeline, Token: true,
		About: "The events whose new pipeline cancels the older ones of the same branch or pull request. A push to the default branch cancels none, unless that is set too.",
		Words: []string{"supersede", "abort", "stop", "duplicates", "concurrency", "outdated", "redundant"},
	}, []WebhookEvent{EventPush, EventPull})
	CancelPreviousMain = boolean(SettingSpec{
		Key: "cancel_previous.default_branch", Section: sectionBuilds, Title: "Cancel on the default branch too", Levels: ofBuilds, Holds: HoldsNextPipeline, Token: true,
		About: "Whether a push to the default branch cancels the older pipelines there: then not each of its commits has a result.",
		Words: []string{"main", "master", "supersede", "abort", "concurrency"},
	}, false)
)

// The settings of who sees the pipelines of a repo, and of what they may do.
var (
	// Visibility is as on the forge when nobody sets it: see Repo.Visibility. One
	// that cannot be read is private. It is of the repo alone: that method, asked of each
	// repo of a list, knows no organization.
	Visibility = visibility(oneOf(SettingSpec{
		Key: "visibility", Section: sectionAccess, Title: "Who sees the pipelines", Levels: ofRepoAccess, Holds: HoldsAtOnce,
		About: "Who sees the pipelines, their logs and artifacts. When not set, as on the forge.",
		Words: []string{"hidden", "guests", "read", "anonymous"},
		Options: []SettingOption{
			{Value: string(VisibilityPublic), Title: "Public", About: "everybody, even without a login"},
			{Value: string(VisibilityInternal), Title: "Internal", About: "every user of this server"},
			{Value: string(VisibilityPrivate), Title: "Private", About: "who may read the repository on the forge"},
		},
	}, VisibilityPrivate))
	ApprovalRequiredFor = unreadIs(RequireApprovalAllEvents, oneOf(SettingSpec{
		Key: "approval.required_for", Section: sectionAccess, Title: "Wait for approval", Levels: ofAccess, Holds: HoldsNextPipeline,
		About: "Whose pipelines wait until somebody who may push approves them.",
		Words: []string{"approve", "approvals", "gated", "protected", "blocked", "manual", "outside"},
		Options: []SettingOption{
			{Value: string(RequireApprovalNone), Title: "No one's", About: "every pipeline runs at once, also of pull requests of anybody, with what the repository gives its pipelines"},
			{Value: string(RequireApprovalForks), Title: "Pull requests from forks"},
			{Value: string(RequireApprovalPullRequests), Title: "All pull requests"},
			{Value: string(RequireApprovalAllEvents), Title: "Everything from the forge", About: "all but crons and what is started by hand"},
		},
	}, RequireApprovalForks))
	ApprovalNeverFor = list(SettingSpec{
		Key: "approval.never_for", Section: sectionAccess, Title: "Never wait for approval", Levels: ofAccess, Holds: HoldsNextPipeline,
		About: "The logins on the forge whose pipelines never wait for an approval.",
		Words: []string{"approve", "approvals", "users", "allowlist", "whitelist", "trusted", "bots", "skip"},
	})
	TrustedNetwork = boolean(SettingSpec{
		Key: "trusted.network", Section: sectionAccess, Title: "Containers may use networks of the host", Levels: ofTrusted, Holds: HoldsNextPipeline,
		About: "Whether a step may join networks of the machine it runs on, and set its DNS.",
		Words: []string{"dns"},
	}, false)
	TrustedVolumes = boolean(SettingSpec{
		Key: "trusted.volumes", Section: sectionAccess, Title: "Containers may mount volumes of the host", Levels: ofTrusted, Holds: HoldsNextPipeline,
		About: "Whether a step may mount folders of the machine it runs on.",
		Words: []string{"docker socket", "cache", "bind"},
	}, false)
	TrustedSecurity = boolean(SettingSpec{
		Key: "trusted.security", Section: sectionAccess, Title: "Containers may run privileged", Levels: ofTrusted, Holds: HoldsNextPipeline,
		About: "Whether a step may run with all rights on the machine it runs on.",
		Words: []string{"root", "docker in docker", "dind"},
	}, false)
	GitCredentialsFor = list(SettingSpec{
		Key: "git_credentials.images", Section: sectionAccess, Title: "Images that get the Git login", Levels: ofAccess, Holds: HoldsNextPipeline,
		About: "The images of clone steps that get the login the repository is cloned with, beside those of the server.",
		Words: []string{"netrc", "clone", "plugins", "trusted", "checkout", "tokens"},
	})
)

// The settings of the services a repo asks when a pipeline starts, each with
// whether it is sent the login of the forge. An empty address is none.
var (
	ConfigExtensionURL = service(SettingSpec{
		Key: "extensions.config.url", Title: "Configuration service",
		About: "The address of a service of yours that gives the configuration of a pipeline.",
		Words: []string{"endpoints", "http", "dynamic", "external"},
	})
	ConfigExtensionOnly = ofService(SettingSpec{
		Key: "extensions.config.only", Title: "Only the configuration service",
		About: "Whether the files of the repository are not read: the service alone gives the configuration.",
		Words: []string{"exclusive", "override"},
	})
	ConfigExtensionNetrc = ofService(SettingSpec{
		Key: "extensions.config.netrc", Title: "Git login for the configuration service",
		About: "Whether the service is sent the login the repository is cloned with.",
		Words: []string{"credentials", "tokens"},
	})
	RegistryExtensionURL = service(SettingSpec{
		Key: "extensions.registry.url", Title: "Registry service",
		About: "The address of a service of yours that gives logins of image registries.",
		Words: []string{"docker", "endpoints", "http", "external"},
	})
	RegistryExtensionNetrc = ofService(SettingSpec{
		Key: "extensions.registry.netrc", Title: "Git login for the registry service",
		About: "Whether the service is sent the login the repository is cloned with.",
		Words: []string{"credentials", "tokens"},
	})
	SecretExtensionURL = service(SettingSpec{
		Key: "extensions.secrets.url", Title: "Secret service",
		About: "The address of a service of yours that gives secrets.",
		Words: []string{"vault", "endpoints", "http", "external"},
	})
	SecretExtensionNetrc = ofService(SettingSpec{
		Key: "extensions.secrets.netrc", Title: "Git login for the secret service",
		About: "Whether the service is sent the login the repository is cloned with.",
		Words: []string{"credentials", "tokens"},
	})
)

// Trusted is what the containers of the repo may do.
func (s SettingsInForce) Trusted() TrustedConfiguration {
	return TrustedConfiguration{Network: TrustedNetwork.In(s), Volumes: TrustedVolumes.In(s), Security: TrustedSecurity.In(s)}
}

// trustedTold is Trusted, nil for somebody with the right given on the repo who may not
// see it.
func (s SettingsInForce) trustedTold(right SettingRight) *TrustedConfiguration {
	for _, of := range []Setting[bool]{TrustedNetwork, TrustedVolumes, TrustedSecurity} {
		if of.Told(s, right) == nil {
			return nil
		}
	}
	return new(s.Trusted())
}

func judges[T any](s Setting[T]) Setting[T] {
	s.judges = true
	return s
}

// unreadIs is the setting with the value it has where what is stored cannot be read.
func unreadIs[T any](strict T, s Setting[T]) Setting[T] {
	s.unread = strict
	return s
}

// boolean is a setting that is on or off.
func boolean(spec SettingSpec, byDefault bool) Setting[bool] {
	spec.Type, spec.Default = SettingBool, byDefault
	return single(spec, byDefault, func(value json.RawMessage) (bool, error) {
		var is bool
		if isNull(value) || json.Unmarshal(value, &is) != nil {
			return false, errors.New("want true or false, or null to inherit it")
		}
		return is, nil
	})
}

func optionsOf(spec *SettingSpec) []string {
	values := make([]string, len(spec.Options))
	for i := range spec.Options {
		values[i] = spec.Options[i].Value
	}
	return values
}

// oneOf is a setting of one of the options of the spec.
func oneOf[T ~string](spec SettingSpec, byDefault T) Setting[T] {
	spec.Type, spec.Default = SettingOneOf, byDefault
	values := optionsOf(&spec)
	return single(spec, byDefault, func(value json.RawMessage) (T, error) {
		var is string
		if err := json.Unmarshal(value, &is); err != nil || !slices.Contains(values, is) {
			return "", fmt.Errorf("want one of %q, or null to inherit it", values)
		}
		return T(is), nil
	})
}

// events is a setting of any of the events of pipelines, each once.
func events(spec SettingSpec, byDefault []WebhookEvent) Setting[[]WebhookEvent] {
	spec.Type, spec.Default = SettingSomeOf, byDefault
	spec.Options = []SettingOption{
		{Value: string(EventPush), Title: "Push"},
		{Value: string(EventPull), Title: "Pull request"},
		{Value: string(EventPullClosed), Title: "Pull request closed"},
		{Value: string(EventPullMetadata), Title: "Pull request edited"},
		{Value: string(EventTag), Title: "Tag"},
		{Value: string(EventRelease), Title: "Release"},
		{Value: string(EventDeploy), Title: "Deployment"},
		{Value: string(EventCron), Title: "Cron"},
		{Value: string(EventManual), Title: "Started by hand"},
	}
	values := optionsOf(&spec)
	return single(spec, byDefault, func(value json.RawMessage) ([]WebhookEvent, error) {
		given, err := readList(value)
		if err != nil {
			return nil, err
		}
		is := make([]WebhookEvent, 0, len(given))
		for _, event := range values { // in one order, whatever the given one
			if slices.Contains(given, event) {
				is = append(is, WebhookEvent(event))
			}
		}
		if len(is) != len(given) {
			return nil, fmt.Errorf("want a list of any of %q, or null to inherit it", values)
		}
		return is, nil
	})
}

// list is a setting of words, each once.
func list(spec SettingSpec) Setting[[]string] {
	spec.Type, spec.Default = SettingList, []string{}
	return single(spec, []string{}, readList)
}

func readList(value json.RawMessage) ([]string, error) {
	var given []string
	if err := json.Unmarshal(value, &given); err != nil || given == nil {
		return nil, errors.New("want a list of words, [] for none, or null to inherit it")
	}
	is := make([]string, 0, len(given))
	for _, word := range given {
		word = strings.TrimSpace(word)
		switch err := checkText(word); {
		case err != nil:
			return nil, err
		case word == "":
			return nil, errors.New("want no empty word in the list")
		case !slices.Contains(is, word):
			is = append(is, word)
		}
	}
	if len(is) > maxSettingList {
		return nil, fmt.Errorf("want %d at most", maxSettingList)
	}
	return is, nil
}

// text is a setting of one line, empty by default; check tells what else is wrong
// with one that is not empty.
func text(spec SettingSpec, check func(string) error) Setting[string] {
	spec.Type, spec.Default = SettingText, ""
	return single(spec, "", func(value json.RawMessage) (string, error) {
		var is *string
		if err := json.Unmarshal(value, &is); err != nil || is == nil {
			return "", errors.New(`want a text, "" for none, or null to inherit it`)
		}
		line := strings.TrimSpace(*is)
		err := checkText(line)
		if err == nil && line != "" && check != nil {
			err = check(line)
		}
		return line, err
	})
}

func checkText(line string) error {
	if len(line) > maxSettingText {
		return fmt.Errorf("want %d bytes at most", maxSettingText)
	}
	if strings.ContainsFunc(line, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return errors.New("want no control characters")
	}
	return nil
}

// timeout is a setting of minutes.
func timeout(spec SettingSpec) Setting[int64] {
	spec.Type, spec.Default = SettingMinutes, int64(timeoutByDefault)
	s := single(spec, timeoutByDefault, func(value json.RawMessage) (int64, error) {
		var is int64
		if err := json.Unmarshal(value, &is); err != nil || is < 1 || is > maxTimeoutMinutes {
			return 0, fmt.Errorf("want whole minutes, 1 to %d, or null to inherit it", maxTimeoutMinutes)
		}
		return is, nil
	})
	s.most = func(server *ServerSettings) int64 { return server.MaxTimeoutMinutes }
	s.needs = func(value any, server *ServerSettings) (SettingRight, error) {
		if minutes, _ := value.(int64); server.MaxTimeoutMinutes > 0 && minutes > server.MaxTimeoutMinutes {
			return SettingForServerAdmins, fmt.Errorf("%w to more than %d: only an admin of the server may", ErrSettingRight, server.MaxTimeoutMinutes)
		}
		return SettingForReaders, nil
	}
	return s
}

// service is the setting of the address of a service.
func service(spec SettingSpec) Setting[string] {
	spec.Section, spec.Levels, spec.Holds = sectionExtensions, ofExtensions, HoldsNextPipeline
	s := text(spec, func(address string) error {
		u, err := url.Parse(address)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return errors.New("want an http or https address")
		}
		return nil
	})
	s.hides = true
	return s
}

// ofService is a setting of how a service is asked.
func ofService(spec SettingSpec) Setting[bool] {
	spec.Section, spec.Levels, spec.Holds = sectionExtensions, ofExtensions, HoldsNextPipeline
	return boolean(spec, false)
}

// visibility has one that cannot be read hide the repo, not show it as its forge
// does. What holds when nobody sets it is not of the server: none is told.
func visibility(s Setting[RepoVisibility]) Setting[RepoVisibility] {
	s.spec.Default = nil
	return unreadIs(VisibilityPrivate, s)
}

// ServerSettings are what the server itself is set to, as its admins start it.
type ServerSettings struct {
	// Defaults hold for what neither a repo nor its organization sets.
	Defaults Settings
	// MaxTimeoutMinutes is the longest TimeoutMinutes others than the admins of the
	// server set, 0 for any.
	MaxTimeoutMinutes int64
	// ConfigPaths are where the config is looked for when ConfigFile is empty, the first
	// that is there.
	ConfigPaths []string
}

// usualPlaces tells where the config is looked for, as in "Empty: a/, then b and c.".
func (s *ServerSettings) usualPlaces() string {
	if len(s.ConfigPaths) == 0 {
		return ""
	}
	first, then := s.ConfigPaths[0], s.ConfigPaths[1:]
	if len(then) == 0 {
		return " Empty: " + first + "."
	}
	last := then[len(then)-1]
	if between := then[:len(then)-1]; len(between) > 0 {
		last = strings.Join(between, ", ") + " and " + last
	}
	return " Empty: " + first + ", then " + last + "."
}

// Below puts what holds when no level sets it below the levels, of a repo or, nil, of
// an organization.
func (s *ServerSettings) Below(levels []LevelSettings, repo *Repo) []LevelSettings {
	defaults := s.Defaults
	if repo != nil {
		defaults.values = maps.Clone(defaults.values)
		Visibility.Set(&defaults, repo.visibilityOnForge())
	}
	return append(levels, LevelSettings{Level: SettingsDefault, Settings: defaults})
}
