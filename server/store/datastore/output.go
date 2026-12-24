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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// The rows one statement inserts.
	outputsBatch = 200
	// The most values one statement is given to look for.
	outputsIDs = 1000
)

// lockRows has the rows of a query locked until the commit; SQLite, with one
// write at a time, has no such lock and needs none.
func (s storage) lockRows() string {
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL, schemas.POSTGRES:
		return " FOR UPDATE"
	default:
		return ""
	}
}

// outputsTx runs fn in a transaction that locks no gaps, again if it met
// another one.
func (s storage) outputsTx(ctx context.Context, fn func(sess *xorm.Session) error) error {
	return retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if s.lockRows() == "" {
			// SQLite waits for another write only before the first read
			if err := exec(sess, "UPDATE blobs SET state = state WHERE id = 0"); err != nil {
				return lockErr(err)
			}
		}
		if err := fn(sess); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

// inList is the list of n values of an IN.
func inList(n int) string { return "(?" + strings.Repeat(", ?", n-1) + ")" }

func anySlice[T any](values []T) []any {
	args := make([]any, len(values))
	for i, v := range values {
		args[i] = v
	}
	return args
}

func exec(sess *xorm.Session, query string, args ...any) error {
	_, err := sess.Exec(append([]any{query}, args...)...)
	return err
}

// lockStep locks the row of a step, before all that is written of its outputs,
// and gives the attempt it is at: 0 if there is no such step. The end of the
// attempt, and the deletion of its pipeline, which has the step first too, wait,
// or are seen.
func (s storage) lockStep(sess *xorm.Session, id int64) (int, error) {
	var attempt int
	_, err := sess.SQL("SELECT attempt FROM steps WHERE id = ?"+s.lockRows(), id).Get(&attempt)
	return attempt, err
}

// lockAttempt is lockStep for what is written of the attempt of a step.
func (s storage) lockAttempt(sess *xorm.Session, step int64, attempt int) error {
	at, err := s.lockStep(sess, step)
	switch {
	case err != nil:
		return err
	case at == 0:
		return fmt.Errorf("step %d: %w", step, types.ErrRecordNotExist)
	case at != attempt:
		return fmt.Errorf("step %d: %w: %d, now %d", step, types.ErrStepAttemptOver, attempt, at)
	}
	return nil
}

func (s storage) OutputsDeclare(outputs []*model.StepOutput) error {
	return s.outputsTx(context.Background(), func(sess *xorm.Session) error {
		steps := make([]int64, len(outputs))
		for i, o := range outputs {
			steps[i] = o.StepID
		}
		slices.Sort(steps)
		had := make(map[int64][]*model.StepOutput)
		at := make(map[int64]int)
		for _, id := range slices.Compact(steps) {
			// who declares the same, or publishes, waits
			attempt, err := s.lockStep(sess, id)
			if err != nil {
				return err
			}
			at[id] = attempt
			var rows []*model.StepOutput
			if err := sess.Where("step_id = ?", id).Find(&rows); err != nil {
				return err
			}
			had[id] = rows
		}
		var added []*model.StepOutput
		for _, o := range outputs {
			if o.Attempt != at[o.StepID] {
				continue // nobody would tell of it
			}
			i := slices.IndexFunc(had[o.StepID], func(h *model.StepOutput) bool { return h.Attempt == o.Attempt && h.Name == o.Name })
			if i < 0 {
				o.ID = 0
				added = append(added, o)
				continue
			}
			h := had[o.StepID][i]
			if (h.State == model.OutputFailed && h.Reason == model.OutputAgentTooOld && o.State == model.OutputPending) ||
				(h.State == model.OutputPending && o.State == model.OutputFailed) {
				if _, err := sess.ID(h.ID).Cols("state", "reason", "updated").Update(o); err != nil {
					return err
				}
			}
		}
		for rows := range slices.Chunk(added, outputsBatch) {
			if err := wrapInsert(sess.Insert(rows)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s storage) OutputsOfStep(stepID int64) ([]*model.StepOutput, error) {
	rows := []*model.StepOutput{}
	err := s.engine.Where("step_id = ?", stepID).Asc("attempt", "id").Find(&rows)
	return rows, err
}

func (s storage) OutputsOfPipeline(pipelineID int64) ([]*model.StepOutput, error) {
	rows := []*model.StepOutput{}
	err := s.engine.Where("pipeline_id = ?", pipelineID).Asc("step_id", "attempt", "id").Find(&rows)
	return rows, err
}

func (s storage) OutputsOfSteps(stepIDs []int64) ([]*model.StepOutput, error) {
	of := make(map[int64][]*model.StepOutput)
	for ids := range slices.Chunk(stepIDs, outputsIDs) {
		var rows []*model.StepOutput
		if err := s.engine.In("step_id", ids).Asc("attempt", "id").Find(&rows); err != nil {
			return nil, err
		}
		for _, o := range rows {
			of[o.StepID] = append(of[o.StepID], o)
		}
	}
	outputs := []*model.StepOutput{}
	for _, id := range stepIDs {
		outputs = append(outputs, of[id]...)
	}
	return outputs, nil
}

func (s storage) OutputsOfWorkflows(workflowIDs []int64, now int64) ([]*model.WorkflowFiles, error) {
	counts := []*model.WorkflowFiles{}
	for ids := range slices.Chunk(workflowIDs, outputsIDs) {
		var workflows []*model.Workflow
		if err := s.engine.In("id", ids).Cols("id", "pipeline_id", "pid", "reused_steps").Asc("id").Find(&workflows); err != nil {
			return nil, err
		}
		var own []*model.WorkflowFiles
		if err := s.engine.SQL(`SELECT w.id AS id, SUM(o.files) AS files, SUM(o.size) AS size
FROM workflows w INNER JOIN step_outputs o ON o.pipeline_id = w.pipeline_id
INNER JOIN steps s ON s.id = o.step_id AND s.ppid = w.pid
WHERE w.id IN `+inList(len(ids))+` AND o.state = 'kept' AND o.expires > ? GROUP BY w.id`,
			append(anySlice(ids), now)...).Find(&own); err != nil {
			return nil, err
		}
		ofWorkflow := make(map[int64]*model.WorkflowFiles, len(own))
		for _, n := range own {
			ofWorkflow[n.WorkflowID] = n
		}
		var credited []int64
		for _, w := range workflows {
			for _, step := range w.ReusedSteps {
				credited = append(credited, step.StepID)
			}
		}
		ofStep, err := s.filesOfSteps(credited, now)
		if err != nil {
			return nil, err
		}
		for _, w := range workflows {
			n := model.WorkflowFiles{WorkflowID: w.ID}
			if of := ofWorkflow[w.ID]; of != nil {
				n = *of
			}
			for _, step := range w.ReusedSteps {
				n.Files += ofStep[step.StepID].Files
				n.Size += ofStep[step.StepID].Size
			}
			if n.Files > 0 {
				counts = append(counts, &n)
			}
		}
	}
	return counts, nil
}

// stepFiles are the files kept of the outputs of a step, counted.
type stepFiles struct {
	StepID int64 `xorm:"'step_id'"`
	Files  int   `xorm:"'files'"`
	Size   int64 `xorm:"'size'"`
}

func (s storage) filesOfSteps(stepIDs []int64, now int64) (map[int64]stepFiles, error) {
	of := make(map[int64]stepFiles)
	for ids := range slices.Chunk(stepIDs, outputsIDs) {
		var rows []stepFiles
		if err := s.engine.SQL(`SELECT step_id, SUM(files) AS files, SUM(size) AS size FROM step_outputs
WHERE step_id IN `+inList(len(ids))+` AND state = 'kept' AND expires > ? GROUP BY step_id`, append(anySlice(ids), now)...).Find(&rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			of[r.StepID] = r
		}
	}
	return of, nil
}

func (s storage) OutputsPublish(ctx context.Context, scope model.BlobScope, stepID int64, attempt int, results []*model.OutputResult, now int64) ([]string, error) {
	var missing []string
	err := s.outputsTx(ctx, func(sess *xorm.Session) error {
		missing = nil
		if err := s.lockAttempt(sess, stepID, attempt); err != nil {
			return err
		}
		var declared []*model.StepOutput
		if err := sess.Where("step_id = ? AND attempt = ?", stepID, attempt).Find(&declared); err != nil {
			return err
		}
		var told []*model.StepOutput
		var of []*model.OutputResult
		for _, r := range results {
			i := slices.IndexFunc(declared, func(o *model.StepOutput) bool { return o.Name == r.Name })
			if i < 0 {
				return fmt.Errorf("output %q of step %d: %w", r.Name, stepID, types.ErrRecordNotExist)
			}
			switch o := declared[i]; {
			case o.State == model.OutputPending:
				told, of = append(told, o), append(of, r)
			case o.State != r.State || o.Digest != r.Digest:
				return fmt.Errorf("output %q of step %d is %s: %w", r.Name, stepID, o.State, types.ErrOutputSettled)
			}
		}
		blobs, lost, err := s.takeBlobs(sess, scope, of)
		if err != nil || len(lost) > 0 {
			missing = lost
			return err
		}
		for i, o := range told {
			if err := publishOutput(sess, scope.RepoID, o, of[i], blobs, now); err != nil {
				return err
			}
		}
		return nil
	})
	return missing, err
}

// blobContent is what a file needs of a blob.
type blobContent struct {
	sha256 string
	size   int64
}

// takeBlobs has the blobs of the files of the results ready, and locked, so
// that none is marked dead before the commit. It gives the id of the one of
// each content, or the SHA-256 of those that no blob has.
func (s storage) takeBlobs(sess *xorm.Session, scope model.BlobScope, results []*model.OutputResult) (map[blobContent]int64, []string, error) {
	taken := make(map[blobContent]int64)
	for _, r := range results {
		for _, f := range r.Files {
			taken[blobContent{f.SHA256, f.Size}] = 0
		}
	}
	if len(taken) == 0 {
		return taken, nil, nil
	}
	sums := make(map[string]struct{}, len(taken))
	for c := range taken {
		sums[c.sha256] = struct{}{}
	}
	found, err := blobsFind(sess, scope, slices.Sorted(maps.Keys(sums)), "b.repo_id = ? AND b.state = 'stored'", scope.RepoID)
	if err != nil {
		return nil, nil, err
	}
	for _, b := range found { // by id, those ready first
		c := blobContent{b.SHA256, b.Size}
		if id, wanted := taken[c]; wanted && id == 0 {
			taken[c] = b.ID
		}
	}
	ids := slices.DeleteFunc(slices.Sorted(maps.Values(taken)), func(id int64) bool { return id == 0 })
	states, err := s.lockStates(sess, "blobs", ids)
	if err != nil {
		return nil, nil, err
	}
	var missing []string
	var stored []int64
	for c, id := range taken {
		switch model.BlobState(states[id]) {
		case model.BlobReady:
		case model.BlobStored:
			stored = append(stored, id)
		default:
			missing = append(missing, c.sha256)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return nil, slices.Compact(missing), nil
	}
	return taken, nil, setStates(sess, "blobs", stored, string(model.BlobReady))
}

// lockStates locks the rows of the table, those of steps outputs or blobs, in
// the order of their ids, as everyone does, and gives the state of each. The
// ids alone tell which: with the state asked for too, MariaDB may take the
// index of it, and lock the rows of others in another order.
func (s storage) lockStates(sess *xorm.Session, table string, ids []int64) (map[int64]string, error) {
	slices.Sort(ids)
	ids = slices.Compact(ids)
	states := make(map[int64]string, len(ids))
	for chunk := range slices.Chunk(ids, outputsIDs) {
		var rows []struct {
			ID    int64  `xorm:"'id'"`
			State string `xorm:"'state'"`
		}
		if err := sess.SQL("SELECT id, state FROM "+table+" WHERE id IN "+inList(len(chunk))+" ORDER BY id"+s.lockRows(),
			anySlice(chunk)...).Find(&rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			states[r.ID] = r.State
		}
	}
	return states, nil
}

// setStates has the rows that lockStates locked in the state.
func setStates(sess *xorm.Session, table string, ids []int64, state string) error {
	slices.Sort(ids)
	for chunk := range slices.Chunk(ids, outputsIDs) {
		if err := exec(sess, "UPDATE "+table+" SET state = ? WHERE id IN "+inList(len(chunk)), append([]any{state}, anySlice(chunk)...)...); err != nil {
			return err
		}
	}
	return nil
}

// moveBlobs has those of the blobs in one of the states in another. It gives
// which those were.
func (s storage) moveBlobs(ids []int64, to model.BlobState, from ...model.BlobState) ([]int64, error) {
	var moved []int64
	if len(ids) == 0 {
		return nil, nil
	}
	err := s.outputsTx(context.Background(), func(sess *xorm.Session) error {
		states, err := s.lockStates(sess, "blobs", ids)
		if err != nil {
			return err
		}
		moved = nil
		for id, state := range states {
			if slices.Contains(from, model.BlobState(state)) {
				moved = append(moved, id)
			}
		}
		return setStates(sess, "blobs", moved, string(to))
	})
	return moved, err
}

// publishOutput writes what became of an output, with the set of its files.
func publishOutput(sess *xorm.Session, repoID int64, o *model.StepOutput, r *model.OutputResult, blobs map[blobContent]int64, now int64) error {
	o.State, o.Reason, o.Digest, o.Updated = r.State, r.Reason, r.Digest, now
	o.Files, o.Size = len(r.Files), r.Size()
	if len(r.Files) == 1 {
		o.Path = r.Files[0].Path
	}
	if r.State == model.OutputKept {
		o.Expires = now + o.Keep
		set := &model.FileSet{RepoID: repoID, Expires: o.Expires, Created: now}
		if _, err := sess.Insert(set); err != nil {
			return err
		}
		o.SetID = set.ID
		for files := range slices.Chunk(r.Files, outputsBatch) {
			entries := make([]*model.FileEntry, len(files))
			for i, f := range files {
				entries[i] = &model.FileEntry{
					SetID: set.ID, Path: f.Path, PathHash: pathHash(f.Path), BlobID: blobs[blobContent{f.SHA256, f.Size}], Mode: f.Mode,
				}
			}
			if _, err := sess.Insert(entries); err != nil {
				return err
			}
		}
	}
	n, err := sess.ID(o.ID).Where("state = ?", model.OutputPending).
		Cols("state", "reason", "digest", "updated", "files", "size", "path", "expires", "set_id").Update(o)
	if err == nil && n == 0 {
		// told of as failed meanwhile
		return fmt.Errorf("output %q of step %d: %w", o.Name, o.StepID, types.ErrOutputSettled)
	}
	return err
}

func pathHash(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])
}

func (s storage) OutputsPending(afterID int64, limit int) ([]*model.PendingOutput, error) {
	var rows []*model.PendingOutput
	err := s.engine.SQL(`SELECT o.id AS id, o.step_id AS step_id, COALESCE(s.state, '') AS step_state,
COALESCE(w.finished, 0) AS finished
FROM step_outputs o LEFT JOIN steps s ON s.id = o.step_id
LEFT JOIN workflows w ON w.pipeline_id = s.pipeline_id AND w.pid = s.ppid
WHERE o.state = 'pending' AND o.id > ? ORDER BY o.id LIMIT ?`, afterID, limit).Find(&rows)
	return rows, err
}

func (s storage) OutputsFail(ids []int64, reason string, now int64) error {
	return s.pendingOutputs(ids, func(sess *xorm.Session, pending []int64) error {
		return exec(sess, "UPDATE step_outputs SET state = 'failed', reason = ?, updated = ? WHERE id IN "+inList(len(pending)),
			append([]any{reason, now}, anySlice(pending)...)...)
	})
}

func (s storage) OutputsForget(ids []int64) error {
	return s.pendingOutputs(ids, func(sess *xorm.Session, pending []int64) error {
		return exec(sess, "DELETE FROM step_outputs WHERE id IN "+inList(len(pending)), anySlice(pending)...)
	})
}

// pendingOutputs has fn change those of the outputs still pending, locked, as
// many as one statement takes at a time.
func (s storage) pendingOutputs(ids []int64, fn func(sess *xorm.Session, pending []int64) error) error {
	for chunk := range slices.Chunk(ids, outputsIDs) {
		if err := s.outputsTx(context.Background(), func(sess *xorm.Session) error {
			states, err := s.lockStates(sess, "step_outputs", slices.Clone(chunk))
			if err != nil {
				return err
			}
			var pending []int64
			for id, state := range states {
				if state == string(model.OutputPending) {
					pending = append(pending, id)
				}
			}
			if len(pending) == 0 {
				return nil
			}
			return fn(sess, pending)
		}); err != nil {
			return err
		}
	}
	return nil
}

const storedFiles = `SELECT e.id AS id, e.path AS path, e.mode AS mode, b.blob_key AS blob_key, b.store_id AS store_id, b.sha256 AS sha256, b.size AS size
FROM file_entries e INNER JOIN blobs b ON b.id = e.blob_id WHERE e.set_id = ?`

func (s storage) FileSetFiles(setID, afterID int64, limit int) ([]*model.StoredFile, error) {
	rows := []*model.StoredFile{}
	err := s.engine.SQL(storedFiles+" AND e.id > ? ORDER BY e.id LIMIT ?", setID, afterID, limit).Find(&rows)
	return rows, err
}

func (s storage) FileSetFile(setID int64, path string) (*model.StoredFile, error) {
	row := new(model.StoredFile)
	return row, wrapGet(s.engine.SQL(storedFiles+" AND e.path_hash = ?", setID, pathHash(path)).Get(row))
}

func (s storage) FileSetsExpire(ctx context.Context, now int64, limit int) (bool, error) {
	var found bool
	err := s.outputsTx(ctx, func(sess *xorm.Session) error {
		var set int64
		var err error
		found, err = sess.SQL("SELECT id FROM file_sets WHERE expires <= ? ORDER BY expires, id LIMIT 1"+s.lockRows(), now).Get(&set)
		if err != nil || !found {
			return err
		}
		var entries []*model.FileEntry
		if err := sess.Cols("id", "blob_id").Where("set_id = ?", set).Asc("id").Limit(min(limit, outputsIDs)).Find(&entries); err != nil {
			return err
		}
		if len(entries) == 0 {
			_, err := sess.ID(set).Delete(new(model.FileSet))
			return err
		}
		ids, blobs := make([]int64, len(entries)), make([]int64, len(entries))
		for i, e := range entries {
			ids[i], blobs[i] = e.ID, e.BlobID
		}
		slices.Sort(blobs)
		blobs = slices.Compact(blobs)
		// locked first, by id: whoever is to refer to one waits, or was before.
		// What refers to them is looked for by a statement after it, which sees
		// what those before wrote.
		var locked []int64
		if err := sess.SQL("SELECT id FROM blobs WHERE id IN "+inList(len(blobs))+" ORDER BY id"+s.lockRows(), anySlice(blobs)...).Find(&locked); err != nil {
			return err
		}
		if _, err := sess.In("id", ids).Delete(new(model.FileEntry)); err != nil {
			return err
		}
		var unused []int64
		if err := sess.SQL("SELECT b.id FROM blobs b WHERE b.id IN "+inList(len(blobs))+
			" AND NOT EXISTS (SELECT 1 FROM file_entries e WHERE e.blob_id = b.id) ORDER BY b.id", anySlice(blobs)...).Find(&unused); err != nil {
			return err
		}
		if len(unused) == 0 {
			return nil
		}
		return exec(sess, "UPDATE blobs SET state = 'dead' WHERE id IN "+inList(len(unused)), anySlice(unused)...)
	})
	return found, err
}

// outputsAttemptOver fails the outputs of the steps, which are locked and at
// their next attempt, that nobody told of before.
func (s storage) outputsAttemptOver(sess *xorm.Session, steps []*model.Step, now int64) error {
	ids := make([]int64, len(steps))
	for i, step := range steps {
		ids[i] = step.ID
	}
	var pending []int64
	for chunk := range slices.Chunk(ids, outputsIDs) {
		var found []int64
		if err := sess.SQL("SELECT o.id FROM step_outputs o INNER JOIN steps s ON s.id = o.step_id WHERE o.step_id IN "+inList(len(chunk))+
			" AND o.attempt < s.attempt AND o.state = 'pending'", anySlice(chunk)...).Find(&found); err != nil {
			return err
		}
		pending = append(pending, found...)
	}
	slices.Sort(pending) // as the sweep has them
	for chunk := range slices.Chunk(pending, outputsIDs) {
		if err := exec(sess, "UPDATE step_outputs SET state = 'failed', reason = ?, updated = ? WHERE id IN "+inList(len(chunk)),
			append([]any{model.OutputAttemptOver, now}, anySlice(chunk)...)...); err != nil {
			return err
		}
	}
	return nil
}

// outputsDelete deletes the outputs of the pipeline, whose steps are deleted,
// and has their files expire.
func outputsDelete(sess *xorm.Session, pipelineID int64) error {
	var sets []int64
	if err := sess.Table("step_outputs").Cols("set_id").Where("pipeline_id = ? AND set_id > 0", pipelineID).Find(&sets); err != nil {
		return err
	}
	for chunk := range slices.Chunk(sets, outputsIDs) {
		if err := exec(sess, "UPDATE file_sets SET expires = 0 WHERE id IN "+inList(len(chunk)), anySlice(chunk)...); err != nil {
			return err
		}
	}
	_, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.StepOutput))
	return err
}

// blobsFind are the blobs of the SHA-256 in the store that are ready in scope,
// those first, and those that unready tells of.
func blobsFind(sess *xorm.Session, scope model.BlobScope, sums []string, unready string, args ...any) ([]*model.Blob, error) {
	var found []*model.Blob
	find := func(sums []string, where string, args ...any) error {
		for chunk := range slices.Chunk(sums, outputsIDs) {
			all := append(append(anySlice(chunk), scope.StoreID), args...)
			var rows []*model.Blob
			if err := sess.SQL("SELECT b.* FROM blobs b WHERE b.sha256 IN "+inList(len(chunk))+" AND b.store_id = ? AND ("+where+") ORDER BY b.id",
				all...).Find(&rows); err != nil {
				return err
			}
			found = append(found, rows...)
		}
		return nil
	}
	var err error
	if scope.AnyRepo {
		err = find(sums, "b.state = 'ready' OR ("+unready+")", args...)
	} else {
		err = find(sums, "(b.state = 'ready' AND b.repo_id = ?) OR ("+unready+")", append([]any{scope.RepoID}, args...)...)
	}
	if err != nil {
		return nil, err
	}
	if !scope.AnyRepo {
		// those another repo wrote and a set of this one has: only of what it has
		// none of its own, as a blob can be in very many sets
		own := make(map[string]struct{}, len(found))
		for _, b := range found {
			if b.State != model.BlobPending {
				own[b.SHA256] = struct{}{}
			}
		}
		others := slices.DeleteFunc(slices.Clone(sums), func(sum string) bool { _, has := own[sum]; return has })
		if err := find(others, `b.state = 'ready' AND b.repo_id <> ? AND EXISTS (SELECT 1 FROM file_entries e
INNER JOIN file_sets f ON f.id = e.set_id WHERE e.blob_id = b.id AND f.repo_id = ?)`, scope.RepoID, scope.RepoID); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(found, func(a, b *model.Blob) int {
		return blobRank(a) - blobRank(b)
	})
	return found, nil
}

func blobRank(b *model.Blob) int {
	return slices.Index([]model.BlobState{model.BlobReady, model.BlobStored, model.BlobPending}, b.State)
}

func (s storage) BlobsFind(scope model.BlobScope, sums []string, since int64) ([]*model.Blob, error) {
	if len(sums) == 0 {
		return nil, nil
	}
	sess := s.engine.NewSession()
	defer sess.Close()
	return blobsFind(sess, scope, sums, "b.created >= ? AND ((b.repo_id = ? AND b.state = 'stored') OR (b.step_id = ? AND b.attempt = ? AND b.state = 'pending'))",
		since, scope.RepoID, scope.StepID, scope.Attempt)
}

func (s storage) BlobGet(id int64) (*model.Blob, error) {
	blob := new(model.Blob)
	return blob, wrapGet(s.engine.ID(id).Get(blob))
}

func (s storage) BlobsCreate(blobs []*model.Blob, limit model.BlobLimit) error {
	if len(blobs) == 0 {
		return nil
	}
	step, attempt := blobs[0].StepID, blobs[0].Attempt
	return s.outputsTx(context.Background(), func(sess *xorm.Session) error {
		// two calls of a step are counted one after the other
		if err := s.lockAttempt(sess, step, attempt); err != nil {
			return err
		}
		var given struct {
			Files int   `xorm:"'files'"`
			Size  int64 `xorm:"'size'"`
		}
		if _, err := sess.SQL(`SELECT COUNT(*) AS files, COALESCE(SUM(size), 0) AS size FROM blobs
WHERE step_id = ? AND attempt = ? AND state IN ('pending', 'stored') AND created >= ?`, step, attempt, limit.Since).Get(&given); err != nil {
			return err
		}
		for _, b := range blobs {
			b.ID = 0
			given.Files, given.Size = given.Files+1, given.Size+b.Size
		}
		if given.Files > limit.Files || given.Size > limit.Size {
			return fmt.Errorf("%w: %d files of %d bytes, at most %d of %d", types.ErrBlobLimit, given.Files, given.Size, limit.Files, limit.Size)
		}
		for _, b := range blobs { // one by one, which gives them their ids
			if _, err := sess.Insert(b); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s storage) BlobsStored(ids []int64) ([]int64, error) {
	return s.moveBlobs(ids, model.BlobStored, model.BlobPending)
}

func (s storage) BlobsAbandon(before, endedBefore int64, limit int) (int64, error) {
	limit = min(limit, outputsIDs)
	// in the order of the index of the states: by id, MariaDB reads all blobs
	var ids []int64
	if err := s.engine.SQL("SELECT id FROM blobs WHERE state IN ('pending', 'stored') AND created < ? ORDER BY created, id LIMIT ?",
		before, limit).Find(&ids); err != nil {
		return 0, err
	}
	var late []int64
	if err := s.engine.SQL(`SELECT b.id FROM blobs b LEFT JOIN steps s ON s.id = b.step_id
LEFT JOIN workflows w ON w.pipeline_id = s.pipeline_id AND w.pid = s.ppid
WHERE b.state = 'pending' AND (w.id IS NULL OR b.attempt < s.attempt OR (w.finished > 0 AND w.finished < ?)) ORDER BY b.created, b.id LIMIT ?`,
		endedBefore, limit).Find(&late); err != nil {
		return 0, err
	}
	dead, err := s.moveBlobs(ids, model.BlobDead, model.BlobPending, model.BlobStored)
	if err != nil {
		return 0, err
	}
	ended, err := s.moveBlobs(late, model.BlobDead, model.BlobPending) // not one written meanwhile
	return int64(len(dead) + len(ended)), err
}

func (s storage) BlobsDead(storeID string, limit int) ([]*model.Blob, error) {
	var rows []*model.Blob
	err := s.engine.Where("state = ? AND store_id = ?", model.BlobDead, storeID).Asc("created", "id").Limit(limit).Find(&rows)
	return rows, err
}

func (s storage) BlobDeleted(id int64) error {
	_, err := s.moveBlobs([]int64{id}, model.BlobDeleted, model.BlobDead)
	return err
}

func (s storage) BlobsDeleted(storeID string, before int64, limit int) ([]*model.Blob, error) {
	var rows []*model.Blob
	err := s.engine.Where("state = ? AND created < ? AND store_id = ?", model.BlobDeleted, before, storeID).Asc("created", "id").Limit(limit).Find(&rows)
	return rows, err
}

func (s storage) BlobForget(id int64) error {
	return retryWrite(func() error {
		err := wrapDelete(s.engine.Where("id = ? AND state = ?", id, model.BlobDeleted).Delete(new(model.Blob)))
		if errors.Is(err, types.ErrRecordNotExist) {
			return nil
		}
		return err
	})
}

func (s storage) BlobsSize(ctx context.Context, storeID string) (total, pending int64, err error) {
	var rows []struct {
		State model.BlobState `xorm:"'state'"`
		Size  int64           `xorm:"'size'"`
	}
	if err := s.engine.Context(ctx).SQL("SELECT state, SUM(size) AS size FROM blobs WHERE store_id = ? AND state <> 'deleted' GROUP BY state",
		storeID).Find(&rows); err != nil {
		return 0, 0, err
	}
	for _, r := range rows {
		total += r.Size
		if r.State == model.BlobPending {
			pending = r.Size
		}
	}
	return total, pending, nil
}
