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

// Who takes part in the pull requests of repos.

import (
	"cmp"
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
)

// PersonView is an account of a forge. How much somebody did, or when, is not
// told: the list is of who there is.
type PersonView struct {
	Login string `json:"login"`
	// Avatar is the URL of their picture on the forge.
	Avatar string `json:"avatar,omitempty"`
} //	@name	PersonView

// PeopleList is who took part in the pull requests of repos lately.
type PeopleList struct {
	// Items are by login, each once however many of the repos they took part in.
	Items []PersonView `json:"items"`
	// Since is from when on they took part. Alone it does not change an ETag.
	Since string `json:"since"`
	// Errors tells of the repos whose people may not all be told yet.
	Errors []RepoError `json:"errors,omitempty"`
} //	@name	PeopleList

// ETag tells whether the list changed, not with its Since.
func (l *PeopleList) ETag() string {
	c := *l
	c.Since = ""
	return ETagOf(c)
}

// troubleHistory tells of a repo whose pull requests that ended are still being
// read.
const troubleHistory = "history_reading"

// People is who worked on a pull request of the repos the user may read as its
// author, was asked for a review or gave one in the last pulls.HistoryFor, bots left out. No forge
// is asked.
func (s *Service) People(a *Access, repoRefs []string) (*PeopleList, error) {
	repos, err := scopeRepos(a, repoRefs)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(repos))
	for i, repo := range repos {
		ids[i] = repo.ID
	}
	now := time.Now()
	since := now.Add(-pulls.HistoryFor)
	found, err := a.Store().PullPeople(ids, since.Unix())
	if err != nil {
		return nil, err
	}
	syncs, err := a.Store().PullSyncs(ids)
	if err != nil {
		return nil, err
	}
	syncOf := make(map[int64]*model.PullSync, len(syncs))
	for _, sync := range syncs {
		syncOf[sync.RepoID] = sync
	}
	list := &PeopleList{Items: people(found), Since: TimeAt(since.Unix())}
	for _, repo := range repos {
		if code := s.peopleTrouble(repo, syncOf[repo.ID], now); code != "" {
			list.Errors = append(list.Errors, RepoError{Repo: repo.FullName, Code: code})
		}
	}
	return list, nil
}

// peopleTrouble is why not all who took part in the repo may be told.
func (s *Service) peopleTrouble(repo *model.Repo, sync *model.PullSync, now time.Time) string {
	if !repo.IsActive {
		return string(troubleInactive)
	}
	if t := pulls.TroubleOf(sync, now); t != "" {
		return string(t)
	}
	if sync.HistoryReadAt == 0 && s.listsClosed(repo) {
		return troubleHistory
	}
	return ""
}

// listsClosed tells whether the forge of the repo lists the pull requests that
// ended: true too when it is not known just now.
func (s *Service) listsClosed(repo *model.Repo) bool {
	if s.ForgeOf == nil {
		return false
	}
	f, err := s.ForgeOf(repo)
	if err != nil {
		return true
	}
	_, ok := f.(forge.PullRequestClosedLister)
	return ok
}

// people are the accounts of those found, each once, with the picture they last
// took part with.
func people(found []*model.PullPerson) []PersonView {
	last := make(map[string]*model.PullPerson, len(found))
	for _, p := range found {
		if was := last[p.LoginKey]; was == nil || cmp.Or(cmp.Compare(p.LastAt, was.LastAt), cmp.Compare(p.RepoID, was.RepoID)) > 0 {
			last[p.LoginKey] = p
		}
	}
	keys := make([]string, 0, len(last))
	for key := range last {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	views := make([]PersonView, len(keys))
	for i, key := range keys {
		views[i] = PersonView{Login: last[key].Login, Avatar: last[key].Avatar}
	}
	return views
}
