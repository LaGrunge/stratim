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
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// flipsAtOnce are the pull requests one flip writes, the others the next.
const flipsAtOnce = 100

// turnOf is what the row waits for at now, by the rules of Classify and the
// settings of its repo, with the tickets it names: zero of one that is not open.
func turnOf(row *model.Pull, settings model.SettingsInForce, reviews bool, now time.Time) model.PullTurn {
	if row.State != model.PullOpen {
		return model.PullTurn{}
	}
	f := FactsOf(row, reviews)
	f.ReviewNotRequired = model.ReviewBeforeMerge.In(settings) == model.ReviewNotRequired
	v := Classify(f, now)
	return model.PullTurn{
		Group: v.Group, MoverRole: v.Role, Movers: v.Movers, Orphan: v.Orphan, WaitingSince: v.Since,
		Also: v.Also, Tasks: v.Tasks, Reviews: f.Reviews, Unreviewed: v.Unreviewed, FlipAt: v.FlipAt,
		Tickets: settings.Tickets(row.Title, row.HeadRef),
	}
}

// flip writes what the pull requests wait for whose time came: a reviewer that
// was silent for too long, an author that sleeps. What the store fails to take is
// left to the next one.
func (s *Reader) flip(ctx context.Context) {
	due, err := s.store.PullsFlipping(s.now().Unix(), flipsAtOnce)
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot list the pull requests that wait for something else by now")
		return
	}
	repos := make(map[int64]*model.Repo)
	for i, row := range due {
		if ctx.Err() != nil {
			return
		}
		repo := repos[row.RepoID]
		if repo == nil {
			repo, err = s.store.GetRepo(row.RepoID)
			repos[row.RepoID] = repo
		}
		if err == nil {
			_, err = s.writer.Apply(repo, row.Number, nil, unchanged)
		}
		if err != nil {
			log.Error().Err(err).Int("left", len(due)-i).Msg("pulls: cannot write what the pull requests wait for by now")
			return
		}
	}
}

// ofMain tells whether the pipeline is a run of the default branch of the repo.
func ofMain(repo *model.Repo, p *model.Pipeline) bool {
	return p.Event == model.EventPush && p.Branch == repo.Branch
}

// mainEnded takes that the last runs of the default branch of a repo are others,
// one ended or is deleted: its red pull requests may wait for another then. Run
// judges them.
func (s *Reader) mainEnded(repoID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended[repoID] = true
}

// runEnded judges the pull requests of the repos of mainEnded, until ctx ends.
func (s *Reader) runEnded(ctx context.Context) {
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.judgeEnded(ctx)
		}
	}
}

// judgeEnded judges those of the repos of mainEnded: the next one those that
// failed, again.
func (s *Reader) judgeEnded(ctx context.Context) {
	s.mu.Lock()
	ended := s.ended
	s.ended = make(map[int64]bool)
	s.mu.Unlock()
	for id := range ended {
		repo, err := s.store.GetRepo(id)
		if err == nil {
			err = s.refold(ctx, repo)
		}
		if err == nil || errors.Is(err, types.ErrRecordNotExist) {
			continue
		}
		s.mainEnded(id)
		if ctx.Err() == nil {
			log.Error().Err(err).Int64("repo", id).Msg("pulls: cannot write what the pull requests of a repo wait for")
		}
	}
}

// judgeMain tells how the default branch of the repo is broken, nil when it is
// not red, and keeps that and how its crons are.
func (s *Reader) judgeMain(repo *model.Repo) (*model.MainBreak, error) {
	defer s.judging(repo.ID)()
	return s.store.PullMainJudge(repo)
}

// judging has the default branch and the crons of a repo judged one at a time,
// so that what is kept is of the last runs, until what it gives is called.
func (s *Reader) judging(repoID int64) (done func()) {
	of, _ := s.mains.LoadOrStore(repoID, new(sync.Mutex))
	mu, _ := of.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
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
