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

package model

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
)

// ChangedBy is who changes something: a user, and the bot token they do it with.
type ChangedBy struct {
	UserID  int64
	Login   string
	TokenID int64
	// Token is the name of the token, "" for none.
	Token string
}

// ByServer is the server itself, of what it changes unasked.
var ByServer = ChangedBy{Login: "server"}

// SettingsAction is what was done to what an entry of the journal is about.
type SettingsAction string

const (
	SettingsMade    SettingsAction = "made"
	SettingsSet     SettingsAction = "changed"
	SettingsDeleted SettingsAction = "deleted"
)

// SettingsEntry is an entry of the journal of the settings of a level: a setting that
// was changed, or a secret, a registry or a cron. It is written with the change, or
// neither is. Names are kept as they were, whoever is gone since. Secret values are
// never in it.
type SettingsEntry struct {
	Level SettingsLevel `xorm:"varchar(10) NOT NULL INDEX(of) INDEX(last) 'level'"`
	OfID  int64         `xorm:"NOT NULL INDEX(of) INDEX(last) 'of_id'"`
	// Change is the same of all that one save changed.
	Change string `xorm:"varchar(16) NOT NULL 'change_id'"`
	At     int64  `xorm:"NOT NULL 'changed_at'"`
	UserID int64  `xorm:"NOT NULL 'user_id'"`
	Login  string `xorm:"varchar(255) NOT NULL 'login'"`
	// TokenID and Token are the bot token it was done with, 0 and "" for none.
	TokenID int64  `xorm:"NOT NULL DEFAULT 0 'token_id'"`
	Token   string `xorm:"varchar(100) NOT NULL DEFAULT '' 'token'"`
	// Key is that of the setting, or of the section a thing is kept in: secrets,
	// registries or crons. Name is that of the thing, or of the entry of a setting.
	Key  string `xorm:"varchar(100) NOT NULL INDEX(last) 'setting'"`
	Name string `xorm:"varchar(255) NOT NULL DEFAULT '' INDEX(last) 'name'"`
	// ID stands after the columns its indexes begin with, as they have them in this order.
	ID     int64          `xorm:"pk autoincr INDEX(of) INDEX(last) 'id'"`
	Action SettingsAction `xorm:"varchar(10) NOT NULL 'action'"`
	// Was and Is are JSON, "" for nothing: what held and holds of a setting, else an
	// object of the fields that are others.
	Was string `xorm:"LONGTEXT 'was'"`
	Is  string `xorm:"LONGTEXT 'is_now'"`
	// WasFrom and IsFrom are the levels that set what held and what holds; "" of what is
	// no setting.
	WasFrom SettingsLevel `xorm:"varchar(10) NOT NULL DEFAULT '' 'was_from'"`
	IsFrom  SettingsLevel `xorm:"varchar(10) NOT NULL DEFAULT '' 'is_from'"`
	// Note tells what Was and Is leave out.
	Note string `xorm:"varchar(255) NOT NULL DEFAULT '' 'note'"`
}

// TableName returns the database table name for xorm.
func (SettingsEntry) TableName() string {
	return "settings_log"
}

// SettingsLogQuery asks for entries of the journal of a level, the newest first.
type SettingsLogQuery struct {
	// Keys are those to tell: none are told of no key.
	Keys []string
	// By is a login, "" for any.
	By string
	// Before is the id of an entry: those before it, 0 for all.
	Before int64
	Limit  int
}

// The sections of what is kept by name.
const (
	SectionSecrets    = "secrets"
	SectionRegistries = "registries"
	SectionCrons      = "crons"
	// SectionLogs has no page of settings: the journal alone tells of the logs of steps that
	// somebody deleted.
	SectionLogs = "logs"
	// SectionForge has none either: what the server put right of a repo after its forge.
	SectionForge = "forge"
)

// newValue is told of a secret value that was given.
const newValue = "new"

// SettingsEntries are the entries of a change of settings, one for each that is
// another.
func SettingsEntries(before, after []LevelSettings) []*SettingsEntry {
	diffs := DiffSettings(before, after)
	entries := make([]*SettingsEntry, len(diffs))
	for i, diff := range diffs {
		entries[i] = &SettingsEntry{Key: diff.Key, Name: diff.Entry, Action: SettingsSet, WasFrom: diff.WasFrom, IsFrom: diff.IsFrom}
		if of := settingOf(diff.Key); of.hides {
			diff.Was, diff.Is, entries[i].Note = hostsOf(diff.Was, diff.Is)
		}
		entries[i].Was, entries[i].Is = told(diff.Was), told(diff.Is)
	}
	return entries
}

// hostsOf are the addresses without what may hold a key: all but the scheme and the
// host. Note tells that they differ in the rest.
func hostsOf(was, is any) (wasHost, isHost any, note string) {
	split := func(address any) (host, rest string) {
		text, _ := address.(string)
		u, err := url.Parse(text)
		if text == "" {
			return "", ""
		}
		if err != nil || u.Host == "" {
			return "an address", text
		}
		host = u.Scheme + "://" + u.Host
		u.Scheme, u.Host = "", ""
		return host, u.String()
	}
	oldHost, oldRest := split(was)
	newHost, newRest := split(is)
	if oldHost != "" && newHost != "" && oldRest != newRest {
		note = "another path or key, which is not told"
	}
	return oldHost, newHost, note
}

func told(value any) string {
	if value == nil {
		return ""
	}
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err) //nolint:forbidigo // nothing of it is of a type that has no JSON
	}
	return string(raw)
}

type fields map[string]any

// entryOf is the entry of a thing kept by name whose fields are others: nil fields are
// of one there is not. Nil when nothing is another. Variables are those that are others
// already, by name.
func entryOf(section, name string, was, is fields) *SettingsEntry {
	entry := &SettingsEntry{Key: section, Name: name, Action: SettingsSet}
	switch {
	case was == nil:
		entry.Action = SettingsMade
	case is == nil:
		entry.Action = SettingsDeleted
	default:
		for key, value := range was {
			if other, ok := is[key]; ok && key != "variables" && reflect.DeepEqual(value, other) {
				delete(was, key)
				delete(is, key)
			}
		}
		if len(was) == 0 && len(is) == 0 {
			return nil
		}
	}
	if len(was) > 0 {
		entry.Was = told(was)
	}
	if len(is) > 0 {
		entry.Is = told(is)
	}
	return entry
}

// SecretEntry is the entry of a change of a secret, nil for one that is not there; nil
// when nothing is another. That a value was given is told, though it be the same: by the
// journal nobody finds out which it is.
func SecretEntry(was, is *Secret) *SettingsEntry {
	of := func(s *Secret) (string, fields) {
		if s == nil {
			return "", nil
		}
		all := fields{"events": sortEvents(slices.Clone(s.Events))}
		if len(s.Images) > 0 {
			all["images"] = s.Images
		}
		return s.Name, all
	}
	wasName, wasFields := of(was)
	isName, isFields := of(is)
	if is != nil && (was == nil || is.NewValue) {
		isFields["value"] = newValue
	}
	if was != nil && is != nil && was.Note != is.Note {
		isFields["note"] = newValue
	}
	return entryOf(SectionSecrets, cmp.Or(wasName, isName), wasFields, isFields)
}

// RegistryEntry is SecretEntry of a registry and its password. One that got another
// address is told by that it had, and both are among its fields.
func RegistryEntry(was, is *Registry) *SettingsEntry {
	of := func(r *Registry) (string, fields) {
		if r == nil {
			return "", nil
		}
		return r.Address, fields{"username": r.Username}
	}
	wasName, wasFields := of(was)
	isName, isFields := of(is)
	if is != nil && (was == nil || is.NewPassword) {
		isFields["password"] = newValue
	}
	if was != nil && is != nil && wasName != isName {
		wasFields["address"], isFields["address"] = wasName, isName
	}
	return entryOf(SectionRegistries, cmp.Or(wasName, isName), wasFields, isFields)
}

// maxEntryName is how many characters the name of an entry has at most.
const maxEntryName = 255

// DeletedLogEntry is the entry of the log of a step that is deleted: of the lines it had in
// all its attempts, less than 0 if that is not known.
func DeletedLogEntry(number int64, workflow string, step *Step, lines int) *SettingsEntry {
	is := fields{"pipeline": number, "workflow": workflow, "step": step.Name}
	if lines >= 0 {
		is["lines"] = lines
	}
	if step.Attempt > 1 {
		is["attempts"] = step.Attempt
	}
	name := []rune(fmt.Sprintf("#%d %s", number, step.Name))
	return entryOf(SectionLogs, string(name[:min(len(name), maxEntryName)]), is, nil)
}

// WebhookEntry is the entry of the webhook of a repo that the server put right on the
// forge: the note tells what was wrong.
func WebhookEntry(what string) *SettingsEntry {
	return &SettingsEntry{Key: SectionForge, Name: "webhook", Action: SettingsSet, Note: what}
}

// PlaceEntry is the entry of a repo that has another name or owner on its forge than
// before; nil when neither is another. The organizations are named.
func PlaceEntry(wasName, isName, wasOrg, isOrg string, renamed bool) *SettingsEntry {
	entry := entryOf(SectionForge, "repo", fields{"name": wasName, "organization": wasOrg}, fields{"name": isName, "organization": isOrg})
	switch {
	case entry == nil || wasOrg == isOrg:
	case renamed:
		entry.Note = "the organization was renamed: its settings hold on"
	default:
		entry.Note = "the repo is of another organization: the settings of that one hold"
	}
	return entry
}

// ActsAsEntry is the entry of a repo for which the server uses the access of another user
// to the forge than before; nil when it is the same. "" is one that is gone.
func ActsAsEntry(was, is string) *SettingsEntry {
	return entryOf(SectionForge, "repo", fields{"acts_as": was}, fields{"acts_as": is})
}

// CronEntry is the entry of a change of a cron, nil for one that is not there; nil when
// nothing is another. Of its variables the names are told, of those that are others or
// were given, though it be the same value: by the journal nobody finds out which it is.
func CronEntry(was, is *Cron) *SettingsEntry {
	var given []string
	if is != nil {
		given = is.Given
	}
	of := func(c *Cron, other map[string]string) (string, fields) {
		if c == nil {
			return "", nil
		}
		all := fields{"schedule": c.Schedule, "timezone": c.Timezone, "enabled": c.Enabled}
		for key, value := range map[string]string{"branch": c.Branch, "workflow": c.Workflow} {
			if value != "" {
				all[key] = value
			}
		}
		variables := maps.Clone(c.Variables)
		// one that has another value is told of both
		maps.DeleteFunc(variables, func(name, value string) bool {
			same, ok := other[name]
			return ok && same == value && !slices.Contains(given, name)
		})
		if len(variables) > 0 {
			all["variables"] = slices.Sorted(maps.Keys(variables))
		}
		return c.Name, all
	}
	var wasVariables, isVariables map[string]string
	if was != nil {
		wasVariables = was.Variables
	}
	if is != nil {
		isVariables = is.Variables
	}
	wasName, wasFields := of(was, isVariables)
	isName, isFields := of(is, wasVariables)
	if was != nil && is != nil && wasName != isName {
		wasFields["name"], isFields["name"] = wasName, isName
	}
	return entryOf(SectionCrons, cmp.Or(wasName, isName), wasFields, isFields)
}
