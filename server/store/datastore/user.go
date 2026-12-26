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
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cenkalti/backoff/v7"
	"xorm.io/builder"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) GetUser(id int64) (*model.User, error) {
	user := new(model.User)
	return user, wrapGet(s.engine.ID(id).Get(user))
}

func (s storage) GetUserByRemoteID(forgeID int64, userRemoteID model.ForgeRemoteID) (*model.User, error) {
	sess := s.engine.NewSession()
	user := new(model.User)
	return user, wrapGet(sess.Where("forge_id = ? AND forge_remote_id = ?", forgeID, userRemoteID).Get(user))
}

func (s storage) GetUserByLogin(forgeID int64, login string) (*model.User, error) {
	user := new(model.User)
	err := wrapGet(s.engine.Where("forge_id = ? AND login = ?", forgeID, login).Get(user))
	if errors.Is(err, types.ErrRecordNotExist) {
		user = new(model.User)
		err = wrapGet(s.engine.Where("forge_id = ? AND LOWER(login) = ?", forgeID, strings.ToLower(login)).Get(user))
	}
	return user, err
}

func (s storage) GetUserList(p *model.ListOptionsWithAll) ([]*model.User, error) {
	var users []*model.User
	return users, s.paginate(p).OrderBy("login").Find(&users)
}

func (s storage) GetUserCount() (int64, error) {
	return s.engine.Count(new(model.User))
}

func (s storage) CreateUser(user *model.User) error {
	// many of a forge may have none, and one only an ID
	if !user.ForgeRemoteID.IsValid() {
		user.ForgeRemoteID = ""
	}
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		org, err := s.orgOfUser(sess, user)
		switch {
		case errors.Is(err, types.ErrOrgNameTaken) && !user.ForgeRemoteID.IsValid():
			// whose it is is told when they sign in
		case err != nil:
			return lockErr(fmt.Errorf("cannot give the user an organization: %w", err))
		default:
			user.OrgID = org.ID
		}
		// only Insert set auto created ID back to object
		err = wrapInsert(sess.Nullable(remoteIDCol).Insert(user))
		if errors.Is(err, types.ErrInsertDuplicateDetected) {
			return backoff.Permanent(err) // they are there, another try finds the same
		}
		if err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

// errBotCopy is the copy of a user a bot token acts as, which is not
// stored: it is not an admin even when the user is.
var errBotCopy = errors.New("the user a bot token acts as is not stored")

// userHashCol is the column of the secret of a user, which only
// UserResetSecret changes once the user is created.
const userHashCol = "hash"

// remoteIDCol is the column of the ID of a user on the forge.
const remoteIDCol = "forge_remote_id"

// permsSyncedCol is the column that only PermPrune changes.
const permsSyncedCol = "perms_synced"

// errUserCols refuses an update of no column, or of the secret.
var errUserCols = errors.New("update user: want columns other than the secret")

// UpdateUser updates all the columns of a user but the secret and PermsSynced, so
// that a copy read before one of them changed never writes the old one back.
func (s storage) UpdateUser(user *model.User) error {
	if user.ActsForBot {
		return errBotCopy
	}
	return retryWrite(func() error {
		return wrapUpdate(s.engine.ID(user.ID).AllCols().Nullable(remoteIDCol).Omit(userHashCol, permsSyncedCol).Update(user))
	})
}

// UpdateUserCols updates the columns of a user, never the secret.
func (s storage) UpdateUserCols(user *model.User, cols ...string) error {
	if user.ActsForBot {
		return errBotCopy
	}
	if len(cols) == 0 || slices.Contains(cols, userHashCol) {
		return errUserCols
	}
	if user.Admin || !slices.Contains(cols, "admin") {
		return retryWrite(func() error {
			return userColsErr(s.engine.ID(user.ID).Cols(cols...).Update(user))
		})
	}
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		now, err := s.lockUser(sess, user.ID)
		if err != nil {
			return err
		}
		if err := s.adminStays(sess, now); err != nil {
			return lockErr(err)
		}
		if err := userColsErr(sess.ID(user.ID).Cols(cols...).Update(user)); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

// UserSignIn takes the lock of the forge first, as ForgeUpdate does.
func (s storage) UserSignIn(user *model.User, forge *model.Forge, cols ...string) error {
	if user.ActsForBot {
		return errBotCopy
	}
	if len(cols) == 0 || slices.Contains(cols, userHashCol) {
		return errUserCols
	}
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		now, err := s.lockForge(sess, forge.ID)
		if err != nil {
			return lockErr(err)
		}
		if !forge.SameTarget(now) {
			return types.ErrForgeTokensOver
		}
		if err := userColsErr(sess.ID(user.ID).Cols(cols...).Update(user)); errors.Is(err, types.ErrInsertDuplicateDetected) {
			return backoff.Permanent(err) // another try finds the same
		} else if err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

func (s storage) UserRenewTokens(user *model.User, usedAccess, usedRefresh string) error {
	if user.ActsForBot {
		return errBotCopy
	}
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		now, err := s.lockUser(sess, user.ID)
		if err != nil {
			return err
		}
		if now.AccessToken != usedAccess || now.RefreshToken != usedRefresh {
			return types.ErrForgeTokensOver
		}
		if err := wrapUpdate(sess.ID(user.ID).Cols("access_token", "refresh_token", "expiry").Update(user)); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

// adminStays is ErrLastAdmin when nobody who has signed in would be an admin without the
// user, whose row is locked. The others are locked until the transaction of sess ends: two never take each
// other for the one that stays.
func (s storage) adminStays(sess *xorm.Session, user *model.User) error {
	if !user.Admin || !user.ForgeRemoteID.IsValid() {
		return nil
	}
	signedIn := builder.Eq{"admin": true}.And(builder.NotIn(remoteIDCol, "", "0")) // nor NULL
	// found first, and locked by the ID: a scan would lock everybody
	var others, still []int64
	if err := sess.Table(new(model.User)).Where(signedIn).And("id <> ?", user.ID).Asc("id").Cols("id").Find(&others); err != nil {
		return err
	}
	if len(others) > 0 {
		if err := s.forUpdate(sess.Table(new(model.User)).In("id", others).And(signedIn)).Asc("id").Cols("id").Find(&still); err != nil {
			return err
		}
	}
	if len(still) == 0 {
		return types.ErrLastAdmin
	}
	return nil
}

// userColsErr is wrapUpdate that tells when another user has the login or the ID.
func userColsErr(n int64, err error) error {
	if errors.Is(wrapInsert(n, err), types.ErrInsertDuplicateDetected) {
		return types.ErrInsertDuplicateDetected
	}
	return wrapUpdate(n, err)
}

// userSecretBytes is how many random bytes make the secret of a user.
const userSecretBytes = 32

// UserResetSecret gives the user a new secret and revokes their active bot
// tokens at now (unix seconds) in one transaction, with the user's row
// locked: a bot token created meanwhile waits and then sees the new secret.
func (s storage) UserResetSecret(userID, now int64) (string, error) {
	secret := make([]byte, userSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	hash := base32.StdEncoding.EncodeToString(secret)
	err := retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		if _, err := s.lockUser(sess, userID); err != nil {
			return err
		}
		if _, err := sess.ID(userID).Cols(userHashCol).Update(&model.User{Hash: hash}); err != nil {
			return lockErr(err)
		}
		_, err := sess.Table(new(model.BotToken)).
			Where("owner_id = ? AND revoked = 0 AND expires > ?", userID, now).
			Update(map[string]any{"revoked": now})
		if err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
	if err != nil {
		return "", err
	}
	return hash, nil
}

// lockUser reads the user in the transaction of sess with their row locked
// until it ends: SQLite has one write at a time.
func (s storage) lockUser(sess *xorm.Session, userID int64) (*model.User, error) {
	q := sess.ID(userID)
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL, schemas.POSTGRES:
		q = q.ForUpdate()
	default: // sqlite: one write at a time
	}
	user := new(model.User)
	found, err := q.Get(user)
	if err != nil {
		return nil, lockErr(err)
	}
	if !found {
		return nil, types.ErrRecordNotExist
	}
	return user, nil
}

func (s storage) DeleteUser(user *model.User, repoIDs []int64) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}
		if err := s.userDelete(sess, user, repoIDs); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

// orgOfUserAlone tells whether the organization the user is given is theirs, by its ID on
// the forge, and of no other user. One whose ID is not known is when nothing is of it.
func orgOfUserAlone(sess *xorm.Session, user *model.User) (bool, error) {
	org := new(model.Org)
	err := wrapGet(sess.ID(user.OrgID).Get(org))
	if errors.Is(err, types.ErrRecordNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if org.ForgeRemoteID.IsValid() && (org.ForgeID != user.ForgeID || org.ForgeRemoteID != user.ForgeRemoteID) {
		return false, nil
	}
	shared, err := sess.Where("org_id = ? AND id <> ?", org.ID, user.ID).Exist(new(model.User))
	if err != nil || shared {
		return false, err
	}
	if org.ForgeRemoteID.IsValid() {
		return true, nil
	}
	return orgHasNothing(sess, org.ID)
}

// userDelete deletes the user in the transaction of sess, and the organization that is
// theirs alone. Their row is locked first, as
// permWrite does: in another order the two would wait for each other.
func (s storage) userDelete(sess *xorm.Session, user *model.User, repoIDs []int64) error {
	now, err := s.lockUser(sess, user.ID)
	if err != nil {
		return fmt.Errorf("failed to lock user: %w", err)
	}
	if err := s.adminStays(sess, now); err != nil {
		return err
	}

	// one made by an admin may have none until they sign in
	if now.OrgID != 0 {
		own, err := orgOfUserAlone(sess, now)
		if err != nil {
			return fmt.Errorf("failed to tell whose the org is: %w", err)
		}
		if own {
			if err := s.orgDelete(sess, now.OrgID, repoIDs); err != nil {
				return fmt.Errorf("failed to delete org: %w", err)
			}
		}
	}

	if err := wrapDelete(sess.ID(user.ID).Delete(new(model.User))); err != nil {
		return fmt.Errorf("failed to delete user: %w", err)
	}

	// a repo that is turned off keeps who turned it on for statuses alone: they are of nobody now
	if _, err := sess.Where("user_id = ? AND active = ?", user.ID, false).Cols("user_id").Update(new(model.Repo)); err != nil {
		return fmt.Errorf("failed to have the repos turned off forget the user: %w", err)
	}

	if _, err := sess.Where("user_id = ?", user.ID).Delete(new(model.Perm)); err != nil {
		return fmt.Errorf("failed to delete perms: %w", err)
	}

	if _, err := sess.Where("owner_id = ?", user.ID).Delete(new(model.BotToken)); err != nil {
		return fmt.Errorf("failed to delete bot tokens: %w", err)
	}

	if _, err := sess.Where("user_id = ?", user.ID).Delete(new(model.PullLimit)); err != nil {
		return fmt.Errorf("failed to delete the limit of the user's token: %w", err)
	}
	return nil
}
