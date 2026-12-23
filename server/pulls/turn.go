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

package pulls

// What the pull requests wait for, as it changes with no write of theirs: by the
// clock, and by the CI of the default branch.

import (
	"errors"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// flipsAtOnce are the pull requests one flip writes, the others the next.
const flipsAtOnce = 100

// turnOf is what the row waits for at now, by the rules of Classify: zero of one
// that is not open.
func turnOf(row *model.Pull, reviews bool, now time.Time) model.PullTurn {
	if row.State != model.PullOpen {
		return model.PullTurn{}
	}
	v := Classify(FactsOf(row, reviews), now)
	return model.PullTurn{
		Group: v.Group, MoverRole: v.Role, Movers: v.Movers, Orphan: v.Orphan, WaitingSince: v.Since,
		Also: v.Also, Tasks: v.Tasks, FlipAt: v.FlipAt,
	}
}

// flip writes what the pull requests wait for whose time came: a reviewer that
// was silent for too long, an author that sleeps.
func (s *Reader) flip() {
	due, err := s.store.PullsFlipping(s.now().Unix(), flipsAtOnce)
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot list the pull requests that wait for something else by now")
		return
	}
	repos := make(map[int64]*model.Repo)
	for _, row := range due {
		repo, ok := repos[row.RepoID]
		if !ok {
			if repo, err = s.store.GetRepo(row.RepoID); err != nil {
				log.Error().Err(err).Int64("repo", row.RepoID).Msg("pulls: cannot read the repo of a pull request")
				repo = nil
			}
			repos[row.RepoID] = repo
		}
		if repo == nil {
			continue
		}
		if _, err := s.writer.Apply(repo, row.Number, nil, unchanged); err != nil {
			log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot write what a pull request waits for")
		}
	}
}

// mainEnded takes the end of a run of the default branch of a repo: its red pull
// requests may wait for another then. Run judges them.
func (s *Reader) mainEnded(repoID int64) {
	s.mu.Lock()
	s.ended[repoID] = true
	s.mu.Unlock()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// judgeEnded judges the pull requests of the repos whose default branch had a
// run end.
func (s *Reader) judgeEnded() {
	s.mu.Lock()
	ended := s.ended
	s.ended = make(map[int64]bool)
	s.mu.Unlock()
	for id := range ended {
		repo, err := s.store.GetRepo(id)
		if err == nil {
			err = s.refold(repo)
		}
		if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			// judged with the next read of its pull requests
			log.Error().Err(err).Int64("repo", id).Msg("pulls: cannot write what the pull requests of a repo wait for")
		}
	}
}

// mainMatters are the numbers of those whose MainOwner may be another than they
// have: that have one, or are red into a default branch that is broken.
func (s *Reader) mainMatters(repo *model.Repo, open []*model.Pull) (map[int64]bool, error) {
	owned, red := make(map[int64]bool), make(map[int64]bool)
	for _, row := range open {
		if row.MainOwner != "" {
			owned[row.Number] = true
		}
		if row.MainOwner != "" || row.BaseRef == repo.Branch && row.HeadStatus.Failed() {
			red[row.Number] = true
		}
	}
	if len(red) == 0 {
		return nil, nil
	}
	if broken, err := s.store.PullMainBroken(repo); err != nil || broken {
		return red, err
	}
	return owned, nil
}

// headPassed has the forge asked soon whether the pull request, whose head
// pipeline just passed, may be merged, if it was blocked: that may have been all
// it lacked, and no webhook tells.
func (s *Reader) headPassed(repo *model.Repo, number int64) {
	row, err := s.writer.find(repo.ID, number)
	if err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot read a pull request whose CI passed")
		return
	}
	if row != nil && row.State == model.PullOpen && blockedThoughGreen(row) {
		s.askReviews(repo, mergeSettle)
	}
}

// blockedThoughGreen tells whether the row was last told to be blocked, its CI
// passed.
func blockedThoughGreen(row *model.Pull) bool {
	return row.MergeState == model.PullMergeStateBlocked && row.HeadStatus == model.StatusSuccess
}
