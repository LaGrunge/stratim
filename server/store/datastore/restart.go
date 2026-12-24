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
	"maps"
	"slices"
	"time"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) CreateRestart(pipeline *model.Pipeline, claim *model.RestartClaim) error {
	return s.outputsTx(context.Background(), func(sess *xorm.Session) error {
		if err := s.supersede(sess, claim.Superseded, pipeline.Number); err != nil {
			return err
		}
		if err := s.keepOutputs(sess, claim); err != nil {
			return err
		}
		pipeline.ID = 0 // that of a try before
		if err := repoIsThere(sess, pipeline.RepoID); err != nil {
			return err
		}
		if err := insertPipeline(sess, pipeline); err != nil {
			return err
		}
		for _, config := range claim.Configs {
			if err := wrapInsert(sess.Insert(&model.PipelineConfig{ConfigID: config.ID, PipelineID: pipeline.ID})); err != nil {
				return err
			}
		}
		return insertWorkflows(sess, pipeline)
	})
}

// supersede has the pipeline with the number tell the statuses of the workflows, given
// by id with the superseded_by each is to have, else another restart was faster.
func (s storage) supersede(sess *xorm.Session, was map[int64]int64, number int64) error {
	// in the order of the ids, so that two restarts never deadlock
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(was)), outputsIDs) {
		var rows []*model.Workflow
		if err := sess.SQL("SELECT id, superseded_by FROM workflows WHERE id IN "+inList(len(ids))+" ORDER BY id"+s.lockRows(),
			anySlice(ids)...).Find(&rows); err != nil {
			return err
		}
		if len(rows) < len(ids) || slices.ContainsFunc(rows, func(w *model.Workflow) bool { return w.SupersededBy != was[w.ID] }) {
			return types.ErrRestarted
		}
		if err := exec(sess, "UPDATE workflows SET superseded_by = ? WHERE id IN "+inList(len(ids)), append([]any{number}, anySlice(ids)...)...); err != nil {
			return err
		}
	}
	return nil
}

// insertWorkflows stores the workflows of the pipeline, and their steps many at once.
func insertWorkflows(sess *xorm.Session, pipeline *model.Pipeline) error {
	steps := make(map[int]*model.Step)
	for _, w := range pipeline.Workflows {
		w.ID, w.PipelineID = 0, pipeline.ID
		if err := wrapInsert(sess.Insert(w)); err != nil {
			return err
		}
		for _, step := range w.Children {
			step.ID, step.PipelineID = 0, pipeline.ID
			steps[step.PID] = step
		}
	}
	for pids := range slices.Chunk(slices.Sorted(maps.Keys(steps)), insertAtOnce) {
		rows := make([]*model.Step, len(pids))
		for i, pid := range pids {
			rows[i] = steps[pid]
		}
		if err := wrapInsert(sess.Insert(&rows)); err != nil {
			return err
		}
	}
	var stored []*model.Step
	if err := sess.Cols("id", "pid").Where("pipeline_id = ?", pipeline.ID).Find(&stored); err != nil {
		return err
	}
	for _, s := range stored {
		steps[s.PID].ID = s.ID
	}
	return nil
}

// insertAtOnce are the most steps of a statement: SQLite takes 32766 values in one.
const insertAtOnce = 200

// keepOutputs has the files of the outputs of the claim expire not before it says. It
// fails if some expired: these may be deleted in part.
func (s storage) keepOutputs(sess *xorm.Session, claim *model.RestartClaim) error {
	clock, until := claim.Clock, claim.KeepUntil
	if clock == nil {
		clock = time.Now
	}
	outputs := slices.Compact(slices.Sorted(slices.Values(claim.Outputs)))
	for ids := range slices.Chunk(outputs, outputsIDs) {
		var sets []int64
		if err := sess.Table(new(model.StepOutput)).Cols("set_id").In("id", ids).Find(&sets); err != nil {
			return err
		}
		if len(sets) < len(ids) { // deleted with their pipeline
			return types.ErrOutputGone
		}
		slices.Sort(sets)
		sets = slices.Compact(sets)
		// locked by the ids alone, see lockStates: what deletes them waits, or was before
		var held []*model.FileSet
		if err := sess.SQL("SELECT id, expires FROM file_sets WHERE id IN "+inList(len(sets))+" ORDER BY id"+s.lockRows(), anySlice(sets)...).Find(&held); err != nil {
			return err
		}
		now := clock().Unix() // not before they are held: what deletes them read an earlier one
		if len(held) < len(sets) || slices.ContainsFunc(held, func(set *model.FileSet) bool { return set.Expires <= now }) {
			return types.ErrOutputGone
		}
		held = slices.DeleteFunc(held, func(set *model.FileSet) bool { return set.Expires >= until })
		if len(held) > 0 {
			early := make([]any, len(held))
			for i, set := range held {
				early[i] = set.ID
			}
			if err := exec(sess, "UPDATE file_sets SET expires = ? WHERE id IN "+inList(len(early)), append([]any{until}, early...)...); err != nil {
				return err
			}
		}
		if err := exec(sess, "UPDATE step_outputs SET expires = ? WHERE expires < ? AND id IN "+inList(len(ids)),
			append([]any{until, until}, anySlice(ids)...)...); err != nil {
			return err
		}
	}
	return nil
}
