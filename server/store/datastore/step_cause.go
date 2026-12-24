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
	"encoding/json"
	"slices"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// StepCauseSave keeps the cause of a failed step, replacing the one it had,
// until ctx is done. On MariaDB and SQLite the INSERT ... SELECT keeps no
// row for a step deleted already. On Postgres a deletion of the step at the
// same time may leave its row behind, which is harmless: a view shows the
// causes of the steps it reads, by their ids, and the step is gone.
//
// The excerpt is not kept of a step whose log was deleted, even while its
// cause was looked for: the row of the step is locked by both.
//
// It is not kept, and saved false, if the step runs again since attempt, the
// one it was found for.
func (s storage) StepCauseSave(ctx context.Context, attempt int, cause *model.StepCause) (saved bool, _ error) {
	err := retryWriteCtx(ctx, func() error {
		saved = false
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if _, err := sess.Exec("UPDATE steps SET log_deleted = log_deleted WHERE id = ?", cause.StepID); err != nil {
			return lockErr(err)
		}
		step := new(model.Step)
		if exist, err := sess.ID(cause.StepID).Cols("attempt", "log_deleted").Get(step); err != nil {
			return lockErr(err)
		} else if exist && step.Attempt != attempt {
			return nil
		} else if step.LogDeleted {
			without := *cause
			without.Excerpt = nil
			cause = &without
		}

		exist, err := sess.ID(cause.StepID).Exist(new(model.StepCause))
		if err != nil {
			return lockErr(err)
		}
		if exist {
			err = wrapUpdate(sess.ID(cause.StepID).AllCols().Update(cause))
		} else {
			var excerpt []byte
			if excerpt, err = json.Marshal(cause.Excerpt); err != nil {
				return err
			}
			_, err = sess.Exec(`INSERT INTO step_causes (step_id, pipeline_id, kind, title, line, confidence, created, excerpt)
SELECT ?, ?, ?, ?, ?, ?, ?, ? FROM steps WHERE id = ?`,
				cause.StepID, cause.PipelineID, cause.Kind, cause.Title, cause.Line, cause.Confidence, cause.Created, string(excerpt),
				cause.StepID)
			err = wrapInsert(0, err)
		}
		if err != nil {
			return err
		}

		saved = true
		return lockErr(sess.Commit())
	})
	return saved && err == nil, err
}

// StepLogForget clears the lines kept from the log of a step that is deleted,
// and has none kept later.
func (s storage) StepLogForget(ctx context.Context, stepID int64) error {
	return retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if _, err := sess.Exec("UPDATE steps SET log_deleted = ? WHERE id = ?", true, stepID); err != nil {
			return lockErr(err)
		}
		if _, err := sess.Exec("UPDATE step_causes SET excerpt = NULL WHERE step_id = ?", stepID); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

func (s storage) StepLogExpire(ctx context.Context, step *model.Step, at int64) error {
	return retryWriteCtx(ctx, func() error {
		_, err := s.engine.Context(ctx).Exec("UPDATE steps SET log_expired = ? WHERE id = ? AND attempt = ?", at, step.ID, step.Attempt)
		return err
	})
}

// StepCausesFind gives the causes of the failed steps of the pipelines, by
// step id, in one query: without their excerpts.
func (s storage) StepCausesFind(pipelineIDs ...int64) (map[int64]*model.StepCause, error) {
	causes := make(map[int64]*model.StepCause)
	if len(pipelineIDs) == 0 {
		return causes, nil
	}
	var found []*model.StepCause
	if err := s.engine.In("pipeline_id", pipelineIDs).Omit("excerpt").Find(&found); err != nil {
		return nil, err
	}
	for _, c := range found {
		causes[c.StepID] = c
	}
	return causes, nil
}

// StepCausesOf gives the causes of the steps, by step id, with their excerpts
// or without.
func (s storage) StepCausesOf(stepIDs []int64, excerpts bool) (map[int64]*model.StepCause, error) {
	causes := make(map[int64]*model.StepCause, len(stepIDs))
	for ids := range slices.Chunk(stepIDs, causesBatch) {
		sess := s.engine.In("step_id", ids)
		if !excerpts {
			sess = sess.Omit("excerpt")
		}
		if err := sess.Find(&causes); err != nil {
			return nil, err
		}
	}
	return causes, nil
}

// causesBatch are the steps whose causes one query asks for.
const causesBatch = 500

// stepCausesDelete forgets the causes of the steps of the pipeline.
func stepCausesDelete(sess *xorm.Session, pipelineID int64) error {
	_, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.StepCause))
	return err
}
