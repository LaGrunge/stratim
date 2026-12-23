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
	"fmt"
	"slices"

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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

// unread are the pull requests of the repo that ended whose History is to be read,
// see model.Pull.HistoryUnread.
func unread(of *model.PullHistoryQuery) builder.Cond {
	return builder.And(
		builder.Eq{"repo_id": of.RepoID},
		builder.Gte{"closed_at": of.Since},
		builder.In("state", model.PullClosed, model.PullMerged),
		builder.Expr("(history_of < forge_updated_at OR history_version < ?)", model.PullHistoryVersion),
		builder.Expr("(review_failed_at = 0 OR review_failed_at > ? OR review_tries < ?)", of.FailedBy, of.Tries),
		builder.Expr("(review_asked_at <= ? OR review_asked_at < review_read_at)", of.AskedBy),
	)
}

// PullsHistoryUnread gives at most limit pull requests whose History is to be
// read at now (unix seconds), their Number and ReviewFailedAt and nothing else:
// those the forge did not fail to tell of before the others, the last ended first.
func (s storage) PullsHistoryUnread(of *model.PullHistoryQuery, now int64, limit int) ([]*model.Pull, error) {
	rows := []*model.Pull{}
	err := s.engine.Cols("number", "review_failed_at").Where(unread(of)).And("review_retry_at <= ?", now).
		OrderBy("CASE WHEN review_failed_at = 0 THEN 0 ELSE 1 END, closed_at DESC, number DESC").Limit(limit).Find(&rows)
	return rows, err
}

// PullHistoryNext tells whether any of those are left, whenever they are to be
// read, and when the first is.
func (s storage) PullHistoryNext(of *model.PullHistoryQuery) (at int64, left bool, err error) {
	var row struct {
		N  int64 `xorm:"'n'"`
		At int64 `xorm:"'at'"`
	}
	_, err = s.engine.Table("pulls").Select("COUNT(*) AS n, COALESCE(MIN(review_retry_at), 0) AS at").Where(unread(of)).Get(&row)
	return row.At, row.N > 0, err
}

// PullHistoryProbe gives the number of the pull request of the repo whose review
// the forge last told, or of any of those of PullsHistoryUnread, but not of
// except: one to ask for to know whether the forge tells of any. 0 for none.
func (s storage) PullHistoryProbe(of *model.PullHistoryQuery, except int64) (int64, error) {
	var number int64
	exist, err := s.engine.Table("pulls").Cols("number").
		Where("repo_id = ? AND number <> ? AND review_of <> 0 AND review_failed_at = 0", of.RepoID, except).
		Desc("review_read_at", "number").Limit(1).Get(&number)
	if err != nil || exist {
		return number, err
	}
	_, err = s.engine.Table("pulls").Cols("number").Where(unread(of)).And("number <> ? AND review_failed_at = 0", except).
		Asc("closed_at", "number").Limit(1).Get(&number)
	return number, err
}

// PullsReopened tells whether any pull request of the repo that ended is open
// again since then (unix seconds), or was seen as open for the first time since,
// made before.
func (s storage) PullsReopened(repoID, since int64) (bool, error) {
	return s.engine.Table("pulls").
		Where("repo_id = ? AND (reopened_at >= ? OR state = ? AND open_since > ? AND created_at < ?)", repoID, since, model.PullOpen, since, since).Exist()
}

// PullHistorySync tells how far the pull requests of the repo that ended are
// known: not at all when nothing is kept.
func (s storage) PullHistorySync(repoID int64) (*model.PullHistorySync, error) {
	sync := new(model.PullHistorySync)
	if err := wrapGet(s.engine.Where("repo_id = ?", repoID).Get(sync)); err != nil && !errors.Is(err, types.ErrRecordNotExist) {
		return nil, err
	}
	sync.RepoID = repoID
	return sync, nil
}

// PullHistorySyncs tells that of repos at once: none of a repo of which nothing is
// kept.
func (s storage) PullHistorySyncs(repoIDs []int64) ([]*model.PullHistorySync, error) {
	syncs := []*model.PullHistorySync{}
	if len(repoIDs) == 0 {
		return syncs, nil
	}
	err := s.engine.In("repo_id", repoIDs).Find(&syncs)
	return syncs, err
}

// PullHistorySyncSave stores that. Nothing is stored of a repo that is gone or of
// another repo of the forge now.
func (s storage) PullHistorySyncSave(repo *model.Repo, sync *model.PullHistorySync) error {
	return retryWrite(func() error {
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			row := *sync
			row.RepoID = repo.ID
			exist, err := sess.Where("repo_id = ?", repo.ID).Exist(new(model.PullHistorySync))
			if err != nil {
				return lockErr(err)
			}
			if !exist {
				_, err := sess.Insert(&row)
				return wrapInsert(0, err)
			}
			_, err = sess.Where("repo_id = ?", repo.ID).AllCols().Omit("repo_id").Update(&row)
			return lockErr(err)
		})
	})
}

// historyDue are the active repos, joined with pull_syncs and pull_history_syncs,
// whose pull requests that ended are to be read: once the open ones were, and
// again after these were not for long.
func historyDue(now int64) builder.Cond {
	return builder.And(
		builder.Eq{"repos.active": true},
		builder.Gt{"pull_syncs.seeded_at": 0},
		builder.Expr(`(COALESCE(pull_history_syncs.due_at, 0) <= ?
OR pull_history_syncs.began_at = 0 AND pull_history_syncs.listed_at < pull_syncs.resumed_at)`, now),
	)
}

func (s storage) historyRepos() *xorm.Session {
	return s.engine.Table("repos").
		Join("INNER", "pull_syncs", "pull_syncs.repo_id = repos.id").
		Join("LEFT", "pull_history_syncs", "pull_history_syncs.repo_id = repos.id")
}

// PullHistoriesDue lists at most limit active repos whose pull requests that ended
// are to be read at now (unix seconds), the longest due first: one of each user
// that may be read, none of the users of except.
func (s storage) PullHistoriesDue(now int64, except []int64, limit int) ([]int64, error) {
	var due []struct {
		ID     int64 `xorm:"'id'"`
		UserID int64 `xorm:"'user_id'"`
	}
	q := s.historyRepos().Select("repos.id, repos.user_id").
		Join("LEFT", "pull_limits", "pull_limits.user_id = repos.user_id").
		Where(historyDue(now)).And("COALESCE(pull_limits.history_until, 0) <= ?", now)
	if len(except) > 0 {
		q = q.And(builder.NotIn("repos.user_id", builder.Select("user_id").From("repos").Where(builder.In("id", except))))
	}
	if err := q.OrderBy("COALESCE(pull_history_syncs.due_at, 0), repos.id").Find(&due); err != nil {
		return nil, err
	}
	ids, users := []int64{}, []int64{}
	for _, repo := range due {
		if len(ids) == limit {
			break
		}
		if !slices.Contains(users, repo.UserID) {
			ids, users = append(ids, repo.ID), append(users, repo.UserID)
		}
	}
	return ids, nil
}

// PullHistoriesBehind counts the active repos whose pull requests that ended are
// not all known, or last were at late (unix seconds) or before, and tells since when the read of those of a repo that is the
// longest due at now (unix seconds) is, 0 when none is.
func (s storage) PullHistoriesBehind(now, late int64) (n, since int64, err error) {
	var row struct {
		N     int64 `xorm:"'n'"`
		Since int64 `xorm:"'since'"`
	}
	_, err = s.historyRepos().Select(fmt.Sprintf(`COALESCE(SUM(CASE WHEN COALESCE(pull_history_syncs.read_at, 0) = 0 OR pull_history_syncs.read_at <= %d OR pull_history_syncs.read_at < pull_syncs.resumed_at THEN 1 ELSE 0 END), 0) AS n,
COALESCE(MIN(CASE WHEN COALESCE(pull_history_syncs.due_at, 0) = 0 THEN pull_syncs.seeded_at WHEN pull_history_syncs.due_at <= %d THEN pull_history_syncs.due_at END), 0) AS since`, late, now)).
		Where(builder.Eq{"repos.active": true}).And("pull_syncs.seeded_at > 0").Get(&row)
	return row.N, row.Since, err
}

// PullHistoryTurn takes the turn to read the pull requests that ended of a repo of
// the user, until then at the latest: false while another has it, or the user's
// pause lasts.
func (s storage) PullHistoryTurn(userID, now, until int64) (bool, error) {
	let := false
	err := retryWrite(func() error {
		exist, err := s.engine.Where("user_id = ?", userID).Exist(new(model.PullLimit))
		if err == nil && !exist {
			_, err = s.engine.Insert(&model.PullLimit{UserID: userID})
			err = wrapInsert(0, err)
		}
		if err != nil {
			return lockErr(err)
		}
		res, err := s.engine.Exec(`UPDATE pull_limits SET history_until = ? WHERE user_id = ? AND history_until <= ?`, until, userID, now)
		if err != nil {
			return lockErr(err)
		}
		n, err := res.RowsAffected()
		let = n == 1
		return err
	})
	return let, err
}

// PullReviewsWait tells whether the reviews of any of the repos are due at now
// (unix seconds), as they are until a read of them ended, and the repo is of the
// user.
func (s storage) PullReviewsWait(userID int64, repoIDs []int64, now int64) (bool, error) {
	if len(repoIDs) == 0 {
		return false, nil
	}
	return s.engine.Table("pull_review_syncs").Join("INNER", "repos", "repos.id = pull_review_syncs.repo_id").
		Where("repos.user_id = ? AND pull_review_syncs.due_at > 0 AND pull_review_syncs.due_at <= ?", userID, now).
		In("pull_review_syncs.repo_id", repoIDs).Exist()
}

// PullHistoryTurnOver gives the turn back: the next is at until, down since when
// the forge does not answer them, 0 when it does.
func (s storage) PullHistoryTurnOver(userID, until, down int64) error {
	return s.pullLimit(&model.PullLimit{UserID: userID, HistoryUntil: until, HistoryDownSince: down},
		`UPDATE pull_limits SET history_until = ?, history_down_since = ? WHERE user_id = ?`, until, down, userID)
}
