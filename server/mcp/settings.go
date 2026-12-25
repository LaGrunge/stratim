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

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

var settingsTool = &Tool{
	Name:        "ci_settings",
	Title:       "Repo settings",
	Description: "Settings of a repo and who set each: reviews, trackers, timeout, config file, what starts and cancels pipelines.",
	Props: []Prop{
		propRepo,
		{Name: "show", Type: "string", Desc: "schema: what can be set; secrets: who asks; registries; history: who changed any, or a cron"},
		{Name: "key", Type: "string", Desc: "only this one"},
		{Name: "cursor", Type: "string", Desc: "of the history"},
	},
	ReadOnly: true,
	Call:     callSettings,
}

func callSettings(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo   string `json:"repo"`
		Show   string `json:"show"`
		Key    string `json:"key"`
		Cursor Str    `json:"cursor"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Cursor != "" && a.Show != "history" {
		return "", view.InvalidError("cursor: is of show=history")
	}
	if a.Key != "" && (a.Show == "secrets" || a.Show == "registries") {
		return "", view.Errorf(view.Invalid, "key: is of a setting, show=%s tells all", a.Show)
	}
	if a.Show == "schema" {
		return env.settingsSchema(a.Key)
	}
	if a.Repo = cmp.Or(a.Repo, env.Defaults().Repo); a.Repo == "" {
		return "", noRepo(env.Defaults())
	}
	switch a.Show {
	case "":
		return env.settings(a.Repo, a.Key)
	case "history":
		return env.settingsHistory(a.Repo, a.Key, string(a.Cursor))
	case "secrets":
		return env.secrets(a.Repo)
	case "registries":
		return env.registries(a.Repo)
	}
	return "", view.InvalidError("show: want schema, history, secrets or registries, or nothing for the settings that hold")
}

func (env *Env) settings(repo, only string) (string, error) {
	settings, err := env.Backend.Settings(repo)
	if err != nil {
		return "", err
	}
	if _, ok := settings.Settings[only]; !ok && only != "" {
		return "", view.Errorf(view.NotFound, "%s has no setting %s that you may see: ci_settings with show=schema lists all", oneLine(settings.Name), oneLine(only))
	}
	var o out
	o.linef("%s · settings", oneLine(settings.Name))
	env.settingLines(&o, settings, func(key string) bool { return only == "" || key == only })
	switch settings.RightsState {
	case perm.Stale:
		o.linef("there may be more: the forge is asked again what you may see, call again in a few seconds")
	case perm.Unknown:
		o.linef("the forge has not told your rights on this repo: if you are an admin of it, there is more to see")
	}
	return o.text(), nil
}

// settingLines tell the settings that are told, and what to change them with.
func (env *Env) settingLines(o *out, settings *view.SettingsView, told func(key string) bool) {
	var may []string
	for _, key := range model.SettingKeys() {
		is, ok := settings.Settings[key]
		if !ok || !told(key) {
			continue // not for the user to see
		}
		if is.CanChange {
			may = append(may, key)
		}
		if is.From != "" {
			env.settingLine(o, key, is)
		}
		if is.From == "" && len(is.Entries) == 0 {
			o.linef("%s: none", key)
		}
		for _, entry := range slices.Sorted(maps.Keys(is.Entries)) {
			env.settingLine(o, key+" "+entry, is.Entries[entry])
		}
	}
	if len(may) > 0 && !env.readOnly {
		o.linef("version %s; ci_settings_set may change %s", settings.Version, strings.Join(may, ", "))
	}
}

func (env *Env) settingLine(o *out, key string, is view.SettingValue) {
	line := oneLine(key) + ": " + settingText(is.Value) + " · " + levelSet(model.SettingsLevel(is.From))
	if by := is.Changed; by != nil {
		line += " · " + env.changedBy(*by)
	}
	o.linef("%s", line)
}

func levelSet(level model.SettingsLevel) string {
	if level == model.SettingsDefault {
		return "the default"
	}
	return "set by the " + string(level)
}

func (env *Env) changedBy(by view.SettingChangedBy) string {
	who := oneLine(by.By)
	if by.Token != "" {
		who += " with the bot token " + oneLine(by.Token)
	}
	return who + " " + ago(by.At, env.Now)
}

// settingText is a value of a setting in a line.
func settingText(is any) string {
	if tracker, ok := is.(model.Tracker); ok {
		return oneLine(cmp.Or(tracker.URL, "off"))
	}
	value, err := json.Marshal(is)
	if err != nil { // of what was read as JSON
		return oneLine(err.Error())
	}
	var word string
	if json.Unmarshal(value, &word) == nil && word != "" {
		return oneLine(word)
	}
	return oneLine(string(value))
}

// settingsSchema tells what can be set of a repo.
func (env *Env) settingsSchema(only string) (string, error) {
	var o out
	schema := env.Backend.SettingsSchema()
	for i := range schema.Settings {
		s := &schema.Settings[i]
		at := slices.IndexFunc(s.Levels, func(at model.SettingsAt) bool { return at.Level == model.SettingsRepo })
		if only != "" && s.Key != only || at < 0 {
			continue
		}
		kind := string(s.Type)
		if s.Max > 0 {
			kind += fmt.Sprintf(", %d at most", s.Max)
		}
		if s.Type == model.SettingMap { // of trackers, the only ones there are
			kind += ` of prefix to {"url": "https://a.example/{key}"} or {"off": true}`
		}
		if len(s.Options) > 0 {
			options := make([]string, len(s.Options))
			for i, option := range s.Options {
				options[i] = option.Value
			}
			kind += " " + strings.Join(options, " | ")
		}
		line := fmt.Sprintf("%s (%s): %s", s.Key, kind, s.About)
		if s.Default != nil {
			line += " · default " + settingText(s.Default)
		}
		line += " · holds " + holdsFrom(s.Holds) + " · "
		if s.Levels[at].Change == model.SettingForServerAdmins {
			line += "by server admins"
		} else {
			line += "by repo admins"
		}
		if s.Token {
			line += " and their bot tokens"
		}
		o.linef("%s", line)
	}
	if o.text() == "" {
		return "", view.Errorf(view.NotFound, "there is no setting %s of a repo: ci_settings with show=schema and no key lists all", oneLine(only))
	}
	return o.text(), nil
}

func holdsFrom(holds model.SettingHolds) string {
	if holds == model.HoldsNextPipeline {
		return "from the next pipeline"
	}
	return "at once"
}

// settingsHistoryLimit is how many changes a call tells.
const settingsHistoryLimit = 20

func (env *Env) settingsHistory(repo, key, cursor string) (string, error) {
	q := view.SettingsHistoryQuery{Key: key, Limit: settingsHistoryLimit}
	if cursor != "" {
		var err error
		if q.Before, err = strconv.ParseInt(cursor, 10, 64); err != nil || q.Before <= 0 {
			return "", view.InvalidError("cursor: want the one a call told")
		}
	}
	schema := env.Backend.SettingsSchema()
	if key != "" && key != model.SectionLogs && key != model.SectionForge && !slices.ContainsFunc(schema.Settings, func(s model.SettingSpec) bool { return s.Key == key }) &&
		!slices.ContainsFunc(schema.Sections, func(s model.SettingsSection) bool { return s.Key == key }) {
		return "", view.InvalidError("key: there is no setting %s, nor is it secrets, registries, crons, logs or forge: ci_settings with show=schema lists the settings", oneLine(key))
	}
	history, err := env.Backend.SettingsHistory(repo, q)
	if err != nil {
		return "", err
	}
	var o out
	for _, e := range history.Items {
		what := e.Key
		if e.Entry != "" {
			what += " " + e.Entry
		}
		line := fmt.Sprintf("%s · %s %s", env.changedBy(e.SettingChangedBy), oneLine(what), e.Action)
		if e.Level != model.SettingsRepo {
			line += " by the " + string(e.Level)
		}
		if e.Was != nil || e.Is != nil {
			line += ": " + wasIs(e.Was, e.Is)
		}
		if e.Note != "" {
			line += " (" + oneLine(e.Note) + ")"
		}
		if e.Overridden {
			line += " · does not hold here: the repo sets its own"
		}
		o.linef("%s", line)
	}
	if len(history.Items) == 0 {
		o.linef("nothing was changed that you may see")
	}
	if history.NextCursor != "" {
		o.linef("older ones: cursor %s", history.NextCursor)
	}
	if history.RightsState != perm.Fresh {
		o.linef("there may be more: the forge is asked again what you may see, call again in a few seconds")
	}
	return o.text(), nil
}

func wasIs(was, is any) string {
	text := func(v any) string {
		if v == nil {
			return "nothing"
		}
		return settingText(v)
	}
	return text(was) + " -> " + text(is)
}

var settingsSetTool = &Tool{
	Name:        "ci_settings_set",
	Title:       "Set repo settings",
	Description: "Change settings of a repo; tells what was and what holds. Only when the user asks. Keys: ci_settings show=schema.",
	Props: []Prop{
		propRepo,
		{Name: "settings", Type: "object", Desc: "value by key, null to inherit; others stay", Required: true},
		{Name: "version", Type: "string", Desc: "as ci_settings told: refused if changed since"},
		{Name: "dry_run", Type: "boolean", Desc: "only tell what would be"},
	},
	Destructive: true,
	Refused:     Backend.SettingsRefused,
	Call:        callSettingsSet,
}

func callSettingsSet(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo     string              `json:"repo"`
		Settings model.SettingsPatch `json:"settings"`
		Version  Str                 `json:"version"`
		DryRun   bool                `json:"dry_run"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Repo = cmp.Or(a.Repo, env.Defaults().Repo); a.Repo == "" {
		return "", noRepo(env.Defaults())
	}
	if len(a.Settings) == 0 {
		return "", view.InvalidError("settings: give those to change, as {\"timeout_minutes\": 90}")
	}
	changed, err := env.Backend.SetSettings(a.Repo, a.Settings, string(a.Version), a.DryRun)
	if stale, ok := errors.AsType[*view.Error](err); ok && stale.Settings != nil {
		var o out
		o.linef("somebody changed the settings meanwhile, and nothing was written. These hold now:")
		env.settingLines(&o, stale.Settings, func(key string) bool { _, asked := a.Settings[key]; return asked })
		return "", view.Errorf(stale.Kind, "%s", o.text())
	}
	if err != nil {
		return "", err
	}

	var o out
	name := oneLine(changed.Name)
	switch {
	case len(changed.Changed) == 0:
		o.linef("%s: nothing to change, all of it is set so already", name)
	case changed.DryRun:
		o.linef("dry run: nothing is changed; it would change of %s", name)
	default:
		o.linef("changed of %s", name)
	}
	schema := env.Backend.SettingsSchema()
	for _, c := range changed.Changed {
		what, holds := c.Key, ""
		if c.Entry != "" {
			what += " " + c.Entry
		}
		if i := slices.IndexFunc(schema.Settings, func(s model.SettingSpec) bool { return s.Key == c.Key }); i >= 0 {
			holds = " · holds " + holdsFrom(schema.Settings[i].Holds)
		}
		o.linef("  %s: %s · %s, was %s%s", oneLine(what), wasIs(c.Was, c.Is), levelSet(c.IsFrom), levelSet(c.WasFrom), holds)
	}
	if changed.DryRun && len(changed.Changed) > 0 {
		o.linef("to make it, call without dry_run and with version %s", changed.Version)
	} else {
		o.linef("version %s", changed.Version)
	}
	return o.text(), nil
}
