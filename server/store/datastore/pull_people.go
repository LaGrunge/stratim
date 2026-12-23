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
	"slices"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// PullPeople gives who took part in the pull requests of the repos since then
// (unix seconds), one of each repo they did.
func (s storage) PullPeople(repoIDs []int64, since int64) ([]*model.PullPerson, error) {
	people := []*model.PullPerson{}
	if len(repoIDs) == 0 {
		return people, nil
	}
	err := s.engine.In("repo_id", repoIDs).And("last_at >= ?", since).Asc("login_key", "repo_id").Find(&people)
	return people, err
}

// PullSyncs tells how far the pull requests of the repos follow their forges:
// none of a repo never read.
func (s storage) PullSyncs(repoIDs []int64) ([]*model.PullSync, error) {
	syncs := []*model.PullSync{}
	if len(repoIDs) == 0 {
		return syncs, nil
	}
	err := s.engine.In("repo_id", repoIDs).Find(&syncs)
	return syncs, err
}

// PullReviewSyncs tells how the reads of the reviews of the repos stand: none of a
// repo whose reviews were never asked for.
func (s storage) PullReviewSyncs(repoIDs []int64) ([]*model.PullReviewSync, error) {
	syncs := []*model.PullReviewSync{}
	if len(repoIDs) == 0 {
		return syncs, nil
	}
	err := s.engine.In("repo_id", repoIDs).Find(&syncs)
	return syncs, err
}

// keepPeople keeps who took part in the pull request, in the transaction that
// writes it. One known to have since is not written again, see
// model.PullPersonStep.
func keepPeople(sess *xorm.Session, row *model.Pull) error {
	if row.AuthorBot && row.Author != "" {
		// taken for a person until its forge told
		if _, err := sess.Where("repo_id = ? AND login_key = ?", row.RepoID, model.PersonKey(row.Author)).Delete(new(model.PullPerson)); err != nil {
			return lockErr(err)
		}
	}
	people := row.People()
	if len(people) == 0 {
		return nil
	}
	keys := make([]string, len(people))
	for i, p := range people {
		keys[i] = p.LoginKey
	}
	var kept []*model.PullPerson
	if err := sess.Where("repo_id = ?", row.RepoID).In("login_key", keys).Find(&kept); err != nil {
		return lockErr(err)
	}
	for _, p := range people {
		i := slices.IndexFunc(kept, func(k *model.PullPerson) bool { return k.LoginKey == p.LoginKey })
		if i < 0 {
			if _, err := sess.Insert(p); err != nil {
				return wrapInsert(0, err)
			}
			continue
		}
		was := kept[i]
		if p.LastAt < was.LastAt+model.PullPersonStep && (was.Avatar != "" || p.Avatar == "") {
			continue
		}
		p.LastAt = max(p.LastAt, was.LastAt)
		if p.Avatar == "" {
			p.Avatar = was.Avatar
		}
		if _, err := sess.ID(was.ID).Cols("login", "avatar", "last_at").Update(p); err != nil {
			return lockErr(err)
		}
	}
	return nil
}
