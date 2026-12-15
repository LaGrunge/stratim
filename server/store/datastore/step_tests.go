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
			q := sess.ID(stepID).Cols("id", "name", "pipeline_id", "ppid")
			switch s.engine.Dialect().URI().DBType {
			case schemas.MYSQL, schemas.POSTGRES:
				q = q.ForUpdate()
			default: // sqlite: one write at a time
			}
			step := new(model.Step)
			exist, err := q.Get(step)
			if err != nil {
				return lockErr(err)
			}
			if exist {
				// the names its history is found by: none of a step of no workflow
				var workflow string
				if _, err := sess.Table("workflows").Cols("name").
					Where("pipeline_id = ? AND pid = ?", step.PipelineID, step.PPID).Get(&workflow); err != nil {
					return lockErr(err)
				}
				for _, t := range tests {
					t.StepID = stepID
					t.StepName, t.Workflow = step.Name, workflow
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

// TestHistory gives the runs of a test in the steps of the repo of the
// same names, of the framework, up to the step, the newest first: at most
// limit. It reads the step_tests_history index to the limit.
func (s storage) TestHistory(key model.TestHistoryKey, limit int) ([]*model.TestRun, error) {
	var steps []struct {
		StepID     int64 `xorm:"'step_id'"`
		PipelineID int64 `xorm:"'pipeline_id'"`
		Number     int64 `xorm:"'number'"`
		Created    int64 `xorm:"'created'"`
	}
	err := s.engine.Table("step_tests").Alias("t").
		Select("t.step_id, t.pipeline_id, p.number, t.created").
		Join("INNER", []string{"pipelines", "p"}, "p.id = t.pipeline_id").
		Where("t.repo_id = ? AND t.framework = ? AND t.step_name = ? AND t.workflow = ? AND t.step_id <= ?",
			key.RepoID, key.Framework, key.StepName, key.Workflow, key.StepID).
		Desc("t.step_id").Limit(limit).Find(&steps)
	if err != nil {
		return nil, err
	}
	runs := make([]*model.TestRun, 0, len(steps))
	if len(steps) == 0 {
		return runs, nil
	}
	ids := make([]int64, len(steps))
	byStep := make(map[int64]*model.TestRun, len(steps))
	for i, st := range steps {
		ids[i] = st.StepID
		run := &model.TestRun{StepID: st.StepID, PipelineID: st.PipelineID, Number: st.Number, Status: model.TestPassed, Created: st.Created}
		runs = append(runs, run)
		byStep[st.StepID] = run
	}
	// by the test_result_name index: the test's results in the repo, of these steps
	var results []*model.TestResult
	if err := s.engine.Where("repo_id = ? AND name = ? AND framework = ?", key.RepoID, key.Name, key.Framework).
		In("step_id", ids).Find(&results); err != nil {
		return nil, err
	}
	for _, r := range results {
		if run := byStep[r.StepID]; run != nil {
			run.Status, run.Runs, run.Line = r.Status, r.Runs, r.Line
		}
	}
	return runs, nil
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
