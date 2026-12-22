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

	"xorm.io/builder"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// PullFind finds the pull request of the repo with the number.
func (s storage) PullFind(repoID, number int64) (*model.Pull, error) {
	pull := new(model.Pull)
	return pull, wrapGet(s.engine.Where("repo_id = ? AND number = ?", repoID, number).Get(pull))
}

// PullsOpen gives the open pull requests of the repo, by number.
func (s storage) PullsOpen(repoID int64) ([]*model.Pull, error) {
	pulls := []*model.Pull{}
	err := s.engine.Where("repo_id = ? AND state = ?", repoID, model.PullOpen).Asc("number").Find(&pulls)
	return pulls, err
}

// PullSave stores a pull request of the repo not stored yet (Rev 0), or writes
// over the row as it was read, and counts the write: false, with nothing
// written, when the row was written or stored meanwhile, or the repo is gone or
// of another repo of the forge now.
func (s storage) PullSave(repo *model.Repo, pull *model.Pull) (bool, error) {
	row := *pull
	row.RepoID = repo.ID
	row.Rev++
	saved := false
	err := retryWrite(func() error {
		saved = false
		if pull.Rev != 0 {
			n, err := s.engine.Where("id = ? AND rev = ?", pull.ID, pull.Rev).AllCols().Omit("id").Update(&row)
			saved = n == 1
			return lockErr(err)
		}
		row.ID = 0
		err := s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			if _, err := sess.Insert(&row); err != nil {
				return wrapInsert(0, err)
			}
			saved = true
			return nil
		})
		if errors.Is(err, types.ErrInsertDuplicateDetected) {
			saved = false
			return nil
		}
		return err
	})
	if err != nil {
		return false, err
	}
	if saved {
		*pull = row
	}
	return saved, nil
}

// PullDelete deletes the row as it was read: false when it was written
// meanwhile.
func (s storage) PullDelete(pull *model.Pull) (bool, error) {
	deleted := false
	err := retryWrite(func() error {
		n, err := s.engine.Where("id = ? AND rev = ?", pull.ID, pull.Rev).Delete(new(model.Pull))
		deleted = n == 1
		return lockErr(err)
	})
	return deleted, err
}

// PullSyncGet tells how far the pull requests of the repo follow its forge.
func (s storage) PullSyncGet(repoID int64) (*model.PullSync, error) {
	sync := new(model.PullSync)
	return sync, wrapGet(s.engine.Where("repo_id = ?", repoID).Get(sync))
}

// PullSyncSave stores how a read of the pull requests of the repo went. It
// tells whether they were asked to be read again since sync was read; they
// are due still then, but for a read that failed. Nothing is stored of a repo that is gone or of another
// repo of the forge now, nor over a later read.
func (s storage) PullSyncSave(repo *model.Repo, sync *model.PullSync) (bool, error) {
	again := false
	err := retryWrite(func() error {
		again = false
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			now := new(model.PullSync)
			exist, err := s.forUpdate(sess.Where("repo_id = ?", repo.ID)).Get(now)
			if err != nil {
				return lockErr(err)
			}
			row := *sync
			row.RepoID = repo.ID
			if !exist {
				_, err := sess.Insert(&row)
				return wrapInsert(0, err)
			}
			if now.TriedAt > sync.TriedAt || now.ListSyncedAt > sync.ListSyncedAt {
				return nil
			}
			if again = now.Asks != sync.Asks; again && sync.ErrorAt == 0 {
				row.DueAt = min(row.DueAt, now.DueAt)
			}
			_, err = sess.Where("repo_id = ?", repo.ID).
				Cols("seeded_at", "list_synced_at", "error", "error_at", "due_at", "tried_at", "calls").Update(&row)
			return lockErr(err)
		})
	})
	return again, err
}

// PullSyncAsk makes the pull requests of the repo due to be read at now, or,
// after a read that failed, once retry seconds passed since: it tells whether
// they are due; those of a repo never read are. The one with the number, unless
// 0, is kept to be asked for by itself.
func (s storage) PullSyncAsk(repoID, number, now, retry int64) (bool, error) {
	due := false
	err := retryWrite(func() error {
		due = false
		return s.ofRepo(repoID, "", func(sess *xorm.Session) error {
			if _, err := sess.Exec(`UPDATE pull_syncs SET asks = asks + 1, due_at = CASE
WHEN error_at = 0 OR tried_at + ? <= ? THEN 0
WHEN due_at > tried_at + ? THEN tried_at + ?
ELSE due_at END WHERE repo_id = ?`, retry, now, retry, retry, repoID); err != nil {
				return lockErr(err)
			}
			waits, err := sess.Table("pull_syncs").Where("repo_id = ? AND due_at > ?", repoID, now).Exist()
			if err != nil {
				return lockErr(err)
			}
			due = !waits
			if number == 0 {
				return nil
			}
			res, err := sess.Exec("UPDATE pull_asks SET asks = asks + 1, asked_at = ? WHERE repo_id = ? AND number = ?", now, repoID, number)
			if err != nil {
				return lockErr(err)
			}
			if n, err := res.RowsAffected(); err != nil || n > 0 {
				return err
			}
			_, err = sess.Insert(&model.PullAsk{RepoID: repoID, Number: number, Asks: 1, AskedAt: now})
			return wrapInsert(0, err)
		})
	})
	return due, err
}

// PullAsks gives the pull requests of the repo to be asked for by themselves,
// the longest waiting first.
func (s storage) PullAsks(repoID int64) ([]*model.PullAsk, error) {
	asks := []*model.PullAsk{}
	err := s.engine.Where("repo_id = ?", repoID).Asc("asked_at", "id").Find(&asks)
	return asks, err
}

// PullAsksDone forgets those as they were read, not one asked for again since.
func (s storage) PullAsksDone(asks []*model.PullAsk) error {
	for _, ask := range asks {
		if err := retryWrite(func() error {
			_, err := s.engine.Where("id = ? AND asks = ?", ask.ID, ask.Asks).Delete(new(model.PullAsk))
			return lockErr(err)
		}); err != nil {
			return err
		}
	}
	return nil
}

// PullSyncsDue lists at most limit active repos whose pull requests are due
// to be read at now (unix seconds), the longest due first: none of except, nor
// of an owner whose token the forge limits then, unless it was never tried.
func (s storage) PullSyncsDue(now int64, except []int64, limit int) ([]int64, error) {
	ids := []int64{}
	q := s.engine.Table("repos").Select("repos.id").
		Join("LEFT", "pull_syncs", "pull_syncs.repo_id = repos.id").
		Join("LEFT", "pull_limits", "pull_limits.user_id = repos.user_id").
		Where(builder.Eq{"repos.active": true}).
		And("COALESCE(pull_syncs.due_at, 0) <= ?", now).
		And("(COALESCE(pull_limits.until, 0) <= ? OR COALESCE(pull_syncs.tried_at, 0) = 0)", now)
	if len(except) > 0 {
		q = q.NotIn("repos.id", except)
	}
	err := q.OrderBy("COALESCE(pull_syncs.due_at, 0), repos.id").Limit(limit).Find(&ids)
	return ids, err
}

// PullSyncCalls sums the calls the last read took of each active repo of the
// user but one, one for a repo never read.
func (s storage) PullSyncCalls(userID, exceptRepoID int64) (int64, error) {
	var calls int64
	_, err := s.engine.Table("repos").
		Select("COALESCE(SUM(CASE WHEN pull_syncs.calls > 1 THEN pull_syncs.calls ELSE 1 END), 0)").
		Join("LEFT", "pull_syncs", "pull_syncs.repo_id = repos.id").
		Where(builder.Eq{"repos.active": true, "repos.user_id": userID}).And("repos.id <> ?", exceptRepoID).
		Get(&calls)
	return calls, err
}

// PullSyncsBehind counts the active repos whose open pull requests were not
// read whole since (unix seconds).
func (s storage) PullSyncsBehind(since int64) (int64, error) {
	return s.engine.Table("repos").
		Join("LEFT", "pull_syncs", "pull_syncs.repo_id = repos.id").
		Where(builder.Eq{"repos.active": true}).And("COALESCE(pull_syncs.list_synced_at, 0) < ?", since).
		Count()
}

// PullLimit tells until when the forge takes no calls with the token of the
// user, 0 when it does.
func (s storage) PullLimit(userID int64) (int64, error) {
	limit := new(model.PullLimit)
	_, err := s.engine.Where("user_id = ?", userID).Get(limit)
	return limit.Until, err
}

// PullLimitSave keeps that the forge takes no calls with the token of the user
// until then, unless it is known not to for longer.
func (s storage) PullLimitSave(userID, until int64) error {
	return retryWrite(func() error {
		if _, err := s.engine.Exec("UPDATE pull_limits SET until = ? WHERE user_id = ? AND until < ?", until, userID, until); err != nil {
			return lockErr(err)
		}
		if exist, err := s.engine.Where("user_id = ?", userID).Exist(new(model.PullLimit)); err != nil || exist {
			return lockErr(err)
		}
		_, err := s.engine.Insert(&model.PullLimit{UserID: userID, Until: until})
		return wrapInsert(0, err)
	})
}

// deletePulls deletes what is kept of the pull requests of the repo.
func deletePulls(sess *xorm.Session, repoID int64) error {
	for _, bean := range []any{new(model.Pull), new(model.PullSync), new(model.PullAsk)} {
		if _, err := sess.Where("repo_id = ?", repoID).Delete(bean); err != nil {
			return err
		}
	}
	return nil
}

// ofRepo runs write in a transaction that holds the row of the repo, so that
// its deletion waits and then deletes what was written; not at all once the
// repo is gone, or, unless empty, its forge id is another than of. Read
// committed: the first rows of two repos do not wait for each other.
func (s storage) ofRepo(repoID int64, of model.ForgeRemoteID, write func(*xorm.Session) error) error {
	sess := s.engine.NewSession()
	defer sess.Close()
	if err := sess.BeginTx(s.claimTxOptions()); err != nil {
		return lockErr(err)
	}
	q := sess.Table("repos").Cols("id").Where("id = ?", repoID)
	if of != "" {
		q = q.And("forge_remote_id = ?", of)
	}
	var id int64
	exist, err := s.forUpdate(q).Get(&id)
	if err != nil {
		return lockErr(err)
	}
	if !exist {
		return nil
	}
	if err := write(sess); err != nil {
		return err
	}
	return lockErr(sess.Commit())
}

// forUpdate locks the rows q reads, where the database locks rows.
func (s storage) forUpdate(q *xorm.Session) *xorm.Session {
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL, schemas.POSTGRES:
		return q.ForUpdate()
	default: // sqlite: one write at a time
		return q
	}
}
