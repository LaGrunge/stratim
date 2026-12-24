// Copyright 2021 Woodpecker Authors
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
	"cmp"
	"context"
	"errors"
	"slices"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Maximum number of records to store in one PostgreSQL statement.
// Too large a value results in `pq: got XX parameters but PostgreSQL only supports 65535 parameters`.
const pgBatchSize = 1000

// logOf are the lines of the log of the attempt of the step: those of a first
// one in a table of their own, that names no attempt.
func logOf(sess *xorm.Session, step *model.Step) *xorm.Session {
	if step.Attempt <= 1 {
		return sess.Table(new(model.LogEntry)).Where("step_id = ?", step.ID)
	}
	return sess.Table(new(model.LogEntryRetried)).Where("step_id = ? AND attempt = ?", step.ID, step.Attempt)
}

// LogFind returns the log entries of a step in the order the agent produced
// them, which is the order their line numbers carry.
func (s storage) LogFind(ctx context.Context, step *model.Step) ([]*model.LogEntry, error) {
	var logEntries []*model.LogEntry
	return logEntries, logOf(s.engine.Context(ctx), step).Asc("line").Find(&logEntries)
}

// LogStream sizes logStreamPage lines per query and loads their data in
// batches of at most logStreamBatchBytes; a single longer line is loaded alone.
// LogStreamFrom starts with pages of logStreamFirstPage lines and doubles
// them up to logStreamPage, so a window of a few lines loads about those.
const (
	logStreamPage       = 1000
	logStreamFirstPage  = 64
	logStreamBatchBytes = 8 << 20
)

// logLineSize is a line of a step's log and the size of its data.
type logLineSize struct {
	Line int   `xorm:"'line'"`
	Size int64 `xorm:"'data_size'"`
}

// LogStream reads the step's log entries in line order up to the last line
// stored when it starts, so a running step's log ends at that snapshot. It
// pages over the lines' sizes and loads their data in batches of at most
// logStreamBatchBytes, so neither a long log nor long lines are loaded whole,
// and no query stays open while fn runs.
//
// On MariaDB the sizing query reads the blobs as well, so a long line is read
// twice; accepted, as production keeps logs in files. A LogDelete while the
// stream runs ends it early, without an error.
func (s storage) LogStream(ctx context.Context, step *model.Step, fn func(*model.LogEntry) error) error {
	return s.logStream(ctx, step, 0, fn, logStreamPage, logStreamPage, logStreamBatchBytes, nil)
}

// LogStreamFrom is LogStream from the line from on; the pages start there and
// grow from logStreamFirstPage lines.
func (s storage) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	return s.logStream(ctx, step, from, fn, logStreamFirstPage, logStreamPage, logStreamBatchBytes, nil)
}

// LogLastLine gives the step's last line from the index of the lines, -1
// when it has none.
func (s storage) LogLastLine(ctx context.Context, step *model.Step) (int, error) {
	top := new(model.LogEntry)
	has, err := logOf(s.engine.Context(ctx), step).Cols("line").Desc("line").Get(top)
	if err != nil || !has {
		return -1, err
	}
	return top.Line, nil
}

// logTotals are the last line of a step's log and the size of its data.
type logTotals struct {
	Last int   `xorm:"'last_line'"`
	Size int64 `xorm:"'data_size'"`
}

// LogMeta tells the lines of the step's log, the size of their data and
// the time of the last of them, without loading the data.
func (s storage) LogMeta(ctx context.Context, step *model.Step) (service_log.Meta, error) {
	var totals logTotals
	has, err := logOf(s.engine.Context(ctx), step).
		Select("COALESCE(MAX(line), -1) AS last_line, COALESCE(SUM(LENGTH(data)), 0) AS data_size").
		Get(&totals)
	if err != nil || !has || totals.Last < 0 {
		return service_log.Meta{}, err
	}
	last := new(model.LogEntry)
	if _, err := logOf(s.engine.Context(ctx), step).Cols("time").And("line = ?", totals.Last).Get(last); err != nil {
		return service_log.Meta{}, err
	}
	return service_log.Meta{Lines: totals.Last + 1, Bytes: totals.Size, Time: last.Time}, nil
}

// logStream is LogStreamFrom with its page and batch sizes: pages of
// firstPage lines, doubled up to pageLines; onBatch, if set, sees the first
// and last line of each batch before it is loaded.
func (s storage) logStream(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error,
	firstPage, pageLines int, batchBytes int64, onBatch func(first, last int),
) error {
	top, err := s.LogLastLine(ctx, step)
	if err != nil || top < from {
		return err
	}

	sizes := make([]logLineSize, 0, pageLines)
	var batch []*model.LogEntry
	last := from - 1
	for page := firstPage; ; page = min(page<<1, pageLines) {
		sizes = sizes[:0]
		err := logOf(s.engine.Context(ctx), step).
			Select("line, COALESCE(LENGTH(data), 0) AS data_size").
			And("line > ? AND line <= ?", last, top).
			Asc("line").Limit(page).Find(&sizes)
		if err != nil {
			return err
		}

		for start := 0; start < len(sizes); {
			end, total := start+1, sizes[start].Size
			for end < len(sizes) && total+sizes[end].Size <= batchBytes {
				total += sizes[end].Size
				end++
			}
			from, to := sizes[start].Line, sizes[end-1].Line
			if onBatch != nil {
				onBatch(from, to)
			}
			batch = batch[:0]
			err := logOf(s.engine.Context(ctx), step).
				And("line >= ? AND line <= ?", from, to).
				Asc("line").Find(&batch)
			if err != nil {
				return err
			}
			for _, entry := range batch {
				if err := fn(entry); err != nil {
					return err
				}
			}
			start = end
		}

		if len(sizes) < page {
			return nil
		}
		last = sizes[len(sizes)-1].Line
	}
}

// LogAppend stores the entries a part at a time, each whole or not at all. It
// stops at a part that fails, so that no lines are missing before others: the
// entries are sent again then. Lines that are stored already stay as they are.
func (s storage) LogAppend(ctx context.Context, step *model.Step, logEntries []*model.LogEntry) error {
	for part := range slices.Chunk(logEntries, pgBatchSize) {
		for {
			err := s.logInsert(ctx, step, part)
			if err == nil {
				break
			}
			if !errors.Is(err, types.ErrInsertDuplicateDetected) {
				return err
			}
			missing, findErr := s.logMissing(ctx, step, part)
			if findErr != nil {
				return findErr
			}
			if len(missing) == 0 {
				break
			}
			if len(missing) == len(part) {
				return err // nothing is there that it could be a duplicate of
			}
			part = missing
		}
	}
	return nil
}

func (s storage) logInsert(ctx context.Context, step *model.Step, entries []*model.LogEntry) error {
	var rows any = entries
	if step.Attempt > 1 {
		rows = retriedEntries(entries, step.Attempt)
	}
	return wrapInsert(s.engine.Context(ctx).Insert(rows))
}

// logMissing gives those of the entries, by their lines, that are not stored, each
// line once.
func (s storage) logMissing(ctx context.Context, step *model.Step, entries []*model.LogEntry) ([]*model.LogEntry, error) {
	entries = slices.SortedStableFunc(slices.Values(entries), func(a, b *model.LogEntry) int { return cmp.Compare(a.Line, b.Line) })
	var stored []int
	if err := logOf(s.engine.Context(ctx), step).Cols("line").
		And("line >= ? AND line <= ?", entries[0].Line, entries[len(entries)-1].Line).Find(&stored); err != nil {
		return nil, err
	}
	there := make(map[int]bool, len(stored))
	for _, line := range stored {
		there[line] = true
	}
	return slices.DeleteFunc(entries, func(e *model.LogEntry) bool {
		stored := there[e.Line]
		there[e.Line] = true
		return stored
	}), nil
}

func retriedEntries(entries []*model.LogEntry, attempt int) []*model.LogEntryRetried {
	retried := make([]*model.LogEntryRetried, 0, len(entries))
	for _, e := range entries {
		retried = append(retried, &model.LogEntryRetried{
			StepID: e.StepID, Attempt: attempt, Line: e.Line, Time: e.Time, Data: e.Data, Type: e.Type,
		})
	}
	return retried
}

// LogDelete deletes the log of the attempt of the step.
func (s storage) LogDelete(ctx context.Context, step *model.Step) error {
	return retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		var bean any = new(model.LogEntry)
		if step.Attempt > 1 {
			bean = new(model.LogEntryRetried)
		}
		return wrapUpdate(logOf(sess, step).Delete(bean))
	})
}

// LogKept tells which lines of the log there are.
func (s storage) LogKept(ctx context.Context, step *model.Step) (service_log.Kept, error) {
	return keptLines(logOf(s.engine.Context(ctx), step))
}

func keptLines(sess *xorm.Session) (service_log.Kept, error) {
	var row struct {
		First int `xorm:"'first_line'"`
		Last  int `xorm:"'last_line'"`
		Count int `xorm:"'line_count'"`
	}
	_, err := sess.Select("COALESCE(MIN(line), -1) AS first_line, COALESCE(MAX(line), -1) AS last_line, COUNT(*) AS line_count").Get(&row)
	return service_log.Kept{First: row.First, Last: row.Last, Count: row.Count}, err
}

// logEraseLines are the lines one transaction erases.
const logEraseLines = 10_000

var errOtherLines = errors.New("the log has other lines")

// LogErase deletes the lines, a part at a time. Between those that are missing
// some may have been stored since: such a log is deleted in one transaction, and
// not at all if there are more lines than were kept.
func (s storage) LogErase(ctx context.Context, step *model.Step, kept service_log.Kept) (bool, error) {
	if kept.Count == kept.Last-kept.First+1 {
		for from := kept.First; kept.Count > 0 && from <= kept.Last; from += logEraseLines {
			if err := s.logEraseRange(ctx, step, from, min(from+logEraseLines-1, kept.Last), -1); err != nil {
				return false, err
			}
		}
	} else {
		err := s.logEraseRange(ctx, step, kept.First, kept.Last, kept.Count)
		if errors.Is(err, errOtherLines) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	last, err := s.LogLastLine(ctx, step)
	return err == nil && last < 0, err
}

// logEraseRange deletes the lines from the one to the other, errOtherLines and
// none if they are not as many as count, unless that is negative.
func (s storage) logEraseRange(ctx context.Context, step *model.Step, from, to, count int) error {
	return retryWriteCtx(ctx, func() error {
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		var bean any = new(model.LogEntry)
		if step.Attempt > 1 {
			bean = new(model.LogEntryRetried)
		}
		deleted, err := logOf(sess, step).And("line >= ? AND line <= ?", from, to).Delete(bean)
		if err != nil {
			return lockErr(err)
		}
		if count >= 0 && deleted != int64(count) {
			return errOtherLines
		}
		return lockErr(sess.Commit())
	})
}

// logDelete deletes the logs of all the attempts of the step.
func logDelete(sess *xorm.Session, stepID int64) error {
	if err := wrapUpdate(sess.Where("step_id = ?", stepID).Delete(new(model.LogEntryRetried))); err != nil {
		return err
	}
	return wrapUpdate(sess.Where("step_id = ?", stepID).Delete(new(model.LogEntry)))
}

func (s storage) StepFinished(_ context.Context, _ *model.Step) error { return nil }
