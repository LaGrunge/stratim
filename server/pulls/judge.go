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

// A setting that changed what the open pull requests of a repo wait for, or those
// of all repos of an organization or of the server.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// JudgeJobKind is the kind of the jobs that judge the open pull requests of a
	// repo again, or queue one of each repo.
	JudgeJobKind = "pulls.judge"
	// A server judges the repos one after another: those of an organization are
	// many, and leave its other workers to other jobs.
	judgesAtOnce = 1
)

type judgePayload struct {
	Level model.SettingsLevel `json:"level"`
	ID    int64               `json:"id,omitempty"`
}

// Judge has the open pull requests judged again that settings of the level hold
// of, once these are stored, by whichever server: a repo is a job. Each call is
// jobs of its own, as one that runs may have read the settings before. Should
// it fail, the next read of the list of a repo judges them.
func (s *Reader) Judge(of model.SettingsOf) error {
	return s.enqueueJudge(of, rand.Text())
}

func (s *Reader) enqueueJudge(of model.SettingsOf, change string) error {
	_, err := s.queue.Enqueue(JudgeJobKind, fmt.Sprintf("%s/%d/%s", of.Level, of.ID, change), judgePayload{Level: of.Level, ID: of.ID}, 0)
	return err
}

// runJudge is the job of a repo, or that queues those of the repos: made again
// after it failed, it queues some twice, which only judges them twice.
func (s *Reader) runJudge(ctx context.Context, job jobs.Job) error {
	var p judgePayload
	if err := job.Decode(&p); err != nil {
		return err
	}
	if p.Level == model.SettingsRepo {
		repo, err := s.store.GetRepo(p.ID)
		if errors.Is(err, types.ErrRecordNotExist) || err == nil && !repo.IsActive {
			return nil
		}
		if err != nil {
			return err
		}
		return s.refold(ctx, repo)
	}
	repos, err := s.store.RepoListAll(true, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return err
	}
	for _, repo := range repos {
		if p.Level == model.SettingsOrg && repo.OrgID != p.ID {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.enqueueJudge(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, job.Key); err != nil {
			return err
		}
	}
	return nil
}
