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
	"maps"
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// PersonView is an account of a forge. How much somebody did, or when, is not
// told: the list is of who there is.
type PersonView struct {
	Login string `json:"login"`
	// ForgeID is the forge it is of: another forge's of the same login is
	// somebody else.
	ForgeID int64 `json:"forge_id"`
	// Avatar is the URL of their picture on the forge.
	Avatar string `json:"avatar,omitempty"`
} //	@name	PersonView

// PeopleList is who took part in the pull requests of repos lately.
type PeopleList struct {
	// Items are by login, each account once however many of the repos it took
	// part in.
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

// People is who worked on a pull request of the repos the user may read as its
// author, was asked for a review or gave one in the last pulls.HistoryFor, bots
// left out. No forge is asked.
func (s *Service) People(a *Access, repoRefs []string) (*PeopleList, error) {
	repos, err := scopeRepos(a, repoRefs)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(repos))
	forgeOf := make(map[int64]int64, len(repos))
	for i, repo := range repos {
		ids[i], forgeOf[repo.ID] = repo.ID, repo.ForgeID
	}
	now := time.Now()
	since := now.Add(-pulls.HistoryFor)
	found, err := a.Store().PullPeople(ids, since.Unix())
	if err != nil {
		return nil, err
	}
	reads, err := readsOf(a.Store(), ids)
	if err != nil {
		return nil, err
	}
	list := &PeopleList{Items: people(found, forgeOf), Since: TimeAt(since.Unix())}
	for _, repo := range repos {
		trouble, err := s.peopleTrouble(a.Store(), repo, reads, now)
		if err != nil {
			return nil, err
		}
		if trouble != "" {
			list.Errors = append(list.Errors, RepoError{Repo: repo.FullName, Code: string(trouble)})
		}
	}
	return list, nil
}

// repoReads is how the reads of the pull requests of repos went, by repo: of the
// open ones, of their reviews and of those that ended.
type repoReads struct {
	open    map[int64]*model.PullSync
	reviews map[int64]*model.PullReviewSync
	history map[int64]*model.PullHistorySync
}

func readsOf(st store.Store, repoIDs []int64) (*repoReads, error) {
	open, err := st.PullSyncs(repoIDs)
	if err != nil {
		return nil, err
	}
	reviews, err := st.PullReviewSyncs(repoIDs)
	if err != nil {
		return nil, err
	}
	history, err := st.PullHistorySyncs(repoIDs)
	if err != nil {
		return nil, err
	}
	reads := &repoReads{
		open: make(map[int64]*model.PullSync), reviews: make(map[int64]*model.PullReviewSync), history: make(map[int64]*model.PullHistorySync),
	}
	for _, sync := range open {
		reads.open[sync.RepoID] = sync
	}
	for _, sync := range reviews {
		reads.reviews[sync.RepoID] = sync
	}
	for _, sync := range history {
		reads.history[sync.RepoID] = sync
	}
	return reads, nil
}

// peopleTrouble is why not all who took part in the repo may be told: that not all
// that ended are known goes before that a review of one open is not.
func (s *Service) peopleTrouble(st store.Store, repo *model.Repo, reads *repoReads, now time.Time) (pulls.Trouble, error) {
	if !repo.IsActive {
		return troubleInactive, nil
	}
	open, reviews := reads.open[repo.ID], reads.reviews[repo.ID]
	if t := pulls.TroubleOf(open, now); t != "" {
		return t, nil
	}
	if s.listsClosed(repo) {
		if t := pulls.HistoryTroubleOf(open, reads.history[repo.ID], now); t != "" {
			return t, nil
		}
	}
	if !pulls.ReviewReadsAreStale(reviews, now) {
		return "", nil
	}
	rows, err := st.PullsOpen(repo.ID)
	if slices.ContainsFunc(rows, func(row *model.Pull) bool { return pulls.ReviewsAreStale(reviews, row, now) }) {
		return pulls.ReviewsStale, err
	}
	return "", err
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
// took part with; forgeOf tells the forge of a repo: a login is of one.
func people(found []*model.PullPerson, forgeOf map[int64]int64) []PersonView {
	type account struct {
		login string
		forge int64
	}
	last := make(map[account]*model.PullPerson, len(found))
	for _, p := range found {
		of := account{model.LoginKey(p.Login), forgeOf[p.RepoID]}
		if was := last[of]; was == nil || cmp.Or(cmp.Compare(p.LastAt, was.LastAt), cmp.Compare(p.RepoID, was.RepoID)) > 0 {
			last[of] = p
		}
	}
	accounts := slices.SortedFunc(maps.Keys(last), func(a, b account) int {
		return cmp.Or(cmp.Compare(a.login, b.login), cmp.Compare(a.forge, b.forge))
	})
	views := make([]PersonView, len(accounts))
	for i, of := range accounts {
		views[i] = PersonView{Login: last[of].Login, ForgeID: of.forge, Avatar: last[of].Avatar}
	}
	return views
}
