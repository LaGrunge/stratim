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
	"xorm.io/xorm"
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
	return s.forgeUpdate(forge, func(was *model.Forge) bool { return !was.SameTarget(forge) })
}

func (s storage) ForgeUpdateOfEnv(forge *model.Forge, another bool) error {
	return s.forgeUpdate(forge, func(*model.Forge) bool { return another })
}

// forgeUpdate clears the tokens of the users of the forge if they are over with what it was.
func (s storage) forgeUpdate(forge *model.Forge, over func(was *model.Forge) bool) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return lockErr(err)
		}

		was, err := s.lockForge(sess, forge.ID)
		if err != nil {
			return lockErr(err)
		}
		if err := wrapUpdate(sess.ID(forge.ID).AllCols().Update(forge)); err != nil {
			return lockErr(err)
		}
		if over(was) {
			_, err := sess.Table(new(model.User)).Where("forge_id = ?", forge.ID).
				Update(map[string]any{"access_token": "", "refresh_token": "", "expiry": 0})
			if err != nil {
				return lockErr(err)
			}
		}
		return lockErr(sess.Commit())
	})
}

// lockForge is the forge as it is stored, which no other write changes until the
// transaction ends.
func (s storage) lockForge(sess *xorm.Session, id int64) (*model.Forge, error) {
	q := sess.ID(id)
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL, schemas.POSTGRES:
		q = q.ForUpdate()
	default: // sqlite: one write at a time
	}
	forge := new(model.Forge)
	return forge, wrapGet(q.Get(forge))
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
