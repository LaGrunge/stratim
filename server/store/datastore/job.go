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
	"database/sql"
	"errors"
	"slices"
	"strings"

	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// The columns a failed job queued again takes from the new one: its
// failures counted anew, its attempts not, which stay a fencing token.
var jobRequeueCols = []string{"job_key", "payload", "state", "run_at", "failures", "error", "updated"}

// JobEnqueue stores a job unless one of its kind and key is stored
// already: false then. One that failed is queued again with it instead,
// its failures counted anew: true.
func (s storage) JobEnqueue(job *model.Job) (bool, error) {
	job.KeyHash = model.JobKeyHash(job.Key)
	created := false
	err := retryWrite(func() error {
		created = false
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
			Where("kind = ? AND key_hash = ? AND state = ?", job.Kind, job.KeyHash, model.JobFailed).
			Cols(jobRequeueCols...).Update(&model.Job{
			Key: job.Key, Payload: job.Payload, State: job.State, RunAt: job.RunAt, Updated: job.Updated,
		})
		if err != nil {
			return lockErr(err)
		}
		if requeued == 1 {
			created = true
			return nil
		}
		// stored and not failed, unless deleted since the insert: done or
		// purged meanwhile, it is queued anew
		exist, err := s.engine.Where("kind = ? AND key_hash = ?", job.Kind, job.KeyHash).Exist(new(model.Job))
		if err != nil {
			return lockErr(err)
		}
		if !exist {
			return types.ErrInsertDuplicateDetected
		}
		return nil
	})
	return created, err
}

// claimTxOptions are the options of the transaction of a claim: on MariaDB
// read committed, as Postgres is by default, so that the scan locks no
// gaps (two claims would deadlock inserting their leases into them, and
// enqueues wait) and lets go of the rows it does not take.
func (s storage) claimTxOptions() *sql.TxOptions {
	if s.engine.Dialect().URI().DBType == schemas.MYSQL {
		return &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	}
	return nil
}

// JobsClaim takes at most limit jobs of kinds due at now (unix
// milliseconds), pending ones whose turn came first, then running ones
// whose lease expired, or those first with expiredFirst, the earliest first,
// leasing them until; each counts an attempt, and a lease expired a failure.
// Rows another server is taking meanwhile are skipped, not waited for.
func (s storage) JobsClaim(kinds []string, now, until int64, limit int, expiredFirst bool) ([]*model.Job, error) {
	if len(kinds) == 0 || limit <= 0 {
		return nil, nil
	}
	states := []model.JobState{model.JobPending, model.JobRunning}
	if expiredFirst {
		slices.Reverse(states)
	}
	var claimed []*model.Job
	err := retryWrite(func() error {
		claimed = claimed[:0]
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		// a state at a time: the rows come in the order of the index on
		// (state, run_at), no sort before the limit, and only those taken
		// are locked
		for _, state := range states {
			if len(claimed) == limit {
				break
			}
			taken, err := s.claimState(sess, state, kinds, now, until, limit-len(claimed))
			if err != nil {
				return err
			}
			claimed = append(claimed, taken...)
		}
		return lockErr(sess.Commit())
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// claimState takes at most limit jobs of the state and kinds due at now.
func (s storage) claimState(sess *xorm.Session, state model.JobState, kinds []string, now, until int64, limit int) ([]*model.Job, error) {
	query := "SELECT id FROM jobs WHERE state = ? AND run_at <= ? AND kind IN (?" +
		strings.Repeat(", ?", len(kinds)-1) + ") ORDER BY run_at, id LIMIT ?"
	args := []any{state, now}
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
		return nil, lockErr(err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var due []*model.Job
	if err := sess.In("id", ids).Asc("run_at", "id").Find(&due); err != nil {
		return nil, lockErr(err)
	}
	// a running job due lost its lease: the run that held it failed
	failed := 0
	if state == model.JobRunning {
		failed = 1
	}
	claimed := make([]*model.Job, 0, len(due))
	for _, job := range due {
		// as listed: another took it since only where rows are not locked
		res, err := sess.Exec(`UPDATE jobs SET state = ?, run_at = ?, attempts = attempts + 1, failures = failures + ?, updated = ?
WHERE id = ? AND state = ? AND run_at = ? AND attempts = ?`,
			model.JobRunning, until, failed, now, job.ID, job.State, job.RunAt, job.Attempts)
		if err != nil {
			return nil, lockErr(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, lockErr(err)
		}
		if n != 1 {
			continue
		}
		job.State = model.JobRunning
		job.RunAt = until
		job.Attempts++
		job.Failures += failed
		job.Updated = now
		claimed = append(claimed, job)
	}
	return claimed, nil
}

// jobHeld runs an update of a running job as its attempt holds it: false
// if the lease was lost, another attempt taking the job.
func (s storage) jobHeld(ctx context.Context, update func() (int64, error)) (bool, error) {
	held := false
	err := retryWriteCtx(ctx, func() error {
		n, err := update()
		held = n == 1
		return lockErr(err)
	})
	return held, err
}

// JobRenew leases the job its attempt runs until then (unix milliseconds):
// false if the lease was lost. It is given up once ctx is done.
func (s storage) JobRenew(ctx context.Context, job *model.Job, until int64) (bool, error) {
	held, err := s.jobHeld(ctx, func() (int64, error) {
		return s.engine.Context(ctx).Where("id = ? AND state = ? AND attempts = ?", job.ID, model.JobRunning, job.Attempts).
			Cols("run_at").Update(&model.Job{RunAt: until})
	})
	if held {
		job.RunAt = until
	}
	return held, err
}

// JobDone deletes the job its attempt ran: false if the lease was lost.
func (s storage) JobDone(job *model.Job) (bool, error) {
	return s.jobHeld(context.Background(), func() (int64, error) {
		return s.engine.Where("id = ? AND state = ? AND attempts = ?", job.ID, model.JobRunning, job.Attempts).
			Delete(new(model.Job))
	})
}

// JobRetry puts the job its attempt ran back to wait until runAt (unix
// milliseconds), with its failures and why it failed: false if the lease
// was lost.
func (s storage) JobRetry(job *model.Job, runAt, now int64, failures int, reason string) (bool, error) {
	return s.jobSettle(job, model.JobPending, runAt, now, failures, reason)
}

// JobFail gives up the job its attempt ran, with its failures and why:
// false if the lease was lost.
func (s storage) JobFail(job *model.Job, now int64, failures int, reason string) (bool, error) {
	return s.jobSettle(job, model.JobFailed, now, now, failures, reason)
}

func (s storage) jobSettle(job *model.Job, state model.JobState, runAt, now int64, failures int, reason string) (bool, error) {
	held, err := s.jobHeld(context.Background(), func() (int64, error) {
		return s.engine.Where("id = ? AND state = ? AND attempts = ?", job.ID, model.JobRunning, job.Attempts).
			Cols("state", "run_at", "failures", "error", "updated").
			Update(&model.Job{State: state, RunAt: runAt, Failures: failures, Error: reason, Updated: now})
	})
	if held {
		job.State, job.RunAt, job.Failures, job.Error, job.Updated = state, runAt, failures, reason, now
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

// JobsOfKind gives the jobs of the kind not given up, without their payloads.
func (s storage) JobsOfKind(kind string) ([]*model.Job, error) {
	jobs := []*model.Job{}
	err := s.engine.Omit("payload", "error").Where("kind = ? AND state <> ?", kind, model.JobFailed).Asc("id").Find(&jobs)
	return jobs, err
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
