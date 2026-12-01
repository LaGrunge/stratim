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
	"context"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// StepCauseSave keeps the cause of a failed step, replacing the one it had,
// until ctx is done. On MariaDB and SQLite the INSERT ... SELECT keeps no
// row for a step deleted already. On Postgres a deletion of the step at the
// same time may leave its row behind, which is harmless: a view shows the
// causes of the steps it reads, by their ids, and the step is gone.
func (s storage) StepCauseSave(ctx context.Context, cause *model.StepCause) error {
	return retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}

		exist, err := sess.ID(cause.StepID).Exist(new(model.StepCause))
		if err != nil {
			return lockErr(err)
		}
		if exist {
			err = wrapUpdate(sess.ID(cause.StepID).AllCols().Update(cause))
		} else {
			_, err = sess.Exec(`INSERT INTO step_causes (step_id, pipeline_id, kind, title, line, confidence, created)
SELECT ?, ?, ?, ?, ?, ?, ? FROM steps WHERE id = ?`,
				cause.StepID, cause.PipelineID, cause.Kind, cause.Title, cause.Line, cause.Confidence, cause.Created, cause.StepID)
			err = wrapInsert(0, err)
		}
		if err != nil {
			return err
		}

		return lockErr(sess.Commit())
	})
}

// StepCausesFind gives the causes of the failed steps of the pipelines, by
// step id, in one query.
func (s storage) StepCausesFind(pipelineIDs ...int64) (map[int64]*model.StepCause, error) {
	causes := make(map[int64]*model.StepCause)
	if len(pipelineIDs) == 0 {
		return causes, nil
	}
	var found []*model.StepCause
	if err := s.engine.In("pipeline_id", pipelineIDs).Find(&found); err != nil {
		return nil, err
	}
	for _, c := range found {
		causes[c.StepID] = c
	}
	return causes, nil
}

// stepCausesDelete forgets the causes of the steps of the pipeline.
func stepCausesDelete(sess *xorm.Session, pipelineID int64) error {
	_, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.StepCause))
	return err
}
