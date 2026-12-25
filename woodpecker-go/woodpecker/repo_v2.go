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
	"fmt"
	"strconv"
)

const pathReposV2 = "%s/api/v2/repos"

// RepoView is a repo as API v2 tells of it: the twin of the server's
// view.RepoView.
type RepoView struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	// DefaultBranch is the branch the forge tells is the default one; ""
	// when it told none.
	DefaultBranch string `json:"default_branch"`
	// ForgeURL is the page of the repo on its forge, if known.
	ForgeURL string `json:"forge_url,omitempty"`
	// Private tells whether the repo is private on its forge.
	Private bool `json:"private"`
	// OrgID is the organization of the repo.
	OrgID int64 `json:"org_id"`
	// Active is false of a repo that is turned off.
	Active bool `json:"active"`
	// TimeoutMinutes is how long a pipeline of the repo may take.
	TimeoutMinutes int64      `json:"timeout_minutes"`
	Rights         RepoRights `json:"rights"`
	// Forge is how the repo stands with its forge: told of an active repo that is
	// asked for by name, to who may push to it.
	Forge *RepoForge `json:"forge,omitempty"`
}

// RepoForge is how a repo stands with its forge, as the server last found it.
type RepoForge struct {
	// State is ok, restored, no_access, not_found, unsettled or unchecked.
	State string `json:"state"`
	// Reason tells what was put right, or what is wrong.
	Reason string `json:"reason,omitempty"`
	// The times are RFC 3339 in UTC, absent for never.
	CheckedAt   string `json:"checked_at,omitempty"`
	RestoredAt  string `json:"restored_at,omitempty"`
	LastEventAt string `json:"last_event_at,omitempty"`
	// ActsAs is the login of the user whose access to the forge the server uses for
	// the repo; empty when they are gone.
	ActsAs string `json:"acts_as,omitempty"`
}

// RepoRights are what the user, or the bot token, of the client may do on a
// repo.
type RepoRights struct {
	Pull  bool `json:"pull"`
	Push  bool `json:"push"`
	Admin bool `json:"admin"`
	// State is fresh, stale when the forge is to be asked again before they are
	// used, or unknown when it never told them.
	State string `json:"state"`
	// ToldAt is when the forge told them, RFC 3339 in UTC.
	ToldAt string `json:"told_at,omitempty"`
}

// RepoViewList are the repos of the user, the one of the newest pipeline
// first.
type RepoViewList struct {
	Items []RepoView `json:"items"`
}

// UserReposOptions limit the repos listed: Limit at most (50 if 0, 200 at
// most).
type UserReposOptions struct {
	Limit int
}

// UserRepos lists the active repos of the user that they may read, the one
// of the newest pipeline first; with a bot token restricted to repos, only
// those.
func (c *client) UserRepos(opt UserReposOptions) (*RepoViewList, error) {
	uri := fmt.Sprintf(pathReposV2, c.addr)
	if opt.Limit > 0 {
		uri += "?limit=" + strconv.Itoa(opt.Limit)
	}
	out := new(RepoViewList)
	return out, c.get(uri, out)
}
