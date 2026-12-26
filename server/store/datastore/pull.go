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
	"strconv"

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

func (s storage) PullHeads(numbers map[int64][]int64) (map[model.InRepo]*model.Pull, error) {
	heads := make(map[model.InRepo]*model.Pull)
	return heads, eachInRepos(numbers, func(cond builder.Cond) error {
		var found []*model.Pull
		if err := s.engine.Cols("repo_id", "number", "head_sha", "forge_updated_at").Where(cond).Find(&found); err != nil {
			return err
		}
		for _, pull := range found {
			heads[model.InRepo{RepoID: pull.RepoID, Number: pull.Number}] = pull
		}
		return nil
	})
}

// PullsOpen gives the open pull requests of the repo, by number.
func (s storage) PullsOpen(repoID int64) ([]*model.Pull, error) {
	pulls := []*model.Pull{}
	err := s.engine.Where("repo_id = ? AND state = ?", repoID, model.PullOpen).Omit(notListed).Asc("number").Find(&pulls)
	return pulls, err
}

// notListed is the column of a pull request that lists do not read, for its size.
const notListed = "history"

// PullApply has change change the pull request of the repo with the number and
// writes it, with the CI of its head as the pipelines are then: when change
// tells it did, or, of one stored, its CI is another than it has. The row of
// one not stored yet has Rev 0, and is stored only if change tells it did. It
// is all one transaction, the writes of a repo one after another: change is
// given the row as the write before left it, may be called again, and must not
// use the store. Of a read, unless 0, it is types.ErrPullReadOver once a later
// one began.
//
// Then settle, unless nil, is called on the whole row, its CI too, and with what
// else it is judged by, for what follows from it, also when nothing else changed:
// it tells whether it changed the row, and is held to the same.
//
// It gives the row as it was and as it is; nil when nothing was written, as
// for a repo that is gone or is of another repo of the forge now.
func (s storage) PullApply(repo *model.Repo, number, read int64, change func(*model.Pull) bool, settle func(*model.Pull, model.PullAround) bool) (was, is *model.Pull, err error) {
	return s.pullApply(repo, number, read, change, settle, nil)
}

// pullApply is PullApply, with after, unless nil, run in the same transaction
// once the row is written.
func (s storage) pullApply(repo *model.Repo, number, read int64, change func(*model.Pull) bool, settle func(*model.Pull, model.PullAround) bool, after func(*xorm.Session) error) (was, is *model.Pull, err error) {
	err = retryWrite(func() error {
		was, is = nil, nil
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			if err := readHolds(sess, repo.ID, read); err != nil {
				return err
			}
			before := new(model.Pull)
			exist, err := sess.Where("repo_id = ? AND number = ?", repo.ID, number).Get(before)
			if err != nil {
				return lockErr(err)
			}
			if !exist {
				before = &model.Pull{
					RepoID: repo.ID, Number: number,
					Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown,
				}
			}
			row := *before
			changed := change(&row)
			if !exist && !changed {
				return nil
			}
			row.ID, row.RepoID, row.Number, row.Rev = before.ID, repo.ID, number, before.Rev+1
			folded, err := s.foldHead(sess, &row)
			if err != nil {
				return err
			}
			settled := false
			if settle != nil {
				owner, err := mainOwner(sess, repo, &row)
				if err != nil {
					return lockErr(err)
				}
				is, err := s.pullSettings(sess, repo.ID)
				if err != nil {
					return lockErr(err)
				}
				failing, err := headFails(sess, repo, &row, before)
				if err != nil {
					return lockErr(err)
				}
				settled = settle(&row, model.PullAround{MainOwner: owner, Failing: failing, Settings: is})
			}
			if !changed && !folded && !settled {
				return nil
			}
			if exist {
				_, err = sess.ID(row.ID).AllCols().Update(&row)
				err = lockErr(err)
			} else {
				_, err = sess.Insert(&row)
				err = wrapInsert(0, err)
			}
			if err == nil && after != nil {
				err = after(sess)
			}
			if err == nil && changed {
				err = keepPeople(sess, &row)
			}
			was, is = before, &row
			return err
		})
	})
	if err != nil {
		return nil, nil, err
	}
	return was, is, nil
}

// foldHead reads the CI of the head of the row: the pipelines of the pull
// request on its head commit; those on the newest commit that has any while the
// forge tells no head. Without one, whether others ran on older commits. It
// tells whether any of it is new.
func (s storage) foldHead(sess *xorm.Session, row *model.Pull) (bool, error) {
	q := &model.PipelineQuery{PullRequest: strconv.FormatInt(row.Number, 10), Events: model.PullHeadEvents}
	if row.HeadSHA != "" {
		q.Commits = []string{row.HeadSHA}
	}
	head := new(model.Pipeline)
	exist, err := sess.Cols("id", "status", "created", "started", "finished", "commit", "partial_restart").
		Where(s.pipelineCond(row.RepoID, q)).Desc("id").Limit(1).Get(head)
	if err != nil {
		return false, lockErr(err)
	}
	var changed, stale bool
	if exist {
		q.Commits = []string{head.Commit}
		n, err := sess.Where(s.pipelineCond(row.RepoID, q)).Count(new(model.Pipeline))
		if err != nil {
			return false, lockErr(err)
		}
		changed = row.FoldHead(head, int(n))
	} else {
		if row.HeadSHA != "" {
			q.Commits = nil
			if stale, err = sess.Where(s.pipelineCond(row.RepoID, q)).Exist(new(model.Pipeline)); err != nil {
				return false, lockErr(err)
			}
		}
		changed = row.FoldHead(nil, 0)
	}
	changed = changed || row.HeadStale != stale
	row.HeadStale = stale
	return changed, nil
}

// readHolds is types.ErrPullReadOver when a later read of the repo than read
// began; read is 0 for a write of none. In a transaction of ofRepo, whose lock
// PullSyncBegin takes too.
func readHolds(sess *xorm.Session, repoID, read int64) error {
	if read == 0 {
		return nil
	}
	holds, err := sess.Table("pull_syncs").Where("repo_id = ? AND read_no = ?", repoID, read).Exist()
	if err == nil && !holds {
		return types.ErrPullReadOver
	}
	return lockErr(err)
}

// PullsBasePushed takes a push to the branch at (unix seconds): of the open
// pull requests of the repo into it, whether they merge is unknown since, what
// was known of it held: what they wait for stays. It counts them.
func (s storage) PullsBasePushed(repo *model.Repo, branch string, at int64) (int64, error) {
	var n int64
	err := retryWrite(func() error {
		n = 0
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) (err error) {
			// a database may find Main for main
			var into []struct {
				ID      int64  `xorm:"'id'"`
				BaseRef string `xorm:"'base_ref'"`
			}
			if err := sess.Table("pulls").Cols("id", "base_ref").
				Where("repo_id = ? AND state = ? AND base_ref = ?", repo.ID, model.PullOpen, branch).Find(&into); err != nil {
				return lockErr(err)
			}
			ids := make([]int64, 0, len(into))
			for _, p := range into {
				if p.BaseRef == branch {
					ids = append(ids, p.ID)
				}
			}
			if len(ids) == 0 {
				return nil
			}
			if _, err := sess.Exec(builder.Update(builder.Eq{"merge_held": builder.Expr("CASE mergeable WHEN ? THEN ? ELSE merge_state END",
				model.PullMergeableNo, model.PullMergeStateConflicts)}).From("pulls").
				Where(builder.In("id", ids).And(builder.Neq{"mergeable": model.PullMergeableUnknown}))); err != nil {
				return lockErr(err)
			}
			// those unknown too: what the forge tells of them may be of before
			n, err = sess.Table("pulls").In("id", ids).And("state = ?", model.PullOpen).
				Incr("rev").
				Update(map[string]any{"mergeable": model.PullMergeableUnknown, "merge_state": model.PullMergeStateUnknown, "merge_reset_at": at})
			return lockErr(err)
		})
	})
	return n, err
}

// PullDelete deletes the row, unless its forge told of it anew since it was
// read: false then. Its CI may have changed. The read is as of PullApply.
func (s storage) PullDelete(repo *model.Repo, pull *model.Pull, read int64) (bool, error) {
	deleted := false
	err := retryWrite(func() error {
		deleted = false
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			if err := readHolds(sess, repo.ID, read); err != nil {
				return err
			}
			n, err := sess.Where("id = ? AND state = ? AND forge_updated_at = ? AND synced_at = ?",
				pull.ID, pull.State, pull.ForgeUpdatedAt, pull.SyncedAt).Delete(new(model.Pull))
			deleted = n == 1
			if err != nil || !deleted {
				return lockErr(err)
			}
			_, err = sess.Where("repo_id = ? AND number = ?", repo.ID, pull.Number).Delete(new(model.PullThread))
			return lockErr(err)
		})
	})
	return deleted, err
}

// PullSyncBegin counts a read of the pull requests of the repo that begins,
// and tells how they stand: no earlier one writes anything from then on.
func (s storage) PullSyncBegin(repo *model.Repo) (*model.PullSync, error) {
	var sync *model.PullSync
	err := retryWrite(func() error {
		sync = nil
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			row := new(model.PullSync)
			exist, err := s.forUpdate(sess.Where("repo_id = ?", repo.ID)).Get(row)
			if err != nil {
				return lockErr(err)
			}
			row.RepoID = repo.ID
			row.Reads++
			if exist {
				_, err = sess.Where("repo_id = ?", repo.ID).Cols("read_no").Update(row)
				err = lockErr(err)
			} else {
				_, err = sess.Insert(row)
				err = wrapInsert(0, err)
			}
			sync = row
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	if sync == nil {
		return nil, types.ErrRecordNotExist
	}
	return sync, nil
}

// PullSyncGet tells how far the pull requests of the repo follow its forge.
func (s storage) PullSyncGet(repoID int64) (*model.PullSync, error) {
	sync := new(model.PullSync)
	return sync, wrapGet(s.engine.Where("repo_id = ?", repoID).Get(sync))
}

// PullSyncSave stores how a read of the pull requests of the repo went. It
// tells whether they were asked to be read again since sync was read; they
// are due still then, but for a read that failed. Nothing is stored of a repo
// that is gone or of another repo of the forge now, nor over a later read:
// types.ErrPullReadOver once one began.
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
			if now.Reads != sync.Reads {
				return types.ErrPullReadOver
			}
			if now.TriedAt > sync.TriedAt || now.ListSyncedAt > sync.ListSyncedAt {
				return nil
			}
			if again = now.Asks != sync.Asks; again && sync.ErrorAt == 0 {
				row.DueAt = min(row.DueAt, now.DueAt)
			}
			_, err = sess.Where("repo_id = ?", repo.ID).
				Cols("seeded_at", "list_synced_at", "error", "error_at", "due_at", "tried_at", "calls", "resumed_at").Update(&row)
			return lockErr(err)
		})
	})
	return again, err
}

// PullSyncAsk makes the pull requests of the repo due to be read at the time
// of the ask, or, after a read that failed, once retry seconds passed since: it
// tells whether they are due; those of a repo never read are. The one with the
// number, unless 0, is kept to be asked for by itself, as the webhook told that
// is the latest by the forge's clock.
func (s storage) PullSyncAsk(ask *model.PullAsk, retry int64) (bool, error) {
	due := false
	now := ask.AskedAt
	err := retryWrite(func() error {
		due = false
		return s.ofRepo(ask.RepoID, "", func(sess *xorm.Session) error {
			if _, err := sess.Exec(`UPDATE pull_syncs SET asks = asks + 1, due_at = CASE
WHEN error_at = 0 OR tried_at + ? <= ? THEN 0
WHEN due_at > tried_at + ? THEN tried_at + ?
ELSE due_at END WHERE repo_id = ?`, retry, now, retry, retry, ask.RepoID); err != nil {
				return lockErr(err)
			}
			waits, err := sess.Table("pull_syncs").Where("repo_id = ? AND due_at > ?", ask.RepoID, now).Exist()
			if err != nil {
				return lockErr(err)
			}
			due = !waits
			if ask.Number == 0 {
				return nil
			}
			row := new(model.PullAsk)
			exist, err := sess.Where("repo_id = ? AND number = ?", ask.RepoID, ask.Number).Get(row)
			if err != nil {
				return lockErr(err)
			}
			if !exist || ask.UpdatedAt == 0 || ask.UpdatedAt >= row.UpdatedAt {
				row.Closed, row.UpdatedAt = ask.Closed, ask.UpdatedAt
			}
			row.RepoID, row.Number, row.AskedAt = ask.RepoID, ask.Number, now
			row.Asks++
			if !exist {
				_, err = sess.Insert(row)
				return wrapInsert(0, err)
			}
			_, err = sess.ID(row.ID).AllCols().Update(row)
			return lockErr(err)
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

// PullLimit tells until when the forge is not asked with the token of the
// user, and why; never when nothing is kept.
func (s storage) PullLimit(userID int64) (*model.PullLimit, error) {
	limit := new(model.PullLimit)
	if _, err := s.engine.Where("user_id = ?", userID).Get(limit); err != nil {
		return nil, err
	}
	limit.UserID = userID
	return limit, nil
}

// PullLimitSave keeps that the forge takes no calls with the token of the user
// until then, unless it is known not to for longer: it answers.
func (s storage) PullLimitSave(userID, until int64) error {
	return s.pullLimit(&model.PullLimit{UserID: userID, Until: until}, `UPDATE pull_limits SET down_since = 0,
until = CASE WHEN until < ? THEN ? ELSE until END WHERE user_id = ?`, until, until, userID)
}

// PullDownSave keeps that the forge did not answer the user since down, or
// since it is known not to, and is not asked until then; not over a limit that
// holds at now.
func (s storage) PullDownSave(userID, now, until, down int64) error {
	return s.pullLimit(&model.PullLimit{UserID: userID, Until: until, DownSince: down}, `UPDATE pull_limits SET until = ?,
down_since = CASE WHEN down_since = 0 THEN ? ELSE down_since END
WHERE user_id = ? AND (down_since <> 0 OR until <= ?)`, until, down, userID, now)
}

// pullLimit runs the update of the row of a user, or stores it if there is
// none.
func (s storage) pullLimit(row *model.PullLimit, update string, args ...any) error {
	return retryWrite(func() error {
		if _, err := s.engine.Exec(append([]any{update}, args...)...); err != nil {
			return lockErr(err)
		}
		if exist, err := s.engine.Where("user_id = ?", row.UserID).Exist(new(model.PullLimit)); err != nil || exist {
			return lockErr(err)
		}
		_, err := s.engine.Insert(row)
		return wrapInsert(0, err)
	})
}

// PullDownProbe lets one read ask a forge that did not answer, the others
// waiting until then: false when another was let since limit was read.
func (s storage) PullDownProbe(limit *model.PullLimit, until int64) (bool, error) {
	let := false
	err := retryWrite(func() error {
		n, err := s.engine.Where("user_id = ? AND until = ? AND down_since = ?", limit.UserID, limit.Until, limit.DownSince).
			Cols("until").Update(&model.PullLimit{Until: until})
		let = n == 1
		return lockErr(err)
	})
	return let, err
}

// PullDownClear keeps that the forge answers the user again.
func (s storage) PullDownClear(userID int64) error {
	return retryWrite(func() error {
		_, err := s.engine.Where("user_id = ? AND down_since <> 0", userID).Cols("until", "down_since").Update(new(model.PullLimit))
		return lockErr(err)
	})
}

// deletePulls deletes what is kept of the pull requests of the repo.
func deletePulls(sess *xorm.Session, repoID int64) error {
	for _, bean := range []any{new(model.Pull), new(model.PullSync), new(model.PullAsk), new(model.PullThread), new(model.PullReviewSync), new(model.PullHistorySync), new(model.MainBreak), new(model.PullPerson)} {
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
