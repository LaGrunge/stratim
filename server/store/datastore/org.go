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
	"errors"
	"fmt"
	"slices"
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
	return wrapInsert(sess.Nullable("forge_remote_id").Insert(org))
}

func (s storage) OrgGet(id int64) (*model.Org, error) {
	org := new(model.Org)
	return org, wrapGet(s.engine.ID(id).Get(org))
}

func (s storage) OrgUpdate(org *model.Org, cols ...string) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		return s.orgUpdate(sess, org, cols...)
	})
}

func (s storage) orgUpdate(sess *xorm.Session, org *model.Org, cols ...string) error {
	if len(cols) == 0 || slices.Contains(cols, "name") {
		if err := orgNameFree(sess, org); err != nil {
			return err
		}
	}
	q := sess.ID(org.ID)
	if len(cols) > 0 {
		q = q.Cols(cols...)
	} else {
		// the settings are SettingsPatch's alone: an org loaded before one must not
		// write back those of then; nor the ID on the forge, OrgSetRemoteID's
		q = q.AllCols().Omit("settings", "forge_remote_id")
	}
	return orgNameErr(q.Update(org))
}

// orgNameFree is ErrOrgNameTaken when another organization of the forge has the name, in
// any case, which the index of a database may not tell.
func orgNameFree(sess *xorm.Session, org *model.Org) error {
	taken, err := sess.Where("LOWER(name) = ? AND forge_id = ? AND id <> ?", strings.ToLower(org.Name), org.ForgeID, org.ID).Exist(new(model.Org))
	if err == nil && taken {
		err = types.ErrOrgNameTaken
	}
	return err
}

// orgNameErr is the error of an update of the name of an organization.
func orgNameErr(n int64, err error) error {
	err = wrapInsert(n, err)
	if errors.Is(err, types.ErrInsertDuplicateDetected) {
		return types.ErrOrgNameTaken
	}
	return err
}

func (s storage) OrgDelete(id int64, repoIDs []int64) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		return txErr(s.orgDelete(sess, id, repoIDs))
	})
}

// orgDelete deletes the organization with what is of it, the row and its journal all or
// none, though sess be in no transaction. Its repos are those of the IDs alone, else it is
// types.ErrOrgReposChanged: nothing is deleted when another one is there at first, and the
// organization stays when one comes later.
func (s storage) orgDelete(sess *xorm.Session, id int64, repoIDs []int64) (err error) {
	if id == 0 {
		return fmt.Errorf("delete no organization: %w", types.ErrRecordNotExist) // the secrets of the server have it
	}

	var repos []*model.Repo
	if err := sess.Where("org_id = ?", id).Find(&repos); err != nil {
		return err
	}

	if slices.ContainsFunc(repos, func(repo *model.Repo) bool { return !slices.Contains(repoIDs, repo.ID) }) {
		return types.ErrOrgReposChanged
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
	// none comes from here on: RepoMove locks the row. Read as it is now, not as the
	// transaction began.
	var came []int64
	if err := s.forUpdate(sess.Table(new(model.Repo)).Where("org_id = ?", id)).Cols("id").Find(&came); err != nil {
		return err
	}
	if len(came) > 0 {
		return types.ErrOrgReposChanged
	}
	for _, of := range []any{new(model.Secret), new(model.Registry), new(model.Agent)} {
		if _, err := sess.Where("org_id = ?", id).Delete(of); err != nil {
			return err
		}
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

func (s storage) OrgOfOwner(forgeID int64, owner model.ForgeRemoteID) (org *model.Org, err error) {
	return org, retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if org, err = s.orgOfOwner(sess, forgeID, owner, nil); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

// orgOfOwner is OrgOfOwner; user is the one who is known to have the ID, nil for the one
// it is stored of.
func (s storage) orgOfOwner(sess *xorm.Session, forgeID int64, owner model.ForgeRemoteID, user *model.User) (*model.Org, error) {
	if !owner.IsValid() {
		return nil, types.ErrRecordNotExist
	}
	org := new(model.Org)
	if err := wrapGet(sess.Where("forge_id = ? AND forge_remote_id = ?", forgeID, owner).Get(org)); !errors.Is(err, types.ErrRecordNotExist) {
		return org, err
	}
	if user == nil {
		user = new(model.User)
		if err := wrapGet(sess.Where("forge_id = ? AND forge_remote_id = ?", forgeID, owner).Get(user)); err != nil {
			return nil, err
		}
	}
	if user.OrgID == 0 {
		return nil, types.ErrRecordNotExist
	}
	org = new(model.Org)
	if err := wrapGet(sess.Where("id = ? AND forge_id = ? AND forge_remote_id IS NULL", user.OrgID, forgeID).Get(org)); err != nil {
		return nil, err
	}
	shared, err := sess.Where("org_id = ? AND id <> ?", org.ID, user.ID).Exist(new(model.User))
	if err != nil {
		return nil, err
	}
	if shared {
		return nil, types.ErrRecordNotExist
	}
	org.ForgeRemoteID = owner
	return org, s.orgSetRemoteID(sess, org.ID, owner)
}

func (s storage) OrgSetRemoteID(id int64, remoteID model.ForgeRemoteID) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		return s.orgSetRemoteID(sess, id, remoteID)
	})
}

func (s storage) orgSetRemoteID(sess *xorm.Session, id int64, remoteID model.ForgeRemoteID) error {
	n, err := sess.Where("id = ? AND forge_remote_id IS NULL", id).Cols("forge_remote_id").Update(&model.Org{ForgeRemoteID: remoteID})
	if err != nil {
		return lockErr(wrapInsert(n, err))
	}
	if n == 0 {
		// it may have been given the same one meanwhile
		return wrapGet(sess.Where("id = ? AND forge_remote_id = ?", id, remoteID).Get(new(model.Org)))
	}
	return nil
}

func (s storage) OrgIsEmpty(id int64, user model.ForgeRemoteID) (bool, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	return s.orgIsEmpty(sess, id, user)
}

func (s storage) orgIsEmpty(sess *xorm.Session, id int64, user model.ForgeRemoteID) (bool, error) {
	org := new(model.Org)
	if err := wrapGet(sess.ID(id).Get(org)); err != nil {
		return false, err
	}
	if org.RequireOrgAgents || org.Settings != "" && org.Settings != "{}" {
		return false, nil
	}
	// a user whose ID is not known has it by the name alone
	if exist, err := sess.Where("org_id = ?", id).NotIn("forge_remote_id", user, "", "0").Exist(new(model.User)); err != nil || exist {
		return false, err
	}
	return orgHasNothing(sess, id)
}

// orgHasNothing tells whether no repo, agent, secret or registry is of the organization.
func orgHasNothing(sess *xorm.Session, id int64) (bool, error) {
	for _, of := range []any{new(model.Repo), new(model.Agent), new(model.Secret), new(model.Registry)} {
		if exist, err := sess.Where("org_id = ?", id).Exist(of); err != nil || exist {
			return false, err
		}
	}
	return true, nil
}

func (s storage) OrgOfUser(user *model.User) (org *model.Org, err error) {
	return org, retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if org, err = s.orgOfUser(sess, user); err != nil {
			return lockErr(err)
		}
		if user.ID != 0 {
			if err := userColsErr(sess.ID(user.ID).Cols("org_id", "login").Update(&model.User{OrgID: org.ID, Login: user.Login})); err != nil {
				return lockErr(err)
			}
		}
		return lockErr(sess.Commit())
	})
}

func (s storage) orgOfUser(sess *xorm.Session, user *model.User) (*model.Org, error) {
	org, err := s.orgOfOwner(sess, user.ForgeID, user.ForgeRemoteID, user)
	if errors.Is(err, types.ErrRecordNotExist) {
		org, err = s.orgFindByName(sess, user.Login, user.ForgeID)
		if errors.Is(err, types.ErrRecordNotExist) {
			org = &model.Org{Name: user.Login, ForgeID: user.ForgeID, ForgeRemoteID: user.ForgeRemoteID, IsUser: true}
			return org, s.orgCreate(org, sess)
		}
		if err != nil {
			return nil, err
		}
		// it may have been made theirs since it was looked for by the ID
		theirs := user.ForgeRemoteID.IsValid() && org.ForgeRemoteID == user.ForgeRemoteID
		if !theirs {
			if empty, err := s.orgIsEmpty(sess, org.ID, user.ForgeRemoteID); err != nil {
				return nil, err
			} else if !empty || org.ForgeRemoteID.IsValid() {
				return nil, types.ErrOrgNameTaken
			}
		}
		if user.ForgeRemoteID.IsValid() && !theirs {
			if err := s.orgSetRemoteID(sess, org.ID, user.ForgeRemoteID); err != nil {
				return nil, err
			}
			org.ForgeRemoteID = user.ForgeRemoteID
		}
	}
	if err != nil || org.Name == user.Login && org.IsUser {
		return org, err
	}
	org.Name, org.IsUser = user.Login, true
	return org, s.orgUpdate(sess, org, "name", "is_user")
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

func (s storage) OrgNames(ids ...int64) (map[int64]*model.Org, error) {
	orgs := make(map[int64]*model.Org, len(ids))
	for batch := range slices.Chunk(ids, pipelinesBatch) {
		var found []*model.Org
		if err := s.engine.Cols("id", "forge_id", "name").In("id", batch).Find(&found); err != nil {
			return nil, err
		}
		for _, org := range found {
			orgs[org.ID] = org
		}
	}
	return orgs, nil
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
	return orgs, s.engine.Cols("id", "forge_id", "forge_remote_id", "name", "is_user").
		Where(builder.Eq{"id": user.OrgID}.Or(builder.Eq{"is_user": false}.And(builder.In("id", pulled)))).
		Asc("name", "id").Find(&orgs)
}

func (s storage) OrgList(p *model.ListOptionsWithAll) ([]*model.Org, error) {
	var orgs []*model.Org
	return orgs, s.paginate(p).Where("is_user = ?", false).OrderBy("id").Find(&orgs)
}
