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
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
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

func (s storage) RepoFindMany(ids []int64, fullNames []string) ([]*model.Repo, error) {
	var conds []builder.Cond
	if len(ids) > 0 {
		conds = append(conds, builder.In("id", ids))
	}
	if len(fullNames) > 0 {
		column, names := "full_name", fullNames
		if !s.fullNameIgnoresCase() { // as getRepoName compares them
			column, names = "LOWER(full_name)", make([]string, 0, len(fullNames))
			for _, name := range fullNames {
				names = append(names, strings.ToLower(name))
			}
		}
		conds = append(conds, builder.In(column, names))
	}
	repos := make([]*model.Repo, 0, len(ids)+len(fullNames))
	if len(conds) == 0 {
		return repos, nil
	}
	return repos, s.engine.Where(builder.Or(conds...)).Find(&repos)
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
	// must not write back an older one; nor the settings, SettingsPatch's,
	// nor what RepoForgeChecked and RepoMove write
	update := func(sess *xorm.Session) error {
		return wrapUpdate(sess.ID(repo.ID).AllCols().Omit(append([]string{"crons_from", "settings", "owner", "name", "full_name", "org_id"}, forgeCheckCols...)...).Update(repo))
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

// repoToldCols are the columns the forge tells with each webhook.
var repoToldCols = []string{"avatar", "forge_url", "clone", "clone_ssh", "branch", "pr_enabled", "forge_visibility", "private"}

func (s storage) RepoTold(repo *model.Repo) error {
	return retryWrite(func() error {
		return wrapUpdate(s.engine.ID(repo.ID).And("forge_remote_id = ?", repo.ForgeRemoteID).Cols(repoToldCols...).Update(repo))
	})
}

func (s storage) RepoContents(repoID int64) (*model.RepoContents, error) {
	has := new(model.RepoContents)
	for _, of := range []struct {
		n     *int64
		where builder.Eq
		bean  any
	}{
		{&has.Pipelines, builder.Eq{}, new(model.Pipeline)},
		{&has.Secrets, builder.Eq{}, new(model.Secret)},
		{&has.Registries, builder.Eq{}, new(model.Registry)},
		{&has.Crons, builder.Eq{"managed": false}, new(model.Cron)},
	} {
		n, err := s.engine.Where(builder.Eq{"repo_id": repoID}).And(of.where).Count(of.bean)
		if err != nil {
			return nil, err
		}
		*of.n = n
	}
	return has, nil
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
	if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.UnrunPush)); err != nil {
		return err
	}
	if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.SecretAsks)); err != nil {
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

	return s.deleteRepoRow(sess, repo.ID)
}

// countedBatch are the most rows of what is counted of a repo that one
// statement deletes: the writes of the other repos go between.
const countedBatch = 1000

// seriesBatch are the steps whose runs are looked for at once.
const seriesBatch = 100

// deleteRepoRow deletes a repo, its pull requests and what is counted of it.
// Most of what is counted goes before, a batch at a time, each on its own
// unless sess is in a transaction. Then the repo goes with the rest, all or
// none, and first: its row is what a write of its pull requests and a count of
// its pipelines lock, and none is made once it is gone.
func (s storage) deleteRepoRow(sess *xorm.Session, repoID int64) (err error) {
	if err := deleteCounted(sess, repoID); err != nil {
		return err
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
	if err := wrapDelete(sess.ID(repoID).Delete(new(model.Repo))); err != nil {
		return err
	}
	// after the row of the repo: who takes a number looks for that once it has it
	if _, err := sess.Where("repo_id = ?", repoID).Delete(new(model.PipelineNumber)); err != nil {
		return err
	}
	if _, err := sess.Where("repo_id = ?", repoID).Delete(new(model.Cron)); err != nil {
		return err
	}
	if err := deletePulls(sess, repoID); err != nil {
		return err
	}
	if err := deleteSettingsLog(sess, model.SettingsOf{Level: model.SettingsRepo, ID: repoID}); err != nil {
		return err
	}
	if err := deleteCounted(sess, repoID); err != nil {
		return err
	}
	// by them the runs of the steps are found: they go last, once no more can
	// be kept
	return deleteBatches[int64](sess, "flake_series", "id", builder.Eq{"repo_id": repoID})
}

// deleteCounted deletes the statistics and the flakes of a repo but its steps,
// flake_series, countedBatch rows at a time, each found by an index: a scan
// would lock the rows of the other repos.
func deleteCounted(sess *xorm.Session, repoID int64) error {
	// the runs of a step are found by it
	for after := int64(0); ; {
		var series []int64
		if err := sess.Table("flake_series").Where("repo_id = ? AND id > ?", repoID, after).Asc("id").Cols("id").Limit(seriesBatch).Find(&series); err != nil {
			return err
		}
		if len(series) == 0 {
			break
		}
		if err := deleteBatches[int64](sess, "flake_steps", "step_id", builder.Eq{"series_id": series}); err != nil {
			return err
		}
		if _, err := sess.In("series_id", series).Delete(new(model.FlakeDay)); err != nil {
			return err
		}
		after = series[len(series)-1]
	}
	repo := builder.Eq{"repo_id": repoID}
	for _, table := range []struct{ name, key string }{{"flake_failures", "step_id"}, {"flake_workflows", "workflow_id"}, {"flake_left", "day"}} {
		if err := deleteBatches[int64](sess, table.name, table.key, repo); err != nil {
			return err
		}
	}
	// their primary keys begin with the repo and this column
	return errors.Join(
		deleteEach[int64](sess, "stats_pipelines", "day", repo, deleteOf[int64]("pipeline_id")),
		deleteEach[string](sess, "stats_days", "scope", repo, deleteOf[int64]("day")),
		deleteEach[string](sess, "flake_repo_days", "name_hash", repo, deleteOf[int64]("day")),
		deleteEach[string](sess, "flake_codes", "name_hash", repo, deleteOf[string]("code")),
	)
}

// deleteOf is deleteBatches by the column key.
func deleteOf[K cmp.Ordered](key string) func(*xorm.Session, string, builder.Eq) error {
	return func(sess *xorm.Session, table string, of builder.Eq) error {
		return deleteBatches[K](sess, table, key, of)
	}
}

// deleteEach has the rows of each value of a column deleted apart.
func deleteEach[V any](sess *xorm.Session, table, column string, of builder.Eq, del func(*xorm.Session, string, builder.Eq) error) error {
	for {
		var value []V
		if err := sess.Table(table).Where(of).Select(column).Limit(1).Find(&value); err != nil || len(value) == 0 {
			return err
		}
		with := builder.Eq{column: value[0]}
		maps.Copy(with, of)
		if err := del(sess, table, with); err != nil {
			return err
		}
	}
}

// deleteBatches deletes the rows, those of at most countedBatch values of the
// column key at a time.
func deleteBatches[K cmp.Ordered](sess *xorm.Session, table, key string, of builder.Eq) error {
	for {
		var keys []K
		if err := sess.Table(table).Where(of).Select(key).Limit(countedBatch).Find(&keys); err != nil || len(keys) == 0 {
			return err
		}
		slices.Sort(keys)
		if _, err := sess.Table(table).Where(of).In(key, slices.Compact(keys)).Delete(); err != nil {
			return err
		}
	}
}

// RepoList lists the repos a permission of the user is stored for, one without any
// rights too; with owned, those they push to or administer. That
// picks what is the user's own of all they may read, and lets them do nothing: so it
// goes by the permission as it is stored, however old, as reading does. What lets
// somebody act goes by perm.ToActBy.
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
