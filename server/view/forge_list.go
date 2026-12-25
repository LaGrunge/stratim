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
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// ForgeList are the forges of the server.
type ForgeList struct {
	// Items are in the order they were added.
	Items []ForgeRow `json:"items"`
	// RedirectURL is where a forge sends back who logs in: its OAuth application is
	// to have it.
	RedirectURL string `json:"redirect_url"`
} //	@name	ForgeList

// ForgeRow is a forge, without its secrets.
type ForgeRow struct {
	ID   int64  `json:"id"`
	Type string `enums:"github,gitlab,gitea,forgejo,bitbucket,bitbucket-dc,addon" json:"type"`
	URL  string `json:"url"`
	// ClientID is of its OAuth application.
	ClientID string `json:"client_id"`
	// HasSecret tells whether the secret of the application is set.
	HasSecret bool `json:"has_secret"`
	// OAuthHost is the address who logs in is sent to, when it is not the URL.
	OAuthHost  string `json:"oauth_host,omitempty"`
	SkipVerify bool   `json:"skip_verify"`
	// Orgs are those whose members may log in, besides those of the whole server.
	Orgs []string `json:"orgs"`
	// Options are what only forges of its type have, by the keys of API v1.
	Options map[string]any `json:"options"`
	// HasGitPassword tells whether the options have a git password, which is left out
	// of them.
	HasGitPassword bool `json:"has_git_password"`
	// FromEnv: it is set by the environment of the server, and written anew at each
	// start, but for its orgs.
	FromEnv bool `json:"from_env"`
	// Repos and Users are how many of this server are of it.
	Repos int64 `json:"repos"`
	Users int64 `json:"users"`
} //	@name	ForgeRow

// Forges tells the forges there are; host is the address of the server for OAuth.
func Forges(s store.Store, host string) (*ForgeList, error) {
	forges, err := s.ForgeList(&model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, err
	}
	uses, err := s.ForgeUses()
	if err != nil {
		return nil, err
	}
	list := &ForgeList{Items: make([]ForgeRow, len(forges)), RedirectURL: host + "/authorize"}
	for i, stored := range forges {
		forge, hasPassword := stored.WithoutGitPassword()
		row := ForgeRow{
			ID: forge.ID, Type: string(forge.Type), URL: forge.URL, ClientID: forge.OAuthClientID,
			HasSecret: forge.OAuthClientSecret != "", OAuthHost: forge.OAuthHost, SkipVerify: forge.SkipVerify,
			Orgs: forge.Orgs, Options: forge.AdditionalOptions, HasGitPassword: hasPassword,
			FromEnv: forge.ID == model.ForgeOfEnv, Repos: uses[forge.ID].Repos, Users: uses[forge.ID].Users,
		}
		if row.Orgs == nil {
			row.Orgs = []string{}
		}
		if row.Options == nil {
			row.Options = make(map[string]any)
		}
		list.Items[i] = row
	}
	slices.SortFunc(list.Items, func(a, b ForgeRow) int { return cmp.Compare(a.ID, b.ID) })
	return list, nil
}
