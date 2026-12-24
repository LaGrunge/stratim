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
	"slices"
	"strconv"

	"xorm.io/builder"
	"xorm.io/xorm"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// unfinished are the states a workflow or pipeline can still end from.
var unfinished = []model.StatusValue{model.StatusPending, model.StatusRunning}

// statusUpdate writes the columns cols of the pipeline only if its status is
// in from, and reports whether it did. A write of what
// was read before, racing with a cancel, an agent's Init or Done, a settle
// or the sweep, never overwrites what one of them wrote meanwhile.
func (s storage) statusUpdate(pipeline *model.Pipeline, from []model.StatusValue, cols ...string) (bool, error) {
	return s.updateIf(pipeline.ID, builder.In("status", from), pipeline, cols...)
}

// attemptUpdate is statusUpdate of a workflow or a step, only if it
// still is at the attempt it was read at too: what was read of an attempt
// before never changes the one that runs.
func (s storage) attemptUpdate(id int64, attempt int, from []model.StatusValue, bean any, cols ...string) (bool, error) {
	return s.updateIf(id, builder.In("state", from).And(builder.Eq{"attempt": attempt}), bean, cols...)
}

func (s storage) updateIf(id int64, cond builder.Cond, bean any, cols ...string) (bool, error) {
	var affected int64
	err := retryWrite(func() error {
		var err error
		affected, err = s.engine.ID(id).
			Where(cond).
			Cols(cols...).
			Update(bean)
		return wrapUpdate(affected, err)
	})
	return affected > 0, err
}

func (s storage) WorkflowFinish(workflow *model.Workflow) (bool, error) {
	return s.attemptUpdate(workflow.ID, workflow.Attempt, unfinished, workflow, "state", "finished", "error")
}

func (s storage) WorkflowStart(workflow *model.Workflow) (bool, error) {
	return s.attemptUpdate(workflow.ID, workflow.Attempt, []model.StatusValue{model.StatusPending}, workflow, "state", "started")
}

func (s storage) WorkflowSkip(workflow *model.Workflow) (bool, error) {
	return s.attemptUpdate(workflow.ID, workflow.Attempt, []model.StatusValue{model.StatusPending}, workflow, "state", "finished")
}

func (s storage) WorkflowEndUnstarted(workflow *model.Workflow) (bool, error) {
	return s.attemptUpdate(workflow.ID, workflow.Attempt, []model.StatusValue{model.StatusPending}, workflow, "state", "finished", "error")
}

func (s storage) StepFinish(step *model.Step, from ...model.StatusValue) (bool, error) {
	return s.attemptUpdate(step.ID, step.Attempt, from, step, "state", "finished")
}

func (s storage) StepReport(step *model.Step, from model.StatusValue) (bool, error) {
	return s.attemptUpdate(step.ID, step.Attempt, []model.StatusValue{from}, step, "state", "started", "finished", "exit_code", "error", "image_digest", "step_after")
}

func (s storage) PipelineStart(pipeline *model.Pipeline) (bool, error) {
	return s.statusUpdate(pipeline, []model.StatusValue{model.StatusPending}, "status", "started")
}

func (s storage) PipelineErrorsUpdate(pipeline *model.Pipeline) (bool, error) {
	pipeline.Errors = pipeline_errors.Bounded(pipeline.Errors)
	return s.statusUpdate(pipeline, unfinished, "errors")
}

func (s storage) PipelineEndUnstarted(pipeline *model.Pipeline) (bool, error) {
	pipeline.Errors = pipeline_errors.Bounded(pipeline.Errors)
	return s.statusUpdate(pipeline, []model.StatusValue{model.StatusCreated, model.StatusPending}, "status", "started", "finished", "errors")
}

func (s storage) PipelineFinish(pipeline *model.Pipeline) (bool, error) {
	cols := []string{"status", "finished"}
	if len(pipeline.ReusedWorkflows) > 0 {
		cols = append(cols, "reused_workflows")
	}
	return s.statusUpdate(pipeline, unfinished, cols...)
}

func (s storage) PipelineReusedUpdate(pipeline *model.Pipeline) (bool, error) {
	written := false
	err := retryWrite(func() error {
		written = false
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		// locks the row before it is read, on every database: of two writers at
		// once, the second reads what the first wrote
		if _, err := sess.Exec("UPDATE pipelines SET status = status WHERE id = ?", pipeline.ID); err != nil {
			return lockErr(err)
		}
		stored := new(model.Pipeline)
		found, err := sess.ID(pipeline.ID).In("status", takingOver).Cols("id", "reused_workflows").Get(stored)
		if err != nil {
			return lockErr(err)
		}
		if !found {
			return nil
		}
		ended := make(map[int64]*model.ReusedWorkflow)
		for _, r := range stored.ReusedWorkflows {
			if r.State.IsDone() && r.WorkflowID != 0 {
				ended[r.WorkflowID] = r
			}
		}
		merged := slices.Clone(pipeline.ReusedWorkflows)
		for i, r := range merged {
			if e := ended[r.WorkflowID]; e != nil && !r.State.IsDone() {
				merged[i] = e
			}
		}
		if _, err := sess.ID(pipeline.ID).Cols("reused_workflows").Update(&model.Pipeline{ReusedWorkflows: merged}); err != nil {
			return lockErr(err)
		}
		if err := sess.Commit(); err != nil {
			return lockErr(err)
		}
		written = true
		return nil
	})
	return written, err
}

// takingOver are the statuses of a pipeline that may have taken over a
// workflow not ended: it ends after them, unless canceled.
var takingOver = append([]model.StatusValue{model.StatusKilled, model.StatusCanceled}, unfinished...)

func (s storage) RestartsTakingOver(repoID, afterID int64) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0)
	return pipelines, s.engine.
		Where("repo_id = ? AND id > ? AND partial_restart = ?", repoID, afterID, true).
		In("status", takingOver).
		Cols("id", "number", "status", "reused_workflows").
		Find(&pipelines)
}

func (s storage) PipelineCancel(pipeline *model.Pipeline) (bool, error) {
	return s.statusUpdate(pipeline, []model.StatusValue{model.StatusPending, model.StatusRunning, model.StatusBlocked},
		"status", "finished", "cancel_info", "canceled_by_token")
}

func (s storage) PipelineApprove(pipeline *model.Pipeline, workflows []*model.Workflow) (bool, error) {
	return s.decideHeld(pipeline, func(sess *xorm.Session) error {
		if workflows == nil {
			return nil
		}
		// the IDs a rolled back attempt gave are not theirs
		for _, w := range workflows {
			w.ID = 0
			for _, step := range w.Children {
				step.ID = 0
			}
		}
		if err := s.workflowsDelete(sess, pipeline.ID); err != nil {
			return err
		}
		return s.workflowsCreate(sess, workflows)
	}, "status", "reviewer", "reviewed", "errors")
}

func (s storage) PipelineDecline(pipeline *model.Pipeline) (bool, error) {
	return s.decideHeld(pipeline, func(sess *xorm.Session) error {
		for _, table := range []any{new(model.Workflow), new(model.Step)} {
			if _, err := sess.Table(table).Where("pipeline_id = ?", pipeline.ID).Update(map[string]any{"state": pipeline.Status}); err != nil {
				return err
			}
		}
		return nil
	}, "status", "reviewer", "reviewed")
}

// decideHeld writes the columns cols of the pipeline, and what follows from
// them, in one transaction, only if it still is blocked, and reports whether it
// did.
func (s storage) decideHeld(pipeline *model.Pipeline, follow func(*xorm.Session) error, cols ...string) (bool, error) {
	won := false
	err := retryWrite(func() error {
		won = false
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		affected, err := sess.ID(pipeline.ID).Where("status = ?", model.StatusBlocked).Cols(cols...).Update(pipeline)
		if err != nil {
			return lockErr(err)
		}
		if affected == 0 {
			return nil
		}
		if err := follow(sess); err != nil {
			return lockErr(err)
		}
		if err := sess.Commit(); err != nil {
			return lockErr(err)
		}
		won = true
		return nil
	})
	return won, err
}

func (s storage) PipelineCanceledKilled(pipeline *model.Pipeline) (bool, error) {
	return s.statusUpdate(pipeline, []model.StatusValue{model.StatusCanceled}, "status")
}

func (s storage) WorkflowsLeftInCanceledPipelines(canceledBefore int64, limit int) ([]*model.Workflow, error) {
	sess := s.engine.NewSession()
	defer sess.Close()

	workflows := make([]*model.Workflow, 0)
	err := sess.
		In("state", unfinished).
		And(builder.In("pipeline_id", builder.Select("id").From("pipelines").
			Where(builder.In("status", model.StatusKilled, model.StatusCanceled).And(builder.Lt{"finished": canceledBefore})))).
		OrderBy("id").
		Limit(limit).
		Find(&workflows)
	if err != nil {
		return nil, err
	}
	for _, workflow := range workflows {
		if workflow.Children, err = s.stepListWorkflow(sess, workflow); err != nil {
			return nil, err
		}
	}
	return workflows, nil
}

// PipelinesLeftUnended lists, by ID, at most limit pipelines still pending
// or running that have workflows, all of them ended before endedBefore.
func (s storage) PipelinesLeftUnended(endedBefore int64, limit int) ([]*model.Pipeline, error) {
	notEnded := append([]model.StatusValue{model.StatusCreated, model.StatusBlocked}, unfinished...)
	pipelines := make([]*model.Pipeline, 0)
	return pipelines, s.engine.
		In("status", unfinished).
		And(builder.In("id", builder.Select("pipeline_id").From("workflows"))).
		And(builder.NotIn("id", builder.Select("pipeline_id").From("workflows").
			Where(builder.In("state", notEnded).Or(builder.Gte{"finished": endedBefore})))).
		OrderBy("id").
		Limit(limit).
		Find(&pipelines)
}

func (s storage) PipelinesLeftUnstarted() ([]int64, error) {
	var left []int64
	if err := s.engine.Table("pipelines").Cols("id").
		Where("status = ? OR status = ? AND NOT EXISTS (SELECT 1 FROM workflows WHERE workflows.pipeline_id = pipelines.id)",
			model.StatusCreated, model.StatusPending).
		Find(&left); err != nil {
		return nil, err
	}
	var pending []struct {
		ID         int64 `xorm:"'id'"`
		PipelineID int64 `xorm:"'pipeline_id'"`
	}
	if err := s.engine.SQL(`SELECT w.id, w.pipeline_id FROM workflows w INNER JOIN pipelines p ON p.id = w.pipeline_id
WHERE w.state = ? AND p.status IN (?, ?)`, model.StatusPending, model.StatusPending, model.StatusRunning).Find(&pending); err != nil {
		return nil, err
	}
	// without their configs
	var tasks []string
	if err := s.engine.Table("tasks").Cols("id").Find(&tasks); err != nil {
		return nil, err
	}
	queued := make(map[string]struct{}, len(tasks))
	for _, id := range tasks {
		queued[id] = struct{}{}
	}
	for _, w := range pending {
		if _, ok := queued[strconv.FormatInt(w.ID, 10)]; !ok {
			left = append(left, w.PipelineID)
		}
	}
	slices.Sort(left)
	return slices.Compact(left), nil
}

// WorkflowsRunning lists, by ID, at most limit workflows running whose ID is
// above afterID.
func (s storage) WorkflowsRunning(afterID int64, limit int) ([]*model.Workflow, error) {
	workflows := make([]*model.Workflow, 0)
	return workflows, s.engine.Where("state = ? AND id > ?", model.StatusRunning, afterID).OrderBy("id").Limit(limit).Find(&workflows)
}

// PipelinesRunning lists, by ID, at most limit pipelines with a workflow running whose ID
// is above afterID: only their ID and status.
func (s storage) PipelinesRunning(afterID int64, limit int) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0)
	return pipelines, s.engine.Cols("id", "status").
		Where(builder.In("id", builder.Select("pipeline_id").From(new(model.Workflow).TableName()).Where(builder.Eq{"state": model.StatusRunning})).
			And(builder.Gt{"id": afterID})).
		OrderBy("id").Limit(limit).Find(&pipelines)
}
