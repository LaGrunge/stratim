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
	"maps"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

var settingsTool = &Tool{
	Name:        "ci_settings",
	Title:       "Repo settings",
	Description: "Settings of a repo: reviews, trackers, timeout, config file, what starts and cancels pipelines, and the level that sets each.",
	Props:       []Prop{{Name: "repo", Type: "string", Desc: "owner/name", Required: true, Default: repoDefault}},
	ReadOnly:    true,
	Call:        callSettings,
}

func callSettings(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo string `json:"repo"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Repo = cmp.Or(a.Repo, env.Defaults().Repo); a.Repo == "" {
		return "", noRepo(env.Defaults())
	}
	settings, err := env.Backend.Settings(a.Repo)
	if err != nil {
		return "", err
	}
	var o out
	o.linef("%s · settings", oneLine(settings.Name))
	for _, key := range model.SettingKeys() {
		is, ok := settings.Settings[key]
		if !ok {
			continue // not for the user to see
		}
		if is.From != "" {
			settingLine(&o, key, is)
		}
		for _, entry := range slices.Sorted(maps.Keys(is.Entries)) {
			settingLine(&o, key+" "+entry, is.Entries[entry])
		}
	}
	switch settings.RightsState {
	case perm.Stale:
		o.linef("there may be more: the forge is asked again what you may see, call again in a few seconds")
	case perm.Unknown:
		o.linef("the forge has not told your rights on this repo: if you are an admin of it, there is more to see")
	}
	return o.text(), nil
}

func settingLine(o *out, key string, is view.SettingValue) {
	value, err := json.Marshal(is.Value)
	if err != nil { // of what was read as JSON
		value = []byte(err.Error())
	}
	told := oneLine(string(value))
	switch v := is.Value.(type) {
	case model.Tracker:
		told = oneLine(cmp.Or(v.URL, "off"))
	default:
		var word string
		if json.Unmarshal(value, &word) == nil && word != "" {
			told = oneLine(word)
		}
	}
	if is.From == string(model.SettingsDefault) {
		o.linef("%s: %s · the default", key, told)
		return
	}
	o.linef("%s: %s · set by the %s", key, told, is.From)
}
