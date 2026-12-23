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

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (s storage) PipelinePathScopeUpdate(p *model.Pipeline) error {
	return retryWrite(func() error {
		return wrapUpdate(s.engine.ID(p.ID).Cols("path_scope").Update(p))
	})
}

func (s storage) PushesBefore(repo *model.Repo, id int64, limit int) ([]*model.Pipeline, error) {
	return s.mainPushes(repo, limit, builder.Lt{"id": id}, "id", "number", "status", "selected_workflow", "path_scope")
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
