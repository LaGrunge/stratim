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
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
)

// Told is since when, and how far, rights are known.
type Told struct {
	// State is fresh; stale, when they were told too long ago to be used
	// without asking the forge again; or unknown, when it never told them.
	State perm.State `json:"state" swaggertype:"string"`
	// At is when the forge told them, RFC 3339 in UTC; absent when it did not.
	At string `json:"told_at,omitempty"`
}

// RepoRights are what the user, or the bot token, of the request may do on a
// repo.
type RepoRights struct {
	Pull bool `json:"pull"`
	// Push is false of a bot token without the restart scope, Admin of every
	// bot token.
	Push  bool `json:"push"`
	Admin bool `json:"admin"`
	Told
} //	@name	RepoRights

// OrgRights are what the user may do in an organization.
type OrgRights struct {
	Admin bool `json:"admin"`
	Told
} //	@name	OrgRights

// OrgView is an organization of the user.
type OrgView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Personal tells whether it is the user's own, that of their name.
	Personal bool      `json:"personal"`
	Rights   OrgRights `json:"rights"`
} //	@name	OrgView

// OrgViewList are organizations.
type OrgViewList struct {
	Items []OrgView `json:"items"`
} //	@name	OrgViewList

// ETag is the ETag of the list.
func (l *OrgViewList) ETag() string { return ETagOf(l) }

// Rights are what the forge told the user may do on the repo, and how far that can
// be relied on: to tell them, not to act by. The forge is not asked.
func (a *Access) Rights(repo *model.Repo) RepoRights {
	is := a.effective(repo, func(stored *model.Perm) *model.Perm { return stored })
	return RepoRights{Pull: a.canRead(repo), Push: is.Push, Admin: is.Admin, Told: a.told(repo)}
}

func (a *Access) told(repo *model.Repo) Told {
	stored, err := a.storedPerm(repo)
	if err != nil {
		log.Error().Err(err).Int64("repo", repo.ID).Msg("view: cannot look up a permission")
	}
	told := Told{State: perm.StateOf(a.user, repo, stored, time.Now())}
	if stored != nil {
		told.At = TimeAt(stored.Synced)
	}
	return told
}

// Unread are the ids of the repos of refs there are, but that the user may not
// read by the permission stored, which the forge is to be asked for again.
func (a *Access) Unread(refs []string) ([]int64, error) {
	repos, err := a.lookUp(refs)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, repo := range repos {
		if !a.canRead(repo) && a.told(repo).State != perm.Fresh {
			ids = append(ids, repo.ID)
		}
	}
	return ids, nil
}

// Memberships are what the forges told of who is in which organization, without
// asking them: when, and whether it still holds; nil when they did not.
type Memberships func(user *model.User, org string) (*model.OrgPerm, time.Time, bool)

// Orgs are the organizations of the user, their own first, and those whose rights
// the forge is to be asked for again.
func (s *Service) Orgs(a *Access) (*OrgViewList, []*model.Org, error) {
	orgs, err := a.store.OrgListOf(a.user)
	if err != nil {
		return nil, nil, err
	}
	list := &OrgViewList{Items: make([]OrgView, 0, len(orgs))}
	var due []*model.Org
	for _, org := range orgs {
		told := Told{State: perm.Fresh}
		is, _ := perm.InOrg(a.user, org, func() (*model.OrgPerm, error) {
			known, at, holds := s.Memberships(a.user, org.Name)
			switch {
			case known == nil:
				told.State = perm.Unknown
			case !holds:
				told.State = perm.Stale
			}
			told.At = TimeAt(at.Unix())
			return known, nil
		})
		if told.State != perm.Fresh {
			due = append(due, org)
		}
		if !is.Member && !is.Admin && told.State != perm.Unknown {
			continue
		}
		v := OrgView{ID: org.ID, Name: org.Name, Personal: org.ID == a.user.OrgID, Rights: OrgRights{Admin: is.Admin, Told: told}}
		if v.Personal {
			list.Items = append([]OrgView{v}, list.Items...)
		} else {
			list.Items = append(list.Items, v)
		}
	}
	return list, due, nil
}
