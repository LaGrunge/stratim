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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"xorm.io/builder"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// changeLogged makes a change and writes its entries into the journal of the level, both
// or neither. The change may be made again, when the write is tried again; an error of it
// is returned.
func (s storage) changeLogged(by model.ChangedBy, change func(*xorm.Session) (model.SettingsOf, []*model.SettingsEntry, error)) error {
	var taken error
	err := retryWrite(func() error {
		taken = nil
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return txErr(err)
		}
		if s.engine.Dialect().URI().DBType == schemas.SQLITE {
			// it is the one who writes from here on, before anything is read
			if _, err := sess.Exec("UPDATE settings_log SET id = id WHERE id = 0"); err != nil {
				return txErr(err)
			}
		}
		of, log, err := change(sess)
		if err == nil {
			err = logSettings(sess, by, of, log)
		}
		if err = txErr(err); errors.Is(err, types.ErrInsertDuplicateDetected) {
			taken = err // it is so again however often it is tried
			return nil
		}
		if err != nil {
			return err
		}
		return txErr(sess.Commit())
	})
	if err != nil {
		return err
	}
	return taken
}

// logSettings writes the entries of one change, those that are not nil.
func logSettings(sess *xorm.Session, by model.ChangedBy, of model.SettingsOf, log []*model.SettingsEntry) error {
	const idBytes = 8
	raw := make([]byte, idBytes)
	_, _ = rand.Read(raw) // never fails, see crypto/rand
	id, now := hex.EncodeToString(raw), time.Now().Unix()
	for _, entry := range log {
		if entry == nil {
			continue
		}
		entry.ID, entry.Level, entry.OfID, entry.Change, entry.At = 0, of.Level, of.ID, id, now
		entry.UserID, entry.Login, entry.TokenID, entry.Token = by.UserID, by.Login, by.TokenID, by.Token
		if _, err := sess.Insert(entry); err != nil {
			return err
		}
	}
	return nil
}

// ofLevel is whose a thing is that is kept for a repo, else for an organization, else for
// the server.
func ofLevel(repoID, orgID int64) model.SettingsOf {
	switch {
	case repoID != 0:
		return model.SettingsOf{Level: model.SettingsRepo, ID: repoID}
	case orgID != 0:
		return model.SettingsOf{Level: model.SettingsOrg, ID: orgID}
	}
	return model.SettingsOf{Level: model.SettingsServer}
}

func (s storage) SettingsLog(of model.SettingsOf, q model.SettingsLogQuery) ([]*model.SettingsEntry, error) {
	log := make([]*model.SettingsEntry, 0, q.Limit)
	cond := journalOf(of).And(builder.In("setting", q.Keys))
	if q.By != "" {
		cond = cond.And(builder.Eq{"LOWER(login)": strings.ToLower(q.By)})
	}
	if q.Before != 0 {
		cond = cond.And(builder.Lt{"id": q.Before})
	}
	return log, s.engine.Where(cond).Desc("id").Limit(q.Limit).Find(&log)
}

func (s storage) SettingsLast(level model.SettingsLevel, ids ...int64) ([]*model.SettingsEntry, error) {
	var log []*model.SettingsEntry
	if len(ids) == 0 {
		return log, nil
	}
	last := builder.Select("MAX(id)").From("settings_log").
		Where(settingsJournal(level, ids...)).GroupBy("of_id, setting, name")
	return log, s.engine.Omit("was", "is_now").Where(builder.In("id", last)).Find(&log)
}

// settingsJournal is that of several, without the secrets, registries and crons.
func settingsJournal(level model.SettingsLevel, ids ...int64) builder.Cond {
	return builder.Eq{"level": level}.And(builder.In("of_id", ids), builder.In("setting", model.SettingKeys()))
}

func journalOf(of model.SettingsOf) builder.Cond {
	return builder.Eq{"level": of.Level, "of_id": of.ID}
}

// deleteSettingsLog deletes the journal of a repo or an organization that is gone.
func deleteSettingsLog(sess *xorm.Session, of model.SettingsOf) error {
	_, err := sess.Where(journalOf(of)).Delete(new(model.SettingsEntry))
	return err
}
