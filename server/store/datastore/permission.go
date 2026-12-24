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
	"errors"
	"fmt"
	"slices"
	"time"

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) PermFind(user *model.User, repo *model.Repo) (*model.Perm, error) {
	perm := new(model.Perm)
	return perm, wrapGet(s.engine.
		Where(builder.Eq{"user_id": user.ID, "repo_id": repo.ID}).
		Get(perm))
}

// permChunk is how many repos one read of permissions asks for at most, so
// that its query stays small.
const permChunk = 500

func (s storage) PermFindMany(user *model.User, repoIDs []int64) (map[int64]*model.Perm, error) {
	found := make(map[int64]*model.Perm, len(repoIDs))
	for chunk := range slices.Chunk(repoIDs, permChunk) {
		perms := make([]*model.Perm, 0, len(chunk))
		if err := s.engine.Where(builder.Eq{"user_id": user.ID}.And(builder.In("repo_id", chunk))).Find(&perms); err != nil {
			return nil, err
		}
		for _, perm := range perms {
			found[perm.RepoID] = perm
		}
	}
	return found, nil
}

// PermUpsert keeps one rule: a row is what the forge told as it was asked at Synced,
// and is written over by what it told later only. Of the same second, for nobody knows
// which was first, by what allows no more. No row is what a sync of all repos told as it
// was asked at the user's PermsSynced, if there was one.
func (s storage) PermUpsert(perm *model.Perm) error {
	if err := checkPerm(perm); err != nil {
		return err
	}
	return s.permWrite(perm.UserID, func(sess *xorm.Session, prunedAt int64) error {
		exist, err := sess.Where(userIDAndRepoIDCond(perm)).Exist(new(model.Perm))
		switch {
		case err != nil:
			return lockErr(err)
		case exist:
			return permUpdate(sess, perm)
		case perm.Synced < prunedAt:
			return nil
		}
		// insert will set auto created ID back to perm object
		perm.Created = time.Now().Unix()
		perm.Updated = perm.Created
		return wrapInsert(sess.Insert(perm))
	})
}

// permWrite has write change the permissions of a user, one after another: with the
// row of the user locked, and told their PermsSynced.
func (s storage) permWrite(userID int64, write func(sess *xorm.Session, prunedAt int64) error) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		user, err := s.lockUser(sess, userID)
		switch {
		case errors.Is(err, types.ErrRecordNotExist):
			user = new(model.User)
		case err != nil:
			return err
		}
		if err := write(sess, user.PermsSynced); err != nil {
			return err
		}
		return lockErr(sess.Commit())
	})
}

func permUpdate(sess *xorm.Session, perm *model.Perm) error {
	perm.Updated = time.Now().Unix()
	noMore := builder.NewCond().And(builder.Eq{"synced": perm.Synced})
	for right, allowed := range map[string]bool{"pull": perm.Pull, "push": perm.Push, "admin": perm.Admin} {
		if allowed {
			noMore = noMore.And(builder.Eq{right: true})
		}
	}
	return wrapUpdate(sess.Where(userIDAndRepoIDCond(perm)).And(builder.Lt{"synced": perm.Synced}.Or(noMore)).
		Cols("pull", "push", "admin", "synced", "updated").Update(perm))
}

func checkPerm(perm *model.Perm) error {
	if perm.RepoID == 0 {
		return fmt.Errorf("could not determine repo for permission: %v", perm)
	}
	if perm.UserID == 0 {
		return fmt.Errorf("could not determine user for permission: %v", perm)
	}
	return nil
}

// userPushOrAdminCondition return condition where user must have push or admin rights
// if used make sure to have permission table ("perms") joined.
//
// It picks what is the user's own of all they may read, and lets them do nothing: so
// it goes by the permission as it is stored, however old, as reading does. What lets
// somebody act goes by perm.ToActBy.
func userPushOrAdminCondition(userID int64) builder.Cond {
	return builder.Eq{"perms.user_id": userID}.
		And(builder.Eq{"perms.push": true}.
			Or(builder.Eq{"perms.admin": true}))
}

func userIDAndRepoIDCond(perm *model.Perm) builder.Cond {
	return builder.Eq{"user_id": perm.UserID, "repo_id": perm.RepoID}
}

func (s storage) PermPrune(userID int64, keepRepoIDs []int64, before int64) error {
	cond := builder.Eq{"user_id": userID}.And(builder.Lt{"synced": before})
	if len(keepRepoIDs) > 0 {
		cond = cond.And(builder.NotIn("repo_id", keepRepoIDs))
	}
	return s.permWrite(userID, func(sess *xorm.Session, prunedAt int64) error {
		if _, err := sess.Where(cond).Delete(new(model.Perm)); err != nil {
			return lockErr(err)
		}
		if before <= prunedAt {
			return nil
		}
		return wrapUpdate(sess.ID(userID).Cols(permsSyncedCol).Update(&model.User{PermsSynced: before}))
	})
}
