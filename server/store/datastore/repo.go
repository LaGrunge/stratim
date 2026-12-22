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
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/rs/zerolog/log"
	"xorm.io/builder"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) GetRepo(id int64) (*model.Repo, error) {
	repo := new(model.Repo)
	return repo, wrapGet(s.engine.ID(id).Get(repo))
}

func (s storage) GetRepoForgeID(forgeID int64, remoteID model.ForgeRemoteID) (*model.Repo, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	return s.getRepoForgeID(sess, forgeID, remoteID)
}

func (s storage) getRepoForgeID(e *xorm.Session, forgeID int64, remoteID model.ForgeRemoteID) (*model.Repo, error) {
	repo := new(model.Repo)
	return repo, wrapGet(e.Where("forge_id = ? AND forge_remote_id = ?", forgeID, remoteID).Get(repo))
}

func (s storage) GetRepoNameFallback(forgeID int64, remoteID model.ForgeRemoteID, fullName string) (*model.Repo, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	return s.getRepoNameFallback(sess, forgeID, remoteID, fullName)
}

func (s storage) getRepoNameFallback(e *xorm.Session, forgeID int64, remoteID model.ForgeRemoteID, fullName string) (*model.Repo, error) {
	repo, err := s.getRepoForgeID(e, forgeID, remoteID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return s.getRepoName(e, fullName)
	}
	return repo, err
}

func (s storage) GetRepoName(fullName string) (*model.Repo, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	repo, err := s.getRepoName(sess, fullName)
	if errors.Is(err, types.ErrRecordNotExist) {
		// the repository does not exist, so look for a redirection
		redirect, err := s.getRedirection(sess, fullName)
		if err != nil {
			return nil, err
		}
		return s.GetRepo(redirect.RepoID)
	}
	return repo, err
}

// getRepoName finds a repo by its full name in any case. On MySQL and
// MariaDB a column of a collation that ignores case compares so already, and
// the plain comparison finds it by the index on full_name, where LOWER would
// read every row; a column of another collation is compared by LOWER, as on
// Postgres and SQLite, whose tables of repos are small.
func (s storage) getRepoName(e *xorm.Session, fullName string) (*model.Repo, error) {
	repo := new(model.Repo)
	if s.fullNameIgnoresCase() {
		return repo, wrapGet(e.Where(builder.Eq{"full_name": fullName}).Get(repo))
	}
	return repo, wrapGet(e.Where("LOWER(full_name) = ?", strings.ToLower(fullName)).Get(repo))
}

// nameCase tells, by engine, whether the full names of repos compare without
// case: once known.
var nameCase sync.Map

// fullNameIgnoresCase tells whether the column of the full names of repos is of
// a collation that ignores case, as MySQL and MariaDB make it by default;
// false on other databases, and when it cannot be told.
func (s storage) fullNameIgnoresCase() bool {
	if s.engine.Dialect().URI().DBType != schemas.MYSQL {
		return false
	}
	if known, ok := nameCase.Load(s.engine); ok {
		ci, _ := known.(bool)
		return ci
	}
	var collation string
	has, err := s.engine.SQL("SELECT COLLATION_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?",
		new(model.Repo).TableName(), "full_name").Get(&collation)
	if err != nil || !has {
		return false // asked again next time
	}
	ci := strings.HasSuffix(strings.ToLower(collation), "_ci")
	if !ci {
		log.Warn().Str("collation", collation).Msg("the full names of repos compare by case: repos are found by name by reading them all")
	}
	nameCase.Store(s.engine, ci)
	return ci
}

func (s storage) GetRepoCount() (int64, error) {
	return s.engine.Where(builder.Eq{"active": true}).Count(new(model.Repo))
}

func (s storage) CreateRepo(repo *model.Repo) error {
	switch {
	case repo.Name == "":
		return fmt.Errorf("repo name is empty")
	case repo.Owner == "":
		return fmt.Errorf("repo owner is empty")
	case repo.FullName == "":
		return fmt.Errorf("repo full name is empty")
	}
	// only Insert set auto created ID back to object
	return wrapInsert(s.engine.Insert(repo))
}

// UpdateRepo writes the repo. One that is of another repo of its forge than
// before loses its pull requests: they are of that one.
func (s storage) UpdateRepo(repo *model.Repo) error {
	// crons_from is CronApplyConfig's alone: a repo loaded before an apply
	// must not write back an older one
	update := func(sess *xorm.Session) error {
		return wrapUpdate(sess.ID(repo.ID).AllCols().Omit("crons_from").Update(repo))
	}
	return retryWrite(func() error {
		moved, err := s.engine.Table("repos").Where("id = ? AND forge_remote_id <> ?", repo.ID, repo.ForgeRemoteID).Exist()
		if err != nil {
			return lockErr(err)
		}
		sess := s.engine.NewSession()
		defer sess.Close()
		if !moved {
			return update(sess)
		}
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		// the repo first: its row is what a write of its pull requests locks
		if err := update(sess); err != nil {
			return err
		}
		if err := deletePulls(sess, repo.ID); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

func (s storage) DeleteRepo(repo *model.Repo) error {
	return retryWrite(func() error {
		return s.deleteRepo(s.engine.NewSession(), repo)
	})
}

func (s storage) deleteRepo(sess *xorm.Session, repo *model.Repo) error {
	if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.Config)); err != nil {
		return err
	}
	if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.Perm)); err != nil {
		return err
	}
	if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.Registry)); err != nil {
		return err
	}
	if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.Secret)); err != nil {
		return err
	}
	if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.Redirection)); err != nil {
		return err
	}

	// delete related pipelines
	for {
		pipelineIDs := make([]int64, 0, perPage)
		if err := sess.Limit(perPage).Table("pipelines").Cols("id").Where("repo_id = ?", repo.ID).Find(&pipelineIDs); err != nil {
			return err
		}
		if len(pipelineIDs) == 0 {
			break
		}

		for i := range pipelineIDs {
			if err := s.deletePipeline(sess, pipelineIDs[i]); err != nil {
				return err
			}
		}
	}

	return deleteRepoRow(sess, repo.ID)
}

// deleteRepoRow deletes a repo, its pull requests and its statistics, all or
// none. The repo goes first: its row is what a write of its pull requests and
// a count of its pipelines lock, and none is made once it is gone.
func deleteRepoRow(sess *xorm.Session, repoID int64) (err error) {
	if !sess.IsInTx() {
		if err := sess.Begin(); err != nil {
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
	if err := wrapDelete(sess.ID(repoID).Delete(new(model.Repo))); err != nil {
		return err
	}
	if err := deletePulls(sess, repoID); err != nil {
		return err
	}
	for _, bean := range []any{new(model.StatsPipeline), new(model.StatsDay)} {
		if _, err := sess.Where("repo_id = ?", repoID).Delete(bean); err != nil {
			return err
		}
	}
	return nil
}

// RepoList list all repos where permissions for specific user are stored
// TODO: paginate
func (s storage) RepoList(user *model.User, owned, active bool, f *model.RepoFilter) ([]*model.Repo, error) {
	repos := make([]*model.Repo, 0)
	sess := s.engine.Table("repos").
		Join("INNER", "perms", "perms.repo_id = repos.id").
		Where("perms.user_id = ?", user.ID)
	if owned {
		sess = sess.And(builder.Eq{"perms.push": true}.Or(builder.Eq{"perms.admin": true}))
	}
	if active {
		sess = sess.And(builder.Eq{"repos.active": true})
	}
	if f != nil && f.Name != "" {
		sess = sess.And(builder.Eq{"repos.name": f.Name})
	}
	return repos, sess.
		Asc("full_name").
		Find(&repos)
}

// RepoListAll list all repos.
func (s storage) RepoListAll(active bool, p *model.ListOptionsWithAll) ([]*model.Repo, error) {
	repos := make([]*model.Repo, 0)
	sess := s.paginate(p).Table("repos")
	if active {
		sess = sess.And(builder.Eq{"repos.active": true})
	}
	return repos, sess.
		Asc("full_name").
		Find(&repos)
}
