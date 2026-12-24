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

const orderRegistriesBy = "id"

func (s storage) RegistryFind(repo *model.Repo, addr string) (*model.Registry, error) {
	reg := new(model.Registry)
	return reg, wrapGet(s.engine.Where(
		builder.Eq{"repo_id": repo.ID, "address": addr},
	).Get(reg))
}

func (s storage) RegistryList(repo *model.Repo, includeGlobalAndOrg bool, p *model.ListOptionsWithAll) ([]*model.Registry, error) {
	var regs []*model.Registry
	var cond builder.Cond = builder.Eq{"repo_id": repo.ID}
	if includeGlobalAndOrg {
		cond = around(repo)
	}
	return regs, s.paginate(p).Where(cond).OrderBy(orderRegistriesBy).Find(&regs)
}

func (s storage) RegistriesAround(repo *model.Repo) ([]*model.Registry, error) {
	var all []*model.Registry
	return all, s.engine.Omit("password").Where(around(repo)).OrderBy(orderRegistriesBy).Find(&all)
}

func (s storage) RegistryListAll() ([]*model.Registry, error) {
	var registries []*model.Registry
	return registries, s.engine.Find(&registries)
}

func (s storage) RegistryCreate(registry *model.Registry, by model.ChangedBy) error {
	id := registry.ID
	return s.changeLogged(by, func(sess *xorm.Session) (model.SettingsOf, []*model.SettingsEntry, error) {
		registry.ID = id // a try rolled back may have set another
		err := wrapInsert(sess.Insert(registry))
		return ofLevel(registry.RepoID, registry.OrgID), []*model.SettingsEntry{model.RegistryEntry(nil, registry)}, err
	})
}

// RegistryUpdate has change change the registry as it is stored, which nobody else does
// meanwhile, and tells in registry what is stored then. An error of change changes nothing.
func (s storage) RegistryUpdate(registry *model.Registry, by model.ChangedBy, change func(*model.Registry) error) error {
	var is *model.Registry
	err := s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		is = new(model.Registry)
		if err := wrapGet(s.forUpdate(sess.ID(registry.ID)).Get(is)); err != nil {
			return of, nil, err
		}
		was := *is
		if err := change(is); err != nil {
			return of, nil, err
		}
		_, err = sess.ID(is.ID).AllCols().Update(is)
		return ofLevel(is.RepoID, is.OrgID), []*model.SettingsEntry{model.RegistryEntry(&was, is)}, err
	})
	if err == nil {
		*registry = *is
	}
	return err
}

func (s storage) RegistryDelete(registry *model.Registry, by model.ChangedBy) error {
	return s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		was := new(model.Registry)
		if err := wrapGet(s.forUpdate(sess.ID(registry.ID)).Get(was)); err != nil {
			return of, nil, err
		}
		err = wrapDelete(sess.ID(registry.ID).Delete(new(model.Registry)))
		return ofLevel(was.RepoID, was.OrgID), []*model.SettingsEntry{model.RegistryEntry(was, nil)}, err
	})
}

func (s storage) OrgRegistryFind(orgID int64, name string) (*model.Registry, error) {
	registry := new(model.Registry)
	return registry, wrapGet(s.engine.Where(
		builder.Eq{"org_id": orgID, "address": name},
	).Get(registry))
}

func (s storage) OrgRegistryList(orgID int64, p *model.ListOptionsWithAll) ([]*model.Registry, error) {
	registries := make([]*model.Registry, 0)
	return registries, s.paginate(p).Where("org_id = ?", orgID).OrderBy(orderRegistriesBy).Find(&registries)
}

func (s storage) GlobalRegistryFind(name string) (*model.Registry, error) {
	registry := new(model.Registry)
	return registry, wrapGet(s.engine.Where(
		builder.Eq{"org_id": 0, "repo_id": 0, "address": name},
	).Get(registry))
}

func (s storage) GlobalRegistryList(p *model.ListOptionsWithAll) ([]*model.Registry, error) {
	registries := make([]*model.Registry, 0)
	return registries, s.paginate(p).Where(
		builder.Eq{"org_id": 0, "repo_id": 0},
	).OrderBy(orderRegistriesBy).Find(&registries)
}
