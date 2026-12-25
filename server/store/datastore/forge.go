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
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (s storage) ForgeGet(id int64) (*model.Forge, error) {
	forge := new(model.Forge)
	return forge, wrapGet(s.engine.ID(id).Get(forge))
}

func (s storage) ForgeList(p *model.ListOptionsWithAll) ([]*model.Forge, error) {
	forges := make([]*model.Forge, 0, 10)
	return forges, s.paginate(p).Find(&forges)
}

func (s storage) ForgeCreate(forge *model.Forge) error {
	// only Insert set auto created ID back to object
	return wrapInsert(s.engine.Insert(forge))
}

func (s storage) ForgeUpdate(forge *model.Forge) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}

		q := sess.ID(forge.ID)
		switch s.engine.Dialect().URI().DBType {
		case schemas.MYSQL, schemas.POSTGRES:
			q = q.ForUpdate()
		default: // sqlite: one write at a time
		}
		was := new(model.Forge)
		if err := wrapGet(q.Get(was)); err != nil {
			return lockErr(err)
		}
		if err := wrapUpdate(sess.ID(forge.ID).AllCols().Update(forge)); err != nil {
			return lockErr(err)
		}
		if !was.SameTarget(forge) {
			_, err := sess.Table(new(model.User)).Where("forge_id = ?", forge.ID).
				Update(map[string]any{"access_token": "", "refresh_token": "", "expiry": 0})
			if err != nil {
				return lockErr(err)
			}
		}
		return lockErr(sess.Commit())
	})
}

func (s storage) ForgeDelete(forge *model.Forge) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return err
		}

		if err := wrapDelete(sess.ID(forge.ID).Delete(new(model.Forge))); err != nil {
			return err
		}

		return sess.Commit()
	})
}

func (s storage) ForgeUses() (map[int64]model.ForgeUse, error) {
	uses := make(map[int64]model.ForgeUse)
	for _, of := range []struct {
		table any
		add   func(use *model.ForgeUse, count int64)
	}{
		{new(model.Repo), func(use *model.ForgeUse, count int64) { use.Repos = count }},
		{new(model.User), func(use *model.ForgeUse, count int64) { use.Users = count }},
	} {
		var counts []struct {
			ForgeID int64 `xorm:"forge_id"`
			Count   int64 `xorm:"count"`
		}
		if err := s.engine.Table(of.table).Select("forge_id, COUNT(*) AS count").GroupBy("forge_id").Find(&counts); err != nil {
			return nil, err
		}
		for _, c := range counts {
			use := uses[c.ForgeID]
			of.add(&use, c.Count)
			uses[c.ForgeID] = use
		}
	}
	return uses, nil
}
