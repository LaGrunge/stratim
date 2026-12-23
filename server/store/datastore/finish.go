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

	"xorm.io/builder"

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

func (s storage) StepFinish(step *model.Step, from ...model.StatusValue) (bool, error) {
	return s.attemptUpdate(step.ID, step.Attempt, from, step, "state", "finished")
}

func (s storage) StepReport(step *model.Step, from model.StatusValue) (bool, error) {
	return s.attemptUpdate(step.ID, step.Attempt, []model.StatusValue{from}, step, "state", "started", "finished", "exit_code", "error", "image_digest")
}

func (s storage) PipelineStart(pipeline *model.Pipeline) (bool, error) {
	return s.statusUpdate(pipeline, []model.StatusValue{model.StatusPending}, "status", "started")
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
		"status", "finished", "cancel_info")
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

// WorkflowsRunning lists, by ID, at most limit workflows running whose ID is
// above afterID.
func (s storage) WorkflowsRunning(afterID int64, limit int) ([]*model.Workflow, error) {
	workflows := make([]*model.Workflow, 0)
	return workflows, s.engine.Where("state = ? AND id > ?", model.StatusRunning, afterID).OrderBy("id").Limit(limit).Find(&workflows)
}
