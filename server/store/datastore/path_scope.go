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
	"cmp"
	"slices"

	"xorm.io/builder"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (s storage) PipelinePathScopeUpdate(p *model.Pipeline) error {
	return retryWrite(func() error {
		return wrapUpdate(s.engine.ID(p.ID).Cols("path_scope").Update(p))
	})
}

func (s storage) PushesBefore(repo *model.Repo, p *model.Pipeline, limit int) ([]*model.Pipeline, error) {
	// by the order each database has an index of. A restart of failed workflows has its
	// number before pushes that are stored before it: it is before one by both, or not
	cond := builder.And(builder.Lt{"id": p.ID}, builder.Lt{"number": p.Number})
	pushes, err := s.mainPushes(repo, limit, "number DESC", cond, "id", "number", "parent", "commit", "created", "status", "selected_workflow", "path_scope")
	slices.SortFunc(pushes, func(a, b *model.Pipeline) int { return cmp.Compare(b.Number, a.Number) })
	return pushes, err
}

func (s storage) PushesChanges(repoID int64, numbers ...int64) ([]*model.Pipeline, error) {
	if len(numbers) == 0 {
		return nil, nil
	}
	var pushes []*model.Pipeline
	return pushes, s.engine.Cols("id", "number", "message", "changed_files", "path_scope").
		Where(builder.Eq{"repo_id": repoID}.And(builder.In("number", numbers))).
		OrderBy("number").Find(&pushes)
}

func (s storage) UnrunPushCreate(push *model.UnrunPush) error {
	return retryWrite(func() error {
		push.ID = 0
		if _, err := s.engine.Insert(push); err != nil {
			return err
		}
		var kept []int64
		if err := s.engine.Table(push).Cols("id").Where("repo_id = ?", push.RepoID).
			Desc("id").Limit(1, model.MaxUnrunPushes-1).Find(&kept); err != nil || len(kept) == 0 {
			return err
		}
		_, err := s.engine.Where("repo_id = ?", push.RepoID).And("id < ?", kept[0]).Delete(new(model.UnrunPush))
		return err
	})
}

func (s storage) UnrunPushes(repo *model.Repo) ([]*model.UnrunPush, error) {
	var pushes []*model.UnrunPush
	err := s.engine.Omit("changed_files", "message").Where("repo_id = ?", repo.ID).Asc("id").Find(&pushes)
	// compared here: the collation of MariaDB finds Main for main
	return slices.DeleteFunc(pushes, func(p *model.UnrunPush) bool { return p.Branch != repo.Branch }), err
}

func (s storage) UnrunPushesByID(ids ...int64) ([]*model.UnrunPush, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var pushes []*model.UnrunPush
	return pushes, s.engine.In("id", ids).Asc("id").Find(&pushes)
}
