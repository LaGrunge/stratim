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
	"xorm.io/builder"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (s storage) ReposActingAs(userID int64) ([]*model.Repo, error) {
	repos := make([]*model.Repo, 0)
	return repos, s.engine.Cols("id", "org_id", "full_name", "forge_state").
		Where("user_id = ? AND active = ?", userID, true).Asc("full_name").Find(&repos)
}

func (s storage) RepoCountsByUser() (map[int64]model.RepoCounts, error) {
	return s.repoCounts("user_id")
}

func (s storage) RepoCountsByOrg() (map[int64]model.RepoCounts, error) {
	return s.repoCounts("org_id")
}

// repoCounts counts the repos by that column.
func (s storage) repoCounts(by string) (map[int64]model.RepoCounts, error) {
	var of []struct {
		By     int64            `xorm:"'by_id'"`
		Active bool             `xorm:"'active'"`
		State  model.ForgeState `xorm:"'forge_state'"`
		Repos  int              `xorm:"'repos'"`
	}
	err := s.engine.Table(new(model.Repo)).Select(by + " AS by_id, active, forge_state, COUNT(*) AS repos").
		GroupBy(by + ", active, forge_state").Find(&of)
	count := make(map[int64]model.RepoCounts, len(of))
	for _, o := range of {
		n := count[o.By]
		switch {
		case !o.Active:
			n.Off += o.Repos
		case o.State == model.ForgeNoAccess:
			n.Refused += o.Repos
			fallthrough
		default:
			n.Active += o.Repos
		}
		count[o.By] = n
	}
	return count, err
}

func (s storage) ReposOfServer() ([]*model.Repo, error) {
	repos := make([]*model.Repo, 0)
	return repos, s.engine.Cols(append([]string{"id", "user_id", "forge_id", "full_name", "active"}, forgeCheckCols...)...).
		Asc("full_name").Find(&repos)
}

func (s storage) ActiveBotTokens(now int64) (map[int64]int64, error) {
	var of []struct {
		OwnerID int64 `xorm:"owner_id"`
		Tokens  int64 `xorm:"tokens"`
	}
	err := s.engine.Table(new(model.BotToken)).Select("owner_id, COUNT(*) AS tokens").
		Where("revoked = 0 AND expires > ?", now).GroupBy("owner_id").Find(&of)
	count := make(map[int64]int64, len(of))
	for _, o := range of {
		count[o.OwnerID] = o.Tokens
	}
	return count, err
}

func (s storage) OrgContents(orgID int64) (*model.OrgContents, error) {
	has, ofOrg := new(model.OrgContents), builder.Eq{"org_id": orgID}
	for _, of := range []struct {
		n     *int64
		where builder.Cond
		bean  any
	}{
		{&has.Repos, ofOrg, new(model.Repo)},
		{&has.Pipelines, builder.In("repo_id", builder.Select("id").From("repos").Where(ofOrg)), new(model.Pipeline)},
		{&has.Secrets, ofOrg, new(model.Secret)},
		{&has.Registries, ofOrg, new(model.Registry)},
		{&has.Agents, ofOrg, new(model.Agent)},
	} {
		n, err := s.engine.Where(of.where).Count(of.bean)
		if err != nil {
			return nil, err
		}
		*of.n = n
	}
	return has, nil
}

func (s storage) OrgLostWithUser(user *model.User) (*model.Org, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	if own, err := orgOfUserAlone(sess, user); err != nil || !own {
		return nil, err
	}
	org := new(model.Org)
	return org, wrapGet(sess.ID(user.OrgID).Get(org))
}
