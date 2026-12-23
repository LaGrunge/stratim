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

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

var settingsTool = &Tool{
	Name:        "ci_settings",
	Title:       "Repo settings",
	Description: "Settings of a repo, as whether a PR needs a review, and the level that sets each.",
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
	settingLine(&o, model.SettingReviewBeforeMerge, settings.Settings.ReviewBeforeMerge)
	return o.text(), nil
}

func settingLine(o *out, key string, v view.SettingValue) {
	if v.From == string(model.SettingsDefault) {
		o.linef("%s: %s · the default", key, v.Value)
		return
	}
	o.linef("%s: %s · set by the %s", key, v.Value, v.From)
}
