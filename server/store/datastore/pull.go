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

// PullSave stores a pull request not stored yet (Rev 0), or writes over the
// row as it was read, and counts the write: false, with nothing written, when
// the row was written or stored meanwhile, or the repo is gone.
func (s storage) PullSave(pull *model.Pull) (bool, error) {
	row := *pull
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
		err := s.ofRepo(pull.RepoID, func(sess *xorm.Session) error {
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

// PullSyncSave stores how a read of the pull requests of a repo went. It
// tells whether they were asked to be read again since sync was read; they
// are due still then. Nothing is stored of a repo that is gone, nor over a
// later read.
func (s storage) PullSyncSave(sync *model.PullSync) (bool, error) {
	again := false
	err := retryWrite(func() error {
		again = false
		return s.ofRepo(sync.RepoID, func(sess *xorm.Session) error {
			now := new(model.PullSync)
			exist, err := s.forUpdate(sess.Where("repo_id = ?", sync.RepoID)).Get(now)
			if err != nil {
				return lockErr(err)
			}
			if !exist {
				_, err := sess.Insert(sync)
				return wrapInsert(0, err)
			}
			if now.ListSyncedAt > sync.ListSyncedAt {
				return nil
			}
			row := *sync
			if again = now.Asks != sync.Asks; again {
				row.DueAt = now.DueAt
			}
			_, err = sess.Where("repo_id = ?", sync.RepoID).
				Cols("seeded_at", "list_synced_at", "error", "error_at", "due_at").Update(&row)
			return lockErr(err)
		})
	})
	return again, err
}

// PullSyncAsk makes the pull requests of the repo due to be read now; those
// of a repo never read are.
func (s storage) PullSyncAsk(repoID int64) error {
	return retryWrite(func() error {
		_, err := s.engine.Exec("UPDATE pull_syncs SET asks = asks + 1, due_at = 0 WHERE repo_id = ?", repoID)
		return lockErr(err)
	})
}

// PullSyncsDue lists at most limit active repos whose pull requests are due
// to be read at now (unix seconds), the longest due first.
func (s storage) PullSyncsDue(now int64, limit int) ([]int64, error) {
	ids := []int64{}
	err := s.engine.Table("repos").Select("repos.id").
		Join("LEFT", "pull_syncs", "pull_syncs.repo_id = repos.id").
		Where(builder.Eq{"repos.active": true}).
		And("(pull_syncs.due_at IS NULL OR pull_syncs.due_at <= ?)", now).
		OrderBy("COALESCE(pull_syncs.due_at, 0), repos.id").Limit(limit).Find(&ids)
	return ids, err
}

// ofRepo runs write in a transaction that holds the row of the repo, so that
// its deletion waits and then deletes what was written; not at all once the
// repo is gone.
func (s storage) ofRepo(repoID int64, write func(*xorm.Session) error) error {
	sess := s.engine.NewSession()
	defer sess.Close()
	if err := sess.Begin(); err != nil {
		return lockErr(err)
	}
	var id int64
	exist, err := s.forUpdate(sess.Table("repos").Cols("id").Where("id = ?", repoID)).Get(&id)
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
