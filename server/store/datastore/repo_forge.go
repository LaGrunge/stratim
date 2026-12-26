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
	"fmt"

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// forgeCheckCols are the columns of model.ForgeCheck.
var forgeCheckCols = []string{"forge_state", "forge_reason", "forge_checked_at", "forge_restored_at"}

func (s storage) RepoForgeChecked(repoID int64, is model.ForgeCheck, entry *model.SettingsEntry) error {
	write := func(sess *xorm.Session) error {
		return wrapUpdate(sess.ID(repoID).Cols(forgeCheckCols...).Update(&model.Repo{ForgeCheck: is}))
	}
	if entry == nil {
		return retryWrite(func() error {
			sess := s.engine.NewSession()
			defer sess.Close()
			return lockErr(write(sess))
		})
	}
	return s.changeLogged(model.ByServer, func(sess *xorm.Session) (model.SettingsOf, []*model.SettingsEntry, error) {
		return ofLevel(repoID, 0), []*model.SettingsEntry{entry}, write(sess)
	})
}

func (s storage) RepoMove(repoID int64, to model.RepoPlace, by model.ChangedBy) error {
	return s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		was := new(model.Repo)
		if err := wrapGet(s.forUpdate(sess.ID(repoID)).Get(was)); err != nil {
			return of, nil, err
		}
		if to.Of != "" && was.ForgeRemoteID != to.Of {
			return of, nil, fmt.Errorf("%s with the ID %s: %w", was.FullName, to.Of, types.ErrRecordNotExist)
		}
		orgName := func(id int64) (string, error) {
			org := new(model.Org)
			_, err := sess.ID(id).Cols("name").Get(org)
			return org.Name, err
		}
		wasOrg, err := orgName(was.OrgID)
		if err != nil {
			return of, nil, err
		}
		if to.OrgID != 0 {
			// it is not deleted till the repo is there; one that is gone gets none
			if err := wrapGet(s.forUpdate(sess.ID(to.OrgID)).Cols("id").Get(new(model.Org))); err != nil {
				return of, nil, fmt.Errorf("the organization to move %s to: %w", was.FullName, err)
			}
		}
		if to.OrgRenamed.IsValid() {
			if err := renameOrg(sess, to); err != nil {
				return of, nil, err
			}
		}
		isOrg, err := orgName(to.OrgID)
		if err != nil {
			return of, nil, err
		}
		if was.FullName != to.FullName {
			// a name leads to the repo that had it last
			if _, err := sess.Where("repo_full_name = ?", was.FullName).Delete(new(model.Redirection)); err != nil {
				return of, nil, err
			}
			if err := s.createRedirection(sess, &model.Redirection{RepoID: repoID, FullName: was.FullName}); err != nil {
				return of, nil, err
			}
		}
		if _, err := sess.ID(repoID).Cols("owner", "name", "full_name", "org_id").Update(&model.Repo{
			Owner: to.Owner, Name: to.Name, FullName: to.FullName, OrgID: to.OrgID,
		}); err != nil {
			return of, nil, err
		}
		return ofLevel(repoID, 0), []*model.SettingsEntry{model.PlaceEntry(was.FullName, to.FullName, wasOrg, isOrg, was.OrgID == to.OrgID)}, nil
	})
}

// renameOrg gives the organization the name of the owner the repo has: that with the ID
// the forge told alone.
func renameOrg(sess *xorm.Session, to model.RepoPlace) error {
	is := builder.Eq{"id": to.OrgID, "forge_remote_id": to.OrgRenamed}
	org := new(model.Org)
	exist, err := sess.Where(is).Get(org)
	if err != nil {
		return err
	}
	if !exist {
		return fmt.Errorf("the organization to rename to %s: %w", to.Owner, types.ErrRecordNotExist)
	}
	org.Name = to.Owner
	if err := orgNameFree(sess, org); err != nil {
		return err
	}
	return orgNameErr(sess.Where(is).Cols("name").Update(org))
}

func (s storage) RepoActsAs(repoID, userID int64, by model.ChangedBy) error {
	return s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		was := new(model.Repo)
		if err := wrapGet(s.forUpdate(sess.ID(repoID)).Get(was)); err != nil {
			return of, nil, err
		}
		before, now := new(model.User), new(model.User)
		if err := wrapGet(sess.ID(userID).Cols("login").Get(now)); err != nil {
			return of, nil, err
		}
		if _, err := sess.ID(was.UserID).Cols("login").Get(before); err != nil {
			return of, nil, err
		}
		is := &model.Repo{UserID: userID, ForgeCheck: was.ForgeCheck}
		is.ForgeCheck.CheckedAt = 0
		if is.ForgeCheck.State == model.ForgeNoAccess {
			is.ForgeCheck.State, is.ForgeCheck.Reason = "", ""
		}
		if err := wrapUpdate(sess.ID(repoID).Cols(append([]string{"user_id"}, forgeCheckCols...)...).Update(is)); err != nil {
			return of, nil, err
		}
		return ofLevel(repoID, 0), []*model.SettingsEntry{model.ActsAsEntry(before.Login, now.Login)}, nil
	})
}
