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
	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const orderSecretsBy = "name"

func (s storage) SecretFind(repo *model.Repo, name string) (*model.Secret, error) {
	secret := new(model.Secret)
	return secret, wrapGet(s.engine.Where(
		builder.Eq{"repo_id": repo.ID, "name": name},
	).Get(secret))
}

func (s storage) SecretList(repo *model.Repo, includeGlobalAndOrgSecrets bool, p *model.ListOptionsWithAll) ([]*model.Secret, error) {
	var secrets []*model.Secret
	var cond builder.Cond = builder.Eq{"repo_id": repo.ID}
	if includeGlobalAndOrgSecrets {
		cond = cond.Or(builder.Eq{"org_id": repo.OrgID, "repo_id": 0}).
			Or(builder.Eq{"org_id": 0, "repo_id": 0})
	}
	return secrets, s.paginate(p).Where(cond).OrderBy(orderSecretsBy).Find(&secrets)
}

func (s storage) SecretListAll() ([]*model.Secret, error) {
	var secrets []*model.Secret
	return secrets, s.engine.Find(&secrets)
}

func (s storage) SecretCreate(secret *model.Secret, by model.ChangedBy) error {
	id := secret.ID
	return s.changeLogged(by, func(sess *xorm.Session) (model.SettingsOf, []*model.SettingsEntry, error) {
		secret.ID = id // a try rolled back may have set another
		err := wrapInsert(sess.Insert(secret))
		return ofLevel(secret.RepoID, secret.OrgID), []*model.SettingsEntry{model.SecretEntry(nil, secret)}, err
	})
}

// SecretUpdate has change change the secret as it is stored, which nobody else does
// meanwhile, and tells in secret what is stored then. An error of change changes nothing.
func (s storage) SecretUpdate(secret *model.Secret, by model.ChangedBy, change func(*model.Secret) error) error {
	var is *model.Secret
	err := s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		is = new(model.Secret)
		if err := wrapGet(s.forUpdate(sess.ID(secret.ID)).Get(is)); err != nil {
			return of, nil, err
		}
		was := *is
		if err := change(is); err != nil {
			return of, nil, err
		}
		_, err = sess.ID(is.ID).AllCols().Update(is)
		return ofLevel(is.RepoID, is.OrgID), []*model.SettingsEntry{model.SecretEntry(&was, is)}, err
	})
	if err == nil {
		*secret = *is
	}
	return err
}

func (s storage) SecretDelete(secret *model.Secret, by model.ChangedBy) error {
	return s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		was := new(model.Secret)
		if err := wrapGet(s.forUpdate(sess.ID(secret.ID)).Get(was)); err != nil {
			return of, nil, err
		}
		err = wrapDelete(sess.ID(secret.ID).Delete(new(model.Secret)))
		return ofLevel(was.RepoID, was.OrgID), []*model.SettingsEntry{model.SecretEntry(was, nil)}, err
	})
}

func (s storage) OrgSecretFind(orgID int64, name string) (*model.Secret, error) {
	secret := new(model.Secret)
	return secret, wrapGet(s.engine.Where(
		builder.Eq{"org_id": orgID, "name": name},
	).Get(secret))
}

func (s storage) OrgSecretList(orgID int64, p *model.ListOptionsWithAll) ([]*model.Secret, error) {
	secrets := make([]*model.Secret, 0)
	return secrets, s.paginate(p).Where("org_id = ?", orgID).OrderBy(orderSecretsBy).Find(&secrets)
}

func (s storage) GlobalSecretFind(name string) (*model.Secret, error) {
	secret := new(model.Secret)
	return secret, wrapGet(s.engine.Where(
		builder.Eq{"org_id": 0, "repo_id": 0, "name": name},
	).Get(secret))
}

func (s storage) GlobalSecretList(p *model.ListOptionsWithAll) ([]*model.Secret, error) {
	secrets := make([]*model.Secret, 0)
	return secrets, s.paginate(p).Where(
		builder.Eq{"org_id": 0, "repo_id": 0},
	).OrderBy(orderSecretsBy).Find(&secrets)
}
