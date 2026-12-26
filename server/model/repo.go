// Copyright 2021 Woodpecker Authors
// Copyright 2018 Drone.IO Inc.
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
	"cmp"
	"fmt"
	"maps"
	"strings"
)

type ApprovalMode string

const (
	RequireApprovalNone         ApprovalMode = "none"          // require approval for no events
	RequireApprovalForks        ApprovalMode = "forks"         // require approval for PRs from forks (default)
	RequireApprovalPullRequests ApprovalMode = "pull_requests" // require approval for all PRs
	RequireApprovalAllEvents    ApprovalMode = "all_events"    // require approval for all external events
)

func (mode ApprovalMode) Valid() bool {
	switch mode {
	case RequireApprovalNone,
		RequireApprovalForks,
		RequireApprovalPullRequests,
		RequireApprovalAllEvents:
		return true
	default:
		return false
	}
}

// Repo represents a repository.
type Repo struct {
	ID      int64 `json:"id,omitempty"       xorm:"pk autoincr 'id'"`
	UserID  int64 `json:"-"                  xorm:"INDEX 'user_id'"`
	ForgeID int64 `json:"forge_id,omitempty" xorm:"UNIQUE(forge) UNIQUE(name) UNIQUE(full_name) forge_id"`
	// ForgeRemoteID is the unique identifier for the repository on the forge.
	ForgeRemoteID ForgeRemoteID `json:"forge_remote_id"          xorm:"UNIQUE(forge) forge_remote_id"`
	OrgID         int64         `json:"org_id"                   xorm:"INDEX 'org_id'"`
	Owner         string        `json:"owner"                    xorm:"UNIQUE(name) 'owner'"`
	Name          string        `json:"name"                     xorm:"UNIQUE(name) 'name'"`
	FullName      string        `json:"full_name"                xorm:"UNIQUE(full_name) INDEX(full_name_lookup) 'full_name'"`
	Avatar        string        `json:"avatar_url,omitempty"     xorm:"varchar(500) 'avatar'"`
	ForgeURL      string        `json:"forge_url,omitempty"      xorm:"varchar(1000) 'forge_url'"`
	Clone         string        `json:"clone_url,omitempty"      xorm:"varchar(1000) 'clone'"`
	CloneSSH      string        `json:"clone_url_ssh"            xorm:"varchar(1000) 'clone_ssh'"`
	Branch        string        `json:"default_branch,omitempty" xorm:"varchar(500) 'branch'"`
	PREnabled     bool          `json:"pr_enabled"               xorm:"DEFAULT TRUE 'pr_enabled'"`
	// CronsFrom is the ID of the pipeline whose config the managed crons were
	// last made from: an older one's config is not applied over it. An ID,
	// not the number, which is taken before a restart is stored.
	CronsFrom int64 `json:"-" xorm:"crons_from"`
	// ForgeVisibility is who sees the repo on its forge, if the forge told: see
	// Visibility.
	ForgeVisibility RepoVisibility `json:"-"       xorm:"varchar(10) 'forge_visibility'"`
	IsSCMPrivate    bool           `json:"private" xorm:"private"`
	IsActive        bool           `json:"active"  xorm:"active"`
	WebhookSecret   string         `json:"-"       xorm:"varchar(500) 'hash'"`

	// Settings are those of the repo itself, as JSON: see ReadSettings. Only
	// SettingsPatch of the store writes them.
	Settings string `json:"-" xorm:"TEXT 'settings'"`

	// ForgeCheck is how the repo stands with its forge. Only RepoForgeChecked of the
	// store writes it.
	ForgeCheck ForgeCheck `json:"-" xorm:"extends"`

	// Rest API Only

	// HasForgeNameConflict is true if forge returned a repo with same name but different forge remote id
	HasForgeNameConflict bool `json:"has_forge_name_conflict,omitempty" xorm:"-"`

	// HasNoForgeRepo is true if repo only exist in the woodpecker store and not at the forge anymore
	HasNoForgeRepo bool `json:"has_no_forge_repo,omitempty" xorm:"-"`

	// KnownAs is the name the repo has here, where the forge tells another one
	KnownAs string `json:"known_as,omitempty" xorm:"-"`

	// WebhookLeft is told of a repo that was just deleted: its webhook could not be taken off the forge
	WebhookLeft bool `json:"webhook_left,omitempty" xorm:"-"`

	// internal usage

	// OwnerRemoteID is the ID of the owner on the forge, if it told it with the repo:
	// see Org.ForgeRemoteID; of a user it is User.ForgeRemoteID. It is not stored here.
	OwnerRemoteID ForgeRemoteID `json:"-" xorm:"-"`

	Perm *Perm `json:"-" xorm:"-"`
}

// TableName return database table name for xorm.
func (Repo) TableName() string {
	return "repos"
}

type RepoFilter struct {
	Name string
}

// Visibility is who sees the pipelines of the repo: as it is set, else as on the
// forge. One that cannot be read may have been set private; whether another setting can
// be read is nothing to it. It is that of ReadSettings, without reading them all, as it
// is asked of each repo of a list.
func (r *Repo) Visibility() RepoVisibility {
	stored, err := storedSettings(r.Settings)
	if err != nil {
		return VisibilityPrivate
	}
	value := stored[Visibility.Key()]
	if isNull(value) {
		return r.visibilityOnForge()
	}
	var own Settings
	if err := Visibility.load(&own, value); err != nil {
		return VisibilityPrivate
	}
	return *Visibility.Own(&own)
}

// VisibilityOfPrivate is that of a repo a forge tells only to be private or not.
func VisibilityOfPrivate(private bool) RepoVisibility {
	if private {
		return VisibilityPrivate
	}
	return VisibilityPublic
}

func (r *Repo) visibilityOnForge() RepoVisibility {
	return cmp.Or(r.ForgeVisibility, VisibilityOfPrivate(r.IsSCMPrivate))
}

// ParseRepo parses the repository owner and name from a string.
func ParseRepo(str string) (user, repo string, err error) {
	before, after, _ := strings.Cut(str, "/")
	if before == "" || after == "" {
		err = fmt.Errorf("invalid or missing repository (e.g. octocat/hello-world)")
		return user, repo, err
	}
	user = before
	repo = after
	return user, repo, err
}

// Update updates the repository with values from the given Repo.
func (r *Repo) Update(from *Repo) {
	if from.ForgeRemoteID.IsValid() {
		r.ForgeRemoteID = from.ForgeRemoteID
	}
	r.Owner = from.Owner
	r.Name = from.Name
	r.FullName = from.FullName
	r.Avatar = from.Avatar
	r.ForgeURL = from.ForgeURL
	r.PREnabled = from.PREnabled
	if len(from.Clone) > 0 {
		r.Clone = from.Clone
	}
	if len(from.CloneSSH) > 0 {
		r.CloneSSH = from.CloneSSH
	}
	r.Branch = from.Branch
	// Only propagate visibility when the source supplies it. Some webhook
	// payloads (notably GitLab push/tag/merge events) do not include project
	// visibility, leaving from.ForgeVisibility empty and from.IsSCMPrivate at the
	// zero value. Updating the stored fields from those payloads would
	// overwrite the authoritative value previously synced from the forge API
	// during activation or repair, breaking netrc-protected clones.
	if from.ForgeVisibility != "" {
		r.ForgeVisibility = from.ForgeVisibility
		r.IsSCMPrivate = from.IsSCMPrivate
	}
}

// RepoPatch represents a repository patch object.
type RepoPatch struct {
	Config                       *string                    `json:"config_file,omitempty"`
	RequireApproval              *string                    `json:"require_approval,omitempty"`
	ApprovalAllowedUsers         *[]string                  `json:"approval_allowed_users,omitempty"`
	Timeout                      *int64                     `json:"timeout,omitempty"`
	Visibility                   *string                    `json:"visibility,omitempty"`
	AllowPull                    *bool                      `json:"allow_pr,omitempty"`
	AllowDeploy                  *bool                      `json:"allow_deploy,omitempty"`
	CancelPreviousPipelineEvents *[]WebhookEvent            `json:"cancel_previous_pipeline_events"`
	CancelPreviousDefaultBranch  *bool                      `json:"cancel_previous_default_branch,omitempty"`
	NetrcTrusted                 *[]string                  `json:"netrc_trusted"`
	Trusted                      *TrustedConfigurationPatch `json:"trusted"`
	ConfigExtensionEndpoint      *string                    `json:"config_extension_endpoint,omitempty"`
	ConfigExtensionExclusive     *bool                      `json:"config_extension_exclusive"`
	ConfigExtensionNetrc         *bool                      `json:"config_extension_netrc"`
	RegistryExtensionEndpoint    *string                    `json:"registry_extension_endpoint,omitempty"`
	RegistryExtensionNetrc       *bool                      `json:"registry_extension_netrc"`
	SecretExtensionEndpoint      *string                    `json:"secret_extension_endpoint,omitempty"`
	SecretExtensionNetrc         *bool                      `json:"secret_extension_netrc,omitempty"`
} //	@name	RepoPatch

type ForgeRemoteID string

func (r ForgeRemoteID) IsValid() bool {
	return r != "" && r != "0"
}

type TrustedConfiguration struct {
	Network  bool `json:"network"`
	Volumes  bool `json:"volumes"`
	Security bool `json:"security"`
}

type TrustedConfigurationPatch struct {
	Network  *bool `json:"network"`
	Volumes  *bool `json:"volumes"`
	Security *bool `json:"security"`
}

// APIRepo is a repo as API v1 tells of it: with the settings that hold for it
// and that who asks may see; another is absent.
type APIRepo struct {
	*Repo
	Timeout                      *int64                `json:"timeout,omitempty"`
	Visibility                   *RepoVisibility       `json:"visibility,omitempty"`
	Trusted                      *TrustedConfiguration `json:"trusted,omitempty"`
	RequireApproval              *ApprovalMode         `json:"require_approval,omitempty"`
	ApprovalAllowedUsers         *[]string             `json:"approval_allowed_users,omitempty"`
	AllowPull                    *bool                 `json:"allow_pr,omitempty"`
	AllowDeploy                  *bool                 `json:"allow_deploy,omitempty"`
	Config                       *string               `json:"config_file,omitempty"`
	CancelPreviousPipelineEvents *[]WebhookEvent       `json:"cancel_previous_pipeline_events,omitempty"`
	CancelPreviousDefaultBranch  *bool                 `json:"cancel_previous_default_branch,omitempty"`
	NetrcTrustedPlugins          *[]string             `json:"netrc_trusted,omitempty"`
	ConfigExtensionEndpoint      *string               `json:"config_extension_endpoint,omitempty"`
	ConfigExtensionExclusive     *bool                 `json:"config_extension_exclusive,omitempty"`
	ConfigExtensionNetrc         *bool                 `json:"config_extension_netrc,omitempty"`
	RegistryExtensionEndpoint    *string               `json:"registry_extension_endpoint,omitempty"`
	RegistryExtensionNetrc       *bool                 `json:"registry_extension_netrc,omitempty"`
	SecretExtensionEndpoint      *string               `json:"secret_extension_endpoint,omitempty"`
	SecretExtensionNetrc         *bool                 `json:"secret_extension_netrc,omitempty"`
} //	@name	Repo

// NewAPIRepo tells of the repo with the settings that hold for it, to somebody with
// the right on it.
func NewAPIRepo(repo *Repo, is SettingsInForce, right SettingRight) *APIRepo {
	return &APIRepo{
		Repo:                         repo,
		Timeout:                      TimeoutMinutes.Told(is, right),
		Visibility:                   Visibility.Told(is, right),
		Trusted:                      is.trustedTold(right),
		RequireApproval:              ApprovalRequiredFor.Told(is, right),
		ApprovalAllowedUsers:         ApprovalNeverFor.Told(is, right),
		AllowPull:                    AcceptPulls.Told(is, right),
		AllowDeploy:                  AcceptDeployments.Told(is, right),
		Config:                       ConfigFile.Told(is, right),
		CancelPreviousPipelineEvents: CancelPreviousEvents.Told(is, right),
		CancelPreviousDefaultBranch:  CancelPreviousMain.Told(is, right),
		NetrcTrustedPlugins:          GitCredentialsFor.Told(is, right),
		ConfigExtensionEndpoint:      ConfigExtensionURL.Told(is, right),
		ConfigExtensionExclusive:     ConfigExtensionOnly.Told(is, right),
		ConfigExtensionNetrc:         ConfigExtensionNetrc.Told(is, right),
		RegistryExtensionEndpoint:    RegistryExtensionURL.Told(is, right),
		RegistryExtensionNetrc:       RegistryExtensionNetrc.Told(is, right),
		SecretExtensionEndpoint:      SecretExtensionURL.Told(is, right),
		SecretExtensionNetrc:         SecretExtensionNetrc.Told(is, right),
	}
}

// Changes are those of the patch as settings: a field that is sent is a choice, and is
// set also where the same holds already. A form is to send what was changed in it alone.
func (p *RepoPatch) Changes() SettingsPatch {
	changes := make(SettingsPatch)
	sent(changes, ConfigFile, p.Config)
	sent(changes, ApprovalRequiredFor, (*ApprovalMode)(p.RequireApproval))
	sent(changes, ApprovalNeverFor, p.ApprovalAllowedUsers)
	sent(changes, TimeoutMinutes, p.Timeout)
	sent(changes, Visibility, (*RepoVisibility)(p.Visibility))
	sent(changes, AcceptPulls, p.AllowPull)
	sent(changes, AcceptDeployments, p.AllowDeploy)
	sent(changes, CancelPreviousEvents, p.CancelPreviousPipelineEvents)
	sent(changes, CancelPreviousMain, p.CancelPreviousDefaultBranch)
	sent(changes, GitCredentialsFor, p.NetrcTrusted)
	if p.Trusted != nil {
		sent(changes, TrustedNetwork, p.Trusted.Network)
		sent(changes, TrustedVolumes, p.Trusted.Volumes)
		sent(changes, TrustedSecurity, p.Trusted.Security)
	}
	sent(changes, ConfigExtensionURL, p.ConfigExtensionEndpoint)
	sent(changes, ConfigExtensionOnly, p.ConfigExtensionExclusive)
	sent(changes, ConfigExtensionNetrc, p.ConfigExtensionNetrc)
	sent(changes, RegistryExtensionURL, p.RegistryExtensionEndpoint)
	sent(changes, RegistryExtensionNetrc, p.RegistryExtensionNetrc)
	sent(changes, SecretExtensionURL, p.SecretExtensionEndpoint)
	sent(changes, SecretExtensionNetrc, p.SecretExtensionNetrc)
	return changes
}

func sent[T any](changes SettingsPatch, of Setting[T], to *T) {
	if to != nil {
		maps.Copy(changes, of.Patch(*to))
	}
}

// RepoLastPipeline represents a repository with last pipeline execution information.
type RepoLastPipeline struct {
	*APIRepo
	LastPipeline *APIPipeline `json:"last_pipeline,omitempty"`
} //	@name	RepoLastPipeline

// RepoContents counts what is deleted with a repo.
type RepoContents struct {
	Pipelines, Secrets, Registries, Crons int64
}
