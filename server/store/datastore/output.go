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

func (s storage) OutputsDeclare(outputs []*model.StepOutput) error {
	for _, o := range outputs {
		err := retryWrite(func() error {
			o.ID = 0
			exist, err := s.engine.Where("step_id = ? AND attempt = ? AND name = ?", o.StepID, o.Attempt, o.Name).Exist(new(model.StepOutput))
			if err != nil || exist {
				return lockErr(err)
			}
			return wrapInsert(s.engine.Insert(o))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s storage) OutputsOfStep(stepID int64) ([]*model.StepOutput, error) {
	rows := []*model.StepOutput{}
	err := s.engine.Where("step_id = ?", stepID).Asc("attempt", "name").Find(&rows)
	return rows, err
}

func (s storage) OutputsOfPipeline(pipelineID int64) ([]*model.StepOutput, error) {
	rows := []*model.StepOutput{}
	err := s.engine.Where("pipeline_id = ?", pipelineID).Asc("step_id", "attempt", "name").Find(&rows)
	return rows, err
}

func (s storage) OutputsPublish(ctx context.Context, scope model.BlobScope, stepID int64, attempt int, results []*model.OutputResult, now int64) ([]string, error) {
	var missing []string
	err := s.outputsTx(ctx, func(sess *xorm.Session) error {
		missing = nil
		// the step's row is locked until the commit: the deletion of its
		// pipeline, which deletes the step first, waits, then finds the rows
		var step int64
		exist, err := sess.SQL("SELECT id FROM steps WHERE id = ?"+s.lockRows(), stepID).Get(&step)
		if err != nil {
			return err
		}
		if !exist {
			return fmt.Errorf("step %d: %w", stepID, types.ErrRecordNotExist)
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
	found, err := blobsFind(sess, scope, slices.Sorted(maps.Keys(sums)), "b.state = 'stored'")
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
	alive := make(map[int64]struct{}, len(ids))
	// in the order of the ids, as everyone locks them
	for chunk := range slices.Chunk(ids, outputsIDs) {
		var locked []int64
		if err := sess.SQL("SELECT id FROM blobs WHERE state IN ('stored', 'ready') AND id IN "+inList(len(chunk))+" ORDER BY id"+s.lockRows(),
			anySlice(chunk)...).Find(&locked); err != nil {
			return nil, nil, err
		}
		for _, id := range locked {
			alive[id] = struct{}{}
		}
	}
	var missing []string
	for c, id := range taken {
		if _, ok := alive[id]; !ok {
			missing = append(missing, c.sha256)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return nil, slices.Compact(missing), nil
	}
	for chunk := range slices.Chunk(ids, outputsIDs) {
		if err := exec(sess, "UPDATE blobs SET state = 'ready' WHERE state = 'stored' AND id IN "+inList(len(chunk)), anySlice(chunk)...); err != nil {
			return nil, nil, err
		}
	}
	return taken, nil, nil
}

// publishOutput writes what became of an output, with the set of its files.
func publishOutput(sess *xorm.Session, repoID int64, o *model.StepOutput, r *model.OutputResult, blobs map[blobContent]int64, now int64) error {
	o.State, o.Reason, o.Digest, o.Updated = r.State, r.Reason, r.Digest, now
	o.Files, o.Size = len(r.Files), r.Size()
	if r.State == model.OutputKept {
		o.Expires = now + o.Keep
		set := &model.FileSet{RepoID: repoID, Digest: r.Digest, Files: o.Files, Size: o.Size, Expires: o.Expires, Created: now}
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
		Cols("state", "reason", "digest", "updated", "files", "size", "expires", "set_id").Update(o)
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
COALESCE(w.id, 0) AS workflow_id, COALESCE(w.finished, 0) AS finished
FROM step_outputs o LEFT JOIN steps s ON s.id = o.step_id
LEFT JOIN workflows w ON w.pipeline_id = s.pipeline_id AND w.pid = s.ppid
WHERE o.state = 'pending' AND o.id > ? ORDER BY o.id LIMIT ?`, afterID, limit).Find(&rows)
	return rows, err
}

func (s storage) OutputsFail(ids []int64, reason string, now int64) error {
	return s.eachOutputs(ids, func(chunk []int64) (string, []any) {
		return "UPDATE step_outputs SET state = 'failed', reason = ?, updated = ? WHERE state = 'pending' AND id IN " + inList(len(chunk)),
			append([]any{reason, now}, anySlice(chunk)...)
	})
}

func (s storage) OutputsForget(ids []int64) error {
	return s.eachOutputs(ids, func(chunk []int64) (string, []any) {
		return "DELETE FROM step_outputs WHERE state = 'pending' AND id IN " + inList(len(chunk)), anySlice(chunk)
	})
}

// eachOutputs runs a statement for the ids, as many as one takes at a time.
func (s storage) eachOutputs(ids []int64, statement func(chunk []int64) (string, []any)) error {
	for chunk := range slices.Chunk(ids, outputsIDs) {
		query, args := statement(chunk)
		if err := retryWrite(func() error {
			_, err := s.engine.Exec(append([]any{query}, args...)...)
			return lockErr(err)
		}); err != nil {
			return err
		}
	}
	return nil
}

const storedFiles = `SELECT e.id AS id, e.path AS path, e.mode AS mode, b.blob_key AS blob_key, b.sha256 AS sha256, b.size AS size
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

// blobsFind are the blobs of the SHA-256 in scope that are ready, those first,
// and those of its repo that unready tells of.
func blobsFind(sess *xorm.Session, scope model.BlobScope, sums []string, unready string, args ...any) ([]*model.Blob, error) {
	var found []*model.Blob
	inScope := ""
	if !scope.AnyRepo {
		inScope = ` AND (b.repo_id = ? OR EXISTS (SELECT 1 FROM file_entries e INNER JOIN file_sets f ON f.id = e.set_id
WHERE e.blob_id = b.id AND f.repo_id = ?))`
	}
	for chunk := range slices.Chunk(sums, outputsIDs) {
		all := anySlice(chunk)
		if !scope.AnyRepo {
			all = append(all, scope.RepoID, scope.RepoID)
		}
		all = append(append(all, scope.RepoID), args...)
		var rows []*model.Blob
		if err := sess.SQL("SELECT b.* FROM blobs b WHERE b.sha256 IN "+inList(len(chunk))+
			" AND ((b.state = 'ready'"+inScope+") OR (b.repo_id = ? AND "+unready+")) ORDER BY b.id", all...).Find(&rows); err != nil {
			return nil, err
		}
		found = append(found, rows...)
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
	return blobsFind(sess, scope, sums, "b.state IN ('pending', 'stored') AND b.created >= ?", since)
}

func (s storage) BlobGet(id int64) (*model.Blob, error) {
	blob := new(model.Blob)
	return blob, wrapGet(s.engine.ID(id).Get(blob))
}

// BlobsCreate gives the blobs their ids.
func (s storage) BlobsCreate(blobs []*model.Blob) error {
	return s.outputsTx(context.Background(), func(sess *xorm.Session) error {
		for _, b := range blobs {
			b.ID = 0
			if _, err := sess.Insert(b); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s storage) BlobsStored(ids []int64) error {
	slices.Sort(ids)
	return s.eachOutputs(ids, func(chunk []int64) (string, []any) {
		return "UPDATE blobs SET state = 'stored' WHERE state = 'pending' AND id IN " + inList(len(chunk)), anySlice(chunk)
	})
}

func (s storage) BlobsAbandon(before int64, limit int) (int64, error) {
	var ids []int64
	if err := s.engine.SQL("SELECT id FROM blobs WHERE state IN ('pending', 'stored') AND created < ? ORDER BY id LIMIT ?",
		before, min(limit, outputsIDs)).Find(&ids); err != nil || len(ids) == 0 {
		return 0, err
	}
	return int64(len(ids)), s.eachOutputs(ids, func(chunk []int64) (string, []any) {
		// one that a set got meanwhile is ready
		return "UPDATE blobs SET state = 'dead' WHERE state IN ('pending', 'stored') AND id IN " + inList(len(chunk)), anySlice(chunk)
	})
}

func (s storage) BlobsDead(limit int) ([]*model.Blob, error) {
	var rows []*model.Blob
	err := s.engine.Where("state = ?", model.BlobDead).Asc("created", "id").Limit(limit).Find(&rows)
	return rows, err
}

func (s storage) BlobForget(id int64) error {
	return retryWrite(func() error {
		err := wrapDelete(s.engine.Where("id = ? AND state = ?", id, model.BlobDead).Delete(new(model.Blob)))
		if errors.Is(err, types.ErrRecordNotExist) {
			return nil
		}
		return err
	})
}

func (s storage) BlobsSize(ctx context.Context) (int64, error) {
	var size int64
	_, err := s.engine.Context(ctx).SQL("SELECT COALESCE(SUM(size), 0) FROM blobs").Get(&size)
	return size, err
}
