// Copyright 2022 Woodpecker Authors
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
	"strings"

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) OrgCreate(org *model.Org) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		return s.orgCreate(org, sess)
	})
}

func (s storage) orgCreate(org *model.Org, sess *xorm.Session) error {
	if org.Name == "" {
		return fmt.Errorf("org name is empty")
	}
	if !org.ForgeRemoteID.IsValid() {
		org.ForgeRemoteID = ""
	}
	return wrapInsert(sess.Insert(org))
}

func (s storage) OrgGet(id int64) (*model.Org, error) {
	org := new(model.Org)
	return org, wrapGet(s.engine.ID(id).Get(org))
}

func (s storage) OrgUpdate(org *model.Org) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		return s.orgUpdate(sess, org)
	})
}

func (s storage) orgUpdate(sess *xorm.Session, org *model.Org) error {
	// the settings are SettingsPatch's alone: an org loaded before one must not
	// write back those of then; nor the ID on the forge, OrgSetRemoteID's
	return wrapUpdate(sess.ID(org.ID).AllCols().Omit("settings", "forge_remote_id").Update(org))
}

func (s storage) OrgDelete(id int64) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		return txErr(s.orgDelete(sess, id))
	})
}

// orgDelete deletes the organization with what is of it, the row and its journal all or
// none, though sess be in no transaction.
func (s storage) orgDelete(sess *xorm.Session, id int64) (err error) {
	if _, err := sess.Where("org_id = ?", id).Delete(new(model.Secret)); err != nil {
		return err
	}

	var repos []*model.Repo
	if err := sess.Where("org_id = ?", id).Find(&repos); err != nil {
		return err
	}

	for _, repo := range repos {
		if err := s.deleteRepo(sess, repo); err != nil {
			return err
		}
	}

	if !sess.IsInTx() {
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return err
		}
		defer func() {
			if err == nil {
				err = sess.Commit()
			} else {
				_ = sess.Rollback()
			}
		}()
	}
	// the row first: a change of the settings locks it, and makes no entry once it is gone
	if err := wrapDelete(sess.ID(id).Delete(new(model.Org))); err != nil {
		return err
	}
	return deleteSettingsLog(sess, model.SettingsOf{Level: model.SettingsOrg, ID: id})
}

func (s storage) OrgFindByName(name string, forgeID int64) (*model.Org, error) {
	return s.orgFindByName(s.engine.NewSession(), name, forgeID)
}

func (s storage) orgFindByName(sess *xorm.Session, name string, forgeID int64) (*model.Org, error) {
	// sanitize
	org := new(model.Org)
	return org, wrapGet(sess.Where("LOWER(name) = ?", strings.ToLower(name)).And("forge_id = ?", forgeID).Get(org))
}

func (s storage) OrgFindByRemoteID(forgeID int64, remoteID model.ForgeRemoteID) (*model.Org, error) {
	if !remoteID.IsValid() {
		return nil, types.ErrRecordNotExist
	}
	org := new(model.Org)
	return org, wrapGet(s.engine.Where("forge_id = ? AND forge_remote_id = ?", forgeID, remoteID).Asc("id").Get(org))
}

func (s storage) OrgSetRemoteID(id int64, remoteID model.ForgeRemoteID) error {
	return retryWrite(func() error {
		n, err := s.engine.Where("id = ? AND (forge_remote_id = '' OR forge_remote_id IS NULL)", id).
			Cols("forge_remote_id").Update(&model.Org{ForgeRemoteID: remoteID})
		if err == nil && n == 0 {
			return types.ErrRecordNotExist
		}
		return lockErr(err)
	})
}

func (s storage) OrgIsEmpty(id int64, user model.ForgeRemoteID) (bool, error) {
	org, err := s.OrgGet(id)
	if err != nil {
		return false, err
	}
	if org.RequireOrgAgents || org.Settings != "" && org.Settings != "{}" {
		return false, nil
	}
	if exist, err := s.engine.Where("org_id = ? AND forge_remote_id <> ?", id, user).Exist(new(model.User)); err != nil || exist {
		return false, err
	}
	for _, of := range []any{new(model.Repo), new(model.Agent), new(model.Secret), new(model.Registry)} {
		if exist, err := s.engine.Where("org_id = ?", id).Exist(of); err != nil || exist {
			return false, err
		}
	}
	return true, nil
}

func (s storage) OrgLookup(name string) (*model.Org, error) {
	var orgs []*model.Org
	// we limit to 2 orgs, if we have >= 2 we return an error anyways.
	err := s.engine.Where("LOWER(name) = ?", strings.ToLower(name)).Limit(2).Find(&orgs) //nolint:mnd
	if err != nil {
		return nil, err
	}
	if len(orgs) < 1 {
		return nil, types.ErrRecordNotExist
	}
	if len(orgs) > 1 {
		return nil, fmt.Errorf("found more than one org with this name")
	}
	return orgs[0], nil
}

func (s storage) OrgRepoList(org *model.Org, p *model.ListOptionsWithAll) ([]*model.Repo, error) {
	var repos []*model.Repo
	return repos, s.paginate(p).OrderBy("id").Where("org_id = ?", org.ID).Find(&repos)
}

func (s storage) OrgListOf(user *model.User) ([]*model.Org, error) {
	var orgs []*model.Org
	pulled := builder.Select("repos.org_id").From("repos").
		InnerJoin("perms", "perms.repo_id = repos.id").
		Where(builder.Eq{"perms.user_id": user.ID, "perms.pull": true})
	return orgs, s.engine.Cols("id", "forge_id", "name", "is_user").
		Where(builder.Eq{"id": user.OrgID}.Or(builder.Eq{"is_user": false}.And(builder.In("id", pulled)))).
		Asc("name", "id").Find(&orgs)
}

func (s storage) OrgList(p *model.ListOptionsWithAll) ([]*model.Org, error) {
	var orgs []*model.Org
	return orgs, s.paginate(p).Where("is_user = ?", false).OrderBy("id").Find(&orgs)
}
