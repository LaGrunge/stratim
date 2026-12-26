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
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
)

// MaxStateRepos are the repos a list of states is of at most: as many as a list
// of repos has unless asked for more.
const MaxStateRepos = DefaultRepoLimit

// RepoState is how a repo is, in a few words and numbers.
type RepoState struct {
	Repo   string `json:"repo"`
	RepoID int64  `json:"repo_id"`
	// State is red when the default branch or an enabled cron is, or a cron did
	// not start; else that of the default branch.
	State string `json:"state"`
	// Main is green or red as the last run of the default branch that ended so,
	// also while a newer one runs; none without one.
	Main string `json:"main"`
	// MainRunning tells that its newest run runs, or waits to.
	MainRunning bool `json:"main_running"`
	// CronsRed are the enabled crons that are red, CronsMissed those whose last
	// run could not start: one may be both.
	CronsRed    int `json:"crons_red"`
	CronsMissed int `json:"crons_missed"`
	// PullsOpen are the open pull requests, PullsRed those whose head pipeline
	// failed; none told while they are not known.
	PullsOpen *int `json:"pulls_open,omitempty"`
	PullsRed  *int `json:"pulls_red,omitempty"`
} //	@name	RepoState

// RepoStateList are the states of repos, in the order asked for, or as a list
// of the user's repos has them.
type RepoStateList struct {
	Items []RepoState `json:"items"`
	// Errors tells of the repos whose pull requests are not known, or not as
	// they are now.
	Errors  []RepoError `json:"errors,omitempty"`
	EventID int64       `json:"event_id"`
} //	@name	RepoStateList

// ETag tells whether the list changed, not with its event.
func (l *RepoStateList) ETag() string {
	c := *l
	c.EventID = 0
	return ETagOf(c)
}

// RepoStates are the states of the repos the user may read, of the rows the
// board keeps: no forge is asked, and, once kept, the store is not read but for
// the user's repos.
func (s *Service) RepoStates(a *Access, repoRefs []string) (*RepoStateList, error) {
	eventID, kept := s.Board.Seen()
	if !kept {
		eventID = s.head()
	}
	repos, err := scopeReposOf(a, repoRefs, MaxStateRepos)
	if err != nil {
		return nil, err
	}
	list := &RepoStateList{Items: make([]RepoState, 0, len(repos)), EventID: eventID}
	read, upTo, err := s.readBoard(a, repos, true)
	if err != nil {
		return nil, err
	}
	if kept {
		// the list is as of the oldest event its rows have the changes of
		list.EventID = min(list.EventID, upTo)
	}
	now := time.Now()
	for i, repo := range repos {
		v := newRepoState(repo, read[i].heads, now)
		rp := read[i].pulls
		trouble := rp.trouble(repo, now)
		if trouble != "" && trouble != pulls.ReviewsStale {
			list.Errors = append(list.Errors, RepoError{Repo: repo.FullName, Code: string(trouble)})
		}
		if trouble != troubleInactive && rp.sync != nil && rp.sync.SeededAt != 0 {
			open, red := len(rp.rows), 0
			for _, r := range rp.rows {
				if bucketOf(r.pull, r.head) == BucketFixCI {
					red++
				}
			}
			v.PullsOpen, v.PullsRed = &open, &red
		}
		list.Items = append(list.Items, v)
	}
	return list, nil
}

func newRepoState(repo *model.Repo, rows []headRow, now time.Time) RepoState {
	v := RepoState{Repo: repo.FullName, RepoID: repo.ID, Main: HeadNone}
	for i := range rows {
		h := &rows[i].view
		switch {
		case h.Kind == HeadBranch:
			v.Main, v.MainRunning = colorOf(h), h.State == HeadRunning
		case h.Disabled:
		default:
			if colorOf(h) == HeadRed {
				v.CronsRed++
			}
			if newHeadMissed(repo, rows[i].cron, now) != nil {
				v.CronsMissed++
			}
		}
	}
	v.State = v.Main
	if v.CronsRed > 0 || v.CronsMissed > 0 {
		v.State = HeadRed
	}
	return v
}

// colorOf is green or red as the last run of a row that ended so, whatever runs
// now; none without one.
func colorOf(h *HeadView) string {
	switch {
	case h.RedSince != nil:
		return HeadRed
	case slices.ContainsFunc(h.Runs, func(r RunCell) bool { return r.Status == string(model.StatusSuccess) }):
		return HeadGreen
	}
	return HeadNone
}
