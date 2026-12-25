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
	"slices"
	"strings"
	"unicode/utf8"

	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// testResultsBatch are the results inserted by one statement.
const testResultsBatch = 200

// StepTestsSave keeps the tests read of a step, replacing those it had:
// none of them, tests nil, when it ran none. Nothing is kept of a step that
// is gone, and nothing changed of one whose log was deleted.
func (s storage) StepTestsSave(ctx context.Context, stepID int64, attempt int, tests []*model.StepTests, results []*model.TestResult) (saved bool, _ error) {
	err := retryWriteCtx(ctx, func() error {
		saved = false
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		// the row of the step is locked until the commit, before the rows
		// replaced are deleted: the deletion of its pipeline, which deletes the
		// step first, waits, then deletes these rows too, and so does the end
		// of its attempt
		if _, err := sess.Exec("UPDATE steps SET attempt = attempt WHERE id = ?", stepID); err != nil {
			return lockErr(err)
		}
		step := new(model.Step)
		exist, err := sess.ID(stepID).Cols("id", "name", "pipeline_id", "ppid", "attempt", "log_deleted").Get(step)
		if err != nil {
			return lockErr(err)
		}
		if exist && step.Attempt != attempt {
			return nil
		}
		if exist && step.LogDeleted {
			// read while the log was deleted: it may be of a part of it
			saved = true
			return nil
		}
		if err := stepTestsDelete(sess, "step_id", stepID); err != nil {
			return lockErr(err)
		}
		if len(tests) > 0 {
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
		saved = true
		return lockErr(sess.Commit())
	})
	return saved && err == nil, err
}

// StepTestsOfStep gives the tests read of the step, of each framework,
// without their durations.
func (s storage) StepTestsOfStep(stepID int64) ([]*model.StepTests, error) {
	rows := []*model.StepTests{}
	err := s.engine.Omit("durations", "passed_names").Where("step_id = ?", stepID).Asc("framework").Find(&rows)
	return rows, err
}

// StepTestsOfPipeline gives the tests read of the steps of the pipeline,
// without their durations.
func (s storage) StepTestsOfPipeline(pipelineID int64) ([]*model.StepTests, error) {
	rows := []*model.StepTests{}
	err := s.engine.Omit("durations", "passed_names").Where("pipeline_id = ?", pipelineID).Asc("step_id", "framework").Find(&rows)
	return rows, err
}

// TestResultsFind gives at most limit results of the steps, of the
// statuses if any is given, in the order of the steps and of their log;
// those that repeat others only if asked for.
func (s storage) TestResultsFind(stepIDs []int64, statuses []model.TestStatus, repeats bool, limit int) ([]*model.TestResult, error) {
	var rows []*model.TestResult
	if len(stepIDs) == 0 {
		return rows, nil
	}
	q := s.engine.In("step_id", stepIDs)
	if len(statuses) > 0 {
		q = q.In("status", statuses)
	}
	if !repeats {
		q = q.And("repeats = ?", false)
	}
	err := q.Asc("step_id", "id").Limit(limit).Find(&rows)
	return rows, err
}

// TestHistory gives the runs of a test in the steps of the repo of the
// same names, of the framework, up to the step, the newest first: at most
// limit. It reads the step_tests_history index to the limit.
func (s storage) TestHistory(key model.TestHistoryKey, limit int) ([]*model.TestRun, error) {
	var steps []struct {
		StepID         int64 `xorm:"'step_id'"`
		PipelineID     int64 `xorm:"'pipeline_id'"`
		Number         int64 `xorm:"'number'"`
		Created        int64 `xorm:"'created'"`
		PassedUnlisted bool  `xorm:"'passed_unlisted'"`
	}
	err := s.engine.Table("step_tests").Alias("t").
		Select("t.step_id, t.pipeline_id, p.number, t.created, t.passed_unlisted").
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
		if st.PassedUnlisted {
			run.Status = model.TestUnknown
		}
		runs = append(runs, run)
		byStep[st.StepID] = run
	}
	told, err := s.testHistoryResults(key, ids, byStep)
	if err != nil {
		return nil, err
	}

	// the steps with no result of it: did it pass there?
	rest := slices.DeleteFunc(ids, func(id int64) bool { return told[id] })
	passed, err := s.testPassedIn(key, rest)
	if err != nil {
		return nil, err
	}
	for id, ok := range passed {
		byStep[id].Status = model.TestUnknown
		if ok {
			byStep[id].Status = model.TestPassed
		}
	}
	return runs, nil
}

// testHistoryResults sets the runs, by step, that have a result of the test,
// or of its subtests, and tells those steps. A name is compared as it is: the
// database may take two that differ in case for one.
func (s storage) testHistoryResults(key model.TestHistoryKey, ids []int64, runs map[int64]*model.TestRun) (map[int64]bool, error) {
	told := make(map[int64]bool)
	names := []string{key.Name}
	if key.Package != "" {
		names = append(names, key.Package)
	}
	// by the test_result_name index: the test's results in the repo, of these steps
	var results []*model.TestResult
	if err := s.engine.Where("repo_id = ? AND framework = ?", key.RepoID, key.Framework).
		In("name", names).In("step_id", ids).Find(&results); err != nil {
		return nil, err
	}
	for _, r := range results {
		run := runs[r.StepID]
		switch {
		case run == nil:
		case r.Name == key.Name:
			run.Status, run.Runs, run.Line = r.Status, r.Runs, r.Line
			told[r.StepID] = true
		case r.Name == key.Package && r.Status == model.TestFailed && !told[r.StepID]:
			run.Status = model.TestUnknown
		}
	}
	if key.Subtests == "" {
		return told, nil
	}

	// a test is a result itself only if no subtest failed: of each step, the
	// first that did; the name as it is, after LIKE found it by the index
	exact := "SUBSTR(name, 1, ?) = ?"
	if s.engine.Dialect().URI().DBType == schemas.MYSQL {
		exact = "CAST(SUBSTR(name, 1, ?) AS BINARY) = ?"
	}
	var below []struct {
		StepID int64            `xorm:"'step_id'"`
		Status model.TestStatus `xorm:"'status'"`
		Line   int              `xorm:"'line'"`
		Runs   int              `xorm:"'runs'"`
	}
	pattern := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(key.Subtests) + "%"
	if err := s.engine.Table("test_results").Select("step_id, status, MIN(line) AS line, MAX(runs) AS runs").
		Where("repo_id = ? AND framework = ? AND name LIKE ? ESCAPE '!'", key.RepoID, key.Framework, pattern).
		And(exact, utf8.RuneCountInString(key.Subtests), key.Subtests).
		In("status", model.TestFailed, model.TestFlaky).In("step_id", ids).
		GroupBy("step_id, status").Find(&below); err != nil {
		return nil, err
	}
	for _, r := range below {
		run := runs[r.StepID]
		if run != nil && (!told[r.StepID] || (run.Status != model.TestFailed && r.Status == model.TestFailed)) {
			run.Status, run.Runs, run.Line = r.Status, r.Runs, r.Line
			told[r.StepID] = true
		}
	}
	return told, nil
}

// testPassedIn tells, of the steps that keep the names that passed, whether
// they have the test. They are searched where they are, 8 bytes a test.
func (s storage) testPassedIn(key model.TestHistoryKey, ids []int64) (map[int64]bool, error) {
	passed := make(map[int64]bool)
	if len(ids) == 0 {
		return passed, nil
	}
	find := "INSTR(passed_names, ?)"
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL:
		find = "LOCATE(?, passed_names)"
	case schemas.POSTGRES:
		find = "POSITION(? IN passed_names)"
	}
	args := []any{model.TestNameHash(key.Name), key.Framework}
	for _, id := range ids {
		args = append(args, id)
	}
	var rows []struct {
		StepID int64 `xorm:"'step_id'"`
		Found  int   `xorm:"'found'"`
	}
	if err := s.engine.SQL("SELECT step_id, CASE WHEN "+find+" > 0 THEN 1 ELSE 0 END AS found FROM step_tests "+
		"WHERE framework = ? AND passed_names IS NOT NULL AND step_id IN (?"+strings.Repeat(",?", len(ids)-1)+")", args...).
		Find(&rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		passed[r.StepID] = r.Found > 0
	}
	return passed, nil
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
