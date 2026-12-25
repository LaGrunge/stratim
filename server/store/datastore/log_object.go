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
	"fmt"
	"slices"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// logObjectsTx has fn write about the logs of a step, which is locked: these
// writes, the deletion of a log, and that of the step wait for each other. The
// step is nil if there is none.
func (s storage) logObjectsTx(ctx context.Context, stepID int64, fn func(sess *xorm.Session, step *model.Step) error) error {
	return retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if err := exec(sess, "UPDATE steps SET log_deleted = log_deleted WHERE id = ?", stepID); err != nil {
			return lockErr(err)
		}
		step := new(model.Step)
		exist, err := sess.ID(stepID).Cols("id", "attempt", "state", "log_deleted", "log_deleted_through").Get(step)
		if err != nil {
			return lockErr(err)
		}
		if !exist {
			step = nil
		}
		if err := fn(sess, step); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

func (s storage) LogObjectCreate(ctx context.Context, object *model.LogObject) error {
	object.Attempt = max(object.Attempt, 1)
	return s.logObjectsTx(ctx, object.StepID, func(sess *xorm.Session, step *model.Step) error {
		switch {
		case step == nil:
			return fmt.Errorf("step %d: %w", object.StepID, types.ErrRecordNotExist)
		case step.LogGone(object.Attempt):
			return fmt.Errorf("step %d: %w", object.StepID, types.ErrLogDeleted)
		}
		object.ID, object.State = 0, model.LogObjectPending
		_, err := sess.Insert(object)
		return err
	})
}

func (s storage) LogObjectLeave(ctx context.Context, object *model.LogObject) error {
	object.Attempt = max(object.Attempt, 1)
	return s.logObjectsTx(ctx, object.StepID, func(sess *xorm.Session, step *model.Step) error {
		if step == nil || step.LogGone(object.Attempt) {
			return nil
		}
		has, err := sess.Where("step_id = ? AND attempt = ?", object.StepID, object.Attempt).
			In("state", model.LogObjectSealed, model.LogObjectLeft).Exist(new(model.LogObject))
		if err != nil || has {
			return err
		}
		object.ID, object.State = 0, model.LogObjectLeft
		_, err = sess.Insert(object)
		return err
	})
}

func (s storage) LogObjectSeal(ctx context.Context, object *model.LogObject, from int64) (sealed bool, _ error) {
	object.Attempt = max(object.Attempt, 1)
	err := s.logObjectsTx(ctx, object.StepID, func(sess *xorm.Session, step *model.Step) error {
		sealed = false
		var rows []*model.LogObject
		if err := sess.Cols("id", "state", "last_line", "line_count").Where("step_id = ? AND attempt = ? AND state <> ?",
			object.StepID, object.Attempt, model.LogObjectDead).Asc("id").Find(&rows); err != nil {
			return err
		}
		own := slices.IndexFunc(rows, func(o *model.LogObject) bool { return o.ID == object.ID })
		if own < 0 {
			return nil // the log was deleted meanwhile
		}
		if rows[own].State == model.LogObjectSealed {
			sealed = true // before, of which the caller was not told
			return nil
		}
		before := slices.IndexFunc(rows, func(o *model.LogObject) bool { return o.State == model.LogObjectSealed })
		if step == nil || step.LogGone(object.Attempt) || before < 0 && from != 0 || before >= 0 && (rows[before].ID != from || !more(object, rows[before])) {
			return logObjectsDie(sess, "id = ?", object.ID)
		}
		if before >= 0 {
			if err := logObjectsDie(sess, "id = ?", rows[before].ID); err != nil {
				return err
			}
		}
		if err := logObjectsDie(sess, "step_id = ? AND attempt = ? AND state = 'left'", object.StepID, object.Attempt); err != nil {
			return err
		}
		object.State = model.LogObjectSealed
		_, err := sess.ID(object.ID).Cols("state", "week", "failed", "size", "raw_size", "line_count", "last_line", "last_time", "catalog").
			Update(object)
		sealed = err == nil
		return err
	})
	return sealed && err == nil, err
}

// more tells that the object has lines the one before does not, and, as far as
// their number tells, all that it has: what is not in the object that is sealed
// is lost once the log is erased where it was.
func more(object, before *model.LogObject) bool {
	return object.LastLine > before.LastLine && object.LineCount > before.LineCount
}

func (s storage) LogObjectFind(ctx context.Context, stepID int64, attempt int, catalog bool) (*model.LogObject, error) {
	sess := s.engine.Context(ctx).Where("step_id = ? AND attempt = ? AND state = ?", stepID, max(attempt, 1), model.LogObjectSealed)
	if !catalog {
		sess = sess.Omit("catalog")
	}
	object := new(model.LogObject)
	exist, err := sess.Get(object)
	if err != nil || !exist {
		return nil, err
	}
	return object, nil
}

func (s storage) LogObjectsDelete(ctx context.Context, stepID int64, attempt int) error {
	return s.logObjectsTx(ctx, stepID, func(sess *xorm.Session, _ *model.Step) error {
		return logObjectsDie(sess, "step_id = ? AND attempt = ?", stepID, max(attempt, 1))
	})
}

func (s storage) LogObjectDrop(ctx context.Context, id int64) error {
	return retryWriteCtx(ctx, func() error {
		_, err := s.engine.Context(ctx).Exec("UPDATE log_objects SET state = ? WHERE id = ? AND state = ?",
			model.LogObjectDead, id, model.LogObjectPending)
		return err
	})
}

func (s storage) LogObjectsPending(ctx context.Context, before, after int64, limit int) ([]*model.LogObject, error) {
	var rows []*model.LogObject
	err := s.engine.Context(ctx).Omit("catalog").
		Where("state = ? AND created < ? AND id > ?", model.LogObjectPending, before, after).Asc("id").Limit(limit).Find(&rows)
	return rows, err
}

func (s storage) LogObjectsOld(ctx context.Context, before, after int64, limit int) ([]*model.LogObject, error) {
	var rows []*model.LogObject
	err := s.engine.Context(ctx).Omit("catalog").
		In("state", model.LogObjectSealed, model.LogObjectLeft).And("ended < ? AND id > ?", before, after).Asc("id").Limit(limit).Find(&rows)
	return rows, err
}

func (s storage) LogSteps(ctx context.Context, after int64, limit int) ([]*model.LogStep, error) {
	var steps []*model.LogStep
	err := s.engine.Context(ctx).SQL(`SELECT s.id, s.pipeline_id, s.state, s.attempt, s.finished, s.log_deleted,
	p.status AS pipeline_status, p.created AS pipeline_created, p.updated AS pipeline_updated
FROM steps s INNER JOIN pipelines p ON p.id = s.pipeline_id
WHERE s.id > ? ORDER BY s.id LIMIT ?`, after, limit).Find(&steps)
	return steps, err
}

func (s storage) StepsLogDeleted(ctx context.Context, since, after int64, limit int) ([]*model.Step, error) {
	var steps []*model.Step
	err := s.engine.Context(ctx).Where("log_deleted_at >= ? AND log_deleted_through > 0 AND id > ?", since, after).
		Asc("id").Limit(limit).Find(&steps)
	return steps, err
}

func (s storage) LogObjectsDead(ctx context.Context, after int64, limit int) ([]*model.LogObject, error) {
	var rows []*model.LogObject
	err := s.engine.Context(ctx).Cols("id", "blob_key", "store_id", "created").
		Where("state = ? AND id > ?", model.LogObjectDead, after).Asc("id").Limit(limit).Find(&rows)
	return rows, err
}

func (s storage) LogObjectForget(ctx context.Context, id int64) error {
	return retryWriteCtx(ctx, func() error {
		_, err := s.engine.Context(ctx).Where("id = ? AND state = ?", id, model.LogObjectDead).Delete(new(model.LogObject))
		return err
	})
}

// logObjectsDie marks the objects dead. Their rows stay, as they alone tell
// the keys of what is to be deleted.
func logObjectsDie(sess *xorm.Session, where string, args ...any) error {
	return exec(sess, "UPDATE log_objects SET state = 'dead', catalog = NULL WHERE state <> 'dead' AND "+where, args...)
}
