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

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// threadsAtOnce are the threads one statement stores.
const threadsAtOnce = 100

// PullApplyReview is PullApply of a read of the review of a pull request,
// which stores its threads too, in the same transaction: those change gives in
// place of those kept, which stay when it gives nil.
func (s storage) PullApplyReview(repo *model.Repo, number int64, change func(*model.Pull) ([]*model.PullThread, bool), settle func(*model.Pull, model.PullAround) bool) (was, is *model.Pull, err error) {
	var threads []*model.PullThread
	return s.pullApply(repo, number, 0, func(row *model.Pull) (changed bool) {
		threads, changed = change(row)
		return changed
	}, settle, func(sess *xorm.Session) error {
		if threads == nil {
			return nil
		}
		if _, err := sess.Where("repo_id = ? AND number = ?", repo.ID, number).Delete(new(model.PullThread)); err != nil {
			return lockErr(err)
		}
		for from := 0; from < len(threads); from += threadsAtOnce {
			batch := make([]model.PullThread, 0, threadsAtOnce)
			for _, t := range threads[from:min(from+threadsAtOnce, len(threads))] {
				row := *t
				row.ID, row.RepoID, row.Number = 0, repo.ID, number
				batch = append(batch, row)
			}
			if _, err := sess.Insert(&batch); err != nil {
				return lockErr(err)
			}
		}
		return nil
	})
}

// PullThreads gives the threads kept of the pull requests of the repo with the
// numbers, by pull request in the order the forge told them.
func (s storage) PullThreads(repoID int64, numbers ...int64) ([]*model.PullThread, error) {
	threads := []*model.PullThread{}
	if len(numbers) == 0 {
		return threads, nil
	}
	err := s.engine.Where("repo_id = ?", repoID).In("number", numbers).Asc("number", "id").Find(&threads)
	return threads, err
}

// PullReviewSync tells how the reads of the reviews of the repo stand: nothing
// is due when nothing is kept.
func (s storage) PullReviewSync(repoID int64) (*model.PullReviewSync, error) {
	sync := new(model.PullReviewSync)
	if err := wrapGet(s.engine.Where("repo_id = ?", repoID).Get(sync)); err != nil && !errors.Is(err, types.ErrRecordNotExist) {
		return nil, err
	}
	sync.RepoID = repoID
	return sync, nil
}

// PullReviewAsk has the reviews of the repo read at due at the latest, or,
// after a read that failed, when they are to be then.
func (s storage) PullReviewAsk(repoID, due int64) error {
	return retryWrite(func() error {
		return s.ofRepo(repoID, "", func(sess *xorm.Session) error {
			res, err := sess.Exec(`UPDATE pull_review_syncs SET asks = asks + 1, due_at = CASE
WHEN due_at = 0 OR due_at > ? AND error_at = 0 THEN ?
ELSE due_at END WHERE repo_id = ?`, due, due, repoID)
			if err != nil {
				return lockErr(err)
			}
			if n, err := res.RowsAffected(); err != nil || n > 0 {
				return err
			}
			_, err = sess.Insert(&model.PullReviewSync{RepoID: repoID, Asks: 1, DueAt: due})
			return wrapInsert(0, err)
		})
	})
}

// PullReviewReread is PullReviewAsk of all that were read before at (unix
// seconds), once for each at: nothing when it was asked for already, or their
// reviews are not read.
func (s storage) PullReviewReread(repoID, at, due int64) (bool, error) {
	asked := false
	err := retryWrite(func() error {
		asked = false
		return s.ofRepo(repoID, "", func(sess *xorm.Session) error {
			res, err := sess.Exec(`UPDATE pull_review_syncs SET asks = asks + 1, reread_at = ?, due_at = CASE
WHEN due_at = 0 OR due_at > ? AND error_at = 0 THEN ?
ELSE due_at END WHERE repo_id = ? AND reread_at < ?`, at, due, due, repoID, at)
			if err != nil {
				return lockErr(err)
			}
			n, err := res.RowsAffected()
			asked = n > 0
			return err
		})
	})
	return asked, err
}

// PullsEndedUnread gives the pull requests of the repo that are not open whose
// review changed since it was read, as they were told to after since (unix
// seconds).
func (s storage) PullsEndedUnread(repoID, since int64) ([]*model.Pull, error) {
	rows := []*model.Pull{}
	err := s.engine.Where("repo_id = ?", repoID).In("state", model.PullClosed, model.PullMerged).
		And("review_asked_at > ? AND review_asked_at >= review_read_at", since).Omit(notListed).Asc("number").Find(&rows)
	return rows, err
}

// PullReviewSyncSave stores how a read of the reviews of the repo went. Asked
// for since sync was read, they are due at once, but for a read that failed.
// Nothing is stored of a repo that is gone or of another repo of the forge now.
func (s storage) PullReviewSyncSave(repo *model.Repo, sync *model.PullReviewSync, now int64) error {
	return retryWrite(func() error {
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			kept := new(model.PullReviewSync)
			exist, err := sess.Where("repo_id = ?", repo.ID).Get(kept)
			if err != nil {
				return lockErr(err)
			}
			row := *sync
			row.RepoID = repo.ID
			if !exist {
				_, err := sess.Insert(&row)
				return wrapInsert(0, err)
			}
			if kept.Asks != sync.Asks && sync.ErrorAt == 0 && (row.DueAt == 0 || row.DueAt > now) {
				row.DueAt = now
			}
			row.RereadAt = max(row.RereadAt, kept.RereadAt)
			_, err = sess.Where("repo_id = ?", repo.ID).AllCols().Omit("repo_id", "asks").Update(&row)
			return lockErr(err)
		})
	})
}

// PullReviewsDue lists at most limit active repos whose reviews are due to be
// read at now (unix seconds), the longest due first: none of except.
func (s storage) PullReviewsDue(now int64, except []int64, limit int) ([]int64, error) {
	ids := []int64{}
	q := s.engine.Table("pull_review_syncs").Select("pull_review_syncs.repo_id").
		Join("INNER", "repos", "pull_review_syncs.repo_id = repos.id").
		Where(builder.Eq{"repos.active": true}).
		And("pull_review_syncs.due_at > 0 AND pull_review_syncs.due_at <= ?", now)
	if len(except) > 0 {
		q = q.NotIn("pull_review_syncs.repo_id", except)
	}
	err := q.OrderBy("pull_review_syncs.due_at, pull_review_syncs.repo_id").Limit(limit).Find(&ids)
	return ids, err
}

// PullReviewLimited keeps that the forge takes no calls that tell of reviews with
// the token of the user until then, unless it is known not to for longer.
func (s storage) PullReviewLimited(userID, until int64) error {
	return s.pullLimit(&model.PullLimit{UserID: userID, ReviewUntil: until},
		`UPDATE pull_limits SET review_until = CASE WHEN review_until < ? THEN ? ELSE review_until END WHERE user_id = ?`, until, until, userID)
}

// PullReviewBudget keeps what the forge told of the limit of those calls as it
// answered one: they are not limited, unless it was told since until was read.
func (s storage) PullReviewBudget(userID, until int64, budget model.PullBudget) error {
	set, args := budgetOf("review", budget)
	return s.pullLimit(&model.PullLimit{UserID: userID, ReviewLimit: budget.Limit, ReviewLeft: budget.Left, ReviewReset: budget.Reset},
		`UPDATE pull_limits SET review_until = CASE WHEN review_until = ? THEN 0 ELSE review_until END, `+set+` WHERE user_id = ?`,
		append(append([]any{until}, args...), userID)...)
}

// PullListBudget keeps what the forge told of the limit of its other calls.
func (s storage) PullListBudget(userID int64, budget model.PullBudget) error {
	set, args := budgetOf("list", budget)
	return s.pullLimit(&model.PullLimit{UserID: userID, ListLimit: budget.Limit, ListLeft: budget.Left, ListReset: budget.Reset},
		`UPDATE pull_limits SET `+set+` WHERE user_id = ?`, append(args, userID)...)
}

// sameReset is by how many seconds a forge may tell the same reset differently.
const sameReset = 5

// budgetOf is what an update sets for what the forge told of the limit of a kind:
// answers may come in another order than they were given, so before one reset the
// fewest left count, and one of before the last reset nothing.
func budgetOf(kind string, b model.PullBudget) (set string, args []any) {
	// the reset last: MariaDB reads what was set before in the same update
	return fmt.Sprintf(`%[1]s_left = CASE WHEN %[1]s_reset > ? THEN %[1]s_left WHEN %[1]s_reset >= ? AND %[1]s_left < ? THEN %[1]s_left ELSE ? END,
%[1]s_limit = CASE WHEN %[1]s_reset > ? THEN %[1]s_limit ELSE ? END,
%[1]s_reset = CASE WHEN %[1]s_reset > ? THEN %[1]s_reset ELSE ? END`, kind),
		[]any{b.Reset + sameReset, b.Reset - sameReset, b.Left, b.Left, b.Reset + sameReset, b.Limit, b.Reset, b.Reset}
}
