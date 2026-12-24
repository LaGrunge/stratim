// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package datastore

import (
	"maps"
	"slices"

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (s storage) WorkflowGetTree(pipeline *model.Pipeline) ([]*model.Workflow, error) {
	trees, err := s.WorkflowTrees(pipeline.ID)
	if err != nil {
		return nil, err
	}
	return trees[pipeline.ID], nil
}

// WorkflowTrees returns the workflows of the pipelines, each with its steps,
// by pipeline id, in the order of their pids: in two queries, however many
// pipelines and workflows there are.
func (s storage) WorkflowTrees(pipelineIDs ...int64) (map[int64][]*model.Workflow, error) {
	trees := make(map[int64][]*model.Workflow, len(pipelineIDs))
	if len(pipelineIDs) == 0 {
		return trees, nil
	}
	sess := s.engine.NewSession()
	defer sess.Close()

	var workflows []*model.Workflow
	if err := sess.In("pipeline_id", pipelineIDs).OrderBy("pipeline_id, pid").Find(&workflows); err != nil {
		return nil, err
	}
	if len(workflows) == 0 {
		return trees, nil
	}
	var steps []*model.Step
	if err := sess.In("pipeline_id", pipelineIDs).OrderBy("pipeline_id, pid").Find(&steps); err != nil {
		return nil, err
	}

	type workflowKey struct {
		pipelineID int64
		pid        int
	}
	byKey := make(map[workflowKey]*model.Workflow, len(workflows))
	for _, w := range workflows {
		w.Children = make([]*model.Step, 0)
		byKey[workflowKey{w.PipelineID, w.PID}] = w
		trees[w.PipelineID] = append(trees[w.PipelineID], w)
	}
	for _, step := range steps {
		if w := byKey[workflowKey{step.PipelineID, step.PPID}]; w != nil {
			w.Children = append(w.Children, step)
		}
	}
	return trees, nil
}

func (s storage) WorkflowsCreate(workflows []*model.Workflow) error {
	sess := s.engine.NewSession()
	defer sess.Close()
	if err := sess.Begin(); err != nil {
		return err
	}

	if err := s.workflowsCreate(sess, workflows); err != nil {
		return err
	}

	return sess.Commit()
}

func (s storage) workflowsCreate(sess *xorm.Session, workflows []*model.Workflow) error {
	for i := range workflows {
		// only Insert on single object ref set auto created ID back to object
		if err := s.stepCreate(sess, workflows[i].Children); err != nil {
			return err
		}
		if err := wrapInsert(sess.Insert(workflows[i])); err != nil {
			return err
		}
	}
	return nil
}

// WorkflowsReplace performs an atomic replacement of workflows and associated steps by deleting all existing workflows and steps and inserting the new ones.
// A transaction that lost a lock conflict is tried again whole.
func (s storage) WorkflowsReplace(pipeline *model.Pipeline, workflows []*model.Workflow) error {
	return retryWrite(func() error {
		// the IDs a rolled back attempt gave are not theirs
		for _, w := range workflows {
			w.ID = 0
			for _, step := range w.Children {
				step.ID = 0
			}
		}

		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}

		if err := s.workflowsDelete(sess, pipeline.ID); err != nil {
			return lockErr(err)
		}

		if err := s.workflowsCreate(sess, workflows); err != nil {
			return err
		}

		return lockErr(sess.Commit())
	})
}

func (s storage) workflowsDelete(sess *xorm.Session, pipelineID int64) error {
	// delete related steps
	for {
		stepIDs := make([]int64, 0, perPage)
		if err := sess.Limit(perPage).Table("steps").Cols("id").Where("pipeline_id = ?", pipelineID).Find(&stepIDs); err != nil {
			return err
		}
		if len(stepIDs) == 0 {
			break
		}

		for i := range stepIDs {
			if err := deleteStep(sess, stepIDs[i]); err != nil {
				return err
			}
		}
	}

	if err := forgeStatusesDelete(sess, pipelineID); err != nil {
		return err
	}
	if err := stepCausesDelete(sess, pipelineID); err != nil {
		return err
	}
	if err := stepTestsDelete(sess, "pipeline_id", pipelineID); err != nil {
		return err
	}
	if err := outputsDelete(sess, pipelineID); err != nil {
		return err
	}
	// after the steps: none is made for a step that is gone
	if err := logObjectsDie(sess, "pipeline_id = ?", pipelineID); err != nil {
		return err
	}
	if _, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.StepInput)); err != nil {
		return err
	}
	if _, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.Workflow)); err != nil {
		return err
	}
	// after them: an attempt that ends meanwhile is kept before its workflow
	// is deleted, or finds none
	_, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.WorkflowAttempt))
	return err
}

func (s storage) WorkflowList(pipeline *model.Pipeline) ([]*model.Workflow, error) {
	return s.workflowList(s.engine.NewSession(), pipeline)
}

// workflowList lists workflows without child steps.
func (s storage) workflowList(sess *xorm.Session, pipeline *model.Pipeline) ([]*model.Workflow, error) {
	var wfList []*model.Workflow
	err := sess.Where("pipeline_id = ?", pipeline.ID).
		OrderBy("pid").
		Find(&wfList)
	if err != nil {
		return nil, err
	}

	return wfList, nil
}

func (s storage) WorkflowLoad(id int64) (*model.Workflow, error) {
	workflow := new(model.Workflow)
	return workflow, wrapGet(s.engine.ID(id).Get(workflow))
}

// WorkflowByStep returns the workflow a step belongs to. A step's parent
// positional id (PPID) equals the workflow's PID within the same pipeline.
func (s storage) WorkflowByStep(step *model.Step) (*model.Workflow, error) {
	workflow := new(model.Workflow)
	return workflow, wrapGet(s.engine.
		Where("pipeline_id = ?", step.PipelineID).
		Where("pid = ?", step.PPID).
		Get(workflow))
}

func (s storage) WorkflowUpdate(workflow *model.Workflow) error {
	return retryWrite(func() error {
		// these have their own writers: a copy read before must not clear them
		return wrapUpdate(s.engine.ID(workflow.ID).AllCols().
			Omit("superseded_by", "built_commit", "attempt", "requeue_reason", "agent_id", "names_attempt", "platform", "backend").Update(workflow))
	})
}

func (s storage) WorkflowBuiltCommit(id int64, attempt int, commit string, first bool) error {
	// each write tells by the row itself, not by a copy read before
	write := func(cond builder.Cond, commit string) (int64, error) {
		affected, err := s.engine.ID(id).Where(cond.And(builder.Eq{"attempt": attempt})).Cols("built_commit").Update(&model.Workflow{BuiltCommit: commit})
		return affected, lockErr(err)
	}
	return retryWrite(func() error {
		keep := []string{model.BuiltCommitUnknown, commit}
		if first {
			if commit != "" {
				if affected, err := write(builder.Eq{"built_commit": ""}, commit); err != nil || affected > 0 {
					return err
				}
			}
			keep = append(keep, "")
		} else if commit == "" {
			keep = keep[:1]
		}
		_, err := write(builder.NotIn("built_commit", keep), model.BuiltCommitUnknown)
		return err
	})
}

func (s storage) WorkflowsByID(ids ...int64) (map[int64]*model.Workflow, error) {
	byID := make(map[int64]*model.Workflow, len(ids))
	if len(ids) == 0 {
		return byID, nil
	}
	return byID, s.engine.In("id", ids).Find(&byID)
}

func (s storage) WorkflowsSupersede(was map[int64]int64, by int64) (won bool, err error) {
	err = retryWrite(func() error {
		won = false
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		// in the order of the ids, so that two restarts never deadlock
		for _, id := range slices.Sorted(maps.Keys(was)) {
			affected, err := sess.Where("id = ? AND superseded_by = ?", id, was[id]).
				Cols("superseded_by").Update(&model.Workflow{SupersededBy: by})
			if err != nil {
				return lockErr(err)
			}
			if affected == 0 {
				return nil // closing rolls back
			}
		}
		if err := sess.Commit(); err != nil {
			return lockErr(err)
		}
		won = true
		return nil
	})
	return won, err
}

func (s storage) WorkflowsSupersedeUndo(was map[int64]int64, by int64) error {
	for _, id := range slices.Sorted(maps.Keys(was)) {
		if err := retryWrite(func() error {
			_, err := s.engine.Where("id = ? AND superseded_by = ?", id, by).
				Cols("superseded_by").Update(&model.Workflow{SupersededBy: was[id]})
			return lockErr(err)
		}); err != nil {
			return err
		}
	}
	return nil
}
