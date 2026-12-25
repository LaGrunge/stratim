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

const pathForgesV2 = "%s/api/v2/forges"

// ForgesSet are the forges of the server as they are set: the twin of the server's
// view.ForgeList. No secret is told.
type ForgesSet struct {
	Items []ForgeSet `json:"items"`
	// RedirectURL is where a forge sends back who logs in: its OAuth application is
	// to have it.
	RedirectURL string `json:"redirect_url"`
}

// ForgeSet is a forge of the server.
type ForgeSet struct {
	ID int64 `json:"id"`
	// Type is github, gitlab, gitea, forgejo, bitbucket, bitbucket-dc or addon.
	Type string `json:"type"`
	URL  string `json:"url"`
	// ClientID is of its OAuth application, HasSecret whether its secret is set.
	ClientID  string `json:"client_id"`
	HasSecret bool   `json:"has_secret"`
	// OAuthHost is the address who logs in is sent to, when it is not the URL.
	OAuthHost  string `json:"oauth_host,omitempty"`
	SkipVerify bool   `json:"skip_verify"`
	// Orgs are those whose members may log in, besides those of the whole server.
	Orgs []string `json:"orgs"`
	// Options are what only forges of its type have.
	Options        map[string]any `json:"options"`
	HasGitPassword bool           `json:"has_git_password"`
	// FromEnv: it is set by the environment of the server, but for its orgs.
	FromEnv bool `json:"from_env"`
	// Repos and Users are how many of the server are of it.
	Repos int64 `json:"repos"`
	Users int64 `json:"users"`
}

// ForgesSet lists the forges of the server, for its admins.
func (c *client) ForgesSet() (*ForgesSet, error) {
	out := new(ForgesSet)
	return out, c.get(fmt.Sprintf(pathForgesV2, c.addr), out)
}
