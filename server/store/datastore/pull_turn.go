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

package datastore

import (
	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// PullsFlipping gives the open pull requests that wait for something else at
// now (unix seconds) though nothing changed, the longest due first, limit at
// most: their repos, numbers and nothing else.
func (s storage) PullsFlipping(now int64, limit int) ([]*model.Pull, error) {
	rows := []*model.Pull{}
	err := s.engine.Cols("repo_id", "number").
		Where("state = ? AND flip_at > 0 AND flip_at <= ?", model.PullOpen, now).
		Asc("flip_at", "id").Limit(limit).Find(&rows)
	return rows, err
}

// PullOrphans counts the open pull requests nobody will move, by why.
func (s storage) PullOrphans() (map[model.PullOrphan]int64, error) {
	var rows []struct {
		Orphan model.PullOrphan `xorm:"'orphan'"`
		N      int64            `xorm:"'n'"`
	}
	err := s.engine.Table("pulls").Select("orphan, COUNT(*) AS n").
		Where("state = ? AND orphan <> ''", model.PullOpen).GroupBy("orphan").Find(&rows)
	counts := make(map[model.PullOrphan]int64, len(rows))
	for _, row := range rows {
		counts[row.Orphan] = row.N
	}
	return counts, err
}

// PullMainBroken tells whether the default branch of the repo is broken, as
// model.MainBreak has it.
func (s storage) PullMainBroken(repo *model.Repo) (bool, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	b, _, err := s.mainBreak(sess, repo, nil)
	return b != nil, err
}

// mainOwner is who is to repair the default branch of the repo when the red
// pipeline failed only what that fails too, else empty.
func (s storage) mainOwner(sess *xorm.Session, repo *model.Repo, p *model.Pipeline) (string, error) {
	b, failed, err := s.mainBreak(sess, repo, p)
	if err != nil || !b.Explains(p, failed) {
		return "", err
	}
	return b.Owner, nil
}

// mainBreak tells how the default branch of the repo is broken, nil when it is
// not, and then the keys of the steps the pipeline failed, unless nil.
func (s storage) mainBreak(sess *xorm.Session, repo *model.Repo, p *model.Pipeline) (*model.MainBreak, map[string]bool, error) {
	if repo.Branch == "" {
		return nil, nil, nil
	}
	var runs []*model.Pipeline
	if err := sess.Cols("id", "status", "created", "sender", "parent").
		Where(s.pipelineCond(repo.ID, &model.PipelineQuery{Branch: repo.Branch, Events: []model.WebhookEvent{model.EventPush}, Statuses: ranStatuses})).
		Desc("id").Limit(model.MainBreakRuns).Find(&runs); err != nil {
		return nil, nil, err
	}
	red := model.RedRuns(runs)
	if len(red) < 2 { //nolint:mnd // one may be a flake
		return nil, nil, nil
	}
	ids := make([]int64, 0, len(red)+1)
	for _, r := range red {
		ids = append(ids, r.ID)
	}
	if p != nil {
		ids = append(ids, p.ID)
	}
	var steps []*model.FailedStep
	if err := sess.Table("steps").Select("steps.pipeline_id, workflows.name AS workflow, workflows.environ, steps.name AS step").
		Join("INNER", "workflows", "workflows.pipeline_id = steps.pipeline_id AND workflows.pid = steps.ppid").
		Where(builder.In("steps.pipeline_id", ids).And(builder.In("steps.state", failedStatuses)).And(builder.Expr("COALESCE(steps.failure, '') <> ?", model.FailureIgnore))).
		Find(&steps); err != nil {
		return nil, nil, err
	}
	failed := model.FailedByPipeline(steps)
	b := model.NewMainBreak(runs, failed)
	if p == nil {
		return b, nil, nil
	}
	return b, failed[p.ID], nil
}

var (
	failedStatuses = []model.StatusValue{model.StatusFailure, model.StatusTimeout, model.StatusError}
	// Those of the pipelines that ended green or red.
	ranStatuses = append([]model.StatusValue{model.StatusSuccess}, failedStatuses...)
)
