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

package view

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// SettingsHistory is a page of the journal of settings, secrets, registries and crons,
// the newest first.
type SettingsHistory struct {
	Items      []SettingsHistoryEntry `json:"items"`
	NextCursor string                 `json:"next_cursor,omitempty"`
	// RightsState: by any but fresh what a reader may see is told, see SettingsView.
	RightsState perm.State `json:"rights_state" swaggertype:"string"`
} //	@name	SettingsHistory

// SettingsHistoryEntry is what a save changed of a setting, or of a secret, a registry
// or a cron.
type SettingsHistoryEntry struct {
	ID int64 `json:"id"`
	// Change is the same of all entries of one save.
	Change string `json:"change"`
	SettingChangedBy
	// Level and Of are the repo or the organization it was changed of.
	Level model.SettingsLevel `json:"level" swaggertype:"string"`
	Of    string              `json:"of"`
	// Key is a setting, or secrets, registries, crons, logs, those of steps that somebody
	// deleted, or forge, what the server put right after the forge; Entry the name of the one there, or of the entry of a map.
	Key   string `json:"key"`
	Entry string `json:"entry,omitempty"`
	// Action is made, changed or deleted; a setting is always changed.
	Action model.SettingsAction `json:"action" swaggertype:"string"`
	// Was and Is are what held and what held then, of a setting; else objects of the
	// fields that became others. Secret values are never told: a new one is "new".
	Was any `json:"was,omitempty"`
	Is  any `json:"is,omitempty"`
	// WasFrom and IsFrom are the levels that set it: repo, org or default. Absent of
	// what is no setting.
	WasFrom model.SettingsLevel `json:"was_from,omitempty" swaggertype:"string"`
	IsFrom  model.SettingsLevel `json:"is_from,omitempty"  swaggertype:"string"`
	// Note tells what was and is leave out.
	Note string `json:"note,omitempty"`
	// Overridden: it does not hold in the repo asked of, which sets its own now.
	Overridden bool `json:"overridden,omitempty"`
} //	@name	SettingsHistoryEntry

// SettingsHistoryQuery asks for a page of the journal.
type SettingsHistoryQuery struct {
	// Key is a setting or a section, By a login; "" for any.
	Key, By string
	// Before is the id of an entry: those before it, 0 for the newest.
	Before int64
	Limit  int
}

// RepoSettingsHistory is the journal of a repo, by id or full name, with what its
// organization changed of the settings the repo may have from it: to each what they see
// of the settings now.
func (s *Service) RepoSettingsHistory(a *Access, ref string, q SettingsHistoryQuery) (*SettingsHistory, *model.Repo, error) {
	repo, err := a.FindRepo(ref)
	if err != nil {
		return nil, nil, err
	}
	of := model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}
	levels, err := a.Store().Settings(of)
	if err != nil {
		return nil, nil, notFoundOr(err)
	}
	right, state := a.settingRight(repo)
	history, err := s.settingsHistory(a.Store(), levels, right, state, q)
	if err == nil && a.bot != nil {
		err = history.hideFromTokens()
	}
	return history, repo, err
}

// OrgSettingsHistory is the journal of an organization, for somebody with the right
// there.
func (s *Service) OrgSettingsHistory(st store.Store, id int64, right model.SettingRight, q SettingsHistoryQuery) (*SettingsHistory, error) {
	levels, err := st.Settings(model.SettingsOf{Level: model.SettingsOrg, ID: id})
	if err != nil {
		return nil, notFoundOr(err)
	}
	return s.settingsHistory(st, levels, right, perm.Fresh, q)
}

func (s *Service) settingsHistory(st store.Store, levels []model.LevelSettings, right model.SettingRight, state perm.State, q SettingsHistoryQuery) (*SettingsHistory, error) {
	of := levels[0]
	seen, err := s.keysSeen(of.Level, right, q.Key, state)
	if err != nil {
		return nil, err
	}
	var log []*model.SettingsEntry
	for _, level := range levels {
		keys := seen
		if level.Level != of.Level { // what is kept there by name is told there
			keys = slices.DeleteFunc(slices.Clone(seen), func(key string) bool { return !slices.Contains(model.SettingKeys(), key) })
		}
		if level.ID == 0 || len(keys) == 0 {
			continue
		}
		some, err := st.SettingsLog(model.SettingsOf{Level: level.Level, ID: level.ID}, model.SettingsLogQuery{Keys: keys, By: q.By, Before: q.Before, Limit: q.Limit + 1})
		if err != nil {
			return nil, err
		}
		log = append(log, some...)
	}
	slices.SortFunc(log, func(a, b *model.SettingsEntry) int { return cmp.Compare(b.ID, a.ID) })

	history := &SettingsHistory{Items: make([]SettingsHistoryEntry, 0, min(len(log), q.Limit)), RightsState: state}
	if len(log) > q.Limit {
		log = log[:q.Limit]
		history.NextCursor = strconv.FormatInt(log[len(log)-1].ID, 10)
	}
	own := ownSettings(levels)
	for _, e := range log {
		entry := SettingsHistoryEntry{
			ID: e.ID, Change: e.Change, SettingChangedBy: changedBy(e), Level: e.Level, Key: e.Key, Entry: e.Name, Action: e.Action,
			Was: rawOrNil(e.Was), Is: rawOrNil(e.Is), WasFrom: e.WasFrom, IsFrom: e.IsFrom, Note: e.Note,
			Overridden: e.Level != of.Level && own[[2]string{e.Key, e.Name}],
		}
		for _, level := range levels {
			if level.Level == e.Level {
				entry.Of = level.Name
			}
		}
		history.Items = append(history.Items, entry)
	}
	return history, nil
}

// toldToTokens are the fields of an entry a bot token is told, by section: that there is
// another secret value, and the address an entry of a registry is named by. The lists of secrets and registries are closed to it, and the
// journal tells nobody more than they do.
var toldToTokens = map[string][]string{
	model.SectionSecrets:    {"value"},
	model.SectionRegistries: {"address", "password"},
}

func (h *SettingsHistory) hideFromTokens() error {
	for i := range h.Items {
		e := &h.Items[i]
		may, closed := toldToTokens[e.Key]
		if !closed {
			continue
		}
		for _, told := range []*any{&e.Was, &e.Is} {
			raw, ok := (*told).(json.RawMessage)
			if !ok {
				continue
			}
			var fields map[string]any
			if err := json.Unmarshal(raw, &fields); err != nil {
				return err
			}
			all := len(fields)
			maps.DeleteFunc(fields, func(name string, _ any) bool { return !slices.Contains(may, name) })
			if len(fields) < all && e.Action == model.SettingsSet {
				e.Note = "other fields, which are not told"
			}
			*told = nil
			if len(fields) > 0 {
				*told = fields
			}
		}
	}
	return nil
}

// keysSeen are the settings and the sections at the level that somebody with the right
// there sees, only the one asked for unless it is "".
func (s *Service) keysSeen(level model.SettingsLevel, right model.SettingRight, only string, state perm.State) ([]string, error) {
	var seen []string
	known := only == ""
	add := func(key string, levels []model.SettingsAt) {
		if only != "" && key != only {
			return
		}
		known = true
		if slices.ContainsFunc(levels, func(at model.SettingsAt) bool { return at.Level == level && at.See.Within(right) }) {
			seen = append(seen, key)
		}
	}
	for _, setting := range s.SettingsSchema.Settings {
		add(setting.Key, setting.Levels)
	}
	for _, section := range s.SettingsSchema.Sections {
		add(section.Key, section.Levels)
	}
	for _, unlisted := range []string{model.SectionLogs, model.SectionForge} {
		add(unlisted, []model.SettingsAt{{Level: model.SettingsRepo, See: model.SettingForAdmins}})
	}
	switch {
	case !known:
		return nil, InvalidError("key: there is no %.100q: see /api/v2/settings/schema", only)
	case only != "" && len(seen) == 0 && state == perm.Fresh:
		return nil, Errorf(Forbidden, "%s: is not kept of a %s, or you may not see it there", only, level)
	}
	return seen, nil
}

// ownSettings are the settings the nearest level sets itself, and the entries of maps, by
// key and name.
func ownSettings(levels []model.LevelSettings) map[[2]string]bool {
	own := make(map[[2]string]bool)
	for _, is := range model.ResolveSettings(levels).All() {
		own[[2]string{is.Spec.Key}] = is.Own != nil
		for name, entry := range is.Entries {
			own[[2]string{is.Spec.Key, name}] = entry.Own != nil
		}
	}
	return own
}

func rawOrNil(stored string) any {
	if stored == "" {
		return nil
	}
	return json.RawMessage(stored)
}

// TellLastChanges tells of each setting in the view who changed it last at the level asked
// of, or at that its value comes from.
func (v *SettingsView) TellLastChanges(st store.Store, levels []model.LevelSettings) error {
	last, ofEntries := make(map[[3]string]*model.SettingsEntry), make(map[string]*model.SettingsEntry)
	for _, level := range levels {
		if level.ID == 0 {
			continue
		}
		log, err := st.SettingsLast(level.Level, level.ID)
		if err != nil {
			return err
		}
		for _, e := range log {
			last[[3]string{string(e.Level), e.Key, e.Name}] = e
			if entry := ofEntries[e.Key]; e.Name != "" && (entry == nil || entry.ID < e.ID) {
				ofEntries[e.Key] = e
			}
		}
	}
	tell := func(is *SettingValue, key, name string) {
		here, from := last[[3]string{v.Level, key, name}], last[[3]string{is.From, key, name}]
		if here == nil || from != nil && from.ID > here.ID {
			here = from
		}
		if here != nil {
			is.Changed = new(changedBy(here))
		}
	}
	for key, is := range v.Settings {
		tell(&is, key, "")
		if e := ofEntries[key]; e != nil {
			is.Changed = new(changedBy(e))
		}
		for name, entry := range is.Entries {
			tell(&entry, key, name)
			is.Entries[name] = entry
		}
		v.Settings[key] = is
	}
	return nil
}
