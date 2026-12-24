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
	"slices"
	"strconv"
	"sync"

	"github.com/rs/zerolog/log"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Settings are those the levels of what is asked for store, the nearest first:
// of a repo its own and those of its organization.
func (s storage) Settings(of model.SettingsOf) ([]model.LevelSettings, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	return s.settingsOf(sess, of)
}

func (s storage) settingsOf(sess *xorm.Session, of model.SettingsOf) ([]model.LevelSettings, error) {
	// before the settings: of a change in between they are newer than the version, and a
	// change that names it is refused rather than made for others than were told
	version, err := settingsVersion(sess, of)
	if err != nil {
		return nil, err
	}
	var levels []model.LevelSettings
	add := func(source model.SettingsSource, stored string) {
		levels = append(levels, levelOf(source, stored))
	}
	orgID := of.ID
	var repo *model.Repo
	if of.Level == model.SettingsRepo {
		repo = new(model.Repo)
		if err := wrapGet(sess.Cols(repoSettingsCols...).ID(of.ID).Get(repo)); err != nil {
			return nil, err
		}
		add(model.SettingsSource{Level: model.SettingsRepo, ID: of.ID, Name: repo.FullName}, repo.Settings)
		orgID = repo.OrgID
	}
	org := new(model.Org)
	exist, err := sess.Cols("name", "settings").ID(orgID).Get(org)
	if err == nil && !exist && of.Level == model.SettingsOrg {
		err = types.ErrRecordNotExist
	}
	if err != nil {
		return nil, err
	}
	add(model.SettingsSource{Level: model.SettingsOrg, ID: orgID, Name: org.Name}, org.Settings) // none of a repo without one
	levels[0].Version = version
	return s.server.Below(levels, repo), nil
}

// settingsVersion is the last change of the settings of the level in the journal, which
// has each. Were the journal ever pruned, the newest entry of each level has to stay:
// without it the version would be one there was before.
func settingsVersion(sess *xorm.Session, of model.SettingsOf) (string, error) {
	var last int64
	_, err := sess.Table("settings_log").Where(settingsJournal(of.Level, of.ID)).Select("COALESCE(MAX(id), 0)").Get(&last)
	return strconv.FormatInt(last, 10), err
}

// repoSettingsCols are what the settings of a repo are read of.
var repoSettingsCols = []string{"id", "org_id", "full_name", "settings", "private", "forge_visibility"}

// RepoSettings are the settings that hold for the repos, by id, in two reads: a
// repo there is not is left out.
func (s storage) RepoSettings(repoIDs ...int64) (map[int64]model.SettingsInForce, error) {
	if len(repoIDs) == 0 {
		return nil, nil
	}
	var repos []*model.Repo
	if err := s.engine.Cols(repoSettingsCols...).In("id", repoIDs).Find(&repos); err != nil {
		return nil, err
	}
	orgIDs := make([]int64, len(repos))
	for i, repo := range repos {
		orgIDs[i] = repo.OrgID
	}
	orgs := make(map[int64]*model.Org)
	if err := s.engine.Cols("id", "name", "settings").In("id", orgIDs).Find(&orgs); err != nil {
		return nil, err
	}
	all := make(map[int64]model.SettingsInForce, len(repos))
	for _, repo := range repos {
		levels := []model.LevelSettings{levelOf(model.SettingsSource{Level: model.SettingsRepo, ID: repo.ID, Name: repo.FullName}, repo.Settings)}
		if org := orgs[repo.OrgID]; org != nil {
			levels = append(levels, levelOf(model.SettingsSource{Level: model.SettingsOrg, ID: org.ID, Name: org.Name}, org.Settings))
		}
		all[repo.ID] = model.ResolveSettings(s.server.Below(levels, repo))
	}
	return all, nil
}

// levelOf reads what a level stores.
func levelOf(source model.SettingsSource, stored string) model.LevelSettings {
	is, err := model.ReadSettings(source.Level, stored)
	if err != nil {
		tellSkipped(source, err)
	}
	return model.LevelSettings{SettingsSource: source, Settings: is}
}

// skippedSettings are those told of, so that not every write of a pull request
// tells the same again.
var skippedSettings sync.Map

func tellSkipped(source model.SettingsSource, err error) {
	if _, told := skippedSettings.LoadOrStore(fmt.Sprintf("%s %d %s", source.Level, source.ID, err), true); !told {
		log.Warn().Err(err).Str("level", string(source.Level)).Int64("id", source.ID).Str("name", source.Name).
			Msg("settings are stored that cannot be read: they are as if not set, or as strict as can be")
	}
}

// PullSettings are the settings the pull requests of the repo are judged by.
// It waits for the writes of them under way: what is written after it is judged
// by these, or by later ones.
func (s storage) PullSettings(repo *model.Repo) (is model.SettingsInForce, err error) {
	err = retryWrite(func() error {
		return s.ofRepo(repo.ID, "", func(sess *xorm.Session) (err error) {
			is, err = s.pullSettings(sess, repo.ID)
			return lockErr(err)
		})
	})
	return is, err
}

func (s storage) pullSettings(sess *xorm.Session, repoID int64) (model.SettingsInForce, error) {
	levels, err := s.settingsOf(sess, model.SettingsOf{Level: model.SettingsRepo, ID: repoID})
	if err != nil {
		return model.SettingsInForce{}, err
	}
	return model.ResolveSettings(levels), nil
}

// SettingsPatch writes the patch into the settings of one level. Two at once
// are one after another: the settings only one names are as it told, and the later
// is refused if it names the version before the first.
func (s storage) SettingsPatch(of model.SettingsOf, patch model.SettingsPatch, version string, dryRun bool, by model.ChangedBy) (before, after []model.LevelSettings, err error) {
	err = retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		if before, after, err = s.patchSettings(sess, of, patch, version, by); err != nil {
			return lockErr(err)
		}
		if dryRun {
			return sess.Rollback()
		}
		return lockErr(sess.Commit())
	})
	if err != nil {
		return nil, nil, err
	}
	return before, after, nil
}

func (s storage) patchSettings(sess *xorm.Session, of model.SettingsOf, patch model.SettingsPatch, version string, by model.ChangedBy) (before, after []model.LevelSettings, err error) {
	var table string
	switch of.Level {
	case model.SettingsRepo:
		table = "repos"
	case model.SettingsOrg:
		table = "orgs"
	default:
		return nil, nil, fmt.Errorf("no settings are stored of %q", of.Level)
	}
	row := func() *xorm.Session { return sess.Table(table).Where("id = ?", of.ID) }
	var stored sql.NullString
	exist, err := s.forUpdate(row().Cols("settings")).Get(&stored)
	if err != nil {
		return nil, nil, err
	}
	if !exist {
		return nil, nil, types.ErrRecordNotExist
	}
	if before, err = s.settingsOf(sess, of); err != nil {
		return nil, nil, err
	}
	if version != "" && version != before[0].Version {
		return nil, nil, &model.SettingsStale{Now: before}
	}
	next, err := patch.Apply(stored.String)
	if err != nil {
		return nil, nil, err
	}
	after = slices.Clone(before)
	after[0] = levelOf(before[0].SettingsSource, next)
	after[0].Version = before[0].Version
	if next == stored.String {
		return before, after, nil
	}
	if _, err = row().Update(map[string]any{"settings": next}); err == nil {
		err = logSettings(sess, by, of, model.SettingsEntries(before, after))
	}
	if err == nil {
		after[0].Version, err = settingsVersion(sess, of)
	}
	return before, after, err
}
