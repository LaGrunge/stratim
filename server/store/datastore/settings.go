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
	"database/sql"
	"fmt"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Settings are those the levels of what is asked for store, the nearest first:
// of a repo its own, those of its organization and those of the server.
func (s storage) Settings(of model.SettingsOf) ([]model.LevelSettings, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	return settingsOf(sess, of)
}

func settingsOf(sess *xorm.Session, of model.SettingsOf) ([]model.LevelSettings, error) {
	var levels []model.LevelSettings
	add := func(level model.SettingsLevel, stored string) {
		levels = append(levels, model.LevelSettings{Level: level, Settings: model.ReadSettings(stored)})
	}
	orgID := of.ID
	if of.Level == model.SettingsRepo {
		repo := new(model.Repo)
		if err := wrapGet(sess.Cols("org_id", "settings").ID(of.ID).Get(repo)); err != nil {
			return nil, err
		}
		add(model.SettingsRepo, repo.Settings)
		orgID = repo.OrgID
	}
	if of.Level != model.SettingsServer {
		org := new(model.Org)
		exist, err := sess.Cols("settings").ID(orgID).Get(org)
		if err == nil && !exist && of.Level == model.SettingsOrg {
			err = types.ErrRecordNotExist
		}
		if err != nil {
			return nil, err
		}
		add(model.SettingsOrg, org.Settings) // none of a repo without one
	}
	config := new(model.ServerConfig)
	if _, err := sess.ID(model.SettingsKey).Get(config); err != nil {
		return nil, err
	}
	add(model.SettingsServer, config.Value)
	return levels, nil
}

// PullSettings are the settings the pull requests of the repo are judged by.
// It waits for the writes of them under way: what is written after it is judged
// by these, or by later ones.
func (s storage) PullSettings(repo *model.Repo) (is model.Settings, err error) {
	err = retryWrite(func() error {
		return s.ofRepo(repo.ID, "", func(sess *xorm.Session) (err error) {
			is, err = pullSettings(sess, repo.ID)
			return lockErr(err)
		})
	})
	return is, err
}

func pullSettings(sess *xorm.Session, repoID int64) (model.Settings, error) {
	levels, err := settingsOf(sess, model.SettingsOf{Level: model.SettingsRepo, ID: repoID})
	if err != nil {
		return model.Settings{}, err
	}
	return model.InheritLevels(levels), nil
}

// SettingsPatch writes the patch into the settings of one level. Two at once
// are one after another: the settings only one names are as it told.
func (s storage) SettingsPatch(of model.SettingsOf, patch model.SettingsPatch) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if err := s.patchSettings(sess, of, patch); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
}

func (s storage) patchSettings(sess *xorm.Session, of model.SettingsOf, patch model.SettingsPatch) error {
	var (
		table, id, column     = "", "id", "settings"
		key               any = of.ID
	)
	switch of.Level {
	case model.SettingsRepo:
		table = "repos"
	case model.SettingsOrg:
		table = "orgs"
	case model.SettingsServer:
		table, id, column, key = "server_configs", "key", "value", model.SettingsKey
	default:
		return fmt.Errorf("no settings are stored of %q", of.Level)
	}
	where := func() *xorm.Session {
		return sess.Table(table).Where(s.engine.Quote(id)+" = ?", key)
	}
	var stored sql.NullString
	exist, err := s.forUpdate(where().Cols(column)).Get(&stored)
	if err != nil {
		return err
	}
	if !exist && of.Level != model.SettingsServer {
		return types.ErrRecordNotExist
	}
	next, err := patch.Apply(stored.String)
	if err != nil || next == stored.String {
		return err
	}
	if !exist {
		// another may insert it at the same time: then this is tried again
		return wrapInsert(sess.Insert(&model.ServerConfig{Key: model.SettingsKey, Value: next}))
	}
	_, err = where().Update(map[string]any{column: next})
	return err
}
