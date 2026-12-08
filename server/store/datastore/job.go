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
	"errors"
	"strings"

	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// The columns a failed job queued again takes from the new one.
var jobRequeueCols = []string{"payload", "state", "run_at", "attempts", "error", "updated"}

// JobEnqueue stores a job unless one of its kind and key is stored
// already: false then. One that failed is queued again with it instead,
// its attempts counted anew: true.
func (s storage) JobEnqueue(job *model.Job) (bool, error) {
	created := false
	err := retryWrite(func() error {
		job.ID = 0
		_, err := s.engine.Insert(job)
		if err == nil {
			created = true
			return nil
		}
		if !errors.Is(wrapInsert(0, err), types.ErrInsertDuplicateDetected) {
			return lockErr(err)
		}
		requeued, err := s.engine.
			Where("kind = ? AND job_key = ? AND state = ?", job.Kind, job.Key, model.JobFailed).
			Cols(jobRequeueCols...).Update(&model.Job{
			Payload: job.Payload, State: job.State, RunAt: job.RunAt, Updated: job.Updated,
		})
		created = requeued == 1
		return lockErr(err)
	})
	return created, err
}

// JobsClaim takes at most limit jobs of kinds due at now (unix
// milliseconds), pending ones whose turn came and running ones whose lease
// expired, the earliest first, leasing them until; each counts an attempt.
// Rows another server is taking meanwhile are skipped, not waited for.
func (s storage) JobsClaim(kinds []string, now, until int64, limit int) ([]*model.Job, error) {
	if len(kinds) == 0 || limit <= 0 {
		return nil, nil
	}
	var claimed []*model.Job
	err := retryWrite(func() error {
		claimed = claimed[:0]
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}

		query := "SELECT id FROM jobs WHERE state IN (?, ?) AND run_at <= ? AND kind IN (?" +
			strings.Repeat(", ?", len(kinds)-1) + ") ORDER BY run_at, id LIMIT ?"
		args := []any{model.JobPending, model.JobRunning, now}
		for _, kind := range kinds {
			args = append(args, kind)
		}
		args = append(args, limit)
		switch s.engine.Dialect().URI().DBType {
		case schemas.MYSQL, schemas.POSTGRES:
			// two servers take different jobs at once, neither waiting
			query += " FOR UPDATE SKIP LOCKED"
		default: // sqlite: one write at a time; the update below checks
		}
		var ids []int64
		if err := sess.SQL(query, args...).Find(&ids); err != nil {
			return lockErr(err)
		}
		if len(ids) == 0 {
			return lockErr(sess.Commit())
		}
		var due []*model.Job
		if err := sess.In("id", ids).Asc("run_at", "id").Find(&due); err != nil {
			return lockErr(err)
		}
		for _, job := range due {
			// as listed: another took it since only where rows are not locked
			res, err := sess.Exec(`UPDATE jobs SET state = ?, run_at = ?, attempts = attempts + 1, updated = ?
WHERE id = ? AND state = ? AND run_at = ? AND attempts = ?`,
				model.JobRunning, until, now, job.ID, job.State, job.RunAt, job.Attempts)
			if err != nil {
				return lockErr(err)
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				continue
			}
			job.State = model.JobRunning
			job.RunAt = until
			job.Attempts++
			job.Updated = now
			claimed = append(claimed, job)
		}
		return lockErr(sess.Commit())
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// jobHeld runs an update of a running job as its attempt holds it: false
// if the lease was lost, another attempt taking the job.
func (s storage) jobHeld(update func() (int64, error)) (bool, error) {
	held := false
	err := retryWrite(func() error {
		n, err := update()
		held = n == 1
		return lockErr(err)
	})
	return held, err
}

// JobDone deletes the job its attempt ran: false if the lease was lost.
func (s storage) JobDone(job *model.Job) (bool, error) {
	return s.jobHeld(func() (int64, error) {
		return s.engine.Where("id = ? AND state = ? AND attempts = ?", job.ID, model.JobRunning, job.Attempts).
			Delete(new(model.Job))
	})
}

// JobRetry puts the job its attempt ran back to wait until runAt (unix
// milliseconds), with why it failed: false if the lease was lost.
func (s storage) JobRetry(job *model.Job, runAt, now int64, reason string) (bool, error) {
	return s.jobSettle(job, model.JobPending, runAt, now, reason)
}

// JobFail gives up the job its attempt ran, with why: false if the lease
// was lost.
func (s storage) JobFail(job *model.Job, now int64, reason string) (bool, error) {
	return s.jobSettle(job, model.JobFailed, now, now, reason)
}

func (s storage) jobSettle(job *model.Job, state model.JobState, runAt, now int64, reason string) (bool, error) {
	held, err := s.jobHeld(func() (int64, error) {
		return s.engine.Where("id = ? AND state = ? AND attempts = ?", job.ID, model.JobRunning, job.Attempts).
			Cols("state", "run_at", "error", "updated").
			Update(&model.Job{State: state, RunAt: runAt, Error: reason, Updated: now})
	})
	if held {
		job.State, job.RunAt, job.Error, job.Updated = state, runAt, reason, now
	}
	return held, err
}

// JobExtend leases the job its attempt runs until (unix milliseconds):
// false if the lease was lost.
func (s storage) JobExtend(job *model.Job, until, now int64) (bool, error) {
	held, err := s.jobHeld(func() (int64, error) {
		return s.engine.Where("id = ? AND state = ? AND attempts = ?", job.ID, model.JobRunning, job.Attempts).
			Cols("run_at", "updated").Update(&model.Job{RunAt: until, Updated: now})
	})
	if held {
		job.RunAt, job.Updated = until, now
	}
	return held, err
}

// JobsPurge deletes at most limit jobs failed before (unix milliseconds),
// telling how many.
func (s storage) JobsPurge(before int64, limit int) (int64, error) {
	var ids []int64
	if err := s.engine.Table("jobs").Cols("id").
		Where("state = ? AND updated < ?", model.JobFailed, before).
		Asc("id").Limit(limit).Find(&ids); err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	var n int64
	err := retryWrite(func() error {
		var err error
		n, err = s.engine.In("id", ids).And("state = ?", model.JobFailed).Delete(new(model.Job))
		return lockErr(err)
	})
	return n, err
}

// JobsCount tells how many jobs of each state are stored, for the metrics.
func (s storage) JobsCount() (map[model.JobState]int64, error) {
	var rows []struct {
		State model.JobState `xorm:"'state'"`
		N     int64          `xorm:"'n'"`
	}
	if err := s.engine.Table("jobs").Select("state, COUNT(*) AS n").GroupBy("state").Find(&rows); err != nil {
		return nil, err
	}
	counts := make(map[model.JobState]int64, len(rows))
	for _, r := range rows {
		counts[r.State] = r.N
	}
	return counts, nil
}
