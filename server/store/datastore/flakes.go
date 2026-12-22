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
	"context"
	"maps"
	"slices"

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// flakesBatch are the ids or rows of one statement.
const flakesBatch = 500

// FlakesAdd keeps a run of a workflow that ended, and judges anew the runs on
// its code: what they say, and the sums of their days, are counted from the
// rows, not added up. False, and nothing written, if it is kept already or its
// repo is gone.
func (s storage) FlakesAdd(ctx context.Context, run *model.FlakeRun) (bool, error) {
	added := false
	err := retryWriteCtx(ctx, func() error {
		added = false
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		w := run.Workflow
		// locks the row of the repo until the commit: its runs are kept one at
		// a time, each judged with those before
		if _, err := sess.Exec("UPDATE repos SET active = active WHERE id = ?", w.RepoID); err != nil {
			return lockErr(err)
		}
		if exist, err := sess.Table("repos").Where("id = ?", w.RepoID).Exist(); err != nil || !exist {
			return lockErr(err)
		}
		if kept, err := sess.ID(w.WorkflowID).Exist(new(model.FlakeWorkflow)); err != nil || kept {
			return lockErr(err)
		}
		if err := addFlakeRun(sess, run); err != nil {
			return lockErr(err)
		}
		if err := lockErr(sess.Commit()); err != nil {
			return err
		}
		added = true
		return nil
	})
	return added, err
}

// flakeDayKey is a day of a step.
type flakeDayKey struct {
	day    int64
	manual bool
}

func addFlakeRun(sess *xorm.Session, run *model.FlakeRun) error {
	w := run.Workflow
	if err := addFlakeSeries(sess, w.RepoID, run.Steps); err != nil {
		return err
	}
	if _, err := sess.Insert(w); err != nil {
		return err
	}
	var failures []*model.FlakeFailure
	changed := make(map[flakeDayKey]map[int64]bool)
	mark := func(day int64, manual bool, series int64) {
		key := flakeDayKey{day, manual}
		if changed[key] == nil {
			changed[key] = make(map[int64]bool)
		}
		changed[key][series] = true
	}
	for _, step := range run.Steps {
		mark(w.Day, w.Manual, step.SeriesID)
		if !step.Failed {
			continue
		}
		failures = append(failures, &model.FlakeFailure{
			StepID: step.StepID, RepoID: w.RepoID, Outcome: model.FlakeOutcomeUnknown,
			Day: w.Day, Manual: w.Manual, SeriesID: step.SeriesID, WorkflowID: w.WorkflowID, PipelineID: w.PipelineID, Number: w.Number,
			Event: w.Event, PullRequest: w.PullRequest, Branch: w.Branch, Commit: w.Commit, Finished: step.Finished,
		})
	}
	for batch := range slices.Chunk(run.Steps, flakesBatch) {
		if _, err := sess.Insert(batch); err != nil {
			return err
		}
	}
	for batch := range slices.Chunk(failures, flakesBatch) {
		if _, err := sess.Insert(batch); err != nil {
			return err
		}
	}
	if w.Known {
		// of a restart stopped before a step ended too, which took its time
		judged, err := judgeFlakes(sess, w)
		if err != nil {
			return err
		}
		for _, f := range judged {
			mark(f.Day, f.Manual, f.SeriesID)
		}
		if w.Verdicts > 0 {
			if err := sumFlakeCode(sess, w); err != nil {
				return err
			}
		}
	}
	// in one order, for the rows to be locked in it
	for _, key := range slices.SortedFunc(maps.Keys(changed), func(a, b flakeDayKey) int { return cmp.Compare(a.day, b.day) }) {
		series := slices.Sorted(maps.Keys(changed[key]))
		for ids := range slices.Chunk(series, flakesBatch) {
			if err := sumFlakeDays(sess, w.RepoID, key, ids); err != nil {
				return err
			}
		}
	}
	if w.Verdicts == 0 {
		return nil
	}
	return sumFlakeRepoDay(sess, w)
}

// addFlakeSeries sets the SeriesID of the steps, making those that are new.
func addFlakeSeries(sess *xorm.Session, repoID int64, steps []*model.FlakeStep) error {
	hashes := make([]string, 0, len(steps))
	for _, step := range steps {
		hashes = append(hashes, step.Series.KeyHash)
	}
	ids := make(map[string]int64, len(steps))
	for batch := range slices.Chunk(hashes, flakesBatch) {
		var found []*model.FlakeSeries
		if err := sess.Where("repo_id = ?", repoID).In("key_hash", batch).Cols("id", "key_hash").Find(&found); err != nil {
			return err
		}
		for _, series := range found {
			ids[series.KeyHash] = series.ID
		}
	}
	for _, step := range steps {
		id, ok := ids[step.Series.KeyHash]
		if !ok {
			series := *step.Series // tried again, it is made again
			series.ID, series.RepoID = 0, repoID
			if _, err := sess.Insert(&series); err != nil {
				return err
			}
			id = series.ID
			ids[series.KeyHash] = id
		}
		step.SeriesID = id
	}
	return nil
}

// judgeFlakes judges the runs of the workflow on the code of w, and gives the
// failures whose outcome it changed.
func judgeFlakes(sess *xorm.Session, w *model.FlakeWorkflow) ([]*model.FlakeFailure, error) {
	var workflows []*model.FlakeWorkflow
	if err := sess.Where("repo_id = ? AND code = ? AND key_hash = ?", w.RepoID, w.Code, w.KeyHash).
		Cols("workflow_id", "pipeline_id", "number", "parent", "started", "finished").Find(&workflows); err != nil {
		return nil, err
	}
	byID := make(map[int64]*model.FlakeWorkflow, len(workflows))
	ids := make([]int64, 0, len(workflows))
	for _, workflow := range workflows {
		byID[workflow.WorkflowID], ids = workflow, append(ids, workflow.WorkflowID)
	}
	results := make(map[int64][]model.JudgedResult[int64], len(workflows))
	finished := make(map[int64]int64)
	var failures []*model.FlakeFailure
	for batch := range slices.Chunk(ids, flakesBatch) {
		if err := sess.In("workflow_id", batch).Find(&failures); err != nil {
			return nil, err
		}
	}
	if len(failures) == 0 {
		return nil, nil
	}
	failing := make(map[int64]bool)
	for _, f := range failures {
		failing[f.SeriesID] = true
	}
	seriesIDs := slices.Sorted(maps.Keys(failing))
	// of the steps that never failed on it there is nothing to tell
	for batch := range slices.Chunk(ids, flakesBatch) {
		var steps []*model.FlakeStep
		if err := sess.In("workflow_id", batch).In("series_id", seriesIDs).Cols("step_id", "series_id", "workflow_id", "failed", "finished").Find(&steps); err != nil {
			return nil, err
		}
		for _, step := range steps {
			results[step.WorkflowID] = append(results[step.WorkflowID], model.JudgedResult[int64]{Of: step.SeriesID, ID: step.StepID, Failed: step.Failed})
			finished[step.StepID] = step.Finished
		}
	}
	runs := make([]model.JudgedRun[int64], 0, len(workflows))
	for _, workflow := range workflows {
		runs = append(runs, model.JudgedRun[int64]{
			ID: workflow.WorkflowID, Number: workflow.Number, Parent: workflow.Parent, Started: workflow.Started,
			TookS: workflow.Finished - workflow.Started, Results: results[workflow.WorkflowID],
		})
	}
	judged := model.JudgeFlakes(runs)
	var changed []*model.FlakeFailure
	for _, f := range failures {
		j := judged[f.StepID]
		if j == nil {
			continue
		}
		verdict := model.FlakeVerdict{Outcome: j.Outcome, Run: j.Run, LostS: j.LostS}
		if in := byID[j.PassedRun]; in != nil {
			verdict.PassedStepID, verdict.PassedFinished = j.Passed, finished[j.Passed]
			verdict.PassedPipelineID, verdict.PassedNumber = in.PipelineID, in.Number
		}
		if verdict == f.FlakeVerdict {
			continue
		}
		if verdict.Outcome != f.Outcome {
			changed = append(changed, f)
		}
		f.FlakeVerdict = verdict
		if _, err := sess.ID(f.StepID).
			Cols("outcome", "run", "passed_step_id", "passed_pipeline_id", "passed_number", "passed_finished", "lost_s").Update(f); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// sumFlakeDays counts the rows of the day of the steps.
func sumFlakeDays(sess *xorm.Session, repoID int64, key flakeDayKey, seriesIDs []int64) error {
	of := builder.Eq{"series_id": seriesIDs, "day": key.day, "manual": key.manual}
	rows := make(map[int64]*model.FlakeDay, len(seriesIDs))
	for _, id := range seriesIDs {
		rows[id] = &model.FlakeDay{SeriesID: id, Day: key.day, Manual: key.manual, RepoID: repoID}
	}
	var runs []struct {
		SeriesID int64 `xorm:"'series_id'"`
		Known    bool  `xorm:"'known'"`
		Count    int64 `xorm:"'runs'"`
	}
	if err := sess.Table("flake_steps").Select("series_id, known, COUNT(*) AS runs").Where(of).
		GroupBy("series_id, known").Find(&runs); err != nil {
		return err
	}
	for _, r := range runs {
		if r.Known {
			rows[r.SeriesID].Runs = r.Count
		} else {
			rows[r.SeriesID].UnknownRuns = r.Count
		}
	}
	var failures []struct {
		SeriesID int64              `xorm:"'series_id'"`
		Outcome  model.FlakeOutcome `xorm:"'outcome'"`
		Count    int64              `xorm:"'runs'"`
	}
	if err := sess.Table("flake_failures").Select("series_id, outcome, COUNT(*) AS runs").Where(of).
		GroupBy("series_id, outcome").Find(&failures); err != nil {
		return err
	}
	for _, f := range failures {
		row := rows[f.SeriesID]
		switch f.Outcome {
		case model.FlakeOutcomeFlake:
			row.Flakes = f.Count
		case model.FlakeOutcomeReal:
			row.Real = f.Count
		case model.FlakeOutcomeUnknown:
			row.UnknownFailures = f.Count
		}
	}
	// replaced whole: an upsert is written otherwise by each store
	if _, err := sess.Where(of).Delete(new(model.FlakeDay)); err != nil {
		return err
	}
	days := make([]*model.FlakeDay, 0, len(rows))
	for _, id := range seriesIDs {
		days = append(days, rows[id])
	}
	_, err := sess.Insert(days)
	return err
}

// sumFlakeRepoDay counts the workflows of the day of w: all, and those of its
// name.
func sumFlakeRepoDay(sess *xorm.Session, w *model.FlakeWorkflow) error {
	for _, name := range []string{"", w.NameHash} {
		row := &model.FlakeRepoDay{}
		of := builder.Eq{"repo_id": w.RepoID, "day": w.Day, "manual": w.Manual}
		cond := builder.And(of, builder.Gt{"verdicts": 0})
		if name != "" {
			cond = cond.And(builder.Eq{"name_hash": name})
		}
		if _, err := sess.Table("flake_workflows").
			Select("COUNT(*) AS workflows, SUM(CASE WHEN known THEN 1 ELSE 0 END) AS workflows_known," +
				" COUNT(DISTINCT pipeline_id) AS pipelines, COUNT(DISTINCT CASE WHEN known THEN pipeline_id END) AS pipelines_known").
			Where(cond).Get(row); err != nil {
			return err
		}
		row.RepoID, row.NameHash, row.Day, row.Manual = w.RepoID, name, w.Day, w.Manual
		if _, err := sess.Where(of.And(builder.Eq{"name_hash": name})).Delete(new(model.FlakeRepoDay)); err != nil {
			return err
		}
		if _, err := sess.Insert(row); err != nil {
			return err
		}
	}
	return nil
}

// sumFlakeCode tells when the code of w was built, by any workflow and by
// those of its name, and whether one ran more than once on it.
func sumFlakeCode(sess *xorm.Session, w *model.FlakeWorkflow) error {
	var runs []struct {
		NameHash string `xorm:"'name_hash'"`
		LastDay  int64  `xorm:"'last_day'"`
		AutoDay  int64  `xorm:"'auto_day'"`
		Count    int64  `xorm:"'runs'"`
	}
	if err := sess.Table("flake_workflows").
		Select("name_hash, MAX(day) AS last_day, MAX(CASE WHEN manual THEN 0 ELSE day END) AS auto_day, COUNT(*) AS runs").
		Where("repo_id = ? AND code = ? AND verdicts > 0", w.RepoID, w.Code).GroupBy("name_hash, key_hash").Find(&runs); err != nil {
		return err
	}
	for _, name := range []string{"", w.NameHash} {
		row := &model.FlakeCode{RepoID: w.RepoID, NameHash: name, Code: w.Code}
		for _, r := range runs {
			if name == "" || name == r.NameHash {
				row.LastDay, row.AutoDay, row.Rerun = max(row.LastDay, r.LastDay), max(row.AutoDay, r.AutoDay), row.Rerun || r.Count > 1
			}
		}
		if _, err := sess.Where("repo_id = ? AND name_hash = ? AND code = ?", w.RepoID, name, w.Code).Delete(new(model.FlakeCode)); err != nil {
			return err
		}
		if _, err := sess.Insert(row); err != nil {
			return err
		}
	}
	return nil
}

// flakesLeft tells the pipelines with a workflow that ran and is not kept.
const flakesLeft = "EXISTS (SELECT 1 FROM workflows r WHERE r.pipeline_id = pipelines.id AND r.started > 0" +
	" AND NOT EXISTS (SELECT 1 FROM flake_workflows f WHERE f.workflow_id = r.id))"

// FlakesUnkept lists at most limit pipelines created since (unix seconds) with
// an id below beforeID, the newest first, that ended whole before endedBefore
// and of which a workflow is not kept: their ids and times created.
func (s storage) FlakesUnkept(ctx context.Context, since, beforeID, endedBefore int64, limit int) ([]*model.Pipeline, error) {
	return s.uncounted(ctx, since, beforeID, endedBefore, limit, flakesLeft)
}

// FlakesMissed lists as FlakesUnkept does those that ended whole from
// endedFrom, up to but not at endedBefore, the last to end first.
func (s storage) FlakesMissed(ctx context.Context, endedFrom, endedBefore int64, limit int) ([]*model.Pipeline, error) {
	return s.missed(ctx, endedFrom, endedBefore, limit, flakesLeft)
}

// FlakesLeft counts the pipelines created since (unix seconds) that ended
// whole before endedBefore and of which a workflow is not kept, by repo and
// day, for FlakesUncounted: it gives how many of them ended before givenUp.
func (s storage) FlakesLeft(ctx context.Context, since, endedBefore, givenUp int64) (int64, error) {
	left, gone, err := s.leftByDay(ctx, since, endedBefore, givenUp, flakesLeft)
	if err != nil {
		return 0, err
	}
	return gone, retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if _, err := sess.Where("day >= 0").Delete(new(model.FlakeLeft)); err != nil {
			return lockErr(err)
		}
		for batch := range slices.Chunk(left, flakesBatch) {
			if _, err := sess.Insert(batch); err != nil {
				return lockErr(err)
			}
		}
		return lockErr(sess.Commit())
	})
}

// FlakesUncounted are the pipelines of the repos of the days from, up to but
// not to, that FlakesLeft counted last.
func (s storage) FlakesUncounted(repoIDs []int64, from, to int64) (int64, error) {
	if len(repoIDs) == 0 {
		return 0, nil
	}
	return s.engine.In("repo_id", repoIDs).And("day >= ? AND day < ?", from, to).SumInt(new(model.FlakeLeft), "pipelines")
}

// FlakeStepGet is the run of a step of a pipeline, if it failed or passed.
func (s storage) FlakeStepGet(stepID int64) (*model.FlakeStep, error) {
	step := new(model.FlakeStep)
	return step, wrapGet(s.engine.ID(stepID).Get(step))
}

// FlakeSeriesFind is the step of the repo with the hash of its names.
func (s storage) FlakeSeriesFind(repoID int64, keyHash string) (*model.FlakeSeries, error) {
	series := new(model.FlakeSeries)
	return series, wrapGet(s.engine.Where("repo_id = ? AND key_hash = ?", repoID, keyHash).Get(series))
}

// flakesOf are the rows of the days from, up to but not to; with those by hand
// or without.
func (s storage) flakesOf(key string, ids []int64, from, to int64, manual bool) *xorm.Session {
	sess := s.engine.In(key, ids).And("day >= ? AND day < ?", from, to)
	if !manual {
		sess = sess.And("manual = ?", false)
	}
	return sess
}

// Flakes are the flakes of the repos of the days from, up to but not to, by
// hand too or not: only what sums them.
func (s storage) Flakes(repoIDs []int64, from, to int64, manual bool) ([]*model.FlakeFailure, error) {
	rows := make([]*model.FlakeFailure, 0)
	if len(repoIDs) == 0 {
		return rows, nil
	}
	return rows, s.flakesOf("repo_id", repoIDs, from, to, manual).And("outcome = ?", model.FlakeOutcomeFlake).
		Cols("step_id", "repo_id", "day", "series_id", "workflow_id", "pipeline_id", "pull_request", "lost_s", "finished").Find(&rows)
}

// FlakesOther count the other failures of the steps of the repos.
func (s storage) FlakesOther(repoIDs []int64, from, to int64, manual bool) ([]*model.FlakeOther, error) {
	rows := make([]*model.FlakeOther, 0)
	if len(repoIDs) == 0 {
		return rows, nil
	}
	return rows, s.flakesOf("repo_id", repoIDs, from, to, manual).Table("flake_failures").
		In("outcome", model.FlakeOutcomeReal, model.FlakeOutcomeUnknown).
		Select("series_id, outcome, COUNT(*) AS failures").GroupBy("series_id, outcome").Find(&rows)
}

// FlakeSeriesOf are the steps with the ids, by id.
func (s storage) FlakeSeriesOf(ids ...int64) (map[int64]*model.FlakeSeries, error) {
	series := make(map[int64]*model.FlakeSeries, len(ids))
	for batch := range slices.Chunk(ids, flakesBatch) {
		if err := s.engine.In("id", batch).Omit("key_hash").Find(&series); err != nil {
			return nil, err
		}
	}
	return series, nil
}

// FlakeDays are the days of the steps.
func (s storage) FlakeDays(seriesIDs []int64, from, to int64, manual bool) ([]*model.FlakeDay, error) {
	days := make([]*model.FlakeDay, 0)
	for batch := range slices.Chunk(seriesIDs, flakesBatch) {
		if err := s.flakesOf("series_id", batch, from, to, manual).Find(&days); err != nil {
			return nil, err
		}
	}
	return days, nil
}

// FlakeRepoDays are the days of the repos, of the workflow named or, "", of
// all.
func (s storage) FlakeRepoDays(repoIDs []int64, workflow string, from, to int64, manual bool) ([]*model.FlakeRepoDay, error) {
	days := make([]*model.FlakeRepoDay, 0)
	if len(repoIDs) == 0 {
		return days, nil
	}
	return days, s.flakesOf("repo_id", repoIDs, from, to, manual).And("name_hash = ?", flakeNameHash(workflow)).Find(&days)
}

func flakeNameHash(workflow string) string {
	if workflow == "" {
		return ""
	}
	return model.FlakeNameHash(workflow)
}

// FlakeCodes counts the codes built in the repos since the day, by the
// workflow named or any, and those of them a workflow ran more than once on.
func (s storage) FlakeCodes(repoIDs []int64, workflow string, from int64, manual bool) (built, rerun int64, err error) {
	if len(repoIDs) == 0 {
		return 0, 0, nil
	}
	last := "auto_day"
	if manual {
		last = "last_day"
	}
	var counts struct {
		Built int64 `xorm:"'built'"`
		Rerun int64 `xorm:"'reruns'"`
	}
	_, err = s.engine.Table("flake_codes").In("repo_id", repoIDs).
		And("name_hash = ? AND "+last+" >= ?", flakeNameHash(workflow), from).
		Select("COUNT(*) AS built, COALESCE(SUM(CASE WHEN rerun THEN 1 ELSE 0 END), 0) AS reruns").Get(&counts)
	return counts.Built, counts.Rerun, err
}

// FlakeFailures are the failures the query asks for, the last first.
func (s storage) FlakeFailures(q model.FlakeFailuresQuery) ([]*model.FlakeFailure, error) {
	rows := make([]*model.FlakeFailure, 0)
	sess := s.flakesOf("series_id", []int64{q.SeriesID}, q.From, q.To, q.Manual)
	if q.Outcome != "" {
		sess = sess.And("outcome = ?", q.Outcome)
	}
	if q.BeforeStepID != 0 {
		sess = sess.And("(finished < ? OR (finished = ? AND step_id < ?))", q.BeforeFinished, q.BeforeFinished, q.BeforeStepID)
	}
	if q.Limit > 0 {
		sess = sess.Limit(q.Limit)
	}
	return rows, sess.Desc("finished", "step_id").Find(&rows)
}

// FlakeFailuresOf are the failures of the steps with the ids, the last first.
func (s storage) FlakeFailuresOf(stepIDs ...int64) ([]*model.FlakeFailure, error) {
	rows := make([]*model.FlakeFailure, 0, len(stepIDs))
	if len(stepIDs) == 0 {
		return rows, nil
	}
	return rows, s.engine.In("step_id", stepIDs).Desc("finished", "step_id").Find(&rows)
}

// FlakeRunsOf counts the runs, of the step of each failure given, on its code
// and under its conditions, by step id: none of one whose code is not known.
func (s storage) FlakeRunsOf(failures []*model.FlakeFailure) (map[int64]int, error) {
	workflowIDs, seriesIDs := make(map[int64]bool), make(map[int64]bool)
	for _, f := range failures {
		if f.Outcome != model.FlakeOutcomeUnknown {
			workflowIDs[f.WorkflowID], seriesIDs[f.SeriesID] = true, true
		}
	}
	counts := make(map[int64]int, len(failures))
	if len(workflowIDs) == 0 {
		return counts, nil
	}
	type code struct {
		repoID    int64
		code, key string
	}
	codes := make(map[int64]code, len(workflowIDs))
	conds := make(map[code]bool, len(workflowIDs))
	of := builder.NewCond()
	for batch := range slices.Chunk(slices.Sorted(maps.Keys(workflowIDs)), flakesBatch) {
		var workflows []*model.FlakeWorkflow
		if err := s.engine.In("workflow_id", batch).Cols("workflow_id", "repo_id", "code", "key_hash").Find(&workflows); err != nil {
			return nil, err
		}
		for _, w := range workflows {
			c := code{w.RepoID, w.Code, w.KeyHash}
			codes[w.WorkflowID] = c
			if !conds[c] {
				conds[c] = true
				of = of.Or(builder.Eq{"w.repo_id": c.repoID, "w.code": c.code, "w.key_hash": c.key})
			}
		}
	}
	if len(conds) == 0 {
		return counts, nil
	}
	var rows []struct {
		RepoID   int64  `xorm:"'repo_id'"`
		Code     string `xorm:"'code'"`
		KeyHash  string `xorm:"'key_hash'"`
		SeriesID int64  `xorm:"'series_id'"`
		Runs     int    `xorm:"'runs'"`
	}
	if err := s.engine.Table("flake_workflows").Alias("w").Join("INNER", []string{"flake_steps", "s"}, "s.workflow_id = w.workflow_id").
		Select("w.repo_id, w.code, w.key_hash, s.series_id, COUNT(*) AS runs").
		Where(of.And(builder.In("s.series_id", slices.Sorted(maps.Keys(seriesIDs))))).
		GroupBy("w.repo_id, w.code, w.key_hash, s.series_id").Find(&rows); err != nil {
		return nil, err
	}
	type run struct {
		code
		series int64
	}
	runs := make(map[run]int, len(rows))
	for _, r := range rows {
		runs[run{code{r.RepoID, r.Code, r.KeyHash}, r.SeriesID}] = r.Runs
	}
	for _, f := range failures {
		if n := runs[run{codes[f.WorkflowID], f.SeriesID}]; n > 0 && f.Outcome != model.FlakeOutcomeUnknown {
			counts[f.StepID] = n
		}
	}
	return counts, nil
}

// FlakeStepsLast are the last runs of the step, at most limit, the last first.
func (s storage) FlakeStepsLast(seriesID int64, manual bool, limit int) ([]*model.FlakeStepRun, error) {
	rows := make([]*model.FlakeStepRun, 0, limit)
	cond := builder.NewCond().And(builder.Eq{"s.series_id": seriesID})
	if !manual {
		cond = cond.And(builder.Eq{"s.manual": false})
	}
	return rows, s.engine.Table("flake_steps").Alias("s").
		Join("INNER", []string{"flake_workflows", "w"}, "w.workflow_id = s.workflow_id").
		Join("LEFT", []string{"flake_failures", "f"}, "f.step_id = s.step_id").
		Select("s.step_id, s.finished, s.duration_s, s.known, w.pipeline_id, w.number, COALESCE(f.outcome, '') AS outcome").
		Where(cond).Desc("s.finished", "s.step_id").Limit(limit).Find(&rows)
}

// PipelinesKept tells which of the pipelines with the ids are not deleted.
func (s storage) PipelinesKept(ids ...int64) (map[int64]bool, error) {
	kept := make(map[int64]bool, len(ids))
	for batch := range slices.Chunk(ids, flakesBatch) {
		var found []int64
		if err := s.engine.Table("pipelines").In("id", batch).Cols("id").Find(&found); err != nil {
			return nil, err
		}
		for _, id := range found {
			kept[id] = true
		}
	}
	return kept, nil
}
