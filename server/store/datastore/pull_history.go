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
	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// PullsKept gives the pull requests kept of those of the repo with the numbers,
// without their History.
func (s storage) PullsKept(repoID int64, numbers ...int64) ([]*model.Pull, error) {
	rows := []*model.Pull{}
	if len(numbers) == 0 {
		return rows, nil
	}
	err := s.engine.Where("repo_id = ?", repoID).In("number", numbers).Omit(notListed).Find(&rows)
	return rows, err
}

// unread are the pull requests of the repo that ended since and whose History is
// not of how the forge last told of them, but for those it fails to tell of since
// failed or before.
func unread(repoID, since, failed int64) builder.Cond {
	return builder.And(
		builder.Eq{"repo_id": repoID},
		builder.Gte{"closed_at": since},
		builder.In("state", model.PullClosed, model.PullMerged),
		builder.Expr("history_of < forge_updated_at"),
		builder.Or(builder.Eq{"review_failed_at": 0}, builder.Gt{"review_failed_at": failed}),
	)
}

// PullsHistoryUnread gives the numbers of at most limit pull requests of the repo
// that ended since whose History is to be read at now, the last ended first; none
// the forge fails to tell of since failed or before. All unix seconds.
func (s storage) PullsHistoryUnread(repoID, since, failed, now int64, limit int) ([]int64, error) {
	numbers := []int64{}
	err := s.engine.Table("pulls").Cols("number").Where(unread(repoID, since, failed)).And("review_retry_at <= ?", now).
		Desc("closed_at", "number").Limit(limit).Find(&numbers)
	return numbers, err
}

// PullHistoryNext tells whether any of those of PullsHistoryUnread are left,
// whenever they are to be read, and when the first is.
func (s storage) PullHistoryNext(repoID, since, failed int64) (at int64, left bool, err error) {
	var row struct {
		N  int64 `xorm:"'n'"`
		At int64 `xorm:"'at'"`
	}
	_, err = s.engine.Table("pulls").Select("COUNT(*) AS n, COALESCE(MIN(review_retry_at), 0) AS at").
		Where(unread(repoID, since, failed)).Get(&row)
	return row.At, row.N > 0, err
}

// PullHistoriesDue lists at most limit active repos the History of whose pull
// requests is due to be read at now (unix seconds), the longest due first: none
// of except.
func (s storage) PullHistoriesDue(now int64, except []int64, limit int) ([]int64, error) {
	ids := []int64{}
	q := s.engine.Table("pull_syncs").Select("pull_syncs.repo_id").
		Join("INNER", "repos", "pull_syncs.repo_id = repos.id").
		Where(builder.Eq{"repos.active": true}).
		And("pull_syncs.history_due_at > 0 AND pull_syncs.history_due_at <= ?", now)
	if len(except) > 0 {
		q = q.NotIn("pull_syncs.repo_id", except)
	}
	err := q.OrderBy("pull_syncs.history_due_at, pull_syncs.repo_id").Limit(limit).Find(&ids)
	return ids, err
}

// PullHistorySave stores how a read of the History of pull requests of the repo
// went: sync's HistoryDueAt, and HistoryReadAt unless one is kept. Nothing when
// they were asked for since sync was read, or the repo is gone or of another repo
// of the forge now.
func (s storage) PullHistorySave(repo *model.Repo, sync *model.PullSync) error {
	return retryWrite(func() error {
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			_, err := sess.Exec(`UPDATE pull_syncs SET history_due_at = ?,
history_read_at = CASE WHEN history_read_at = 0 THEN ? ELSE history_read_at END
WHERE repo_id = ? AND history_asks = ?`, sync.HistoryDueAt, sync.HistoryReadAt, repo.ID, sync.HistoryAsks)
			return lockErr(err)
		})
	})
}
