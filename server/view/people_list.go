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
	"net/url"
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
)

// What an admin of the server is told of who and what is on it.

// UserList are the users of the server.
type UserList struct {
	// Items are by login.
	Items []UserRow `json:"items"`
	// Forges are those a user may be of.
	Forges []ForgeName `json:"forges"`
	// Open tells whether anybody whom a forge lets in may sign in, or only who is here.
	Open bool `json:"open"`
} //	@name	UserList

// ForgeName is a forge by the name of its host.
type ForgeName struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
} //	@name	ForgeName

// UserRow is a user, and what hangs on them.
type UserRow struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	// ForgeRemoteID is the ID on the forge; absent until they sign in first.
	ForgeID       int64  `json:"forge_id"`
	ForgeRemoteID string `json:"forge_remote_id,omitempty"`
	Email         string `json:"email,omitempty"`
	AvatarURL     string `json:"avatar_url,omitempty"`
	Admin         bool   `json:"admin"`
	// AdminByConfig: the configuration of the server names them as an admin. AdminAgain:
	// it does, and somebody took that from them until the server restarts.
	AdminByConfig bool `json:"admin_by_config,omitempty"`
	AdminAgain    bool `json:"admin_again,omitempty"`
	// SignedIn: they did, so the server has their access to the forge.
	SignedIn bool `json:"signed_in"`
	// Repos is how many active repos the server uses their access to the forge for, and
	// Refused of how many of them the forge refuses it.
	Repos   int `json:"repos"`
	Refused int `json:"refused"`
	// Tokens is how many bot tokens of theirs work.
	Tokens int64 `json:"tokens"`
} //	@name	UserRow

// UserContents is what hangs on a user.
type UserContents struct {
	// Repos are the active ones the server uses their access to the forge for, by name.
	Repos []ActingRepo `json:"repos"`
	// Org is their own organization, which is deleted with them; absent when none is.
	Org    *OrgContents `json:"org,omitempty"`
	Tokens int64        `json:"tokens"`
} //	@name	UserContents

// ActingRepo is a repo the server uses the access of a user for.
type ActingRepo struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	// State is that of RepoForge.
	State model.ForgeState `json:"state" swaggertype:"string"`
	// Lost: it is deleted with the user, whoever's access is used.
	Lost bool `json:"lost,omitempty"`
} //	@name	ActingRepo

// OrgContents is what is lost with an organization.
type OrgContents struct {
	Name string `json:"name"`
	// Repos are those turned off too, deleted with their Pipelines and Secrets.
	Repos      int64 `json:"repos"`
	Pipelines  int64 `json:"pipelines"`
	Secrets    int64 `json:"secrets"`
	Registries int64 `json:"registries"`
	Agents     int64 `json:"agents"`
	// Unfinished are the pipelines of its repos that are not over: it is not deleted
	// before they are.
	Unfinished []UnfinishedPipeline `json:"unfinished"`
} //	@name	OrgContents

// ServerOrgList are the organizations of the server, but those of users.
type ServerOrgList struct {
	// Items are by name.
	Items []ServerOrg `json:"items"`
} //	@name	ServerOrgList

// ServerOrg is an organization with how many repos it has, on and turned off.
type ServerOrg struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Forge is the name of its forge. OtherForge: it is another than that of the user, who
	// finds the organization by its name and ForgeID.
	Forge      string `json:"forge"`
	ForgeID    int64  `json:"forge_id"`
	OtherForge bool   `json:"other_forge,omitempty"`
	Repos      int    `json:"repos"`
	ReposOff   int    `json:"repos_off"`
} //	@name	ServerOrg

// ServerRepoList are the repos of the server.
type ServerRepoList struct {
	// Items are by name.
	Items []ServerRepo `json:"items"`
} //	@name	ServerRepoList

// ServerRepo is a repo, and how it stands with its forge.
type ServerRepo struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	ForgeID  int64  `json:"forge_id"`
	Active   bool   `json:"active"`
	// ActsAsID is the id of the user whose access to the forge the server uses for an
	// active repo; absent when they are gone.
	ActsAsID int64 `json:"acts_as_id,omitempty"`
	// Forge is told of an active repo.
	Forge *RepoForge `json:"forge,omitempty"`
} //	@name	ServerRepo

func everyone() *model.ListOptionsWithAll { return &model.ListOptionsWithAll{All: true} }

// forgeName is the host of the forge, else its type.
func forgeName(forge *model.Forge) string {
	if at, err := url.Parse(cmp.Or(forge.OAuthHost, forge.URL)); err == nil && at.Hostname() != "" {
		return at.Hostname()
	}
	return string(forge.Type)
}

// Users tells of all users; admins are those the configuration names, open whether
// anybody may sign in.
func (s *Service) Users(a *Access, admins *permissions.Admins, open bool) (*UserList, error) {
	users, err := a.Store().GetUserList(everyone())
	if err != nil {
		return nil, err
	}
	forges, err := a.Store().ForgeList(everyone())
	if err != nil {
		return nil, err
	}
	acting, err := a.Store().RepoCountsByUser()
	if err != nil {
		return nil, err
	}
	tokens, err := a.Store().ActiveBotTokens(time.Now().Unix())
	if err != nil {
		return nil, err
	}
	list := &UserList{Items: make([]UserRow, 0, len(users)), Forges: make([]ForgeName, 0, len(forges)), Open: open}
	for _, forge := range forges {
		list.Forges = append(list.Forges, ForgeName{ID: forge.ID, Name: forgeName(forge)})
	}
	for _, user := range users {
		revoked := admins.IsRevoked(user)
		v := UserRow{
			ID: user.ID, Login: user.Login, ForgeID: user.ForgeID, Email: user.Email, AvatarURL: user.Avatar,
			Admin: user.Admin, AdminByConfig: revoked || admins.IsAdmin(user), AdminAgain: revoked && !user.Admin,
			Repos: acting[user.ID].Active, Refused: acting[user.ID].Refused, Tokens: tokens[user.ID],
		}
		if user.ForgeRemoteID.IsValid() {
			v.ForgeRemoteID, v.SignedIn = string(user.ForgeRemoteID), user.AccessToken != ""
		}
		list.Items = append(list.Items, v)
	}
	return list, nil
}

// UserContents tells what hangs on the user.
func (s *Service) UserContents(a *Access, userID int64) (*UserContents, error) {
	user, err := a.Store().GetUser(userID)
	if err != nil {
		return nil, err
	}
	org, err := a.Store().OrgLostWithUser(user)
	if err != nil {
		return nil, err
	}
	is := &UserContents{Repos: []ActingRepo{}}
	if org != nil {
		if is.Org, err = s.OrgContents(a, org); err != nil {
			return nil, err
		}
	}
	repos, err := a.Store().ReposActingAs(user.ID)
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		is.Repos = append(is.Repos, ActingRepo{
			ID: repo.ID, FullName: repo.FullName, State: cmp.Or(repo.ForgeCheck.State, model.ForgeUnchecked),
			Lost: org != nil && repo.OrgID == org.ID,
		})
	}
	tokens, err := a.Store().ActiveBotTokens(time.Now().Unix())
	is.Tokens = tokens[user.ID]
	return is, err
}

// OrgContents tells what is lost with the organization.
func (s *Service) OrgContents(a *Access, org *model.Org) (*OrgContents, error) {
	has, err := a.Store().OrgContents(org.ID)
	if err != nil {
		return nil, err
	}
	repos, err := a.Store().OrgRepoList(org, everyone())
	if err != nil {
		return nil, err
	}
	ids, names := make([]int64, 0, len(repos)), make(map[int64]string, len(repos))
	for _, repo := range repos {
		ids = append(ids, repo.ID)
		names[repo.ID] = repo.Name
	}
	left, err := a.Store().PipelinesUnfinished(ids...)
	if err != nil {
		return nil, err
	}
	return &OrgContents{
		Name: org.Name, Repos: has.Repos, Pipelines: has.Pipelines, Secrets: has.Secrets, Registries: has.Registries, Agents: has.Agents,
		Unfinished: Unfinished(left, names),
	}, nil
}

// ServerOrgs tells of the organizations of the server.
func (s *Service) ServerOrgs(a *Access) (*ServerOrgList, error) {
	orgs, err := a.Store().OrgList(everyone())
	if err != nil {
		return nil, err
	}
	forges, err := a.Store().ForgeList(everyone())
	if err != nil {
		return nil, err
	}
	has, err := a.Store().RepoCountsByOrg()
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(forges))
	for _, forge := range forges {
		names[forge.ID] = forgeName(forge)
	}
	list := &ServerOrgList{Items: make([]ServerOrg, 0, len(orgs))}
	for _, org := range orgs {
		list.Items = append(list.Items, ServerOrg{
			ID: org.ID, Name: org.Name, ForgeID: org.ForgeID, Forge: names[org.ForgeID], OtherForge: org.ForgeID != a.user.ForgeID,
			Repos: has[org.ID].Active, ReposOff: has[org.ID].Off,
		})
	}
	slices.SortFunc(list.Items, func(x, y ServerOrg) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.ID, y.ID))
	})
	return list, nil
}

// ServerRepos tells of all repos of the server.
func (s *Service) ServerRepos(a *Access) (*ServerRepoList, error) {
	repos, err := a.Store().ReposOfServer()
	if err != nil {
		return nil, err
	}
	users, err := a.Store().GetUserList(everyone())
	if err != nil {
		return nil, err
	}
	logins := make(map[int64]string, len(users))
	for _, user := range users {
		logins[user.ID] = user.Login
	}
	var active []int64
	for _, repo := range repos {
		if repo.IsActive {
			active = append(active, repo.ID)
		}
	}
	events, err := a.Store().WebhookLastReceived(active...)
	if err != nil {
		return nil, err
	}
	list := &ServerRepoList{Items: make([]ServerRepo, 0, len(repos))}
	for _, repo := range repos {
		v := ServerRepo{ID: repo.ID, FullName: repo.FullName, ForgeID: repo.ForgeID, Active: repo.IsActive}
		if repo.IsActive {
			login, here := logins[repo.UserID]
			v.Forge = newRepoForge(repo.ForgeCheck, events[repo.ID], login)
			if here {
				v.ActsAsID = repo.UserID
			}
		}
		list.Items = append(list.Items, v)
	}
	return list, nil
}
