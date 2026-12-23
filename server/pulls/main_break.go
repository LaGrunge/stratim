// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pulls

import (
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// mainRan takes that a pipeline that is of no pull request ended, or is deleted.
// Of the default branch or a cron, how that is broken is judged at once: it is
// told with the event of the end. What else the end of one of the branch changes,
// what the pull requests wait for and who is to repair the crons, is judged by Run.
func (s *Reader) mainRan(repo *model.Repo, p *model.Pipeline) {
	if !ofMain(repo, p) && p.Event != model.EventCron {
		return
	}
	unlock := s.judging(repo.ID)
	err := s.store.PullMainJudgeOf(repo, p)
	unlock()
	if err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot write how the default branch or a cron of a repo is broken")
	}
	if err != nil || ofMain(repo, p) {
		s.mainEnded(repo.ID)
	}
}

// CronsChanged is told a repo whose crons changed: one that is gone, disabled or
// named otherwise is not broken any more.
func (s *Reader) CronsChanged(repoID int64) { s.mainEnded(repoID) }
