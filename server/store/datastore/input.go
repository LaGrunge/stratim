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

func (s storage) OutputGet(id int64) (*model.StepOutput, error) {
	o := new(model.StepOutput)
	return o, wrapGet(s.engine.ID(id).Get(o))
}

func (s storage) InputsOfStep(stepID int64) ([]*model.StepInput, error) {
	return inputsOfStep(s.engine, stepID)
}

func inputsOfStep(e interface {
	Where(query any, args ...any) *xorm.Session
}, stepID int64,
) ([]*model.StepInput, error) {
	rows := []*model.StepInput{}
	err := e.Where("step_id = ?", stepID).Asc("position").Find(&rows)
	return rows, err
}

func (s storage) InputsOfPipeline(pipelineID int64) ([]*model.StepInput, error) {
	rows := []*model.StepInput{}
	err := s.engine.Where("pipeline_id = ?", pipelineID).Asc("step_id", "position").Find(&rows)
	return rows, err
}

func (s storage) InputsKeep(ctx context.Context, stepID int64, attempt int, inputs []*model.StepInput) ([]*model.StepInput, error) {
	var kept []*model.StepInput
	err := s.outputsTx(ctx, func(sess *xorm.Session) error {
		if err := s.lockAttempt(sess, stepID, attempt); err != nil {
			return err
		}
		had, err := inputsOfStep(sess, stepID)
		if err != nil {
			return err
		}
		for _, in := range inputs {
			in.ID = 0 // of a try before
			if i := slices.IndexFunc(had, func(h *model.StepInput) bool { return h.Position == in.Position }); i >= 0 {
				if had[i].State != model.InputWaiting {
					continue
				}
				in.ID, in.Created = had[i].ID, had[i].Created
				if _, err := sess.ID(in.ID).AllCols().Update(in); err != nil {
					return err
				}
				had[i] = in
				continue
			}
			if err := wrapInsert(sess.Insert(in)); err != nil {
				return err
			}
			had = append(had, in)
		}
		slices.SortFunc(had, func(a, b *model.StepInput) int { return a.Position - b.Position })
		kept = had
		return nil
	})
	return kept, err
}

func (s storage) InputsSettle(ctx context.Context, stepID int64, attempt int, results []*model.InputResult, now int64) error {
	return s.outputsTx(ctx, func(sess *xorm.Session) error {
		if err := s.lockAttempt(sess, stepID, attempt); err != nil {
			return err
		}
		had, err := inputsOfStep(sess, stepID)
		if err != nil {
			return err
		}
		for _, r := range results {
			i := slices.IndexFunc(had, func(in *model.StepInput) bool { return in.Position == r.Position })
			switch {
			case i < 0:
				return fmt.Errorf("input %d of step %d: %w", r.Position, stepID, types.ErrRecordNotExist)
			case had[i].State != model.InputPending:
				continue // told of already
			}
			if r.State == model.InputDelivered {
				r.Reason = had[i].Reason // what its output left out
			}
			if _, err := sess.ID(had[i].ID).Cols("state", "reason", "took_ms", "updated").
				Update(&model.StepInput{State: r.State, Reason: r.Reason, TookMS: r.TookMS, Updated: now}); err != nil {
				return err
			}
		}
		return nil
	})
}

// inputsAttemptOver has the inputs of the steps of a workflow, which are locked,
// as before the attempt that ended: those of other workflows stay tied to their
// outputs, those of this one, which makes them again, and those that failed
// or were absent are looked for anew, as are those still waited for.
func inputsAttemptOver(sess *xorm.Session, steps []*model.Step) error {
	ids := make([]int64, len(steps))
	for i, step := range steps {
		ids[i] = step.ID
	}
	for chunk := range slices.Chunk(ids, outputsIDs) {
		var found []*model.StepInput
		if err := sess.In("step_id", chunk).Cols("id", "from_step_id", "state").Find(&found); err != nil {
			return err
		}
		for _, in := range found {
			var err error
			anew := in.State == model.InputWaiting || in.State == model.InputFailed || in.State == model.InputAbsent
			if anew || slices.Contains(ids, in.FromStepID) {
				_, err = sess.ID(in.ID).Delete(new(model.StepInput))
			} else {
				_, err = sess.ID(in.ID).Cols("state", "took_ms").Update(&model.StepInput{State: model.InputPending})
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}
