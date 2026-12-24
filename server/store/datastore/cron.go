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

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) CronCreate(cron *model.Cron, by model.ChangedBy) error {
	if err := cron.Validate(); err != nil {
		return err
	}
	id := cron.ID
	err := s.changeLogged(by, func(sess *xorm.Session) (model.SettingsOf, []*model.SettingsEntry, error) {
		cron.ID = id // a try rolled back may have set another
		err := wrapInsert(sess.Insert(cron))
		return ofLevel(cron.RepoID, 0), []*model.SettingsEntry{model.CronEntry(nil, cron)}, err
	})
	if errors.Is(err, types.ErrInsertDuplicateDetected) {
		return fmt.Errorf("create cron failed, duplicate detected: %w", err)
	}
	return err
}

func (s storage) CronFind(repo *model.Repo, id int64) (*model.Cron, error) {
	cron := new(model.Cron)
	return cron, wrapGet(s.engine.ID(id).Where("repo_id = ?", repo.ID).Get(cron))
}

func (s storage) CronList(repo *model.Repo, p *model.ListOptionsWithAll) ([]*model.Cron, error) {
	var crons []*model.Cron
	return crons, s.paginate(p).Where("repo_id = ?", repo.ID).OrderBy("name").Find(&crons)
}

// cronSettings are the columns CronUpdate saves: the scheduler may have changed
// the others since the cron was read.
func cronSettings(cron *model.Cron) []string {
	cols := []string{"name", "creator_id", "schedule", "timezone", "branch", "enabled", "variables", "workflow", "managed"}
	return append(cols, rescheduled(cron)...)
}

// rescheduled are the columns of when a cron runs, of one rescheduled, renamed or
// disabled: it owes no run any more.
func rescheduled(cron *model.Cron) []string {
	if cron.Enabled && !cron.Rescheduled && !cron.Renamed {
		return nil
	}
	cron.OweNone()
	if !cron.Rescheduled {
		return cronOwed
	}
	return append([]string{"next_exec"}, cronOwed...)
}

var cronOwed = []string{"due_at", "retry_at", "retry_until", "tries"}

func (s storage) CronUpdate(repo *model.Repo, id int64, by model.ChangedBy, change func(*model.Cron) error) error {
	return s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		cron := new(model.Cron)
		if err := wrapGet(s.forUpdate(sess.ID(id).Where("repo_id = ?", repo.ID)).Get(cron)); err != nil {
			return of, nil, err
		}
		was := *cron
		if err := change(cron); err != nil {
			return of, nil, err
		}
		// a new name may be that of another cron, as on an insert
		_, err = sess.ID(id).Cols(cronSettings(cron)...).Update(cron)
		return ofLevel(repo.ID, 0), []*model.SettingsEntry{model.CronEntry(&was, cron)}, err
	})
}

func (s storage) CronNameTaken(repo *model.Repo, name string, except int64) (bool, error) {
	return s.engine.Where(builder.Eq{"repo_id": repo.ID, "name": name}.And(builder.Neq{"id": except})).Exist(new(model.Cron))
}

func (s storage) CronDelete(repo *model.Repo, id int64, by model.ChangedBy) error {
	return s.changeLogged(by, func(sess *xorm.Session) (of model.SettingsOf, log []*model.SettingsEntry, err error) {
		was := new(model.Cron)
		if err := wrapGet(s.forUpdate(sess.ID(id).Where("repo_id = ?", repo.ID)).Get(was)); err != nil {
			return of, nil, err
		}
		err = wrapDelete(sess.ID(id).Delete(new(model.Cron)))
		return ofLevel(repo.ID, 0), []*model.SettingsEntry{model.CronEntry(was, nil)}, err
	})
}

// CronListNextExecute are limit of the crons whose next run is due at now, the
// longest due first.
func (s storage) CronListNextExecute(now, limit int64) ([]*model.Cron, error) {
	return s.cronsToRun(builder.Lte{"next_exec": now}, "next_exec", limit)
}

// CronListRetry are limit of the crons that owe a run to be tried again at now.
func (s storage) CronListRetry(now, limit int64) ([]*model.Cron, error) {
	return s.cronsToRun(builder.Neq{"due_at": 0}.And(builder.Lte{"retry_at": now}), "retry_at", limit)
}

func (s storage) cronsToRun(which builder.Cond, order string, limit int64) ([]*model.Cron, error) {
	crons := make([]*model.Cron, 0, limit)
	return crons, s.engine.Join("INNER", "repos", "repos.id = crons.repo_id").
		Where(which).And(builder.Eq{"repos.active": true, "enabled": true}).
		OrderBy(order + ", crons.id").Limit(int(limit)).Find(&crons)
}

func (s storage) CronSetRun(was, is *model.Cron) (bool, error) {
	var set bool
	err := retryWrite(func() error {
		// a value changes each time: MariaDB counts no row left as it was
		n, err := s.engine.ID(was.ID).
			Where(builder.Eq{"next_exec": was.NextExec, "due_at": was.DueAt, "retry_at": was.RetryAt, "enabled": was.Enabled}).
			Cols(append([]string{"next_exec", "missed_at", "missed_reason"}, cronOwed...)...).Update(is)
		set = n != 0
		return wrapUpdate(n, err)
	})
	return set, err
}

func (s storage) CronsOweNone(repo *model.Repo) error {
	return retryWrite(func() error {
		_, err := s.engine.Where(builder.Eq{"repo_id": repo.ID}).And(builder.Neq{"due_at": 0}).
			Cols(cronOwed...).Update(new(model.Cron))
		return err
	})
}

// cronRunsLooked is how many of the last pipelines of a cron are looked at for
// that of the run it owes: more than are made by hand while it does.
const cronRunsLooked = 50

func (s storage) CronRunMade(cron *model.Cron) (*model.Pipeline, error) {
	// by the index of the crons, and no wide row read but the one found
	var runs []*model.Pipeline
	err := s.engine.Cols("id", "timestamp", "created", "event").
		Where(builder.Eq{"repo_id": cron.RepoID, "cron": cron.Name}).Desc("id").Limit(cronRunsLooked).Find(&runs)
	if err != nil {
		return nil, err
	}
	for _, p := range runs {
		// one made before the run was due is of another, whatever it says
		if p.Event == model.EventCron && p.Timestamp == cron.DueAt && p.Created >= cron.DueAt {
			return s.GetPipeline(p.ID)
		}
	}
	return nil, types.ErrRecordNotExist
}

func (s storage) CronApplyConfig(repo *model.Repo, pipelineID int64, plan func([]*model.Cron) (*model.CronPlan, error)) (bool, error) {
	applied := false
	err := retryWrite(func() error {
		applied = false
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return txErr(err)
		}

		// only a newer pipeline's config: pipeline IDs, unlike their
		// numbers, are never handed out twice. The row lock this takes
		// keeps other applies for the repository waiting until commit.
		n, err := sess.Table(new(model.Repo)).Where("id = ? AND (crons_from IS NULL OR crons_from < ?)", repo.ID, pipelineID).
			Cols("crons_from").Update(map[string]any{"crons_from": pipelineID})
		if err != nil {
			return txErr(err)
		}
		if n == 0 {
			return sess.Rollback()
		}

		var existing []*model.Cron
		if err := sess.Where("repo_id = ?", repo.ID).Find(&existing); err != nil {
			return txErr(err)
		}
		p, err := plan(existing)
		if err != nil {
			return err
		}
		for _, id := range p.Delete {
			if _, err := sess.ID(id).Where("repo_id = ? AND managed = ?", repo.ID, true).Delete(new(model.Cron)); err != nil {
				return txErr(err)
			}
		}
		for _, c := range p.Update {
			cols := []string{"name", "schedule", "timezone", "workflow", "file", "branch", "variables"}
			if p.Rescheduled[c.ID] {
				c.Rescheduled = true
				cols = append(cols, rescheduled(c)...)
			}
			if _, err := sess.ID(c.ID).Where("repo_id = ? AND managed = ?", repo.ID, true).Cols(cols...).Update(c); err != nil {
				return txErr(err)
			}
		}
		for _, c := range p.Create {
			c.ID, c.RepoID = 0, repo.ID // a try rolled back may have set the ID
			if _, err := sess.Insert(c); err != nil {
				return txErr(err)
			}
		}
		if err := sess.Commit(); err != nil {
			return txErr(err)
		}
		applied = true
		return nil
	})
	return applied, err
}

// txErr marks the errors after which a change of crons is tried again from
// the start, keeping their text: a lock SQLite gave up waiting for, or a
// cron another apply inserted first. A MariaDB deadlock retryWrite knows by
// itself.
func txErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, types.ErrInsertDuplicateDetected):
		return err // marked already
	case isErrDatabaseLocked(err):
		return fmt.Errorf("%w: %w", types.ErrDatabaseLocked, err)
	case errors.Is(wrapInsert(0, err), types.ErrInsertDuplicateDetected):
		return fmt.Errorf("%w: %w", types.ErrInsertDuplicateDetected, err)
	}
	return err
}
