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
	"time"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// StepCauseSave keeps the cause of a failed step, replacing the one it had,
// until ctx is done. On MariaDB and SQLite the INSERT ... SELECT keeps no
// row for a step deleted already. On Postgres a deletion of the step at the
// same time may leave its row behind, which is harmless: a view shows the
// causes of the steps it reads, by their ids, and the step is gone.
//
// The excerpt is not kept of a step whose log was deleted, and is cleared, even while its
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
			cause.Excerpt = nil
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

// StepLogForget clears the lines kept from the log of a step that is deleted, and its groups,
// and has none kept later, unless the step runs again since the attempt.
func (s storage) StepLogForget(ctx context.Context, step *model.Step) error {
	return s.logObjectsTx(ctx, step.ID, func(sess *xorm.Session, now *model.Step) error {
		if now == nil || now.Attempt != max(step.Attempt, 1) {
			return nil
		}
		if err := exec(sess, "UPDATE steps SET log_deleted = ?, log_expired = ?, log_kept_days = ? WHERE id = ?",
			true, step.LogExpired, step.LogKeptDays, step.ID); err != nil {
			return err
		}
		return keptLinesDelete(sess, step.ID)
	})
}

// StepLogDeleted keeps who deletes the log of a step that ended, and when, with what
// StepLogForget does, and writes it into the journal of the repo: all or nothing.
func (s storage) StepLogDeleted(ctx context.Context, step *model.Step, repoID int64, by model.ChangedBy, entry *model.SettingsEntry) error {
	return s.logObjectsTx(ctx, step.ID, func(sess *xorm.Session, now *model.Step) error {
		switch {
		case now == nil:
			return types.ErrRecordNotExist
		case now.Attempt != max(step.Attempt, 1), !now.State.IsDone():
			return types.ErrStepRuns
		case now.LogDeleted:
			return nil // who was first is told
		}
		if err := exec(sess, "UPDATE steps SET log_deleted = ?, log_deleted_by = ?, log_deleted_at = ?, log_deleted_through = ? WHERE id = ?",
			true, by.Login, time.Now().Unix(), now.Attempt, step.ID); err != nil {
			return err
		}
		if err := keptLinesDelete(sess, step.ID); err != nil {
			return err
		}
		return logSettings(sess, by, model.SettingsOf{Level: model.SettingsRepo, ID: repoID}, []*model.SettingsEntry{entry})
	})
}

// keptLinesDelete deletes what is kept of the lines of the log of a step beside them.
func keptLinesDelete(sess *xorm.Session, stepID int64) error {
	if err := stepGroupsDelete(sess, "step_id", stepID); err != nil {
		return err
	}
	return exec(sess, "UPDATE step_causes SET excerpt = NULL WHERE step_id = ?", stepID)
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
