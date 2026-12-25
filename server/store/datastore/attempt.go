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
	"fmt"
	"time"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) WorkflowHandOut(workflowID int64, attempt int, agentID int64, namesAttempt bool) (won bool, _ error) {
	err := retryWrite(func() error {
		won = false
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		// the platform kept with it: the agent may be gone when it ended
		res, err := sess.Exec(`UPDATE workflows SET agent_id = ?, names_attempt = ?, platform = COALESCE((SELECT platform FROM agents WHERE id = ?), '')
WHERE id = ? AND attempt = ? AND agent_id = 0 AND state IN (?, ?, ?)`,
			agentID, namesAttempt, agentID, workflowID, attempt, model.StatusCreated, model.StatusPending, model.StatusRunning)
		if err != nil {
			return lockErr(err)
		}
		if affected, err := res.RowsAffected(); err != nil || affected == 0 {
			return err
		}
		affected, err := sess.Table(new(model.Task)).
			Where("id = ? AND attempt = ? AND agent_id = 0", fmt.Sprint(workflowID), attempt).
			Update(map[string]any{"agent_id": agentID, "names_attempt": namesAttempt})
		if err != nil {
			return lockErr(err)
		}
		if affected == 0 { // closing rolls back
			exist, err := sess.Where("id = ?", fmt.Sprint(workflowID)).Exist(new(model.Task))
			if err == nil && !exist {
				err = types.ErrRecordNotExist
			}
			return lockErr(err)
		}
		won = true
		return lockErr(sess.Commit())
	})
	return won && err == nil, err
}

func (s storage) WorkflowAttemptEnd(workflowID int64, attempt int, reason model.AttemptEnd) (*model.Workflow, error) {
	var workflow *model.Workflow
	err := retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		// locks the row before it is read, on every database: a report of the
		// attempt written before is read here, one after finds it over
		if _, err := sess.Exec("UPDATE workflows SET attempt = attempt WHERE id = ?", workflowID); err != nil {
			return lockErr(err)
		}
		workflow = new(model.Workflow)
		if exist, err := sess.ID(workflowID).Get(workflow); err != nil {
			return lockErr(err)
		} else if !exist {
			return types.ErrRecordNotExist
		}
		if workflow.State.IsDone() || workflow.Attempt != attempt {
			// ended, or this end written before, its answer lost
			var err error
			workflow.Children, err = s.stepListWorkflow(sess, workflow)
			return lockErr(err)
		}
		if err := s.attemptEnd(sess, workflow, reason, time.Now().Unix()); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
	if err != nil {
		return nil, err
	}
	return workflow, nil
}

// attemptEnd archives the attempt of the workflow, its row locked, and puts it
// at the next one: it and its steps are as before they ran.
func (s storage) attemptEnd(sess *xorm.Session, workflow *model.Workflow, reason model.AttemptEnd, now int64) error {
	// raised before they are read: that locks them, so that a report of one is
	// written before and archived, or finds its attempt over
	if _, err := sess.Exec("UPDATE steps SET attempt = attempt + 1 WHERE pipeline_id = ? AND ppid = ?",
		workflow.PipelineID, workflow.PID); err != nil {
		return err
	}
	steps, err := s.stepListWorkflow(sess, workflow)
	if err != nil {
		return err
	}
	past := &model.WorkflowAttempt{
		WorkflowID: workflow.ID,
		Attempt:    workflow.Attempt,
		PipelineID: workflow.PipelineID,
		AgentID:    workflow.AgentID,
		Platform:   workflow.Platform,
		Started:    workflow.Started,
		Finished:   now,
		Reason:     reason,
		Steps:      []*model.StepAttempt{},
	}
	for _, step := range steps {
		if step.Started == 0 {
			continue
		}
		run := &model.StepAttempt{
			StepID: step.ID, Attempt: step.Attempt - 1, State: step.State, ExitCode: step.ExitCode,
			Error: step.Error, Started: step.Started, Finished: step.Finished, ImageDigest: step.ImageDigest, After: step.After,
		}
		if step.Running() {
			run.State, run.Finished = model.StatusKilled, now
		}
		past.Steps = append(past.Steps, run)
	}
	if err := wrapInsert(sess.Insert(past)); err != nil {
		return err
	}
	if err := s.stepsReset(sess, steps, reason); err != nil {
		return err
	}
	if err := s.outputsAttemptOver(sess, steps, now); err != nil {
		return err
	}
	if err := inputsAttemptOver(sess, steps); err != nil {
		return err
	}
	workflow.Children = steps

	workflow.Attempt++
	workflow.RequeueReason = reason
	workflow.State = model.StatusPending
	workflow.AgentID, workflow.NamesAttempt, workflow.Platform = 0, false, ""
	workflow.Error, workflow.Started, workflow.Finished, workflow.BuiltCommit = "", 0, 0, ""
	if _, err := sess.ID(workflow.ID).
		Cols("attempt", "requeue_reason", "state", "agent_id", "names_attempt", "platform", "error", "started", "finished", "built_commit").
		Update(workflow); err != nil {
		return err
	}

	task := new(model.Task)
	exist, err := sess.Where("id = ?", fmt.Sprint(workflow.ID)).Cols("id", "agent_id", "names_attempt", "holders", "lost").Get(task)
	if err != nil || !exist {
		return err
	}
	_, err = sess.Where("id = ?", task.ID).Cols("attempt", "agent_id", "names_attempt", "holders", "lost").
		Update(task.NextAttempt(workflow.Attempt, reason))
	return err
}

// stepsReset puts the steps, locked and at their next attempt already, as
// before they ran. What was read of the logs of the attempt goes with it if it
// lost its agent: they are not whole. That the log of the attempt was deleted, when and by whom, stays
// known, see model.Step.LogGone.
func (s storage) stepsReset(sess *xorm.Session, steps []*model.Step, reason model.AttemptEnd) error {
	if len(steps) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(steps))
	for _, step := range steps {
		step.State = model.StatusPending
		step.Error, step.ExitCode, step.Started, step.Finished, step.LogDeleted, step.LogExpired = "", 0, 0, 0, false, 0
		step.LogKeptDays, step.ImageDigest, step.After = 0, "", nil
		ids = append(ids, step.ID)
	}
	if _, err := sess.In("id", ids).Cols("state", "error", "exit_code", "started", "finished", "log_deleted", "log_expired", "log_kept_days", "image_digest", "step_after").
		Update(&model.Step{State: model.StatusPending}); err != nil {
		return err
	}
	if reason != model.AttemptAgentLost {
		return nil
	}
	for _, bean := range []any{new(model.StepCause), new(model.StepGroups), new(model.TestResult), new(model.StepTests)} {
		if _, err := sess.In("step_id", ids).Delete(bean); err != nil {
			return err
		}
	}
	return nil
}

func (s storage) WorkflowAttempts(pipelineID int64) ([]*model.WorkflowAttempt, error) {
	attempts := make([]*model.WorkflowAttempt, 0)
	return attempts, s.engine.Where("pipeline_id = ?", pipelineID).Asc("workflow_id", "attempt").Find(&attempts)
}
