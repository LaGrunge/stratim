// Copyright 2024 Woodpecker Authors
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
	"maps"
	"net/url"
	"strings"
)

type ForgeType string

const (
	ForgeTypeGithub              ForgeType = "github"
	ForgeTypeGitlab              ForgeType = "gitlab"
	ForgeTypeGitea               ForgeType = "gitea"
	ForgeTypeForgejo             ForgeType = "forgejo"
	ForgeTypeBitbucket           ForgeType = "bitbucket"
	ForgeTypeBitbucketDatacenter ForgeType = "bitbucket-dc"
	ForgeTypeAddon               ForgeType = "addon"
)

// ForgeOfEnv is the id of the forge set by the environment of the server: each start
// writes it anew, but for its Orgs.
const ForgeOfEnv int64 = 1

// ForgeOptionGitPassword is the key of AdditionalOptions that is told to nobody.
const ForgeOptionGitPassword = "git-password"

// ForgeUse is how many of the server's repos and users are of a forge.
type ForgeUse struct {
	Repos int64
	Users int64
}

type Forge struct {
	ID                int64          `json:"id"                           xorm:"pk autoincr 'id'"`
	Type              ForgeType      `json:"type"                         xorm:"VARCHAR(250)"`
	URL               string         `json:"url"                          xorm:"VARCHAR(500) 'url'"`
	OAuthClientID     string         `json:"client,omitempty"             xorm:"VARCHAR(250) 'oauth_client_id'"`
	OAuthClientSecret string         `json:"-"                            xorm:"VARCHAR(250) 'oauth_client_secret'"` // do not expose client secret
	SkipVerify        bool           `json:"skip_verify,omitempty"        xorm:"bool"`
	OAuthHost         string         `json:"oauth_host,omitempty"         xorm:"VARCHAR(250) 'oauth_host'"` // public url for oauth if different from url
	Orgs              []string       `json:"orgs,omitempty"               xorm:"json 'orgs'"`               // members of those orgs may log in using this forge, in addition to the globally allowed ones
	AdditionalOptions map[string]any `json:"additional_options,omitempty" xorm:"json"`
} //	@name	Forge

// TableName returns the database table name for xorm.
func (Forge) TableName() string {
	return "forges"
}

// PublicCopy returns a copy of the forge without sensitive information and technical details.
func (f *Forge) PublicCopy() *Forge {
	forge := &Forge{
		ID:   f.ID,
		Type: f.Type,
		URL:  f.URL,
	}

	return forge
}

// WithoutGitPassword returns a copy of the forge whose options do not have the git
// password, and whether they had one.
func (f *Forge) WithoutGitPassword() (*Forge, bool) {
	forge := *f
	password, ok := f.AdditionalOptions[ForgeOptionGitPassword]
	if ok {
		forge.AdditionalOptions = maps.Clone(f.AdditionalOptions)
		delete(forge.AdditionalOptions, ForgeOptionGitPassword)
	}
	return &forge, ok && password != ""
}

// SameTarget tells whether the server talks to the same forge as before, in the same way
// or a stricter one, once f is changed to to.
func (f *Forge) SameTarget(to *Forge) bool {
	return f.Type == to.Type &&
		trimURL(f.URL) == trimURL(to.URL) &&
		f.loginURL() == to.loginURL() &&
		(f.SkipVerify || !to.SkipVerify)
}

// trimURL is the url in one way of the many it can be written in.
func trimURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.Host = strings.ToLower(u.Host)
	if port := u.Port(); (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		u.Host = strings.TrimSuffix(u.Host, ":"+port)
	}
	return u.String()
}

// loginURL is where people log in: the URL if there is no other address for it.
func (f *Forge) loginURL() string { return cmp.Or(trimURL(f.OAuthHost), trimURL(f.URL)) }

// ForgeWithOAuthClientSecret allows to update the client secret.
type ForgeWithOAuthClientSecret struct {
	Forge
	OAuthClientSecret string `json:"oauth_client_secret"`
} //	@name	ForgeWithOAuthClientSecret

// ForgePatch is a change of a forge.
type ForgePatch struct {
	ForgeWithOAuthClientSecret
	// Moved says that another type or url is of the same forge, which has moved: its repos
	// and users have the same ids there.
	Moved bool `json:"moved"`
} //	@name	ForgePatch
