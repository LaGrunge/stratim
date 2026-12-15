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
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// testResultsBatch are the results inserted by one statement.
const testResultsBatch = 200

// StepTestsSave keeps the tests read of a step, replacing those it had:
// none of them, tests nil, when it ran none. Nothing is kept of a step that
// is gone.
func (s storage) StepTestsSave(ctx context.Context, stepID int64, tests []*model.StepTests, results []*model.TestResult) error {
	return retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		if err := stepTestsDelete(sess, "step_id", stepID); err != nil {
			return lockErr(err)
		}
		if len(tests) > 0 {
			// the step read, still there, its row locked until the commit:
			// the deletion of its pipeline, which deletes the step first,
			// waits, then deletes these rows too
			q := sess.ID(stepID).Cols("id")
			switch s.engine.Dialect().URI().DBType {
			case schemas.MYSQL, schemas.POSTGRES:
				q = q.ForUpdate()
			default: // sqlite: one write at a time
			}
			exist, err := q.Get(new(model.Step))
			if err != nil {
				return lockErr(err)
			}
			if exist {
				for _, t := range tests {
					t.StepID = stepID
				}
				if _, err := sess.Insert(tests); err != nil {
					return lockErr(wrapInsert(0, err))
				}
				for from := 0; from < len(results); from += testResultsBatch {
					batch := results[from:min(from+testResultsBatch, len(results))]
					for _, r := range batch {
						r.ID = 0
						r.StepID = stepID
					}
					if _, err := sess.Insert(batch); err != nil {
						return lockErr(wrapInsert(0, err))
					}
				}
			}
		}
		return lockErr(sess.Commit())
	})
}

// StepTestsOfStep gives the tests read of the step, of each framework,
// without their durations.
func (s storage) StepTestsOfStep(stepID int64) ([]*model.StepTests, error) {
	rows := []*model.StepTests{}
	err := s.engine.Omit("durations").Where("step_id = ?", stepID).Asc("framework").Find(&rows)
	return rows, err
}

// StepTestsOfPipeline gives the tests read of the steps of the pipeline,
// without their durations.
func (s storage) StepTestsOfPipeline(pipelineID int64) ([]*model.StepTests, error) {
	rows := []*model.StepTests{}
	err := s.engine.Omit("durations").Where("pipeline_id = ?", pipelineID).Asc("step_id", "framework").Find(&rows)
	return rows, err
}

// TestResultsFind gives at most limit results of the steps, of the
// statuses if any is given, in the order of the steps and of their log.
func (s storage) TestResultsFind(stepIDs []int64, statuses []model.TestStatus, limit int) ([]*model.TestResult, error) {
	var rows []*model.TestResult
	if len(stepIDs) == 0 {
		return rows, nil
	}
	q := s.engine.In("step_id", stepIDs)
	if len(statuses) > 0 {
		q = q.In("status", statuses)
	}
	err := q.Asc("step_id", "id").Limit(limit).Find(&rows)
	return rows, err
}

// stepTestsDelete deletes the tests of the steps whose column, step_id or
// pipeline_id, is id, of both tables.
func stepTestsDelete(sess *xorm.Session, column string, id int64) error {
	if _, err := sess.Where(column+" = ?", id).Delete(new(model.TestResult)); err != nil {
		return err
	}
	_, err := sess.Where(column+" = ?", id).Delete(new(model.StepTests))
	return err
}
