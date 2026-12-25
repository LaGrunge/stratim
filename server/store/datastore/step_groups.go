// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package datastore

import (
	"context"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (s storage) StepGroupsSave(ctx context.Context, attempt int, groups *model.StepGroups) (saved bool, _ error) {
	err := s.logObjectsTx(ctx, groups.StepID, func(sess *xorm.Session, step *model.Step) error {
		saved = step == nil || step.Attempt == attempt
		if step == nil || !saved || step.LogDeleted {
			return nil
		}
		if err := stepGroupsDelete(sess, "step_id", groups.StepID); err != nil {
			return err
		}
		_, err := sess.Insert(groups)
		return err
	})
	return saved && err == nil, err
}

func (s storage) StepGroupsFind(ctx context.Context, stepID int64) (*model.StepGroups, error) {
	groups := new(model.StepGroups)
	exist, err := s.engine.Context(ctx).ID(stepID).Get(groups)
	if err != nil || !exist {
		return nil, err
	}
	return groups, nil
}

// stepGroupsDelete forgets the groups of the steps whose column, step_id or pipeline_id, is id.
func stepGroupsDelete(sess *xorm.Session, column string, id int64) error {
	_, err := sess.Where(column+" = ?", id).Delete(new(model.StepGroups))
	return err
}
